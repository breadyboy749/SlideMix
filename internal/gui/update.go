package gui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"net/url"
	"path/filepath"
	"runtime"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"slidemix/internal/update"
	"slidemix/internal/version"
)

const (
	firstUpdateCheck = time.Minute // after start-up, out of the way of connecting
	updateInterval   = 24 * time.Hour
)

// updater is the GUI side of self-updating. Its fields belong to the UI
// goroutine except where noted.
type updater struct {
	card     *panel
	text     *widget.Label
	progress *widget.ProgressBar
	buttons  *fyne.Container

	release  update.Release // the release the card offers
	notified string         // version a notification was sent for
	busy     bool           // installing

	checkNow chan bool // true: the user asked; report "up to date" too
}

// canUpdate reports whether this build can update itself: a release
// version, an OS with release files, and a known program file.
func (u *ui) canUpdate() bool {
	_, release := update.ParseVersion(version.Version)
	_, err := update.AssetName(runtime.GOOS, "v0.0.0")
	return release && err == nil && u.opts.Executable != ""
}

// updateCard is shown at the top of the window when a release is available.
func (u *ui) updateCard() fyne.CanvasObject {
	up := &u.upd
	up.checkNow = make(chan bool, 1)
	up.text = widget.NewLabel("")
	up.text.Wrapping = fyne.TextWrapWord
	up.progress = widget.NewProgressBar()
	up.progress.Hide()

	install := widget.NewButtonWithIcon("Update now", theme.DownloadIcon(), u.installUpdate)
	install.Importance = widget.HighImportance
	notes := widget.NewButtonWithIcon("What's new", theme.InfoIcon(), func() {
		u.openPage(up.release.PageURL)
	})
	skip := widget.NewButton("Skip this version", func() {
		u.cfg.SkippedVersion = up.release.Version
		u.changed()
		up.card.Hide()
	})
	up.buttons = container.NewHBox(install, notes, skip)
	up.card = newPanel("", "", container.NewBorder(nil, nil,
		container.NewVBox(widget.NewIcon(theme.DownloadIcon())), nil,
		container.NewVBox(up.text, up.progress, up.buttons)))
	up.card.Tint = color.NRGBA{0x63, 0x66, 0xf1, 0x1a}
	up.card.Stroke = color.NRGBA{0x63, 0x66, 0xf1, 0x80}
	up.card.Hide()
	return up.card
}

// updateOptions is the setting in the Options card.
func (u *ui) updateOptions() fyne.CanvasObject {
	check := widget.NewCheck("Check for updates once a day", func(b bool) {
		u.cfg.CheckUpdates = b
		u.changed()
	})
	check.SetChecked(u.cfg.CheckUpdates)
	now := widget.NewButton("Check now", func() {
		select {
		case u.upd.checkNow <- true:
		default: // a check is already queued
		}
	})
	now.Importance = widget.LowImportance
	row := container.NewHBox(check, now)
	if !u.canUpdate() {
		check.Disable()
		now.Disable()
		note := widget.NewLabel("This is a development build; it does not update itself.")
		note.Importance = widget.LowImportance
		note.Wrapping = fyne.TextWrapWord
		return container.NewVBox(row, note)
	}
	return row
}

// updateLoop checks shortly after start-up, then once a day, and whenever
// the user clicks Check now. It runs on its own goroutine; GitHub is only
// contacted when checking is switched on or the user asked.
func (u *ui) updateLoop(ctx context.Context) {
	if !u.canUpdate() {
		return
	}
	client := &update.Client{GOOS: runtime.GOOS, UserAgent: "SlideMix/" + version.Version}
	timer := time.NewTimer(firstUpdateCheck)
	defer timer.Stop()
	for {
		manual := false
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(updateInterval)
		case manual = <-u.upd.checkNow:
		}
		enabled := make(chan bool, 1)
		fyne.Do(func() { enabled <- u.cfg.CheckUpdates })
		select {
		case <-ctx.Done():
			return
		case on := <-enabled:
			if !manual && !on {
				continue
			}
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		rel, ok, err := client.Check(cctx, version.Version)
		cancel()
		if ctx.Err() != nil {
			return
		}
		fyne.Do(func() { u.showUpdate(rel, ok, err, manual) })
	}
}

