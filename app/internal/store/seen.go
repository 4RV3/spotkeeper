package store

import (
	"encoding/json"
	"errors"

	"spotkeeper/internal/model"
)

// Keys of what the service last answered. The panel shows these instead of
// asking the service itself.
const (
	SeenParkings = "seen_parkings" // []model.Parking
	SeenLevels   = "seen_levels"   // map[parking ID][]string
	SeenCards    = "seen_cards"    // []model.Card, without IDs and hashes
)

// SaveSeen remembers v under key.
func (s *Store) SaveSeen(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(key, string(b))
}

// LoadSeen reads key into out; out is left alone when nothing was saved yet.
func (s *Store) LoadSeen(key string, out any) error {
	v, err := s.GetSetting(key)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(v), out)
}
