# Maintaining `verify-agy-dart`

This guide is self-contained inside `agy-dart` so any maintainer or coding agent working from a standalone clone can keep `.agents/skills/verify-agy-dart/` accurate as the codebase evolves.

## When to Run Maintenance

Run a maintenance pass whenever a change adds, renames, or removes:
- MCP tools, tool schemas, wire limits, or MCP App resources (`internal/fasttools/`, `internal/contexttools/`, `internal/mcp/`)
- Lifecycle hooks or CLI filter rules (`internal/hooks/`, `internal/clifilter/`, `internal/filters/`)
- Sidecar HTTP endpoints, auth/CSRF rules, or dashboard UI selectors/behavior (`internal/sidecar/`, `web/src/`)
- Windows Dynamic Island behavior or menus (`internal/islandwin/`)
- CLI subcommands, installer manifests, or audit checks (`cmd/agy-dart/`, `internal/installer/`, `internal/devtools/`)

## Scope Boundary

- Edit only files inside `.agents/skills/verify-agy-dart/` (`SKILL.md`, `MAINTAINING.md`, `features/*.md`, and `scripts/`).
- Never modify product code silently during a maintenance pass, and never relax assertions to hide a regression.

For ad-hoc interactive browser/desktop debugging, manual visual proof layouts, and standalone visual proof flags (`--inspect-png`, `--compare-png`, `--roi-crop`, `--grid-spec`, `--backdrop-capture`), follow [DESKTOP-PLAYBOOK.md](./DESKTOP-PLAYBOOK.md).

## Maintenance Loop

### 1. Structural Check

Run the built-in validator from the `agy-dart` repository root (no external tools required):

```powershell
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --check-features
```

Fix any missing, orphan, or duplicate links in `features/index.md`, broken 4-H2 feature structure, oversized skill files (`>= 45,000` bytes), or hardcoded machine-specific paths before continuing.

### 2. Source-vs-Map Audit

Find the last full maintenance sync commit and inspect what changed in product code since then:

```powershell
git log --grep="Maintained the whole feature map." -n 1 --oneline -- .agents/skills/verify-agy-dart
git log --stat <last-sync-commit>..HEAD
```

For each affected feature file in `features/*.md` (or all feature files for a full audit):
1. Read the feature file alongside the real source entry points it describes.
2. Note any outdated flags, routes, DOM handles, exit codes, or error messages (`doc drift`).
3. Note any new user-facing surface not yet covered by `features/index.md` (`missing feature`).
4. Do not drive the app during the read pass so edits and observations stay separated.

### 3. Live Re-Verification

Drive every affected surface end-to-end against an isolated temporary directory and save evidence outside git:

```powershell
# Backend, MCP, hooks, sidecar HTTP, audit, installer
go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <outside-git-dir>

# Headless Chromium CDP dashboard UI
go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <outside-git-dir>

# Cross-platform real-computer desktop E2E (install flow + visible browser + Dynamic Island)
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <outside-git-dir>
```

Keep these invariants throughout live runs:
- If an instance behaves unexpectedly or fails, run the read-only `Doctor` checks in [SKILL.md](./SKILL.md) before driving the next feature.
- Confirm every evidence file still exists in `--evidence-dir` after cleanup removes temporary directories.
- If a feature cannot be reached on the current host (for example headless SSH/CI without a display, non-Windows host for Windows Dynamic Island GUI, missing optional `agy-dart-hook.exe`, or an external MCP App iframe host), record the exact command tried and unmet precondition as `verified-unreachable` instead of claiming a pass.
- If `playwright-cli` or `cua-driver` is missing, install them for full Tier 1 fidelity (or verify Tier 2 built-in fallback explicitly).

### 4. Triage Findings

Sort every discrepancy into one of three buckets:
1. **Doc drift** — the application behavior intentionally changed and `features/*.md` or `SKILL.md` is stale: update the map/doc.
2. **Driver gap** — the application works, but `scripts/drive-verify.go`, `scripts/drive-ui.go`, or `scripts/desktope2e/` fails to drive it: fix the script under `.agents/skills/verify-agy-dart/scripts/` and re-run that driver live.
3. **Product defect** — the application itself is broken: keep the failing assertion intact, record exact reproduction steps and evidence, and open/submit a separate product-fix commit before updating expectations.

### 5. Final Checks and Commit

Before committing verified maintenance updates:

```powershell
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --check-features
gofmt -l .agents/skills cmd internal embed.go embed_test.go
$env:CGO_ENABLED = '0'
go vet ./... ./.agents/skills/verify-agy-dart/scripts/desktope2e
go test -count=1 ./...
# Note: `go test ./...` skips dot-prefixed `.agents/`, so run the desktope2e unit tests explicitly.
go test -count=1 ./.agents/skills/verify-agy-dart/scripts/desktope2e
foreach ($target in 'windows/amd64','windows/arm64','darwin/arm64','linux/amd64') {
  $p = $target.Split('/')
  $env:GOOS = $p[0]; $env:GOARCH = $p[1]
  go build -o NUL ./.agents/skills/verify-agy-dart/scripts/desktope2e
}
```

- Re-read every modified file and confirm `git status --short` contains only `.agents/skills/verify-agy-dart/` changes.
- Confirm `cua-driver status` matches its pre-run state and no spawned `agy-dart` or browser PIDs remain.
- When the entire feature map has been audited and re-verified, include the line `Maintained the whole feature map.` in the commit body so the next maintainer can locate the baseline with `git log --grep`.
