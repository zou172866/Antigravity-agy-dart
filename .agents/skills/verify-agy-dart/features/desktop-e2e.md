# Cross-Platform Desktop E2E

Maintainers on Windows, macOS, or Linux (single-monitor, multi-monitor, or headless SSH/CI) can run `scripts/desktope2e` to verify the real installed `agy-dart` command manifests and the visible desktop dashboard UI using `playwright-cli` (Tier 1) or the built-in zero-dependency pure-Go visible Chromium/Edge CDP driver (Tier 2), with zero references to external host tools or machine-specific paths.

## Sub-features

- `desktop-env-probe`: Detects OS, architecture, interactive display/desktop session (Session 0 on Windows, `DISPLAY`/`WAYLAND_DISPLAY` on Linux, WindowServer GUI session on macOS), all connected monitors, system Chrome/Edge, `playwright-cli`, and `cua-driver`.
- `desktop-install-lifecycle`: Runs `agy-dart install --target agy --json` in a fake `HOME`, executes the real commands declared inside generated `mcp_config.json`, `hooks.json`, and `sidecars/dashboard/sidecar.json` (0-byte stderr on MCP/hooks), probes optional prebuilt `agy-dart-hook.exe hook pre-tool-use` (else `verified-unreachable`), verifies `doctor --target agy --json` (`ok: true`; emits optional `coexistenceWarnings` in JSON and `Coexistence warnings (N):` in terminal output when overlapping plugins exist), and verifies `uninstall --target agy --json` leaves zero plugin files.
- `desktop-visible-browser`. Launches a visible browser, captures ARIA and PNG evidence, clicks the language and CLI-filter controls, checks `sakura` and `mocha`, waits for a visible handoff drawer with nonempty preview, clicks close, and requires FTS5 result rows. Inspect console and request errors. The visible browser checks neither individual handoff response fields nor Net ROI calculations (`scripts/desktope2e/browser_driver.go:370–395,528–578`).
- `desktop-png-quality-and-sheet`: Inspects every captured PNG in pure Go (`mean_luma`, `std_luma`, `p95_grad`, `p99_grad`, `blank`, `blurry`) and renders a labeled 2-column contact sheet PNG (`<prefix>--contact-sheet.png`).
- `desktop-visual-proof-tools`: Standalone utility flags (`--inspect-png`, `--compare-png`/`--compare-spec`, `--roi-crop`/`--roi-spec`, `--grid-spec`, `--backdrop-capture`) that run without `--evidence-dir` or the full E2E suite, output structured JSON, and render 2x HiDPI dark-studio HTML sheets with automatic pure-Go `image/draw` fallback (`--no-browser`).

## How to get to it (user POV)

- Run `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <absolute-evidence-dir>` from the `agy-dart` repository root with default `auto` driver selection.
- Force Tier 1 (`playwright-cli` + `cua-driver`) with `--browser-driver playwright-cli --desktop-driver cua` (optionally passing `--playwright-cli <path>` and `--cua-driver <path>`).
- Force Tier 2 (zero-dependency built-in fallback) with `--browser-driver builtin --desktop-driver builtin`.
- Target a specific monitor or origin with `--monitor auto|primary|secondary` or `--window-pos <x,y>`, and skip sensitive desktop steps with `--no-foreground` / `--no-clipboard`.

## Driving it with `playwright-cli` and Go `desktope2e`

Preconditions:

- Go toolchain (`CGO_ENABLED=0`) and a clean temporary directory `TMP_DIR` outside the repository.
- `--evidence-dir` points to an absolute directory outside git tracking.
- System Chrome/Edge/Chromium is installed for visible browser verification (otherwise browser steps report `verified-unreachable`).
- Inherited `ANTIGRAVITY_*`, `AGY_DART_*`, `AGY_FAST_*`, `SIDECAR_*`, `CONVERSATION_ID`, and `PORT` environment variables are stripped.

