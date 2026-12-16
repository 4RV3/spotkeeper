// Package monitor watches past days and reserves when a full day frees up.
package monitor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"spotkeeper/internal/model"
	"spotkeeper/internal/timeutil"
)

// MonitorStore is the persistence the monitor needs.
type MonitorStore interface {
	ActiveMonitors(from, to string) ([]model.Monitor, error)
	SetMonitorActive(login, day string, active bool) error
	DeactivateMonitorsBefore(day string) error
	GetUser(login string) (model.User, error)
	UpsertTask(t model.Task) error
}

// Preparer builds a Job for a user and day.
type Preparer interface {
	Prepare(ctx context.Context, u model.User, day string) (model.Job, error)
}

// Warmer is the optional part of Preparer that refreshes in the background what
// Prepare needs from outside the reservation service (the payment IP), so that a
// freed spot is booked without waiting for it.
type Warmer interface {
	Warm(ctx context.Context, u model.User)
}

// Timeliner returns free counts for the week starting at start.
type Timeliner interface {
	Timeline(ctx context.Context, jwt, parkingID string, start time.Time) ([]model.DayFree, error)
}

// Runner runs one reservation.
type Runner interface {
	Run(ctx context.Context, job model.Job) model.Result
}

// Notifier reports results.
type Notifier interface {
	Result(ctx context.Context, login, day string, r model.Result)
}

// MonitorConfig configures the monitor.
type MonitorConfig struct {
	Interval  time.Duration
	ParkingID string
	AheadDays int
	// ParkingFunc and AheadFunc, if set, override ParkingID and AheadDays on
	// every tick, so GUI settings apply without a restart.
	ParkingFunc func() string
	AheadFunc   func() int
	// Delay, if set, gives the wait after a check started at now (the user's
	// cadence: interval, jitter, time windows) and replaces Interval.
	Delay func(now time.Time) time.Duration
	// Gate, if set, says whether checks run at now (the user's time windows) and
	// a note of what applies; a closed gate makes a tick skip polling.
	Gate func(now time.Time) (open bool, note string)
	// Events, if set, receives the monitor log shown in the panel (level is
	// "info", "ok", "warn" or "error").
	Events func(at time.Time, level, text string)
	// RetryAfter is the wait after the first failed attempt of a login|day
	// (default 60 s); it doubles with every
	// further failure in a row, up to RetryMax (default 30 min).
	RetryAfter time.Duration
	RetryMax   time.Duration
	// MaxFailures in a row deactivate the monitor (default 10).
	MaxFailures int
	// SummaryEvery is how often the monitor_check line is logged (default 1 min).
	SummaryEvery time.Duration
}

// Monitor polls timelines and reserves freed days.
type Monitor struct {
	st   MonitorStore
	prep Preparer
	tl   Timeliner
	run  Runner
	n    Notifier
	cfg  MonitorConfig

	mu      sync.Mutex
	running map[string]bool
	retryAt map[string]time.Time // login|day -> earliest relaunch after a failure
	fails   map[string]int       // login|day -> failures in a row

	// per-minute monitor_check summary and availability-change tracking
	statsMu     sync.Mutex
	lastSummary time.Time
	sumChecks   int
	sumCalls    int
	sumErrs     int
	sumLastErr  string
	lastFree    map[string]int // monitored day -> last seen free places
	wg          sync.WaitGroup

	// Log receives structured events; nil means slog.Default().
	Log  *slog.Logger
	busy atomic.Bool

	jwtMu      sync.Mutex
	monJWT     string
	monExp     time.Time // zero when the JWT carries no readable exp
	monFetched time.Time

	errMu      sync.Mutex
	lastErr    string
	lastErrLog time.Time

	noteMu   sync.Mutex
	lastNote string
}

// event writes one line of the panel's monitor log.
func (m *Monitor) event(level, format string, args ...any) {
	if m.cfg.Events != nil {
		m.cfg.Events(time.Now(), level, fmt.Sprintf(format, args...))
	}
}

// shortDay renders 2026-12-17 as 17.12.
func shortDay(day string) string {
	if len(day) != 10 {
		return day
	}
	return day[8:] + "." + day[5:7]
}

// gateNote logs the cadence note when it changes (window opens or closes, settings).
func (m *Monitor) gateNote(note string) {
	m.noteMu.Lock()
	changed := note != m.lastNote
	m.lastNote = note
	m.noteMu.Unlock()
	if changed && note != "" {
		m.event("info", "%s", strings.ToUpper(note[:1])+note[1:])
	}
}

func (m *Monitor) logger() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

