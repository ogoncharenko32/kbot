package cmd

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	historyWindow    = 24 * time.Hour
	historyRetention = 30 * 24 * time.Hour
	historyMaxEvents = 5000
)

type powerEvent struct {
	At time.Time `json:"at"`
	Up bool      `json:"up"`
}

type powerHistory struct {
	mu     sync.Mutex
	path   string
	events []powerEvent
}

func loadPowerHistory(path string) (*powerHistory, error) {
	h := &powerHistory{path: path}
	if path == "" {
		return h, nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &h.events); err != nil {
		return nil, err
	}
	return h, nil
}

// record stores a state change; repeated identical states are ignored.
func (h *powerHistory) record(up bool, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if n := len(h.events); n > 0 {
		last := h.events[n-1]
		if last.Up == up {
			return
		}
		if at.Before(last.At) {
			at = last.At
		}
	}
	h.events = append(h.events, powerEvent{At: at, Up: up})
	h.prune(at)
	h.save()
}

// prune keeps the newest state that started before the retention cutoff.
func (h *powerHistory) prune(now time.Time) {
	cutoff := now.Add(-historyRetention)
	first := 0
	for i, e := range h.events {
		if e.At.After(cutoff) {
			break
		}
		first = i
	}
	h.events = h.events[first:]
	if len(h.events) > historyMaxEvents {
		h.events = h.events[len(h.events)-historyMaxEvents:]
	}
}

func (h *powerHistory) save() {
	if h.path == "" {
		return
	}
	data, err := json.Marshal(h.events)
	if err != nil {
		log.Printf("Failed to encode power history: %v", err)
		return
	}
	tmp := h.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("Failed to write power history: %v", err)
		return
	}
	if err := os.Rename(tmp, h.path); err != nil {
		log.Printf("Failed to save power history: %v", err)
	}
}

func (h *powerHistory) snapshot() []powerEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]powerEvent(nil), h.events...)
}

// renderPowerSVG draws a timeline of the window ending at now:
// green = power on, red = power off, grey = no data yet.
func renderPowerSVG(events []powerEvent, now time.Time, window time.Duration) string {
	const width, barHeight, height = 288.0, 18.0, 32.0

	start := now.Add(-window)
	xOf := func(t time.Time) float64 {
		if t.Before(start) {
			return 0
		}
		return float64(t.Sub(start)) / float64(window) * width
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="sans-serif" font-size="9">`,
		int(width), int(height), int(width), int(height))
	fmt.Fprintf(&b, `<rect width="%g" height="%g" rx="3" fill="#6b7280"/>`, width, barHeight)

	var downTotal time.Duration
	for i, e := range events {
		end := now
		if i+1 < len(events) {
			end = events[i+1].At
		}
		if !end.After(start) {
			continue
		}
		x1, x2 := xOf(e.At), xOf(end)
		color := "#22c55e"
		if !e.Up {
			color = "#ef4444"
			from := e.At
			if from.Before(start) {
				from = start
			}
			downTotal += end.Sub(from)
		}
		fmt.Fprintf(&b, `<rect x="%.2f" width="%.2f" height="%g" fill="%s"/>`, x1, x2-x1, barHeight, color)
	}

	fmt.Fprintf(&b, `<text x="0" y="29" fill="#9ca3af">-%dh</text>`, int(window.Hours()))
	fmt.Fprintf(&b, `<text x="%g" y="29" text-anchor="middle" fill="#9ca3af">без світла: %s</text>`,
		width/2, downTotal.Round(time.Minute))
	fmt.Fprintf(&b, `<text x="%g" y="29" text-anchor="end" fill="#9ca3af">зараз</text>`, width)
	b.WriteString(`</svg>`)
	return b.String()
}

func servePowerHistory(addr string, h *powerHistory) {
	mux := http.NewServeMux()
	mux.HandleFunc("/power.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprint(w, renderPowerSVG(h.snapshot(), time.Now(), historyWindow))
	})
	mux.HandleFunc("/power.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.snapshot())
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("Power history server stopped: %v", err)
	}
}
