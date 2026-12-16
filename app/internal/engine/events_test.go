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
		"info 26.10: start rezerwacji, poziom: dowolny, limit czasu żądania rezerwacji: 20,0 s",
		"info 26.10: próba 1/10: lista miejsc w 0,0 s, wolnych 3, wybrane",
		"info 26.10: próba 1/10: token Turnstile w",
		"warn 26.10: próba 1/10: rezerwacja przerwana po 0,0 s: serwis nie odpowiedział w limicie 20,0 s",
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

// The limit from the settings cuts a hanging reservation request.
func TestReserveTimeoutSetting(t *testing.T) {
	a := &hangAPI{fakeAPI: &fakeAPI{spots: spots3, status: 2}}
	e := newEng(a, &fakeTok{}, cfg(), NewClaims())
	e.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	e.ReserveTimeout = func() time.Duration { return 30 * time.Millisecond }
	t0 := time.Now()
	r := e.Run(context.Background(), job("u"))
	if r.Status != model.StatusPaid || r.Attempts != 2 {
		t.Fatalf("%+v", r)
	}
	if d := time.Since(t0); d < 30*time.Millisecond || d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

// hangAPI never answers the first reservation request.
type hangAPI struct {
	*fakeAPI
	n int
}

func (h *hangAPI) Reserve(ctx context.Context, jwt, spotID string, s, e time.Time, token, v string) (string, error) {
	if h.n++; h.n == 1 {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return h.fakeAPI.Reserve(ctx, jwt, spotID, s, e, token, v)
}
