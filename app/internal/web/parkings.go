package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"spotkeeper/internal/model"
	"spotkeeper/internal/store"
)

const (
	maxLevelLen    = 100
	refreshTimeout = 20 * time.Second
)

// parkingOpt is one entry of the parking <select>.
type parkingOpt struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Selected bool   `json:"selected"`
}

// parkingLabel renders "Name — City, Street No".
func parkingLabel(p model.Parking) string {
	var addr []string
	for _, a := range []string{p.City, p.Street} {
		if a = strings.TrimSpace(a); a != "" {
			addr = append(addr, a)
		}
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = p.ID
	}
	if len(addr) == 0 {
		return name
	}
	return name + " — " + strings.Join(addr, ", ")
}

// seen reads what the service last answered; a read error is logged and leaves
// out empty.
func (s *Server) seen(key string, out any) {
	if err := s.d.Store.LoadSeen(key, out); err != nil {
		slog.Warn("seen_read", "key", key, "err", err.Error())
	}
}

// seenParkings is the parking list from the last refresh.
func (s *Server) seenParkings() []model.Parking {
	var l []model.Parking
	s.seen(store.SeenParkings, &l)
	return l
}

// seenLevels is the level list of a parking from its last refresh.
func (s *Server) seenLevels(parkingID string) []string {
	m := map[string][]string{}
	s.seen(store.SeenLevels, &m)
	return m[parkingID]
}

// parkingOpts builds the select options (sorted by name). The currently stored
// parking is always present, even when the list failed or does not contain it.
func parkingOpts(list []model.Parking, current string) []parkingOpt {
	sorted := append([]model.Parking(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(parkingLabel(sorted[i])) < strings.ToLower(parkingLabel(sorted[j]))
	})
	var out []parkingOpt
	found := false
	for _, p := range sorted {
		sel := p.ID == current
		found = found || sel
		out = append(out, parkingOpt{p.ID, parkingLabel(p), sel})
	}
	switch {
	case current == "":
		out = append([]parkingOpt{{"", "— wybierz parking —", true}}, out...)
	case !found:
		out = append([]parkingOpt{{current, current, true}}, out...)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// levelsHandler serves GET /settings/levels?parking=<guid> as {"levels":[...]}
// from the last refresh; it never asks the service.
func (s *Server) levelsHandler(w http.ResponseWriter, r *http.Request, _ string) {
	p := strings.TrimSpace(r.URL.Query().Get("parking"))
	if !guidRe.MatchString(p) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid parking"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"levels": append([]string{}, s.seenLevels(p)...)})
}

// refreshHandler serves POST /settings/refresh, the button of the settings form:
// it asks the service for the parkings and the levels of the chosen parking and
// saves both. The answer is JSON for the script, otherwise a redirect.
func (s *Server) refreshHandler(w http.ResponseWriter, r *http.Request, _ string) {
	if !s.sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	wantJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	fail := func(what string, err error) {
		slog.Warn("settings_refresh_failed", "what", what, "err", err.Error())
		if wantJSON {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": what})
			return
		}
		redirectMsg(w, r, "refresh_failed")
	}
	if s.d.Parkings == nil || s.d.Levels == nil {
		fail("unavailable", errors.New("not configured"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), refreshTimeout)
	defer cancel()
	list, err := s.d.Parkings(ctx)
	if err != nil {
		fail("parkings", err)
		return
	}
	if err := s.d.Store.SaveSeen(store.SeenParkings, list); err != nil {
		fail("save", err)
		return
	}
	current := strings.TrimSpace(r.PostForm.Get("parking_id"))
	if !r.PostForm.Has("parking_id") { // without the script
		if a, err := s.d.Store.AppSettings(); err == nil {
			current = a.ParkingID
		}
	}
	levels := []string{}
	if guidRe.MatchString(current) {
		got, err := s.d.Levels(ctx, current)
		if err != nil {
			fail("levels", err)
			return
		}
		if len(got) == 0 {
			// no free spot anywhere: keep the levels known from before
			got = s.seenLevels(current)
		}
		levels = append(levels, got...)
		all := map[string][]string{}
		s.seen(store.SeenLevels, &all)
		if all == nil {
			all = map[string][]string{}
		}
		all[current] = levels
		if err := s.d.Store.SaveSeen(store.SeenLevels, all); err != nil {
			fail("save", err)
			return
		}
	}
	if wantJSON {
		writeJSON(w, http.StatusOK, map[string]any{"parkings": parkingOpts(list, current), "levels": levels})
		return
	}
	redirectMsg(w, r, "refreshed")
}

// validLevel accepts model.LevelServiceRandom or the
// service's own level text: printable, at most maxLevelLen characters.
func validLevel(l string) bool {
	if utf8.RuneCountInString(l) > maxLevelLen || !utf8.ValidString(l) {
		return false
	}
	for _, r := range l {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// levelOpt is one entry of the level <select>.
type levelOpt struct {
	Value, Label string
	Selected     bool
}

const levelUnknownSuffix = " (zapisany, nie występuje na parkingu)"

// levelOptions builds the level select: the service's random spot (also for an
// empty stored value) and the parking's levels. A stored value that is not an exact
// option but a case-insensitive substring of exactly one fetched level selects
// that level (the next save stores its full text); a value matching none (or
// several) is kept as one extra option labelled as not present on the parking.
// With no fetched list the stored value is shown as is.
func levelOptions(fetched []string, stored string) []levelOpt {
	stored = strings.TrimSpace(stored)
	random := stored == "" || stored == model.LevelServiceRandom
	out := []levelOpt{{model.LevelServiceRandom, model.LevelServiceRandomLabel, random}}
	sel := ""
	extra := ""
	if !random {
		switch {
		case len(fetched) == 0:
			extra = stored
		default:
			var hits []string
			for _, l := range fetched {
				if l == stored {
					sel, hits = l, nil
					break
				}
				if strings.Contains(strings.ToLower(l), strings.ToLower(stored)) {
					hits = append(hits, l)
				}
			}
			if sel == "" && len(hits) == 1 {
				sel = hits[0]
			}
			if sel == "" {
				extra = stored
			}
		}
	}
	for _, l := range fetched {
		out = append(out, levelOpt{l, l, l == sel})
	}
	if extra != "" {
		label := extra
		if len(fetched) > 0 {
			label += levelUnknownSuffix
		}
		out = append(out, levelOpt{extra, label, true})
	}
	return out
}
