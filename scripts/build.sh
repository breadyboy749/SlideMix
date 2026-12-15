#!/usr/bin/env bash
# Builds release archives for Linux (amd64) and Windows (amd64) into dist/.
# Runs on Linux; the Windows binary is cross-compiled with MinGW-w64.
#
# Usage: scripts/build.sh [version]     e.g. scripts/build.sh v1.2.3
set -euo pipefail

version="${1:-dev}"
root="$(cd "$(dirname "$0")/.." && pwd)"
dist="$root/dist"
cd "$root"

# Windows file versions must be numeric: v1.2.3 -> 1.2.3.0, anything else -> 0.0.0.0
if [[ "$version" =~ ^v?([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
  numeric="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}.0"
else
  numeric="0.0.0.0"
fi

ldflags="-s -w -X slidemix/internal/version.Version=${version}"
rm -rf "$dist"
mkdir -p "$dist/linux" "$dist/windows"

echo "==> Linux amd64"
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags "$ldflags" -o "$dist/linux/slidemix" ./cmd/slidemix
cp assets/icon.png "$dist/linux/slidemix.png"
cp packaging/linux/slidemix.desktop packaging/linux/install.sh LICENSE README.md "$dist/linux/"
cp -r arduino "$dist/linux/"
tar -C "$dist/linux" -czf "$dist/slidemix-${version}-linux-amd64.tar.gz" .

echo "==> Windows amd64"
# Icon, version info and manifest (DPI awareness, no elevation) for the .exe
go tool go-winres make --in winres/winres.json --out cmd/slidemix/rsrc \
  --arch amd64 --product-version "$numeric" --file-version "$numeric"
trap 'rm -f cmd/slidemix/rsrc_windows_*.syso' EXIT
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC="${CC_WINDOWS:-x86_64-w64-mingw32-gcc}" \
  go build -trimpath -ldflags "$ldflags -H windowsgui" -o "$dist/windows/slidemix.exe" ./cmd/slidemix
cp LICENSE README.md "$dist/windows/"
cp -r arduino "$dist/windows/"
(cd "$dist/windows" && zip -qr "$dist/slidemix-${version}-windows-amd64.zip" .)

rm -rf "$dist/linux" "$dist/windows"
(cd "$dist" && sha256sum -- *.tar.gz *.zip > SHA256SUMS)
echo "==> Done"
ls -l "$dist"
