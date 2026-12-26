package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/contexttools"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/mcp"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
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
		RulesMarkdown:       []byte("12345"),
		SkillMarkdown:       []byte("1234"),
		ContextInstructions: "use ctx",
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

func TestEstimateTokensTextCJKWeighting(t *testing.T) {
	if got := EstimateTokensText(""); got != 0 {
		t.Fatalf("empty string = %d, want 0", got)
	}
	// Pure ASCII: 8 chars -> q=8 -> (8+3)/4 = 2
	if got := EstimateTokensText("abcdefgh"); got != 2 {
		t.Fatalf("8 ASCII = %d, want 2", got)
	}
	// 4 CJK chars -> q=20 -> (20+3)/4 = 5
	if got := EstimateTokensText("中文测试"); got != 5 {
		t.Fatalf("4 CJK = %d, want 5", got)
	}
	// 1 emoji (>0xFFFF) -> q=6 -> (6+3)/4 = 2
	if got := EstimateTokensText("🚀"); got != 2 {
		t.Fatalf("1 astral emoji = %d, want 2", got)
	}
	// 2 other BMP (Cyrillic) -> q=8 -> (8+3)/4 = 2
	if got := EstimateTokensText("ЖД"); got != 2 {
		t.Fatalf("2 BMP non-CJK = %d, want 2", got)
	}
}

func writeTestSkill(t *testing.T, rootDir, skillDirName, content string, auxFiles map[string]string) string {
	t.Helper()
	dir := filepath.Join(rootDir, skillDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, body := range auxFiles {
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCacheAuditGlobalAgentsSkillsAndHostBuiltinBaseline(t *testing.T) {
	home := t.TempDir()
	geminiDir := filepath.Join(home, ".gemini")
	configDir := filepath.Join(geminiDir, "config")
	ws := filepath.Join(home, "workspace")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	// Global ~/.agents/skills
	writeTestSkill(
		t,
		filepath.Join(home, ".agents", "skills"),
		"agents-clean",
		"---\nname: agents-clean\ndescription: Concise global agents skill.\n---\n\n# Body\n",
		map[string]string{"references/guide.md": "# Guide\n"},
	)

	// Only antigravity-ide built-in skills first -> fallback to antigravity-ide
	ideBuiltin := filepath.Join(geminiDir, "antigravity-ide", "builtin", "skills")
	writeTestSkill(t, ideBuiltin, "ide-only", "---\nname: ide-only\ndescription: IDE built-in.\n---\n\n# IDE\n", nil)

	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
	}

	repIDE, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    configDir,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache(IDE): %v", err)
	}
	if len(repIDE.GlobalAgentsSkills) != 1 || repIDE.GlobalAgentsSkills[0].Scope != "global-agents" {
		t.Fatalf("expected 1 global-agents skill, got %+v", repIDE.GlobalAgentsSkills)
	}
	if repIDE.HostBaseline == nil || repIDE.HostBaseline.Surface != "antigravity-ide" || repIDE.HostBaseline.SkillCount != 1 {
		t.Fatalf("expected antigravity-ide fallback, got %+v", repIDE.HostBaseline)
	}
	if !repIDE.HostBaseline.ReadOnly || repIDE.HostBaseline.AffectsScore {
		t.Fatalf("host baseline must be readOnly=true, affectsScore=false: %+v", repIDE.HostBaseline)
	}

	// Add 18 skills under antigravity/builtin/skills -> prefers antigravity without double-counting IDE, tests 15-row cap + rollup
	desktopBuiltin := filepath.Join(geminiDir, "antigravity", "builtin", "skills")
	writeTestSkill(t, desktopBuiltin, "builtin-no-fm", "# No FM\n", nil)
	writeTestSkill(t, desktopBuiltin, "builtin-aux", "---\nname: builtin-aux\ndescription: With aux.\n---\n\n# Body\n", map[string]string{"references/app.md": "# Ref\n"})
	for i := 0; i < 16; i++ {
		name := "builtin-pack-" + string(rune('a'+i))
		writeTestSkill(t, desktopBuiltin, name, "---\nname: "+name+"\ndescription: "+strings.Repeat("Built-in description ", 6)+"\n---\n\n# Body\n", nil)
	}

	repFull, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    configDir,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache(full): %v", err)
	}
	if repFull.HostBaseline == nil || repFull.HostBaseline.Surface != "antigravity" || repFull.HostBaseline.SkillCount != 18 {
		t.Fatalf("expected antigravity with 18 skills (no IDE double count), got %+v", repFull.HostBaseline)
	}
	if repFull.HostBuiltinSkillTokens != repFull.HostBaseline.FrontmatterTokens || repFull.HostBuiltinSkillTokens <= 0 {
		t.Fatalf("unexpected HostBuiltinSkillTokens: %d vs %d", repFull.HostBuiltinSkillTokens, repFull.HostBaseline.FrontmatterTokens)
	}
	if repFull.EstimatedCombinedTurn0Tokens <= repFull.HostBuiltinSkillTokens {
		t.Fatalf("expected EstimatedCombinedTurn0Tokens > HostBuiltinSkillTokens (includes global-agents): %d vs %d",
			repFull.EstimatedCombinedTurn0Tokens, repFull.HostBuiltinSkillTokens)
	}

	md := formatCacheAuditMarkdown(repFull)
	for _, want := range []string{
		"Host Built-in Baseline (Read-Only · 0 Penalty)",
		"### 1.1 Host Built-in Baseline (Read-Only · 0 Penalty)",
		"<featured_plugins>",
		"+3 more",
		"HOST BASELINE",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("cache audit markdown missing %q:\n%s", want, md)
		}
	}

	// WorkspaceOnly skips host baseline and ~/.agents/skills
	repWSOnly, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir:  ws,
		ConfigDir:     configDir,
		WorkspaceOnly: true,
		NoLive:        true,
	})
	if err != nil {
		t.Fatalf("AuditCache(wsOnly): %v", err)
	}
	if len(repWSOnly.GlobalAgentsSkills) != 0 {
		t.Fatalf("workspace-only must skip ~/.agents/skills, got %+v", repWSOnly.GlobalAgentsSkills)
	}
	if repWSOnly.HostBaseline == nil || !repWSOnly.HostBaseline.Skipped || repWSOnly.HostBaseline.SkippedReason != "workspace_only" || repWSOnly.HostBaseline.SkillCount != 0 {
		t.Fatalf("workspace-only must skip host baseline, got %+v", repWSOnly.HostBaseline)
	}
	if strings.Contains(formatCacheAuditMarkdown(repWSOnly), "### 1.1 Host Built-in Baseline") {
		t.Fatal("workspace-only markdown must not emit Host Built-in Baseline section")
	}

	// Non-standard ConfigDir must not leak into host baseline or sibling .agents/skills
	customCfg := filepath.Join(home, "custom-cfg")
	if err := os.MkdirAll(customCfg, 0o755); err != nil {
		t.Fatal(err)
	}
	repCustom, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    customCfg,
		SkillsOnly:   true,
	})
	if err != nil {
		t.Fatalf("AuditCache(customCfg): %v", err)
	}
	if repCustom.HostBaseline == nil || repCustom.HostBaseline.SkillCount != 0 || len(repCustom.GlobalAgentsSkills) != 0 {
		t.Fatalf("non-standard configDir must stay isolated: hb=%+v ga=%+v", repCustom.HostBaseline, repCustom.GlobalAgentsSkills)
	}
}

