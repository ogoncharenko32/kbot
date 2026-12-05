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

	state.observe(false, powerSourceICMP, 3, start)
	state.observe(false, powerSourceICMP, 3, start.Add(10*time.Second))
	if len(state.pending) != 0 {
		t.Fatal("sent outage alert before reaching the failure threshold")
	}

	state.observe(false, powerSourceICMP, 3, start.Add(20*time.Second))
	if len(state.pending) != 1 {
		t.Fatalf("expected one outage alert, got %d", len(state.pending))
	}
	if got := state.pending[0]; got != powerStatusMessage(false, powerSourceICMP) {
		t.Fatalf("outage alert should match the universal status message, got %q", got)
	}

	state.observe(false, powerSourceICMP, 3, start.Add(30*time.Second))
	if len(state.pending) != 1 {
		t.Fatalf("expected no repeated outage alert, got %d", len(state.pending))
	}

	state.observe(true, powerSourceICMP, 3, start.Add(40*time.Second))
	if len(state.pending) != 2 {
		t.Fatalf("expected recovery alert, got %d queued alerts", len(state.pending))
	}
	if got, want := state.pending[1], powerStatusMessage(true, powerSourceICMP)+" Перерва тривала 40s."; got != want {
		t.Fatalf("recovery alert should use the universal status message and include duration: got %q, want %q", got, want)
	}

	state.observe(true, powerSourceICMP, 3, start.Add(50*time.Second))
	if len(state.pending) != 2 {
		t.Fatalf("expected no duplicate recovery alert, got %d", len(state.pending))
	}
}

func TestPowerMonitorStateRetriesFailedNotifications(t *testing.T) {
	state := powerMonitorState{}
	state.observe(false, powerSourceICMP, 1, time.Now())

	state.flush(func(string) error { return errors.New("temporary Telegram failure") })
	if len(state.pending) != 1 {
		t.Fatal("expected failed notification to remain queued")
	}

	state.flush(func(string) error { return nil })
	if len(state.pending) != 0 {
		t.Fatal("expected successful retry to clear queued notification")
	}
}

func TestPowerMonitorStateUsesBluettiForAlerts(t *testing.T) {
	state := powerMonitorState{}
	now := time.Now()
	state.observe(false, powerSourceBluetti, 1, now)
	state.observe(true, powerSourceBluetti, 1, now.Add(time.Minute))

	if len(state.pending) != 2 {
		t.Fatalf("expected outage and recovery alerts, got %d", len(state.pending))
	}
	if got, want := state.pending[0], powerStatusMessage(false, powerSourceBluetti); got != want {
		t.Fatalf("unexpected Bluetti outage alert: got %q, want %q", got, want)
	}
	if got, want := state.pending[1], powerStatusMessage(true, powerSourceBluetti)+" Перерва тривала 1m0s."; got != want {
		t.Fatalf("unexpected Bluetti recovery alert: got %q, want %q", got, want)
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
