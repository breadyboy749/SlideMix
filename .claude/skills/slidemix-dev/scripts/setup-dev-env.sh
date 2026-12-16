#!/usr/bin/env bash
# Installs what building and testing SlideMix needs on Debian/Ubuntu.
# Go itself comes from go.mod's toolchain line (Go >= 1.21 downloads it).
set -euo pipefail
sudo=""; [ "$(id -u)" -ne 0 ] && sudo="sudo"
export DEBIAN_FRONTEND=noninteractive
$sudo apt-get update -qq
$sudo apt-get install -y -qq --no-install-recommends \
  gcc pkg-config libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols \
  gcc-mingw-w64-x86-64 zip \
  pulseaudio pulseaudio-utils \
  xvfb xdotool imagemagick python3-xlib shellcheck
echo "Done. Go: $(go version 2>/dev/null || echo 'not installed - install Go first')"
