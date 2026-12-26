package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
)

func writeTempTranscript(t *testing.T, lines []string) pathutil.Abs {
	t.Helper()
	p := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := pathutil.Resolve("", p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestScanActiveSegmentRewindBranchPruning(t *testing.T) {
	ws := t.TempDir()
	tx := writeTempTranscript(t, []string{
		`{"type":"USER_INPUT","step_index":0,"content":"start"}`,
		// Branch A (later abandoned by rewind to step 1)
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"a1","name":"read_file","arguments":{"Path":"abandoned.go"}},{"id":"a2","name":"read_file","arguments":{"Path":".agents/skills/abandoned/SKILL.md"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"a1","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"a2","content":"ok"}`,
		// Rewind back to step_index 1 -> Branch B
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"b1","name":"edit_file","arguments":{"Path":"surviving.go"}},{"id":"b2","name":"read_file","arguments":{"Path":".agents/skills/surviving/SKILL.md"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"b1","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"b2","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":4,"created_at":"2026-01-01T00:05:00Z","content":"# Resuming from a compaction"}`,
	})

	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	if len(rep.ActiveSkills) != 1 || rep.ActiveSkills[0].Path != ".agents/skills/surviving/SKILL.md" {
		t.Fatalf("expected only surviving skill after rewind, got %+v", rep.ActiveSkills)
	}
	if len(rep.HotFiles) != 1 || rep.HotFiles[0].Path != "surviving.go" {
		t.Fatalf("expected only surviving.go after rewind, got %+v", rep.HotFiles)
	}
}

func TestScanActiveSegmentIsolationAndCrossSegmentMentionDecay(t *testing.T) {
	ws := t.TempDir()
	tx := writeTempTranscript(t, []string{
		// Segment 0 (before prevCP)
		`{"type":"USER_INPUT","step_index":0,"content":"Please keep docs/spec-anchor.md updated"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"s0","name":"edit_file","arguments":{"Path":"old_segment_only.go"}},{"id":"s0k","name":"read_file","arguments":{"Path":".agents/skills/old/SKILL.md"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"s0","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"s0k","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":4,"created_at":"2026-01-01T00:04:00Z","content":"# Resuming from a compaction cp1"}`,
		// Segment 1 (prevCP, latestCP]
		`{"type":"USER_INPUT","step_index":5,"content":"Now focus on internal/current_mention.go"}`,
		`{"type":"PLANNER_RESPONSE","step_index":6,"tool_calls":[{"id":"s1","name":"read_file","arguments":{"Path":"internal/curr_read.go","StartLine":10,"EndLine":80}}]}`,
		`{"type":"TOOL_RESULT","step_index":7,"tool_call_id":"s1","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":8,"created_at":"2026-01-01T00:08:00Z","content":"# Resuming from a compaction cp2"}`,
	})

	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	if !rep.HasCompaction || rep.PrevCompactionStep != 4 || rep.LatestCompactionStep != 8 {
		t.Fatalf("unexpected compaction bounds: %+v", rep)
	}
	if len(rep.ActiveSkills) != 0 {
		t.Fatalf("old segment skill must not leak past prevCP: %+v", rep.ActiveSkills)
	}

	byPath := make(map[string]HotFile)
	for _, hf := range rep.HotFiles {
		byPath[hf.Path] = hf
	}
	if _, leaked := byPath["old_segment_only.go"]; leaked {
		t.Fatalf("old segment tool edit must not leak into current segment: %+v", rep.HotFiles)
	}
	currMention, okCurr := byPath["internal/current_mention.go"]
	oldMention, okOld := byPath["docs/spec-anchor.md"]
	currRead, okRead := byPath["internal/curr_read.go"]
	if !okCurr || !okOld || !okRead {
		t.Fatalf("expected current mention, decayed old mention, and current read; got %+v", rep.HotFiles)
	}
	if currMention.Score <= oldMention.Score {
		t.Fatalf("current-segment mention (%.2f) should outscore decayed prior-segment mention (%.2f)", currMention.Score, oldMention.Score)
	}
	if currRead.LineRange() != "L10-L80" {
		t.Fatalf("expected range L10-L80, got %q", currRead.LineRange())
	}
}

func TestScanActiveSkillsClassificationAndNativeSkip(t *testing.T) {
	ws := t.TempDir()
	subCwd := filepath.Join(ws, "pkg", "sub")
	if err := os.MkdirAll(subCwd, 0o755); err != nil {
		t.Fatal(err)
	}

	var lines []string
	step := 0
	addRead := func(p string) {
		lines = append(lines, fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"tool_calls":[{"id":"r%d","name":"read_file","arguments":{"Path":%s}}]}`, step, step, mustJSON(p)))
		step++
		lines = append(lines, fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":%d,"tool_call_id":"r%d","content":"ok"}`, step, step-1))
		step++
	}
	// 10 heavily edited code files to prove ActiveSkills is NEVER crowded out.
	for i := 0; i < 10; i++ {
		p := fmt.Sprintf("pkg/sub/file_%02d.go", i)
		lines = append(lines, fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"tool_calls":[{"id":"e%d","name":"edit_file","arguments":{"Path":%s}}]}`, step, step, mustJSON(p)))
		step++
		lines = append(lines, fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":%d,"tool_call_id":"e%d","content":"ok"}`, step, step-1))
		step++
	}
	// Native injected files at root & cwd ancestor chain (must be skipped).
	addRead(filepath.Join(ws, "AGENTS.md"))
	addRead(filepath.Join(ws, "GEMINI.md"))
	addRead(filepath.Join(ws, "pkg", "AGENTS.md"))
	addRead(filepath.Join(subCwd, "AGENTS.md"))
	// Builtin skill (must be excluded).
	addRead("/opt/app/builtin/skills/guide/SKILL.md")
	addRead("/opt/app/builtin/plugins/foo/SKILL.md")
	// 5 valid active skills (top 4 by recency kept, most recent first).
	addRead(filepath.Join(ws, ".agents", "skills", "oldest", "SKILL.md"))
	addRead(filepath.Join(ws, ".agents", "harness", "antigravity.md"))
	addRead(filepath.Join(ws, ".agents", "skills", "oranpeel", "playbooks", "fix-bug.md"))
	addRead(filepath.Join(ws, ".claude", "skills", "custom", "SKILL.md"))
	addRead(filepath.Join(ws, ".agents", "skills", "newest", "SKILL.md"))
	lines = append(lines, fmt.Sprintf(`{"type":"CHECKPOINT","step_index":%d,"created_at":"2026-01-01T00:10:00Z","content":"# Resuming from a compaction"}`, step))

	tx := writeTempTranscript(t, lines)
	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: subCwd})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	if len(rep.ActiveSkills) != 4 {
		t.Fatalf("expected top 4 active skills, got %d: %+v", len(rep.ActiveSkills), rep.ActiveSkills)
	}
	wantOrder := []string{
		".agents/skills/newest/SKILL.md",
		".claude/skills/custom/SKILL.md",
		".agents/skills/oranpeel/playbooks/fix-bug.md",
		".agents/harness/antigravity.md",
	}
	for i, want := range wantOrder {
		if rep.ActiveSkills[i].Path != want {
			t.Fatalf("ActiveSkills[%d] = %q, want %q (all=%+v)", i, rep.ActiveSkills[i].Path, want, rep.ActiveSkills)
		}
	}
	for _, hf := range rep.HotFiles {
		base := strings.ToLower(filepath.Base(hf.Path))
		if base == "agents.md" || base == "gemini.md" || base == "skill.md" {
			t.Fatalf("unexpected native/skill file in HotFiles: %+v", hf)
		}
	}
}

