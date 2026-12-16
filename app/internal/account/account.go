// Package account validates registration input and prepares reservation jobs.
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"spotkeeper/internal/model"
	"spotkeeper/internal/timeutil"
)

// PC is the subset of the API client used here.
type PC interface {
	Login(ctx context.Context, login, password string) (model.Session, error)
	Vehicles(ctx context.Context, jwt, parkingID string) ([]model.Vehicle, error)
	CreditCards(ctx context.Context, jwt, parkingID string) ([]model.Card, error)
}

// Prolonger is the optional part of PC that renews a still-valid session
// (POST Sessions/prolongation), as the mobile app does on start.
type Prolonger interface {
	Prolong(ctx context.Context, jwt string) (model.Session, error)
}

const (
	// reuseMargin: a session expiring sooner than this is not handed out.
	reuseMargin = 5 * time.Minute
	// prolongMin: a session with less left than this is not prolonged (the
	// call could race the expiry); a fresh login is used instead.
	prolongMin = 30 * time.Second
	// resolveTTL: an older vehicle and card are read again, so a card added or
	// replaced in the service's app is noticed although the session lives on.
	resolveTTL = time.Hour
)

// SecretGetter reads stored passwords.
type SecretGetter interface {
	Get(ctx context.Context, key string) (string, error)
}

type entry struct {
	mu   sync.Mutex
	sess model.Session
	// vehicle/card resolved for plate; valid only while sess is reused.
	plate, vid, cid string
	resolved        time.Time // when vehicle and card were read
	warming         bool      // Warm is reading them again
}

// Preparer builds jobs from users, caching service sessions per login.
type Preparer struct {
	pc        PC
	sec       SecretGetter
	parkingID string
	// ParkingID, if set, overrides the constructor value at each Prepare.
	ParkingID func() string
	// PublicIP, if set, detects the IP used for payments when the user has
	// none configured.
	PublicIP func(ctx context.Context) (string, error)
	now      func() time.Time

	mu    sync.Mutex
	cache map[string]*entry
}

// NewPreparer creates a Preparer.
func NewPreparer(pc PC, sec SecretGetter, parkingID string) *Preparer {
	return &Preparer{pc: pc, sec: sec, parkingID: parkingID, now: time.Now, cache: map[string]*entry{}}
}

func (p *Preparer) parking() string {
	if p.ParkingID != nil {
		return p.ParkingID()
	}
	return p.parkingID
}

type static struct{ key, password string }

// Static returns a SecretGetter holding the single password of login.
func Static(login, password string) SecretGetter {
	return static{key: "PC" + strings.ToLower(login), password: password}
}

func (s static) Get(_ context.Context, key string) (string, error) {
	if key != s.key {
		return "", errors.New("account: unknown secret key")
	}
	return s.password, nil
}

// Invalidate drops the cached session of login.
func (p *Preparer) Invalidate(login string) {
	p.mu.Lock()
	delete(p.cache, login)
	p.mu.Unlock()
}

// session returns the session, vehicle and card. quick takes what is cached as
// it is: no routine prolongation and no repeated reading of vehicle and card.
func (p *Preparer) session(ctx context.Context, login, plate string, quick bool) (model.Session, string, string, error) {
	p.mu.Lock()
	e := p.cache[login]
	if e == nil {
		e = &entry{}
		p.cache[login] = e
	}
	p.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	want := normPlate(plate)
	if err := p.ensure(ctx, e, login, !quick); err != nil {
		return model.Session{}, "", "", err
	}
	if e.vid == "" || e.plate != want {
		return p.fill(ctx, e, want, plate)
	}
	if !quick && p.now().Sub(e.resolved) >= resolveTTL {
		if _, _, _, err := p.fill(ctx, e, want, plate); err != nil {
			slog.Warn("vehicle_card_refresh_failed", "login", login, "err", err.Error())
		}
	}
	return e.sess, e.vid, e.cid, nil
}

