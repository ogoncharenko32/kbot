package cmd

import (
	"bytes"
	"fmt"
	"time"
	_ "time/tzdata"

	telebot "gopkg.in/telebot.v4"
)

const (
	btnLightText    = "💡 Світло зараз"
	btnGraphText    = "📊 Графік електроенергії"
	btnScheduleText = "🗓 Графік відключень на сьогодні"
	btnSubscribeTxt = "🔔 Підписатися"
	btnStopText     = "🔕 Відписатися"
	btnChatIDText   = "🆔 Chat ID"
)

var (
	mainMenu     = &telebot.ReplyMarkup{ResizeKeyboard: true, IsPersistent: true}
	btnLight     = mainMenu.Text(btnLightText)
	btnGraph     = mainMenu.Text(btnGraphText)
	btnSchedule  = mainMenu.Text(btnScheduleText)
	btnSubscribe = mainMenu.Text(btnSubscribeTxt)
	btnStop      = mainMenu.Text(btnStopText)
	btnChatID    = mainMenu.Text(btnChatIDText)
)

func init() {
	mainMenu.Reply(
		mainMenu.Row(btnLight, btnGraph),
		mainMenu.Row(btnSchedule),
		mainMenu.Row(btnSubscribe, btnStop),
		mainMenu.Row(btnChatID),
	)
}

func botCommands() []telebot.Command {
	return []telebot.Command{
		{Text: "menu", Description: "Показати меню"},
		{Text: "light", Description: "Чи є світло зараз"},
		{Text: "graph", Description: "Графік електроенергії"},
		{Text: "schedule", Description: "Графік відключень на сьогодні"},
		{Text: "start", Description: "Підписатися на сповіщення"},
		{Text: "stop", Description: "Відписатися від сповіщень"},
		{Text: "chatid", Description: "Показати Chat ID"},
	}
}

func showMenu(m telebot.Context) error {
	return m.Send("Оберіть дію:", mainMenu)
}

func sendPowerGraph(m telebot.Context, h *powerHistory, sched *scheduleStore) error {
	now := time.Now()
	events := h.snapshot()
	if len(events) == 0 {
		return m.Send("Даних про світло ще немає.", mainMenu)
	}
	planned := sched.snapshot().Intervals
	graphStart := startOfDay(now, localZone()).AddDate(0, 0, -1)
	window := now.Sub(graphStart)
	data, err := renderPowerPNG(events, planned, now)
	if err != nil {
		return m.Send(fmt.Sprintf("Не вдалося побудувати графік: %v", err), mainMenu)
	}
	photo := &telebot.Photo{
		File:    telebot.FromReader(bytes.NewReader(data)),
		Caption: powerCaption(events, planned, now, window),
	}
	return m.Send(photo, mainMenu)
}

func sendSchedule(m telebot.Context, store *scheduleStore, enabled bool) error {
	if !enabled {
		return m.Send("Розклад відключень не налаштовано.", mainMenu)
	}
	data := store.snapshot()
	if data.Updated.IsZero() {
		return m.Send("Розклад ще не завантажено, спробуйте за кілька хвилин.", mainMenu)
	}
	return m.Send(scheduleText(data.Intervals, time.Now(), data.Updated), mainMenu)
}

func localZone() *time.Location {
	if loc, err := time.LoadLocation("Europe/Kyiv"); err == nil {
		return loc
	}
	return time.Local
}

type outage struct{ from, to time.Time }

func outages(events []powerEvent, now time.Time, window time.Duration) []outage {
	start := now.Add(-window)
	var result []outage
	for i, e := range events {
		if e.Up {
			continue
		}
		end := now
		if i+1 < len(events) {
			end = events[i+1].At
		}
		if !end.After(start) {
			continue
		}
		from := e.At
		if from.Before(start) {
			from = start
		}
		result = append(result, outage{from, end})
	}
	return result
}

func formatDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d хв", m)
	case m == 0:
		return fmt.Sprintf("%d год", h)
	}
	return fmt.Sprintf("%d год %d хв", h, m)
}
