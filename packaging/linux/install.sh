#!/bin/sh
# Installs SlideMix for the current user (no root needed).
set -eu
here=$(cd "$(dirname "$0")" && pwd)
bin="${XDG_BIN_HOME:-$HOME/.local/bin}"
data="${XDG_DATA_HOME:-$HOME/.local/share}"

install -Dm755 "$here/slidemix" "$bin/slidemix"
install -Dm644 "$here/slidemix.png" "$data/icons/hicolor/512x512/apps/slidemix.png"
install -Dm644 "$here/slidemix.desktop" "$data/applications/slidemix.desktop"

echo "Installed to $bin/slidemix"
if ! id -nG | tr ' ' '\n' | grep -qxE 'dialout|uucp'; then
  echo
  echo "To read the serial port your user must be in the 'dialout' group"
  echo "('uucp' on Arch). Run this, then log out and back in:"
  echo "  sudo usermod -aG dialout $(id -un)"
fi
