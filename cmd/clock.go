package cmd

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sort"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	colUp      = color.RGBA{34, 197, 94, 255}
	colDown    = color.RGBA{239, 68, 68, 255}
	colUnknown = color.RGBA{75, 85, 99, 255}
	colPlanned = color.RGBA{245, 158, 11, 255}
	colTrack   = color.RGBA{31, 41, 55, 255}
	colBg      = color.RGBA{17, 24, 39, 255}
	colText    = color.RGBA{229, 231, 235, 255}
	colMuted   = color.RGBA{156, 163, 175, 255}
)

// stateAt returns 1 for power on, 0 for power off and -1 when there is no data.
func stateAt(events []powerEvent, t time.Time) int {
	i := sort.Search(len(events), func(i int) bool { return events[i].At.After(t) })
	if i == 0 {
		return -1
	}
	if events[i-1].Up {
		return 1
	}
	return 0
}

func currentState(events []powerEvent) (up bool, since time.Time, ok bool) {
	if len(events) == 0 {
		return false, time.Time{}, false
	}
	last := events[len(events)-1]
	return last.Up, last.At, true
}

func powerCaption(events []powerEvent, planned []scheduleInterval, now time.Time, window time.Duration) string {
	loc := localZone()
	var b strings.Builder

	if up, since, ok := currentState(events); ok {
		age := formatDuration(now.Sub(since))
		if up {
			fmt.Fprintf(&b, "💡 Зараз світло є (з %s, %s)\n", since.In(loc).Format("02.01 15:04"), age)
		} else {
			fmt.Fprintf(&b, "⚠️ Зараз світла немає (з %s, %s)\n", since.In(loc).Format("02.01 15:04"), age)
		}
	}

	list := outages(events, now, window)
	if len(list) == 0 {
		b.WriteString("\nВчора й сьогодні відключень не було ✅")
		b.WriteString(plannedCaption(planned, now, loc))
		return b.String()
	}

	var total time.Duration
	b.WriteString("\nСвітло було відсутнє вчора й сьогодні:")
	for _, o := range list {
		total += o.to.Sub(o.from)
		from := o.from.In(loc).Format("02.01 15:04")
		if o.to.Equal(now) {
			fmt.Fprintf(&b, "\n• з %s і досі (%s)", from, formatDuration(o.to.Sub(o.from)))
			continue
		}
		fmt.Fprintf(&b, "\n• з %s по %s (%s)", from, o.to.In(loc).Format("02.01 15:04"), formatDuration(o.to.Sub(o.from)))
	}
	fmt.Fprintf(&b, "\n\nРазом без світла: %s", formatDuration(total))
	b.WriteString(plannedCaption(planned, now, loc))
	return b.String()
}

func plannedCaption(planned []scheduleInterval, now time.Time, loc *time.Location) string {
	today := startOfDay(now, loc)
	day := normalizeIntervals(clipIntervals(planned, today, today.AddDate(0, 0, 1)))
	if len(day) == 0 {
		return ""
	}
	parts := make([]string, 0, len(day))
	for _, i := range day {
		to := i.To.In(loc).Format("15:04")
		if !i.To.Before(today.AddDate(0, 0, 1)) {
			to = "24:00"
		}
		parts = append(parts, i.From.In(loc).Format("15:04")+"–"+to)
	}
	return "\n\n🟧 За графіком на сьогодні: " + strings.Join(parts, ", ")
}

