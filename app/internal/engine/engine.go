// Package engine runs one reservation.
package engine

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"time"

	"spotkeeper/internal/model"
)

// API is the service API surface the engine needs.
type API interface {
	Offers(ctx context.Context, jwt, parkingID string, start, end time.Time) (model.Offers, error)
	Reserve(ctx context.Context, jwt, spotID string, start, end time.Time, token, vehicleID string) (string, error)
	PaymentAmount(ctx context.Context, jwt, reservationID string) (model.Amount, error)
	StartCardPayment(ctx context.Context, jwt, cardID string, amount float64, reservationID, ip string) (string, error)
	PaymentStatus(ctx context.Context, jwt, paymentID string) (int, error)
}

// ContextAPI is the optional part of the API that repeats the mobile app's
// surrounding calls: BookingContext when the booking screen opens (sent
// shortly before the release) and CheckoutContext between picking a spot and
// booking it (sent while the turnstile token is solved). Their errors never
// stop a reservation.
type ContextAPI interface {
	BookingContext(ctx context.Context, jwt, parkingID string, now time.Time) error
	CheckoutContext(ctx context.Context, jwt, parkingID, spotID string, start, end time.Time) error
}

// TimelineAPI is the optional part of the API used with
// model.LevelServiceRandom: the day timeline carries the spot the service
// drew for each day.
type TimelineAPI interface {
	Timeline(ctx context.Context, jwt, parkingID string, start time.Time) ([]model.DayFree, error)
}

// Tokener mints a solved turnstile token.
type Tokener interface {
	Token(ctx context.Context, turnstileURL, requestID string) (model.Token, error)
}

const (
	defaultAmount = 15.0
	// right after the release the service takes 6 s or more to answer a
	// reservation; giving up costs a new token (~8 s) and another slow call
	defaultReserveTimeout = 20 * time.Second
	code106Backoff        = 3 * time.Second
	// already106 consecutive 106 answers mean the user already holds a reservation
	// for that time (one alone can be transient, as in the original workflow)
	already106   = 2
	failBackoff  = 500 * time.Millisecond
	tokenBackoff = time.Second
	apiTries     = 5 // max tries for payment calls
	apiRetryWait = time.Second
	// BrowserWarmLead is how long before NotBefore one throwaway token is
	// solved (for the target day's real verification URL) so the turnstile
	// browser is warm for the first real token: a cold first solve was 2-4 s
	// slower (logs of 2026-11-21 and 2026-11-25). It is skipped with less
	// than browserWarmMin left and cut browserWarmStop before NotBefore, so
	// it never holds the single turnstile worker at the release.
	BrowserWarmLead = 30 * time.Second
	browserWarmMin  = 20 * time.Second
	browserWarmStop = 2 * time.Second
	// WarmLead is how long before NotBefore BookingContext is sent. The run
	// waits for it at most until warmMargin before NotBefore; calls still in
	// flight then finish in the background (never cancelled at the release,
	// so their pooled connections stay warm). warmTimeout bounds them.
	WarmLead    = 3 * time.Second
	warmMargin  = 300 * time.Millisecond
	warmTimeout = 5 * time.Second
	// checkoutWait is how long Reserve waits, once the token is ready, for a
	// still-running CheckoutContext; checkoutTimeout bounds CheckoutContext.
	checkoutWait    = 300 * time.Millisecond
	checkoutTimeout = 5 * time.Second
	// prePayBudget bounds Payments/amount (prePayTries, prePayRetryWait
	// apart), so the card is charged soon after the booking even when it
	// fails or hangs.
	prePayBudget    = 5 * time.Second
	prePayTries     = 2
	prePayRetryWait = 500 * time.Millisecond
)

