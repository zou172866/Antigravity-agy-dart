package hooks

import (
	"os"
	"path/filepath"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func watchdogHookFixture(t *testing.T) (*store.DB, config.MapEnv) {
	t.Helper()
	tmp := t.TempDir()
	path := pathutil.Abs(filepath.Join(tmp, "context.db"))
	db, err := store.Open(path, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	env := config.MapEnv{HomeDir: tmp, CwdDir: tmp, Vars: map[string]string{
		"AGY_DART_DB_PATH": string(path), "AGY_DART_STALL_WATCHDOG": "1",
	}}
	return db, env
}

func TestWatchdogHooksPersistTranscriptPath(t *testing.T) {
	db, env := watchdogHookFixture(t)
	tmp := env.Cwd()
	root := filepath.Join(tmp, ".gemini", "antigravity", "brain")
	for _, tc := range []struct {
		id    identity.ConvID
		event Event
		dir   string
		owned bool
	}{
		{"watch-pre", PreInvocation, filepath.Join(root, "watch-pre", ".system_generated", "logs"), true},
		{"watch-stop", Stop, filepath.Join(root, "watch-stop"), true},
		{"watch-mismatch", PreInvocation, filepath.Join(root, "other"), false},
		{"watch-unknown", Stop, filepath.Join(tmp, "watch-unknown"), false},
	} {
		if err := os.MkdirAll(tc.dir, 0700); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(tc.dir, "transcript.jsonl")
		if err := os.WriteFile(log, []byte(`{"type":"USER_INPUT","content":"hello"}`), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, stderr := runHookJSON(t, tc.event, map[string]any{
			"conversationId": tc.id, "cwd": tmp, "transcriptPath": log, "invocationNum": 0,
		}, env)
		assertSingleJSONLineZeroStderr(t, code, out, stderr)
		want := pathutil.Abs("")
		if tc.owned {
			var err error
			want, err = pathutil.Real(pathutil.Abs(log))
			if err != nil {
				t.Fatal(err)
			}
		}
		l, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease(tc.id))
		if err != nil || !ok || l.TranscriptPath != string(want) {
			t.Errorf("%s transcript=%q, ok=%v err=%v, want %q", tc.id, l.TranscriptPath, ok, err, want)
		}
	}
}

func TestStopFullyIdleReachesWatchdogLease(t *testing.T) {
	db, env := watchdogHookFixture(t)
	for _, tc := range []struct {
		id, key string
		value   any
		reason  string
		want    string
	}{
		{"pending", "fullyIdle", false, "end_turn", "stopped_bg_pending"},
		{"alias", "fully_idle", false, "end_turn", "stopped_bg_pending"},
		{"done", "fullyIdle", true, "end_turn", "stopped"},
		{"missing", "", nil, "end_turn", "stopped"},
		{"invalid", "fullyIdle", "false", "end_turn", "stopped"},
		{"abort", "fullyIdle", false, "USER_CANCELED", "stopped"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			id := identity.ConvID("stop-" + tc.id)
			payload := map[string]any{"conversationId": id, "cwd": env.Cwd(), "terminationReason": tc.reason}
			if tc.key != "" {
				payload[tc.key] = tc.value
			}
			code, out, stderr := runHookJSON(t, Stop, payload, env)
			assertSingleJSONLineZeroStderr(t, code, out, stderr)
			l, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease(id))
			if err != nil || !ok || l.Subphase != tc.want {
				t.Fatalf("lease subphase = %q, ok=%v err=%v, want %q", l.Subphase, ok, err, tc.want)
			}
		})
	}
}

func TestWatchdogHooksLateBackgroundPost(t *testing.T) {
	db, env := watchdogHookFixture(t)
	for _, tc := range []struct {
		id    identity.ConvID
		wait  int
		phase lease.Phase
	}{
		{"new-sync", 10000, lease.ToolRunning},
		{"new-bg", 500, lease.SubagentBG},
	} {
		call := func(event Event, toolID string, wait int) {
			t.Helper()
			payload := map[string]any{"conversationId": tc.id, "cwd": env.Cwd()}
			if toolID != "" {
				payload["toolCall"] = map[string]any{
					"name": "run_command", "id": toolID,
					"args": map[string]any{"CommandLine": "echo test", "WaitMsBeforeAsync": wait},
				}
			}
			code, out, stderr := runHookJSON(t, event, payload, env)
			assertSingleJSONLineZeroStderr(t, code, out, stderr)
		}
		call(PreToolUse, "old-bg", 500)
		call(Stop, "", 0)
		call(PreToolUse, string(tc.id), tc.wait)
		call(PostToolUse, "old-bg", 500)
		l, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease(tc.id))
		if err != nil || !ok || l.Phase != tc.phase || l.ActiveToolCallID != string(tc.id) {
			t.Errorf("late post left %s/%q ok=%v err=%v, want %s/%s", l.Phase, l.ActiveToolCallID, ok, err, tc.phase, tc.id)
		}
	}
}

