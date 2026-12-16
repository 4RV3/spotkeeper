package web

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

func TestCardWarning(t *testing.T) {
	old := model.Card{ID: "a", Status: 1, ClientHash: "h", LastFour: "1234", ExpYear: 2026, ExpMonth: 12}
	fresh := model.Card{ID: "b", Status: 1, ClientHash: "h", ExpYear: 2029, ExpMonth: 1}
	at := func(m time.Month, d int, y int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		name  string
		cards []model.Card
		now   time.Time
		want  string
	}{
		{"long before", []model.Card{old}, at(11, 20, 2026), ""},
		{"soon", []model.Card{old}, at(12, 16, 2026), "…1234 traci ważność z końcem 12.2026"},
		{"expired", []model.Card{old}, at(1, 2, 2027), "…1234 straciła ważność (12.2026)"},
		{"another card takes over", []model.Card{old, fresh}, at(12, 16, 2026), ""},
		{"no date", []model.Card{{ID: "c", Status: 1, ClientHash: "h"}}, at(12, 16, 2026), ""},
		{"no cards", nil, at(12, 16, 2026), ""},
	} {
		got := cardWarning(c.cards, c.now)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// The warning is on the dashboard, the list is cached and a failure is quiet.
func TestDashboardCardWarning(t *testing.T) {
	e := newDEnv(t) // 2026-10-24
	calls := 0
	var fail error
	e.srv.d.Cards = func(context.Context) ([]model.Card, error) {
		calls++
		return []model.Card{{ID: "a", Status: 1, ClientHash: "h", LastFour: "1234", ExpYear: 2026, ExpMonth: 10}}, fail
	}
	get(e, "/")
	if b := get(e, "/"); !strings.Contains(b, "…1234 traci ważność z końcem 10.2026") || calls != 1 {
		t.Fatalf("calls %d, warning shown: %v", calls, strings.Contains(b, "traci ważność"))
	}
	e.srv.cardsC = cardsCache{}
	fail = errors.New("down")
	if b := get(e, "/"); strings.Contains(b, "traci ważność") {
		t.Fatal("warning from a failed lookup")
	}
}
