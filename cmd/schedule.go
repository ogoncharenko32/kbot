package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultCalendarEntity = "calendar.yasno_kiiv_vul_regeneratorna_4_k3_planned_outages"
	scheduleSyncInterval  = 15 * time.Minute
	scheduleLookahead     = 3 * 24 * time.Hour
	scheduleRetention     = 30 * 24 * time.Hour
)

type scheduleInterval struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

type scheduleData struct {
	Updated   time.Time          `json:"updated"`
	Intervals []scheduleInterval `json:"intervals"`
}

type scheduleStore struct {
	mu   sync.Mutex
	path string
	data scheduleData
}

func loadScheduleStore(path string) (*scheduleStore, error) {
	s := &scheduleStore{path: path}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *scheduleStore) snapshot() scheduleData {
	s.mu.Lock()
	defer s.mu.Unlock()
	return scheduleData{Updated: s.data.Updated, Intervals: append([]scheduleInterval(nil), s.data.Intervals...)}
}

// normalize sorts intervals and merges touching or overlapping ones.
func normalizeIntervals(in []scheduleInterval) []scheduleInterval {
	list := make([]scheduleInterval, 0, len(in))
	for _, i := range in {
		if i.To.After(i.From) {
			list = append(list, i)
		}
	}
	sort.Slice(list, func(a, b int) bool { return list[a].From.Before(list[b].From) })
	var out []scheduleInterval
	for _, i := range list {
		if n := len(out); n > 0 && !i.From.After(out[n-1].To) {
			if i.To.After(out[n-1].To) {
				out[n-1].To = i.To
			}
			continue
		}
		out = append(out, i)
	}
	return out
}

// clip returns the parts of the intervals that fall inside [from, to).
func clipIntervals(in []scheduleInterval, from, to time.Time) []scheduleInterval {
	var out []scheduleInterval
	for _, i := range in {
		if !i.To.After(from) || !i.From.Before(to) {
			continue
		}
		if i.From.Before(from) {
			i.From = from
		}
		if i.To.After(to) {
			i.To = to
		}
		out = append(out, i)
	}
	return out
}

func sameIntervals(a, b []scheduleInterval) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].From.Equal(b[i].From) || !a[i].To.Equal(b[i].To) {
			return false
		}
	}
	return true
}

