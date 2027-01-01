#!/usr/bin/env python3
"""Minimal local verification gate for agy-dart v3 clean rewrite."""

import argparse
import hashlib
import json
import os
import pathlib
import platform
import subprocess
import sys
import tempfile

BASE_SHA_DEFAULT = "0f435f985fb44aca834fb37ff2644b25504fb5c1"

PROTECTED_PREFIXES = (
    "conformance/",
    "internal/archtest/",
)
PROTECTED_EXACT = {
    "go.mod",
    "go.sum",
    "THIRD_PARTY_NOTICES.md",
    "scripts/v3-check.py",
}


def is_protected(rel_path: str) -> bool:
    p = rel_path.replace("\\", "/").lstrip("./")
    if p in PROTECTED_EXACT:
        return True
    return any(p.startswith(pref) for pref in PROTECTED_PREFIXES)


def run_capture(cmd, cwd, env=None):
    return subprocess.run(
        cmd,
        cwd=str(cwd),
        env=env,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )


def collect_touched_paths(repo: pathlib.Path, base_sha: str) -> list[str]:
    anc = run_capture(["git", "merge-base", "--is-ancestor", base_sha, "HEAD"], repo)
    if anc.returncode != 0:
        raise RuntimeError(f"base SHA {base_sha} is not an ancestor of HEAD")

    touched: set[str] = set()
    diff = run_capture(["git", "diff", "--name-only", f"{base_sha}...HEAD"], repo)
    if diff.returncode != 0:
        raise RuntimeError(f"git diff failed: {diff.stderr}")
    for line in diff.stdout.splitlines():
        if line.strip():
            touched.add(line.strip())

    # Full working-tree status: staged, unstaged, untracked, and both sides of renames.
    st = run_capture(["git", "status", "--porcelain=v1", "-uall"], repo)
    if st.returncode != 0:
        raise RuntimeError(f"git status failed: {st.stderr}")
    for line in st.stdout.splitlines():
        if len(line) < 4:
            continue
        payload = line[3:].strip()
        if " -> " in payload:
            old_p, new_p = payload.split(" -> ", 1)
            touched.add(old_p.strip('"'))
            touched.add(new_p.strip('"'))
        else:
            touched.add(payload.strip('"'))
    return sorted(touched)


def sanitized_env(iso_home: pathlib.Path, bin_path: pathlib.Path, require_p0: bool) -> dict[str, str]:
    clean: dict[str, str] = {}
    for k, v in os.environ.items():
        u = k.upper()
        if u in {
            "HOME",
            "USERPROFILE",
            "HOMEDRIVE",
            "HOMEPATH",
            "PORT",
            "CONVERSATION_ID",
            "GEMINI_HOME",
        }:
            continue
        if u.startswith(("ANTIGRAVITY_", "AGY_DART_", "AGY_FAST_", "SIDECAR_")):
            continue
        clean[k] = v

    # Inject isolated paths and candidate binary AFTER stripping AGY_DART_* / GEMINI_HOME.
    clean["CGO_ENABLED"] = "0"
    clean["HOME"] = str(iso_home)
    clean["USERPROFILE"] = str(iso_home)
    clean["AGY_DART_DB_PATH"] = str(iso_home / "state.sqlite")
    clean["AGY_DART_CONFIG_PATH"] = str(iso_home / "config.json")
    clean["AGY_DART_BIN"] = str(bin_path.resolve())
    if require_p0:
        clean["AGY_DART_REQUIRE_P0"] = "1"
    return clean


def tail_lines(text: str, limit: int = 30) -> str:
    lines = text.strip().splitlines()
    if len(lines) <= limit:
        return "\n".join(lines)
    return "\n".join(lines[-limit:])


