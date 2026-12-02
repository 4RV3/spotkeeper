package cadence

import (
	"errors"
	"testing"
	"time"

	"spotkeeper/internal/timeutil"
)

func at(hm string) time.Time {
	t, err := timeutil.At("2026-12-02", hm)
	if err != nil {
		panic(err)
	}
	return t
}

func fixed(r float64) func() float64 { return func() float64 { return r } }

var plan = Plan{EverySec: 60, JitterPct: 20, Windows: []Window{
	{From: "07:00", To: "09:30", EverySec: 20, JitterPct: 25},
	{From: "22:00", To: "06:00", EverySec: 600, JitterPct: 0},
}}

// With windows the monitor checks only inside them.
func TestOpen(t *testing.T) {
	for hm, want := range map[string]bool{"06:59": false, "07:00": true, "09:30": false, "12:00": false, "22:00": true, "03:00": true} {
		if got := plan.Open(at(hm)); got != want {
			t.Errorf("%s: open %v", hm, got)
		}
	}
	if !(Plan{EverySec: 60}).Open(at("03:00")) {
		t.Error("a plan without windows is always open")
	}
}

// Closed: look again within a minute, or right at the window start.
func TestNextClosed(t *testing.T) {
	if d := plan.Next(at("12:00"), fixed(0.5)); d != ClosedRecheck {
		t.Errorf("closed wait %v", d)
	}
	if d := plan.Next(at("06:59").Add(20*time.Second), fixed(0.5)); d != 40*time.Second {
		t.Errorf("wait to the window start %v", d)
	}
}

func TestDescribe(t *testing.T) {
	for hm, want := range map[string]string{
		"08:00": "okno 07:00–09:30: sprawdzanie co ~20 s ±25%",
		"23:00": "okno 22:00–06:00: sprawdzanie co ~600 s",
		"12:00": "poza oknami czasowymi: monitor nie sprawdza, następne okno o 22:00",
	} {
		if got := plan.Describe(at(hm)); got != want {
			t.Errorf("%s: %q", hm, got)
		}
	}
	if got := (Plan{EverySec: 60, JitterPct: 20}).Describe(at("12:00")); got != "sprawdzanie przez całą dobę co ~60 s ±20%" {
		t.Error(got)
	}
}

func TestActive(t *testing.T) {
	for hm, want := range map[string]int{
		"06:59": 60, "07:00": 20, "09:29": 20, "09:30": 60, "21:59": 60, "22:00": 600, "23:59": 600, "00:00": 600, "05:59": 600, "06:00": 60,
	} {
		if every, _, _ := plan.Active(at(hm)); every != want {
			t.Errorf("%s: every %d, want %d", hm, every, want)
		}
	}
}

func TestNextJitterBounds(t *testing.T) {
	now := at("12:00")
	plan := Plan{EverySec: 60, JitterPct: 20}
	if d := plan.Next(now, fixed(0)); d != 48*time.Second {
		t.Errorf("low %v", d)
	}
	if d := plan.Next(now, fixed(0.5)); d != 60*time.Second {
		t.Errorf("mid %v", d)
	}
	if d := plan.Next(now, fixed(0.999999)); d != 72*time.Second {
		t.Errorf("high %v", d)
	}
}

func TestNextFloor(t *testing.T) {
	p := Plan{EverySec: 10, JitterPct: 50}
	if d := p.Next(at("12:00"), fixed(0)); d != 10*time.Second {
		t.Fatalf("below the floor: %v", d)
	}
}

// A wait inside a window is cut at the window end.
func TestNextCutAtBoundary(t *testing.T) {
	if d := plan.Next(at("05:58"), fixed(0.5)); d != 2*time.Minute {
		t.Fatalf("wait %v, want 2m (until 06:00)", d)
	}
	if d := plan.Next(at("09:29").Add(50*time.Second), fixed(0.5)); d != 10*time.Second {
		t.Fatalf("wait %v, want 10s (until 09:30)", d)
	}
}

func TestValidate(t *testing.T) {
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Plan{
		{EverySec: 5, JitterPct: 0},
		{EverySec: 4000, JitterPct: 0},
		{EverySec: 60, JitterPct: 60},
		{EverySec: 60, Windows: []Window{{From: "7:00", To: "09:00", EverySec: 20}}},
		{EverySec: 60, Windows: []Window{{From: "08:00", To: "08:00", EverySec: 20}}},
		{EverySec: 60, Windows: []Window{{From: "08:00", To: "09:00", EverySec: 1}}},
		{EverySec: 60, Windows: make([]Window, MaxWindows+1)},
	}
	for _, p := range bad {
		if err := p.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err %v", p, err)
		}
	}
}

func TestParseRoundTrip(t *testing.T) {
	p, err := Parse(plan.String())
	if err != nil || p.String() != plan.String() {
		t.Fatal(p, err)
	}
	if p, err := Parse(""); err != nil || p.EverySec != DefaultEvery {
		t.Fatal(p, err)
	}
	if p, err := Parse(`{"every":1}`); err == nil || p.EverySec != DefaultEvery {
		t.Fatal("invalid stored plan accepted", p)
	}
}
