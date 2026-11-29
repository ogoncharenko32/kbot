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

func plannedAt(list []scheduleInterval, t time.Time) bool {
	for _, i := range list {
		if !t.Before(i.From) && t.Before(i.To) {
			return true
		}
	}
	return false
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
		b.WriteString("\nЗа останню добу відключень не було ✅")
		b.WriteString(plannedCaption(planned, now, loc))
		return b.String()
	}

	var total time.Duration
	b.WriteString("\nСвітло було відсутнє:")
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

// renderPowerPNG draws a 24-hour analog dial. The main ring shows the last 24 hours
// ending at the hand (now): midnight is at the top, time runs clockwise. The thin
// outer orange arc is the planned schedule for today, drawn apart from actual data.
func renderPowerPNG(events []powerEvent, planned []scheduleInterval, now time.Time, window time.Duration) ([]byte, error) {
	const size = 900
	const cx, cy = size / 2, size / 2
	const rOut, rIn = 335.0, 255.0
	const rSchedOut, rSchedIn = rOut + 22, rOut + 8

	loc := localZone()
	nowLocal := now.In(loc)
	dayStart := startOfDay(now, loc)
	nowFrac := float64(nowLocal.Hour()*3600+nowLocal.Minute()*60+nowLocal.Second()) / 86400

	// Maps a point of the ring (angle fraction, 0 = midnight) to a moment in the window.
	timeAt := func(frac float64) time.Time {
		delta := math.Mod(nowFrac-frac+2, 1)
		return now.Add(-time.Duration(delta * float64(window)))
	}
	stateColor := func(s int) color.RGBA {
		switch s {
		case 1:
			return colUp
		case 0:
			return colDown
		}
		return colUnknown
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.NewUniform(colBg), image.Point{}, draw.Src)

	const ss = 3
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			if d := math.Hypot(dx, dy); d < rIn-2 || d > rSchedOut+2 {
				continue
			}
			var r, g, bl, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := dx + (float64(sx)+0.5)/ss - 0.5
					py := dy + (float64(sy)+0.5)/ss - 0.5
					d := math.Hypot(px, py)
					frac := math.Atan2(px, -py) / (2 * math.Pi)
					if frac < 0 {
						frac++
					}
					var c color.RGBA
					switch {
					case d >= rIn && d <= rOut:
						c = stateColor(stateAt(events, timeAt(frac)))
					case d >= rSchedIn && d <= rSchedOut:
						c = colTrack
						if plannedAt(planned, dayStart.Add(time.Duration(frac*float64(24*time.Hour)))) {
							c = colPlanned
						}
					default:
						continue
					}
					r += float64(c.R)
					g += float64(c.G)
					bl += float64(c.B)
					a++
				}
			}
			if a == 0 {
				continue
			}
			cov := a / (ss * ss)
			bg := img.RGBAAt(x, y)
			mix := func(fg, bgc float64) uint8 { return uint8(fg/a*cov + bgc*(1-cov)) }
			img.SetRGBA(x, y, color.RGBA{mix(r, float64(bg.R)), mix(g, float64(bg.G)), mix(bl, float64(bg.B)), 255})
		}
	}

	regular, err := newFace(goregular.TTF, 30)
	if err != nil {
		return nil, err
	}
	small, err := newFace(goregular.TTF, 26)
	if err != nil {
		return nil, err
	}
	bold, err := newFace(gobold.TTF, 58)
	if err != nil {
		return nil, err
	}

	// Hour ticks and labels every 3 hours.
	for h := 0; h < 24; h++ {
		ang := float64(h) / 24 * 2 * math.Pi
		sin, cos := math.Sin(ang), -math.Cos(ang)
		inner, outer := rSchedOut+6, rSchedOut+16
		if h%3 == 0 {
			outer = rSchedOut + 26
		}
		drawLine(img, cx+inner*sin, cy+inner*cos, cx+outer*sin, cy+outer*cos, 3, colMuted)
		if h%3 == 0 {
			drawCentered(img, regular, fmt.Sprintf("%02d", h), cx+(rSchedOut+54)*sin, cy+(rSchedOut+54)*cos, colText)
		}
	}

	// Hand pointing at the current time.
	ang := nowFrac * 2 * math.Pi
	drawLine(img, cx, cy, cx+(rOut+2)*math.Sin(ang), cy-(rOut+2)*math.Cos(ang), 8, colText)
	drawDisc(img, cx, cy, 14, colText)

	// Status in the middle, below the hand's hub.
	label, col := "Світла немає", colDown
	detail := ""
	if up, since, ok := currentState(events); ok {
		if up {
			label, col = "Світло є", colUp
		}
		detail = fmt.Sprintf("з %s", since.In(loc).Format("02.01 15:04"))
	} else {
		label, col = "Немає даних", colMuted
	}
	drawCentered(img, bold, label, cx, cy+110, col)
	if detail != "" {
		drawCentered(img, small, detail, cx, cy+160, colMuted)
	}
	drawCentered(img, small, nowLocal.Format("15:04"), cx, cy-90, colText)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
