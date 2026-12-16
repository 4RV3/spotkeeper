package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"spotkeeper/internal/model"
	"spotkeeper/internal/timeutil"
)

const (
	cardsTTL     = 10 * time.Minute
	cardsErrTTL  = time.Minute
	cardsTimeout = 5 * time.Second
	// cardWarnDays is how long before the end of its validity a card is reported.
	cardWarnDays = 30
)

type cardsCache struct {
	list  []model.Card
	until time.Time
}

// cards returns the payment cards, cached for 10 minutes (a failure, as an
// empty list, for a minute).
func (s *Server) cards(r *http.Request) []model.Card {
	if s.d.Cards == nil {
		return nil
	}
	now := s.d.Now()
	s.cacheMu.Lock()
	c := s.cardsC
	s.cacheMu.Unlock()
	if now.Before(c.until) {
		return c.list
	}
	ctx, cancel := context.WithTimeout(r.Context(), cardsTimeout)
	defer cancel()
	list, err := s.d.Cards(ctx)
	c = cardsCache{list: list, until: now.Add(cardsTTL)}
	if err != nil {
		slog.Warn("cards_list_failed", "err", err.Error())
		c = cardsCache{until: now.Add(cardsErrTTL)}
	}
	s.cacheMu.Lock()
	s.cardsC = c
	s.cacheMu.Unlock()
	return c.list
}

// cardWarning is the panel's warning about the payment card ("" = none): it is
// past its date, or ends within cardWarnDays with no other card to take over.
func cardWarning(cards []model.Card, now time.Time) string {
	soon := now.AddDate(0, 0, cardWarnDays)
	if c, ok := model.PickCard(cards, soon, timeutil.Warsaw); !ok || !c.Expired(soon, timeutil.Warsaw) {
		return ""
	}
	c, _ := model.PickCard(cards, now, timeutil.Warsaw)
	name := "Karta płatnicza"
	if c.LastFour != "" {
		name += " …" + c.LastFour
	}
	if c.Expired(now, timeutil.Warsaw) {
		return fmt.Sprintf("%s straciła ważność (%02d.%d), więc płatności za rezerwacje mogą się nie udać. Dodaj nową kartę w aplikacji serwisu.", name, c.ExpMonth, c.ExpYear)
	}
	return fmt.Sprintf("%s traci ważność z końcem %02d.%d. Dodaj nową kartę w aplikacji serwisu; SpotKeeper sam na nią przejdzie, gdy obecna wygaśnie.", name, c.ExpMonth, c.ExpYear)
}