// logTickError logs a Tick error unless it repeats the previous one within 5 minutes.
func (m *Monitor) logTickError(err error) {
	m.errMu.Lock()
	txt := err.Error()
	now := time.Now()
	skip := txt == m.lastErr && now.Sub(m.lastErrLog) < 5*time.Minute
	if !skip {
		m.lastErr, m.lastErrLog = txt, now
	}
	m.errMu.Unlock()
	if !skip {
		m.logger().Warn("monitor_tick_error", "err", txt)
	}
}

// NewMonitor builds a Monitor.
func NewMonitor(st MonitorStore, prep Preparer, tl Timeliner, run Runner, n Notifier, cfg MonitorConfig) *Monitor {
	return &Monitor{st: st, prep: prep, tl: tl, run: run, n: n, cfg: cfg,
		running: map[string]bool{}, retryAt: map[string]time.Time{}, fails: map[string]int{}}
}

// Wait blocks until all launched runs finish.
func (m *Monitor) Wait() { m.wg.Wait() }

func daysBetween(from, to string) (int, error) {
	a, _, err := timeutil.DayWindow(from)
	if err != nil {
		return 0, err
	}
	b, _, err := timeutil.DayWindow(to)
	if err != nil {
		return 0, err
	}
	return int(math.Round(b.Sub(a).Hours() / 24)), nil
}

// jwtExp decodes the exp claim of a JWT; ok is false when unreadable.
func jwtExp(jwt string) (time.Time, bool) {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return time.Time{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	var c struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || c.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(c.Exp), 0), true
}

func (m *Monitor) cachedJWT() (string, bool) {
	m.jwtMu.Lock()
	defer m.jwtMu.Unlock()
	if m.monJWT == "" {
		return "", false
	}
	now := time.Now()
	if !m.monExp.IsZero() {
		return m.monJWT, m.monExp.Sub(now) > 5*time.Minute
	}
	return m.monJWT, now.Sub(m.monFetched) < 10*time.Minute
}

func (m *Monitor) setJWT(jwt string) {
	exp, _ := jwtExp(jwt)
	m.jwtMu.Lock()
	m.monJWT, m.monExp, m.monFetched = jwt, exp, time.Now()
	m.jwtMu.Unlock()
}

// isAuthErr reports whether err means the JWT was rejected (401/403); other
// errors such as timeouts or 5xx keep the cached JWT.
func isAuthErr(err error) bool {
	var ae *model.APIError
	return errors.As(err, &ae) && (ae.HTTPStatus == 401 || ae.HTTPStatus == 403)
}

func (m *Monitor) dropJWT() {
	m.jwtMu.Lock()
	m.monJWT = ""
	m.jwtMu.Unlock()
}

// fetchJWT gets the polling JWT from the first monitored user whose account works.
func (m *Monitor) fetchJWT(ctx context.Context, mons []model.Monitor) (string, error) {
	// One broken account must not block the others.
	var perr error
	tried := map[string]bool{}
	for _, mo := range mons {
		if tried[mo.Login] {
			continue
		}
		tried[mo.Login] = true
		u, err := m.st.GetUser(mo.Login)
		if err != nil {
			perr = err
			continue
		}
		job, err := m.prep.Prepare(ctx, u, mo.Day)
		if err != nil {
			perr = err
			continue
		}
		m.setJWT(job.JWT)
		return job.JWT, nil
	}
	return "", perr
}

func (m *Monitor) callTimeout() time.Duration {
	if m.cfg.Delay != nil {
		return 10 * time.Second // the cadence never goes below 10 s
	}
	d := m.cfg.Interval * 3
	if d <= 0 || d > 10*time.Second {
		d = 10 * time.Second
	}
	return d
}

// Tick runs one poll cycle; it returns after launching runs. A call made
// while another Tick is still running is skipped.
func (m *Monitor) Tick(ctx context.Context, now time.Time) error {
	if !m.busy.CompareAndSwap(false, true) {
		return nil
	}
	defer m.busy.Store(false)
	st := &tickStats{}
	err := m.tick(ctx, now, st)
	m.record(now, st, err)
	if err != nil && ctx.Err() == nil {
		m.event("error", "Błąd sprawdzania dostępności: %s", err.Error())
	} else if err == nil && st.calls > 0 {
		days := make([]string, 0, len(st.free))
		for day, n := range st.free {
			days = append(days, fmt.Sprintf("%s: %d", shortDay(day), n))
		}
		sort.Strings(days)
		m.event("info", "Sprawdzono wolne miejsca — %s", strings.Join(days, ", "))
	}
	return err
}

