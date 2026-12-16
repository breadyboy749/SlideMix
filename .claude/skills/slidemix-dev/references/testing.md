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