// Engine runs one reservation per Run call.
type Engine struct {
	api    API
	tok    Tokener
	cfg    model.EngineConfig
	claims *Claims

	// Test hooks.
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
	Rand  *rand.Rand
	// Log receives structured events; nil means slog.Default().
	Log *slog.Logger
	// Relogin returns a fresh JWT for login after the session expired
	// (HTTP 401) mid-run; nil disables it. Used at most once per Run.
	Relogin func(ctx context.Context, login string) (string, error)
	// Amount, if set and > 0, overrides cfg.PaymentAmount at each payment.
	Amount func() float64
	// CardID, if set, names the card to pay with from the list read during the
	// reservation ("" = the one chosen when the job was prepared).
	CardID func() string
	// ReserveTimeout, if set and > 0, limits one reservation request (read once
	// per Run); otherwise defaultReserveTimeout.
	ReserveTimeout func() time.Duration
	// Events, if set, receives the steps of every run for the log shown in the
	// panel (level "info", "ok", "warn" or "error"). It must not block.
	Events func(at time.Time, level, text string)
}

func (e *Engine) logger() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

// runStats collects timing for the result log line.
type runStats struct {
	base       time.Time    // moment the run began (after NotBefore)
	firstResNs atomic.Int64 // ns since base, +1; 0 = none
	minted     atomic.Int64
	relogged   bool // Relogin already used in this run (run goroutine only)

	limit time.Duration // of one reservation request

	// where the run's time went (real clock, run goroutine only)
	offers, tokens, reserves, payment time.Duration
}

// withRelogin calls fn with job.JWT; on a 401 it re-logs in once per run,
// swaps job.JWT and retries fn immediately.
func (e *Engine) withRelogin(ctx context.Context, job *model.Job, st *runStats, fn func(jwt string) error) error {
	err := fn(job.JWT)
	var ae *model.APIError
	if err == nil || e.Relogin == nil || st.relogged || !errors.As(err, &ae) || ae.HTTPStatus != 401 {
		return err
	}
	st.relogged = true
	jwt, rerr := e.Relogin(ctx, job.Login)
	e.logger().Warn("session_relogin", "login", job.Login, "day", job.Day, "ok", rerr == nil && jwt != "")
	if rerr != nil || jwt == "" {
		e.event(job, "error", "sesja wygasła (HTTP 401), ponowne logowanie nieudane")
	} else {
		e.event(job, "warn", "sesja wygasła (HTTP 401), zalogowano ponownie")
	}
	if rerr != nil || jwt == "" {
		return err
	}
	job.JWT = jwt
	return fn(job.JWT)
}

func ms(d time.Duration) int64 { return d.Milliseconds() }

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	var ae *model.APIError
	if errors.As(err, &ae) {
		return truncate(ae.Message)
	}
	return truncate(err.Error())
}