// renderPowerPNG draws yesterday and today on separate chronological timelines.
func renderPowerPNG(events []powerEvent, planned []scheduleInterval, now time.Time) ([]byte, error) {
	const (
		width      = 1100
		height     = 370
		plotX      = 175
		plotWidth  = 885
		barHeight  = 34
		yesterdayY = 115
		todayY     = 245
		planY      = 326
		planHeight = 14
	)

	loc := localZone()
	today := startOfDay(now, loc)
	yesterday := today.AddDate(0, 0, -1)
	tomorrow := today.AddDate(0, 0, 1)
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(colBg), image.Point{}, draw.Src)

	title, err := newFace(gobold.TTF, 30)
	if err != nil {
		return nil, err
	}
	small, err := newFace(goregular.TTF, 18)
	if err != nil {
		return nil, err
	}

	drawCentered(img, title, "Електропостачання за вчора і сьогодні", width/2, 32, colText)
	drawLegend(img, small, 190, 75, colUp, "Світло є")
	drawLegend(img, small, 390, 75, colDown, "Світла немає")
	drawLegend(img, small, 650, 75, colUnknown, "Немає даних")
	drawLegend(img, small, 880, 75, colPlanned, "За графіком")

	drawPowerDay(img, small, events, yesterday, today, today, "Вчора "+yesterday.Format("02.01"), plotX, plotWidth, yesterdayY, barHeight)
	drawPowerDay(img, small, events, today, tomorrow, now, "Сьогодні "+today.Format("02.01"), plotX, plotWidth, todayY, barHeight)

	drawCentered(img, small, "План", 82, float64(planY+planHeight/2), colMuted)
	draw.Draw(img, image.Rect(plotX, planY, plotX+plotWidth, planY+planHeight), image.NewUniform(colTrack), image.Point{}, draw.Src)
	for _, interval := range normalizeIntervals(clipIntervals(planned, today, tomorrow)) {
		x1 := graphX(interval.From, today, tomorrow, plotX, plotWidth)
		x2 := graphX(interval.To, today, tomorrow, plotX, plotWidth)
		if x2 > x1 {
			draw.Draw(img, image.Rect(x1, planY, x2, planY+planHeight), image.NewUniform(colPlanned), image.Point{}, draw.Src)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawPowerDay(
	img *image.RGBA,
	face font.Face,
	events []powerEvent,
	start, end, visibleEnd time.Time,
	label string,
	plotX, plotWidth, y, barHeight int,
) {
	drawCentered(img, face, label, 82, float64(y+barHeight/2), colText)
	draw.Draw(img, image.Rect(plotX, y, plotX+plotWidth, y+barHeight), image.NewUniform(colUnknown), image.Point{}, draw.Src)
	if visibleEnd.After(end) {
		visibleEnd = end
	}
	if visibleEnd.After(start) {
		state := stateAt(events, start)
		cursor := start
		for _, event := range events {
			if !event.At.After(start) {
				continue
			}
			if !event.At.Before(visibleEnd) {
				break
			}
			drawPowerSegment(img, start, end, cursor, event.At, state, plotX, plotWidth, y, barHeight)
			state = 0
			if event.Up {
				state = 1
			}
			cursor = event.At
		}
		drawPowerSegment(img, start, end, cursor, visibleEnd, state, plotX, plotWidth, y, barHeight)
	}

	for tick := start; tick.Before(end); tick = tick.Add(3 * time.Hour) {
		x := graphX(tick, start, end, plotX, plotWidth)
		drawLine(img, float64(x), float64(y-5), float64(x), float64(y+barHeight+5), 1.5, colMuted)
		drawCentered(img, face, tick.In(localZone()).Format("15:04"), float64(x), float64(y+barHeight+21), colMuted)
	}
	xEnd := plotX + plotWidth
	drawLine(img, float64(xEnd), float64(y-5), float64(xEnd), float64(y+barHeight+5), 1.5, colMuted)
	drawCentered(img, face, "24:00", float64(xEnd), float64(y+barHeight+21), colMuted)
}

func drawPowerSegment(
	img *image.RGBA,
	dayStart, dayEnd, from, to time.Time,
	state, plotX, plotWidth, y, height int,
) {
	if state < 0 || !to.After(from) {
		return
	}
	x1 := graphX(from, dayStart, dayEnd, plotX, plotWidth)
	x2 := graphX(to, dayStart, dayEnd, plotX, plotWidth)
	if x2 <= x1 {
		return
	}
	color := colUp
	if state == 0 {
		color = colDown
	}
	draw.Draw(img, image.Rect(x1, y, x2, y+height), image.NewUniform(color), image.Point{}, draw.Src)
}

func graphX(at, start, end time.Time, plotX, plotWidth int) int {
	fraction := float64(at.Sub(start)) / float64(end.Sub(start))
	if fraction < 0 {
		fraction = 0
	} else if fraction > 1 {
		fraction = 1
	}
	return plotX + int(fraction*float64(plotWidth))
}

func drawLegend(img *image.RGBA, face font.Face, x, y int, c color.RGBA, label string) {
	draw.Draw(img, image.Rect(x, y-8, x+18, y+8), image.NewUniform(c), image.Point{}, draw.Src)
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(colText),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.I(x + 25), Y: fixed.I(y + 7)},
	}
	d.DrawString(label)
}

func newFace(ttf []byte, size float64) (font.Face, error) {
	f, err := opentype.Parse(ttf)
	if err != nil {
		return nil, err
	}
	return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
}

func drawCentered(img *image.RGBA, face font.Face, text string, x, y float64, c color.Color) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face}
	w := d.MeasureString(text)
	metrics := face.Metrics()
	d.Dot = fixed.Point26_6{
		X: fixed.I(int(x)) - w/2,
		Y: fixed.I(int(y)) + (metrics.Ascent-metrics.Descent)/2,
	}
	d.DrawString(text)
}

func drawDisc(img *image.RGBA, cx, cy, r float64, c color.RGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			if math.Hypot(float64(x)-cx, float64(y)-cy) <= r {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func drawLine(img *image.RGBA, x1, y1, x2, y2, width float64, c color.RGBA) {
	steps := int(math.Hypot(x2-x1, y2-y1)) * 2
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		drawDisc(img, x1+(x2-x1)*t, y1+(y2-y1)*t, width/2, c)
	}
}
