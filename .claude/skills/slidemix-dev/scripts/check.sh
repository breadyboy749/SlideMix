#!/usr/bin/env bash
# shellcheck disable=SC2016 # single-quoted scripts are expanded by an inner bash -c
# Runs the same checks as CI. Usage: check.sh [--no-vuln]
# Run from anywhere inside the repo.
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1
novuln=false; [ "${1:-}" = "--no-vuln" ] && novuln=true

bin=$(mktemp -d); trap 'rm -rf "$bin"' EXIT
win=(env GOOS=windows CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc)
failed=()
step() { local name=$1; shift; echo "== $name"; if "$@"; then echo "   ok"; else echo "   FAILED"; failed+=("$name"); fi; }

step "build tools for the host" go build -o "$bin/" honnef.co/go/tools/cmd/staticcheck golang.org/x/vuln/cmd/govulncheck
step "gofmt" bash -c 'out=$(gofmt -l .); [ -z "$out" ] || { echo "$out"; false; }'
step "go mod tidy" bash -c 'go mod tidy && git diff --exit-code go.mod go.sum'
step "vet (linux)" go vet ./...
step "vet (windows)" "${win[@]}" go vet ./...
step "staticcheck (linux)" "$bin/staticcheck" ./...
step "staticcheck (windows)" "${win[@]}" "$bin/staticcheck" ./...
if $novuln; then
  echo "== govulncheck skipped (--no-vuln): CI still runs it"
else
  step "govulncheck (linux)" "$bin/govulncheck" ./...
  step "govulncheck (windows)" "${win[@]}" "$bin/govulncheck" ./...
fi
step "tests (race)" go test -race -count=1 ./...
step "windows test compile" bash -c 'for p in $(go list ./internal/... | grep -v /gui); do GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null "$p" || exit 1; done'

echo
if [ ${#failed[@]} -eq 0 ]; then echo "ALL CHECKS PASSED"; else echo "FAILED: ${failed[*]}"; exit 1; fi
