package store

import (
	"path/filepath"
	"testing"

	"spotkeeper/internal/model"
)

// A user saved with the removed "any level" gets the service's random spot;
// a chosen level stays.
func TestAnyLevelMigrates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	for l, level := range map[string]string{"a": "", "b": "nadziemny"} {
		if err := s.UpsertUser(model.User{Login: l, Level: level}); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(p); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.GetUser("a")
	b, _ := s.GetUser("b")
	if a.Level != model.LevelServiceRandom || b.Level != "nadziemny" {
		t.Fatalf("%q %q", a.Level, b.Level)
	}
}