// tickStats is what one tick observed, for the per-minute monitor_check line.
type tickStats struct {
	monitors int
	calls    int
	free     map[string]int // monitored day -> free places (absent when unknown)
	closed   bool           // outside the user's time windows: nothing polled
}

func (m *Monitor) tick(ctx context.Context, now time.Time, stats *tickStats) error {
	today := timeutil.Today(now)
	if err := m.st.DeactivateMonitorsBefore(today); err != nil {
		return err
	}
	mons, err := m.st.ActiveMonitors(today, timeutil.AddDays(today, m.aheadDays()))
	if err != nil {
		return err
	}
	stats.monitors = len(mons)
	if len(mons) == 0 {
		return nil
	}
	if m.cfg.Gate != nil {
		open, note := m.cfg.Gate(now)
		m.gateNote(note)
		if !open {
			stats.closed = true
			return nil
		}
	}
	parkingID := m.parkingID()
	if parkingID == "" {
		return errors.New("no parking configured")
	}
	m.warm(ctx, mons)
	jwt, ok := m.cachedJWT()
	if !ok {
		var err error
		jwt, err = m.fetchJWT(ctx, mons)
		if err != nil {
			return err
		}
	}

	type week struct {
		start time.Time
		free  []model.DayFree
		err   error
	}
	weeks := map[time.Time]*week{}
	for _, mo := range mons {
		n, err := daysBetween(today, mo.Day)
		if err != nil {
			return err
		}
		start, _, err := timeutil.DayWindow(timeutil.AddDays(today, 7*(n/7)))
		if err != nil {
			return err
		}
		if weeks[start] == nil {
			weeks[start] = &week{start: start}
		}
	}
	var wg sync.WaitGroup
	for _, w := range weeks {
		wg.Add(1)
		go func(w *week) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, m.callTimeout())
			defer cancel()
			w.free, w.err = m.tl.Timeline(cctx, jwt, parkingID, w.start)
		}(w)
	}
	wg.Wait()
	left := map[string]int{}
	free := map[string]int{}
	var firstErr error
	for _, w := range weeks {
		if w.err != nil {
			if isAuthErr(w.err) {
				m.dropJWT()
			}
			if firstErr == nil {
				firstErr = w.err
			}
			continue
		}
		for _, d := range w.free {
			left[d.Day] = d.Free
		}
	}

	for d, n := range left {
		free[d] = n
	}
	stats.calls = len(weeks)
	stats.free = map[string]int{}
	for _, mo := range mons {
		if n, known := free[mo.Day]; known {
			stats.free[mo.Day] = n
		}
	}
	launched := map[string]int{}

	for _, mo := range mons {
		if left[mo.Day] <= 0 {
			continue
		}
		key := mo.Login + "|" + mo.Day
		m.mu.Lock()
		if m.running[key] || now.Before(m.retryAt[key]) {
			m.mu.Unlock()
			continue
		}
		m.running[key] = true
		m.mu.Unlock()
		left[mo.Day]--
		launched[mo.Day]++
		m.wg.Add(1)
		go m.attempt(ctx, mo, now, key)
	}
	for day, n := range launched {
		m.logger().Info("monitor_free_day", "day", day, "free", free[day], "launched", n)
		m.event("info", "%s: jest wolne miejsce (wolnych: %d) — próba rezerwacji", shortDay(day), free[day])
	}
	return firstErr
}

// warm starts Warm for every monitored user, next to the availability check.
func (m *Monitor) warm(ctx context.Context, mons []model.Monitor) {
	w, ok := m.prep.(Warmer)
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, mo := range mons {
		if seen[mo.Login] {
			continue
		}
		seen[mo.Login] = true
		u, err := m.st.GetUser(mo.Login)
		if err != nil {
			continue // reported when the day is booked
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			w.Warm(wctx, u)
		}()
	}
}

