package model

import "time"

// Card is a payment card.
type Card struct {
	ID         string
	Status     int
	ClientHash string
	LastFour   string
	// ExpYear and ExpMonth are the last month the card is valid; 0 = unknown.
	ExpYear, ExpMonth int
}

// Usable reports whether the service accepts the card for payments.
func (c Card) Usable() bool { return c.Status == 1 && c.ClientHash != "" }

// Expiry is the moment the card stops being valid (the start of the month after
// ExpMonth in loc); zero when the service gave no date.
func (c Card) Expiry(loc *time.Location) time.Time {
	if c.ExpYear == 0 || c.ExpMonth < 1 || c.ExpMonth > 12 {
		return time.Time{}
	}
	return time.Date(c.ExpYear, time.Month(c.ExpMonth)+1, 1, 0, 0, 0, 0, loc)
}

// Expired reports whether the card is past its date; an unknown date is not.
func (c Card) Expired(now time.Time, loc *time.Location) bool {
	e := c.Expiry(loc)
	return !e.IsZero() && !now.Before(e)
}

// PickCard returns the card to pay with: the first usable one that has not
// expired. When all usable cards are past their date the first of them is taken
// anyway (banks often keep a renewed card working under the old entry, and a
// reservation should not be lost over a date). false: no usable card.
func PickCard(cards []Card, now time.Time, loc *time.Location) (Card, bool) {
	var first *Card
	for i, c := range cards {
		if !c.Usable() {
			continue
		}
		if !c.Expired(now, loc) {
			return c, true
		}
		if first == nil {
			first = &cards[i]
		}
	}
	if first == nil {
		return Card{}, false
	}
	return *first, true
}