func (u *ui) showUpdate(rel update.Release, ok bool, err error, manual bool) {
	up := &u.upd
	if up.busy {
		return
	}
	switch {
	case err != nil:
		u.log.Warn("update check failed", "error", err)
		if manual {
			dialog.ShowError(fmt.Errorf("could not check for updates: %w", err), u.win)
		}
		return
	case !ok:
		up.card.Hide()
		if manual {
			dialog.ShowInformation("No update", "SlideMix "+version.Version+" is the latest version.", u.win)
		}
		return
	case !manual && (!u.cfg.CheckUpdates || rel.Version == u.cfg.SkippedVersion):
		return
	}

	u.log.Info("update available", "version", rel.Version)
	up.release = rel
	up.card.SetTitle("SlideMix " + rel.Version + " is available")
	up.text.SetText(fmt.Sprintf("You have %s. Update now downloads the new version (%.0f MB), "+
		"puts it in place of this one and restarts SlideMix. Your settings are kept.",
		version.Version, float64(rel.Asset.Size)/1e6))
	up.card.Show()
	if up.notified != rel.Version {
		up.notified = rel.Version
		u.app.SendNotification(fyne.NewNotification("SlideMix "+rel.Version+" is available",
			"Open SlideMix and click Update now to install it."))
	}
}

// installUpdate downloads and swaps in the offered release, then restarts.
func (u *ui) installUpdate() {
	up := &u.upd
	if up.busy {
		return
	}
	up.busy = true
	rel := up.release
	setBusy := func(b bool) {
		for _, o := range up.buttons.Objects {
			if btn, ok := o.(*widget.Button); ok {
				if b {
					btn.Disable()
				} else {
					btn.Enable()
				}
			}
		}
		if b {
			up.progress.SetValue(0)
			up.progress.Show()
		} else {
			up.progress.Hide()
		}
	}
	setBusy(true)
	u.log.Info("installing update", "version", rel.Version, "file", u.opts.Executable)

	go func() {
		last := -1
		in := &update.Installer{
			Exe:  u.opts.Executable,
			GOOS: runtime.GOOS,
			Progress: func(done, total int64) {
				if total <= 0 {
					return
				}
				if pct := int(done * 100 / total); pct != last {
					last = pct
					fyne.Do(func() { up.progress.SetValue(float64(pct) / 100) })
				}
			},
		}
		err := in.Install(u.ctx, rel)
		fyne.Do(func() {
			if err == nil {
				u.log.Info("update installed; restarting", "version", rel.Version)
				u.relaunch(false)
				return
			}
			up.busy = false
			setBusy(false)
			u.log.Error("update failed", "version", rel.Version, "error", err)
			if errors.Is(err, update.ErrNotWritable) {
				dialog.ShowConfirm("Update by hand",
					fmt.Sprintf("SlideMix can't replace itself in %s (no permission). "+
						"Download %s from the release page and replace this copy with it.\n\nOpen the release page?",
						filepath.Dir(u.opts.Executable), rel.Version),
					func(ok bool) {
						if ok {
							u.openPage(rel.PageURL)
						}
					}, u.win)
				return
			}
			dialog.ShowError(fmt.Errorf("the update was not installed; SlideMix %s is unchanged.\n\n%w",
				version.Version, err), u.win)
		})
	}()
}

func (u *ui) openPage(page string) {
	p, err := url.Parse(page)
	if err != nil || p.Scheme != "https" {
		return
	}
	if err := u.app.OpenURL(p); err != nil {
		dialog.ShowError(err, u.win)
	}
}
