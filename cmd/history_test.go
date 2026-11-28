package cmd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPowerHistoryDedupAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	h, err := loadPowerHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.record(true, now.Add(-3*time.Hour))
	h.record(true, now.Add(-2*time.Hour))
	h.record(false, now.Add(-time.Hour))

	reloaded, err := loadPowerHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reloaded.snapshot()); got != 2 {
		t.Fatalf("expected 2 events after dedup, got %d", got)
	}
}

func TestRenderPowerSVGShowsOutage(t *testing.T) {
	now := time.Now()
	events := []powerEvent{
		{At: now.Add(-10 * time.Hour), Up: true},
		{At: now.Add(-2 * time.Hour), Up: false},
		{At: now.Add(-time.Hour), Up: true},
	}
	svg := renderPowerSVG(events, now, 24*time.Hour)
	if !strings.Contains(svg, "#ef4444") || !strings.Contains(svg, "1h0m0s") {
		t.Fatalf("outage not rendered: %s", svg)
	}
}
