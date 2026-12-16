package store

import (
	"reflect"
	"testing"

	"spotkeeper/internal/cadence"
)

func TestAppSettingsDefaults(t *testing.T) {
	s := open(t)
	got, err := s.AppSettings()
	if err != nil {
		t.Fatal(err)
	}
	want := AppSettings{ParkingID: "", ReleaseTime: "11:00", PaymentAmount: 15, AheadDays: 28, ReserveTimeoutSec: 20, MonitorPlan: cadence.Default()}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestAppSettingsRoundTrip(t *testing.T) {
	s := open(t)
	want := AppSettings{ParkingID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", ReleaseTime: "10:30", PaymentAmount: 12.5, AheadDays: 14, ReserveTimeoutSec: 35,
		MonitorPlan: cadence.Plan{EverySec: 45, JitterPct: 5}}
	if err := s.SaveAppSettings(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.AppSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// AheadDays 0 (unset) or out of range keeps the stored value; a stored value
// out of range reads back as the default.
func TestAppSettingsAheadDaysBounds(t *testing.T) {
	s := open(t)
	if err := s.SaveAppSettings(AppSettings{ReleaseTime: "11:00", PaymentAmount: 15, AheadDays: 7}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, -1, 91} {
		if err := s.SaveAppSettings(AppSettings{ReleaseTime: "11:00", PaymentAmount: 15, AheadDays: n}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.AppSettings(); got.AheadDays != 7 {
			t.Fatalf("AheadDays %d overwrote the stored value: %d", n, got.AheadDays)
		}
	}
	if err := s.SetSetting(keyAheadDays, "500"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AppSettings(); got.AheadDays != DefaultAheadDays {
		t.Fatal(got.AheadDays)
	}
}

func TestMonitorPlanSetting(t *testing.T) {
	s := open(t)
	a, _ := s.AppSettings()
	if a.MonitorPlan.EverySec != cadence.DefaultEvery || a.MonitorPlan.JitterPct != cadence.DefaultJitter {
		t.Fatalf("default %+v", a.MonitorPlan)
	}
	a.MonitorPlan = cadence.Plan{EverySec: 30, JitterPct: 10,
		Windows: []cadence.Window{{From: "22:00", To: "06:00", EverySec: 600}}}
	if err := s.SaveAppSettings(a); err != nil {
		t.Fatal(err)
	}
	b, _ := s.AppSettings()
	if b.MonitorPlan.String() != a.MonitorPlan.String() {
		t.Fatalf("round trip %+v", b.MonitorPlan)
	}
	// a broken stored value falls back to the default
	if err := s.SetSetting("monitor_plan", "{"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.AppSettings(); err != nil || c.MonitorPlan.EverySec != cadence.DefaultEvery {
		t.Fatalf("broken plan: %+v %v", c.MonitorPlan, err)
	}
}
