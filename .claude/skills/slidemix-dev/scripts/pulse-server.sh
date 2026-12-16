#!/usr/bin/env bash
# Starts a PulseAudio server with two virtual output devices ("virtual",
# and "headset" described as "Headset") for audio tests, then prints the
# line to export. Usage: eval "$(pulse-server.sh)"
set -euo pipefail
if ! pactl info >/dev/null 2>&1; then
  pulseaudio --daemonize=yes --exit-idle-time=-1 -n \
    --load="module-native-protocol-unix" \
    --load="module-null-sink sink_name=virtual" \
    --load="module-null-sink sink_name=headset sink_properties=device.description=Headset" \
    >/dev/null 2>&1 || true
  for _ in $(seq 1 20); do pactl info >/dev/null 2>&1 && break; sleep 0.25; done
fi
server=$(pactl info | sed -n 's/^Server String: //p')
[ -n "$server" ] || { echo "echo 'PulseAudio did not start' >&2; false"; exit 1; }
case "$server" in unix:*|tcp:*) ;; *) server="unix:$server" ;; esac
echo "export PULSE_SERVER=$server"
