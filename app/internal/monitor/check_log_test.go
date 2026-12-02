package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

func logLines(t *testing.T, buf *bytes.Buffer, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, ln := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if ln == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			t.Fatalf("bad log line %q", ln)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// The 1 s polling is visible once a minute (and right after start) as monitor_check.
func TestCheckSummaryEveryMinute(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 0}}
	m := mk(f)
	var buf bytes.Buffer
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	ctx := context.Background()
	for s := 0; s < 60; s++ {
		m.Tick(ctx, now.Add(time.Duration(s)*time.Second))
	}
	lines := logLines(t, &buf, "monitor_check")
	if len(lines) != 1 {
		t.Fatalf("want 1 summary in the first minute, got %d", len(lines))
	}
	first := lines[0]
	if first["monitors"] != float64(1) || first["checks"] != float64(1) || first["free"] != "2026-10-26=0" {
		t.Fatalf("first summary %v", first)
	}
	m.Tick(ctx, now.Add(60*time.Second))
	lines = logLines(t, &buf, "monitor_check")
	if len(lines) != 2 || lines[1]["checks"] != float64(60) || lines[1]["timeline_calls"] != float64(60) {
		t.Fatalf("second summary %v", lines)
	}
}

func TestAvailabilityChangeLogged(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 0}}
	m := mk(f)
	var buf bytes.Buffer
	m.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	ctx := context.Background()
	m.Tick(ctx, now)
	m.Tick(ctx, now.Add(time.Second))
	if n := len(logLines(t, &buf, "monitor_availability_changed")); n != 0 {
		t.Fatalf("no change yet, got %d lines", n)
	}
	f.mu.Lock()
	f.free["2026-10-26"] = 2
	f.mu.Unlock()
	m.Tick(ctx, now.Add(2*time.Second))
	m.Wait()
	ch := logLines(t, &buf, "monitor_availability_changed")
	if len(ch) != 1 || ch[0]["day"] != "2026-10-26" || ch[0]["from"] != float64(0) || ch[0]["to"] != float64(2) {
		t.Fatalf("change lines %v", ch)
	}
}
