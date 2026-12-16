package main

import (
	"testing"
	"time"

	"spotkeeper/internal/model"
)

func TestCardBook(t *testing.T) {
	saved := make(chan []model.Card, 4)
	b := &cardBook{save: func(l []model.Card) error { saved <- l; return nil }}
	if b.Pick() != "" {
		t.Fatal("a card before any list")
	}
	old := model.Card{ID: "old", Status: 1, ClientHash: "h1", LastFour: "1111", ExpYear: 2020, ExpMonth: 1}
	fresh := model.Card{ID: "new", Status: 1, ClientHash: "h2", LastFour: "2222", ExpYear: 2099, ExpMonth: 1}
	b.Seen([]model.Card{old, fresh})
	b.Seen([]model.Card{old, fresh}) // unchanged: not saved again
	if b.Pick() != "new" {
		t.Fatal(b.Pick())
	}
	select {
	case l := <-saved:
		if len(l) != 2 || l[0].ID != "" || l[0].ClientHash != "seen" || l[1].LastFour != "2222" {
			t.Fatalf("saved %+v", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not saved")
	}
	time.Sleep(20 * time.Millisecond)
	if len(saved) != 0 {
		t.Fatal("saved an unchanged list")
	}
}
