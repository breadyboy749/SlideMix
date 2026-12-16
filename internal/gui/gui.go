// Package gui is the Fyne desktop interface: a settings window plus a tray icon.
package gui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"slidemix/assets"
	"slidemix/internal/config"
	"slidemix/internal/engine"
	"slidemix/internal/mixer"
	"slidemix/internal/restart"
	"slidemix/internal/serialio"
	"slidemix/internal/version"
)

const appID = "app.slidemix"

// saveDelay batches rapid edits (typing) into one save.
const saveDelay = 400 * time.Millisecond

// Options configures Run.
type Options struct {
	Log        *slog.Logger
	Engine     *engine.Engine
	ConfigPath string
	ConfigDir  string
	// LoadError is shown to the user once if the config file was unreadable.
	LoadError error
	// Executable is the program file updates replace ("" disables updates).
	Executable string
}

type ui struct {
	ctx  context.Context // cancelled when the app stops
	opts Options
	log  *slog.Logger
	eng  *engine.Engine
	app  fyne.App
	win  fyne.Window
	tray desktop.App // nil when the platform has no tray support

	cfg   config.Config // owned by the UI goroutine
	saves chan config.Config

	statusDot   *canvas.Circle
	statusText  *widget.Label
	connectBtn  *widget.Button
	portEntry   *widget.SelectEntry
	baudSelect  *widget.Select
	sliderBox   *fyne.Container
	rows        []*sliderRow
	trayConnect *fyne.MenuItem
	trayMenu    *fyne.Menu
	lastState   serialio.State
	smoothRadio *segmented
	monitor     *monitorWindow // nil when closed

	banner     *panel // "replug your board" instructions
	bannerText *widget.Label
	waiting    bool // the board is missing and the user was asked to replug it
	restart    bool // relaunch after quitting
	// restartAutomatic marks a restart SlideMix decided on (rate-limited).
	restartAutomatic bool

	upd updater
}

type sliderRow struct {
	badge  *badge
	meter  *levelMeter
	pct    *widget.Label
	entry  *widget.Entry
	object fyne.CanvasObject
}

// Run builds the interface and blocks until the user quits. If SlideMix
// should be relaunched, restart is true (the caller does that after
// cleanup); automatic marks restarts that count towards the limit.
func Run(opts Options) (relaunch, automatic bool) {
	a := app.NewWithID(appID)
	a.Settings().SetTheme(appTheme{theme.DefaultTheme()})
	icon := fyne.NewStaticResource("icon.png", assets.Icon)
	a.SetIcon(icon)

	u := &ui{
		opts:  opts,
		log:   opts.Log,
		eng:   opts.Engine,
		app:   a,
		cfg:   opts.Engine.Config(),
		saves: make(chan config.Config, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.ctx = ctx
	u.win = a.NewWindow("SlideMix")
	u.win.SetIcon(icon)
	u.win.Resize(fyne.NewSize(600, 760))
	u.win.SetContent(u.build(icon))

	if d, ok := a.(desktop.App); ok {
		u.tray = d
		u.setupTray(icon)
	}
	u.win.SetCloseIntercept(func() {
		if u.cfg.CloseToTray && u.tray != nil {
			u.win.Hide()
			return
		}
		u.app.Quit()
	})

	saverDone := make(chan struct{})
	go func() { u.saver(ctx); close(saverDone) }()

	u.eng.OnStatus = func(s serialio.Status) { fyne.Do(func() { u.showStatus(s) }) }
	u.eng.OnLevels = func(l []float32) { fyne.Do(func() { u.showLevels(l) }) }
	u.eng.OnInputs = func(in serialio.Inputs) { fyne.Do(func() { u.showInputs(in) }) }

	// Quit cleanly (saving pending edits) on Ctrl+C, logout or shutdown.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-sigs:
			u.log.Info("quit signal received")
			fyne.Do(a.Quit)
		case <-ctx.Done():
		}
	}()

	a.Lifecycle().SetOnStarted(func() {
		u.eng.Start(ctx)
		go u.updateLoop(ctx)
		if opts.LoadError != nil {
			dialog.ShowError(fmt.Errorf("your settings file could not be read, so defaults are in use.\n"+
				"The old file was kept next to it with a .bad suffix.\n\n%w", opts.LoadError), u.win)
		}
	})
	a.Lifecycle().SetOnStopped(func() {
		cancel()
		<-saverDone // the saver writes any pending change before returning
		u.eng.Disconnect()
	})

	if u.cfg.StartHidden && u.cfg.CloseToTray && u.tray != nil {
		a.Run()
	} else {
		u.win.ShowAndRun()
	}
	return u.restart, u.restartAutomatic
}

