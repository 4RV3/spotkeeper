package main

import (
	"strconv"
	"testing"
	"time"
)

// Add returns at once while saving is stuck; Close saves the rest in order.
func TestEventSink(t *testing.T) {
	gate := make(chan struct{})
	var got []string
	s := newEventSink(func(_ time.Time, _, text string) error {
		<-gate
		got = append(got, text)
		return nil
	})
	t0 := time.Now()
	for i := range 100 {
		s.Add(t0, "info", strconv.Itoa(i))
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("Add blocked for %v", d)
	}
	close(gate)
	s.Close()
	s.Close()
	s.Add(t0, "info", "late")
	if len(got) != 100 || got[0] != "0" || got[99] != "99" {
		t.Fatalf("saved %d lines", len(got))
	}
}
