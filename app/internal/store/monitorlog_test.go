package store

import (
	"fmt"
	"testing"
	"time"
)

func TestMonitorLog(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for i, e := range []struct{ level, text string }{
		{"info", "17.12: 0 wolnych"}, {"info", "17.12: 0 wolnych"}, {"info", "17.12: 0 wolnych"},
		{"ok", "17.12: zarezerwowano"}, {"info", "17.12: 0 wolnych"},
	} {
		if err := s.AddMonitorEvent(t0.Add(time.Duration(i)*time.Minute), e.level, e.text); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := s.ListMonitorEvents(10)
	if err != nil || len(ev) != 3 {
		t.Fatalf("%+v %v", ev, err)
	}
	if ev[2].Count != 3 || !ev[2].At.Equal(t0) || !ev[2].LastAt.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("merged line %+v", ev[2])
	}
	if ev[1].Level != "ok" || ev[0].Count != 1 {
		t.Fatalf("%+v", ev)
	}
}

func TestMonitorLogPrunes(t *testing.T) {
	s := open(t)
	for i := range MonitorLogKeep + 120 {
		if err := s.AddMonitorEvent(time.Now(), "info", fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM monitor_events`).Scan(&n)
	if n > MonitorLogKeep+50 || n < MonitorLogKeep {
		t.Fatalf("%d rows kept", n)
	}
	ev, _ := s.ListMonitorEvents(1)
	if ev[0].Text != fmt.Sprint(MonitorLogKeep+119) {
		t.Fatalf("newest %+v", ev[0])
	}
}