- **Environment & capability probe.** Run `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <dir> --prefix desktop-e2e`. Observable result: `<prefix>--desktop-e2e.json` records `env.os`, `env.arch`, `env.interactive_display`, `env.monitors`, `env.selected_monitor`, `drivers.browser_driver_used`, and `drivers.desktop_driver_used`.
- **Isolated install command verification.** `install_flow.go` executes `agy-dart install --target agy --json`, runs `mcp fast` and `mcp context` (`initialize` + `tools/list`), invokes `SessionStart`, `PreToolUse`, `PreInvocation`, and `Stop` hook commands declared in `hooks.json`, boots `sidecar` declared in `sidecar.json`, runs `doctor --target agy --json`, and executes `uninstall --target agy --json`. Observable result: the two MCP servers, four listed hooks and sidecar pass with 0-byte stderr, `doctor_ok: true`, and `uninstall_clean: true`.
- **Tier 1 visible browser (`playwright-cli`).** Uses isolated session `-s=agy-<prefix>`, `open <url> --headed --browser=<msedge|chrome> --config=<tmp>/pwcli.config.json --profile=<tmp>/pwcli-profile`, `snapshot --filename=...`, `screenshot --filename=...`, `eval` on `#lang-zh-btn`/`#lang-en-btn`, `#appearance-menu-btn` + `#appearance-palette-sakura` + `#appearance-theme-mocha`, `#toggle-cli-filter-btn`, `#kv-handoff-btn`/`#kv-handoff-close-btn`, `#search-input` + `#search-submit-btn`, `console error --all --raw`, `requests --raw`, and `close`. Observable result: 0 console errors, 0 failed/4xx+ requests, `.result-item` hits visible, and saved ARIA/PNG evidence.
- **Tier 2 visible browser (`builtin-cdp`).** Launches Chrome/Edge visibly with `--user-data-dir=<tmp>/browser-profile-visible`, `--window-position=<x>,<y>`, `--window-size=1280,800`, and `--remote-debugging-port=0`, collecting ARIA snapshots, telemetry and viewport screenshots over CDP. Check `cdp_cli_filter_toggle` for a `data-enabled` flip and restoration. Playwright clicks twice without checking the attribute. Both paths click the language control without asserting translated text.
- **Image quality & contact sheet.** Pure-Go `quality.go` inspects every screenshot (`blank: false`, `blurry: false`) and generates `<prefix>--contact-sheet.png`. Observable result: `"ok": true` in `<prefix>--desktop-e2e.json` and all evidence files survive temp dir cleanup.
- **Standalone visual proof utilities.** Pass exactly one of `--inspect-png <paths>`, `--compare-png <before,after>` / `--compare-spec <spec.json>`, `--roi-crop <src:x,y,w,h>` / `--roi-spec <spec.json>`, `--grid-spec <spec.json>`, or `--backdrop-capture --pid <pid>|--window-class <class>` (with `--out <png>` where required; optional `--no-browser`, `--width`, `--scale`, `--cols`, `--title`, `--pad`, `--bg`, `--min-std`, `--min-p99`). Observable result: indented JSON on stdout (`ok`, `renderer`, `width`, `height`, `scale`, `pairs`/`crops`/`results`) and exit `0` on pass or non-zero on failure; see [DESKTOP-PLAYBOOK.md](../DESKTOP-PLAYBOOK.md) for usage examples.
- **Optional native smoke.** Pass `--hook-fast-bin <path>` or place the prebuilt executable in `native/hook-fast-win/`. The driver pipes `{"tool_name":"read_file","tool_input":{"Path":"AGENTS.md"}}` to `agy-dart-hook.exe hook pre-tool-use` and checks exit 0 and empty stderr (`scripts/desktope2e/install_flow.go:144–155`). Check overflow and DB fallback separately.
- **Additional dashboard checks.** Run `go run ./.agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <dir>` and inspect `handoff_isolation` for all three confirmed markers, zero unconfirmed conversation leaks and the app workspace. For manual quota, follow the separate fixture in [Sidecar Dashboard UI](./sidecar-dashboard-ui.md) and compare background requests with an explicit `refresh:true` click. Neither scenario follows from a populated drawer.

## Gotchas

- Maintainers without `playwright-cli` or `cua-driver` installed are recommended to install them for full Tier 1 fidelity — `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm install -g @playwright/cli` (reuses system Chrome/Edge on Windows/macOS/Linux) and `cua-driver` (`https://github.com/trycua/cua`, run on-demand only without autostart). When missing (and not forced to `builtin`), `desktope2e` automatically falls back to Tier 2 and records actionable entries in `report.recommendations` plus concise stderr notes.
- Never install global npm packages or download Playwright browsers automatically during verification runs; pass `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1` with system Edge/Chrome (`--browser=msedge` or `chrome`).
- On Windows `.cmd` wrappers, `pwInvoke` prefers running the underlying `@playwright/cli` JS entrypoint via `node` directly so JavaScript `eval` quotes are not mangled by `cmd.exe`.
- Headless Linux SSH sessions without `DISPLAY`/`WAYLAND_DISPLAY` and Windows Session 0 cannot render visible windows; the driver records `verified-unreachable` with the exact precondition instead of faking a pass.
- Do not assume `native/hook-fast-win/agy-dart-hook.exe` exists in a clean checkout; when absent (and `--hook-fast-bin` is unset), that sub-step reports `verified-unreachable`.
