package store

import "testing"

func TestMonitors(t *testing.T) {
	s := open(t)
	if err := s.UpsertUser(user("a", "", true)); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"2026-12-03", "2026-12-01", "2026-12-10"} {
		if err := s.AddMonitor("a", d); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := s.ListMonitors("a")
	if err != nil || len(ms) != 3 || ms[0].Day != "2026-12-01" || !ms[0].Active {
		t.Fatalf("list %+v %v", ms, err)
	}
	act, _ := s.ActiveMonitors("2026-12-02", "2026-12-05")
	if len(act) != 1 || act[0].Day != "2026-12-03" {
		t.Fatalf("active in range %+v", act)
	}
	if err := s.SetMonitorActive("a", "2026-12-03", false); err != nil {
		t.Fatal(err)
	}
	if act, _ = s.ActiveMonitors("2026-12-02", "2026-12-05"); len(act) != 0 {
		t.Fatalf("deactivated still active %+v", act)
	}
	// adding again reactivates
	if err := s.AddMonitor("a", "2026-12-03"); err != nil {
		t.Fatal(err)
	}
	if act, _ = s.ActiveMonitors("2026-12-02", "2026-12-05"); len(act) != 1 {
		t.Fatalf("re-add did not reactivate %+v", act)
	}
	if err := s.DeactivateMonitorsBefore("2026-12-05"); err != nil {
		t.Fatal(err)
	}
	if act, _ = s.ActiveMonitors("2026-01-01", "2026-12-31"); len(act) != 1 || act[0].Day != "2026-12-10" {
		t.Fatalf("after deactivate-before %+v", act)
	}
	if err := s.RemoveMonitor("a", "2026-12-10"); err != nil {
		t.Fatal(err)
	}
	if ms, _ = s.ListMonitors("a"); len(ms) != 2 {
		t.Fatalf("after remove %+v", ms)
	}
	if err := s.DeleteUser("a"); err != nil {
		t.Fatal(err)
	}
	if ms, _ = s.ListMonitors("a"); len(ms) != 0 {
		t.Fatalf("monitors survive user delete %+v", ms)
	}
}
