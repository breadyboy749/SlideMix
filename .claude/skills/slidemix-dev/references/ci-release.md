# CI/CD and releases

## Workflows (`.github/workflows/`)

| File | Trigger | Does |
| --- | --- | --- |
| `ci.yml` | push to main / PRs **that touch app paths** (YAML anchor `app-paths`: `cmd`, `internal`, `assets`, `winres`, `go.mod`, `go.sum`, `scripts/build.sh`, `.github/actions`, `ci.yml`), manual | gofmt, `go mod tidy` check, vet + staticcheck (Linux and Windows), govulncheck (both), Linux tests with a real PulseAudio null sink + 30 s fuzz, Windows tests (explicit package list, `CGO_ENABLED=0`), build of both files, each uploaded with `archive: false` so it downloads unzipped. `dependabot-merge` job squash-merges Dependabot PRs after all jobs pass unless semver-major. |
| `codeql.yml` | push/PRs on the same app paths (+ `codeql.yml`), weekly | CodeQL `security-and-quality` for Go (manual build). Needs GitHub Advanced Security on private repos. |
| `release.yml` | `v*.*.*` tag, manual (existing tag), `workflow_call` | verify (vet, test, govulncheck) → `scripts/build.sh $TAG` → `gh release create --verify-tag --generate-notes` with **only** `slidemix-$TAG-linux` and `slidemix-$TAG-windows.exe`, SHA256SUMS pasted into the notes (or upload `--clobber` on rerun) → POST to `RELEASE_WEBHOOK_URL` |
| `auto-release.yml` | daily 05:17 UTC, manual | Releases next patch version if modules **linked into the app** changed since the last tag (`go list -deps` for both OSes, so tool-only bumps don't count) or the last release's binaries are vulnerable (`govulncheck -mode=binary` on the downloaded `slidemix-$last-linux`/`-windows.exe`, exit 3) **and** the current source is clean. Tags with `GITHUB_TOKEN`, then calls `release.yml`. Needs one manual tag first. |
| `.github/actions/setup` | composite | setup-go `stable` + `check-latest`, apt deps (no `zip` any more), builds staticcheck/govulncheck into `$RUNNER_TEMP/bin` (Linux) |
| `.github/dependabot.yml` | – | gomod daily (minor/patch grouped; security PRs separate), github-actions weekly (incl. `/.github/actions/*`) |

When changing the Windows test list in `ci.yml`, add new packages explicitly.

Path filters: Dependabot's github-actions PRs only run CI (and get
auto-merged) when they touch `ci.yml` or `.github/actions/`; a PR that only
bumps actions in `release.yml`/`auto-release.yml`/`codeql.yml` stays open for
a manual merge. If branch protection ever requires CI checks, path-filtered
PRs would wait forever on them – switch to a job-level change check then.

GitHub always adds "Source code (zip/tar.gz)" to releases; it cannot be
disabled (docs: "GitHub will automatically include links…"). GitHub Packages
has no registry type for plain binaries, so Releases is where downloads go.

## Conventions

- Pin every action to a full SHA with a version comment. Look up:
  `git ls-remote --tags --refs https://github.com/<owner>/<repo>` then
  `git ls-remote https://github.com/<owner>/<repo> 'refs/tags/<tag>^{}'`
  (fall back to the non-peeled ref). Read the action's `action.yml` at that
  SHA to confirm inputs before using them.
- Lint workflows: `go install github.com/rhysd/actionlint/cmd/actionlint@latest`
  (+ `shellcheck` installed) and run `actionlint` in the repo root.
- Pass untrusted/`inputs` values into scripts through `env:`, not `${{ }}`
  inside `run:`.
- Logic in workflow scripts can be tested locally by extracting the `run:`
  block with Python/`yaml` and running it with stub `gh`/`govulncheck`
  executables on `PATH` (done for the auto-release decision: no change → no
  release; tool-only bump → none; linked dep change → release; vulnerable
  binaries + clean source → release; no fix yet → none).

## Webhook

Secret `RELEASE_WEBHOOK_URL`. Payload built with `jq`:
`{"username": "SlideMix Releases", "content": "SlideMix vX.Y.Z is ready: <url> (<reason>)"}`.
The maintainer's endpoint follows a Discord-style "execute webhook" body
(`content`, `embeds`, `username`, …); an empty message returns 400 and
blocklisted text 403. Embeds were not used because their structure wasn't
specified. Missing secret → step logs a notice and succeeds.

## Repository settings the workflows rely on

1. Secret `RELEASE_WEBHOOK_URL` (optional).
2. Settings → Actions → General → Workflow permissions: Read and write.
3. Dependabot alerts + security updates enabled.
4. Optional: Allow auto-merge.

## Releasing by hand

```bash
git tag vX.Y.Z && git push origin vX.Y.Z
```

Local dry run of the artifacts: `scripts/build.sh vX.Y.Z` → `dist/` with
`slidemix-vX.Y.Z-linux`, `slidemix-vX.Y.Z-windows.exe`, `SHA256SUMS`.
Downloads lose the executable bit, hence `chmod +x` in the README.
The Windows `.exe` gets icon, version info and a manifest (asInvoker,
PerMonitorV2 DPI) from `winres/winres.json` via `go tool go-winres`.
Linux binary is built on ubuntu-latest, so it needs a glibc at least that new.

## Status

The workflows had not yet run on GitHub at the end of the first sessions;
expect possible first-run fixes.