func startOfDay(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// apply replaces the schedule inside [from, to) with fresh and reports whether it changed.
// first is true when no schedule had ever been stored, so callers can skip notifying.
func (s *scheduleStore) apply(fresh []scheduleInterval, from, to, now time.Time) (changed, first bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	first = s.data.Updated.IsZero()
	fresh = normalizeIntervals(clipIntervals(fresh, from, to))
	old := normalizeIntervals(clipIntervals(s.data.Intervals, from, to))
	changed = !sameIntervals(old, fresh)

	// Keep older days as they were known, so past days stay viewable.
	keep := clipIntervals(s.data.Intervals, now.Add(-scheduleRetention), from)
	rest := clipIntervals(s.data.Intervals, to, to.Add(scheduleLookahead*10))
	s.data.Intervals = normalizeIntervals(append(append(keep, fresh...), rest...))
	s.data.Updated = now
	s.save()
	return changed, first
}

func (s *scheduleStore) save() {
	if s.path == "" {
		return
	}
	raw, err := json.Marshal(s.data)
	if err != nil {
		log.Printf("Failed to encode schedule: %v", err)
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("Failed to write schedule: %v", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		log.Printf("Failed to save schedule: %v", err)
	}
}

type haCalendarTime struct {
	DateTime string `json:"dateTime"`
	Date     string `json:"date"`
}

type haCalendarEvent struct {
	Start haCalendarTime `json:"start"`
	End   haCalendarTime `json:"end"`
}

func parseCalendarTime(v haCalendarTime, loc *time.Location) (time.Time, error) {
	if v.DateTime != "" {
		return time.Parse(time.RFC3339, v.DateTime)
	}
	return time.ParseInLocation(time.DateOnly, v.Date, loc)
}

type haClient struct {
	baseURL string
	token   string
	entity  string
	http    *http.Client
}

func newHAClientFromEnv() *haClient {
	base, token := strings.TrimRight(os.Getenv("HA_URL"), "/"), os.Getenv("HA_TOKEN")
	if base == "" || token == "" {
		return nil
	}
	entity := os.Getenv("HA_CALENDAR_ENTITY")
	if entity == "" {
		entity = defaultCalendarEntity
	}
	return &haClient{base, token, entity, &http.Client{Timeout: 20 * time.Second}}
}

func (c *haClient) outages(ctx context.Context, from, to time.Time) ([]scheduleInterval, error) {
	q := url.Values{"start": {from.Format(time.RFC3339)}, "end": {to.Format(time.RFC3339)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/calendars/"+c.entity+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Home Assistant returned %s", resp.Status)
	}
	var events []haCalendarEvent
	if err := json.Unmarshal(body, &events); err != nil {
		return nil, err
	}
	loc := localZone()
	out := make([]scheduleInterval, 0, len(events))
	for _, e := range events {
		// All-day entries are status markers ("Schedule Applies"), not outages.
		if e.Start.DateTime == "" || e.End.DateTime == "" {
			continue
		}
		start, err := parseCalendarTime(e.Start, loc)
		if err != nil {
			return nil, err
		}
		end, err := parseCalendarTime(e.End, loc)
		if err != nil {
			return nil, err
		}
		out = append(out, scheduleInterval{start, end})
	}
	return out, nil
}

func formatDayOutages(list []scheduleInterval, day time.Time, loc *time.Location) string {
	end := day.AddDate(0, 0, 1)
	var parts []string
	for _, i := range normalizeIntervals(clipIntervals(list, day, end)) {
		to := i.To.In(loc).Format("15:04")
		if !i.To.Before(end) {
			to = "24:00"
		}
		parts = append(parts, fmt.Sprintf("• %s – %s (%s)", i.From.In(loc).Format("15:04"), to, formatDuration(i.To.Sub(i.From))))
	}
	if len(parts) == 0 {
		return "відключень не заплановано ✅"
	}
	return "\n" + strings.Join(parts, "\n")
}

func scheduleText(list []scheduleInterval, now time.Time, withUpdated time.Time) string {
	loc := localZone()
	today := startOfDay(now, loc)
	tomorrow := today.AddDate(0, 0, 1)

	var b strings.Builder
	fmt.Fprintf(&b, "🗓 Графік відключень на сьогодні (%s): %s", today.Format("02.01"), formatDayOutages(list, today, loc))
	if next := clipIntervals(list, tomorrow, tomorrow.AddDate(0, 0, 1)); len(next) > 0 {
		fmt.Fprintf(&b, "\n\nНа завтра (%s): %s", tomorrow.Format("02.01"), formatDayOutages(list, tomorrow, loc))
	}

	for _, i := range normalizeIntervals(list) {
		if now.Before(i.From) || !now.Before(i.To) {
			continue
		}
		fmt.Fprintf(&b, "\n\nЗараз за графіком світла немає, очікується о %s.", i.To.In(loc).Format("15:04"))
		return b.String() + updatedSuffix(withUpdated, loc)
	}
	for _, i := range normalizeIntervals(list) {
		if i.From.After(now) {
			fmt.Fprintf(&b, "\n\nЗараз за графіком світло є, наступне відключення о %s.", i.From.In(loc).Format("15:04"))
			break
		}
	}
	return b.String() + updatedSuffix(withUpdated, loc)
}

func updatedSuffix(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return "\n\nОновлено: " + t.In(loc).Format("02.01 15:04")
}

func runScheduleSync(ctx context.Context, client *haClient, store *scheduleStore, interval time.Duration, send func(string) error) {
	sync := func() {
		now := time.Now()
		from := startOfDay(now, localZone())
		to := from.Add(scheduleLookahead)
		fresh, err := client.outages(ctx, from, to)
		if err != nil {
			log.Printf("Schedule sync failed: %v", err)
			return
		}
		changed, first := store.apply(fresh, from, to, now)
		if changed && !first {
			snap := store.snapshot()
			if err := send("🔄 Графік відключень оновлено.\n\n" + scheduleText(snap.Intervals, now, time.Time{})); err != nil {
				log.Printf("Failed to send schedule update: %v", err)
			}
		}
	}

	sync()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}
