---
name: slidemix-dev
description: Develop, test, debug and release SlideMix, the Go/Fyne slider volume mixer in this repo (Windows + Linux, Arduino over USB serial, deej protocol). Use for any change to its code, GUI, serial handling, smoothing, audio backends, CI/CD workflows, releases or packaging, and for help installing or running it (e.g. on Bazzite) or pushing it to GitHub.
---

# SlideMix development

`AGENTS.md` at the repo root has the always-needed essentials (layout,
commands, rules, top gotchas, the maintainer's working agreement). This skill
adds the detail. Read only the reference you need:

| Task | Read |
| --- | --- |
| Understanding or changing how parts fit together, threading, data flow | `references/architecture.md` |
| Testing anything beyond unit tests: real PulseAudio, fake serial board, GUI screenshots, unplug/replug, exclusive-port checks | `references/testing.md` |
| CI, Dependabot, CodeQL, releases, webhook, auto-release | `references/ci-release.md` |
| Something behaves strangely, or before touching serial/smoothing/Windows/CI code | `references/gotchas.md` |
| Installing/running for users (Bazzite, Windows), pushing to GitHub, SSH, SHA-1 vs SHA-256 repos | `references/deploy.md` |

## Scripts (`scripts/`, run from the repo root)

| Script | What it does |
| --- | --- |
| `setup-dev-env.sh` | Installs build/test packages on Debian/Ubuntu (incl. CI containers) |
| `check.sh [--no-vuln]` | Everything CI checks: gofmt, tidy, vet + staticcheck (Linux and Windows), govulncheck (both), race tests, Windows test compile |
| `pulse-server.sh` | Starts a PulseAudio server with virtual sinks and prints the `PULSE_SERVER=` line to export |
| `fake-board.py LINK [options]` | Emulates a slider board on a pseudo-terminal; configurable noise, spikes and a slider that moves on demand |
| `gui-shot.sh OUT.png [seconds]` | Runs the app on a virtual display with a throwaway config dir and saves a screenshot |

## Workflow for a change

1. Read the relevant reference above, and the code you'll touch.
2. Look up current versions/APIs of anything external instead of trusting
   memory (Go module proxy: `curl -s https://proxy.golang.org/<module>/@latest`;
   GitHub action tags: `git ls-remote --tags https://github.com/<owner>/<action>`).
3. Write or update tests first where practical; the serial, mixer, engine and
   restart packages are built to be tested with fakes.
4. Run `scripts/check.sh`. For GUI or end-to-end behaviour, also use the rigs
   in `references/testing.md` and look at a screenshot.
5. Update `README.md` (user-facing behaviour), `AGENTS.md` (rules/gotchas) and
   this skill (anything learned the hard way) in the same change.
6. Tell the maintainer exactly what was and wasn't verified.
