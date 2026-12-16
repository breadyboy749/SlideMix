package gui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Extra colour names the app theme provides.
const (
	colorNameSurface fyne.ThemeColorName = "slidemixSurface" // panels
	colorNameTile    fyne.ThemeColorName = "slidemixTile"    // items inside a panel
)

// appTheme is Fyne's default theme (light/dark follows the OS) with a flatter,
// layered palette, rounder corners and the accent colour of the app icon.
type appTheme struct{ fyne.Theme }

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}
}

func (t appTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	dark := v == theme.VariantDark
	pick := func(d, l uint32) color.Color {
		if dark {
			return rgb(d)
		}
		return rgb(l)
	}
	switch n {
	case theme.ColorNamePrimary:
		return pick(0x818cf8, 0x4f46e5)
	case theme.ColorNameFocus:
		return color.NRGBA{0x63, 0x66, 0xf1, 0x66}
	case theme.ColorNameSelection:
		return color.NRGBA{0x63, 0x66, 0xf1, 0x40}
	case theme.ColorNameBackground:
		return pick(0x111318, 0xf3f4f7)
	case colorNameSurface, theme.ColorNameOverlayBackground, theme.ColorNameMenuBackground:
		return pick(0x1a1d24, 0xffffff)
	case colorNameTile:
		return pick(0x21252e, 0xf6f7f9)
	case theme.ColorNameInputBackground:
		return pick(0x2a2e38, 0xeceef2)
	case theme.ColorNameInputBorder:
		return pick(0x585e6c, 0xb9bec8) // also unchecked check boxes
	case theme.ColorNameButton:
		return pick(0x2e3340, 0xe6e8ee)
	case theme.ColorNameDisabledButton:
		return pick(0x252932, 0xeceef2)
	case theme.ColorNameDisabled: // also muted (low importance) text
		return pick(0x7f8591, 0x878c97)
	case theme.ColorNamePlaceHolder:
		return pick(0x6b717d, 0x9aa0aa)
	case theme.ColorNameSeparator:
		return pick(0x2a2e38, 0xe4e6eb)
	case theme.ColorNameHover:
		if dark {
			return color.NRGBA{0xff, 0xff, 0xff, 0x0f}
		}
		return color.NRGBA{0x00, 0x00, 0x00, 0x0d}
	case theme.ColorNameScrollBar:
		if dark {
			return color.NRGBA{0xff, 0xff, 0xff, 0x30}
		}
		return color.NRGBA{0x00, 0x00, 0x00, 0x30}
	}
	return t.Theme.Color(n, v)
}

func (t appTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameInputRadius, theme.SizeNameButtonRadius:
		return 8
	case theme.SizeNameSelectionRadius, theme.SizeNamePopupRadius, theme.SizeNameMenuRadius:
		return 8
	case theme.SizeNameCardRadius, theme.SizeNameDialogRadius:
		return 14
	case theme.SizeNameInputBorder:
		return 1
	}
	return t.Theme.Size(n)
}

// ---------------------------------------------------------------- surface

// surface is a rounded, filled box around its content. Its colours come from
// the theme, so it follows light/dark switches.
type surface struct {
	widget.BaseWidget
	Content fyne.CanvasObject
	Fill    fyne.ThemeColorName
	// Tint, if set, is drawn over Fill (e.g. a translucent warning colour).
	Tint   color.Color
	Stroke color.Color
	Radius float32
	Pad    float32 // inner padding on every side
}

func newSurface(fill fyne.ThemeColorName, pad float32, content fyne.CanvasObject) *surface {
	s := &surface{}
	s.init(fill, pad, content)
	s.ExtendBaseWidget(s)
	return s
}

// init sets the fields; types embedding surface call it and then
// ExtendBaseWidget with themselves, so Fyne caches one renderer per widget.
func (s *surface) init(fill fyne.ThemeColorName, pad float32, content fyne.CanvasObject) {
	s.Content, s.Fill, s.Radius, s.Pad = content, fill, 12, pad
}

func (s *surface) CreateRenderer() fyne.WidgetRenderer {
	r := &surfaceRenderer{s: s, bg: canvas.NewRectangle(color.Transparent), tint: canvas.NewRectangle(color.Transparent)}
	r.Refresh()
	return r
}

type surfaceRenderer struct {
	s        *surface
	bg, tint *canvas.Rectangle
}

func (r *surfaceRenderer) Layout(size fyne.Size) {
	r.bg.Resize(size)
	r.tint.Resize(size)
	if c := r.s.Content; c != nil {
		c.Move(fyne.NewPos(r.s.Pad, r.s.Pad))
		c.Resize(size.SubtractWidthHeight(2*r.s.Pad, 2*r.s.Pad))
	}
}