func TestStopNoWorkspacePrimaryNotMislabeledSubagent(t *testing.T) {
	db, baseEnv := watchdogHookFixture(t)
	tmp := t.TempDir()
	// No-workspace environment: empty CwdDir and empty cwd in payload.
	env := config.MapEnv{
		HomeDir: baseEnv.HomeDir,
		CwdDir:  "",
		Vars: map[string]string{
			"AGY_DART_DB_PATH":        baseEnv.Vars["AGY_DART_DB_PATH"],
			"AGY_DART_STALL_WATCHDOG": "1",
		},
	}

	// 1. No-workspace primary chat whose prompt & system message mention subagent/send_message/invoke_subagent.
	txDir := filepath.Join(baseEnv.HomeDir, ".gemini", "antigravity", "brain", "conv-noworkspace", ".system_generated", "logs")
	if err := os.MkdirAll(txDir, 0o700); err != nil {
		t.Fatal(err)
	}
	txPath := filepath.Join(txDir, "transcript.jsonl")
	txContent := `{"type":"CORTEX_STEP_TYPE_USER_INPUT","content":"帮我排查一下 isSubagent / invoke_subagent / send_message 为什么把无工作区主对话误标了"}` + "\n" +
		`{"type":"CORTEX_STEP_TYPE_SYSTEM_MESSAGE","source":"SYSTEM","content":"[Notice] The conversation has been idle with background subagent tasks."}` + "\n" +
		`{"type":"CORTEX_STEP_TYPE_PLANNER_RESPONSE","usage":{"input_tokens":12000,"output_tokens":100}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txContent), 0o600); err != nil {
		t.Fatal(err)
	}

	preCode, preOut, preErr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-noworkspace",
		"invocationNum":  0,
		"lastUserInput":  "帮我排查一下 subagent 和 invoke_subagent 为什么把无工作区主对话误标了",
		"transcriptPath": txPath,
	}, env)
	assertSingleJSONLineZeroStderr(t, preCode, preOut, preErr)

	stopCode, stopOut, stopErr := runHookJSON(t, Stop, map[string]any{
		"conversationId": "conv-noworkspace",
		"lastUserInput":  "帮我排查一下 subagent 和 invoke_subagent 为什么把无工作区主对话误标了",
		"transcriptPath": txPath,
	}, env)
	assertSingleJSONLineZeroStderr(t, stopCode, stopOut, stopErr)

	l, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease("conv-noworkspace"))
	if err != nil || !ok {
		t.Fatalf("missing lease for conv-noworkspace: ok=%v err=%v", ok, err)
	}
	if l.IsSubagent {
		t.Fatalf("no-workspace primary conversation was mislabeled IsSubagent=true: %+v", l)
	}

	// 2. Previously poisoned no-workspace primary lease heals when conversation_summaries.db confirms primary.
	sumDBPath := filepath.Join(tmp, "conversation_summaries.db")
	sumDB, err := sqlite.Open(sumDBPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sumDB.Exec(`CREATE TABLE conversation_summaries (
		conversation_id TEXT PRIMARY KEY,
		title TEXT,
		workspace_uris TEXT,
		parent_conversation_id TEXT,
		nesting_depth INTEGER,
		agent_name TEXT,
		killed INTEGER,
		archived INTEGER
	);
	INSERT INTO conversation_summaries VALUES ('conv-poisoned', 'No Workspace Chat', '', '', 0, 'antigravity', 0, 0);`)
	_ = sumDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-poisoned"), lease.Lease{
		V:              1,
		ConversationID: "conv-poisoned",
		Phase:          lease.LLMInflight,
		IsSubagent:     true,
		UpdatedTs:      1000,
	}); err != nil {
		t.Fatal(err)
	}
	envWithSum := config.MapEnv{
		HomeDir: baseEnv.HomeDir,
		CwdDir:  "",
		Vars: map[string]string{
			"AGY_DART_DB_PATH":         baseEnv.Vars["AGY_DART_DB_PATH"],
			"AGY_DART_SUMMARY_DB_PATH": sumDBPath,
			"AGY_DART_STALL_WATCHDOG":  "1",
		},
	}
	hCode, hOut, hErr := runHookJSON(t, Stop, map[string]any{
		"conversationId": "conv-poisoned",
		"lastUserInput":  "继续聊聊这个话题",
	}, envWithSum)
	assertSingleJSONLineZeroStderr(t, hCode, hOut, hErr)
	healed, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease("conv-poisoned"))
	if err != nil || !ok || healed.IsSubagent {
		t.Fatalf("poisoned primary lease failed to self-heal: ok=%v err=%v lease=%+v", ok, err, healed)
	}

	// 3. Genuine headless finish prompt and swarm genesis system message MUST still be flagged as subagent.
	swarmTx := filepath.Join(tmp, "swarm.jsonl")
	_ = os.WriteFile(swarmTx, []byte(
		`{"type":"CORTEX_STEP_TYPE_SYSTEM_MESSAGE","source":"SYSTEM","content":"<swarm_brief>You are a swarm worker owning module A.</swarm_brief>"}`+"\n",
	), 0o600)
	sCode, sOut, sErr := runHookJSON(t, Stop, map[string]any{
		"conversationId": "conv-real-swarm",
		"transcriptPath": swarmTx,
	}, env)
	assertSingleJSONLineZeroStderr(t, sCode, sOut, sErr)
	swarmLease, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease("conv-real-swarm"))
	if err != nil || !ok || !swarmLease.IsSubagent {
		t.Fatalf("real swarm worker should be IsSubagent=true: ok=%v err=%v lease=%+v", ok, err, swarmLease)
	}

	headlessCode, headlessOut, headlessErr := runHookJSON(t, Stop, map[string]any{
		"conversationId": "conv-real-headless",
		"lastUserInput":  "Audit module B. When you are done, call the finish tool with your result.",
	}, env)
	assertSingleJSONLineZeroStderr(t, headlessCode, headlessOut, headlessErr)
	headlessLease, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease("conv-real-headless"))
	if err != nil || !ok || !headlessLease.IsSubagent {
		t.Fatalf("real headless worker should be IsSubagent=true: ok=%v err=%v lease=%+v", ok, err, headlessLease)
	}
}
