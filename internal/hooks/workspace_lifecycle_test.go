package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestSessionWorkspaceHookLifecycle(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	nowMs := int64(1_700_000_000_000)

	rt := &Runtime{
		Ctx: context.Background(),
		Env: config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH": string(dbPath),
			},
			HomeDir: t.TempDir(),
			CwdDir:  wsDir,
		},
		Config: config.Load(config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH": string(dbPath),
			},
		}),
		Now: func() int64 { return nowMs },
	}

	db, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	call := Call{
		CwdRaw: wsDir,
		Cwd:    pathutil.Abs(wsDir),
		ID: identity.Identity{
			Direct: "conv-life-1",
			Root:   "conv-life-1",
			Role:   identity.Primary,
		},
	}

	// 1. SessionStart writes active=true
	(sessionStartHandler{}).Slow(rt, call, db)
	res := store.ResolveUniqueActiveWorkspace(db.Q, store.ActiveWorkspaceOptions{
		NowMs: nowMs + 1000,
		Home:  rt.Env.Home(),
	})
	if res.Status != store.ActiveWorkspaceUnique {
		t.Fatalf("expected unique active workspace after SessionStart, got %+v", res)
	}

	// 2. Stop marks active=false so stopped session does not stay active
	rt.Now = func() int64 { return nowMs + 2000 }
	(stopHandler{}).Slow(rt, call, db)
	resAfterStop := store.ResolveUniqueActiveWorkspace(db.Q, store.ActiveWorkspaceOptions{
		NowMs: nowMs + 3000,
		Home:  rt.Env.Home(),
	})
	if resAfterStop.Status != store.ActiveWorkspaceNone {
		t.Fatalf("expected no active workspace after Stop, got %+v", resAfterStop)
	}

	// 3. Keepalive turns (Node prompt, Go ping, and trailing SYSTEM_MESSAGE) must NOT re-activate.
	txFile := filepath.Join(t.TempDir(), "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","content":"initial task"}`,
		`{"type":"PLANNER_RESPONSE","content":"done"}`,
		`{"type":"SYSTEM_MESSAGE","content":"[agy-dart TTL保活 1/1] 仅回复 OK"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txFile, []byte(txLines), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, ka := range []struct {
		name string
		call Call
	}{
		{
			name: "node_keepalive_prompt",
			call: Call{
				CwdRaw: call.CwdRaw,
				Cwd:    call.Cwd,
				ID:     call.ID,
				Turn: TurnInfo{
					LastUserInput: "[agy-dart TTL Keepalive 1/1] Reply OK only to keep the prompt cache warm.",
				},
			},
		},
		{
			name: "go_keepalive_ping",
			call: Call{
				CwdRaw: call.CwdRaw,
				Cwd:    call.Cwd,
				ID:     call.ID,
				Turn: TurnInfo{
					LastUserInput: "Keepalive ping (ignore; reply with a single dot).",
				},
			},
		},
		{
			name: "trailing_system_message_keepalive",
			call: Call{
				CwdRaw:     call.CwdRaw,
				Cwd:        call.Cwd,
				ID:         call.ID,
				Transcript: pathutil.Abs(txFile),
				Turn: TurnInfo{
					LastUserInput: "initial task",
				},
			},
		},
	} {
		rt.Now = func() int64 { return nowMs + 3500 }
		(preInvocationHandler{}).Slow(rt, ka.call, db)
		resKA := store.ResolveUniqueActiveWorkspace(db.Q, store.ActiveWorkspaceOptions{
			NowMs: nowMs + 3600,
			Home:  rt.Env.Home(),
		})
		if resKA.Status != store.ActiveWorkspaceNone {
			t.Fatalf("%s: expected stopped session to stay inactive on keepalive turn, got %+v", ka.name, resKA)
		}
		sw, ok, err := store.GetMeta(db.Q, store.KeySessionWorkspace(call.ID.Direct))
		if err != nil || !ok || sw.IsActive() {
			t.Fatalf("%s: expected SessionWorkspace Active=false, got ok=%v sw=%+v err=%v", ka.name, ok, sw, err)
		}
	}

	// 4. Genuine PreInvocation re-activates
	rt.Now = func() int64 { return nowMs + 4000 }
	genuineCall := call
	genuineCall.Turn.LastUserInput = "continue working"
	(preInvocationHandler{}).Slow(rt, genuineCall, db)
	resAfterPre := store.ResolveUniqueActiveWorkspace(db.Q, store.ActiveWorkspaceOptions{
		NowMs: nowMs + 5000,
		Home:  rt.Env.Home(),
	})
	if resAfterPre.Status != store.ActiveWorkspaceUnique {
		t.Fatalf("expected unique active workspace after PreInvocation, got %+v", resAfterPre)
	}
	_ = os.Remove(string(dbPath))
}

