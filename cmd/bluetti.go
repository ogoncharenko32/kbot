package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBluettiMetricsURL     = "http://bluetti-modbus-exporter.monitoring.svc.cluster.local:9103/metrics"
	defaultBluettiMetricsTimeout = 3 * time.Second
	bluettiMetricsMaxAge         = 90 * time.Second
	bluettiMetricsFutureSkew     = 30 * time.Second
	maxBluettiMetricsSize        = 64 * 1024
)

type powerSource string

const (
	powerSourceBluetti powerSource = "Bluetti AC500"
	powerSourceICMP    powerSource = "ICMP fallback"
)

type powerAssessment struct {
	up     bool
	source powerSource
}

var bluettiMetricsHTTPClient = &http.Client{Timeout: defaultBluettiMetricsTimeout}

func powerMetricsURL() string {
	if url := os.Getenv("BLUETTI_METRICS_URL"); url != "" {
		return url
	}
	return defaultBluettiMetricsURL
}

func readBluettiGridAvailability(
	ctx context.Context,
	endpoint string,
	client *http.Client,
	now time.Time,
) (bool, bool, error) {
	if client == nil {
		return false, false, fmt.Errorf("Bluetti metrics HTTP client is nil")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, false, fmt.Errorf("create Bluetti metrics request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return false, false, fmt.Errorf("fetch Bluetti metrics: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false, false, fmt.Errorf("Bluetti metrics endpoint returned %s", response.Status)
	}

	metrics, err := parseBluettiMetrics(response.Body)
	if err != nil {
		return false, false, err
	}
	if metrics["bluetti_up"] != 1 {
		return false, false, fmt.Errorf("Bluetti Modbus poll is not healthy")
	}
	if metrics["bluetti_grid_available"] != 0 && metrics["bluetti_grid_available"] != 1 {
		return false, false, fmt.Errorf("Bluetti grid-availability metric is not boolean")
	}

	lastSuccess := time.Unix(0, int64(metrics["bluetti_last_scrape_timestamp_seconds"]*float64(time.Second)))
	age := now.Sub(lastSuccess)
	if age > bluettiMetricsMaxAge || age < -bluettiMetricsFutureSkew {
		return false, false, fmt.Errorf("Bluetti metrics are stale or have a future timestamp")
	}
	return metrics["bluetti_grid_available"] == 1, true, nil
}

func parseBluettiMetrics(reader io.Reader) (map[string]float64, error) {
	required := map[string]struct{}{
		"bluetti_up":                            {},
		"bluetti_grid_available":                {},
		"bluetti_last_scrape_timestamp_seconds": {},
	}
	metrics := make(map[string]float64, len(required))
	scanner := bufio.NewScanner(io.LimitReader(reader, maxBluettiMetricsSize))
	scanner.Buffer(make([]byte, 4096), maxBluettiMetricsSize)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.SplitN(fields[0], "{", 2)[0]
		if _, ok := required[name]; !ok {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("malformed Bluetti metric %s", name)
		}
		if _, duplicate := metrics[name]; duplicate {
			return nil, fmt.Errorf("duplicate Bluetti metric %s", name)
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("invalid value for Bluetti metric %s", name)
		}
		metrics[name] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read Bluetti metrics: %w", err)
	}
	for name := range required {
		if _, ok := metrics[name]; !ok {
			return nil, fmt.Errorf("missing Bluetti metric %s", name)
		}
	}
	if metrics["bluetti_last_scrape_timestamp_seconds"] <= 0 {
		return nil, fmt.Errorf("invalid Bluetti metrics timestamp")
	}
	return metrics, nil
}

func selectPowerAssessment(
	ctx context.Context,
	readBluetti func(context.Context) (bool, bool, error),
	target string,
	timeout time.Duration,
	probe func(string, time.Duration) (bool, error),
) (powerAssessment, error) {
	if readBluetti != nil {
		up, valid, err := readBluetti(ctx)
		if err == nil && valid {
			return powerAssessment{up: up, source: powerSourceBluetti}, nil
		}
		if err != nil {
			log.Printf("Bluetti reading unavailable; falling back to ICMP: %v", err)
		} else {
			log.Printf("Bluetti reading is invalid; falling back to ICMP")
		}
	}

	reachable, err := probe(target, timeout)
	if err != nil {
		return powerAssessment{}, fmt.Errorf("ICMP fallback failed: %w", err)
	}
	return powerAssessment{up: reachable, source: powerSourceICMP}, nil
}

func currentPowerAssessment(ctx context.Context, target string, timeout time.Duration) (powerAssessment, error) {
	return selectPowerAssessment(
		ctx,
		func(ctx context.Context) (bool, bool, error) {
			return readBluettiGridAvailability(ctx, powerMetricsURL(), bluettiMetricsHTTPClient, time.Now())
		},
		target,
		timeout,
		probeICMP,
	)
}

func powerStatusMessage(up bool, source powerSource) string {
	if source != powerSourceBluetti {
		return lightStatusMessage(up)
	}
	if up {
		return "✅ За даними джерела моніторингу, електромережа доступна."
	}
	return "⚠️ Джерело моніторингу повідомляє про відсутність електромережі."
}