func truncate(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// New builds an Engine.
func New(api API, tok Tokener, cfg model.EngineConfig, claims *Claims) *Engine {
	if claims == nil {
		claims = NewClaims()
	}
	return &Engine{api: api, tok: tok, cfg: cfg, claims: claims, Sleep: sleepCtx, Now: time.Now}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run executes the job and returns its result. Mirrors the original workflow: every
// attempt queries offers with the user's JWT, takes the spot and the
// turnstile URL from that same response, solves a token for that URL and
// reserves with it.
func (e *Engine) Run(ctx context.Context, job model.Job) model.Result {
	st := &runStats{}
	if wait := job.NotBefore.Add(-BrowserWarmLead).Sub(e.Now()); wait > 0 {
		if err := e.Sleep(ctx, wait); err != nil {
			return model.Result{Status: model.StatusCancelled}
		}
	}
	if job.NotBefore.Sub(e.Now()) >= browserWarmMin && e.claims.Claim(warmKey, job.Day) {
		// once per day for all sibling runs: they share the turnstile worker
		go e.warmBrowser(ctx, job)
	}
	if cx, ok := e.api.(ContextAPI); ok {
		if wait := job.NotBefore.Add(-WarmLead).Sub(e.Now()); wait > 0 {
			if err := e.Sleep(ctx, wait); err != nil {
				return model.Result{Status: model.StatusCancelled}
			}
		}
		done := make(chan struct{})
		jwt := job.JWT
		go func() {
			defer close(done)
			wc, cancel := context.WithTimeout(ctx, warmTimeout)
			defer cancel()
			if err := cx.BookingContext(wc, jwt, job.ParkingID, e.Now()); err != nil {
				e.logger().Debug("booking_context_error", "login", job.Login, "day", job.Day, "err", shortErr(err))
			}
		}()
		// a late start does not wait at all
		if wait := job.NotBefore.Add(-warmMargin).Sub(e.Now()); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-done:
			case <-t.C:
			case <-ctx.Done():
			}
			t.Stop()
		}
	}
	if wait := job.NotBefore.Sub(e.Now()); wait > 0 {
		if err := e.Sleep(ctx, wait); err != nil {
			return model.Result{Status: model.StatusCancelled}
		}
	}
	st.base = e.Now()
	st.limit = defaultReserveTimeout
	if e.ReserveTimeout != nil {
		if d := e.ReserveTimeout(); d > 0 {
			st.limit = d
		}
	}
	level := job.Level
	switch level {
	case "":
		level = "dowolny"
	case model.LevelServiceRandom:
		level = model.LevelServiceRandomLabel
	}
	e.event(&job, "info", "start rezerwacji, poziom: %s, limit czasu żądania rezerwacji: %s", level, secs(st.limit))
	r := e.run(ctx, &job, st)
	e.summary(&job, st, r)
	first := int64(-1)
	if v := st.firstResNs.Load(); v > 0 {
		first = ms(time.Duration(v - 1))
	}
	lvl := slog.LevelWarn
	if r.Status == model.StatusPaid {
		lvl = slog.LevelInfo
	}
	e.logger().Log(ctx, lvl, "reservation_result", "login", job.Login, "day", job.Day,
		"status", r.Status, "attempts", r.Attempts, "spot", r.SpotID,
		"reservation_id", r.ReservationID, "payment_id", r.PaymentID, "err", truncate(r.Err),
		"first_reserve_ms", first,
		"total_ms", ms(e.Now().Sub(st.base)), "tokens_minted", int(st.minted.Load()),
		"offers_ms", ms(st.offers), "token_ms", ms(st.tokens), "reserve_ms", ms(st.reserves), "payment_ms", ms(st.payment))
	return r
}

func (e *Engine) pollInterval() time.Duration {
	if e.cfg.PollInterval <= 0 {
		return 500 * time.Millisecond
	}
	return e.cfg.PollInterval
}

func (e *Engine) budget() time.Duration {
	if e.cfg.Budget <= 0 {
		return 450 * time.Second
	}
	return e.cfg.Budget
}

func (e *Engine) maxAttempts() int {
	if e.cfg.MaxAttempts <= 0 {
		return 10
	}
	return e.cfg.MaxAttempts
}

