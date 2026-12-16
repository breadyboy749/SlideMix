#!/usr/bin/env bash
# Builds one self-contained program file per platform into dist/:
#   slidemix-<version>-linux        (x86-64; `./slidemix-... -install` sets it up)
#   slidemix-<version>-windows.exe  (x86-64; icon and version info embedded)
# plus SHA256SUMS. Runs on Linux; the Windows binary is cross-compiled with
# MinGW-w64.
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
linux="slidemix-${version}-linux"
windows="slidemix-${version}-windows.exe"
rm -rf "$dist"
mkdir -p "$dist"

echo "==> Linux amd64"
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags "$ldflags" -o "$dist/$linux" ./cmd/slidemix

echo "==> Windows amd64"
# Icon, version info and manifest (DPI awareness, no elevation) for the .exe
go tool go-winres make --in winres/winres.json --out cmd/slidemix/rsrc \
  --arch amd64 --product-version "$numeric" --file-version "$numeric"
trap 'rm -f cmd/slidemix/rsrc_windows_*.syso' EXIT
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC="${CC_WINDOWS:-x86_64-w64-mingw32-gcc}" \
  go build -trimpath -ldflags "$ldflags -H windowsgui" -o "$dist/$windows" ./cmd/slidemix

(cd "$dist" && sha256sum -- "$linux" "$windows" > SHA256SUMS)
echo "==> Done"
ls -l "$dist"