// ---------------------------------------------------------------- layout

func (u *ui) build(icon fyne.Resource) fyne.CanvasObject {
	logo := canvas.NewImageFromResource(icon)
	logo.FillMode = canvas.ImageFillContain
	logo.SetMinSize(fyne.NewSquareSize(30))
	title := widget.NewLabelWithStyle("SlideMix", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameHeadingText
	header := container.NewHBox(logo, title)

	// Status strip: a coloured dot, what is happening, and Connect/Disconnect.
	u.statusDot = canvas.NewCircle(statusColor(serialio.Disconnected))
	dot := container.NewGridWrap(fyne.NewSquareSize(10), u.statusDot)
	u.statusText = widget.NewLabelWithStyle("Not connected", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.statusText.Truncation = fyne.TextTruncateEllipsis
	u.connectBtn = widget.NewButtonWithIcon("Connect", theme.MediaPlayIcon(), u.toggleConnection)
	u.connectBtn.Importance = widget.HighImportance
	status := newSurface(colorNameSurface, theme.Padding()*2, container.NewBorder(nil, nil,
		container.NewHBox(layout.NewSpacer(), container.NewCenter(dot)), u.connectBtn, u.statusText))

	u.bannerText = widget.NewLabel("")
	u.bannerText.Wrapping = fyne.TextWrapWord
	retry := widget.NewButtonWithIcon("Try again now", theme.ViewRefreshIcon(), func() {
		u.eng.Apply(u.cfg.Clone())
		u.eng.Reconnect()
	})
	retry.Importance = widget.WarningImportance
	u.banner = newPanel("", "", container.NewBorder(nil, nil,
		container.NewVBox(widget.NewIcon(theme.WarningIcon())), nil,
		container.NewVBox(u.bannerText, container.NewHBox(retry))))
	u.banner.Tint = color.NRGBA{0xf5, 0x9e, 0x0b, 0x1f}
	u.banner.Stroke = color.NRGBA{0xf5, 0x9e, 0x0b, 0x80}
	u.banner.Hide()

	content := container.New(layout.NewCustomPaddedVBoxLayout(theme.Padding()*3),
		header,
		status,
		u.updateCard(),
		u.banner,
		u.slidersCard(),
		u.connectionCard(),
		u.optionsCard(),
		u.footer(),
	)
	return container.NewVScroll(container.New(layout.NewCustomPaddedLayout(12, 16, 16, 16), content))
}

func (u *ui) connectionCard() fyne.CanvasObject {
	u.portEntry = widget.NewSelectEntry(nil)
	u.portEntry.SetPlaceHolder("e.g. COM3 or /dev/ttyUSB0")
	u.portEntry.SetText(u.cfg.Port)
	u.portEntry.OnChanged = func(s string) {
		u.cfg.Port = strings.TrimSpace(s)
		u.changed()
	}
	u.refreshPorts()
	refresh := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), u.refreshPorts)

	bauds := make([]string, 0, len(config.CommonBaudRates)+1)
	for _, b := range config.CommonBaudRates {
		bauds = append(bauds, strconv.Itoa(b))
	}
	current := strconv.Itoa(u.cfg.Baud)
	if !contains(bauds, current) {
		bauds = append(bauds, current)
	}
	u.baudSelect = widget.NewSelect(bauds, func(s string) {
		if b, err := strconv.Atoi(s); err == nil {
			u.cfg.Baud = b
			u.changed()
		}
	})
	u.baudSelect.SetSelected(current)

	auto := widget.NewCheck("Connect automatically on start-up and after unplugging", func(b bool) {
		u.cfg.AutoConnect = b
		u.changed()
	})
	auto.SetChecked(u.cfg.AutoConnect)

	detect := widget.NewCheck("Find the board automatically if its port changes", func(b bool) {
		u.cfg.AutoDetect = b
		u.changed()
	})
	detect.SetChecked(u.cfg.AutoDetect)

	form := widget.NewForm(
		widget.NewFormItem("Port", container.NewBorder(nil, nil, nil, refresh, u.portEntry)),
		widget.NewFormItem("Speed", u.baudSelect),
	)
	return newPanel("Connection", "The board's serial port and speed (must match the sketch)",
		container.NewVBox(form, auto, detect))
}

