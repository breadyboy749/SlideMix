# Architecture

## Data flow

```
board --USB serial--> serialio.Runner --raw []int--> engine.handleValues
                                                      |-> serialio.Filter (Smoother -> deadband/chase) -> Moves
                                                      |      `-> mixer.Move(slider, value)  (non-blocking, newest value wins)
                                                      |-> serialio.Monitor (noise, moving, rate) -> OnInputs (~15 Hz) -> GUI
                                                      `-> OnLevels -> GUI bars
serialio.Runner --Status--> engine.handleStatus -> OnStatus -> GUI (status, banner, notifications, restart)
mixer.Run goroutine (locked OS thread + COM on Windows) -> audio.Backend.Sessions()/Session.SetVolume
```

## Packages and key types

- **`update`** (self-update; GUI side in `gui/update.go`)
  - `Client.Check` → GitHub `releases/latest` (unauthenticated; 60 req/h/IP;
    404 also = private repo). Only `vX.Y.Z` builds check (`dev`/`ci-…` never).
  - Checksum: asset `digest` (`sha256:…`, GitHub adds it since 2025-06) else the
    `<sha>  <name>` line in the release notes; both present must agree; none →
    refuse.
  - `Installer.Install`: temp file `.slidemix-update-*` in the program's
    folder (also the writability test → `ErrNotWritable`), size + SHA-256
    check, `Verify` = run `<file> -version`, then `swap`: Linux one rename;
    Windows rename exe→`exe.old`, new→exe, roll back on failure.
  - `main` records the program path before anything can rename it, runs
    `CleanupSoon` (30 × 2 s, the old Windows process may still hold `.old`),
    and relaunches via `restart.RelaunchExe(exe)`.
  - GUI: check 1 min after start then every 24 h (+ "Check now"); card with
    Update now / What's new / Skip this version (`skipped_version`);
    `check_updates` setting (default on).

- **`serialio`**
  - `ParseLine` – strict parser, max 32 values, each 0..1023, max 4 digits; fuzz-tested.
  - `Smoother` – per input: median (window `median`) → EMA (`alpha`) → edge snap
    (`edge`). Levels: off (1/1.0/0), light (5/0.5/6, ~40 ms), strong
    (7/0.25/14, ~100 ms). Lags were measured to 95 % of a step at 100 lines/s.
  - `Filter` – smoother, normalisation to 0.00–1.00 (floored to 2 decimals like
    deej), invert, deadband `Threshold` (low/default/high = 1.5/2.5/3.5 %),
    end snapping, and the **chase** rule: after a real move, apply the exact
    value once it has been unchanged for `settleReadings` (8). `Move.Initial`
    marks reports after connect/reset (not real movement).
  - `Monitor` – resting noise = smallest max–min spread over 25-reading blocks
    (last 12 blocks); `RateNoise`: ≤4 steady, ≤15 slightly noisy, else noisy.
    Moving = a non-initial move in the last 700 ms.
  - `Runner.Run` – reconnect loop. Defaults: RetryDelay 1 s, StallTimeout 5 s
    (no valid line → `ErrNoData`, reopen), CloseTimeout 3 s (close didn't
    unblock read → `ErrWedged`, state `Wedged`, Run returns), ProbeTime 3 s,
    GiveUpAfter 5 failures → `WaitingForBoard` (poll ports every 1 s, retry on
    a new port, or every 15 s). `AutoDetect` probes other **USB** ports for ≥2
    valid lines and keeps that connection open (no second Arduino reset);
    reports `Status.PortChanged`.
  - `IsBusy`, `ErrNotFound` classification, `ListPorts` (enumerator details,
    falls back to name heuristics).
- **`engine`** – owns config copy, filter, monitor; `Connect/Disconnect/
  Reconnect/Apply/SessionKeys`. Apply resets the filter so a new mapping is
  applied without moving sliders, and reconnects if port/baud changed. On
  `PortChanged` it adopts the new port so the GUI's follow-up Apply doesn't
  reconnect. Clears its connection when `Runner.Run` returns by itself
  (wedge), so `Connected()` stays accurate.
- **`mixer`** – `Move` (coalesces per slider), `SetMapping`, `SessionKeys`.
  Targets: session keys (lower-case exe/app names, `master`, `mic`, `system`,
  device names), `@unmapped` (app sessions not named on any slider),
  `@current` (foreground app, Windows). Refreshes the session list when older
  than 3 s on a move, after a failed set (then retries once), or (rate-limited
  to 1/s) when a **named** target is missing; special targets never trigger
  refreshes. Moves are applied before queued requests in each loop.
- **`audio`**
  - Linux: `jfreymuth/pulse` protocol client (works with pipewire-pulse).
    Default devices addressed by `@DEFAULT_SINK@`/`@DEFAULT_SOURCE@` names so
    they follow default changes. Devices keyed by `device.description`
    (lower-cased), monitor sources skipped. Apps keyed by
    `application.process.binary`, else `application.name`. Volumes are linear
    `raw/VolumeNorm` (same as deej and pavucontrol's %). Falls back to
    `/run/user/<uid>/pulse/native` if `XDG_RUNTIME_DIR` is unset.
  - Windows: `moutend/go-wca` + `go-ole`; each `Sessions()` takes a fresh
    snapshot and releases the previous one's COM objects. `PropVariantClear`
    is called via ole32 to avoid leaks. Process names via
    `QueryFullProcessImageName`. `@current` enumerates child windows to catch
    UWP apps hosted in ApplicationFrameHost.
- **`gui`** – single settings window built from cards; `saver` goroutine
  debounces edits (400 ms) then `engine.Apply` + `config.Save`; on quit it
  flushes pending edits. Monitor window (`monitor.go`) must call
  `win.Content().Refresh()` after adding rows. Status/banner logic in
  `showStatus`; notifications only on entering `WaitingForBoard` and on
  reconnecting after it (short blips are silent). `Run` returns
  `(relaunch, automatic)`.
- **`restart`** – `Relaunch(automatic)` starts `os.Executable()` with the same
  args; history of automatic restarts travels in env `SLIDEMIX_AUTO_RESTARTS`
  (unix times); `Allowed` = fewer than 3 in 10 min.
- **`config`** – JSON (stdlib only); loading starts from `Default()` so older
  files get new fields' defaults; unreadable files are renamed to
  `config.json.bad-<time>` by `main` and the user is told.

## Decisions and why

| Decision | Reason |
| --- | --- |
| Go + Fyne | One codebase for Windows/Linux; Fyne is the most used pure-Go GUI toolkit and has a tray API. Needs cgo/OpenGL. |
| Fyne `v2.8.x`, Go `1.27.x` | Latest at the time (Dec 2026). CI uses `go-version: stable` + `check-latest` so stdlib security fixes arrive automatically. |
| `go.bug.st/serial` | Maintained, port enumeration with USB details, pure Go on Linux/Windows. |
| `go-wca` for WASAPI | De facto Go WASAPI binding (deej used it). Unmaintained since 2023 – watch for issues. |
| JSON config, `slog`, x/sys | Fewest dependencies; stdlib where possible. |
| All audio on one goroutine | Required for COM on Windows; also removes races. |
| Soft restart first, process relaunch only when wedged | Relaunch can't fix a missing board; it only helps when the driver itself hangs. |
| Close-to-tray off by default on Linux | Stock GNOME has no tray area; a hidden window would be unreachable. |
| Webhook sends only `username` + `content` | The maintainer's webhook spec (Discord-style) defined those; embed structure wasn't specified, so it isn't used. |