func (r *surfaceRenderer) MinSize() fyne.Size {
	min := fyne.NewSize(0, 0)
	if c := r.s.Content; c != nil && c.Visible() {
		min = c.MinSize()
	}
	return min.AddWidthHeight(2*r.s.Pad, 2*r.s.Pad)
}

func (r *surfaceRenderer) Refresh() {
	th := r.s.Theme()
	v := fyne.CurrentApp().Settings().ThemeVariant()
	r.bg.FillColor = th.Color(r.s.Fill, v)
	r.bg.CornerRadius = r.s.Radius
	r.tint.FillColor = color.Transparent
	if r.s.Tint != nil {
		r.tint.FillColor = r.s.Tint
	}
	r.tint.StrokeColor = color.Transparent
	r.tint.StrokeWidth = 0
	if r.s.Stroke != nil {
		r.tint.StrokeColor = r.s.Stroke
		r.tint.StrokeWidth = 1
	}
	r.tint.CornerRadius = r.s.Radius
	r.bg.Refresh()
	r.tint.Refresh()
	r.Layout(r.s.Size())
	if c := r.s.Content; c != nil {
		c.Refresh()
	}
}

func (r *surfaceRenderer) Objects() []fyne.CanvasObject {
	objs := []fyne.CanvasObject{r.bg, r.tint}
	if r.s.Content != nil {
		objs = append(objs, r.s.Content)
	}
	return objs
}

func (r *surfaceRenderer) Destroy() {}

// ---------------------------------------------------------------- panel

// panel is a titled section of the window: a rounded surface with a bold
// heading, an optional muted description and the content below.
type panel struct {
	surface
	title    *widget.Label
	subtitle *widget.Label
}

func newPanel(title, subtitle string, content fyne.CanvasObject) *panel {
	p := &panel{
		title:    widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		subtitle: widget.NewLabel(subtitle),
	}
	p.title.SizeName = theme.SizeNameSubHeadingText
	p.title.Wrapping = fyne.TextWrapWord
	p.subtitle.Importance = widget.LowImportance
	p.subtitle.Wrapping = fyne.TextWrapWord
	if subtitle == "" {
		p.subtitle.Hide()
	}
	// The labels' own padding already spaces the heading; pull it closer
	// to its description.
	head := container.New(layout.NewCustomPaddedVBoxLayout(-2*theme.Padding()), p.title, p.subtitle)
	p.init(colorNameSurface, theme.Padding()*3, container.NewVBox(head, content))
	p.ExtendBaseWidget(p)
	return p
}

// SetTitle changes the heading.
func (p *panel) SetTitle(s string) { p.title.SetText(s) }

// ---------------------------------------------------------------- level meter

// levelMeter is a slim rounded bar showing a value from 0 to 1.
type levelMeter struct {
	widget.BaseWidget
	value float64
}

func newLevelMeter() *levelMeter {
	m := &levelMeter{}
	m.ExtendBaseWidget(m)
	return m
}

// SetValue shows v, clamped to 0…1.
func (m *levelMeter) SetValue(v float64) {
	v = min(max(v, 0), 1)
	if v == m.value {
		return
	}
	m.value = v
	m.Refresh()
}

// Value is the value shown.
func (m *levelMeter) Value() float64 { return m.value }

func (m *levelMeter) CreateRenderer() fyne.WidgetRenderer {
	r := &meterRenderer{m: m, track: canvas.NewRectangle(color.Transparent), fill: canvas.NewRectangle(color.Transparent)}
	r.Refresh()
	return r
}

type meterRenderer struct {
	m           *levelMeter
	track, fill *canvas.Rectangle
}

const meterHeight = 6

func (r *meterRenderer) Layout(size fyne.Size) {
	y := (size.Height - meterHeight) / 2
	r.track.Move(fyne.NewPos(0, y))
	r.track.Resize(fyne.NewSize(size.Width, meterHeight))
	w := float32(r.m.value) * size.Width
	if w > 0 && w < meterHeight {
		w = meterHeight // keep the rounded end visible for small values
	}
	r.fill.Move(fyne.NewPos(0, y))
	r.fill.Resize(fyne.NewSize(w, meterHeight))
	r.fill.Hidden = r.m.value <= 0
}

func (r *meterRenderer) MinSize() fyne.Size { return fyne.NewSize(40, meterHeight) }