func (u *ui) slidersCard() fyne.CanvasObject {
	u.sliderBox = container.New(layout.NewCustomPaddedVBoxLayout(theme.Padding() * 2))
	u.ensureRows(max(len(u.cfg.Sliders), 1))

	add := widget.NewButtonWithIcon("Add slider", theme.ContentAddIcon(), func() {
		if len(u.rows) < config.MaxSliders {
			u.ensureRows(len(u.rows) + 1)
		}
	})
	add.Importance = widget.LowImportance
	remove := widget.NewButtonWithIcon("Remove last", theme.ContentRemoveIcon(), u.removeLastRow)
	remove.Importance = widget.LowImportance
	identify := widget.NewButtonWithIcon("Identify sliders", theme.SearchIcon(), u.openMonitor)
	specials := "master (main output), mic (default microphone), "
	if runtime.GOOS == "windows" {
		specials += "system (system sounds), @current (the app in focus), "
	}
	help := widget.NewLabel("Type targets separated by commas, or use Choose. Special targets: " +
		specials + "@unmapped (every app not on another slider), or a device name.")
	help.Wrapping = fyne.TextWrapWord
	help.Importance = widget.LowImportance

	return newPanel("Sliders", "What each physical slider controls",
		container.NewVBox(u.sliderBox, container.NewHBox(add, remove, layout.NewSpacer(), identify), help))
}

func (u *ui) newRow(i int) *sliderRow {
	r := &sliderRow{
		badge: newBadge(strconv.Itoa(i + 1)),
		meter: newLevelMeter(),
		pct:   widget.NewLabelWithStyle("0%", fyne.TextAlignTrailing, fyne.TextStyle{Monospace: true}),
	}
	r.pct.Importance = widget.LowImportance

	r.entry = widget.NewEntry()
	r.entry.SetPlaceHolder("e.g. master  or  spotify.exe, chrome.exe")
	if i < len(u.cfg.Sliders) {
		r.entry.SetText(strings.Join(u.cfg.Sliders[i], ", "))
	}
	r.entry.OnChanged = func(s string) {
		u.setTargets(i, splitTargets(s))
	}

	choose := widget.NewButtonWithIcon("Choose", theme.ListIcon(), func() { u.chooseTargets(i) })
	pctBox := container.NewGridWrap(fyne.NewSize(52, r.pct.MinSize().Height), r.pct)
	meterRow := container.NewBorder(nil, nil, nil, pctBox, r.meter)
	body := container.New(layout.NewCustomPaddedVBoxLayout(0),
		container.NewBorder(nil, nil, nil, choose, r.entry), meterRow)
	r.object = newSurface(colorNameTile, theme.Padding()*2,
		container.NewBorder(nil, nil, container.NewPadded(container.NewCenter(r.badge)), nil, body))
	return r
}

func (u *ui) ensureRows(n int) {
	for len(u.rows) < n && len(u.rows) < config.MaxSliders {
		r := u.newRow(len(u.rows))
		u.rows = append(u.rows, r)
		u.sliderBox.Add(r.object)
	}
}

