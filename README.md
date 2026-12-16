# SlideMix

Control the volume of individual apps, your speakers and your microphone with
physical sliders wired to an Arduino-compatible board. Runs on **Windows** and
**Linux** with a simple settings window and a tray icon.

SlideMix is a modern rewrite of [deej](https://github.com/omriharel/deej) and
speaks the same serial protocol, so existing deej hardware and sketches work
unchanged.

## Features

- Map each slider to one or more targets: `master`, `mic`, a program
  (`spotify.exe`, `firefox`), a specific device (e.g. `speakers (realtek audio)`),
  `@unmapped` (every app not on another slider), and on Windows `system`
  (system sounds) and `@current` (the app in focus).
- Pick targets from a list of apps that are currently playing sound.
- Live level meter for every slider.
- **Identify sliders**: a live view of every input on the serial port. Move a
  slider and its row lights up, so you know which number to map. It also
  measures how noisy each slider is and recommends a smoothing level.
- **Smoothing** for shaky hardware (Off / Light / Strong): ignores sudden
  spikes, evens out wobble, and lets worn sliders that never quite reach the
  ends still hit 0% and 100%.
- **Recovers by itself** when the board is unplugged, hangs, or comes back on
  a different port (e.g. `COM3` → `COM5`); if it can't, it asks you to replug
  the board and reconnects the moment you do. See *If the board disconnects*.
- Noise filter for jittery potentiometers, and an invert option.
- Settings are saved automatically.
- **Updates itself** when you say so: once a day it checks for a new release
  and offers it in the window and as a notification. See *Updates*.

## Install

Each release on the [Releases](../../releases) page has one file per
platform; download only the one for your system. (The "Source code" links
that GitHub adds to every release are not needed to run SlideMix.) The
release notes list SHA-256 checksums if you want to verify the download.

**Windows 10/11 (x86-64):** download `slidemix-<version>-windows.exe`, put it
anywhere and run it. Windows may show a SmartScreen warning because the program
is not code-signed; choose *More info → Run anyway*.

**Linux (x86-64, PulseAudio or PipeWire):** download `slidemix-<version>-linux`,
then:

```bash
chmod +x slidemix-*-linux && ./slidemix-*-linux -install
```

This copies the program to `~/.local/bin/slidemix` and adds SlideMix to your
app menu (no root needed); afterwards the downloaded file can be deleted. To
update, do the same with the newer file. `slidemix -uninstall` removes it
again (your settings are kept). You can also just run the downloaded file
without installing it.

Your user needs access to serial ports. On most distributions that means the
`dialout` group (`uucp` on Arch); `-install` tells you if you're missing it:

```bash
sudo usermod -aG dialout "$USER"   # then log out and back in
```

The Linux build needs glibc and the usual desktop graphics libraries (OpenGL,
X11 or XWayland), which every mainstream desktop distribution ships.

### Updates

Once a day (and when you click *Check now* under Options) SlideMix asks
GitHub whether a newer release exists. That request contains nothing but your
IP address and SlideMix's version; switch *Check for updates once a day* off
to stop it. Nothing is installed until you click **Update now**. Then
SlideMix:

1. downloads only the file for your system,
2. checks it against the SHA-256 checksum GitHub publishes for it, and makes
   sure it starts and reports the new version,
3. puts it **in place of the running program** (same file, same place, so
   shortcuts, the app-menu entry and autostart keep working) and restarts.

There is never a second copy: on Linux the file is replaced directly; on
Windows the old program is renamed to `….exe.old` while it is still running
and deleted the next time SlideMix starts. If anything fails, the old version
stays as it was. If SlideMix's folder isn't writable (for example
`Program Files`), it tells you and opens the download page instead.

On Windows the file keeps the name you downloaded it with, so
`slidemix-v1.2.3-windows.exe` may contain a newer version after an update;
the version is shown at the bottom of the window. Renaming it to
`slidemix.exe` once avoids the confusion.

Development builds (`go run`, CI test builds) never update themselves.

## Hardware

Any board with analog inputs and USB serial (Arduino Nano, Uno, Pro Micro...).
Wire each slider's middle pin (wiper) to an analog pin and its outer pins to
5V/3.3V and GND, then upload [`arduino/slidemix/slidemix.ino`](arduino/slidemix/slidemix.ino)
with the Arduino IDE. Set the same speed (baud rate) in the sketch and in the app.

The board sends one line per reading, values 0–1023 separated by `|`:

```
1023|512|0|768|256
```

## Using it

1. Plug in the board, pick its port (e.g. `COM3`, `/dev/ttyUSB0`, `/dev/ttyACM0`)
   under **Connection**, then click **Connect** at the top of the window.
2. Move a slider: its meter in the **Sliders** section follows it. New rows
   appear automatically for every slider the board reports.
3. Type what each slider controls, or click **Choose** to pick from the apps
   that are playing sound right now. Several targets can share a slider
   (`chrome.exe, discord.exe`).

Not sure which physical slider is which? Click **Identify sliders**. The
window shows the raw line from the board (e.g. `1023|512|0`) and one row per
input; move one slider at a time and watch which row lights up.

### If the board disconnects

SlideMix keeps the connection alive without your help:

1. **Port missing or failing** → it retries every second.
2. **Port open but silent** for 5 seconds (board hung, wrong speed) → it
   closes and reopens the connection.
3. **Board on a different port** (Windows and Linux often give a replugged
   board a new name) → with *Find the board automatically* on, it listens on
   the other USB serial ports for slider data, switches to the one that has
   it and saves the new port. It only reads from ports, never writes.
4. **Still nothing after ~5 attempts** → a notification and a banner ask you
   to unplug the board and plug it back in. SlideMix watches for new USB
   ports and reconnects as soon as one appears (and retries every 15 seconds
   regardless), then tells you it's connected again.
5. **Serial driver stops responding** (a rare USB-serial driver fault where
   the port can't even be closed) → SlideMix restarts itself, since only a
   fresh process can recover. At most 3 automatic restarts per 10 minutes, so
   a persistent fault can't cause a restart loop; after that it asks you to
   replug and restart.

You can also restart SlideMix yourself from the tray menu or the button at the
bottom of the window.

### Shaky or jumpy sliders

Cheap potentiometers, loose wires and long cables make readings wobble or
jump, which makes the volume flicker. Two options in **Options** help:

| Setting | What it does | Delay |
| --- | --- | --- |
| Smoothing: Off | Uses every reading as-is | none |
| Smoothing: Light (default) | Ignores 1–2 reading spikes, evens out small wobble, snaps near-0/near-max to the ends | ~40 ms |
| Smoothing: Strong | Ignores bursts of up to 3 bad readings, calms heavy wobble | ~100 ms |
| Noise filter: Low/Default/High | How far a slider must move (1.5%/2.5%/3.5%) before the volume changes | none |

The **Identify sliders** window measures each slider's noise while it is at
rest (e.g. "noisy ±19 → ±3" means ±19 raw and ±3 after smoothing) and offers a
one-click fix. If a slider is still noisy with Strong smoothing, check the
wiring: a loose ground connection is the usual cause.

Settings and logs live in `%AppData%\SlideMix` (Windows) or `~/.config/slidemix`
(Linux); the **Settings & logs folder** button opens it. Start with
`slidemix -verbose` for detailed logs.

## Building from source

Requires Go (see `go.mod` for the minimum version) and a C compiler, because the
GUI toolkit ([Fyne](https://fyne.io)) uses OpenGL.

Debian/Ubuntu packages:

```bash
sudo apt-get install gcc pkg-config libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols
```

Then:

```bash
go run ./cmd/slidemix
```

To produce the release files for both platforms from Linux (needs
`gcc-mingw-w64-x86-64` in addition):

```bash
scripts/build.sh v1.2.3
```

On Windows you can build natively with any MinGW-w64 `gcc` on your `PATH`:
`go build -ldflags "-H windowsgui" ./cmd/slidemix`.

Checks run by CI:

```bash
gofmt -l .
go vet ./...
go tool staticcheck ./...
go tool govulncheck ./...
go test -race ./...
```

## Project layout

| Path | Purpose |
| --- | --- |
| `cmd/slidemix` | Entry point |
| `internal/gui` | Fyne window, tray icon |
| `internal/engine` | Wires serial input, noise filter and mixer together |
| `internal/serialio` | Serial port reading, line parsing, noise filter |
| `internal/mixer` | Maps sliders to audio sessions; runs all audio calls on one thread |
| `internal/audio` | WASAPI (Windows) and PulseAudio/PipeWire (Linux) backends |
| `internal/config` | JSON settings with validation and atomic saves |
| `internal/restart` | Relaunching SlideMix, with a limit on automatic restarts |
| `internal/install` | `-install` / `-uninstall` on Linux (program, icon, app-menu entry) |
| `internal/update` | Finding newer releases and replacing the program in place |
| `arduino/` | Board sketch |
| `scripts/build.sh` | Release build for both platforms |

## CI/CD and automatic security updates

| Workflow | What it does |
| --- | --- |
| `ci.yml` | On pushes to `main` and PRs that change app code (`cmd/`, `internal/`, `assets/`, `winres/`, `go.mod`/`go.sum`, `scripts/build.sh`, or the CI setup itself; README and other repository files don't trigger it): formatting, `go vet`, staticcheck, `go mod tidy` check, govulncheck (Linux and Windows code), tests on Linux (with a real PulseAudio server) and Windows, and a test build of both platforms, downloadable as plain files from the run's summary page for 14 days. Dependabot PRs that pass are merged automatically (major version bumps are left for review). |
| `codeql.yml` | GitHub CodeQL security analysis on Go code changes (same paths as CI) and weekly. |
| `release.yml` | On a `v*` tag (or when called by `auto-release.yml`): tests, vulnerability scan, builds, publishes a GitHub Release with exactly two downloads, `slidemix-<tag>-linux` and `slidemix-<tag>-windows.exe` (checksums in the notes), then posts to your webhook. |
| `auto-release.yml` | Daily: if dependencies changed since the last release, or the last release's binaries contain a known vulnerability that a rebuild fixes (for example a Go standard-library fix), it tags the next patch version and runs the release. |
| `dependabot.yml` | Daily Go module updates and weekly GitHub Actions updates. |

### One-time repository setup

1. **Webhook:** *Settings → Secrets and variables → Actions → New repository
   secret*, name `RELEASE_WEBHOOK_URL`, value = your webhook URL. Without it,
   releases still publish and the notification step is skipped.
2. **Dependabot security updates:** *Settings → Code security* → enable
   *Dependabot alerts* and *Dependabot security updates*.
3. **Let the workflow merge Dependabot PRs:** *Settings → Actions → General →
   Workflow permissions* → "Read and write permissions". Optionally also enable
   *Settings → General → Allow auto-merge*.
4. **CodeQL:** free for public repositories. For a private repository it needs
   GitHub Advanced Security; otherwise delete `.github/workflows/codeql.yml`.
5. **First release:** push a tag:
   ```bash
   git tag v0.1.0 && git push origin v0.1.0
   ```
   Later releases are cut the same way, or automatically by `auto-release.yml`.

## Credits and license

MIT licensed; see [LICENSE](LICENSE). Based on deej by Omri Harel (MIT).