func (e *Engine) run(ctx context.Context, job *model.Job, st *runStats) model.Result {
	deadline := st.base.Add(e.budget())
	rejected := map[string]bool{} // spots tried in this run or claimed by siblings
	max := e.maxAttempts()
	reserves := 0
	cancelled := func() model.Result {
		return model.Result{Status: model.StatusCancelled, Attempts: reserves}
	}
	// pause sleeps d; false means the run was cancelled.
	pause := func(d time.Duration) bool { return e.Sleep(ctx, d) == nil }
	// runID is the per-execution id in the turnstile requestId
	// ("<run>:<attempt>"); turnstile-service only accepts [A-Za-z0-9_.:-].
	runID := newRunID()
	in106 := 0 // consecutive 106 answers

	for attempt := 1; attempt <= max; attempt++ {
		if ctx.Err() != nil {
			return cancelled()
		}
		if !e.Now().Before(deadline) {
			return model.Result{Status: model.StatusFailed, Err: "budget exhausted", Attempts: reserves}
		}
		// with the service's random spot the timeline is asked first, as the
		// app does, but the offers call does not wait for it
		drawn := e.serviceRandom(ctx, job)
		var offers model.Offers
		t0 := time.Now()
		err := e.withRelogin(ctx, job, st, func(jwt string) (err error) {
			offers, err = e.api.Offers(ctx, jwt, job.ParkingID, job.Start, job.End)
			return
		})
		offersTook := time.Since(t0)
		var spot model.Spot
		found, source := false, ""
		if err == nil {
			spot, source, found = e.pickSpot(job, offers.Spots, rejected, drawn)
		}
		st.offers += time.Since(t0) // with the wait for the service's random spot
		if !found {
			if ctx.Err() == nil {
				if err != nil {
					e.event(job, "warn", "próba %d/%d: błąd pobierania listy miejsc po %s: %s", attempt, max, secs(offersTook), shortErr(err))
				} else {
					e.event(job, "info", "próba %d/%d: lista miejsc w %s, wolnych %d, żadne nie pasuje", attempt, max, secs(offersTook), len(offers.Spots))
				}
			}
			if !pause(e.pollInterval()) {
				return cancelled()
			}
			continue
		}
		rejected[spot.ID] = true
		e.event(job, "info", "próba %d/%d: lista miejsc w %s, wolnych %d, wybrane %s (%s)",
			attempt, max, secs(offersTook), len(offers.Spots), shortSpot(spot.ID), source)

		url := offers.TurnstileURL
		if e.cfg.TurnstilePrefix == "" || !strings.HasPrefix(url, e.cfg.TurnstilePrefix) {
			e.claims.Release(job.Day, spot.ID)
			return model.Result{Status: model.StatusFailed, Attempts: reserves,
				Err: "the service did not issue a contextual verification URL"}
		}
		checkout := e.checkoutContext(ctx, job, spot.ID)
		t0 = time.Now()
		tok, err := e.tok.Token(ctx, url, fmt.Sprintf("%s:%d", runID, attempt))
		tokenTook := time.Since(t0)
		st.tokens += tokenTook
		st.minted.Add(1)
		if err != nil {
			e.claims.Release(job.Day, spot.ID)
			if ctx.Err() != nil {
				return cancelled()
			}
			code, retry := "error", false
			var te model.TokenError
			var tp *model.TokenError
			if errors.As(err, &te) {
				code, retry = te.Code, te.Retryable
			} else if errors.As(err, &tp) {
				code, retry = tp.Code, tp.Retryable
			}
			e.logger().Warn("token_error", "login", job.Login, "day", job.Day, "code", code, "retryable", retry, "token_ms", ms(tokenTook))
			e.event(job, "warn", "próba %d/%d: brak tokenu Turnstile po %s: %s", attempt, max, secs(tokenTook), code)
			if !retry {
				return model.Result{Status: model.StatusFailed, Attempts: reserves,
					Err: "Context verification failed: " + code}
			}
			if !pause(tokenBackoff) {
				return cancelled()
			}
			continue
		}

		e.event(job, "info", "próba %d/%d: token Turnstile w %s", attempt, max, secs(tokenTook))
		t0 = time.Now()
		e.awaitCheckout(ctx, checkout)
		checkoutTook := time.Since(t0)
		d0 := e.Now().Sub(st.base)
		if d0 < 0 {
			d0 = 0
		}
		st.firstResNs.CompareAndSwap(0, int64(d0)+1)
		rc, cancel := context.WithTimeout(ctx, st.limit)
		var resID string
		t0 = time.Now()
		err = e.withRelogin(ctx, job, st, func(jwt string) (err error) {
			resID, err = e.api.Reserve(rc, jwt, spot.ID, job.Start, job.End, tok.Value, job.VehicleID)
			return
		})
		cancel()
		reserveTook := time.Since(t0)
		st.reserves += reserveTook
		reserves++
		ec := 0
		var ae *model.APIError
		errors.As(err, &ae)
		if ae != nil {
			ec = ae.Code
		}
		e.logger().Info("reservation_attempt", "login", job.Login, "day", job.Day, "attempt", attempt,
			"spot", spot.ID, "ok", err == nil, "err_code", ec, "err", shortErr(err),
			"since_start_ms", ms(e.Now().Sub(st.base)), "url_h", h8(url), "sid_h", sidHash(url),
			"reserve_ms", ms(reserveTook), "offers_ms", ms(offersTook), "token_ms", ms(tokenTook),
			"checkout_wait_ms", ms(checkoutTook), "offers", len(offers.Spots))
		if err == nil {
			e.event(job, "info", "próba %d/%d: rezerwacja przyjęta po %s (%s od startu)", attempt, max, secs(reserveTook), e.sinceStart(st))
			return e.pay(ctx, job, st, spot.ID, resID, reserves)
		}
		// the original workflow re-picks randomly among all spots, including one that just
		// failed; free the spot again for ourselves and our siblings.
		if ctx.Err() == nil {
			e.event(job, "warn", "próba %d/%d: rezerwacja %s (%s od startu)", attempt, max, reserveFailure(err, reserveTook, st.limit), e.sinceStart(st))
		}
		e.claims.Release(job.Day, spot.ID)
		delete(rejected, spot.ID)
		if ctx.Err() != nil {
			return cancelled()
		}
		d := failBackoff
		if ae != nil && ae.Code == 106 {
			d = code106Backoff
			if in106++; in106 >= already106 {
				e.logger().Warn("reservation_already_booked", "login", job.Login, "day", job.Day, "attempts", reserves)
				return model.Result{Status: model.StatusSkipped, AlreadyBooked: true, Attempts: reserves,
					Err: "masz już rezerwację na ten dzień (serwis: kod 106, druga rezerwacja w tym samym czasie niedozwolona)"}
			}
		} else {
			in106 = 0
		}
		if !pause(d) {
			return cancelled()
		}
	}
	return model.Result{Status: model.StatusFailed, Attempts: reserves,
		Err: fmt.Sprintf("Reservation failed after %d attempts", max)}
}

