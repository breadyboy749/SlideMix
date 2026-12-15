# Security policy

Please report vulnerabilities privately through GitHub: *Security → Report a
vulnerability* on this repository. Do not open a public issue.

## What's automated

- Every push and pull request is scanned with `govulncheck` (Linux and Windows
  code) and GitHub CodeQL.
- Dependabot checks Go modules daily and GitHub Actions weekly. Passing
  minor/patch updates are merged automatically.
- A daily job re-scans the latest release's binaries. If a vulnerability can
  be fixed by rebuilding (including Go standard-library fixes), a new patch
  release is built and published automatically.
- All GitHub Actions are pinned to full commit SHAs.

## Application hardening

- SlideMix needs no network access and opens no listening sockets.
- The settings file is validated, size-limited and written atomically with
  owner-only permissions.
- Serial input is length-limited and strictly parsed (fuzz-tested).
- The Windows binary runs as the invoking user (no elevation).