func measureCompactToolsListWireBytes(t *testing.T, name string, tools []mcp.Tool) int {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	doneCh := make(chan int, 1)
	go func() {
		doneCh <- mcp.Serve(context.Background(), proc.Stdio{In: inR, Out: outW}, mcp.Options{
			Name:    name,
			Version: "test",
			Profile: mcp.Compact,
			Tools:   tools,
		})
		_ = outW.Close()
	}()
	defer func() {
		_ = inW.Close()
		_ = outR.Close()
		<-doneCh
	}()

	req := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}` + "\n"
	if _, err := inW.Write([]byte(req)); err != nil {
		t.Fatalf("write tools/list: %v", err)
	}
	var buf bytes.Buffer
	tmp := make([]byte, 4096)
	for {
		n, err := outR.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
			if bytes.Contains(buf.Bytes(), []byte("\n")) {
				break
			}
		}
		if err != nil {
			t.Fatalf("read tools/list: %v", err)
		}
	}
	line := bytes.TrimSpace(buf.Bytes())
	var resp struct {
		Result struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("unmarshal tools/list: %v\nraw: %s", err, string(line))
	}
	return len(bytes.TrimSpace(resp.Result.Tools))
}

func TestBuildPrefixBudgetRealToolsMatchesCompactWireAndStandingTax(t *testing.T) {
	fast := fasttools.Tools(fasttools.Deps{})
	ctxTools := contexttools.Tools(contexttools.Deps{Profile: mcp.Compact})

	rulesMD, err := fs.ReadFile(agydart.Bundle(), "rules/AGENTS.md")
	if err != nil {
		t.Fatalf("read rules/AGENTS.md: %v", err)
	}
	skillMD, err := fs.ReadFile(agydart.Bundle(), "skills/agy-dart/SKILL.md")
	if err != nil {
		t.Fatalf("read skills/agy-dart/SKILL.md: %v", err)
	}

	rep, err := BuildPrefixBudget(PrefixBudgetInput{
		FastTools:           fast,
		ContextTools:        ctxTools,
		RulesMarkdown:       rulesMD,
		SkillMarkdown:       skillMD,
		ContextInstructions: contexttools.CompactInstructions,
	})
	if err != nil {
		t.Fatalf("BuildPrefixBudget: %v", err)
	}

	if !rep.FastSorted || !rep.ContextSorted || !rep.CanonicalSorted {
		t.Fatalf("expected all tool lists sorted, got fast=%t ctx=%t canonical=%t",
			rep.FastSorted, rep.ContextSorted, rep.CanonicalSorted)
	}
	if !rep.WithinBudget {
		t.Fatalf("expected WithinBudget=true, got %d / %d tokens", rep.TotalTokens, rep.BudgetLimitTokens)
	}

	secByName := make(map[string]PrefixBudgetSection, len(rep.Sections))
	for _, s := range rep.Sections {
		secByName[s.Name] = s
	}

	fastWireBytes := measureCompactToolsListWireBytes(t, "agy-dart_fast", fast)
	ctxWireBytes := measureCompactToolsListWireBytes(t, "agy-dart_context", ctxTools)
	if secByName["fastTools"].Bytes != fastWireBytes {
		t.Fatalf("fastTools bytes = %d, want compact tools/list bytes = %d", secByName["fastTools"].Bytes, fastWireBytes)
	}
	if secByName["contextTools"].Bytes != ctxWireBytes {
		t.Fatalf("contextTools bytes = %d, want compact tools/list bytes = %d", secByName["contextTools"].Bytes, ctxWireBytes)
	}

	if secByName["skillFrontmatter"].Bytes <= 0 || secByName["skillFrontmatter"].Bytes >= secByName["skillMarkdown"].Bytes {
		t.Fatalf("expected 0 < skillFrontmatter (%d) < skillMarkdown (%d)",
			secByName["skillFrontmatter"].Bytes, secByName["skillMarkdown"].Bytes)
	}
	if rep.SkillBodyBytes != len(skillMD)-secByName["skillFrontmatter"].Bytes {
		t.Fatalf("unexpected SkillBodyBytes = %d, skillMarkdown = %d, skillFrontmatter = %d",
			rep.SkillBodyBytes, len(skillMD), secByName["skillFrontmatter"].Bytes)
	}

	cs := rep.ConfiguredStartup
	if cs == nil {
		t.Fatal("expected ConfiguredStartup to be populated")
	}
	if !(cs.FastEagerTokens > cs.LazyTokens && cs.LazyTokens > 0) {
		t.Fatalf("expected fastEagerTokens > lazyTokens > 0, got %+v", cs)
	}
	if cs.EagerTokens <= cs.FastEagerTokens {
		t.Fatalf("expected eagerTokens > fastEagerTokens, got %+v", cs)
	}
	if cs.LazySavingsTokens != cs.FastEagerTokens-cs.LazyTokens {
		t.Fatalf("expected lazySavingsTokens=%d, got %d", cs.FastEagerTokens-cs.LazyTokens, cs.LazySavingsTokens)
	}
	if store.DefaultStandingTaxTokens != cs.FastEagerTokens {
		t.Fatalf("store.DefaultStandingTaxTokens = %d, want configuredStartup.fastEagerTokens = %d",
			store.DefaultStandingTaxTokens, cs.FastEagerTokens)
	}
	if store.DefaultLazyStandingTaxTokens != cs.LazyTokens {
		t.Fatalf("store.DefaultLazyStandingTaxTokens = %d, want configuredStartup.lazyTokens = %d",
			store.DefaultLazyStandingTaxTokens, cs.LazyTokens)
	}
	if store.DefaultEagerStandingTaxTokens != cs.EagerTokens {
		t.Fatalf("store.DefaultEagerStandingTaxTokens = %d, want configuredStartup.eagerTokens = %d",
			store.DefaultEagerStandingTaxTokens, cs.EagerTokens)
	}
	if rep.TotalBytes != cs.EagerBytes || rep.TotalTokens != cs.EagerTokens {
		t.Fatalf("expected total (%d B / %d tok) to match eager (%d B / %d tok)",
			rep.TotalBytes, rep.TotalTokens, cs.EagerBytes, cs.EagerTokens)
	}

	md := formatPrefixBudgetMarkdown(rep)
	if !strings.Contains(md, "Configured Startup Standing Tax (fast-eager vs lazy vs eager)") {
		t.Fatalf("markdown missing standing tax section:\n%s", md)
	}
}
