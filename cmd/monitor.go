package cmd

import (
	"context"
	"fmt"
	"log"
	"time"

	probing "github.com/prometheus-community/pro-bing"
)

const (
	defaultPowerProbeTarget = "192.168.1.189"
	defaultProbeInterval    = 10 * time.Second
	defaultProbeTimeout     = 2 * time.Second
	defaultFailureThreshold = 3
)

type powerMonitorState struct {
	failures     int
	failureSince time.Time
	down         bool
	pending      []string
}

func (s *powerMonitorState) observe(reachable bool, threshold int, at time.Time) {
	if reachable {
		if s.down {
			duration := at.Sub(s.failureSince).Round(time.Second)
			s.pending = append(s.pending, fmt.Sprintf(
				"%s Перерва тривала %s.",
				lightStatusMessage(true),
				duration,
			))
		}
		s.failures = 0
		s.failureSince = time.Time{}
		s.down = false
		return
	}

	if s.failures == 0 {
		s.failureSince = at
	}
	s.failures++
	if !s.down && s.failures >= threshold {
		s.down = true
		s.pending = append(s.pending, lightStatusMessage(false))
	}
}

func (s *powerMonitorState) flush(send func(string) error) {
	for len(s.pending) > 0 {
		if err := send(s.pending[0]); err != nil {
			log.Printf("Failed to send power-monitor notification: %v", err)
			return
		}
		s.pending = s.pending[1:]
	}
}

func runPowerMonitor(
	ctx context.Context,
	target string,
	interval time.Duration,
	timeout time.Duration,
	threshold int,
	probe func(string, time.Duration) (bool, error),
	send func(string) error,
	record func(up bool, at time.Time),
) {
	if interval <= 0 || timeout <= 0 || threshold < 1 {
		log.Printf("Invalid power-monitor configuration")
		return
	}

	state := powerMonitorState{}
	check := func() {
		reachable, err := probe(target, timeout)
		if err != nil {
			log.Printf("ICMP probe to %s failed: %v", target, err)
			state.flush(send)
			return
		}
		now := time.Now()
		state.observe(reachable, threshold, now)
		if record != nil {
			if state.down {
				record(false, state.failureSince)
			} else {
				record(true, now)
			}
		}
		state.flush(send)
	}

	check()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func probeICMP(target string, timeout time.Duration) (bool, error) {
	var lastErr error
	for _, privileged := range []bool{false, true} {
		pinger, err := probing.NewPinger(target)
		if err != nil {
			return false, err
		}
		pinger.Count = 1
		pinger.Timeout = timeout
		pinger.SetPrivileged(privileged)

		if err := pinger.Run(); err != nil {
			lastErr = err
			continue
		}
		return pinger.Statistics().PacketsRecv > 0, nil
	}
	return false, lastErr
}