func TestScanAntigravityEncodedArgsFailedStepsAndBrowserCheckpoint(t *testing.T) {
	ws := t.TempDir()
	// Real Antigravity transcript format: JSON-encoded string values inside args,
	// positional GENERIC steps without call_id, interleaved non-file calls,
	// ERROR status filtering, and # Browser Session Checkpoint ignored.
	goodPathJSON, _ := json.Marshal(filepath.Join(ws, "internal", "good.go"))
	badPathJSON, _ := json.Marshal(filepath.Join(ws, "internal", "failed.go"))
	slicesJSON, _ := json.Marshal(`["internal/sliced.go:25-90"]`)
	editsJSON, _ := json.Marshal(`[{"path":"internal/applied.go","hunks":[{"target":"a","replacement":"b"}]}]`)
	stepsJSON, _ := json.Marshal(`[{"status":"done","title":"Done task"},{"status":"in_progress","title":"Implement rehydration"},{"status":"pending","title":"Run TLC gates"}]`)
	wsJSON, _ := json.Marshal(ws)

	tx := writeTempTranscript(t, []string{
		`{"step_index":0,"type":"USER_INPUT","status":"DONE","content":"fix bug"}`,
		fmt.Sprintf(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"mcp_agy-dart_fast_batch_search","args":{"queries":"[]"}},{"name":"read_file","args":{"Path":%s}},{"name":"read_file","args":{"Path":%s}},{"name":"mcp_agy-dart_fast_read_slices","args":{"cwd":%s,"lineRanges":%s}},{"name":"mcp_agy-dart_fast_apply_edits","args":{"cwd":%s,"edits":%s}},{"name":"update_steps","args":{"steps":%s}}]}`,
			mustJSON(string(goodPathJSON)), mustJSON(string(badPathJSON)), mustJSON(string(wsJSON)), string(slicesJSON), mustJSON(string(wsJSON)), string(editsJSON), string(stepsJSON)),
		// 6 positional GENERIC steps matching the 6 tool_calls 1-to-1:
		`{"step_index":2,"type":"GENERIC","status":"DONE","content":"search ok"}`,
		`{"step_index":3,"type":"GENERIC","status":"DONE","content":"good file"}`,
		`{"step_index":4,"type":"GENERIC","status":"ERROR","content":"file not found"}`,
		`{"step_index":5,"type":"GENERIC","status":"DONE","content":"slice ok"}`,
		`{"step_index":6,"type":"GENERIC","status":"DONE","content":"edit ok"}`,
		`{"step_index":7,"type":"GENERIC","status":"DONE","content":"OK"}`,
		// Subagent Browser Session Checkpoint MUST be ignored as a compaction boundary!
		`{"step_index":8,"type":"CHECKPOINT","status":"DONE","content":"# Browser Session Checkpoint\nurl=http://localhost"}`,
		`{"step_index":9,"type":"CHECKPOINT","status":"DONE","created_at":"2026-01-01T00:10:00Z","content":"# Resuming from a compaction"}`,
	})

	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	if !rep.HasCompaction || rep.LatestCompactionStep != 9 || rep.PrevCompactionStep != 0 {
		t.Fatalf("browser session checkpoint must not count as prevCP: %+v", rep)
	}
	byPath := make(map[string]HotFile)
	for _, hf := range rep.HotFiles {
		byPath[hf.Path] = hf
	}
	if _, hasFailed := byPath["internal/failed.go"]; hasFailed {
		t.Fatalf("ERROR tool call must be excluded: %+v", rep.HotFiles)
	}
	if _, ok := byPath["internal/good.go"]; !ok {
		t.Fatalf("expected internal/good.go in HotFiles, got %+v", rep.HotFiles)
	}
	if sl, ok := byPath["internal/sliced.go"]; !ok || sl.LineRange() != "L25-L90" {
		t.Fatalf("expected internal/sliced.go:L25-L90, got %+v", byPath["internal/sliced.go"])
	}
	if ap, ok := byPath["internal/applied.go"]; !ok || ap.Role != "edited" {
		t.Fatalf("expected internal/applied.go [edited], got %+v", byPath["internal/applied.go"])
	}
	if len(rep.OpenTasks) != 2 || rep.OpenTasks[0] != "Implement rehydration" || rep.OpenTasks[1] != "Run TLC gates" {
		t.Fatalf("unexpected openTasks: %+v", rep.OpenTasks)
	}
}

func TestProbeHotFilesOnDiskStatusesWorktreePruningAndSensitivePrecision(t *testing.T) {
	ws := t.TempDir()
	outsideDir := t.TempDir()

	writeFile := func(p, body string) string {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	unchangedPath := writeFile(filepath.Join(ws, "internal", "unchanged.go"), "package a\nfunc A() {}\n")
	modifiedPath := writeFile(filepath.Join(ws, "internal", "modified.go"), "package b\nfunc B2() {}\n")
	agentEditedPath := writeFile(filepath.Join(ws, "internal", "agent_edited.go"), "package c\nfunc C2() {}\n")
	secretMgrPath := writeFile(filepath.Join(ws, "internal", "secret_manager.go"), "package sec\nfunc Load() {}\n")
	securityPath := writeFile(filepath.Join(ws, "internal", "security.go"), "package sec\nfunc Check() {}\n")
	outsidePath := writeFile(filepath.Join(outsideDir, "external.md"), "# external doc\n")
	deletedWorktreePath := filepath.Join(ws, ".agents", "worktrees", "gone", "stale.go")
	envPath := writeFile(filepath.Join(ws, ".env"), "API_KEY=do_not_expose\n")
	authJSONPath := writeFile(filepath.Join(ws, "auth.json"), `{"token":"nope"}`)
	secretJSONPath := writeFile(filepath.Join(ws, "prod_secret.json"), `{"k":"v"}`)

	sumUnchanged := sha256.Sum256([]byte("package a\nfunc A() {}\n"))
	sumOldMod := sha256.Sum256([]byte("package b\nfunc B1() {}\n"))
	sumOldAgentEdit := sha256.Sum256([]byte("package c\nfunc C1() {}\n"))
	snapHashes := map[string]string{
		canonicalPathKey(unchangedPath):   hex.EncodeToString(sumUnchanged[:]),
		canonicalPathKey(modifiedPath):    hex.EncodeToString(sumOldMod[:]),
		canonicalPathKey(agentEditedPath): hex.EncodeToString(sumOldAgentEdit[:]),
	}

	candidates := []HotFile{
		{Path: "internal/unchanged.go", AbsPath: unchangedPath, Role: "read"},
		{Path: "internal/modified.go", AbsPath: modifiedPath, Role: "read"},
		{Path: "internal/agent_edited.go", AbsPath: agentEditedPath, Role: "edited", EditCount: 1},
		{Path: "internal/secret_manager.go", AbsPath: secretMgrPath, Role: "read"},
		{Path: "internal/security.go", AbsPath: securityPath, Role: "read"},
		{Path: ".agents/worktrees/gone/stale.go", AbsPath: deletedWorktreePath, Role: "edited", EditCount: 1},
		{Path: ".env", AbsPath: envPath, Role: "read"},
		{Path: "auth.json", AbsPath: authJSONPath, Role: "read"},
		{Path: "prod_secret.json", AbsPath: secretJSONPath, Role: "read"},
	}
	probed := ProbeHotFilesOnDisk(candidates, ws, snapHashes)
	byPath := make(map[string]HotFile)
	for _, hf := range probed {
		byPath[hf.Path] = hf
	}
	if byPath["internal/unchanged.go"].DiskStatus != DiskStatusUnchanged {
		t.Fatalf("expected UNCHANGED, got %+v", byPath["internal/unchanged.go"])
	}
	if byPath["internal/modified.go"].DiskStatus != DiskStatusModifiedExternal {
		t.Fatalf("expected MODIFIED_EXTERNALLY, got %+v", byPath["internal/modified.go"])
	}
	if byPath["internal/agent_edited.go"].DiskStatus != DiskStatusOK {
		t.Fatalf("agent-edited file must be OK (not falsely MODIFIED_EXTERNALLY against pre-edit read hash), got %+v", byPath["internal/agent_edited.go"])
	}
	if byPath["internal/secret_manager.go"].DiskStatus != DiskStatusOK || byPath["internal/security.go"].DiskStatus != DiskStatusOK {
		t.Fatalf("source code files secret_manager.go / security.go must NOT be falsely blocked: %+v", probed)
	}
	for _, forbidden := range []string{".agents/worktrees/gone/stale.go", ".env", "auth.json", "prod_secret.json"} {
		if _, exists := byPath[forbidden]; exists {
			t.Fatalf("expected %s to be pruned/blocked, got %+v", forbidden, probed)
		}
	}

	// Verify OUTSIDE_WORKSPACE handling separately (within top 8).
	outProbed := ProbeHotFilesOnDisk([]HotFile{{Path: outsidePath, AbsPath: outsidePath, Role: "read"}}, ws, snapHashes)
	if len(outProbed) != 1 || outProbed[0].DiskStatus != DiskStatusOutsideWorkspace {
		t.Fatalf("expected OUTSIDE_WORKSPACE, got %+v", outProbed)
	}
}

func TestAlreadyLoadedAfterCPAndSafeInlineRehydration(t *testing.T) {
	ws := t.TempDir()
	reloadedFull := filepath.Join(ws, "reloaded.go")
	partialAfter := filepath.Join(ws, "partial.go")
	trickyXML := filepath.Join(ws, "tricky.go")
	artifact := filepath.Join(ws, "plan.md")
	outside := filepath.Join(t.TempDir(), "ext.go")

	_ = os.WriteFile(reloadedFull, []byte("package p\nvar A = 1\n"), 0o644)
	_ = os.WriteFile(partialAfter, []byte("package p\nvar B = 2\n"), 0o644)
	_ = os.WriteFile(trickyXML, []byte("package p\n// </rehydrated_file> break attempt\nvar C = 3\n"), 0o644)
	_ = os.WriteFile(artifact, []byte("# Plan\nStep 1\n"), 0o644)
	_ = os.WriteFile(outside, []byte("package ext\n"), 0o644)

	tx := writeTempTranscript(t, []string{
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"1","name":"edit_file","arguments":{"Path":%s}},{"id":"2","name":"edit_file","arguments":{"Path":%s}},{"id":"3","name":"edit_file","arguments":{"Path":%s}}]}`,
			mustJSON(reloadedFull), mustJSON(partialAfter), mustJSON(trickyXML)),
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"1","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"2","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":4,"tool_call_id":"3","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":5,"created_at":"2026-01-01T00:05:00Z","content":"# Resuming from a compaction"}`,
		// Post-CP: full read of reloaded.go (should suppress it) and ranged read of partial.go (must NOT suppress it).
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":6,"tool_calls":[{"id":"4","name":"read_file","arguments":{"Path":%s}},{"id":"5","name":"read_file","arguments":{"Path":%s,"StartLine":1,"EndLine":2}}]}`,
			mustJSON(reloadedFull), mustJSON(partialAfter)),
		`{"type":"TOOL_RESULT","step_index":7,"tool_call_id":"4","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":8,"tool_call_id":"5","content":"ok"}`,
	})

	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	byPath := make(map[string]HotFile)
	for _, hf := range rep.HotFiles {
		byPath[hf.Path] = hf
	}
	if _, dup := byPath["reloaded.go"]; dup {
		t.Fatalf("full read after CP must be skipped from HotFiles: %+v", rep.HotFiles)
	}
	if _, kept := byPath["partial.go"]; !kept {
		t.Fatalf("ranged read after CP must NOT be skipped from HotFiles: %+v", rep.HotFiles)
	}

	probed := ProbeHotFilesOnDisk(append(rep.HotFiles, HotFile{Path: outside, AbsPath: outside, Role: "read"}), ws, nil)
	inline := BuildInlineRehydration(probed, artifact, 1000)
	if !strings.Contains(inline, `path="`+filepath.ToSlash(artifact)+`"`) {
		t.Fatalf("expected active .md artifact in inline rehydration: %s", inline)
	}
	if strings.Contains(inline, "package ext") {
		t.Fatalf("outside-workspace file must NEVER be inlined: %s", inline)
	}
	if !strings.Contains(inline, "<rehydrated_file_1 ") || !strings.Contains(inline, "</rehydrated_file_1>") {
		t.Fatalf("expected collision-safe XML tag for tricky.go containing </rehydrated_file>: %s", inline)
	}
}