// warmKey is the Claims "day" under which the browser warm-up is claimed.
const warmKey = "\x00browser-warm"

// warmBrowser solves one throwaway token for the target day's verification
// URL (offers listed before the release carry it) so the turnstile browser
// is warm when the release comes. The token is never used; the attempt is
// cut browserWarmStop before NotBefore.
func (e *Engine) warmBrowser(ctx context.Context, job model.Job) {
	// real clock (like the deadline): e.Now belongs to the run goroutine
	wctx, cancel := context.WithDeadline(ctx, job.NotBefore.Add(-browserWarmStop))
	defer cancel()
	t0 := time.Now()
	errText := ""
	offers, err := e.api.Offers(wctx, job.JWT, job.ParkingID, job.Start, job.End)
	switch {
	case err != nil:
		errText = "offers: " + shortErr(err)
	case e.cfg.TurnstilePrefix == "" || !strings.HasPrefix(offers.TurnstileURL, e.cfg.TurnstilePrefix):
		errText = "no verification URL"
	default:
		if _, err = e.tok.Token(wctx, offers.TurnstileURL, newRunID()+":warm"); err != nil {
			errText = "token: " + shortErr(err)
		}
	}
	e.logger().Info("browser_warm", "login", job.Login, "day", job.Day, "ok", errText == "",
		"took_ms", ms(time.Since(t0)), "before_release_ms", ms(time.Until(job.NotBefore)), "err", errText)
	if errText == "" {
		e.event(&job, "info", "przeglądarka Turnstile rozgrzana w %s (%s przed otwarciem)", secs(time.Since(t0)), secs(time.Until(job.NotBefore)))
	} else if ctx.Err() == nil {
		e.event(&job, "warn", "rozgrzewanie przeglądarki Turnstile nieudane po %s: %s", secs(time.Since(t0)), errText)
	}
}

