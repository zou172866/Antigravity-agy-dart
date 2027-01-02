# Third-Party Notices & Open-Source Attributions

`agy-dart` is released under the MIT License as a pure-Go (`CGO_ENABLED=0`) single-binary plugin. All reused MIT upstream copyright notices and clear architectural-inspiration boundaries are documented below.

---

## 1. Directly Reused / Adapted MIT Components

### 1.1 INK-Q/agy-fast (MIT License)

- **Repository**: https://github.com/INK-Q/agy-fast
- **License**: MIT License
- Windows shell routing and console decoding, extended batch searches, and the HTML/Vue/Svelte tag-stack outliner were adapted from [upstream commit 841c396](https://github.com/INK-Q/agy-fast/commit/841c3962c75f284efae2108746f26d82387d1ff5).
- The search extensions include filename-only and count output, fuzzy path matching, file-type filters, multiline matching, and newest-first glob results.
- The v1.6 integration also drew on upstream's per-tool eager loading, on-demand workspace root discovery, read-only Git restrictions, shared 170-second check budget, flat line-range syntax, and redistribution of unused output space across a batch. The installer likewise preserves user-owned local rules. [Upstream changelog](https://github.com/INK-Q/agy-fast/blob/841c3962c75f284efae2108746f26d82387d1ff5/CHANGELOG.md)
- **What is reused / adapted**:
  - Pure-Go implementations (`internal/fasttools/`, `internal/hooks/session_start.go`, `internal/devtools/benchmark.go`) providing the 4 batched latency-acceleration tools (`batch_search`, `apply_edits`, `read_slices`, `run_checks`), workspace `SessionStart` snapshot generator, and offline transcript benchmark CLI (extended in `agy-dart` with KV-cache attribution metrics).
  - Tool-routing latency hygiene principles (inline schemas, `<= 8.8 KB` UTF-8 MCP inline budget, parallel ranged `read_file` after outlining, multimodal high-context TTFT isolation).

Three behaviors in `internal/fasttools/` also draw on `INK-Q/agy-fast`:

- `apply_edits` validates the verification command before writing any file in the batch. [Upstream validation](https://github.com/INK-Q/agy-fast/blob/841c3962c75f284efae2108746f26d82387d1ff5/src/tools/apply-edits.ts#L733)
- `batch_search` uses the match position to select the visible excerpt of a long line. [Upstream snippet selection](https://github.com/INK-Q/agy-fast/blob/841c3962c75f284efae2108746f26d82387d1ff5/src/tools/batch-search.ts#L1492)
- `run_checks` keeps the beginning and end of long failure logs when fitting them within the output budget. [Upstream log truncation](https://github.com/INK-Q/agy-fast/blob/841c3962c75f284efae2108746f26d82387d1ff5/src/tools/run-checks.ts#L403)

```text
MIT License

Copyright (c) 2026 agy-fast contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### 1.2 Domush/antigravity-plugin-context-mode (MIT License)

- **Repository**: https://github.com/Domush/antigravity-plugin-context-mode
- **License**: MIT License
- **What is reused / adapted**:
  - Local-first SQLite WAL + FTS5 (Porter BM25 + Trigram RRF) storage engine (`internal/store/`), sandboxed code executor (`internal/sandbox/`), MCP tools (`internal/contexttools/`, `internal/mcp/`), lifecycle `PreToolUse` protection logic (`internal/hooks/pre_tool_use.go`), and Aux Pane Sidecar dashboard (`internal/sidecar/`, `sidecars/dashboard/`).
  - Adapted in `agy-dart` with: isolated `~/.agy-dart/context.db`, 4-tier host-aligned read guard (45 KiB / 800-line default source 2-strike, 16 KB noise/minified, 128 KB `.patch`/`.diff`), `<= 8.8 KB` UTF-8 hard output cap, exemption for agent instruction files (`SKILL.md`/`AGENTS.md`/`GEMINI.md`/`CLAUDE.md`), heading-aware Markdown chunking, read-dedup tracking, TTL pruning + VACUUM, and live KV-cache telemetry.

```text
MIT License

Copyright (c) 2026 Phillip Webber

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

---

## 2. Clean-Room MIT Pattern References (Original `agy-dart` Code)

For design choices borrowed from `INK-Q/agy-fast`, see [the reuse and adaptation notes in §1.1](#11-ink-qagy-fast-mit-license).

The following MIT-licensed open-source projects served as design pattern references for clean-room implementations written specifically for `agy-dart`:

| Project | License | Design Pattern Referenced |
| :--- | :---: | :--- |
| **[mpecan/tokf](https://github.com/mpecan/tokf)** | MIT | Declarative CLI output filter rules (`internal/filters/`, `internal/clifilter/`) compacting git, test, build, lint, install, and docker outputs while preserving exit codes |
| **[uuie/agent-cache-optimizer](https://github.com/uuie/agent-cache-optimizer)** | MIT | Deterministic static-before-volatile prompt prefix ordering (`internal/hooks/session_start.go`) and Turn-0 tool schema stability (`internal/devtools/prefix_budget.go`, `internal/mcp/`) |
| **[rkolesnichenko/ccdrift](https://github.com/rkolesnichenko/ccdrift)** | MIT | Transcript-based Prompt Cache hit/bust attribution, wasted re-prefill token accounting, and idle TTL tracking (`internal/transcript/analyzer.go`, `internal/devtools/benchmark.go`, Sidecar KV-cache card) |
| **[ooples/token-optimizer-mcp](https://github.com/ooples/token-optimizer-mcp)** | MIT | Session-level unchanged file-read deduplication and edit-triggered cache invalidation (`internal/store/reads.go`, `internal/hooks/pre_tool_use.go`, `internal/hooks/post_tool_use.go`) |
| **[tobi/qmd](https://github.com/tobi/qmd)** | MIT | Heading-aware Markdown chunking with fenced code-block awareness and section breadcrumb titles (`internal/store/chunker.go`) |
| **[DeusData/codebase-memory-mcp](https://github.com/DeusData/codebase-memory-mcp)** & **[tirth8205/code-review-graph](https://github.com/tirth8205/code-review-graph)** | MIT | Lightweight workspace indexing and outline/hub detection (`internal/index/`, `internal/outline/`) |
| **[lennartschoch/opencode-cache-compact](https://github.com/lennartschoch/opencode-cache-compact)** | MIT | Clean-room design pattern for structured, byte-bounded compaction handoff briefs (`internal/handoff/`) |

---

## 3. Architectural Inspiration Only — Zero Source Code Included

`agy-dart` strictly contains **zero source code** from any non-MIT, copyleft, source-available, or non-commercial project. We acknowledge the following projects solely for high-level architectural concepts:

- **[mksglu/context-mode](https://github.com/mksglu/context-mode)** (Elastic License 2.0 / ELv2 — **no code included**): conceptual inspiration for "Thinking in Code" output sandboxing, hybrid Porter + Trigram RRF indexing, and exempting agent-owned skill/rule files.
- **[rtk-ai/rtk](https://github.com/rtk-ai/rtk)** (contains BUSL-1.1 components — **no code included**): high-level concept of transparent hook-level CLI command rewriting before tool execution, as well as clean-room conceptual inspiration for per-rule/per-day CLI filter savings telemetry & explicit recall-rate accounting (`internal/store/cli_stats.go`, `internal/devtools/cli_audit.go`, Sidecar `/api/cli-stats`), end-to-end CLI filter latency benchmarking (`internal/devtools/benchmark_cli.go`), structured failure diagnostic grouping (`internal/filters/diag_group.go`), and bounded read-only offline missed-command discovery auditing (`internal/devtools/cli_discover.go`, `audit cli --discover`) — all implemented from scratch in pure MIT Go with zero RTK source code included.
- **[Tarquinen/opencode-dynamic-context-pruning](https://github.com/Tarquinen/opencode-dynamic-context-pruning)** (AGPL-3.0 — **no code included**): high-level concept of preventing redundant duplicate file reads within an active session.
- **[the-cybersapien/claude-cache](https://github.com/the-cybersapien/claude-cache)** (Apache-2.0 — **no code included**): conceptual inspiration for KV-cache TTL preservation and structured session-handoff continuity (`internal/handoff/`).
- **[huiliyi37/Tianshu-harness](https://github.com/huiliyi37/Tianshu-harness)** (Apache-2.0 — **no code included**): clean-room conceptual inspiration for incremental caching, safety, convergence, and observability ideas: SHA-256 content dedup (`internal/store/fts.go`, `internal/contexttools/`), dual-signal LRU outline & bounded slice caches (`internal/fasttools/read_slices.go`), deterministic slimmed schemas & Turn-0 prefix-budget audit (`internal/stablejson/`, `internal/devtools/prefix_budget.go`), SSRF URL guard & secret redaction (`internal/security/`), Ghost eviction efficiency & per-feature ROI feedback (`internal/store/reads.go`, `internal/store/maintenance.go`, `internal/hooks/pre_tool_use.go`), model-aware SessionWarmth watermarks & doom-loop convergence watch (`internal/transcript/profiles.go`, `internal/transcript/analyzer.go`, `internal/hooks/pre_invocation.go`), and structured `ctx_resume` session checkpoints (`internal/store/checkpoints.go`, `internal/hooks/post_tool_use.go`, `internal/clifilter/`).
- **[chhl-ui/PRTS-Harness](https://github.com/chhl-ui/PRTS-Harness)** (Apache-2.0 — **no code included**): clean-room conceptual inspiration for line-aware constraint-list boundary & quoted-trigger masking in session-handoff extraction (`internal/handoff/`) and exhaustive zero-value numeric configuration contract testing (`internal/config/config_test.go`).

### Additional design references

- **daoif/tokless** informed five v1.7 features: compact function-signature outlines, an inline outline when a large unrestricted read is intercepted, coder and reviewer agents with scoped tools, short session IDs for token-usage comparisons, and one CLI with host-specific installation adapters. [Upstream project](https://github.com/daoif/tokless) · [Local integration commit](https://github.com/zou172866/Antigravity-agy-dart/commit/24551b9)
- **headroomlabs-ai/headroom** provided the SmartCrusher design reference for compacting structured tool output. The local JSON/JSONL implementation returns the schema, head and tail samples, and indexed error or anomaly records within a byte budget. [Upstream SmartCrusher](https://github.com/headroomlabs-ai/headroom/blob/main/headroom/transforms/smart_crusher.py) · [Local implementation](internal/filters/crusher.go)
- **antigravity-panel** is credited in the local storage code for the idea of periodically cleaning up cached data. In `agy-dart`, TTL pruning removes expired records and optionally runs SQLite `VACUUM`. [Local attribution and implementation](internal/store/maintenance.go)
- **ai-memory / maxLWS/agy-memory** (conceptual design inspiration — **zero source code included**): informed the clean-room, zero-LLM cross-window Markdown memory bank pattern (`MEMORY.md` index + `topics/*.md`, exclusive file lock + revision-number CAS optimistic concurrency control, and incremental FTS5 indexing via existing `ctx_search` in `internal/memorybank/`).
- **antigravity-telegram-suite** (conceptual design inspiration for one-way alerts only — **zero source code included**): informed the opt-in, metadata-only, one-way remote watchdog push alert pattern (`internal/notify/remote.go`, strictly HTTPS-only with zero inbound remote control, zero CDP, and zero private account DB access).

## 4. Original `agy-dart` Clean-Room Modules (MIT)

The following pure-Go modules were authored from scratch under the MIT License for `agy-dart`:
- `internal/config/` — unified `~/.agy-dart/config.json` + `AGY_DART_*` env-override configuration loader
- `internal/textdiff/` — bounded Myers line-level unified diff engine with linear fallback & UTF-8 safety
- `internal/filters/crusher.go` — reversible JSON/JSONL schema + anomaly compactor (SmartCrusher)
- `internal/handoff/` — cache-friendly compaction handoff brief generator
- `internal/devtools/audit.go` & `internal/devtools/prefix_budget.go` — Antigravity Prompt Cache environment auditor and Turn-0 prefix budget estimator
- `internal/archtest/` — architecture boundary, license, and web asset safety verification tests

---

## 5. Go Compile-Time / Statically Linked Modules

The `agy-dart` Go binary compiles and statically links the following 10 Go modules (MIT / MIT-0 / BSD-3-Clause, verified via `go list -deps ./cmd/agy-dart`; all external linked modules are license-checked by `internal/archtest/licenses_test.go`):

| Module | Version | License | Purpose |
| :--- | :--- | :---: | :--- |
| **[github.com/coregx/ahocorasick](https://github.com/coregx/ahocorasick)** | `v0.3.1` | MIT | Multi-pattern string matching (transitive dependency of `coregex`) |
| **[github.com/coregx/coregex](https://github.com/coregx/coregex)** | `v0.12.30` | MIT | Linear-time regex search engine |
| **[github.com/goccy/go-json](https://github.com/goccy/go-json)** | `v0.12.0` | MIT | Fast JSON encoder/decoder used in structured output compaction |
| **[github.com/goccy/go-yaml](https://github.com/goccy/go-yaml)** | `v1.19.2` | MIT | Pure-Go YAML 1.2 lexer/parser/AST used for DSH `cordis.patch.yml` verification |
| **[github.com/ncruces/go-sqlite3](https://github.com/ncruces/go-sqlite3)** | `v0.38.2` | MIT | Pure-Go (`CGO_ENABLED=0`) SQLite3 + FTS5 driver |
| **[github.com/ncruces/go-sqlite3-wasm/v6](https://github.com/ncruces/go-sqlite3-wasm/v6)** | `v6.7.35401` | MIT-0 | Embedded SQLite3 WebAssembly binary |
| **[github.com/ncruces/julianday](https://github.com/ncruces/julianday)** | `v1.0.0` | MIT | Julian day number conversion for SQLite |
| **[golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys)** | `v0.50.0` | BSD-3-Clause | Low-level OS system call wrappers |
| **[golang.org/x/text](https://pkg.go.dev/golang.org/x/text)** | `v0.45.0` | BSD-3-Clause | Pure-Go UTF-16 & GB18030 text decoders |
| **[mvdan.cc/sh/v3](https://github.com/mvdan/sh)** | `v3.15.0` | BSD-3-Clause | Pure-Go Bash/POSIX shell parser (`mvdan.cc/sh/v3/syntax`) used for shell security analysis |

### 5.1 mvdan.cc/sh/v3 (BSD-3-Clause License)

```text
Copyright (c) 2016, Daniel Martí. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of the copyright holder nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### 5.2 github.com/goccy/go-yaml (MIT License)

```text
MIT License

Copyright (c) 2019 Masaaki Goshima

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

---

## 6. Bundled Frontend Runtime Modules (MIT)

The embedded UI bundles compile and inline the following runtime dependency into static HTML/JS assets inside the `agy-dart` binary:

### 6.1 Preact (`preact`, MIT License)

- **Repository**: https://github.com/preactjs/preact
- **License**: MIT License
- **Purpose**: Lightweight 3 KB Virtual DOM UI runtime powering the embedded MCP App Diagnostics view (`context/ui/diagnostics.html`) and Sidecar Dashboard UI.

```text
The MIT License (MIT)

Copyright (c) 2015-present Jason Miller

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