func (u *ui) removeLastRow() {
	n := len(u.rows)
	if n <= 1 {
		return
	}
	u.sliderBox.Remove(u.rows[n-1].object)
	u.rows = u.rows[:n-1]
	if len(u.cfg.Sliders) > n-1 {
		u.cfg.Sliders = u.cfg.Sliders[:n-1]
		u.changed()
	}
}

func (u *ui) optionsCard() fyne.CanvasObject {
	invert := widget.NewCheck("Invert sliders (top is 0%)", func(b bool) {
		u.cfg.Invert = b
		u.changed()
	})
	invert.SetChecked(u.cfg.Invert)

	labels := map[string]string{"Low": config.NoiseLow, "Default": config.NoiseDefault, "High": config.NoiseHigh}
	noise := newSegmented([]string{"Low", "Default", "High"}, nil)
	for label, v := range labels {
		if v == u.cfg.NoiseReduction {
			noise.SetSelected(label)
		}
	}
	noise.OnChanged = func(s string) {
		if v, ok := labels[s]; ok {
			u.cfg.NoiseReduction = v
			u.changed()
		}
	}

	smoothLabels := map[string]string{"Off": config.SmoothOff, "Light": config.SmoothLight, "Strong": config.SmoothStrong}
	u.smoothRadio = newSegmented([]string{"Off", "Light", "Strong"}, nil)
	for label, v := range smoothLabels {
		if v == u.cfg.Smoothing {
			u.smoothRadio.SetSelected(label)
		}
	}
	u.smoothRadio.OnChanged = func(s string) {
		if v, ok := smoothLabels[s]; ok && v != u.cfg.Smoothing {
			u.cfg.Smoothing = v
			u.changed()
		}
	}
	smoothHelp := widget.NewLabel("Smoothing steadies shaky or jumpy sliders: it ignores sudden spikes, " +
		"evens out wobble and lets worn sliders reach 0% and 100%. Strong is steadiest but reacts a " +
		"little slower. Noise filter sets how far a slider must move before the volume changes. " +
		"Use Identify sliders to measure how noisy yours are.")
	smoothHelp.Wrapping = fyne.TextWrapWord
	smoothHelp.Importance = widget.LowImportance

	startHidden := widget.NewCheck("Start hidden in the tray", func(b bool) {
		u.cfg.StartHidden = b
		u.changed()
	})
	startHidden.SetChecked(u.cfg.StartHidden)

	toTray := widget.NewCheck("Keep running in the tray when the window is closed", func(b bool) {
		u.cfg.CloseToTray = b
		if b {
			startHidden.Enable()
		} else {
			startHidden.Disable()
		}
		u.changed()
	})
	toTray.SetChecked(u.cfg.CloseToTray)
	if !u.cfg.CloseToTray {
		startHidden.Disable()
	}
	if u.tray == nil && !isDesktop(u.app) {
		toTray.Disable()
		startHidden.Disable()
	}

	form := widget.NewForm(
		widget.NewFormItem("Smoothing", u.smoothRadio),
		widget.NewFormItem("Noise filter", noise),
	)
	trayBox := container.NewVBox(toTray)
	if runtime.GOOS == "linux" {
		note := widget.NewLabel("Needs a desktop with a tray area; stock GNOME has none.")
		note.Wrapping = fyne.TextWrapWord
		note.Importance = widget.LowImportance
		trayBox.Add(note)
	}
	return newPanel("Options", "",
		container.NewVBox(invert, form, smoothHelp, trayBox, startHidden, u.updateOptions()))
}

func (u *ui) footer() fyne.CanvasObject {
	ver := widget.NewLabel("Version " + version.Version)
	ver.Importance = widget.LowImportance
	open := widget.NewButtonWithIcon("Settings & logs folder", theme.FolderOpenIcon(), func() {
		uri, err := url.Parse(storage.NewFileURI(u.opts.ConfigDir).String())
		if err == nil {
			err = u.app.OpenURL(uri)
		}
		if err != nil {
			dialog.ShowError(err, u.win)
		}
	})
	open.Importance = widget.LowImportance
	restartBtn := widget.NewButtonWithIcon("Restart SlideMix", theme.ViewRefreshIcon(), func() { u.relaunch(false) })
	restartBtn.Importance = widget.LowImportance
	return container.NewHBox(ver, layout.NewSpacer(), restartBtn, open)
}