// serviceRandom starts, for model.LevelServiceRandom, the timeline call that
// returns the spot the service drew for job.Day; the channel yields its ID
// ("" when absent or on error). nil in any other mode.
func (e *Engine) serviceRandom(ctx context.Context, job *model.Job) <-chan string {
	if job.Level != model.LevelServiceRandom {
		return nil
	}
	ta, ok := e.api.(TimelineAPI)
	if !ok {
		return nil
	}
	out := make(chan string, 1)
	// job.JWT is read here, not in the goroutine: a relogin by the offers
	// call may replace it meanwhile. A 401 here only means drawing our own.
	jwt, now := job.JWT, e.Now()
	go func() {
		days, err := ta.Timeline(ctx, jwt, job.ParkingID, now)
		id := ""
		if err == nil {
			for _, d := range days {
				if d.Day == job.Day {
					id = d.RandomSpotID
					break
				}
			}
		} else {
			e.logger().Debug("timeline_error", "login", job.Login, "day", job.Day, "err", shortErr(err))
		}
		out <- id
	}()
	return out
}

// pickSpot claims a spot from spots. With drawn set (service random mode) it
// takes the spot the service drew when it is among the offers, usable and
// free; otherwise, and in every other mode, it draws one itself (any level
// in service random mode). The string says in Polish who drew the spot.
func (e *Engine) pickSpot(job *model.Job, spots []model.Spot, rejected map[string]bool, drawn <-chan string) (model.Spot, string, bool) {
	level := job.Level
	by := "wylosowane przez SpotKeepera"
	if drawn != nil {
		level = ""
		id := <-drawn
		source := "own"
		for _, s := range spots {
			if s.ID != id || id == "" {
				continue
			}
			if !s.Handicapped && !s.Charger && !s.MiniEV && !rejected[s.ID] && e.claims.Claim(job.Day, s.ID) {
				e.logger().Debug("spot_pick", "login", job.Login, "day", job.Day, "source", "service", "spot", s.ID)
				return s, "wylosowane przez serwis", true
			}
			source = "own_service_spot_unusable"
			by += ", bo wskazane przez serwis nie pasuje"
			break
		}
		if id == "" {
			source = "own_no_service_spot"
		}
		e.logger().Debug("spot_pick", "login", job.Login, "day", job.Day, "source", source)
	}
	for {
		spot, found := SelectSpot(spots, level, func(id string) bool { return rejected[id] }, e.Rand)
		if !found {
			return model.Spot{}, "", false
		}
		if e.claims.Claim(job.Day, spot.ID) {
			return spot, by, true
		}
		rejected[spot.ID] = true
	}
}

// checkoutContext starts the API's CheckoutContext for spot in the
// background; the returned channel closes when it ends (nil without a
// ContextAPI).
func (e *Engine) checkoutContext(ctx context.Context, job *model.Job, spotID string) <-chan struct{} {
	cx, ok := e.api.(ContextAPI)
	if !ok {
		return nil
	}
	done := make(chan struct{})
	jwt := job.JWT
	go func() {
		defer close(done)
		cc, cancel := context.WithTimeout(ctx, checkoutTimeout)
		defer cancel()
		if err := cx.CheckoutContext(cc, jwt, job.ParkingID, spotID, job.Start, job.End); err != nil {
			e.logger().Debug("checkout_context_error", "login", job.Login, "day", job.Day, "err", shortErr(err))
		}
	}()
	return done
}

// awaitCheckout waits up to checkoutWait for a running CheckoutContext, so the
// booking follows it as in the mobile app.
func (e *Engine) awaitCheckout(ctx context.Context, done <-chan struct{}) {
	if done == nil {
		return
	}
	t := time.NewTimer(checkoutWait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-ctx.Done():
	}
}

// retry calls fn up to apiTries times, apiRetryWait apart, re-logging in on a 401.
func (e *Engine) retry(ctx context.Context, job *model.Job, st *runStats, fn func(jwt string) error) error {
	return e.retryN(ctx, apiTries, apiRetryWait, job, st, fn)
}

