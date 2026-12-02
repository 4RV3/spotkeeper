package web

import (
	"net/url"
	"strings"
	"testing"

	"spotkeeper/internal/cadence"
)

func TestSaveMonitorPlan(t *testing.T) {
	e := newDEnv(t)
	w := e.do("POST", "/settings", settingsForm(url.Values{
		"mon_every": {"45"}, "mon_jitter": {"15"},
		"win_from": {"07:00", "22:00", ""}, "win_to": {"09:30", "06:00", ""},
		"win_every": {"20", "600", ""}, "win_jitter": {"25", "", ""},
	}))
	if !strings.Contains(w.Header().Get("Location"), "saved") {
		t.Fatal(w.Header().Get("Location"))
	}
	want := cadence.Plan{EverySec: 45, JitterPct: 15, Windows: []cadence.Window{
		{From: "07:00", To: "09:30", EverySec: 20, JitterPct: 25},
		{From: "22:00", To: "06:00", EverySec: 600},
	}}
	if got := e.st.settings.MonitorPlan; got.String() != want.String() {
		t.Fatalf("plan %s, want %s", got, want)
	}
	b := get(e, "/")
	for _, s := range []string{`name="mon_every" value="45"`, `name="win_from" value="22:00"`, `name="win_every" value="600"`, `id="mon-preview"`} {
		if !strings.Contains(b, s) {
			t.Errorf("page lacks %s", s)
		}
	}
	// two saved windows + one blank row for adding
	if n := strings.Count(b, `class="win-row"`); n != 3 {
		t.Errorf("%d window rows", n)
	}
}

func TestSaveMonitorPlanRejects(t *testing.T) {
	for name, v := range map[string]url.Values{
		"too fast":     {"mon_every": {"5"}},
		"jitter":       {"mon_every": {"60"}, "mon_jitter": {"80"}},
		"not a number": {"mon_every": {"abc"}},
		"bad time":     {"mon_every": {"60"}, "win_from": {"7:00"}, "win_to": {"09:00"}, "win_every": {"20"}},
		"same ends":    {"mon_every": {"60"}, "win_from": {"08:00"}, "win_to": {"08:00"}, "win_every": {"20"}},
		"no rate":      {"mon_every": {"60"}, "win_from": {"08:00"}, "win_to": {"09:00"}},
	} {
		e := newDEnv(t)
		before := e.st.settings.MonitorPlan.String()
		w := e.do("POST", "/settings", settingsForm(v))
		if !strings.Contains(w.Header().Get("Location"), "invalid_monitor") || e.st.settings.MonitorPlan.String() != before {
			t.Errorf("%s: %s, plan %s", name, w.Header().Get("Location"), e.st.settings.MonitorPlan)
		}
	}
}

// A form without the monitor fields keeps the stored plan.
func TestSettingsWithoutMonitorFieldsKeepPlan(t *testing.T) {
	e := newDEnv(t)
	e.st.settings.MonitorPlan = cadence.Plan{EverySec: 30, JitterPct: 5}
	e.do("POST", "/settings", settingsForm(nil))
	if e.st.settings.MonitorPlan.EverySec != 30 {
		t.Fatalf("plan lost: %+v", e.st.settings.MonitorPlan)
	}
}
