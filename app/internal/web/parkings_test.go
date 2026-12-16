package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"spotkeeper/internal/model"
)

const (
	guidA = "aaaaaaaa-1111-2222-3333-444444444444"
	guidB = "bbbbbbbb-1111-2222-3333-444444444444"
)

var testParkings = []model.Parking{
	{ID: guidB, Name: "Zielony Parking", City: "Testowo", Street: "Probna 2"},
	{ID: guidA, Name: "Parking Testowy", City: "Przykladowo", Street: "Wzorcowa 10"},
}

// newPEnv is a dashboard env with the parking and level sources wired in.
func newPEnv(t *testing.T, calls *[2]int, levels []string, levelsErr error) *dEnv {
	e := newDEnv(t)
	e.srv.d.Parkings = func(context.Context) ([]model.Parking, error) {
		calls[0]++
		return testParkings, nil
	}
	e.srv.d.Levels = func(_ context.Context, id string) ([]string, error) {
		calls[1]++
		return levels, levelsErr
	}
	return e
}

// refresh clicks the refresh button the way the script does.
func (e *dEnv) refresh(parking string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/settings/refresh", strings.NewReader(url.Values{"parking_id": {parking}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Opening pages never asks the service; only the button does, and its answer
// is then shown everywhere.
func TestOnlyRefreshAsksTheService(t *testing.T) {
	var calls [2]int
	e := newPEnv(t, &calls, []string{"Poziom A", "Poziom B"}, nil)
	e.st.settings.ParkingID = guidB
	for range 3 {
		e.get("/", true)
		e.get("/settings/levels?parking="+guidB, true)
		e.get("/check", true)
		e.get("/pomoc", true)
	}
	if calls != [2]int{} {
		t.Fatalf("pages asked the service: %v", calls)
	}
	b := get(e, "/")
	// its own form: Enter in a settings field must save, not ask the service
	if !strings.Contains(b, `id="refresh-service" form="refresh-form"`) || !strings.Contains(b, "Lista nie była jeszcze pobrana") ||
		!strings.Contains(b, `<option value="`+guidB+`" selected>`+guidB+`</option>`) {
		t.Fatal("nothing saved yet: button, note or stored parking missing")
	}
	w := e.refresh(guidB)
	if w.Code != 200 || calls != [2]int{1, 1} || !strings.Contains(w.Body.String(), `"levels":["Poziom A","Poziom B"]`) ||
		!strings.Contains(w.Body.String(), `{"id":"`+guidB+`","label":"Zielony Parking — Testowo, Probna 2","selected":true}`) {
		t.Fatal(w.Code, calls, w.Body.String())
	}
	b = get(e, "/")
	a := strings.Index(b, `<option value="`+guidA+`">Parking Testowy — Przykladowo, Wzorcowa 10</option>`)
	z := strings.Index(b, `<option value="`+guidB+`" selected>Zielony Parking — Testowo, Probna 2</option>`)
	if a < 0 || z < 0 || a > z || !strings.Contains(b, `<option value="Poziom A">`) || calls != [2]int{1, 1} {
		t.Fatalf("picker wrong (a=%d z=%d) calls=%v", a, z, calls)
	}
}

func TestRefreshErrorsAndFallback(t *testing.T) {
	var calls [2]int
	e := newPEnv(t, &calls, []string{"Poziom A"}, nil)
	if w := e.get("/settings/refresh", true); w.Code != 405 && w.Code != 404 {
		t.Fatalf("GET refreshes: %d", w.Code)
	}
	// without the script: a redirect back with a message
	e.st.settings.ParkingID = guidA
	if w := e.do("POST", "/settings/refresh", nil); !strings.Contains(w.Header().Get("Location"), "msg=refreshed") {
		t.Fatal(w.Code, w.Header())
	}
	// no free spot now: the known levels stay
	e.srv.d.Levels = func(context.Context, string) ([]string, error) { return nil, nil }
	if w := e.refresh(guidA); !strings.Contains(w.Body.String(), `"levels":["Poziom A"]`) {
		t.Fatal(w.Body.String())
	}
	// a failure changes nothing
	e.srv.d.Parkings = func(context.Context) ([]model.Parking, error) { return nil, errors.New("down") }
	if w := e.refresh(guidA); w.Code != http.StatusBadGateway {
		t.Fatal(w.Code)
	}
	if w := e.do("POST", "/settings/refresh", nil); !strings.Contains(w.Header().Get("Location"), "refresh_failed") {
		t.Fatal(w.Header())
	}
	if b := get(e, "/"); !strings.Contains(b, "Parking Testowy") || !strings.Contains(b, `name="parking_id_manual"`) {
		t.Fatal("saved list lost")
	}
	// another site cannot trigger it
	r := httptest.NewRequest("POST", "/settings/refresh", nil)
	r.Header.Set("Origin", "https://evil.example")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site refresh: %d", w.Code)
	}
}

func TestManualParkingOverridesPicker(t *testing.T) {
	e := newDEnv(t)
	w := e.do("POST", "/settings", settingsForm(url.Values{"parking_id": {guidA}, "parking_id_manual": {guidB}}))
	if !strings.Contains(w.Header().Get("Location"), "saved") || e.st.settings.ParkingID != guidB {
		t.Fatal(w.Header(), e.st.settings)
	}
	w = e.do("POST", "/settings", settingsForm(url.Values{"parking_id": {guidA}, "parking_id_manual": {"nope"}}))
	if !strings.Contains(w.Header().Get("Location"), "invalid_parking") || e.st.settings.ParkingID != guidB {
		t.Fatal(w.Header(), e.st.settings)
	}
	w = e.do("POST", "/settings", settingsForm(url.Values{"parking_id": {guidA}, "parking_id_manual": {""}}))
	if e.st.settings.ParkingID != guidA {
		t.Fatal(e.st.settings)
	}
}

func TestSettingsStoreExactLevel(t *testing.T) {
	e := newDEnv(t)
	w := e.do("POST", "/settings", settingsForm(url.Values{"level": {"Poziom -1 (garaż)"}}))
	if !strings.Contains(w.Header().Get("Location"), "saved") || e.st.users[testLogin].Level != "Poziom -1 (garaż)" {
		t.Fatal(w.Header(), e.st.users[testLogin])
	}
	b := e.do("GET", "/", nil).Body.String()
	if !strings.Contains(b, `<option value="Poziom -1 (garaż)" selected>`) {
		t.Fatal("stored level not preselected")
	}
}

func (e *dEnv) get(path string, withCookie bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if withCookie {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestLevelsEndpoint(t *testing.T) {
	var calls [2]int
	e := newPEnv(t, &calls, []string{"Poziom A", "Poziom B"}, nil)
	if w := e.get("/settings/levels?parking="+guidA, false); w.Code != http.StatusSeeOther {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	if w := e.get("/settings/levels?parking=nope", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	body := func(p string) string {
		return strings.TrimSpace(e.get("/settings/levels?parking="+p, true).Body.String())
	}
	if b := body(guidA); b != `{"levels":[]}` {
		t.Fatal(b)
	}
	e.refresh(guidA)
	if b := body(guidA); b != `{"levels":["Poziom A","Poziom B"]}` {
		t.Fatal(b)
	}
	if b := body(guidB); b != `{"levels":[]}` {
		t.Fatalf("levels are per parking: %s", b)
	}
}