// retryN calls fn up to tries times, wait apart, re-logging in on a 401.
func (e *Engine) retryN(ctx context.Context, tries int, wait time.Duration, job *model.Job, st *runStats, fn func(jwt string) error) error {
	var err error
	for try := 0; try < tries; try++ {
		if try > 0 && e.Sleep(ctx, wait) != nil {
			break
		}
		if err = e.withRelogin(ctx, job, st, fn); err == nil {
			return nil
		}
	}
	return err
}

// pay runs under the parent ctx only: the search budget must not cut a
// payment after a successful reservation. Mirrors the mobile app (4.8.1): the
// amount is read from Payments/amount (the configured amount is the fallback
// when that fails), the saved card is charged right away and the status is
// then checked immediately and every PayInterval, PayPolls checks in total.
// App 4.7.1 also sent Payments/start-payment before the card payment; 4.8.1
// no longer does.
func (e *Engine) pay(ctx context.Context, job *model.Job, st *runStats, spotID, resID string, attempts int) model.Result {
	t0 := time.Now()
	defer func() { st.payment = time.Since(t0) }()
	res := model.Result{SpotID: spotID, ReservationID: resID, Attempts: attempts, Status: model.StatusUnconfirmed}
	amount := e.cfg.PaymentAmount
	if e.Amount != nil {
		if a := e.Amount(); a > 0 {
			amount = a
		}
	}
	if amount <= 0 {
		amount = defaultAmount
	}
	pre, cancelPre := context.WithTimeout(ctx, prePayBudget)
	defer cancelPre()
	var amt model.Amount
	if err := e.retryN(pre, prePayTries, prePayRetryWait, job, st, func(jwt string) (err error) {
		amt, err = e.api.PaymentAmount(pre, jwt, resID)
		return
	}); err != nil {
		e.logger().Warn("payment_amount_fallback", "login", job.Login, "day", job.Day,
			"amount", amount, "err", shortErr(err))
		e.event(job, "warn", "płatność: nie pobrano ceny (%s), używam kwoty z ustawień: %s", shortErr(err), zl(amount))
	} else if amt.Free {
		e.logger().Info("payment_free", "login", job.Login, "day", job.Day, "reservation_id", resID)
		res.Status = model.StatusPaid
		return res
	} else if amt.Total > 0 {
		amount = amt.Total
	}

	cardID := job.CardID
	if e.CardID != nil {
		if id := e.CardID(); id != "" {
			cardID = id
		}
	}
	var payID string
	if err := e.retry(ctx, job, st, func(jwt string) (err error) {
		payID, err = e.api.StartCardPayment(ctx, jwt, cardID, amount, resID, job.IP)
		return
	}); err != nil {
		res.Err = "start payment: " + err.Error()
		return res
	}
	res.PaymentID = payID
	e.event(job, "info", "płatność %s rozpoczęta po %s, czekam na potwierdzenie", zl(amount), secs(time.Since(t0)))
	polls := e.cfg.PayPolls
	if polls <= 0 {
		polls = 20
	}
	interval := e.cfg.PayInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	for i := 0; i < polls; i++ {
		var ps int
		if err := e.retry(ctx, job, st, func(jwt string) (err error) {
			ps, err = e.api.PaymentStatus(ctx, jwt, payID)
			return
		}); err != nil {
			res.Err = "payment status: " + err.Error()
			return res
		}
		if ps == 2 {
			res.Status = model.StatusPaid
			return res
		}
		if i < polls-1 {
			if e.Sleep(ctx, interval) != nil {
				res.Err = "cancelled while confirming payment"
				return res
			}
		}
	}
	res.Err = "serwis nie potwierdził płatności, sprawdź ją w jego aplikacji"
	return res
}

// newRunID returns a random hex id for one reservation run.
func newRunID() string {
	b := make([]byte, 6)
	_, _ = crand.Read(b)
	return hex.EncodeToString(b)
}
