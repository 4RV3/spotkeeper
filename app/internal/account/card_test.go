package account

import (
	"context"
	"errors"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// A card added in the service's app is used within resolveTTL, without a new
// login; when the refresh fails the known vehicle and card are kept.
func TestPrepareNoticesNewCard(t *testing.T) {
	pc := newFake()
	pc.exp = time.Now().Add(1000 * time.Hour)
	old := model.Card{ID: "old", Status: 1, ClientHash: "h", ExpYear: 2026, ExpMonth: 12}
	pc.cs = []model.Card{old}
	p := NewPreparer(pc, &fakeSec{}, "P1")
	now := time.Now()
	p.now = func() time.Time { return now }
	card := func() string {
		t.Helper()
		j, err := p.Prepare(context.Background(), user, "2027-01-18")
		if err != nil {
			t.Fatal(err)
		}
		return j.CardID
	}
	if c := card(); c != "old" {
		t.Fatal(c)
	}
	pc.cs = []model.Card{{ID: "new", Status: 1, ClientHash: "h", ExpYear: 2099, ExpMonth: 1}}
	if c := card(); c != "old" {
		t.Fatalf("read again too soon: %s", c)
	}
	now = now.Add(resolveTTL)
	if c := card(); c != "new" {
		t.Fatalf("new card not noticed: %s", c)
	}
	now = now.Add(resolveTTL)
	pc.v2Err = errors.New("down")
	pc.vs = nil
	if c := card(); c != "new" {
		t.Fatalf("failed refresh lost the card: %s", c)
	}
	if pc.logins != 1 {
		t.Fatalf("%d logins", pc.logins)
	}
}
