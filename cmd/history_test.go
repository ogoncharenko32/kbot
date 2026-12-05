package cmd

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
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
	if !strings.Contains(svg, "#ef4444") || !strings.Contains(svg, "1 год") {
		t.Fatalf("outage not rendered: %s", svg)
	}
}

func TestPowerCaptionAndPNG(t *testing.T) {
	now := time.Now()
	events := []powerEvent{
		{At: now.Add(-10 * time.Hour), Up: true},
		{At: now.Add(-2 * time.Hour), Up: false},
		{At: now.Add(-30 * time.Minute), Up: true},
	}
	caption := powerCaption(events, nil, now, 24*time.Hour)
	if !strings.Contains(caption, "1 год 30 хв") {
		t.Fatalf("unexpected caption: %s", caption)
	}
	if got := powerCaption(events[:1], nil, now, 24*time.Hour); !strings.Contains(got, "відключень не було") {
		t.Fatalf("unexpected caption: %s", got)
	}
	data, err := renderPowerPNG(events, nil, now)
	if err != nil || len(data) < 8 || string(data[1:4]) != "PNG" {
		t.Fatalf("invalid PNG: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("could not decode rendered PNG: %v", err)
	}
}

func TestPowerPNGSeparatesSameHourAcrossDays(t *testing.T) {
	loc := localZone()
	now := time.Date(2026, 1, 2, 13, 0, 0, 0, loc)
	yesterday := startOfDay(now, loc).AddDate(0, 0, -1)
	today := startOfDay(now, loc)
	events := []powerEvent{
		{At: yesterday.Add(9 * time.Hour), Up: true},
		{At: yesterday.Add(10 * time.Hour), Up: false},
		{At: today.Add(9 * time.Hour), Up: true},
		{At: today.Add(11 * time.Hour), Up: false},
	}

	data, err := renderPowerPNG(events, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	x := graphX(yesterday.Add(10*time.Hour+30*time.Minute), yesterday, today, 175, 885)
	if got := colorAt(img, x, 125); got != colDown {
		t.Fatalf("yesterday 10:30 should be outage red, got %v", got)
	}
	x = graphX(today.Add(10*time.Hour+30*time.Minute), today, today.AddDate(0, 0, 1), 175, 885)
	if got := colorAt(img, x, 255); got != colUp {
		t.Fatalf("today 10:30 should be power-on green, got %v", got)
	}
}

func colorAt(img interface{ At(x, y int) color.Color }, x, y int) color.RGBA {
	r, g, b, a := img.At(x, y).RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
}

func TestScheduleApplyDetectsChanges(t *testing.T) {
	loc := localZone()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, loc)
	from := startOfDay(now, loc)
	to := from.Add(scheduleLookahead)
	at := func(h int) time.Time { return from.Add(time.Duration(h) * time.Hour) }

	store, err := loadScheduleStore(filepath.Join(t.TempDir(), "s.json"))
	if err != nil {
		t.Fatal(err)
	}
	day := []scheduleInterval{{at(1), at(4)}, {at(4), at(5)}, {at(10), at(15)}}
	if changed, first := store.apply(day, from, to, now); !changed || !first {
		t.Fatalf("first apply: changed=%v first=%v", changed, first)
	}
	if got := store.snapshot().Intervals; len(got) != 2 || !got[0].To.Equal(at(5)) {
		t.Fatalf("adjacent intervals should merge: %v", got)
	}
	if changed, first := store.apply(day, from, to, now); changed || first {
		t.Fatalf("identical schedule: changed=%v first=%v", changed, first)
	}
	if changed, _ := store.apply([]scheduleInterval{{at(1), at(5)}, {at(11), at(15)}}, from, to, now); !changed {
		t.Fatal("changed schedule not detected")
	}

	text := scheduleText(store.snapshot().Intervals, now, now)
	if !strings.Contains(text, "11:00 – 15:00") || !strings.Contains(text, "Зараз за графіком світла немає") {
		t.Fatalf("unexpected text: %s", text)
	}
}

func TestHAOutagesIgnoresAllDayStatusEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `[{"start":{"dateTime":"2026-11-29T01:00:00+02:00"},"end":{"dateTime":"2026-11-29T04:30:00+02:00"}},
			{"start":{"date":"2026-11-29"},"end":{"date":"2026-11-30"}}]`)
	}))
	defer srv.Close()

	c := &haClient{baseURL: srv.URL, token: "tok", entity: "calendar.x", http: srv.Client()}
	got, err := c.outages(context.Background(), time.Now(), time.Now().Add(time.Hour))
	if err != nil || len(got) != 1 || got[0].To.Sub(got[0].From) != 3*time.Hour+30*time.Minute {
		t.Fatalf("unexpected outages %v (err %v)", got, err)
	}
}
