#!/usr/bin/env bash
# Builds SlideMix, runs it on a virtual display (Xvfb :99) with a throwaway
# config directory, takes a screenshot of the main window, and stops it.
# Usage: gui-shot.sh OUT.png [seconds=5] [config-json]
set -euo pipefail
out=$(realpath -m "$1"); wait=${2:-5}; cfg=${3:-}
cd "$(git rev-parse --show-toplevel)"

work=$(mktemp -d)
cleanup() { if [ -n "${app:-}" ]; then kill "$app" 2>/dev/null || true; wait "$app" 2>/dev/null || true; fi; rm -rf "$work"; }
trap cleanup EXIT
go build -o "$work/slidemix" ./cmd/slidemix

export DISPLAY=:99
if ! xdotool getdisplaygeometry >/dev/null 2>&1; then
  Xvfb :99 -screen 0 1400x1000x24 >/dev/null 2>&1 &
  for _ in $(seq 1 20); do xdotool getdisplaygeometry >/dev/null 2>&1 && break; sleep 0.25; done
fi

export HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config"
mkdir -p "$XDG_CONFIG_HOME/slidemix"
[ -n "$cfg" ] && printf '%s\n' "$cfg" > "$XDG_CONFIG_HOME/slidemix/config.json"

"$work/slidemix" >"$work/app.log" 2>&1 & app=$!
sleep "$wait"
win=$(xdotool search --name "^SlideMix$" | head -1 || true)
if [ -z "$win" ]; then echo "SlideMix window not found; log:" >&2; tail -20 "$work/app.log" >&2; exit 1; fi
import -window "$win" "$out"
echo "saved $out"
