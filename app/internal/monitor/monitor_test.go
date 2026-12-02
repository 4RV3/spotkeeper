package monitor

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

type fake struct {
	mu       sync.Mutex
	mons     []model.Monitor
	free     map[string]int
	timeline int
	runs     []model.Job
	tasks    []model.Task
	notified int
	lastNote model.Result
	inactive []string
	block    chan struct{}
	status   string
	level    string
	already  bool
}

func (f *fake) ActiveMonitors(from, to string) ([]model.Monitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Monitor
	for _, m := range f.mons {
		if m.Active {
			out = append(out, m)
		}
	}
	return out, nil
}
func (f *fake) SetMonitorActive(l, d string, a bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inactive = append(f.inactive, l+"|"+d)
	for i := range f.mons {
		if f.mons[i].Login == l && f.mons[i].Day == d {
			f.mons[i].Active = a
		}
	}
	return nil
}
func (f *fake) DeactivateMonitorsBefore(string) error { return nil }
func (f *fake) GetUser(l string) (model.User, error) {
	return model.User{Login: l, Level: f.level}, nil
}
func (f *fake) UpsertTask(t model.Task) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks = append(f.tasks, t)
	return nil
}
func (f *fake) Prepare(_ context.Context, u model.User, day string) (model.Job, error) {
	return model.Job{Login: u.Login, Day: day, JWT: "jwt", Level: u.Level}, nil
}
func (f *fake) Timeline(_ context.Context, _, _ string, start time.Time) ([]model.DayFree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.timeline++
	var out []model.DayFree
	for d, n := range f.free {
		out = append(out, model.DayFree{Day: d, Free: n})
	}
	return out, nil
}
func (f *fake) Run(_ context.Context, j model.Job) model.Result {
	f.mu.Lock()
	f.runs = append(f.runs, j)
	b := f.block
	st := f.status
	already := f.already
	f.mu.Unlock()
	if b != nil {
		<-b
	}
	if st == "" {
		st = model.StatusPaid
	}
	return model.Result{Status: st, SpotID: "s1", Attempts: 1, AlreadyBooked: already}
}
func (f *fake) Result(_ context.Context, _, _ string, r model.Result) {
	f.mu.Lock()
	f.notified++
	f.lastNote = r
	f.mu.Unlock()
}

var now = time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)

func mk(f *fake) *Monitor {
	return NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
}

func TestTickRunsPaid(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if len(f.runs) != 1 || f.runs[0].Day != "2026-10-26" || !f.runs[0].NotBefore.Equal(now) {
		t.Fatalf("runs %+v", f.runs)
	}
	if len(f.inactive) != 1 || f.notified != 1 || len(f.tasks) != 1 || f.tasks[0].Kind != model.KindPast {
		t.Fatal("paid handling wrong")
	}
}

