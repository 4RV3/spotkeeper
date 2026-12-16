package model

import (
	"testing"
	"time"
)

func TestPickCard(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	old := Card{ID: "old", Status: 1, ClientHash: "h", ExpYear: 2026, ExpMonth: 12}
	older := Card{ID: "older", Status: 1, ClientHash: "h", ExpYear: 2026, ExpMonth: 3}
	fresh := Card{ID: "fresh", Status: 1, ClientHash: "h", ExpYear: 2029, ExpMonth: 5}
	unknown := Card{ID: "unknown", Status: 1, ClientHash: "h"}
	off := Card{ID: "off", Status: 0, ClientHash: "h", ExpYear: 2030, ExpMonth: 1}
	lastMoment := time.Date(2026, 12, 31, 23, 59, 59, 0, loc)
	newYear := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	for _, c := range []struct {
		name  string
		cards []Card
		now   time.Time
		want  string
	}{
		{"valid through the last day", []Card{old, fresh}, lastMoment, "old"},
		{"expired is skipped", []Card{old, fresh}, newYear, "fresh"},
		{"unknown date counts as valid", []Card{old, unknown}, newYear, "unknown"},
		{"inactive is never taken", []Card{off, old}, newYear, "old"},
		{"all expired: the first", []Card{older, old}, newYear, "older"},
		{"none", []Card{off}, newYear, ""},
	} {
		if got, ok := PickCard(c.cards, c.now, loc); got.ID != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q %v", c.name, got.ID, ok)
		}
	}
}