// ensure leaves a usable session in e (e.mu must be held). A cached, still
// valid session is prolonged like the mobile app does: always when start is
// set (Prepare, once per run, as the app on start), otherwise once it is past
// half its lifetime or inside reuseMargin. A prolonged session is taken only
// if it is newer and valid for more than reuseMargin; when prolonging fails
// the cached session is reused while valid for reuseMargin. Otherwise the
// password login is used.
func (p *Preparer) ensure(ctx context.Context, e *entry, login string, start bool) error {
	now := p.now()
	if e.sess.JWT != "" {
		left := e.sess.Exp.Sub(now)
		half := time.Duration(0)
		if !e.sess.Iat.IsZero() {
			half = e.sess.Exp.Sub(e.sess.Iat) / 2
		}
		if left > prolongMin && (start || left < reuseMargin || left < half) {
			if pr, ok := p.pc.(Prolonger); ok {
				s, err := pr.Prolong(ctx, e.sess.JWT)
				if err == nil && s.JWT != "" && s.Exp.After(e.sess.Exp) && s.Exp.Sub(now) > reuseMargin {
					slog.Info("session_prolonged", "login", login, "exp", s.Exp.UTC().Format(time.RFC3339),
						"lifetime_s", lifetime(s))
					e.sess = s // same user: vehicle and card stay valid
					return nil
				}
				slog.Warn("session_prolong_failed", "login", login, "err", errText(err))
			}
		}
		if left > reuseMargin {
			return nil
		}
	}
	pw, err := p.sec.Get(ctx, "PC"+login)
	if err != nil {
		return fmt.Errorf("get password: %w", err)
	}
	s, err := p.pc.Login(ctx, login, pw)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	slog.Info("session_login", "login", login, "exp", s.Exp.UTC().Format(time.RFC3339), "lifetime_s", lifetime(s))
	e.sess = s
	e.plate, e.vid, e.cid = "", "", ""
	return nil
}

// lifetime is exp-iat in seconds, -1 when the token has no iat.
func lifetime(s model.Session) int64 {
	if s.Iat.IsZero() {
		return -1
	}
	return int64(s.Exp.Sub(s.Iat) / time.Second)
}

func errText(err error) string {
	if err == nil {
		return "no newer, long enough session returned"
	}
	return err.Error()
}

// fill resolves vehicle and card for the entry's session; e.mu must be held.
func (p *Preparer) fill(ctx context.Context, e *entry, want, plate string) (model.Session, string, string, error) {
	vid, cid, err := p.resolve(ctx, e.sess.JWT, plate)
	if err != nil {
		return model.Session{}, "", "", err
	}
	e.plate, e.vid, e.cid, e.resolved = want, vid, cid, p.now()
	return e.sess, vid, cid, nil
}

func normPlate(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.Join(strings.Fields(s), ""), " ", ""))
}

// resolve finds the vehicle matching plate and the first usable card. With a
// parking chosen it uses the mobile app's per-parking v2 calls and falls back
// to the v1 calls when v2 fails or finds nothing.
func (p *Preparer) resolve(ctx context.Context, jwt, plate string) (vehicleID, cardID string, err error) {
	parkingID := p.parking()
	vehicleID, err = p.findVehicle(ctx, jwt, parkingID, plate)
	if err != nil && parkingID != "" {
		vehicleID, err = p.findVehicle(ctx, jwt, "", plate)
	}
	if err != nil {
		return "", "", err
	}
	cardID, err = p.findCard(ctx, jwt, parkingID)
	if err != nil && parkingID != "" {
		cardID, err = p.findCard(ctx, jwt, "")
	}
	if err != nil {
		return "", "", err
	}
	return vehicleID, cardID, nil
}

func (p *Preparer) findVehicle(ctx context.Context, jwt, parkingID, plate string) (string, error) {
	vs, err := p.pc.Vehicles(ctx, jwt, parkingID)
	if err != nil {
		return "", fmt.Errorf("vehicles: %w", err)
	}
	want := normPlate(plate)
	for _, v := range vs {
		if normPlate(v.Plate) == want {
			return v.ID, nil
		}
	}
	return "", fmt.Errorf("vehicle not found")
}

func (p *Preparer) findCard(ctx context.Context, jwt, parkingID string) (string, error) {
	cs, err := p.pc.CreditCards(ctx, jwt, parkingID)
	if err != nil {
		return "", fmt.Errorf("credit cards: %w", err)
	}
	c, ok := model.PickCard(cs, p.now(), timeutil.Warsaw)
	if !ok {
		return "", fmt.Errorf("no usable card")
	}
	if c.Expired(p.now(), timeutil.Warsaw) {
		slog.Warn("card_expired", "last_four", c.LastFour, "valid_to", fmt.Sprintf("%02d.%d", c.ExpMonth, c.ExpYear))
	}
	return c.ID, nil
}

