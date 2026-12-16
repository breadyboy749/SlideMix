# SlideMix – notes for coding agents

SlideMix controls per-app volume on **Windows and Linux** with physical sliders
on an Arduino-compatible board (USB serial). It is a Go rewrite of
[deej](https://github.com/omriharel/deej) (MIT; keep Omri Harel's copyright in
`LICENSE`) with a Fyne GUI, and speaks deej's serial protocol:
one line per reading, values 0–1023 separated by `|`, e.g. `1023|512|0\r\n`.

For deeper detail (test rigs, release procedure, history of decisions, full
gotcha list) use the **`slidemix-dev` skill** in `.claude/skills/slidemix-dev/`.

## Working agreement with the maintainer

- **Never guess.** If something can't be verified, say so and say what would
  verify it. Don't fill gaps with assumptions (APIs, versions, settings, URLs).
- Use calibrated language unless every angle was checked; say briefly what was
  checked. Look up current library/tool versions and APIs instead of relying
  on memory.
- Report results faithfully: failing tests, skipped steps, and anything
  untested (especially Windows runtime and real hardware).
- When a test fails, decide whether the test or the code is wrong before
  changing either, and say which.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/slidemix` | Entry point; relaunches the app after `gui.Run` when asked |
| `internal/gui` | Fyne window, tray, replug banner, serial monitor window (`monitor.go`), theme + custom widgets (`style.go`) |
| `internal/engine` | Wires serial → filter → mixer; thread-safe API for the GUI |
| `internal/serialio` | Port open/list, line parsing, smoothing + noise filter, monitor stats, `Runner` (reconnect, watchdog, auto-detect, wedge detection) |
| `internal/mixer` | Maps slider targets to audio sessions; **all audio calls on one goroutine** |
| `internal/audio` | `Backend`/`Session` interfaces; WASAPI (`_windows.go`), PulseAudio/PipeWire (`_linux.go`) |
| `internal/config` | JSON settings: validation, size limits, atomic 0600 saves |
| `internal/restart` | Relaunch with a limit of 3 automatic restarts / 10 min |
| `internal/install` | Linux `-install`/`-uninstall`: binary to `~/.local/bin`, embedded icon, generated `.desktop` |
| `internal/update` | Release check (GitHub API), download + SHA-256 + `-version` self-test, in-place swap (`.old` on Windows), cleanup |
| `internal/logging` | `slog` to file (rotated at 2 MiB) + stderr |
| `arduino/slidemix` | Board sketch |
| `scripts/build.sh` | One release file per platform: `slidemix-<v>-linux`, `slidemix-<v>-windows.exe` (MinGW cross-compile) |
| `.github/` | CI, CodeQL, release, auto-release, Dependabot |

## Commands

Run all checks (same as CI) with `.claude/skills/slidemix-dev/scripts/check.sh`,
or individually:

```bash
gofmt -l .                                   # must print nothing
go mod tidy && git diff --exit-code go.mod go.sum
go vet ./...
GOOS=windows CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc go vet ./...
go test -race ./...
scripts/build.sh v0.0.0-dev                  # both release files into dist/
```

staticcheck and govulncheck are `tool` dependencies in `go.mod`. For Windows
checks, **build them for the host first** (`go build -o bin/ honnef.co/go/tools/cmd/staticcheck golang.org/x/vuln/cmd/govulncheck`)
and run the binaries with `GOOS=windows …`; `GOOS=windows go tool X` builds a
Windows `.exe` that can't run on Linux.

Linux build needs: `gcc pkg-config libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols`
(Fyne 2.8 builds GLFW with Wayland support), plus `gcc-mingw-w64-x86-64`
for the Windows cross-build.

## Rules

- **Audio threading:** never call `audio.Backend`/`Session` outside
  `mixer.Run`'s goroutine. On Windows that goroutine holds a locked OS thread
  with COM initialised (`audio.LockThread`).
- **GUI updates from goroutines go through `fyne.Do`.**
- Keep the serial protocol deej-compatible.
- Ports are **only read**, never written. Auto-detect probes **USB** ports only.
- New config fields: add to `Default()`, `Validate()`, `Normalize()` and a
  test that an older file without the field loads with the default.
- Pin GitHub Actions to full commit SHAs (with a `# vX.Y.Z` comment); look the
  SHA up, don't invent it.
- Releases ship exactly one file per platform; anything else the user needs
  must be embedded in the binary (see `internal/install`).
- CI and CodeQL run only for changes under the `paths` lists in their
  workflows. A new top-level app directory must be added there.
- **Updates replace the running file in place** (path recorded at start in
  `main`, never `os.Executable()` after a swap) and only after the user
  clicks Update. `update.AssetName` must match `scripts/build.sh` (a test
  checks), and `-version` must keep printing exactly `slidemix <tag>` before
  any GUI/config work – the updater runs the new file with it.
- Commit only when asked. Don't put model names in commits/PRs.
- Add tests with every behaviour change; the serial/mixer/engine packages are
  designed to be tested with fakes (see existing `_test.go` files).

## Top gotchas

1. Linux reports a missing port as raw `ENOENT`; Windows as `serial.PortNotFound`. Handle both (`errors.Is(err, fs.ErrNotExist)`).
2. `serial.PortBusy` is error code **0**, so a zero-value `serial.PortError{}` *is* "busy".
3. Root bypasses `TIOCEXCL`: two processes running as root can open one port and corrupt each other's lines. Test exclusivity as a normal user.
4. Don't pre-check ports against the OS port list: `/dev/serial/by-id/...` symlinks are valid but unlisted.
5. Smoothing + noise deadband would stop short of the target; the filter "chases" after a real move until the value settles (`settleReadings`). Don't remove it.
6. Windows `NewCallback` has a process-wide limit: create callbacks once (see `foreground_windows.go`).
7. Tags pushed with `GITHUB_TOKEN` don't trigger workflows, so `auto-release.yml` calls `release.yml` via `workflow_call`.
8. GitHub only accepts SHA-1 repositories for this project; create local repos with `git init --object-format=sha1`.

## Not yet verified (as of the last session)

Windows at runtime (only cross-compiled and unit-tested), real hardware,
PipeWire (tested against PulseAudio), desktop notifications appearing, the GUI
glue for automatic restart on a wedged driver, the GitHub workflows
themselves (they had not run on GitHub yet), and self-update against the real
GitHub API and on Windows (the `.exe` rename swap, antivirus/SmartScreen
reactions). The Linux self-update was tested end to end against a fake
api.github.com, see the skill's testing reference.