func (r *meterRenderer) Refresh() {
	th := r.m.Theme()
	v := fyne.CurrentApp().Settings().ThemeVariant()
	r.track.FillColor = th.Color(theme.ColorNameInputBackground, v)
	r.fill.FillColor = th.Color(theme.ColorNamePrimary, v)
	r.track.CornerRadius = meterHeight / 2
	r.fill.CornerRadius = meterHeight / 2
	r.Layout(r.m.Size())
	r.track.Refresh()
	r.fill.Refresh()
}

func (r *meterRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.track, r.fill} }
func (r *meterRenderer) Destroy()                     {}

// ---------------------------------------------------------------- badge

// badge is a small rounded square with a number, lit in the accent colour
// while active (the slider is being moved).
type badge struct {
	widget.BaseWidget
	text   string
	active bool
}

func newBadge(text string) *badge {
	b := &badge{text: text}
	b.ExtendBaseWidget(b)
	return b
}

// SetActive lights the badge up or dims it.
func (b *badge) SetActive(on bool) {
	if b.active == on {
		return
	}
	b.active = on
	b.Refresh()
}

// Active reports whether the badge is lit.
func (b *badge) Active() bool { return b.active }

func (b *badge) CreateRenderer() fyne.WidgetRenderer {
	r := &badgeRenderer{b: b, bg: canvas.NewRectangle(color.Transparent), text: canvas.NewText(b.text, color.Black)}
	r.text.TextStyle.Bold = true
	r.text.Alignment = fyne.TextAlignCenter
	r.Refresh()
	return r
}

type badgeRenderer struct {
	b    *badge
	bg   *canvas.Rectangle
	text *canvas.Text
}

const badgeSize = 30

func (r *badgeRenderer) Layout(size fyne.Size) {
	pos := fyne.NewPos((size.Width-badgeSize)/2, (size.Height-badgeSize)/2)
	r.bg.Move(pos)
	r.bg.Resize(fyne.NewSquareSize(badgeSize))
	ts := r.text.MinSize()
	r.text.Move(fyne.NewPos(pos.X, pos.Y+(badgeSize-ts.Height)/2))
	r.text.Resize(fyne.NewSize(badgeSize, ts.Height))
}

func (r *badgeRenderer) MinSize() fyne.Size { return fyne.NewSquareSize(badgeSize) }

func (r *badgeRenderer) Refresh() {
	th := r.b.Theme()
	v := fyne.CurrentApp().Settings().ThemeVariant()
	if r.b.active {
		r.bg.FillColor = th.Color(theme.ColorNamePrimary, v)
		r.text.Color = th.Color(theme.ColorNameForegroundOnPrimary, v)
	} else {
		r.bg.FillColor = th.Color(theme.ColorNameInputBackground, v)
		r.text.Color = th.Color(theme.ColorNameForeground, v)
	}
	r.bg.CornerRadius = 8
	r.text.Text = r.b.text
	r.text.TextSize = th.Size(theme.SizeNameText)
	r.Layout(r.b.Size())
	r.bg.Refresh()
	r.text.Refresh()
}

func (r *badgeRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.bg, r.text} }
func (r *badgeRenderer) Destroy()                     {}

// ---------------------------------------------------------------- segmented

// segmented is a row of mutually exclusive buttons (a segmented control),
// a more compact alternative to a horizontal radio group.
type segmented struct {
	surface
	options   []string
	buttons   []*widget.Button
	selected  string
	OnChanged func(string)
}

func newSegmented(options []string, onChanged func(string)) *segmented {
	s := &segmented{options: options, OnChanged: onChanged}
	grid := container.NewGridWithColumns(len(options))
	for _, o := range options {
		b := widget.NewButton(o, func() { s.SetSelected(o) })
		b.Importance = widget.LowImportance
		s.buttons = append(s.buttons, b)
		grid.Add(b)
	}
	s.init(theme.ColorNameInputBackground, 2, grid)
	s.Radius = 10
	s.ExtendBaseWidget(s)
	return s
}

// SetSelected selects option o and calls OnChanged if it changed.
func (s *segmented) SetSelected(o string) {
	if o == s.selected || !contains(s.options, o) {
		return
	}
	for i, opt := range s.options {
		want := widget.LowImportance
		if opt == o {
			want = widget.HighImportance
		}
		if s.buttons[i].Importance != want {
			s.buttons[i].Importance = want
			s.buttons[i].Refresh()
		}
	}
	s.selected = o
	if s.OnChanged != nil {
		s.OnChanged(o)
	}
}

// Selected is the selected option ("" if none).
func (s *segmented) Selected() string { return s.selected }
