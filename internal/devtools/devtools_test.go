package devtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/mcp"
	"agy-dart/internal/memorybank"
)

func TestRunPrefixBudgetDeterministicAndJSON(t *testing.T) {
	fast := []mcp.Tool{
		{
			Name:        "alpha_tool",
			Description: "First fast tool",
			Schema: mcp.Schema{
				Compact: json.RawMessage(`{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"number"}}}`),
			},
		},
		{
			Name:        "beta_tool",
			Description: "Second fast tool",
			Schema: mcp.Schema{
				Compact: json.RawMessage(`{"type":"object","properties":{"x":{"type":"boolean"}}}`),
			},
		},
	}
	ctxTools := []mcp.Tool{
		{
			Name:        "ctx_search",
			Description: "Search index",
			Schema: mcp.Schema{
				Compact: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
			},
		},
	}

	in1 := PrefixBudgetInput{
		FastTools:           fast,
		ContextTools:        ctxTools,
		RulesMarkdown:       []byte("12345"), // 5 bytes -> ceil(5/4) = 2 tokens
		SkillMarkdown:       []byte("1234"),  // 4 bytes -> 1 token
		ContextInstructions: "use ctx",       // 7 bytes -> 2 tokens
		JSON:                true,
	}

	out1, err := RunPrefixBudget(in1)
	if err != nil {
		t.Fatalf("RunPrefixBudget(1): %v", err)
	}
	out2, err := RunPrefixBudget(in1)
	if err != nil {
		t.Fatalf("RunPrefixBudget(2): %v", err)
	}
	if out1 != out2 {
		t.Fatalf("expected deterministic output, got diff:\n%s\n---\n%s", out1, out2)
	}

	var rep PrefixBudgetReport
	if err := json.Unmarshal([]byte(out1), &rep); err != nil {
		t.Fatalf("unmarshal JSON output: %v", err)
	}
	if len(rep.FastFingerprint) != 64 || len(rep.ContextFingerprint) != 64 || len(rep.ToolsFingerprint) != 64 {
		t.Fatalf("expected 64-char sha256 hex fingerprints, got fast=%q ctx=%q all=%q",
			rep.FastFingerprint, rep.ContextFingerprint, rep.ToolsFingerprint)
	}
	if !rep.FastSorted || !rep.ContextSorted || !rep.CanonicalSorted {
		t.Fatalf("expected sorted tools, got fast=%t ctx=%t all=%t", rep.FastSorted, rep.ContextSorted, rep.CanonicalSorted)
	}
	if !rep.WithinBudget {
		t.Fatalf("expected WithinBudget=true, totalTokens=%d limit=%d", rep.TotalTokens, rep.BudgetLimitTokens)
	}

	secByName := make(map[string]PrefixBudgetSection, len(rep.Sections))
	for _, s := range rep.Sections {
		secByName[s.Name] = s
	}
	if secByName["rulesMarkdown"].Tokens != 2 || secByName["skillMarkdown"].Tokens != 1 || secByName["contextInstructions"].Tokens != 2 {
		t.Fatalf("unexpected token estimates: %+v", secByName)
	}

	// Unsorted tools must be flagged.
	unsortedIn := in1
	unsortedIn.FastTools = []mcp.Tool{fast[1], fast[0]}
	unsortedIn.JSON = false
	mdOut, err := RunPrefixBudget(unsortedIn)
	if err != nil {
		t.Fatalf("RunPrefixBudget(unsorted): %v", err)
	}
	if !strings.Contains(mdOut, "Canonical Sorted**: false") {
		t.Fatalf("expected Canonical Sorted: false in markdown output:\n%s", mdOut)
	}
}

func TestRunCacheAuditNoLive(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(ws, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "skills", "agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "rules", "AGENTS.md"), []byte("# rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "skills", "agy-dart", "SKILL.md"), []byte("# skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  ws,
		Vars: map[string]string{
			"AGY_DART_CONFIG_PATH": filepath.Join(tmp, "missing-config.json"),
		},
	}

	out, err := RunCacheAudit(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		NoLive:       true,
		JSON:         true,
	})
	if err != nil {
		t.Fatalf("RunCacheAudit: %v", err)
	}

	var rep CacheAuditReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal cache audit json: %v", err)
	}
	if !rep.NoLive || rep.Live != nil {
		t.Fatalf("expected NoLive=true and Live=nil, got %+v", rep)
	}
	if !rep.RulesStatus.Exists || !rep.SkillsStatus.Exists || rep.SkillsStatus.Files != 1 {
		t.Fatalf("unexpected workspace asset status: rules=%+v skills=%+v", rep.RulesStatus, rep.SkillsStatus)
	}
	if !rep.EmbeddedBundleOK {
		t.Fatal("expected EmbeddedBundleOK=true")
	}
}

