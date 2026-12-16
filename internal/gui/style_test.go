package gui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestSegmentedSelect(t *testing.T) {
	test.NewTempApp(t)
	var got []string
	s := newSegmented([]string{"Off", "Light", "Strong"}, func(o string) { got = append(got, o) })

	s.SetSelected("Light")
	s.SetSelected("Light") // no change: no callback
	s.SetSelected("Bogus") // unknown: ignored
	if s.Selected() != "Light" || len(got) != 1 || got[0] != "Light" {
		t.Fatalf("selected %q, callbacks %v; want Light once", s.Selected(), got)
	}
	for i, b := range s.buttons {
		want := widget.LowImportance
		if s.options[i] == "Light" {
			want = widget.HighImportance
		}
		if b.Importance != want {
			t.Errorf("button %q importance %v, want %v", s.options[i], b.Importance, want)
		}
	}

	test.Tap(s.buttons[2])
	if s.Selected() != "Strong" || got[len(got)-1] != "Strong" {
		t.Fatalf("after tapping Strong: selected %q, callbacks %v", s.Selected(), got)
	}
}

func TestLevelMeterClamps(t *testing.T) {
	test.NewTempApp(t)
	m := newLevelMeter()
	for _, c := range []struct{ in, want float64 }{{0.5, 0.5}, {-1, 0}, {2, 1}} {
		m.SetValue(c.in)
		if m.Value() != c.want {
			t.Errorf("SetValue(%v): Value() = %v, want %v", c.in, m.Value(), c.want)
		}
	}
}

func TestLevelMeterFillWidth(t *testing.T) {
	test.NewTempApp(t)
	m := newLevelMeter()
	m.Resize(fyne.NewSize(200, 20))
	r := test.WidgetRenderer(m).(*meterRenderer)

	m.SetValue(0.25)
	if w := r.fill.Size().Width; w != 50 {
		t.Errorf("fill width %v at 25%% of 200, want 50", w)
	}
	m.SetValue(0)
	if r.fill.Visible() {
		t.Error("fill visible at 0")
	}
}

func TestBadgeActiveColours(t *testing.T) {
	test.NewTempApp(t)
	b := newBadge("3")
	r := test.WidgetRenderer(b).(*badgeRenderer)
	primary := b.Theme().Color(theme.ColorNamePrimary, fyne.CurrentApp().Settings().ThemeVariant())

	if r.bg.FillColor == primary {
		t.Error("inactive badge uses the accent colour")
	}
	b.SetActive(true)
	if !b.Active() || r.bg.FillColor != primary {
		t.Error("active badge does not use the accent colour")
	}
}

func TestSurfaceLayoutPadsContent(t *testing.T) {
	test.NewTempApp(t)
	content := widget.NewLabel("x")
	s := newSurface(colorNameSurface, 10, content)
	s.Tint = color.NRGBA{1, 2, 3, 4}
	s.Resize(fyne.NewSize(300, 100))
	test.WidgetRenderer(s).Layout(s.Size())

	if p := content.Position(); p.X != 10 || p.Y != 10 {
		t.Errorf("content at %v, want (10,10)", p)
	}
	if sz := content.Size(); sz.Width != 280 || sz.Height != 80 {
		t.Errorf("content size %v, want 280x80", sz)
	}
	if got, want := s.MinSize(), content.MinSize().AddWidthHeight(20, 20); got != want {
		t.Errorf("MinSize %v, want %v", got, want)
	}
}

func TestAppThemeVariants(t *testing.T) {
	th := appTheme{theme.DefaultTheme()}
	for _, n := range []fyne.ThemeColorName{colorNameSurface, colorNameTile, theme.ColorNameBackground, theme.ColorNamePrimary} {
		if th.Color(n, theme.VariantDark) == th.Color(n, theme.VariantLight) {
			t.Errorf("%s is the same in light and dark", n)
		}
	}
	// Panels must stand out from the window background in both variants.
	for _, v := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		if th.Color(colorNameSurface, v) == th.Color(theme.ColorNameBackground, v) {
			t.Errorf("variant %v: surface equals background", v)
		}
	}
}
