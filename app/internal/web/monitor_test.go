package web

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// newDEnv's clock is 2026-10-24 12:00 Warsaw (after the 11:00 release) with 7 days
// ahead below: days 2026-10-24 .. 2026-10-31 are open for booking.
func monEnv(t *testing.T) *dEnv {
	e := newDEnv(t)
	e.st.settings.AheadDays = 7
	return e
}

func TestAddMonitor(t *testing.T) {
	e := monEnv(t)
	w := e.do("POST", "/monitors", url.Values{"day": {"2026-10-31"}, "m": {"2026-10"}})
	if loc := w.Header().Get("Location"); w.Code != 303 || !strings.Contains(loc, "mon_added") || !strings.Contains(loc, "m=2026-10") {
		t.Fatal(w.Code, loc)
	}
	if !e.st.mons["2026-10-31"] {
		t.Fatal("monitor not saved")
	}
	b := get(e, "/?m=2026-10")
	if !strings.Contains(b, `badge monitor`) || !strings.Contains(b, `action="/monitors/delete"`) {
		t.Fatal("watched day not shown")
	}
	w = e.do("POST", "/monitors/delete", url.Values{"day": {"2026-10-31"}})
	if !strings.Contains(w.Header().Get("Location"), "mon_removed") || e.st.mons["2026-10-31"] {
		t.Fatal("monitor not removed", w.Header().Get("Location"))
	}
}

func TestAddMonitorRejects(t *testing.T) {
	e := monEnv(t)
	e.st.tasks = []model.Task{{Day: "2026-10-26", Kind: model.KindFuture, Status: model.StatusPaid}}
	for day, code := range map[string]string{
		"2026-10-23": "mon_range",  // past
		"2026-11-01": "mon_early",  // not open yet
		"2026-11-20": "mon_range",  // far ahead
		"2026-02-30": "mon_bad",    // invalid date
		"2026-10-26": "mon_booked", // already paid
	} {
		w := e.do("POST", "/monitors", url.Values{"day": {day}})
		if !strings.Contains(w.Header().Get("Location"), code) {
			t.Errorf("%s: %s, want %s", day, w.Header().Get("Location"), code)
		}
	}
	if len(e.st.mons) != 0 {
		t.Fatal("saved a rejected monitor", e.st.mons)
	}
}

func TestMonitorCells(t *testing.T) {
	e := monEnv(t)
	e.st.tasks = []model.Task{{Day: "2026-10-26", Kind: model.KindFuture, Status: model.StatusPaid}}
	b := get(e, "/?m=2026-10")
	cell := func(day string) string { return cellOf(t, b, day) }
	if c := cell("2026-10-23"); strings.Contains(c, "/monitors") {
		t.Error("past day offers a monitor")
	}
	if c := cell("2026-10-24"); !strings.Contains(c, `action="/monitors"`) {
		t.Error("today is not offered")
	}
	if c := cell("2026-10-26"); strings.Contains(c, `action="/monitors"`) {
		t.Error("paid day offers a monitor")
	}
	if c := cell("2026-10-31"); !strings.Contains(c, `action="/monitors"`) {
		t.Error("last open day is not offered")
	}
	// opens tomorrow (after today's release), so no "od 11:00" label today
	b = get(e, "/?m=2026-11")
	if c := cell("2026-11-01"); strings.Contains(c, "/monitors") || strings.Contains(c, `class="opens"`) {
		t.Error("day not open yet:", c)
	}
}

// Before the release time the furthest day is not open yet: it shows "od 11:00".
func TestMonitorOpensLabel(t *testing.T) {
	e := monEnv(t)
	e.srv.d.Now = func() time.Time { return time.Date(2026, 10, 24, 7, 0, 0, 0, time.UTC) } // 09:00 Warsaw
	b := get(e, "/?m=2026-10")
	c := cellOf(t, b, "2026-10-31")
	if !strings.Contains(c, `class="opens"`) || !strings.Contains(c, "od 11:00") || strings.Contains(c, `action="/monitors"`) {
		t.Fatal(c)
	}
	w := e.do("POST", "/monitors", url.Values{"day": {"2026-10-31"}})
	if !strings.Contains(w.Header().Get("Location"), "mon_early") {
		t.Fatal(w.Header().Get("Location"))
	}
}

// cellOf cuts one calendar cell (up to the next one) out of a dashboard page.
func cellOf(t *testing.T, b, day string) string {
	t.Helper()
	i := strings.Index(b, `data-day="`+day+`"`)
	if i < 0 {
		t.Fatalf("no cell %s", day)
	}
	j := strings.Index(b[i+1:], "data-day=")
	if j < 0 {
		j = len(b) - i - 1
	}
	return b[i : i+1+j]
}

func TestMonitorLogTab(t *testing.T) {
	e := monEnv(t)
	b := get(e, "/")
	if !strings.Contains(b, `id="panel-monlog"`) || !strings.Contains(b, "Brak wpisów") {
		t.Fatal("empty monitor log tab missing")
	}
	e.do("POST", "/monitors", url.Values{"day": {"2026-10-31"}})
	at := time.Date(2026, 10, 24, 9, 0, 0, 0, time.UTC)
	e.st.events = append([]model.MonitorEvent{{At: at, LastAt: at.Add(65 * time.Minute), Count: 12, Level: "info", Text: "Sprawdzono wolne miejsca — 31.10: 0"}}, e.st.events...)
	b = get(e, "/")
	for _, want := range []string{
		`class="ml-info"`, "Dodano monitor dnia 31.10.2026",
		"Sprawdzono wolne miejsca — 31.10: 0", "×12 · 11:00–12:05", "24.10 12:05:00",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("monitor log lacks %q", want)
		}
	}
	e.do("POST", "/monitors/delete", url.Values{"day": {"2026-10-31"}})
	if !strings.Contains(get(e, "/"), "Usunięto monitor dnia 31.10.2026") {
		t.Error("removal not logged")
	}
}

// A reservation whose payment was not confirmed is still a reservation: it
// counts as booked and cannot be monitored.
func TestUnconfirmedIsBooked(t *testing.T) {
	e := monEnv(t)
	e.st.tasks = []model.Task{{Day: "2026-10-28", Kind: model.KindFuture, Status: model.StatusUnconfirmed}}
	b := get(e, "/?m=2026-10")
	if c := cellOf(t, b, "2026-10-28"); strings.Contains(c, `action="/monitors"`) || !strings.Contains(c, "zarezerwowane (płatność niepotwierdzona)") {
		t.Fatal(c)
	}
	if !strings.Contains(b, "najbliższy: <strong>2026-10-28</strong>") {
		t.Fatal("not counted as booked")
	}
	w := e.do("POST", "/monitors", url.Values{"day": {"2026-10-28"}})
	if !strings.Contains(w.Header().Get("Location"), "mon_booked") || len(e.st.mons) != 0 {
		t.Fatal(w.Header().Get("Location"))
	}
}