// A monitored day takes a spot on any level; the user's level only applies to the 11:00 run.
func TestMonitorIgnoresUserLevel(t *testing.T) {
	f := &fake{level: "podziemny", mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if len(f.runs) != 1 || f.runs[0].Level != "" {
		t.Fatalf("monitor job must not filter by level: %+v", f.runs)
	}
}

func TestFailedStaysActive(t *testing.T) {
	f := &fake{status: model.StatusFailed, mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	m.Tick(context.Background(), now)
	m.Wait()
	// a failure keeps the monitor active, stores the task and tells the user
	if len(f.inactive) != 0 || f.notified != 1 || len(f.tasks) != 1 {
		t.Fatal("failed handling wrong")
	}
}

func TestNoDuplicateRun(t *testing.T) {
	f := &fake{block: make(chan struct{}), mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	m.Tick(context.Background(), now)
	m.Tick(context.Background(), now)
	close(f.block)
	m.Wait()
	if len(f.runs) != 1 {
		t.Fatalf("runs=%d", len(f.runs))
	}
}

func TestLimitToFree(t *testing.T) {
	f := &fake{mons: []model.Monitor{
		{Login: "a", Day: "2026-10-26", Active: true},
		{Login: "b", Day: "2026-10-26", Active: true},
		{Login: "c", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	m.Tick(context.Background(), now)
	m.Wait()
	if len(f.runs) != 1 {
		t.Fatalf("runs=%d", len(f.runs))
	}
}

func TestOnlyNeededWeeks(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-25", Active: true}}, free: map[string]int{}}
	m := mk(f)
	m.Tick(context.Background(), now)
	m.Wait()
	if f.timeline != 1 {
		t.Fatalf("timeline=%d", f.timeline)
	}
	f.mons = append(f.mons, model.Monitor{Login: "a", Day: "2026-11-10", Active: true})
	m.Tick(context.Background(), now)
	m.Wait()
	if f.timeline != 3 {
		t.Fatalf("timeline=%d", f.timeline)
	}
}

type badFirst struct{ *fake }

func (b badFirst) Prepare(ctx context.Context, u model.User, day string) (model.Job, error) {
	if u.Login == "bad" {
		return model.Job{}, context.DeadlineExceeded
	}
	return b.fake.Prepare(ctx, u, day)
}

func TestBrokenAccountDoesNotBlockMonitoringJWT(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "bad", Day: "2026-10-26", Active: true},
		{Login: "ok", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := NewMonitor(f, badFirst{f}, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if f.timeline == 0 {
		t.Fatal("no timeline call")
	}
}

func TestNoMonitorsNoCalls(t *testing.T) {
	f := &fake{}
	m := mk(f)
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if f.timeline != 0 || len(f.runs) != 0 {
		t.Fatal("unexpected calls")
	}
}

func TestMonitorLogsFreeDay(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	var buf bytes.Buffer
	m := mk(f)
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	out := buf.String()
	if !strings.Contains(out, `"msg":"monitor_free_day"`) || !strings.Contains(out, `"free":1`) ||
		!strings.Contains(out, `"launched":1`) || !strings.Contains(out, `"day":"2026-10-26"`) {
		t.Fatal(out)
	}
}

func TestMonitorNoFreeNoLog(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{}}
	var buf bytes.Buffer
	m := mk(f)
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	_ = m.Tick(context.Background(), now)
	if strings.Contains(buf.String(), "monitor_free_day") {
		t.Fatal(buf.String())
	}
}

type errTick struct{ *fake }

func (errTick) DeactivateMonitorsBefore(string) error { return errors.New("db down") }

func TestMonitorTickErrorNotSpammed(t *testing.T) {
	f := &fake{}
	var buf bytes.Buffer
	m := NewMonitor(errTick{f}, f, f, f, f, MonitorConfig{Interval: time.Millisecond, ParkingID: "p", AheadDays: 28})
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_ = m.Loop(ctx)
	if n := strings.Count(buf.String(), "monitor_tick_error"); n != 1 {
		t.Fatalf("logged %d times", n)
	}
}

// slowTL blocks Timeline for d and tracks concurrency.
type slowTL struct {
	*fake
	d        time.Duration
	cur, max int
	calls    int
	errNext  bool
	err      error // returned instead of "boom" when set
}

func (s *slowTL) Timeline(ctx context.Context, jwt, p string, start time.Time) ([]model.DayFree, error) {
	s.mu.Lock()
	s.cur++
	s.calls++
	if s.cur > s.max {
		s.max = s.cur
	}
	e := s.errNext
	s.errNext = false
	s.mu.Unlock()
	time.Sleep(s.d)
	s.mu.Lock()
	s.cur--
	s.mu.Unlock()
	if e {
		if s.err != nil {
			return nil, s.err
		}
		return nil, errors.New("boom")
	}
	return s.fake.Timeline(ctx, jwt, p, start)
}

func TestTicksDoNotOverlap(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	iv := 20 * time.Millisecond
	s := &slowTL{fake: f, d: iv * 5 / 2}
	m := NewMonitor(f, f, s, f, f, MonitorConfig{Interval: iv, ParkingID: "p", AheadDays: 28})
	ctx, cancel := context.WithTimeout(context.Background(), 4*iv)
	defer cancel()
	_ = m.Loop(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.max != 1 {
		t.Fatalf("max in flight %d", s.max)
	}
	if s.calls < 1 || s.calls > 2 {
		t.Fatalf("calls %d", s.calls)
	}
}

type jwtPrep struct {
	*fake
	jwt   string
	calls int
}

func (p *jwtPrep) Prepare(ctx context.Context, u model.User, day string) (model.Job, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	j, _ := p.fake.Prepare(ctx, u, day)
	j.JWT = p.jwt
	return j, nil
}

func mkJWT(exp time.Time) string {
	pl := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return "h." + pl + ".s"
}

func TestMonitoringJWTCached(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	p := &jwtPrep{fake: f, jwt: mkJWT(time.Now().Add(time.Hour))}
	m := NewMonitor(f, p, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	for i := 0; i < 10; i++ {
		if err := m.Tick(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	if p.calls != 1 {
		t.Fatalf("prepare calls %d", p.calls)
	}
}

func TestRePrepareNearExpiry(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	p := &jwtPrep{fake: f, jwt: mkJWT(time.Now().Add(2 * time.Minute))}
	m := NewMonitor(f, p, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	_ = m.Tick(context.Background(), now)
	_ = m.Tick(context.Background(), now)
	if p.calls != 2 {
		t.Fatalf("prepare calls %d", p.calls)
	}
}

func TestRePrepareAfterTimelineError(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	p := &jwtPrep{fake: f, jwt: mkJWT(time.Now().Add(time.Hour))}
	s := &slowTL{fake: f, errNext: true, err: &model.APIError{HTTPStatus: 401, Message: "http 401"}}
	m := NewMonitor(f, p, s, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	if err := m.Tick(context.Background(), now); err == nil {
		t.Fatal("want error")
	}
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 {
		t.Fatalf("prepare calls %d", p.calls)
	}
}

func TestTimelineTimeoutKeepsJWT(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	p := &jwtPrep{fake: f, jwt: mkJWT(time.Now().Add(time.Hour))}
	s := &slowTL{fake: f, errNext: true, err: context.DeadlineExceeded}
	m := NewMonitor(f, p, s, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	if err := m.Tick(context.Background(), now); err == nil {
		t.Fatal("want error")
	}
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 {
		t.Fatalf("prepare calls %d", p.calls)
	}
}

func TestCallTimeout(t *testing.T) {
	for _, c := range []struct{ iv, want time.Duration }{
		{time.Minute, 10 * time.Second},
		{0, 10 * time.Second},
		{time.Second, 3 * time.Second},
	} {
		m := NewMonitor(nil, nil, nil, nil, nil, MonitorConfig{Interval: c.iv})
		if got := m.callTimeout(); got != c.want {
			t.Errorf("interval %v: got %v want %v", c.iv, got, c.want)
		}
	}
}

func TestFreeDayLoggedOnlyOnLaunch(t *testing.T) {
	f := &fake{block: make(chan struct{}), mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	var buf bytes.Buffer
	m := mk(f)
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	for i := 0; i < 5; i++ {
		_ = m.Tick(context.Background(), now)
	}
	close(f.block)
	m.Wait()
	if n := strings.Count(buf.String(), "monitor_free_day"); n != 1 {
		t.Fatalf("logged %d times: %s", n, buf.String())
	}
}
