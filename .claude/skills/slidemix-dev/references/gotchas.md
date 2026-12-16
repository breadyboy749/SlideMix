# Gotchas (each one cost time once)

## Build and tooling
- **Fyne 2.8 needs Wayland headers** (`libwayland-dev libxkbcommon-dev
  wayland-protocols`) besides OpenGL/X11; the build fails with
  `wayland-client-core.h: No such file`.
- **`GOOS=windows go tool staticcheck`** builds the tool for Windows →
  `exec format error`. Build tools for the host, then run with `GOOS=windows`.
- Windows cross-builds need `CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc`; the
  `-H windowsgui` ldflag avoids a console window.
- `go-winres` writes `cmd/slidemix/rsrc_windows_*.syso`; `build.sh` deletes it
  on exit and `.gitignore` excludes `*.syso`.
- `go.mod`'s `go 1.27.5` line is a minimum; CI builds with the newest stable Go.
- govulncheck needs `vuln.go.dev`; sandboxes may block it. Don't work around a
  blocked host by building a private copy of the vulnerability database
  unless the maintainer agrees; rely on CI and say the local scan was skipped.

## Serial
- Missing port: Linux returns raw `ENOENT`, Windows `serial.PortNotFound`.
- `serial.PortBusy` is code 0: a zero-value `PortError` reads as busy. The
  library doesn't let you construct coded errors in tests.
- Root bypasses `TIOCEXCL`; as root two processes share a port and stitched
  fragments produce wrong-but-valid lines (seen once as 70 % vs 63 %).
- `/dev/serial/by-id/*` symlinks aren't in the port list – never pre-check
  ports against the list; classify the open error instead.
- Opening a port toggles DTR, which resets most Arduinos (~1.5 s before data).
  Auto-detect keeps the probing connection open to avoid a second reset.
- A port can be "open" yet silent (hung board, wrong baud); only the data
  watchdog (`StallTimeout`) catches it.

## Smoothing and filtering
- Spikes in pairs defeat a 3-wide median; light uses 5, strong 7.
- EMA + deadband stops short of the final position → the chase/settle rule.
  Applying "settled" values to *untouched* sliders brings flicker back, so
  chase only after a real move.
- Single-line tests don't move a smoothed value: send many lines, or use
  `Smoothing: "off"` when testing mapping logic.
- After `Filter.Reset()`/connect, moves are `Initial` – don't treat them as the
  user touching a slider.

## GUI (Fyne)
- Update widgets from goroutines only inside `fyne.Do`.
- Non-wrapping labels/checkboxes set the window's minimum width; the Linux tray
  note once made the Options card 612 px wide and clipped the window.
- Adding rows to a container inside a scroll after first layout can overlap
  later content; call `win.Content().Refresh()`.
- `segmented.SetSelected` (Smoothing/Noise filter) fires `OnChanged`, like
  `RadioGroup` did; set `OnChanged` *after* selecting the saved value, and
  guard against saving unchanged values.
- The look lives in `internal/gui/style.go`: `appTheme` (palette, radii, extra
  colour names `colorNameSurface`/`colorNameTile`) and small custom widgets
  (`surface`, `panel`, `levelMeter`, `badge`, `segmented`). Custom widgets read
  theme colours in their renderer's `Refresh`, so light/dark switches apply;
  don't bake `theme.Color(...)` into plain canvas objects at build time.
- A type that embeds another widget (as `panel`/`segmented` embed `surface`)
  must embed it **by value** and call `ExtendBaseWidget` with *itself*;
  otherwise Fyne keys the renderer cache on two different objects.
- Label `LowImportance` text uses `ColorNameDisabled`, and unchecked check
  boxes use `ColorNameInputBorder`; both are overridden in `appTheme` to stay
  readable. Keep that in mind when changing them.
- Some glyphs (e.g. `◀`) render as colour emoji; `←`/`→` render as text.
- `desktop.App` exists even when no tray host is running (GNOME).

## Windows-specific (unverified at runtime so far)
- COM must be initialised on the thread that uses the objects; the mixer
  goroutine locks its OS thread.
- `windows.NewCallback` has a process-wide limit – create callbacks once.
- `IAudioSessionControl2.GetProcessId` may return
  `AUDCLNT_S_NO_CURRENT_PROCESS` yet fill the PID (multi-process/UWP
  sessions); `IsSystemSoundsSession()` returns nil (S_OK) for the system
  sounds session.
- go-wca's `PROPVARIANT.String()` doesn't free memory; call `PropVariantClear`.

## Linux audio
- `jfreymuth/pulse` uses `$XDG_RUNTIME_DIR/pulse/native`; without
  `XDG_RUNTIME_DIR` it dials `pulse/native` relatively. SlideMix falls back to
  `/run/user/<uid>/pulse/native`; tests set `PULSE_SERVER`.
- Channel volumes are `proto.ChannelVolumes []proto.Volume` (not `[]uint32`
  as in old deej code).

## GitHub / git
- Tags pushed with `GITHUB_TOKEN` don't trigger other workflows.
- Commits/pushes made by `GITHUB_TOKEN` (e.g. auto-merge) don't trigger CI on
  main either.
- GitHub repos here are SHA-1. A SHA-256 local repo can't push ("the receiving
  end does not support this repository's hash algorithm") and can't be
  switched in place – see `deploy.md`.
- Pushing `.github/workflows/*` over HTTPS needs a token with the `workflow`
  scope.

## Process
- When a test fails, decide whether the test or the code is wrong and say so.
- Verify measurement scripts before trusting a surprising number.