def main() -> int:
    ap = argparse.ArgumentParser(description="agy-dart v3 local check gate")
    ap.add_argument("--base", default=BASE_SHA_DEFAULT)
    ap.add_argument("--allow-protected", action="store_true", help="authorized milestone commit touching protected paths")
    ap.add_argument("--pkgs", nargs="*", default=["./internal/archtest"], help="extra Go test packages")
    ap.add_argument("--bin", default="", help="optional pre-built binary path (default: build ./cmd/agy-dart)")
    ap.add_argument("--require-p0", action="store_true", help="enforce M1+ P0 blackbox security assertions")
    ap.add_argument("--formal-coherence", action="store_true")
    ap.add_argument("--formal-compaction", action="store_true")
    ap.add_argument("--seeds", type=int, default=1)
    ap.add_argument("--log-file", default="")
    args = ap.parse_args()

    repo = pathlib.Path(__file__).resolve().parent.parent
    log_chunks: list[str] = []

    def fail(step: str, detail: str) -> int:
        log_chunks.append(f"=== FAIL: {step} ===\n{detail}\n")
        lp = pathlib.Path(args.log_file) if args.log_file else pathlib.Path(tempfile.gettempdir()) / "agy-dart-v3-check.log"
        lp.write_text("\n".join(log_chunks), encoding="utf-8")
        print(f"FAIL [{step}] (full log: {lp})")
        print(tail_lines(detail, 30))
        return 1

    # 1. Protected-path check (committed + staged + unstaged + untracked + renames).
    try:
        touched = collect_touched_paths(repo, args.base)
    except Exception as exc:
        return fail("git-check", str(exc))

    violations = [p for p in touched if is_protected(p)]
    if violations and not args.allow_protected:
        return fail("protected-paths", "forbidden edits to protected paths:\n" + "\n".join(violations))

    with tempfile.TemporaryDirectory(prefix="agy-dart-v3-check-") as td_str:
        td = pathlib.Path(td_str)
        iso_home = td / "home"
        iso_home.mkdir()

        # 2. Build candidate binary unless explicitly supplied.
        if args.bin:
            bin_path = pathlib.Path(args.bin).resolve()
        else:
            ext = ".exe" if platform.system().lower() == "windows" else ""
            bin_path = td / f"agy-dart{ext}"
            build_env = dict(os.environ, CGO_ENABLED="0")
            b = run_capture(["go", "build", "-o", str(bin_path), "./cmd/agy-dart"], repo, build_env)
            log_chunks.append(f"=== go build ===\n{b.stdout}\n{b.stderr}\n")
            if b.returncode != 0:
                return fail("go-build", b.stdout + "\n" + b.stderr)

        sha = hashlib.sha256(bin_path.read_bytes()).hexdigest()[:16]
        print(f"Candidate: {bin_path} (sha256={sha})")

        env = sanitized_env(iso_home, bin_path, args.require_p0)

        # 3. Unit / archtest suite.
        pkgs = list(dict.fromkeys(["./internal/archtest"] + list(args.pkgs)))
        t_res = run_capture(["go", "test", "-count=1"] + pkgs, repo, env)
        log_chunks.append(f"=== go test {' '.join(pkgs)} ===\n{t_res.stdout}\n{t_res.stderr}\n")
        if t_res.returncode != 0:
            return fail("go-test", t_res.stdout + "\n" + t_res.stderr)

        # 4. Black-box conformance suite on explicit candidate binary.
        c_res = run_capture(["go", "test", "-count=1", "-v", "./conformance"], repo, env)
        log_chunks.append(f"=== conformance ===\n{c_res.stdout}\n{c_res.stderr}\n")
        if c_res.returncode != 0:
            return fail("conformance", c_res.stdout + "\n" + c_res.stderr)

        # 5. Parse all 3 built-in JSON audits (never trust exit code 0 alone).
        audit_specs = [
            ("prefix-budget", ["audit", "prefix-budget", "--json"]),
            ("cache", ["audit", "cache", "--workspace", str(repo), "--no-live", "--json"]),
            ("harness", ["audit", "harness", "--workspace", str(repo), "--json"]),
        ]
        for name, a_args in audit_specs:
            r = run_capture([str(bin_path)] + a_args, repo, env)
            log_chunks.append(f"=== audit {name} ===\n{r.stdout}\n{r.stderr}\n")
            if r.returncode != 0 or r.stderr.strip():
                return fail(f"audit-{name}", f"rc={r.returncode} stderr={r.stderr}\n{r.stdout}")
            try:
                doc = json.loads(r.stdout)
            except Exception as exc:
                return fail(f"audit-{name}", f"invalid JSON: {exc}\n{r.stdout}")

            if name == "prefix-budget" and doc.get("withinBudget") is not True:
                return fail("audit-prefix-budget", f"withinBudget != true: {r.stdout}")
            if name == "cache" and doc.get("embeddedBundleOk") is not True:
                return fail("audit-cache", f"embeddedBundleOk != true: {r.stdout}")
            if name == "harness":
                if doc.get("ok") is not True:
                    return fail("audit-harness", f"ok != true: {r.stdout}")
                findings = doc.get("findings") or []
                high = [f for f in findings if str(f.get("severity", "")).lower() in {"high", "error", "critical"}]
                if high:
                    return fail("audit-harness", f"high-severity findings: {json.dumps(high, ensure_ascii=False)}")
                print(f"Audit harness: ok=True score={doc.get('score')} findings={len(findings)} high=0")

        # 6. Scoped formal checks (only when requested for affected scope or milestone).
        if args.formal_coherence:
            for seed in range(1, args.seeds + 1):
                r = run_capture(
                    ["go", "run", ".agents/skills/formal-index-coherence/scripts/check-coherence.go", "--seed", str(seed)],
                    repo,
                    env,
                )
                log_chunks.append(f"=== formal-coherence seed={seed} ===\n{r.stdout}\n{r.stderr}\n")
                if r.returncode != 0:
                    return fail(f"formal-coherence-seed-{seed}", r.stdout + "\n" + r.stderr)

        if args.formal_compaction:
            for seed in range(1, args.seeds + 1):
                r = run_capture(
                    [
                        "go",
                        "run",
                        ".agents/skills/formal-compaction-recovery/scripts/check-compaction.go",
                        "--bin",
                        str(bin_path),
                        "--seed",
                        str(seed),
                    ],
                    repo,
                    env,
                )
                log_chunks.append(f"=== formal-compaction seed={seed} ===\n{r.stdout}\n{r.stderr}\n")
                if r.returncode != 0:
                    return fail(f"formal-compaction-seed-{seed}", r.stdout + "\n" + r.stderr)

    print("PASS: all v3-check gates green")
    return 0


if __name__ == "__main__":
    sys.exit(main())
