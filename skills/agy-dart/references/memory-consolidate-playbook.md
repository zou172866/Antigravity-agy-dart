# agy-dart Memory Bank Consolidation Playbook

Read on demand when the user asks to consolidate/clean up project memory (`整理记忆` / `consolidate memory`) or when `agy-dart audit memory` reports `needsConsolidation: true`.

Run the commands from the workspace whose memory you want to inspect or update.

## Safety Invariants (Mandatory)

- **Never directly overwrite** `MEMORY.md` or `topics/*.md` with `write_file` / `edit_file` / shell redirects.
- **Always run consolidation through** `agy-dart audit memory --workspace . --consolidate` so exclusive locking (`.memory.lock`), forced secret redaction, byte-budget caps (`<= 32 KB` per topic), `MEMORY.md` index rebuild (`<= 200` lines, `<= 150` chars/line), and SQLite FTS5 sync all stay intact.

---

## 4-Step Consolidation Workflow

### Step 1: Run Zero-Token Health Audit

```bash
agy-dart audit memory --workspace . --json
```

Inspect the returned JSON:
- `topics`: note each topic's `rev`, `bytes`, `usagePct` (`>= 75%` requires trimming).
- `stalePaths`: backtick-wrapped workspace paths that no longer exist on disk.
- `relativeTimeHits`: notes containing relative time words (`下周`, `临时`, `next week`, `tomorrow`, etc.) without an explicit `YYYY-MM-DD` date.
- `duplicateCandidates`: same-topic entry pairs with Jaccard similarity `>= 0.55`.
- `datedCandidates`: entries in `sessions.md` / `decisions.md` older than 30 days with one-off milestone traits.

### Step 2: Read Flagged Topic Files & Draft Recommendations

Read only the flagged `topics/<slug>.md` files (using ranged `read_file`). Do **not** write rewritten scratch Markdown files that cannot be applied automatically; instead, prepare a concise recommendation list for the user using these **4 Consolidation Rules**:

1. **Separate Durable Knowledge from Ephemeral Tasks**
   - Keep enduring preferences, architectural invariants, verified gotchas, and recurring root causes.
   - Retire completed one-off tasks/milestones (or distill them into a single timeless lesson).
2. **Merge Duplicates & Prune Stale Paths**
   - Merge entries listed in `duplicateCandidates` into one crisp, canonical bullet block (preserving the latest valid `<!-- entry:... -->` fingerprint if helpful).
   - Remove or update every path listed in `stalePaths` after verifying the current repository layout.
3. **Anchor All Dates Explicitly**
   - Rewrite every relative time word (`明天`, `下周`, `本周`, `临时`, `next week`, `by Friday`, etc.) into an absolute `YYYY-MM-DD` date based on the entry's `createdDate`.
4. **Drop Derivable Fluff**
   - Delete facts already trivially discoverable from `package.json`, `git log`, directory trees, or source headers (e.g., boilerplate file lists without an invariant or pitfall).

### Step 3: Consolidate Safely via CLI

Run automated consolidation and index rebuild through the Go binary:

```bash
agy-dart audit memory --workspace . --consolidate --json
```

If manual topic edits (such as anchoring dates or rewriting stale paths) are still needed after consolidation, note them for the user rather than overwriting `MEMORY.md` or `topics/*.md` directly, because the pure-Go CLI does not expose a standalone `memory apply` per-topic CAS write subcommand yet.

### Step 4: Report Compact Outcome

Summarize in 2–4 bullets:
- Topics consolidated (and any topics retired)
- Bytes and entry count before vs. after
- Count of stale paths fixed/removed, relative dates anchored, and near-duplicates merged