func (u *ui) setupTray(icon fyne.Resource) {
	show := fyne.NewMenuItem("Show SlideMix", func() {
		u.win.Show()
		u.win.RequestFocus()
	})
	u.trayConnect = fyne.NewMenuItem("Connect", u.toggleConnection)
	restartItem := fyne.NewMenuItem("Restart SlideMix", func() { u.relaunch(false) })
	u.trayMenu = fyne.NewMenu("SlideMix", show, u.trayConnect, restartItem)
	u.tray.SetSystemTrayMenu(u.trayMenu)
	u.tray.SetSystemTrayIcon(icon)
	u.tray.SetSystemTrayWindow(u.win)
}

// ---------------------------------------------------------------- behaviour

func (u *ui) refreshPorts() {
	ports, err := serialio.Ports()
	if err != nil {
		u.log.Warn("listing serial ports failed", "error", err)
	}
	if u.cfg.Port != "" && !contains(ports, u.cfg.Port) {
		ports = append(ports, u.cfg.Port)
	}
	u.portEntry.SetOptions(ports)
}

func (u *ui) toggleConnection() {
	if u.eng.Connected() {
		u.eng.Disconnect()
		return
	}
	if u.cfg.Port == "" {
		dialog.ShowInformation("No port", "Choose the serial port your board is connected to.", u.win)
		return
	}
	u.eng.Apply(u.cfg.Clone()) // use the latest edits even if not saved yet
	u.eng.Connect()
}

func (u *ui) setTargets(i int, targets []string) {
	for len(u.cfg.Sliders) <= i {
		u.cfg.Sliders = append(u.cfg.Sliders, nil)
	}
	u.cfg.Sliders[i] = targets
	u.changed()
}

// chooseTargets shows a checklist of known targets for slider i.
func (u *ui) chooseTargets(i int) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		keys := u.eng.SessionKeys(ctx)
		cancel()
		fyne.Do(func() { u.showChooser(i, keys) })
	}()
}

func (u *ui) showChooser(i int, sessionKeys []string) {
	current := splitTargets(u.rows[i].entry.Text)

	options := []string{"master", "mic"}
	if runtime.GOOS == "windows" {
		options = append(options, "system", mixer.TargetCurrent)
	}
	options = append(options, mixer.TargetUnmapped)
	for _, k := range sessionKeys {
		if !contains(options, k) {
			options = append(options, k)
		}
	}
	// keep targets that aren't running right now
	for _, t := range current {
		if !containsFold(options, t) {
			options = append(options, t)
		}
	}

	group := widget.NewCheckGroup(options, nil)
	var selected []string
	for _, o := range options {
		if containsFold(current, o) {
			selected = append(selected, o)
		}
	}
	group.SetSelected(selected)

	note := widget.NewLabel("Apps appear here while they are playing sound. " +
		"You can also type any program name in the box.")
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance

	body := container.NewBorder(note, nil, nil, nil, container.NewVScroll(group))
	d := dialog.NewCustomConfirm(fmt.Sprintf("Slider %d controls…", i+1), "Apply", "Cancel", body, func(ok bool) {
		if ok {
			u.rows[i].entry.SetText(strings.Join(group.Selected, ", "))
		}
	}, u.win)
	d.Resize(fyne.NewSize(420, 480))
	d.Show()
}

