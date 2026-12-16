# Testing

All scripts are in `.claude/skills/slidemix-dev/scripts/` (paths below are
relative to the repo root). They were written for a Debian/Ubuntu-style Linux
environment such as a CI runner or cloud dev container.

## 1. Unit tests and checks

```bash
.claude/skills/slidemix-dev/scripts/check.sh          # everything CI runs
.claude/skills/slidemix-dev/scripts/check.sh --no-vuln # if vuln.go.dev is unreachable
```

- Fuzz the parser: `go test -run='^$' -fuzz=FuzzParseLine -fuzztime=30s ./internal/serialio/`
- Repeat flaky-prone tests: `go test -race -count=3 ./internal/...`
- Windows tests can only be **compiled** on Linux
  (`GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./internal/<pkg>/`);
  they run on the `windows-latest` CI job.
- Serial recovery is tested against a simulated USB bus in
  `internal/serialio/recover_test.go` (plug/unplug/rename, silent, stalling
  and wedged devices). Extend it there rather than with real ports.

## 2. Real audio (Linux)

```bash
eval "$(.claude/skills/slidemix-dev/scripts/pulse-server.sh)"   # exports PULSE_SERVER
SLIDEMIX_REQUIRE_AUDIO=1 go test -count=1 -v -run Pulse ./internal/audio/
pactl get-sink-volume @DEFAULT_SINK@          # check what the app did
pacat --playback /dev/zero &                  # an "app" stream, key "pacat"
```

Without `SLIDEMIX_REQUIRE_AUDIO=1` the integration test skips when no server
is found. In containers running as root, `XDG_RUNTIME_DIR` is usually unset,
so `PULSE_SERVER` must be exported (the script does it).

## 3. Fake slider board

```bash
.claude/skills/slidemix-dev/scripts/fake-board.py /tmp/ttyFAKE \
    --noise 1,6,20,1 --spikes 0,0,0.04,0 --base 800,500,650,300 \
    --move-flag /tmp/MOVE --move-input 4 &
touch /tmp/MOVE; sleep 1; rm /tmp/MOVE      # make input 4 sweep for a second
```

It creates a pseudo-terminal, symlinks it at the given path and sends ~100
lines/s. Kill it to simulate an unplug (the symlink dangles → "not found");
start it again to replug. A pty is **not** listed as a USB port, so
hot-plug detection does not fire; the 15 s slow retry reconnects instead.
Instant reconnect is covered by `recover_test.go`.

## 4. GUI screenshots

```bash
.claude/skills/slidemix-dev/scripts/gui-shot.sh /tmp/shot.png 5 '{"port":"/tmp/ttyFAKE","baud":9600}'
```

Starts `Xvfb :99` if needed, runs a fresh build with a throwaway config dir
(the optional JSON is written as its `config.json`), waits, screenshots,
stops the app. Then look at the PNG. For interaction keep the app running
yourself and use `xdotool` (`search --name "^SlideMix$"`, `windowsize`,
`mousemove X Y click 1`, `click 5` to scroll).

- On a Wayland desktop (e.g. Bazzite) run it with `WAYLAND_DISPLAY` and
  `XDG_SESSION_TYPE` unset: Fyne 2.8 prefers Wayland, so the window otherwise
  opens on the real desktop and the script reports "window not found".
- Light theme: `FYNE_THEME=light` (or `dark`).
- There is no window manager in Xvfb: `xdotool windowclose` *destroys* the
  window (X error, exit 1) instead of a normal close. To test the close
  button send `WM_DELETE_WINDOW` with python3-xlib (a ClientMessage with
  `WM_PROTOCOLS` / `WM_DELETE_WINDOW`).
- No notification daemon or tray host runs there: notifications and tray
  can't be observed; say so when reporting.
- Measure the content's minimum size if something is clipped: log
  `obj.MinSize()` of each card temporarily (non-wrapping labels/checkboxes
  are the usual cause).

## 5. Exclusive port access

Must be tested as a **non-root** user (root bypasses `TIOCEXCL`): create a
throwaway user, make the pty readable (`chmod 666`), and open the port twice
from a small Go program built from the repo; the second open must fail with
"Serial port busy" and `serialio.IsBusy(err) == true`. Remove the user and
restore permissions afterwards.

## 6. Before reporting

- Verify measurements (e.g. `grep -o 's3=0.[0-9][0-9]'` truncates `0.6299…`
  to `0.62` – this caused a false alarm once).
- List what is untested: Windows runtime, real board, PipeWire, notifications,
  wedge auto-restart end to end.

## Self-update against a fake GitHub (container only)

Tested once end to end in `ubuntu:24.04` under podman (not on the host – it
edits `/etc/hosts`):
1. Build two copies with `-ldflags "-X slidemix/internal/version.Version=v1.2.3"`
   and `…v1.2.4`.
2. Self-signed cert for `api.github.com` (`openssl req -x509 … -addext
   subjectAltName=DNS:api.github.com`), appended to the system bundle and
   passed with `SSL_CERT_FILE` (Go honours it on Linux);
   `echo "127.0.0.1 api.github.com" >> /etc/hosts`.
3. A ~40-line Go server on :443 serving `/repos/breadyboy749/SlideMix/releases/latest`
   (tag, `html_url`, one asset with `browser_download_url`, `size`,
   `digest: sha256:…`) and the download path.
4. `old -install`, start `~/.local/bin/slidemix` under Xvfb with `dbus-launch`;
   the card appears after `firstUpdateCheck` (1 min). Click *Update now*
   (xdotool, window coords ~100,186), then check the log
   (`update installed; restarting` → `starting version=v1.2.4`), that only one
   file is in `~/.local/bin` and `-version` reports v1.2.4.
- Screenshots of the lower Options card need a taller Xvfb screen
  (`-screen 0 1400x1900x24`, `xdotool windowsize`); scrolling didn't reach it.
- `pkill -f slidemix` inside `bash -c '…slidemix…'` kills the shell itself; use
  `pkill -x slidemix`.
- An e2e Go test using the real `dist/` builds (copied into `internal/update`
  temporarily, since `internal/` can't be imported from outside) also checked
  that a Windows `.exe` served as the Linux file is refused by the `-version`
  self-test (`exec format error`) and nothing changes.