func (m *Monitor) attempt(ctx context.Context, mo model.Monitor, now time.Time, key string) {
	defer m.wg.Done()
	start := time.Now()
	release := func(retryAt time.Time) {
		m.mu.Lock()
		if retryAt.IsZero() {
			delete(m.retryAt, key)
		} else {
			m.retryAt[key] = retryAt
		}
		delete(m.running, key)
		m.mu.Unlock()
	}
	u, err := m.st.GetUser(mo.Login)
	if err != nil {
		slog.Error("monitor get user", "login", mo.Login, "err", err)
		release(now.Add(time.Since(start) + m.retryBase()))
		return
	}
	var r model.Result
	job, err := m.prep.Prepare(ctx, u, mo.Day)
	if err != nil {
		m.logger().Warn("prepare_failed", "kind", model.KindPast, "login", mo.Login, "day", mo.Day, "err", err.Error())
		r = model.Result{Status: model.StatusFailed, Err: err.Error()}
	} else {
		job.NotBefore = now
		// A monitored day takes a free spot on any level; the user's level only
		// applies to the daily future reservation.
		job.Level = ""
		r = m.run.Run(ctx, job)
	}
	if ctx.Err() != nil {
		release(time.Time{}) // shutdown: not a failure, nothing to report
		return
	}

	if r.Status == model.StatusPaid || r.Status == model.StatusUnconfirmed {
		m.mu.Lock()
		delete(m.fails, key)
		m.mu.Unlock()
		release(time.Time{})
		m.saveTask(mo, r)
		if err := m.st.SetMonitorActive(mo.Login, mo.Day, false); err != nil {
			slog.Error("monitor deactivate", "err", err)
		}
		if r.Status == model.StatusPaid {
			m.event("ok", "%s: zarezerwowano i opłacono miejsce %s — monitor wyłączony", shortDay(mo.Day), r.SpotID)
		} else {
			m.event("warn", "%s: zarezerwowano miejsce %s, płatność niepotwierdzona (sprawdź w aplikacji serwisu) — monitor wyłączony", shortDay(mo.Day), r.SpotID)
		}
		m.n.Result(ctx, mo.Login, mo.Day, r)
		return
	}

	// The user already holds a reservation for the day (ParkCash code 106): retrying
	// cannot help, so stop watching the day and say why.
	if r.AlreadyBooked {
		m.mu.Lock()
		delete(m.fails, key)
		m.mu.Unlock()
		release(time.Time{})
		if err := m.st.SetMonitorActive(mo.Login, mo.Day, false); err != nil {
			slog.Error("monitor deactivate", "err", err)
		}
		r.Status = model.StatusSkipped
		if r.Err == "" {
			r.Err = "masz już rezerwację na ten dzień"
		}
		r.Err += " — monitor wyłączony"
		r.Note = "monitor off" // completes "Masz już rezerwację, monitor off."
		m.logger().Warn("monitor_already_booked", "login", mo.Login, "day", mo.Day)
		m.event("warn", "%s: masz już rezerwację na ten dzień — monitor wyłączony", shortDay(mo.Day))
		m.saveTask(mo, r)
		m.n.Result(ctx, mo.Login, mo.Day, r)
		return
	}

	// Failure: back off exponentially and give up after MaxFailures in a row.
	m.mu.Lock()
	n := m.fails[key] + 1
	max := m.maxFailures()
	giveUp := n >= max
	delay := m.backoff(n)
	if giveUp {
		delete(m.fails, key)
	} else {
		m.fails[key] = n
	}
	m.mu.Unlock()
	reason := r.Err
	if giveUp {
		release(time.Time{})
		if err := m.st.SetMonitorActive(mo.Login, mo.Day, false); err != nil {
			slog.Error("monitor deactivate", "err", err)
		}
		r.Err = fmt.Sprintf("monitor wyłączony po %d nieudanych próbach — dodaj go ponownie w kalendarzu. Ostatni błąd: %s", n, reason)
		r.GaveUp, r.MaxTries, r.Reason = true, n, reason
		m.event("error", "%s: %s", shortDay(mo.Day), r.Err)
		m.logger().Warn("monitor_gave_up", "login", mo.Login, "day", mo.Day, "failures", n, "err", reason)
	} else {
		// count the wait from the end of this attempt (a run can take minutes)
		release(now.Add(time.Since(start) + delay))
		r.Err = fmt.Sprintf("próba %d/%d nieudana, kolejna za %s. Powód: %s", n, max, plDuration(delay), reason)
		r.Attempt, r.MaxTries, r.RetryIn, r.Reason = n, max, delay, reason
		m.event("warn", "%s: %s", shortDay(mo.Day), r.Err)
		m.logger().Warn("monitor_retry_scheduled", "login", mo.Login, "day", mo.Day,
			"failures", n, "retry_in_s", int(delay.Seconds()), "err", reason)
	}
	m.saveTask(mo, r)
	m.n.Result(ctx, mo.Login, mo.Day, r)
}

func (m *Monitor) saveTask(mo model.Monitor, r model.Result) {
	t := model.Task{Login: mo.Login, Day: mo.Day, Kind: model.KindPast, Status: r.Status,
		SpotID: r.SpotID, ReservationID: r.ReservationID, PaymentID: r.PaymentID,
		Detail: r.Err, Attempts: r.Attempts, UpdatedAt: time.Now()}
	if err := m.st.UpsertTask(t); err != nil {
		slog.Error("monitor upsert task", "err", err)
	}
}

