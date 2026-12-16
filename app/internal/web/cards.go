package web

import (
	"fmt"
	"time"

	"spotkeeper/internal/model"
	"spotkeeper/internal/store"
	"spotkeeper/internal/timeutil"
)

// cardWarnDays is how long before the end of its validity a card is reported.
const cardWarnDays = 30

// seenCards are the payment cards as the service listed them during the last
// reservation or configuration check.
func (s *Server) seenCards() []model.Card {
	var l []model.Card
	s.seen(store.SeenCards, &l)
	return l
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
		return fmt.Sprintf("%s straciła ważność (%02d.%d), więc płatności za rezerwacje mogą się nie udać. Dodaj nową kartę w aplikacji serwisu, a potem uruchom „Sprawdź konfigurację”.", name, c.ExpMonth, c.ExpYear)
	}
	return fmt.Sprintf("%s traci ważność z końcem %02d.%d. Dodaj nową kartę w aplikacji serwisu; SpotKeeper sam na nią przejdzie, gdy obecna wygaśnie. To ostrzeżenie zniknie po „Sprawdź konfigurację” albo po następnej rezerwacji.", name, c.ExpMonth, c.ExpYear)
}
