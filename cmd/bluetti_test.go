package cmd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBluettiGridAvailabilityOverridesReachableICMP(t *testing.T) {
	now := time.Now()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "bluetti_up 1\nbluetti_grid_available 0\nbluetti_last_scrape_timestamp_seconds %d\n", now.Unix())
	}))
	defer server.Close()

	probeCalls := 0
	assessment, err := selectPowerAssessment(
		context.Background(),
		func(ctx context.Context) (bool, bool, error) {
			return readBluettiGridAvailability(ctx, server.URL, server.Client(), now)
		},
		"192.0.2.1",
		time.Second,
		func(string, time.Duration) (bool, error) {
			probeCalls++
			return true, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if assessment.up || assessment.source != powerSourceBluetti {
		t.Fatalf("Bluetti outage should override reachable ICMP: %+v", assessment)
	}
	if probeCalls != 0 {
		t.Fatalf("ICMP should not be probed when Bluetti data is valid, got %d calls", probeCalls)
	}
}

func TestStaleBluettiMetricsFallBackToICMP(t *testing.T) {
	now := time.Now()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stale := now.Add(-bluettiMetricsMaxAge - time.Second)
		fmt.Fprintf(w, "bluetti_up 1\nbluetti_grid_available 0\nbluetti_last_scrape_timestamp_seconds %d\n", stale.Unix())
	}))
	defer server.Close()

	assessment, err := selectPowerAssessment(
		context.Background(),
		func(ctx context.Context) (bool, bool, error) {
			return readBluettiGridAvailability(ctx, server.URL, server.Client(), now)
		},
		"192.0.2.1",
		time.Second,
		func(string, time.Duration) (bool, error) { return true, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	if !assessment.up || assessment.source != powerSourceICMP {
		t.Fatalf("stale Bluetti metrics should fall back to reachable ICMP: %+v", assessment)
	}
}