// Session returns a valid JWT for any service login, using the password
// stored under "PC"+login and the shared per-login session cache. No vehicle
// or card is resolved.
func (p *Preparer) Session(ctx context.Context, login string) (string, error) {
	p.mu.Lock()
	e := p.cache[login]
	if e == nil {
		e = &entry{}
		p.cache[login] = e
	}
	p.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := p.ensure(ctx, e, login, false); err != nil {
		return "", err
	}
	return e.sess.JWT, nil
}

// VerifyLogin checks only that login/password log in to the service.
func (p *Preparer) VerifyLogin(ctx context.Context, login, password string) error {
	if _, err := p.pc.Login(ctx, login, password); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	return nil
}

// Verify checks credentials, plate and card; used at registration.
func (p *Preparer) Verify(ctx context.Context, login, password, plate string) error {
	s, err := p.pc.Login(ctx, login, password)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	_, _, err = p.resolve(ctx, s.JWT, plate)
	return err
}

// Prepare builds the reservation Job for user u on day.
func (p *Preparer) Prepare(ctx context.Context, u model.User, day string) (model.Job, error) {
	return p.prepare(ctx, u, day, false)
}

// Quick is a Preparer for the monitor: a freed spot is booked on the cached
// session, vehicle and card without any call first; Warm keeps them fresh.
type Quick struct{ *Preparer }

// Prepare builds the Job from what is cached (reading what is missing).
func (q Quick) Prepare(ctx context.Context, u model.User, day string) (model.Job, error) {
	return q.prepare(ctx, u, day, true)
}

// Warm refreshes what Quick uses: the payment IP and, once they are older than
// resolveTTL, the vehicle and card. It does not hold up a concurrent Prepare;
// with nothing cached yet there is nothing to refresh.
func (p *Preparer) Warm(ctx context.Context, u model.User) {
	if u.IP == "" && p.PublicIP != nil {
		_, _ = p.PublicIP(ctx) // cached by the lookup; Prepare reports errors
	}
	p.mu.Lock()
	e := p.cache[u.Login]
	p.mu.Unlock()
	if e == nil {
		return
	}
	want := normPlate(u.Plate)
	e.mu.Lock()
	if e.vid == "" || e.plate != want || e.warming || p.now().Sub(e.resolved) < resolveTTL {
		e.mu.Unlock()
		return
	}
	e.warming = true
	jwt := e.sess.JWT
	e.mu.Unlock()
	vid, cid, err := p.resolve(ctx, jwt, u.Plate)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.warming = false
	if err != nil {
		slog.Warn("vehicle_card_refresh_failed", "login", u.Login, "err", err.Error())
		return
	}
	if e.plate == want {
		e.vid, e.cid, e.resolved = vid, cid, p.now()
	}
}

func (p *Preparer) prepare(ctx context.Context, u model.User, day string, quick bool) (model.Job, error) {
	start, end, err := timeutil.DayWindow(day)
	if err != nil {
		return model.Job{}, err
	}
	s, vid, cid, err := p.session(ctx, u.Login, u.Plate, quick)
	if err != nil {
		return model.Job{}, err
	}
	ip := u.IP
	if ip == "" {
		ip = p.detectIP(ctx)
	}
	return model.Job{Login: u.Login, JWT: s.JWT, VehicleID: vid, CardID: cid, IP: ip, Level: u.Level,
		ParkingID: p.parking(), Day: day, Start: start, End: end}, nil
}

// detectIP returns the detected public IP, or "" (with a warning) when there
// is no lookup or it fails; a failed lookup never fails the reservation.
func (p *Preparer) detectIP(ctx context.Context) string {
	if p.PublicIP == nil {
		slog.Warn("public_ip_lookup_failed", "err", "no lookup configured")
		return ""
	}
	ip, err := p.PublicIP(ctx)
	if err != nil {
		slog.Warn("public_ip_lookup_failed", "err", err.Error())
		return ""
	}
	return ip
}
