// Package cadence decides how long the monitor waits between availability checks:
// a base interval with random jitter, overridden inside daily time windows.
package cadence

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"spotkeeper/internal/timeutil"
)

// Limits of a Plan.
const (
	MinEverySec   = 10
	MaxEverySec   = 3600
	MaxJitterPct  = 50
	MaxWindows    = 6
	DefaultEvery  = 60
	DefaultJitter = 20
)

// Window is a daily period of checks between From and To (HH:MM, Europe/Warsaw).
// To earlier than From wraps past midnight (22:00–06:00).
type Window struct {
	From      string `json:"from"`
	To        string `json:"to"`
	EverySec  int    `json:"every"`
	JitterPct int    `json:"jitter"`
}

// Plan is the monitor's check cadence. Without windows it checks all day at the base
// rate; with windows it checks only inside them (the first one containing the moment
// wins) and the base rate is not used.
type Plan struct {
	EverySec  int      `json:"every"`
	JitterPct int      `json:"jitter"`
	Windows   []Window `json:"windows,omitempty"`
}

// Default is the cadence used until the user changes it.
func Default() Plan { return Plan{EverySec: DefaultEvery, JitterPct: DefaultJitter} }

var hmRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ErrInvalid wraps every validation error.
var ErrInvalid = errors.New("invalid monitor cadence")

func checkRate(every, jitter int) error {
	if every < MinEverySec || every > MaxEverySec {
		return fmt.Errorf("%w: interval %d s outside %d–%d", ErrInvalid, every, MinEverySec, MaxEverySec)
	}
	if jitter < 0 || jitter > MaxJitterPct {
		return fmt.Errorf("%w: jitter %d%% outside 0–%d", ErrInvalid, jitter, MaxJitterPct)
	}
	return nil
}

// Validate reports the first problem of p.
func (p Plan) Validate() error {
	if err := checkRate(p.EverySec, p.JitterPct); err != nil {
		return err
	}
	if len(p.Windows) > MaxWindows {
		return fmt.Errorf("%w: more than %d windows", ErrInvalid, MaxWindows)
	}
	for i, w := range p.Windows {
		if !hmRe.MatchString(w.From) || !hmRe.MatchString(w.To) || w.From == w.To {
			return fmt.Errorf("%w: window %d %q–%q", ErrInvalid, i+1, w.From, w.To)
		}
		if err := checkRate(w.EverySec, w.JitterPct); err != nil {
			return fmt.Errorf("window %d: %w", i+1, err)
		}
	}
	return nil
}

// Parse reads a stored plan; an empty string gives Default.
func Parse(s string) (Plan, error) {
	if s == "" {
		return Default(), nil
	}
	var p Plan
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return Default(), err
	}
	if err := p.Validate(); err != nil {
		return Default(), err
	}
	return p, nil
}

// String is the stored form of p.
func (p Plan) String() string {
	b, _ := json.Marshal(p)
	return string(b)
}

func minutes(hm string) int {
	h, _ := strconv.Atoi(hm[:2])
	m, _ := strconv.Atoi(hm[3:])
	return h*60 + m
}

// contains reports whether minute-of-day m falls in [From, To).
func (w Window) contains(m int) bool {
	f, t := minutes(w.From), minutes(w.To)
	if f < t {
		return m >= f && m < t
	}
	return m >= f || m < t // wraps past midnight
}

// Open reports whether checks run at now: always without windows, else only
// inside one.
func (p Plan) Open(now time.Time) bool {
	if len(p.Windows) == 0 {
		return true
	}
	_, _, w := p.Active(now)
	return w != nil
}

// ClosedRecheck is how often a closed plan is looked at again, so that a settings
// change or a window start is noticed without polling the service.
const ClosedRecheck = time.Minute

// Describe is a short Polish note of what applies at now, for the monitor log.
func (p Plan) Describe(now time.Time) string {
	if len(p.Windows) == 0 {
		return fmt.Sprintf("sprawdzanie przez całą dobę co ~%d s%s", p.EverySec, pct(p.JitterPct))
	}
	if every, jitter, w := p.Active(now); w != nil {
		return fmt.Sprintf("okno %s–%s: sprawdzanie co ~%d s%s", w.From, w.To, every, pct(jitter))
	}
	next := ""
	if b := p.nextBoundary(now); !b.IsZero() {
		next = ", następne okno o " + b.In(timeutil.Warsaw).Format("15:04")
	}
	return "poza oknami czasowymi: monitor nie sprawdza" + next
}

func pct(j int) string {
	if j == 0 {
		return ""
	}
	return fmt.Sprintf(" ±%d%%", j)
}

// Active returns the rate in force at now and the window giving it (nil: base).
func (p Plan) Active(now time.Time) (every, jitter int, w *Window) {
	l := now.In(timeutil.Warsaw)
	m := l.Hour()*60 + l.Minute()
	for i := range p.Windows {
		if p.Windows[i].contains(m) {
			return p.Windows[i].EverySec, p.Windows[i].JitterPct, &p.Windows[i]
		}
	}
	return p.EverySec, p.JitterPct, nil
}

// nextBoundary is the first window start or end strictly after now (zero: none).
func (p Plan) nextBoundary(now time.Time) time.Time {
	l := now.In(timeutil.Warsaw)
	var best time.Time
	for _, w := range p.Windows {
		for _, hm := range []string{w.From, w.To} {
			mm := minutes(hm)
			b := time.Date(l.Year(), l.Month(), l.Day(), mm/60, mm%60, 0, 0, timeutil.Warsaw)
			if !b.After(now) {
				b = b.AddDate(0, 0, 1)
			}
			if best.IsZero() || b.Before(best) {
				best = b
			}
		}
	}
	return best
}

// Next is the wait after a check started at now: the active interval scaled by
// 1±jitter (rnd returns [0,1)), at least MinEverySec, and cut at the next window
// boundary so a window starts and ends on time. Outside all windows it is the time
// to the next window start, at most ClosedRecheck.
func (p Plan) Next(now time.Time, rnd func() float64) time.Duration {
	if !p.Open(now) {
		d := ClosedRecheck
		if b := p.nextBoundary(now); !b.IsZero() && b.Sub(now) < d {
			d = max(b.Sub(now), time.Second)
		}
		return d
	}
	every, jitter, _ := p.Active(now)
	f := 1 + float64(jitter)/100*(2*rnd()-1)
	d := time.Duration(float64(every) * f * float64(time.Second)).Round(time.Second)
	if d < MinEverySec*time.Second {
		d = MinEverySec * time.Second
	}
	if b := p.nextBoundary(now); !b.IsZero() && now.Add(d).After(b) {
		d = b.Sub(now)
		if d < time.Second {
			d = time.Second
		}
	}
	return d
}