func TestScanCoalescesSlashCompactAndImmediateCheckpoint(t *testing.T) {
	ws := t.TempDir()
	tx := writeTempTranscript(t, []string{
		`{"type":"USER_INPUT","step_index":0,"content":"Implement feature X"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"1","name":"edit_file","arguments":{"Path":"internal/feature.go"}},{"id":"2","name":"read_file","arguments":{"Path":".agents/skills/oranpeel/SKILL.md"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"1","content":"ok"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"2","content":"ok"}`,
		// User runs /compact immediately followed by CHECKPOINT -> must coalesce into ONE compaction boundary!
		`{"type":"USER_INPUT","step_index":4,"content":"/compact"}`,
		`{"type":"SYSTEM_MESSAGE","step_index":5,"content":"compacting..."}`,
		`{"type":"CHECKPOINT","step_index":6,"created_at":"2026-01-01T00:06:00Z","content":"# Resuming from a compaction"}`,
	})
	rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
	if err != nil {
		t.Fatalf("ScanActiveSegment: %v", err)
	}
	if !rep.HasCompaction || rep.LatestCompactionStep != 6 || rep.PrevCompactionStep != 0 {
		t.Fatalf("expected coalesced single compaction at step 6, got %+v", rep)
	}
	if len(rep.ActiveSkills) != 1 || rep.ActiveSkills[0].Path != ".agents/skills/oranpeel/SKILL.md" {
		t.Fatalf("expected skill preserved across /compact+CHECKPOINT, got %+v", rep.ActiveSkills)
	}
	if len(rep.HotFiles) != 1 || rep.HotFiles[0].Path != "internal/feature.go" {
		t.Fatalf("expected edited file preserved across /compact+CHECKPOINT, got %+v", rep.HotFiles)
	}
}