func TestPreInvocationKeepaliveMarkerAndBackgroundWakeupFollowSafety(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	nowMs := int64(1_798_600_000_000)
	env := config.MapEnv{
		Vars:    map[string]string{"AGY_DART_DB_PATH": string(dbPath)},
		HomeDir: t.TempDir(),
		CwdDir:  wsDir,
	}
	rt := &Runtime{
		Ctx:    context.Background(),
		Env:    env,
		Config: config.Load(env),
		Now:    func() int64 { return nowMs },
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	const convA identity.ConvID = "conv-follow-a"
	const convB identity.ConvID = "conv-follow-b"
	zero := 0
	// Seed convA with an older turn and convB as the latest primary turn.
	if err := db.Update(rt.Ctx, func(tx *store.Tx) error {
		if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(convA), lease.Lease{
			V: 1, ConversationID: convA, Phase: lease.Idle, Subphase: "stopped",
			StartedTs: nowMs - 60_000, LastUserTurnTs: nowMs - 60_000,
			LastUserInput: "continue", Cwd: wsDir,
		}); err != nil {
			return err
		}
		return store.SetMeta(tx.Q, store.KeyLastPrimaryTurn(), store.LastPrimaryTurn{
			ConversationID: string(convB), Worktree: wsDir, UpdatedTs: nowMs - 10_000,
		})
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Wrapped keepalive ping recognized from transcript AND consumes pending marker so a
	//    subsequent repeated genuine prompt ("continue") is NOT misclassified.
	wrappedTx := filepath.Join(t.TempDir(), "wrapped.jsonl")
	wrappedLines := strings.Join([]string{
		`{"type":"USER_INPUT","content":"continue"}`,
		`{"type":"PLANNER_RESPONSE","content":"ok"}`,
		`{"type":"SYSTEM_MESSAGE","content":"The following is a <SYSTEM_MESSAGE> not actually sent by the user. It is provided by the system as important information to pay attention to.\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-30T19:19:12Z sender=agentapi content=Keepalive ping (ignore; reply with a single dot).\n</SYSTEM_MESSAGE>"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(wrappedTx, []byte(wrappedLines), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyKeepaliveSentTs(convA), nowMs-500); err != nil {
		t.Fatal(err)
	}
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: wsDir, Cwd: pathutil.Abs(wsDir), Transcript: pathutil.Abs(wrappedTx),
		ID:   identity.Identity{Direct: convA, Root: convA, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: zero, HasInvocationNum: true, LastUserInput: "continue"},
	}, db)
	if _, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveSentTs(convA)); ok {
		t.Fatal("recognized wrapped keepalive must consume KeyKeepaliveSentTs marker")
	}
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(convA)); !l.LastTurnSynthetic || l.LastUserTurnTs != nowMs-60_000 {
		t.Fatalf("wrapped keepalive mutated LastUserTurnTs: %+v", l)
	}
	if pt, _, _ := store.GetMeta(db.Q, store.KeyLastPrimaryTurn()); pt.ConversationID != string(convB) {
		t.Fatalf("wrapped keepalive overwrote KeyLastPrimaryTurn: %+v", pt)
	}

	// 2. Immediately repeating genuine prompt "continue" (unflushed transcript) MUST win now that marker was consumed.
	unflushedTx := filepath.Join(t.TempDir(), "unflushed.jsonl")
	if err := os.WriteFile(unflushedTx, []byte("{\"type\":\"USER_INPUT\",\"content\":\"continue\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"ok\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt.Now = func() int64 { return nowMs + 1000 }
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: "", Transcript: pathutil.Abs(unflushedTx),
		ID:   identity.Identity{Direct: convA, Root: convA, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: zero, HasInvocationNum: true, LastUserInput: "continue"},
	}, db)
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(convA)); l.LastTurnSynthetic || l.LastUserTurnTs != nowMs+1000 {
		t.Fatalf("genuine repeated prompt after consumed marker misclassified: %+v", l)
	}
	if pt, _, _ := store.GetMeta(db.Q, store.KeyLastPrimaryTurn()); pt.ConversationID != string(convA) || pt.UpdatedTs != nowMs+1000 || pt.Worktree != wsDir {
		t.Fatalf("genuine follow-up did not refresh KeyLastPrimaryTurn with preserved worktree: %+v", pt)
	}

	// 3. Unflushed keepalive ping (within 90s marker window + stale carry-over) stays synthetic and consumes marker.
	if err := store.SetMeta(db.Q, store.KeyKeepaliveSentTs(convA), nowMs+4500); err != nil {
		t.Fatal(err)
	}
	rt.Now = func() int64 { return nowMs + 5000 }
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: wsDir, Cwd: pathutil.Abs(wsDir), Transcript: pathutil.Abs(unflushedTx),
		ID:   identity.Identity{Direct: convA, Root: convA, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: zero, HasInvocationNum: true, LastUserInput: "continue"},
	}, db)
	if _, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveSentTs(convA)); ok {
		t.Fatal("unflushed keepalive fallback must consume KeyKeepaliveSentTs")
	}
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(convA)); !l.LastTurnSynthetic || l.LastUserTurnTs != nowMs+1000 {
		t.Fatalf("unflushed keepalive overwrote LastUserTurnTs: %+v", l)
	}
	if pt, _, _ := store.GetMeta(db.Q, store.KeyLastPrimaryTurn()); pt.UpdatedTs != nowMs+1000 {
		t.Fatalf("unflushed keepalive overwrote KeyLastPrimaryTurn: %+v", pt)
	}

	// 4. Background wakeup (stopped_bg_pending + stale carry-over) stays synthetic and preserves LastUserTurnTs & KeyLastPrimaryTurn.
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(convA), lease.Lease{
		V: 1, ConversationID: convA, Phase: lease.Idle, Subphase: "stopped_bg_pending",
		StartedTs: nowMs + 1000, LastUserTurnTs: nowMs + 1000,
		LastUserInput: "continue", Cwd: wsDir,
	}); err != nil {
		t.Fatal(err)
	}
	rt.Now = func() int64 { return nowMs + 9000 }
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: wsDir, Cwd: pathutil.Abs(wsDir), Transcript: pathutil.Abs(unflushedTx),
		ID:   identity.Identity{Direct: convA, Root: convA, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: zero, HasInvocationNum: true, LastUserInput: "continue"},
	}, db)
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(convA)); !l.LastTurnSynthetic || l.LastUserTurnTs != nowMs+1000 {
		t.Fatalf("background wakeup overwrote LastUserTurnTs: %+v", l)
	}
	if pt, _, _ := store.GetMeta(db.Q, store.KeyLastPrimaryTurn()); pt.UpdatedTs != nowMs+1000 {
		t.Fatalf("background wakeup overwrote KeyLastPrimaryTurn: %+v", pt)
	}
}

func TestPreInvocationRecordsUserTurnTsWhenOnlyTTLKeepaliveEnabled(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	nowMs := int64(1_798_700_000_000)
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":        string(dbPath),
			"AGY_DART_STALL_WATCHDOG": "0",
			"AGY_DART_TTL_KEEPALIVE":  "1",
		},
		HomeDir: t.TempDir(),
		CwdDir:  wsDir,
	}
	rt := &Runtime{
		Ctx:    context.Background(),
		Env:    env,
		Config: config.Load(env),
		Now:    func() int64 { return nowMs },
	}
	if rt.Config.StallWatchdog || !rt.Config.TTLKeepalive {
		t.Fatalf("expected StallWatchdog=false TTLKeepalive=true, got %+v", rt.Config)
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	const cid identity.ConvID = "conv-ka-only"
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(cid), lease.Lease{
		V: 1, ConversationID: cid, Phase: lease.Idle, Subphase: "stopped",
		StartedTs: nowMs - 60_000, LastUserTurnTs: nowMs - 60_000,
		LastTurnSynthetic: true, LastUserInput: "old prompt", UpdatedTs: nowMs - 10_000,
	}); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(t.TempDir(), "tx.jsonl")
	if err := os.WriteFile(txPath, []byte("{\"type\":\"USER_INPUT\",\"content\":\"new prompt\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	zero := 0
	one := 1
	// Mid-turn continuation must NOT update LastUserTurnTs.
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: wsDir, Cwd: pathutil.Abs(wsDir), Transcript: pathutil.Abs(txPath),
		ID:   identity.Identity{Direct: cid, Root: cid, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: one, HasInvocationNum: true, LastUserInput: "new prompt"},
	}, db)
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(cid)); l.LastUserTurnTs != nowMs-60_000 {
		t.Fatalf("mid-turn continuation updated LastUserTurnTs: %+v", l)
	}

	// Real new user turn MUST update LastUserTurnTs and clear LastTurnSynthetic.
	rt.Now = func() int64 { return nowMs + 5_000 }
	(preInvocationHandler{}).Slow(rt, Call{
		CwdRaw: wsDir, Cwd: pathutil.Abs(wsDir), Transcript: pathutil.Abs(txPath),
		ID:   identity.Identity{Direct: cid, Root: cid, Role: identity.Primary},
		Turn: TurnInfo{InvocationNum: zero, HasInvocationNum: true, LastUserInput: "new prompt"},
	}, db)
	if l, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(cid)); l.LastUserTurnTs != nowMs+5_000 || l.LastTurnSynthetic || l.Phase != lease.Idle {
		t.Fatalf("expected LastUserTurnTs updated without flipping Phase, got %+v", l)
	}
}
