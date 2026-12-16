package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"spotkeeper/internal/model"
)

// event writes one line about job's day to the log shown in the panel.
func (e *Engine) event(job *model.Job, level, format string, args ...any) {
	if e.Events == nil {
		return
	}
	day := job.Day
	if len(day) == 10 {
		day = day[8:] + "." + day[5:7]
	}
	e.Events(time.Now(), level, day+": "+fmt.Sprintf(format, args...))
}

// secs renders a duration in Polish: "7,5 s".
func secs(d time.Duration) string {
	return strings.Replace(fmt.Sprintf("%.1f s", d.Seconds()), ".", ",", 1)
}

// zl renders an amount in Polish: "15,00 zł".
func zl(a float64) string { return strings.Replace(fmt.Sprintf("%.2f zł", a), ".", ",", 1) }

// shortSpot is the distinguishing end of a spot ID.
func shortSpot(id string) string {
	if len(id) <= 4 {
		return id
	}
	return "…" + id[len(id)-4:]
}

// sinceStart is the time since the run began (the booking opening, or the
// moment the monitor saw a free spot).
func (e *Engine) sinceStart(st *runStats) string {
	return secs(max(e.Now().Sub(st.base), 0))
}

// reserveFailure says in Polish why a reservation request sent took ago failed.
func reserveFailure(err error, took time.Duration) string {
	var ae *model.APIError
	switch {
	case errors.As(err, &ae) && ae.Code == 106:
		return fmt.Sprintf("odrzucona po %s: kod 106 (masz już rezerwację na ten czas albo nieważny token)", secs(took))
	case errors.As(err, &ae):
		return fmt.Sprintf("odrzucona po %s: kod %d, HTTP %d, %s", secs(took), ae.Code, ae.HTTPStatus, shortErr(err))
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("przerwana po %s: serwis nie odpowiedział w limicie %s", secs(took), secs(reserveTimeout))
	}
	return fmt.Sprintf("błąd połączenia po %s: %s", secs(took), shortErr(err))
}

// summary is the closing line of a run: the outcome and where the time went.
func (e *Engine) summary(job *model.Job, st *runStats, r model.Result) {
	level, what := "error", "nie udało się zarezerwować"
	switch r.Status {
	case model.StatusPaid:
		level, what = "ok", "zarezerwowano i opłacono miejsce "+r.SpotID
	case model.StatusUnconfirmed:
		level, what = "warn", "zarezerwowano miejsce "+r.SpotID+", płatność niepotwierdzona"
	case model.StatusSkipped:
		level, what = "warn", "pominięto"
	case model.StatusCancelled:
		level, what = "warn", "przerwano (zatrzymanie aplikacji)"
	}
	if r.Err != "" {
		what += " (" + truncate(r.Err) + ")"
	}
	e.event(job, level, "%s. Wysłane żądania rezerwacji: %d, razem %s, w tym: lista miejsc %s, tokeny Turnstile %s, żądania rezerwacji %s, płatność %s",
		what, r.Attempts, e.sinceStart(st), secs(st.offers), secs(st.tokens), secs(st.reserves), secs(st.payment))
}
