package cmd

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPowerMonitorStateAlertsOnceAndRecovers(t *testing.T) {
	state := powerMonitorState{}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	state.observe(defaultPowerProbeTarget, false, 3, start)
	state.observe(defaultPowerProbeTarget, false, 3, start.Add(10*time.Second))
	if len(state.pending) != 0 {
		t.Fatal("sent outage alert before reaching the failure threshold")
	}

	state.observe(defaultPowerProbeTarget, false, 3, start.Add(20*time.Second))
	if len(state.pending) != 1 {
		t.Fatalf("expected one outage alert, got %d", len(state.pending))
	}

	state.observe(defaultPowerProbeTarget, false, 3, start.Add(30*time.Second))
	if len(state.pending) != 1 {
		t.Fatalf("expected no repeated outage alert, got %d", len(state.pending))
	}

	state.observe(defaultPowerProbeTarget, true, 3, start.Add(40*time.Second))
	if len(state.pending) != 2 {
		t.Fatalf("expected recovery alert, got %d queued alerts", len(state.pending))
	}
	if got := state.pending[1]; !strings.Contains(got, "знову доступний після 40s") {
		t.Fatalf("recovery alert did not include outage duration: %q", got)
	}

	state.observe(defaultPowerProbeTarget, true, 3, start.Add(50*time.Second))
	if len(state.pending) != 2 {
		t.Fatalf("expected no duplicate recovery alert, got %d", len(state.pending))
	}
}

func TestPowerMonitorStateRetriesFailedNotifications(t *testing.T) {
	state := powerMonitorState{}
	state.observe(defaultPowerProbeTarget, false, 1, time.Now())

	state.flush(func(string) error { return errors.New("temporary Telegram failure") })
	if len(state.pending) != 1 {
		t.Fatal("expected failed notification to remain queued")
	}

	state.flush(func(string) error { return nil })
	if len(state.pending) != 0 {
		t.Fatal("expected successful retry to clear queued notification")
	}
}

func TestLightStatusMessageExplainsProbeResult(t *testing.T) {
	reachable := lightStatusMessage(true)
	if !strings.Contains(reachable, "Тестовий пристрій доступний") || !strings.Contains(reachable, "Ймовірно") {
		t.Fatalf("reachable response should identify the device and qualify the result: %q", reachable)
	}

	unreachable := lightStatusMessage(false)
	if !strings.Contains(unreachable, "Тестовий пристрій недоступний") || !strings.Contains(unreachable, "відсутність електропостачання") {
		t.Fatalf("unreachable response should describe possible power loss: %q", unreachable)
	}
}
