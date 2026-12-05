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
	const width, barHeight, height = 960.0, 20.0, 56.0

	start := now.Add(-window)
	xOf := func(t time.Time) float64 {
		if t.Before(start) {
			return 0
		}
		return float64(t.Sub(start)) / float64(window) * width
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="100%%" viewBox="0 0 %d %d" font-family="sans-serif" font-size="11">`,
		int(width), int(height))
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

	// Tick every 3 local hours, labelled with the local time.
	loc := localZone()
	tick := start.In(loc).Truncate(3 * time.Hour)
	if _, off := tick.Zone(); off%int((3*time.Hour).Seconds()) != 0 {
		tick = time.Date(tick.Year(), tick.Month(), tick.Day(), tick.Hour()-tick.Hour()%3, 0, 0, 0, loc)
	}
	for t := tick; !t.After(now); t = t.Add(3 * time.Hour) {
		if t.Before(start) {
			continue
		}
		x := xOf(t)
		anchor := "middle"
		if x < 14 {
			anchor = "start"
		} else if x > width-14 {
			anchor = "end"
		}
		fmt.Fprintf(&b, `<line x1="%.2f" x2="%.2f" y1="%g" y2="%g" stroke="#9ca3af"/>`, x, x, barHeight, barHeight+5)
		fmt.Fprintf(&b, `<text x="%.2f" y="%g" text-anchor="%s" fill="#9ca3af">%s</text>`, x, barHeight+17, anchor, t.Format("15:04"))
	}
	fmt.Fprintf(&b, `<text x="%g" y="%g" text-anchor="end" fill="#9ca3af">зараз</text>`, width, barHeight+17)
	fmt.Fprintf(&b, `<text x="%g" y="%g" text-anchor="middle" fill="#d1d5db">без світла за добу: %s</text>`,
		width/2, height-3, formatDuration(downTotal))
	b.WriteString(`</svg>`)
	return b.String()
}

func servePowerHistory(addr string, h *powerHistory, sched *scheduleStore) {
	mux := http.NewServeMux()
	mux.HandleFunc("/power.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-cache")
		now := time.Now()
		start := startOfDay(now, localZone())
		fmt.Fprint(w, renderPowerSVG(h.snapshot(), now, now.Sub(start)))
	})
	mux.HandleFunc("/power.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-cache")
		_ = json.NewEncoder(w).Encode(h.snapshot())
	})
	mux.HandleFunc("/schedule.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-cache")
		data := sched.snapshot()
		if data.Intervals == nil {
			data.Intervals = []scheduleInterval{}
		}
		_ = json.NewEncoder(w).Encode(data)
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("Power history server stopped: %v", err)
	}
}
