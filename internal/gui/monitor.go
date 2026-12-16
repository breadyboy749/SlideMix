package gui

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"slidemix/internal/config"
	"slidemix/internal/serialio"
)

// monitorWindow shows every input arriving on the serial port, live, so the
// user can tell which physical slider is which and how noisy each one is.
type monitorWindow struct {
	u   *ui
	win fyne.Window

	line    *widget.Label
	rate    *widget.Label
	waiting *widget.Label
	rowsBox *fyne.Container
	rows    []*monitorRow
	advice  *widget.Label
	fix     *widget.Button
	fixTo   string // smoothing level the fix button applies
}

type monitorRow struct {
	name   *widget.Label
	raw    *widget.Label
	bar    *levelMeter
	level  *widget.Label
	noise  *canvas.Text
	object fyne.CanvasObject
}

// openMonitor shows the monitor window, creating it if needed.
func (u *ui) openMonitor() {
	if u.monitor != nil {
		u.monitor.win.Show()
		u.monitor.win.RequestFocus()
		return
	}
	m := &monitorWindow{u: u}
	m.win = u.app.NewWindow("SlideMix – Serial inputs")
	m.win.Resize(fyne.NewSize(720, 520))

	intro := widget.NewLabel("Move one slider at a time. Its row lights up here and in the main " +
		"window, so you can see which number to map it to. Keep the sliders still for a few " +
		"seconds to measure how steady they are.")
	intro.Wrapping = fyne.TextWrapWord

	m.line = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	m.line.Truncation = fyne.TextTruncateEllipsis
	m.rate = widget.NewLabel("")
	m.rate.Importance = widget.LowImportance
	lineBox := container.NewBorder(nil, nil, widget.NewLabelWithStyle("Last line:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), m.rate, m.line)

	m.waiting = widget.NewLabel("Waiting for data… connect to the board in the main window.")
	m.rowsBox = container.New(layout.NewCustomPaddedVBoxLayout(theme.Padding()*2), m.waiting)

	m.advice = widget.NewLabel("")
	m.advice.Wrapping = fyne.TextWrapWord
	m.fix = widget.NewButtonWithIcon("", theme.ConfirmIcon(), func() {
		if m.fixTo != "" {
			u.setSmoothing(m.fixTo)
		}
	})
	m.fix.Importance = widget.HighImportance
	m.fix.Hide()
	adviceCard := newPanel("Steadiness", "", container.NewVBox(m.advice, container.NewHBox(m.fix)))

	m.win.SetContent(container.NewVScroll(container.New(layout.NewCustomPaddedLayout(12, 16, 16, 16),
		container.New(layout.NewCustomPaddedVBoxLayout(theme.Padding()*3),
			intro, newSurface(colorNameSurface, theme.Padding()*2, lineBox), m.rowsBox, adviceCard))))
	m.win.SetOnClosed(func() { u.monitor = nil })
	u.monitor = m
	m.win.Show()
}

func (m *monitorWindow) ensureRows(n int) {
	before := len(m.rows)
	defer func() {
		if len(m.rows) != before {
			// rows changed height: lay out the whole window again
			m.win.Content().Refresh()
		}
	}()
	if n > 0 && m.waiting.Visible() {
		m.rowsBox.Remove(m.waiting)
		m.waiting.Hide()
	}
	for len(m.rows) < n {
		r := &monitorRow{}
		r.name = widget.NewLabelWithStyle(fmt.Sprintf("Input %d", len(m.rows)+1), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		r.raw = widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{Monospace: true})
		r.bar = newLevelMeter()
		r.level = widget.NewLabel("")
		r.noise = canvas.NewText("", theme.Color(theme.ColorNameForeground))
		r.noise.TextSize = theme.TextSize() * 0.9

		left := container.NewGridWrap(fyne.NewSize(150, r.name.MinSize().Height),
			container.NewBorder(nil, nil, r.name, r.raw))
		right := container.NewGridWrap(fyne.NewSize(270, r.name.MinSize().Height),
			container.NewBorder(nil, nil, r.level, nil, container.NewHBox(widget.NewLabel(""), r.noise)))
		r.object = newSurface(colorNameTile, theme.Padding(), container.NewBorder(nil, nil, left, right, r.bar))
		m.rows = append(m.rows, r)
		m.rowsBox.Add(r.object)
	}
	for len(m.rows) > n && n > 0 {
		last := m.rows[len(m.rows)-1]
		m.rowsBox.Remove(last.object)
		m.rows = m.rows[:len(m.rows)-1]
	}
}

func (m *monitorWindow) show(in serialio.Inputs, smoothing string) {
	m.ensureRows(len(in.Inputs))
	m.line.SetText(in.Line)
	if in.Rate > 0 {
		m.rate.SetText(fmt.Sprintf("%.0f lines/s", in.Rate))
	}

	worstRaw, worstSmooth, smoothNoise := serialio.NoiseUnknown, serialio.NoiseUnknown, -1
	for i, info := range in.Inputs {
		smoothNoise = max(smoothNoise, info.SmoothNoise)
		r := m.rows[i]
		if info.Moving {
			r.name.Importance = widget.HighImportance
			r.name.SetText(fmt.Sprintf("Input %d ←", i+1))
		} else {
			r.name.Importance = widget.MediumImportance
			r.name.SetText(fmt.Sprintf("Input %d", i+1))
		}
		r.raw.SetText(fmt.Sprint(info.Raw))
		r.bar.SetValue(float64(info.Raw) / serialio.MaxRaw)
		if info.Level >= 0 {
			r.level.SetText(fmt.Sprintf("→ %.0f%%", info.Level*100))
		}

		rating := serialio.RateNoise(info.RawNoise)
		worstRaw = max(worstRaw, rating)
		worstSmooth = max(worstSmooth, serialio.RateNoise(info.SmoothNoise))
		r.noise.Text = noiseText(info, smoothing)
		r.noise.Color = noiseColor(rating)
		r.noise.Refresh()
	}
	m.showAdvice(worstRaw, worstSmooth, smoothNoise, smoothing)
}

func noiseText(info serialio.InputInfo, smoothing string) string {
	if info.RawNoise < 0 {
		return "measuring…"
	}
	label := map[int]string{
		serialio.NoiseSteady: "steady",
		serialio.NoiseSlight: "slightly noisy",
		serialio.NoiseShaky:  "noisy",
	}[serialio.RateNoise(info.RawNoise)]
	s := fmt.Sprintf("%s ±%d", label, (info.RawNoise+1)/2)
	if smoothing != config.SmoothOff && info.SmoothNoise >= 0 {
		s += fmt.Sprintf(" → ±%d", (info.SmoothNoise+1)/2)
	}
	return s
}

func noiseColor(rating int) color.Color {
	switch rating {
	case serialio.NoiseSteady:
		return color.NRGBA{0x22, 0xc5, 0x5e, 0xff}
	case serialio.NoiseSlight:
		return color.NRGBA{0xf5, 0x9e, 0x0b, 0xff}
	case serialio.NoiseShaky:
		return color.NRGBA{0xef, 0x44, 0x44, 0xff}
	default:
		return theme.Color(theme.ColorNamePlaceHolder)
	}
}

var smoothingRank = map[string]int{config.SmoothOff: 0, config.SmoothLight: 1, config.SmoothStrong: 2}

func (m *monitorWindow) showAdvice(worstRaw, worstSmooth, smoothNoise int, smoothing string) {
	want, text := "", ""
	switch worstRaw {
	case serialio.NoiseUnknown:
		text = "Measuring… keep the sliders still for a few seconds."
	case serialio.NoiseSteady:
		text = "Your sliders are steady. Smoothing can stay on Light (or Off for the fastest response)."
	case serialio.NoiseSlight:
		want = config.SmoothLight
		text = "Your sliders are slightly noisy. Light smoothing handles this without noticeable delay."
	default:
		want = config.SmoothStrong
		text = "At least one slider is noisy or jumps around. Strong smoothing ignores spikes and " +
			"calms the wobble, at the cost of a slightly slower response."
	}
	handled := want != "" && smoothingRank[smoothing] >= smoothingRank[want] && worstSmooth != serialio.NoiseShaky
	if handled {
		text = fmt.Sprintf("Smoothing is handling the noise: after smoothing, the worst slider "+
			"wobbles by only ±%d (out of 1023).", (smoothNoise+1)/2)
	}
	if smoothing == config.SmoothStrong && worstSmooth == serialio.NoiseShaky {
		text += "\n\nIt is still noisy after Strong smoothing. Also set Noise filter to High, and check " +
			"the wiring: a loose ground wire or a long unshielded cable is the usual cause."
	}

	if want != "" && smoothingRank[want] > smoothingRank[smoothing] {
		m.fixTo = want
		m.fix.SetText(fmt.Sprintf("Use %s smoothing", map[string]string{
			config.SmoothLight: "Light", config.SmoothStrong: "Strong"}[want]))
		m.fix.Show()
	} else {
		m.fixTo = ""
		m.fix.Hide()
	}
	if m.advice.Text != text {
		m.advice.SetText(text)
	}
}
