package web

import (
	"net/url"
	"strings"
	"testing"

	"spotkeeper/internal/model"
)

func TestSaveReserveTimeout(t *testing.T) {
	e := newDEnv(t)
	for _, bad := range []string{"", "4", "61", "x", "7.5"} {
		w := e.do("POST", "/settings", settingsForm(url.Values{"reserve_timeout": {bad}}))
		if !strings.Contains(w.Header().Get("Location"), "invalid_timeout") || e.st.settings.ReserveTimeoutSec != 0 {
			t.Fatalf("accepted %q", bad)
		}
	}
	w := e.do("POST", "/settings", settingsForm(url.Values{"reserve_timeout": {"25"}}))
	if !strings.Contains(w.Header().Get("Location"), "saved") || e.st.settings.ReserveTimeoutSec != 25 {
		t.Fatal(w.Header().Get("Location"), e.st.settings.ReserveTimeoutSec)
	}
	if !strings.Contains(get(e, "/"), `name="reserve_timeout" value="25"`) {
		t.Fatal("field not rendered")
	}
}

// A form without a level (the removed "any") saves the service's random spot.
func TestSaveEmptyLevelMeansServiceRandom(t *testing.T) {
	e := newDEnv(t)
	e.do("POST", "/settings", settingsForm(url.Values{"level": {""}}))
	if l := e.st.users[testLogin].Level; l != model.LevelServiceRandom {
		t.Fatalf("level %q", l)
	}
}
