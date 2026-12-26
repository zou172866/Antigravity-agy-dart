# Lifecycle Hooks and CLI Filter (`agy-dart hook`, `agy-dart cli-filter`)

`agy-dart` exposes five lifecycle hooks (`session-start`, `pre-tool-use`, `post-tool-use`, `pre-invocation`, `stop`) via `agy-dart hook <event>` plus `agy-dart cli-filter` for bounded command output filtering, all failing open on hook errors, emitting 0 bytes on `stderr` for hooks, and avoiding mid-turn prompt-cache prefix pollution.

## Sub-features

- `hook-pre-tool-use-dump-deny`: Denies compound/nested shell dump commands (`echo hi && cat big.log`, `bash -c "cat big.log"`), braced blocks (`{ cat big.log; }`), tilde/env/var targets (`cat ~/big.log`, `cat $HOME/big.log`, `cat $f`), comma-separated lists (`Get-Content med.txt,med2.txt`), and unescaped backtick target names over `run_command`.
- `hook-pre-tool-use-paged-allow`: Allows bounded/paged commands (`echo hi && cat big.log | head -n 50`).
- `hook-agents-md-zero-sqlite`: Allows benign reads (`AGENTS.md`, `SKILL.md`, `/.agents/skills/`, `/attachments/`, and likely binary heads) without creating a SQLite DB (`0-SQLite` fast path) when `SensitiveFileGuard` is empty/off.
- `hook-session-start-post-preinv`: Exercises `session-start` (`injectSteps`), `post-tool-use` (`{}`, read-cache invalidation, positive-pass verification gating requiring line-1 `Checks:` receipt/blocks for `run_checks` and `Verify [...]` banner for `apply_edits`), and `pre-invocation` (`{}`, idle-wakeup guard, context-watermark UI alerts, or sealed `[agy-dart post-compact anchor]` when `PostCompactAutoInject && isTurn0` recovering `userInput` / redlines via `handoff.RecoverSession`).
- `hook-stop-zero-sqlite`: Evaluates `stop` payloads with no existing DB and emits exact `{"decision":"allow"}` with no `reason` field, no DB created, and 0-byte `stderr`. With a DB and an empty or default direct conversation ID, the fast path also allows without opening the store. Other sessions can evaluate context watermarks and optional memory auto-distill.
- `hook-fail-open`: Malformed stdin JSON to `pre-tool-use` exits `0` with `{}` and `0`-byte `stderr`.
- `cli-filter-generic`: Runs `agy-dart cli-filter --rule generic --b64 <base64url>` and returns bounded child output (`<= 8800` B, FTS indexing, verification rules for `test-runner`/`playwright`/`build-lint`/`docker-build`) with child exit code preserved (`drive-verify.go` exercises exit-0 `echo` only).

## How to get to it (user POV)

- Pipe a JSON hook payload into `agy-dart hook <session-start|pre-tool-use|post-tool-use|pre-invocation|stop>` or invoke `agy-dart cli-filter --rule <rule> --b64 <base64url>` with `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` set inside `TMP_DIR`.
- Run `go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <dir>` to run all hook and `cli-filter` cases automatically.

## Driving it with Go CLI stdio

Preconditions:

- `<TMP_DIR>/agy-dart(.exe)` is compiled from `./cmd/agy-dart` with `CGO_ENABLED=0`.
- `TMP_DIR` exists with `home/`, `fixture/AGENTS.md`, `fixture/big.log` (>32 KB), and `fixture/med.txt` + `fixture/med2.txt`.
- `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` point inside `TMP_DIR`, with `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, and `PORT` stripped, and `SensitiveFileGuard` unset/`off`.

- **Compound, nested, braced, var, comma, and backtick shell dump deny.** Run `agy-dart hook pre-tool-use` with `run_command` `CommandLine` payloads covering `echo hi && cat big.log`, `bash -c "cat big.log"`, `{ cat big.log; }`, `cat $f`, `Get-Content med.txt,med2.txt`, and ``cat my` file.txt``. Observable result: exit code `0`, `stderr` is `0` bytes, stdout parses as JSON with `decision === "deny"`.
- **Paged allow.** Run `agy-dart hook pre-tool-use` with `run_command` `CommandLine: "echo hi && cat big.log | head -n 50"`. Observable result: exit code `0`, `stderr` is `0` bytes, stdout parses as JSON with `decision === "allow"`.
- **`AGENTS.md` 0-SQLite allow.** Run `agy-dart hook pre-tool-use` with `read_file` on `<TMP_DIR>/fixture/AGENTS.md` against a fresh `AGY_DART_DB_PATH`. Observable result: exit code `0`, `stderr` is `0` bytes, `decision === "allow"`, and `AGY_DART_DB_PATH` is not created.
- **Session-start, post-tool-use, pre-invocation, and fail-open.** Pipe valid payloads to `session-start` (`injectSteps` present), `post-tool-use` (`{}`), `pre-invocation` (`{}`), and malformed `{bad-json` to `pre-tool-use` (`{}`). Observable result: exit code `0`, `stderr` is `0` bytes (`drive-verify.go` asserts exit `0`, valid JSON, and `0` B stderr without pinning `injectSteps` or `{}` keys; run `CGO_ENABLED=0 go test -v -run "TestReview5PostToolUse|TestPreInvocation_WhitespacePlaceholderAndTokenDropAnchor" ./internal/hooks` for positive-pass gating and `userInput` anchor recovery).
- **Stop 0-SQLite allow.** Run `agy-dart hook stop` with `{"conversationId":"verify-stop","terminationReason":"COMPLETED"}` against a fresh `AGY_DART_DB_PATH`. Observable result: exit code `0`, `stderr` is `0` bytes, stdout equals `{"decision":"allow"}` with no `reason` property, and `AGY_DART_DB_PATH` is not created.
- **CLI filter.** Run `agy-dart cli-filter --rule generic --b64 <base64url("echo cli-filter-verify-ok")>`. Observable result: exit code `0`, stdout contains `cli-filter-verify-ok`, `<= 8800` B.
- **Evidence.** Save inputs, outputs, `stderrByteLength: 0`, and `exitCode: 0` for all hook and `cli-filter` cases to `<evidence-dir>/<prefix>--lifecycle-hooks.json`.

## Gotchas

- The stop hook consumes lease and keepalive state. Exercise `resetTtlKeepalive` through the [dashboard](./sidecar-dashboard-ui.md) watchdog API. That action is separate from the five hook events.

- Never omit `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, or `AGY_DART_CONFIG_PATH` when invoking hooks or `cli-filter` manually, or `agy-dart` may read/write `~/.agy-dart/`.
- There is no `pre-compact` hook subcommand; compaction detection and `[agy-dart post-compact anchor]` injection live inside `agy-dart hook pre-invocation`.
- The `AGENTS.md` / `SKILL.md` / skills / attachments `0-SQLite` fast allow only runs when `SensitiveFileGuard` is empty or `"off"`. `pre-tool-use` also enforces duplicate-read blocking, changed-file unified-diff denial, tiered read-size guard/outline/head-overwrite, daemon auto-promotion, CLI rewrite into `agy-dart cli-filter`, and `ClaudeCode` dialect translation.
- `hook` subcommands intentionally silence `stderr` and fail open (`{}` or `{"decision":"allow"}`) on malformed input.