func TestBuildInlineRehydrationRedactsWideStraddlingSecret(t *testing.T) {
	const (
		maxTokens          = 200
		perFileBudgetBytes = maxTokens * approxBytesPerToken
		truncSuffix        = "\n... [truncated]"
		oldReadMargin      = 256
	)
	run := func(t *testing.T, artifact string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(artifact), 0o755); err != nil {
			t.Fatal(err)
		}
		openTag := fmt.Sprintf("<%s path=%q status=%q>\n", "rehydrated_file", filepath.ToSlash(artifact), "artifact")
		closeTag := "\n</rehydrated_file>\n"
		overhead := len(openTag) + len(closeTag)
		bodyCap := perFileBudgetBytes - overhead
		visibleCap := bodyCap - len(truncSuffix)
		padLen := max(0, visibleCap-64)
		prefix := strings.Repeat("x", padLen) + " "

		header := "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9"
		minPayloadLen := max(4, (perFileBudgetBytes+oldReadMargin+16)-(len(prefix)+len(header)+1))
		payload := "eyJ" + strings.Repeat("a", max(0, minPayloadLen-3))
		if len(prefix)+len(header)+1+len(payload) <= perFileBudgetBytes+oldReadMargin {
			t.Fatalf("expected JWT third segment past %d bytes, got %d", perFileBudgetBytes+oldReadMargin, len(prefix)+len(header)+1+len(payload))
		}
		sig := strings.Repeat("b", 120)
		jwt := header + "." + payload + "." + sig
		content := prefix + jwt + "\ntrailing\n"
		if err := os.WriteFile(artifact, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		inline := BuildInlineRehydration(nil, artifact, maxTokens)
		if strings.Contains(inline, "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.") {
			t.Fatalf("JWT straddling perFileBudgetBytes+256 leaked:\n%s", inline)
		}
		if !strings.Contains(inline, "[REDACTED:JWT]") {
			t.Fatalf("expected [REDACTED:JWT] marker in inline rehydration:\n%s", inline)
		}
	}

	t.Run("default-path", func(t *testing.T) {
		run(t, filepath.Join(t.TempDir(), "plan.md"))
	})
	t.Run("macos-length-path", func(t *testing.T) {
		nested := filepath.Join(t.TempDir(), "var", "folders", "kl", "lhh6k5f533nfshpqxfwsbm7r0000gn", "T", "plan.md")
		run(t, nested)
	})
}
