package engine

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// runLogged runs one job whose first reservation fails with first and returns
// the panel log and the structured log.
func runLogged(t *testing.T, first error) (string, string) {
	t.Helper()
	a := &fakeAPI{spots: spots3, status: 2, reserveFn: func(n int, _, _ string) (string, error) {
		if n == 0 {
			return "", first
		}
		return "R1", nil
	}}
	e := newEng(a, &fakeTok{}, cfg(), NewClaims())
	e.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	var buf bytes.Buffer
	e.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	var mu sync.Mutex
	var lines []string
	e.Events = func(_ time.Time, level, text string) {
		mu.Lock()
		lines = append(lines, level+" "+text)
		mu.Unlock()
	}
	if r := e.Run(context.Background(), job("u")); r.Status != model.StatusPaid || r.Attempts != 2 {
		t.Fatalf("%+v", r)
	}
	return strings.Join(lines, "\n"), buf.String()
}

func TestEventsExplainATimedOutReservation(t *testing.T) {
	got, log := runLogged(t, fmt.Errorf("Post: %w", context.DeadlineExceeded))
	pos := 0
	for _, want := range []string{
		"info 26.10: start rezerwacji, poziom: dowolny, limit czasu żądania rezerwacji: 8,0 s",
		"info 26.10: próba 1/10: lista miejsc w 0,0 s, wolnych 3, wybrane",
		"info 26.10: próba 1/10: token Turnstile w",
		"warn 26.10: próba 1/10: rezerwacja przerwana po 0,0 s: serwis nie odpowiedział w limicie 8,0 s",
		"info 26.10: próba 2/10: rezerwacja przyjęta po",
		"ok 26.10: zarezerwowano i opłacono miejsce",
		"Wysłane żądania rezerwacji: 2, razem",
	} {
		i := strings.Index(got[pos:], want)
		if i < 0 {
			t.Fatalf("missing or out of order: %q in\n%s", want, got)
		}
		pos += i
	}
	if n := strings.Count(log, `"checkout_wait_ms":`); n != 2 {
		t.Errorf("%d attempts with timings:\n%s", n, log)
	}
	for _, k := range []string{`"reserve_ms":`, `"token_ms":`, `"offers_ms":`, `"payment_ms":`} {
		if !strings.Contains(log, k) {
			t.Errorf("log lacks %s", k)
		}
	}
}

func TestEventsExplainARejection(t *testing.T) {
	got, _ := runLogged(t, &model.APIError{HTTPStatus: 400, Code: 106, Message: "x"})
	if !strings.Contains(got, "warn 26.10: próba 1/10: rezerwacja odrzucona po 0,0 s: kod 106") {
		t.Fatal(got)
	}
}