func TestRunMemoryAuditAndConsolidate(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	memDir := filepath.Join(tmp, "mem")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	bank, err := memorybank.New(memDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bank.WriteIndex(nil, func(_ memorybank.FileState) (string, bool, error) {
		return "# Memory Index\n- [arch](topics/arch.md)\n", true, nil
	}); err != nil {
		t.Fatal(err)
	}
	dupBody := "<!-- entry:abcdef012345 slot:one -->\n## Entry One\nFirst\n\n<!-- entry:abcdef012345 slot:one -->\n## Entry One\nDuplicate\n"
	if _, err := bank.WriteTopic("arch", nil, func(_ memorybank.FileState) (string, bool, error) {
		return dupBody, true, nil
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  ws,
		Vars: map[string]string{
			"AGY_DART_MEMORY_DIR": memDir,
		},
	}

	out, err := RunMemoryAudit(context.Background(), env, MemoryAuditOptions{
		WorkspaceDir: ws,
		MemoryDir:    memDir,
		JSON:         true,
	})
	if err != nil {
		t.Fatalf("RunMemoryAudit: %v", err)
	}
	var rep MemoryAuditReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal memory audit: %v", err)
	}
	if !rep.Exists || !rep.IndexExists || !rep.NeedsConsolidation {
		t.Fatalf("expected existing index and NeedsConsolidation=true, got %+v", rep)
	}
	if len(rep.Topics) != 1 || rep.Topics[0].DuplicateEntries != 1 {
		t.Fatalf("expected 1 topic with 1 duplicate entry, got %+v", rep.Topics)
	}

	// Consolidate and verify duplicate removed.
	out2, err := RunMemoryAudit(context.Background(), env, MemoryAuditOptions{
		WorkspaceDir: ws,
		MemoryDir:    memDir,
		Consolidate:  true,
		JSON:         true,
	})
	if err != nil {
		t.Fatalf("RunMemoryAudit consolidate: %v", err)
	}
	var rep2 MemoryAuditReport
	if err := json.Unmarshal([]byte(out2), &rep2); err != nil {
		t.Fatalf("unmarshal consolidated audit: %v", err)
	}
	if rep2.Consolidation == nil || !rep2.Consolidation.Changed || rep2.Consolidation.RemovedCount != 1 {
		t.Fatalf("expected 1 duplicate removed, got %+v", rep2.Consolidation)
	}
	if rep2.Topics[0].DuplicateEntries != 0 {
		t.Fatalf("expected 0 duplicates after consolidate, got %+v", rep2.Topics[0])
	}
}

func TestRunBenchmarkWithFixtureAndEmpty(t *testing.T) {
	tmp := t.TempDir()
	emptyEnv := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	// Empty case: 0 transcripts, clean exit.
	emptyOut, err := RunBenchmark(context.Background(), emptyEnv, BenchmarkOptions{
		Local:  true,
		Recent: 5,
		JSON:   true,
	})
	if err != nil {
		t.Fatalf("RunBenchmark(empty): %v", err)
	}
	var emptyRep BenchmarkReport
	if err := json.Unmarshal([]byte(emptyOut), &emptyRep); err != nil {
		t.Fatalf("unmarshal empty benchmark: %v", err)
	}
	if emptyRep.SessionsScanned != 0 {
		t.Fatalf("expected 0 sessions scanned, got %d", emptyRep.SessionsScanned)
	}

	// Fixture transcript under brain root.
	convLogDir := filepath.Join(tmp, ".gemini", "antigravity", "brain", "conv-1", ".system_generated", "logs")
	if err := os.MkdirAll(convLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(convLogDir, "transcript.jsonl")
	fixtureLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"hello"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"model":"claude-sonnet-4-6","usage":{"input_tokens":1000,"cache_read_input_tokens":8000,"cache_creation_input_tokens":500,"output_tokens":200}}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"model":"claude-sonnet-4-6","usage":{"input_tokens":200,"cache_read_input_tokens":9000,"output_tokens":100}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(fixturePath, []byte(fixtureLines), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := RunBenchmark(context.Background(), emptyEnv, BenchmarkOptions{
		Local:  true,
		Recent: 5,
		JSON:   true,
	})
	if err != nil {
		t.Fatalf("RunBenchmark(fixture): %v", err)
	}
	var rep BenchmarkReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal fixture benchmark: %v", err)
	}
	if rep.SessionsScanned != 1 || rep.TotalTurnsWithUsage != 2 {
		t.Fatalf("expected 1 session and 2 turns, got %+v", rep)
	}
	if rep.TotalCachedTokens != 17000 || rep.TotalUncachedTokens != 1200 || rep.TotalCacheCreate != 500 {
		t.Fatalf("unexpected token totals: %+v", rep)
	}
	if rep.TotalWastedRefill != 1700 || rep.OverallWeightedHitPct <= 0 {
		t.Fatalf("unexpected wasted refill or hit rate: %+v", rep)
	}
}
