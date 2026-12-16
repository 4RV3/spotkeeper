package main

import (
	"log/slog"
	"slices"
	"sync"
	"time"

	"spotkeeper/internal/model"
	"spotkeeper/internal/timeutil"
)

// cardBook keeps the payment cards from the latest answer of the service, which
// every reservation asks for after choosing a spot, as the mobile app does.
type cardBook struct {
	mu   sync.Mutex
	list []model.Card
	save func([]model.Card) error // for the panel's expiry warning
}

// Seen takes a new answer; saving does not hold up the reservation.
func (b *cardBook) Seen(cards []model.Card) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.list != nil && slices.Equal(b.list, cards) {
		return
	}
	b.list = append([]model.Card{}, cards...)
	pub := make([]model.Card, len(cards))
	for i, c := range cards {
		pub[i] = model.Card{Status: c.Status, LastFour: c.LastFour, ExpYear: c.ExpYear, ExpMonth: c.ExpMonth}
		if c.ClientHash != "" {
			pub[i].ClientHash = "seen" // the panel only needs to know it is usable
		}
	}
	go func() {
		if err := b.save(pub); err != nil {
			slog.Warn("cards_seen_save", "err", err.Error())
		}
	}()
}

// Pick returns the ID of the card to pay with now, "" when none is known.
func (b *cardBook) Pick() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, _ := model.PickCard(b.list, time.Now(), timeutil.Warsaw)
	return c.ID
}