// backoff is the wait after the n-th failure in a row: base * 2^(n-1), capped.
func (m *Monitor) backoff(n int) time.Duration {
	d := m.retryBase()
	for i := 1; i < n && d < m.retryMax(); i++ {
		d *= 2
	}
	if d > m.retryMax() {
		d = m.retryMax()
	}
	return d
}

// plDuration renders a wait in Polish for notifications ("45 s", "4 min").
func plDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Round(time.Second).Seconds()))
	}
	return fmt.Sprintf("%d min", int(d.Round(time.Minute).Minutes()))
}

// Loop ticks immediately and then after Delay (or every Interval) until ctx ends.
// The wait is counted from the start of a tick. Ticks run in their own
// goroutine; one still running makes the next due tick a no-op.
func (m *Monitor) Loop(ctx context.Context) error {
	var lw sync.WaitGroup
	defer lw.Wait()
	tick := func() {
		lw.Add(1)
		go func() {
			defer lw.Done()
			if err := m.Tick(ctx, time.Now()); err != nil {
				m.logTickError(err)
			}
		}()
	}
	tick()
	tm := time.NewTimer(m.nextDelay(time.Now()))
	defer tm.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tm.C:
			tick()
			tm.Reset(m.nextDelay(time.Now()))
		}
	}
}

// nextDelay is the wait until the next tick.
func (m *Monitor) nextDelay(now time.Time) time.Duration {
	if m.cfg.Delay != nil {
		if d := m.cfg.Delay(now); d > 0 {
			return d
		}
	}
	return m.cfg.Interval
}

func (m *Monitor) parkingID() string {
	if m.cfg.ParkingFunc != nil {
		return m.cfg.ParkingFunc()
	}
	return m.cfg.ParkingID
}

func (m *Monitor) aheadDays() int {
	if m.cfg.AheadFunc != nil {
		if n := m.cfg.AheadFunc(); n > 0 {
			return n
		}
	}
	return m.cfg.AheadDays
}

func (m *Monitor) retryBase() time.Duration {
	if m.cfg.RetryAfter > 0 {
		return m.cfg.RetryAfter
	}
	return time.Minute
}

func (m *Monitor) retryMax() time.Duration {
	if m.cfg.RetryMax > 0 {
		return m.cfg.RetryMax
	}
	return 30 * time.Minute
}

func (m *Monitor) maxFailures() int {
	if m.cfg.MaxFailures > 0 {
		return m.cfg.MaxFailures
	}
	return 10
}

// record feeds one tick into the per-minute summary: it logs
// monitor_availability_changed when a monitored day's free count moves and
// monitor_check once per SummaryEvery (also on the first tick), so the
// container log shows the polling without one line per tick.
func (m *Monitor) record(now time.Time, st *tickStats, err error) {
	type change struct {
		day      string
		from, to int
	}
	var changes []change
	if st.closed {
		return // nothing polled: no summary, no availability change
	}
	m.statsMu.Lock()
	if m.lastFree == nil {
		m.lastFree = map[string]int{}
	}
	m.sumChecks++
	m.sumCalls += st.calls
	if err != nil {
		m.sumErrs++
		m.sumLastErr = err.Error()
	}
	for day, n := range st.free {
		if prev, seen := m.lastFree[day]; seen && prev != n {
			changes = append(changes, change{day, prev, n})
		}
		m.lastFree[day] = n
	}
	every := m.cfg.SummaryEvery
	if every <= 0 {
		every = time.Minute
	}
	due := m.lastSummary.IsZero() || now.Sub(m.lastSummary) >= every
	var attrs []any
	if due {
		days := make([]string, 0, len(st.free))
		for day, n := range st.free {
			days = append(days, fmt.Sprintf("%s=%d", day, n))
		}
		sort.Strings(days)
		attrs = []any{"monitors", st.monitors, "free", strings.Join(days, ", "),
			"checks", m.sumChecks, "timeline_calls", m.sumCalls, "errors", m.sumErrs}
		if m.sumLastErr != "" {
			attrs = append(attrs, "last_error", m.sumLastErr)
		}
		m.lastSummary = now
		m.sumChecks, m.sumCalls, m.sumErrs, m.sumLastErr = 0, 0, 0, ""
	}
	m.statsMu.Unlock()

	for _, c := range changes {
		m.logger().Info("monitor_availability_changed", "day", c.day, "from", c.from, "to", c.to)
		m.event("info", "%s: liczba wolnych miejsc %d → %d", shortDay(c.day), c.from, c.to)
	}
	if due {
		m.logger().Info("monitor_check", attrs...)
	}
}
