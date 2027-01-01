package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/contexttools"
	"agy-dart/internal/devtools"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/handoff"
	"agy-dart/internal/hooks"
	"agy-dart/internal/identity"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func findMCPTool(t *testing.T, tools []mcp.Tool, name string) mcp.Tool {
	t.Helper()
	for _, tl := range tools {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("missing MCP tool %q", name)
	return mcp.Tool{}
}

func writeJSONLRows(t *testing.T, dir, name string, rows []map[string]any) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range rows {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func runHookJSONCrossPkg(t *testing.T, ev hooks.Event, payload any, env config.MapEnv) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var out, errBuf bytes.Buffer
	code := hooks.Run(ev, proc.Stdio{In: bytes.NewReader(raw), Out: &out, Err: &errBuf}, env)
	if code != 0 {
		t.Fatalf("hook %v exit=%d stderr=%q", ev, code, errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("hook %v expected 0B stderr, got %q", ev, errBuf.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("hook %v expected 1 JSON line, got %q", ev, out.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		t.Fatalf("unmarshal hook %v output %q: %v", ev, lines[0], err)
	}
	return m
}

func TestUTF16ReadSlicesEncodingSuffixRecovery(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	text := "line one\nUTF16_RECOVERY_TOKEN\n"
	var u16 []byte
	u16 = append(u16, 0xFF, 0xFE)
	for _, r := range text {
		u16 = append(u16, byte(r), byte(r>>8))
	}
	if err := os.WriteFile(filepath.Join(ws, "utf16.txt"), u16, 0o644); err != nil {
		t.Fatal(err)
	}

	readSlicesTool := findMCPTool(t, fasttools.Tools(fasttools.Deps{}), "read_slices")
	rsArgs, _ := json.Marshal(map[string]any{"cwd": ws, "lineRanges": []string{"utf16.txt:1-2"}})
	rsRes := readSlicesTool.Call(context.Background(), mcp.Call{Args: rsArgs}).Fit(utf8cap.Budget(8800))
	if rsRes.IsError || !strings.Contains(rsRes.Text, "[encoding: utf-16le, read-only]") {
		t.Fatalf("unexpected fasttools read_slices output: isErr=%v text=%s", rsRes.IsError, rsRes.Text)
	}

	sid := identity.ConvID("conv-utf16-recover")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "c_u16", "name": "read_slices", "args": map[string]any{"lineRanges": []any{"utf16.txt:1-2"}}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "c_u16",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      rsRes.Text,
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 3,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeJSONLRows(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db1, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	d1 := contexttools.Deps{
		Store:                    func() (*store.DB, error) { return db1, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath), "ANTIGRAVITY_WORKSPACE_ROOT": ws}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	tools1 := contexttools.Tools(d1)
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	findMCPTool(t, tools1, "ctx_resume").Call(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"UTF16_RECOVERY_TOKEN"}})
	sPay := findMCPTool(t, tools1, "ctx_search").Call(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var sr struct {
		TotalMatches int `json:"totalMatches"`
		Hits         []struct {
			SourceID string `json:"sourceId"`
			Ord      int    `json:"ord"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
		t.Fatalf("unmarshal search: %v (%s)", err, sPay.Text)
	}
	if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
		t.Fatalf("expected 1 hit for UTF16_RECOVERY_TOKEN, got %s", sPay.Text)
	}
	_ = db1.Close()

	db2, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	d2 := contexttools.Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath), "ANTIGRAVITY_WORKSPACE_ROOT": ws}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": sr.Hits[0].SourceID, "ord": sr.Hits[0].Ord})
	expPay := findMCPTool(t, contexttools.Tools(d2), "ctx_search").Call(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var er struct {
		Found  bool `json:"found"`
		Chunks []struct {
			Body string `json:"body"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(expPay.Text), &er); err != nil {
		t.Fatalf("unmarshal expand: %v (%s)", err, expPay.Text)
	}
	if !er.Found || len(er.Chunks) == 0 || !strings.Contains(er.Chunks[0].Body, "UTF16_RECOVERY_TOKEN") {
		t.Fatalf("expected expanded UTF-16LE chunk, got %s", expPay.Text)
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

	in := devtools.PrefixBudgetInput{
		FastTools:           fast,
		ContextTools:        ctxTools,
		RulesMarkdown:       rulesMD,
		SkillMarkdown:       skillMD,
		ContextInstructions: contexttools.CompactInstructions,
	}
	rep, err := devtools.BuildPrefixBudget(in)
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

	secByName := make(map[string]devtools.PrefixBudgetSection, len(rep.Sections))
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

	md, err := devtools.RunPrefixBudget(in)
	if err != nil {
		t.Fatalf("RunPrefixBudget(markdown): %v", err)
	}
	if !strings.Contains(md, "Configured Startup Standing Tax (fast-eager vs lazy vs eager)") {
		t.Fatalf("markdown missing standing tax section:\n%s", md)
	}
}

func TestPreInvocationAndResumeUseReconciledNewPlanAndEmptyPlan(t *testing.T) {
	runCase := func(t *testing.T, convID string, liveLines, fullLines []string, taskMD string) (anchor string, resumeTasks []string, briefTasks []string) {
		t.Helper()
		ws := t.TempDir()
		brainRoot := filepath.Join(ws, "brain")
		convDir := filepath.Join(brainRoot, convID)
		logsDir := filepath.Join(convDir, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		txPrimary := filepath.Join(logsDir, "transcript.jsonl")
		if err := os.WriteFile(txPrimary, []byte(strings.Join(liveLines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if fullLines != nil {
			if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if taskMD != "" {
			if err := os.WriteFile(filepath.Join(convDir, "task.md"), []byte(taskMD), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		dbPath := filepath.Join(ws, "ctx.db")
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
				"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		m := runHookJSONCrossPkg(t, hooks.PreInvocation, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"transcriptPath": txPrimary,
			"invocationNum":  1,
		}, env)
		steps, _ := m["injectSteps"].([]any)
		if len(steps) != 1 {
			t.Fatalf("expected 1 injectStep, got %v", m)
		}
		anchor = steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		d := contexttools.Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: ws, CwdDir: ws},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brainRoot)},
			DisableDefaultBrainRoots: true,
		}
		resumeTool := findMCPTool(t, contexttools.Tools(d), "ctx_resume")
		argsJSON, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": convID})
		pay := resumeTool.Call(context.Background(), mcp.Call{
			Args: argsJSON,
			Meta: mcp.Meta{ConversationID: convID},
		}).Fit(utf8cap.Budget(8800))
		var rDoc struct {
			OpenTasks []string `json:"openTasks"`
		}
		if err := json.Unmarshal([]byte(pay.Text), &rDoc); err != nil {
			t.Fatalf("unmarshal ctx_resume: %v (%s)", err, pay.Text)
		}
		resumeTasks = rDoc.OpenTasks

		confirmed := true
		brief := handoff.BuildBrief(context.Background(), db.Q, handoff.BriefOptions{
			SessionID:             identity.SessionID(convID),
			Workspace:             ws,
			TranscriptPath:        pathutil.Abs(txPrimary),
			ConversationConfirmed: &confirmed,
			OpenTasks:             []string{"old-live"},
		})
		briefTasks = brief.OpenTasks
		return anchor, resumeTasks, briefTasks
	}

	t.Run("task_md_pickup_consistent_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-taskmd",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"continue"}`,
				`{"type":"CHECKPOINT","step_index":2,"compacted":true}`,
			},
			nil,
			"- [ ] PICK_UP_A\n",
		)
		if !strings.Contains(anchor, "PICK_UP_A") {
			t.Fatalf("pre-invocation missing PICK_UP_A:\n%s", anchor)
		}
		if !strings.Contains(strings.Join(resumeTasks, "\n"), "PICK_UP_A") {
			t.Fatalf("ctx_resume missing PICK_UP_A: %+v", resumeTasks)
		}
		if !strings.Contains(strings.Join(briefTasks, "\n"), "PICK_UP_A") {
			t.Fatalf("BuildBrief missing PICK_UP_A: %+v", briefTasks)
		}
	})

	t.Run("mirrored_update_steps_replacement_yields_new_plan_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-mirror-replace",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
			},
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"new-plan","status":"pending"}]}}]}`,
			},
			"",
		)
		if !strings.Contains(anchor, "new-plan") || strings.Contains(anchor, "old-live") {
			t.Fatalf("pre-invocation expected new-plan without old-live:\n%s", anchor)
		}
		if !strings.Contains(strings.Join(resumeTasks, "\n"), "new-plan") || strings.Contains(strings.Join(resumeTasks, "\n"), "old-live") {
			t.Fatalf("ctx_resume expected new-plan without old-live: %+v", resumeTasks)
		}
		if !strings.Contains(strings.Join(briefTasks, "\n"), "new-plan") || strings.Contains(strings.Join(briefTasks, "\n"), "old-live") {
			t.Fatalf("BuildBrief expected new-plan without old-live: %+v", briefTasks)
		}
	})

	t.Run("conflicting_plans_warn_without_listing_unverified_tasks", func(t *testing.T) {
		const checkpoint = `{"type":"CHECKPOINT","step_index":3,"compacted":true}`
		const proposed = `{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"first","status":"pending"}]}}]}`
		other := strings.Replace(proposed, "first", "second", 1)
		anchor, resume, brief := runCase(t, "conv-plan-conflict", []string{proposed, checkpoint}, []string{other, checkpoint}, "")
		if !strings.Contains(anchor, "Partial task list.") || strings.Contains(anchor, "- Open tasks:") || len(resume) != 0 || len(brief) != 0 {
			t.Fatalf("expected a warning without disputed tasks, got %q %v %v", anchor, resume, brief)
		}
	})

	t.Run("explicitly_completed_plan_stays_empty_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-empty-plan",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
			},
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"done"}]}}]}`,
			},
			"",
		)
		if strings.Contains(anchor, "Partial task list.") || strings.Contains(anchor, "- Open tasks:") || strings.Contains(anchor, "old-live") {
			t.Fatalf("pre-invocation resurrected completed plan:\n%s", anchor)
		}
		if len(resumeTasks) != 0 {
			t.Fatalf("ctx_resume resurrected completed plan: %+v", resumeTasks)
		}
		if len(briefTasks) != 0 {
			t.Fatalf("BuildBrief resurrected completed plan: %+v", briefTasks)
		}
	})
}

func TestUpstreamV1224FastMCPAndCtxResumeParity(t *testing.T) {
	fastFixture := func(t *testing.T) (string, func(toolName string, args map[string]any) store.VerificationSlot) {
		t.Helper()
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "db.sqlite")
		sid := identity.SessionID("fast-verification-isolation")
		callTool := func(toolName string, args map[string]any) store.VerificationSlot {
			db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()

			env := &config.MapEnv{
				Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
				HomeDir: ws,
				CwdDir:  ws,
			}
			cfg := config.NewProvider(env)
			tools := fasttools.Tools(fasttools.Deps{
				Config:    cfg,
				Pool:      index.NewPool(2, index.DefaultFullBudgetBytes),
				Workspace: workspace.NewResolver(cfg, nil),
				Store:     func() (*store.DB, error) { return db, nil },
				Cache:     fasttools.NewSearchCache(),
			})
			target := findMCPTool(t, tools, toolName)
			callArgs := map[string]any{"cwd": ws}
			for k, v := range args {
				callArgs[k] = v
			}
			rawArgs, _ := json.Marshal(callArgs)
			res := target.Call(context.Background(), mcp.Call{
				Args: rawArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			if res.IsError {
				t.Fatalf("%s returned error: %s", toolName, res.Text)
			}
			cp, err := db.Checkpoint(sid)
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil {
				t.Fatalf("expected non-nil LastTest after %s", toolName)
			}
			rawSlot, _ := json.Marshal(cp.LastTest)
			if strings.Contains(string(rawSlot), "package-private") {
				t.Fatalf("checkpoint leaked private directory name: %s", string(rawSlot))
			}
			return *cp.LastTest
		}
		return ws, callTool
	}

	t.Run("fast_mcp_alone_preserves_scoped_verification_keys_and_redacts_checkpoint_across_restarts", func(t *testing.T) {
		ws, callTool := fastFixture(t)
		const goTestCmd = "go test ."
		const testFile = "payments_test.go"
		packages := []string{"package-private-a", "package-private-b"}
		var commands []any
		for idx, dir := range packages {
			pkgDir := filepath.Join(ws, dir)
			if err := os.MkdirAll(pkgDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pkgDir, "go.mod"), []byte("module example.com/pkg\n\ngo 1.22\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			body := "package pkg\nimport \"testing\"\nfunc TestPay(t *testing.T) {\n\t// ok\n}\n"
			if idx == 0 {
				body = "package pkg\nimport \"testing\"\nfunc TestPay(t *testing.T) {\n\tt.Fatal(\"fail\")\n}\n"
			}
			if err := os.WriteFile(filepath.Join(pkgDir, testFile), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			commands = append(commands, map[string]any{"name": "same", "command": goTestCmd, "cwd": dir})
		}
		first := callTool("run_checks", map[string]any{"commands": commands})
		if first.UnresolvedCount != 1 || len(first.UnresolvedFailures) != 1 || first.UnresolvedFailures[0].Command != goTestCmd {
			t.Fatalf("expected 1 unresolved failure for %q, got %+v", goTestCmd, first)
		}
		partial := callTool("run_checks", map[string]any{"commands": []any{commands[1]}})
		if !partial.OK || partial.UnresolvedCount != 1 {
			t.Fatalf("expected partial pass with 1 unresolved failure, got %+v", partial)
		}
		fixed := callTool("apply_edits", map[string]any{
			"edits": []any{map[string]any{
				"path":  packages[0] + "/" + testFile,
				"hunks": []any{map[string]any{"target": `t.Fatal("fail")`, "replacement": "// ok"}},
			}},
			"verify": map[string]any{"cwd": packages[0], "command": goTestCmd},
		})
		if !fixed.OK || fixed.UnresolvedCount != 0 {
			t.Fatalf("expected fixed.OK=true and UnresolvedCount=0, got %+v", fixed)
		}
	})

	t.Run("real_fast_mcp_compact_and_full_receipts_preserve_separate_errors_through_restarts", func(t *testing.T) {
		ws, callTool := fastFixture(t)
		ext := ""
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
		buildProg := func(name, errMsg string, code int) string {
			src := filepath.Join(ws, name+".go")
			bin := filepath.Join(ws, name+ext)
			codeText := fmt.Sprintf("package main\nimport (\n\t\"fmt\"\n\t\"os\"\n)\nfunc main() {\n\tfmt.Fprintln(os.Stderr, %q)\n\tos.Exit(%d)\n}\n", errMsg, code)
			if err := os.WriteFile(src, []byte(codeText), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "build", "-o", bin, src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build %s failed: %v\n%s", name, err, string(out))
			}
			return "./" + name + ext
		}

		for _, outputMode := range []string{"compact", "full"} {
			cmdA := buildProg("chk_a", "Error: "+outputMode+"_a", 2)
			cmdB := buildProg("chk_b", "Error: "+outputMode+"_b", 3)
			cmds := []any{
				map[string]any{"name": "a", "command": cmdA},
				map[string]any{"name": "b", "command": cmdB},
			}
			failed := callTool("run_checks", map[string]any{"commands": cmds, "outputMode": outputMode})
			if len(failed.UnresolvedFailures) != 2 {
				t.Fatalf("%s expected 2 failures, got %+v", outputMode, failed.UnresolvedFailures)
			}
			f0, f1 := failed.UnresolvedFailures[0], failed.UnresolvedFailures[1]
			if f0.ExitCode == nil || *f0.ExitCode != 2 || f0.FailureExcerpt != "Error: "+outputMode+"_a" ||
				f1.ExitCode == nil || *f1.ExitCode != 3 || f1.FailureExcerpt != "Error: "+outputMode+"_b" {
				t.Fatalf("%s unexpected failure details: f0=%+v f1=%+v", outputMode, f0, f1)
			}

			okSrc := filepath.Join(ws, "chk_a.go")
			if err := os.WriteFile(okSrc, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("go", "build", "-o", filepath.Join(ws, "chk_a"+ext), okSrc).CombinedOutput(); err != nil {
				t.Fatalf("rebuild a failed: %v\n%s", err, string(out))
			}
			remaining := callTool("run_checks", map[string]any{"commands": cmds[:1], "outputMode": outputMode})
			if remaining.UnresolvedCount != 1 || len(remaining.UnresolvedFailures) != 1 {
				t.Fatalf("%s expected 1 remaining failure, got %+v", outputMode, remaining)
			}
			rem := remaining.UnresolvedFailures[0]
			if rem.FailureExcerpt != "Error: "+outputMode+"_b" || rem.ExitCode == nil || *rem.ExitCode != 3 {
				t.Fatalf("%s unexpected remaining failure: %+v", outputMode, rem)
			}
		}
	})

	t.Run("post_tool_use_to_ctx_resume_verification_checkpoint_parity", func(t *testing.T) {
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "state.sqlite")
		sid := "post-to-resume-parity"
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		runHookJSONCrossPkg(t, hooks.PostToolUse, map[string]any{
			"conversationId": sid,
			"cwd":            ws,
			"tool_name":      "mcp_agy-dart_fast_run_checks",
			"tool_input": map[string]any{
				"cwd": ws,
				"commands": []any{
					map[string]any{"name": "a", "command": "node --test a.js"},
					map[string]any{"name": "b", "command": "node --test b.js"},
				},
			},
			"tool_response": map[string]any{
				"output":  "Checks: 0/2 passed, 2 failed\n\n## [FAIL (exit 1)] a\n$ node --test a.js\nError: FAIL_A\n\n## [FAIL (exit 2)] b\n$ node --test b.js\nError: FAIL_B",
				"isError": false,
			},
		}, env)
		runHookJSONCrossPkg(t, hooks.PostToolUse, map[string]any{
			"conversationId": sid,
			"cwd":            ws,
			"tool_name":      "mcp_agy-dart_fast_run_checks",
			"tool_input": map[string]any{
				"cwd":      ws,
				"commands": []any{map[string]any{"name": "a", "command": "node --test a.js"}},
			},
			"tool_response": map[string]any{
				"output":  "Checks: 1/1 passed\n\n## [PASS] a\n$ node --test a.js\nok",
				"isError": false,
			},
		}, env)

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		d := contexttools.Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: ws, CwdDir: ws},
			DisableDefaultBrainRoots: true,
		}
		argsJSON, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": sid})
		pay := findMCPTool(t, contexttools.Tools(d), "ctx_resume").Call(context.Background(), mcp.Call{
			Args: argsJSON,
			Meta: mcp.Meta{ConversationID: sid},
		}).Fit(utf8cap.Budget(8800))
		var out struct {
			SessionCheckpoint store.SessionCheckpoint `json:"sessionCheckpoint"`
		}
		if err := json.Unmarshal([]byte(pay.Text), &out); err != nil {
			t.Fatalf("unmarshal ctx_resume: %v (%s)", err, pay.Text)
		}
		lt := out.SessionCheckpoint.LastTest
		if lt == nil || !lt.OK || lt.UnresolvedCount != 1 || len(lt.UnresolvedFailures) != 1 || lt.UnresolvedFailures[0].FailureExcerpt != "Error: FAIL_B" {
			t.Fatalf("unexpected ctx_resume checkpoint: %+v", lt)
		}
	})
}
