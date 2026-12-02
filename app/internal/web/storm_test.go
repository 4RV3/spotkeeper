package web

import (
	"strings"
	"testing"
)

// The lightning switch sits in the topbar next to the theme toggle, and its
// script honours reduced motion and keeps the choice.
func TestStormToggle(t *testing.T) {
	e := newDEnv(t)
	b := get(e, "/")
	i, j := strings.Index(b, `id="storm-toggle"`), strings.Index(b, `id="theme-toggle"`)
	if i < 0 || j < 0 || i > j || !strings.Contains(b, `aria-pressed="true"`) {
		t.Fatal("storm toggle missing or misplaced")
	}
	js := e.do("GET", "/static/app.js", nil).Body.String()
	for _, want := range []string{"prefers-reduced-motion: reduce", "localStorage.setItem('storm'", "storm-flash"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}
