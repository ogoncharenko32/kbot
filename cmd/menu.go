package cmd

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"time"
	_ "time/tzdata"

	telebot "gopkg.in/telebot.v4"
)

const (
	btnLightText    = "💡 Світло зараз"
	btnGraphText    = "📊 Графік за добу"
	btnSubscribeTxt = "🔔 Підписатися"
	btnStopText     = "🔕 Відписатися"
	btnChatIDText   = "🆔 Chat ID"
)

var (
	mainMenu     = &telebot.ReplyMarkup{ResizeKeyboard: true, IsPersistent: true}
	btnLight     = mainMenu.Text(btnLightText)
	btnGraph     = mainMenu.Text(btnGraphText)
	btnSubscribe = mainMenu.Text(btnSubscribeTxt)
	btnStop      = mainMenu.Text(btnStopText)
	btnChatID    = mainMenu.Text(btnChatIDText)
)

func init() {
	mainMenu.Reply(
		mainMenu.Row(btnLight, btnGraph),
		mainMenu.Row(btnSubscribe, btnStop),
		mainMenu.Row(btnChatID),
	)
}

func botCommands() []telebot.Command {
	return []telebot.Command{
		{Text: "menu", Description: "Показати меню"},
		{Text: "light", Description: "Чи є світло зараз"},
		{Text: "graph", Description: "Графік світла за добу"},
		{Text: "start", Description: "Підписатися на сповіщення"},
		{Text: "stop", Description: "Відписатися від сповіщень"},
		{Text: "chatid", Description: "Показати Chat ID"},
	}
}

func showMenu(m telebot.Context) error {
	return m.Send("Оберіть дію:", mainMenu)
}

func sendPowerGraph(m telebot.Context, h *powerHistory) error {
	now := time.Now()
	events := h.snapshot()
	if len(events) == 0 {
		return m.Send("Даних про світло ще немає.", mainMenu)
	}
	data, err := renderPowerPNG(events, now, historyWindow)
	if err != nil {
		return m.Send(fmt.Sprintf("Не вдалося побудувати графік: %v", err), mainMenu)
	}
	photo := &telebot.Photo{
		File:    telebot.FromReader(bytes.NewReader(data)),
		Caption: powerCaption(events, now, historyWindow),
	}
	return m.Send(photo, mainMenu)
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

func powerCaption(events []powerEvent, now time.Time, window time.Duration) string {
	loc := localZone()
	list := outages(events, now, window)
	if len(list) == 0 {
		return "Світло за останню добу: відключень не було ✅"
	}

	var total time.Duration
	var b strings.Builder
	for _, o := range list {
		total += o.to.Sub(o.from)
		end := o.to.In(loc).Format("15:04")
		if o.to.Equal(now) {
			end = "зараз"
		}
		fmt.Fprintf(&b, "\n• %s – %s (%s)", o.from.In(loc).Format("02.01 15:04"), end, formatDuration(o.to.Sub(o.from)))
	}
	return fmt.Sprintf("Світло за останню добу\nБез світла: %s\nЗелений — є, червоний — немає, сірий — немає даних.%s",
		formatDuration(total), b.String())
}

// renderPowerPNG draws the same timeline as the SVG; Telegram cannot show SVG.
func renderPowerPNG(events []powerEvent, now time.Time, window time.Duration) ([]byte, error) {
	const width, height, barTop, barBottom = 960, 90, 10, 60

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{17, 24, 39, 255}), image.Point{}, draw.Src)
	fill := func(x1, x2, y1, y2 int, c color.Color) {
		draw.Draw(img, image.Rect(x1, y1, x2, y2), image.NewUniform(c), image.Point{}, draw.Src)
	}

	fill(0, width, barTop, barBottom, color.RGBA{107, 114, 128, 255})
	start := now.Add(-window)
	xOf := func(t time.Time) int {
		if t.Before(start) {
			return 0
		}
		return int(float64(t.Sub(start)) / float64(window) * width)
	}
	for i, e := range events {
		end := now
		if i+1 < len(events) {
			end = events[i+1].At
		}
		if !end.After(start) {
			continue
		}
		c := color.RGBA{34, 197, 94, 255}
		if !e.Up {
			c = color.RGBA{239, 68, 68, 255}
		}
		x1, x2 := xOf(e.At), xOf(end)
		if x2 <= x1 {
			x2 = x1 + 1
		}
		fill(x1, x2, barTop, barBottom, c)
	}

	// Ticks every 3 hours, taller every 6.
	for h := 0; h <= int(window.Hours()); h += 3 {
		x := h * width / int(window.Hours())
		if x >= width {
			x = width - 2
		}
		tick := 8
		if h%6 == 0 {
			tick = 16
		}
		fill(x, x+2, barBottom, barBottom+tick, color.RGBA{156, 163, 175, 255})
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
