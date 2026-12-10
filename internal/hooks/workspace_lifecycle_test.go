package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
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