func (u *ui) showStatus(s serialio.Status) {
	if s.State == serialio.Wedged {
		u.handleWedged(s)
		return
	}

	if s.PortChanged {
		// The board came back on another port: remember it.
		u.cfg.Port = s.Port
		u.portEntry.SetText(s.Port) // also queues a save
		u.refreshPorts()
	}

	switch s.State {
	case serialio.WaitingForBoard:
		if !u.waiting {
			u.waiting = true
			u.app.SendNotification(fyne.NewNotification("SlideMix: slider board not found",
				"Unplug the board and plug it back in. SlideMix will reconnect automatically."))
		}
		u.showBanner(s)
	case serialio.Connected:
		if u.waiting {
			msg := "Your slider board is connected again."
			if s.PortChanged {
				msg = "Your slider board is connected again on " + s.Port + "."
			}
			u.app.SendNotification(fyne.NewNotification("SlideMix: reconnected", msg))
		}
		u.waiting = false
		u.banner.Hide()
	case serialio.Disconnected:
		u.waiting = false
		u.banner.Hide()
	}

	// While waiting for a replug, keep the instructions up instead of
	// flashing "Connecting…" for every attempt in the background.
	text := statusText(s)
	if u.waiting && s.State != serialio.Connected {
		text = "Waiting for the board – unplug it and plug it back in"
	}
	u.statusText.SetText(text)
	u.statusDot.FillColor = statusColor(s.State)
	if u.waiting {
		u.statusDot.FillColor = statusColor(serialio.WaitingForBoard)
	}
	u.statusDot.Refresh()

	active := s.State != serialio.Disconnected
	if active {
		u.connectBtn.SetText("Disconnect")
		u.connectBtn.SetIcon(theme.MediaStopIcon())
		u.connectBtn.Importance = widget.MediumImportance
	} else {
		u.connectBtn.SetText("Connect")
		u.connectBtn.SetIcon(theme.MediaPlayIcon())
		u.connectBtn.Importance = widget.HighImportance
	}
	u.connectBtn.Refresh()
	if u.trayConnect != nil {
		u.trayConnect.Label = u.connectBtn.Text
		u.trayMenu.Refresh()
	}
	u.lastState = s.State
}

func statusText(s serialio.Status) string {
	switch s.State {
	case serialio.Connecting:
		return "Connecting to " + s.Port + "…"
	case serialio.Connected:
		return "Connected to " + s.Port
	case serialio.Retrying:
		switch {
		case serialio.IsBusy(s.Err):
			return s.Port + " is in use by another program (e.g. the Arduino IDE serial monitor), retrying…"
		case errors.Is(s.Err, serialio.ErrNoData):
			return "No slider data from " + s.Port + ", reconnecting…"
		case errors.Is(s.Err, serialio.ErrNotFound):
			return s.Port + " not found, retrying…"
		default:
			return s.Port + " unavailable, retrying…"
		}
	case serialio.WaitingForBoard:
		return "Waiting for the board – unplug it and plug it back in"
	default:
		return "Not connected"
	}
}

func (u *ui) showBanner(s serialio.Status) {
	u.banner.SetTitle("Slider board not found")
	text := "1. Unplug the board's USB cable.\n" +
		"2. Wait a couple of seconds and plug it back in.\n\n" +
		"SlideMix notices the board as soon as it is plugged in and reconnects by itself"
	if u.cfg.AutoDetect {
		text += ", even if it comes back on a different port"
	}
	text += "."
	switch {
	case serialio.IsBusy(s.Err):
		text += "\n\n" + s.Port + " is open in another program. Close the Arduino IDE's serial monitor (or any other serial tool) first."
	case errors.Is(s.Err, serialio.ErrNoData):
		text += "\n\nThe port opens but sends no slider data. If replugging does not help, check that Speed matches BAUD_RATE in the sketch."
	}
	u.bannerText.SetText(text)
	u.banner.Show()
}

// handleWedged restarts SlideMix when the serial driver stopped responding,
// unless that already happened too often recently.
func (u *ui) handleWedged(s serialio.Status) {
	if restart.Allowed(restart.History(), time.Now()) {
		u.log.Warn("serial driver stopped responding; restarting SlideMix")
		u.app.SendNotification(fyne.NewNotification("SlideMix is restarting",
			"The serial connection stopped responding, so SlideMix is restarting to recover."))
		u.relaunch(true)
		return
	}
	u.log.Error("serial driver stopped responding; automatic restart limit reached")
	u.statusText.SetText("The serial connection stopped responding")
	u.statusDot.FillColor = statusColor(serialio.Retrying)
	u.statusDot.Refresh()
	u.banner.SetTitle("The serial connection stopped responding")
	u.bannerText.SetText("SlideMix already restarted itself several times in the last few minutes, so it " +
		"stopped trying. Unplug the board, plug it back in, then click Restart SlideMix at the bottom " +
		"of this window (or in the tray menu). If this keeps happening, try another USB port or cable.")
	u.banner.Show()
	u.app.SendNotification(fyne.NewNotification("SlideMix needs a restart",
		"Replug your slider board, then restart SlideMix."))
}

