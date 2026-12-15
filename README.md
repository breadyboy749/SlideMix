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
- Reconnects automatically when the board is unplugged and plugged back in.
- Noise filter for jittery potentiometers, and an invert option.
- Settings are saved automatically.

## Install

Download the latest archive from the [Releases](../../releases) page and check
it against `SHA256SUMS` if you like.

**Windows 10/11:** unzip `slidemix-<version>-windows-amd64.zip` anywhere and run
`slidemix.exe`. Windows may show a SmartScreen warning because the binary is not
code-signed; choose *More info → Run anyway*.

**Linux (x86-64, PulseAudio or PipeWire):**

```bash
mkdir slidemix && tar xzf slidemix-*-linux-amd64.tar.gz -C slidemix && ./slidemix/install.sh
```

Your user needs access to serial ports. On most distributions that means the
`dialout` group (`uucp` on Arch); `install.sh` tells you if you're missing it:

```bash
sudo usermod -aG dialout "$USER"   # then log out and back in
```

The Linux build needs glibc and the usual desktop graphics libraries (OpenGL,
X11 or XWayland), which every mainstream desktop distribution ships.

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
   and click **Connect**.
2. Move a slider: its meter in the **Sliders** section follows it. New rows
   appear automatically for every slider the board reports.
3. Type what each slider controls, or click **Choose** to pick from the apps
   that are playing sound right now. Several targets can share a slider
   (`chrome.exe, discord.exe`).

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

To produce release archives for both platforms from Linux (needs
`gcc-mingw-w64-x86-64` and `zip` in addition):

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
| `arduino/` | Board sketch |
| `scripts/build.sh` | Release build for both platforms |

## CI/CD and automatic security updates

| Workflow | What it does |
| --- | --- |
| `ci.yml` | On every push/PR: formatting, `go vet`, staticcheck, `go mod tidy` check, govulncheck (Linux and Windows code), tests on Linux (with a real PulseAudio server) and Windows, and a build of both release archives. Dependabot PRs that pass are merged automatically (major version bumps are left for review). |
| `codeql.yml` | GitHub CodeQL security analysis on pushes, PRs and weekly. |
| `release.yml` | On a `v*` tag (or when called by `auto-release.yml`): tests, vulnerability scan, builds, publishes a GitHub Release with both archives and `SHA256SUMS`, then posts to your webhook. |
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