// relaunch quits and asks main to start a fresh copy of SlideMix.
func (u *ui) relaunch(automatic bool) {
	u.restart = true
	u.restartAutomatic = automatic
	u.app.Quit()
}

func (u *ui) showLevels(levels []float32) {
	if len(levels) > len(u.rows) {
		u.ensureRows(len(levels))
	}
	for i, v := range levels {
		if i < len(u.rows) && v >= 0 {
			r := u.rows[i]
			r.meter.SetValue(float64(v))
			if t := fmt.Sprintf("%.0f%%", r.meter.Value()*100); r.pct.Text != t {
				r.pct.SetText(t)
			}
		}
	}
}

// showInputs highlights the rows of sliders being moved and feeds the monitor.
func (u *ui) showInputs(in serialio.Inputs) {
	if len(in.Inputs) > len(u.rows) {
		u.ensureRows(len(in.Inputs))
	}
	for i, r := range u.rows {
		r.badge.SetActive(i < len(in.Inputs) && in.Inputs[i].Moving)
	}
	if u.monitor != nil {
		u.monitor.show(in, u.cfg.Smoothing)
	}
}

// setSmoothing changes the smoothing level (used by the monitor's advice button).
func (u *ui) setSmoothing(level string) {
	for label, v := range map[string]string{"Off": config.SmoothOff, "Light": config.SmoothLight, "Strong": config.SmoothStrong} {
		if v == level {
			u.smoothRadio.SetSelected(label) // calls OnChanged, which saves
		}
	}
}

// changed queues the current settings to be applied and saved.
func (u *ui) changed() {
	c := u.cfg.Clone()
	select {
	case u.saves <- c:
	default:
		// replace the queued (older) config with this one
		select {
		case <-u.saves:
		default:
		}
		u.saves <- c
	}
}

// saver applies and persists settings, batching bursts of edits.
func (u *ui) saver(ctx context.Context) {
	var pending *config.Config
	timer := time.NewTimer(time.Hour)
	timer.Stop()

	commit := func() {
		if pending == nil {
			return
		}
		c := *pending
		pending = nil
		c.Normalize()
		if err := c.Validate(); err != nil {
			u.log.Warn("not saving invalid settings", "error", err)
			return
		}
		u.eng.Apply(c)
		if err := config.Save(u.opts.ConfigPath, c); err != nil {
			u.log.Error("saving settings failed", "error", err)
			fyne.Do(func() { dialog.ShowError(err, u.win) })
		}
	}

	for {
		select {
		case c := <-u.saves:
			pending = &c
			timer.Reset(saveDelay)
		case <-timer.C:
			commit()
		case <-ctx.Done():
			select { // pick up a change queued just before quitting
			case c := <-u.saves:
				pending = &c
			default:
			}
			commit()
			return
		}
	}
}

// ---------------------------------------------------------------- helpers

func splitTargets(s string) []string {
	return config.CleanTargets(strings.Split(s, ","))
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func isDesktop(a fyne.App) bool {
	_, ok := a.(desktop.App)
	return ok
}

func statusColor(s serialio.State) color.Color {
	switch s {
	case serialio.Connected:
		return color.NRGBA{0x22, 0xc5, 0x5e, 0xff} // green
	case serialio.Connecting, serialio.Retrying:
		return color.NRGBA{0xf5, 0x9e, 0x0b, 0xff} // amber
	case serialio.WaitingForBoard:
		return color.NRGBA{0xef, 0x44, 0x44, 0xff} // red
	default:
		return color.NRGBA{0x9c, 0xa3, 0xaf, 0xff} // grey
	}
}
