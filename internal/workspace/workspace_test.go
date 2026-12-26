package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

type stubRootsLister struct {
	roots []string
	err   error
	delay time.Duration
}

func (s *stubRootsLister) ListRoots(ctx context.Context) ([]string, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.roots, s.err
}

func TestResolverPrecedenceAndUnconfirmedPluginFallback(t *testing.T) {
	explicitDir := t.TempDir()
	rootsDir := t.TempDir()
	vscodeDir := t.TempDir()
	cfgDir := t.TempDir()
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "antigravity", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"VSCODE_CWD":         vscodeDir,
			"AGY_DART_WORKSPACE": cfgDir,
		},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}
	cfg := config.NewProvider(env)
	res := NewResolver(cfg, env)

	cr, confirmed, err := res.Root(context.Background(), explicitDir, &stubRootsLister{roots: []string{rootsDir}})
	if err != nil || !confirmed || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(explicitDir)) {
		t.Fatalf("explicit cwdArg failed: cr=%+v confirmed=%v err=%v", cr, confirmed, err)
	}

	uri := "file:///" + filepath.ToSlash(rootsDir)
	if filepath.Separator == '/' {
		uri = "file://" + rootsDir
	}
	cr, confirmed, err = res.Root(context.Background(), "", &stubRootsLister{roots: []string{uri}})
	if err != nil || !confirmed || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(rootsDir)) {
		t.Fatalf("roots/list failed: cr=%+v confirmed=%v err=%v", cr, confirmed, err)
	}

	res.Invalidate()
	cr, confirmed, err = res.Root(context.Background(), "", &stubRootsLister{err: errors.New("unsupported")})
	if err != nil || !confirmed || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(vscodeDir)) {
		t.Fatalf("VSCODE_CWD fallback failed: cr=%+v confirmed=%v err=%v", cr, confirmed, err)
	}

	delete(env.Vars, "VSCODE_CWD")
	res2 := NewResolver(config.NewProvider(env), env)
	cr, confirmed, err = res2.Root(context.Background(), "", nil)
	if err != nil || !confirmed || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(cfgDir)) {
		t.Fatalf("config.DefaultCwd fallback failed: cr=%+v confirmed=%v err=%v", cr, confirmed, err)
	}

	delete(env.Vars, "AGY_DART_WORKSPACE")
	res3 := NewResolver(config.NewProvider(env), env)
	cr, confirmed, err = res3.Root(context.Background(), "", &stubRootsLister{delay: 2 * time.Second})
	if err != nil || confirmed {
		t.Fatalf("expected unconfirmed fallback inside plugin dir, got cr=%+v confirmed=%v err=%v", cr, confirmed, err)
	}
}

func TestResolverZeroSQLiteFastPathAndStoreFallbacks(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	homeDir := t.TempDir()
	missingDB := pathutil.Abs(filepath.Join(t.TempDir(), "nonexistent.db"))

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: homeDir,
		CwdDir:  pluginCwd,
	}
	res := NewResolver(config.NewProvider(env), env)
	res.SetExistingStore(func() (*store.DB, error) {
		return store.Open(missingDB, store.MustExist, store.ServerProfile)
	})

	// 0-SQLite fast path: missing DB must NOT be created on disk, and Resolve must fail fast inside plugin dir.
	_, err := res.Resolve(context.Background(), ResolveOptions{ConversationID: "conv-missing"})
	if err == nil || !strings.Contains(err.Error(), "inside plugin directory") || !strings.Contains(err.Error(), "'cwd'") {
		t.Fatalf("expected inside-plugin fail-fast error, got: %v", err)
	}
	if _, statErr := os.Stat(string(missingDB)); !os.IsNotExist(statErr) {
		t.Fatalf("0-SQLite invariant violated: DB file was created (statErr=%v)", statErr)
	}

	// Now create an existing DB with session_workspace and active primary records.
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "existing.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	wsSess := t.TempDir()
	wsPrimary1 := t.TempDir()
	wsPrimary2 := t.TempDir()
	active := true
	nowMs := time.Now().UnixMilli()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-explicit"), store.SessionWorkspace{
		Cwd:       wsSess,
		Active:    &active,
		UpdatedTs: nowMs,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-p1"), store.SessionWorkspace{
		Cwd:       wsPrimary1,
		Active:    &active,
		UpdatedTs: nowMs,
	}); err != nil {
		t.Fatal(err)
	}

	res.SetExistingStore(func() (*store.DB, error) { return db, nil })

	// Explicit session ID resolves via session_workspace:*
	gotSess, err := res.Resolve(context.Background(), ResolveOptions{ConversationID: "conv-explicit"})
	if err != nil || !gotSess.Confirmed || pathutil.Key(gotSess.Root.Logical()) != pathutil.Key(pathutil.Abs(wsSess)) {
		t.Fatalf("session workspace fallback failed: got=%+v err=%v", gotSess, err)
	}

	// Omitted session ID inside plugin dir resolves when unique active primary exists.
	// Note: conv-explicit and conv-p1 are two distinct active primary workspaces -> ambiguous!
	_, err = res.Resolve(context.Background(), ResolveOptions{})
	if err == nil || !strings.Contains(err.Error(), "active workspaces detected") {
		t.Fatalf("expected ambiguous workspace error with 2 active primaries, got: %v", err)
	}

	// Mark conv-explicit inactive -> only conv-p1 remains active -> unique!
	inactive := false
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-explicit"), store.SessionWorkspace{
		Cwd:       wsSess,
		Active:    &inactive,
		UpdatedTs: nowMs + 1000,
	}); err != nil {
		t.Fatal(err)
	}
	gotUnique, err := res.Resolve(context.Background(), ResolveOptions{})
	if err != nil || !gotUnique.Confirmed || pathutil.Key(gotUnique.Root.Logical()) != pathutil.Key(pathutil.Abs(wsPrimary1)) {
		t.Fatalf("unique active workspace fallback failed: got=%+v err=%v", gotUnique, err)
	}

	// Adding a second active primary makes it ambiguous again.
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-p2"), store.SessionWorkspace{
		Cwd:       wsPrimary2,
		Active:    &active,
		UpdatedTs: nowMs + 1000,
	}); err != nil {
		t.Fatal(err)
	}
	_, err = res.Resolve(context.Background(), ResolveOptions{})
	if err == nil || !strings.Contains(err.Error(), "active workspaces detected") {
		t.Fatalf("expected ambiguous workspace error, got: %v", err)
	}
}

type scriptedRootsReply struct {
	roots []string
	err   error
	delay time.Duration
	bump  bool
}

type scriptedRootsLister struct {
	supportsRoots bool
	epoch         uint64
	calls         int
	replies       []scriptedRootsReply
}

func (s *scriptedRootsLister) SupportsRoots() bool { return s.supportsRoots }
func (s *scriptedRootsLister) RootsEpoch() uint64  { return s.epoch }

func (s *scriptedRootsLister) ListRoots(ctx context.Context) ([]string, error) {
	idx := s.calls
	s.calls++
	if idx >= len(s.replies) {
		return nil, nil
	}
	rep := s.replies[idx]
	if rep.bump {
		s.epoch++
	}
	if rep.delay > 0 {
		select {
		case <-time.After(rep.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return rep.roots, rep.err
}

func TestResolverTransientRootsRecoveryInsideAndOutsidePluginDir(t *testing.T) {
	wsDir := t.TempDir()
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	normalCwd := t.TempDir()

	for _, loc := range []struct {
		name string
		cwd  string
	}{
		{name: "outside_plugin", cwd: normalCwd},
		{name: "inside_plugin", cwd: pluginCwd},
	} {
		for _, mode := range []struct {
			name  string
			reply scriptedRootsReply
		}{
			{name: "empty", reply: scriptedRootsReply{roots: []string{}}},
			{name: "timeout", reply: scriptedRootsReply{delay: 500 * time.Millisecond}},
			{name: "error", reply: scriptedRootsReply{err: errors.New("transient rpc error")}},
		} {
			t.Run(loc.name+"_"+mode.name, func(t *testing.T) {
				env := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_ROOTS_TIMEOUT_MS": "60",
					},
					HomeDir: t.TempDir(),
					CwdDir:  loc.cwd,
				}
				res := NewResolver(config.NewProvider(env), env)
				rl := &scriptedRootsLister{
					supportsRoots: true,
					replies: []scriptedRootsReply{
						mode.reply,
						{roots: []string{wsDir}},
					},
				}

				// Call 1 fails/falls back, must NOT latch rootsFailed permanently.
				_, _ = res.Resolve(context.Background(), ResolveOptions{
					Roots:            rl,
					RequireConfirmed: true,
				})
				if rl.calls != 1 {
					t.Fatalf("expected 1 ListRoots call after first attempt, got %d", rl.calls)
				}

				// Call 2 (without list_changed) MUST re-query ListRoots and succeed.
				got, err := res.Resolve(context.Background(), ResolveOptions{
					Roots:            rl,
					RequireConfirmed: true,
				})
				if err != nil {
					t.Fatalf("expected second Resolve to recover via ListRoots, got err=%v", err)
				}
				if rl.calls != 2 {
					t.Fatalf("expected 2 ListRoots calls on recovery, got %d", rl.calls)
				}
				if !got.Confirmed || pathutil.Key(got.Root.Logical()) != pathutil.Key(pathutil.Abs(wsDir)) {
					t.Fatalf("unexpected resolved root: %+v (want %s)", got, wsDir)
				}
			})
		}
	}
}

func TestResolverRootsEpochInvalidatesCacheAndBlocksStaleSQLiteFallback(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	wsA := t.TempDir()
	wsB := t.TempDir()
	wsC := t.TempDir()

	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-B"), store.SessionWorkspace{
		Cwd:       wsB,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}
	res := NewResolver(config.NewProvider(env), env)
	res.SetExistingStore(func() (*store.DB, error) { return db, nil })

	rl := &scriptedRootsLister{
		supportsRoots: true,
		replies: []scriptedRootsReply{
			{roots: []string{wsA}}, // call 1: caches wsA
			{roots: []string{}},    // call 2 (after epoch=1): empty -> must fail, NOT fall back to SQLite wsB
			{roots: []string{wsC}}, // call 3: recovers to wsC
		},
	}

	got1, err := res.Resolve(context.Background(), ResolveOptions{Roots: rl, RequireConfirmed: true})
	if err != nil || pathutil.Key(got1.Root.Logical()) != pathutil.Key(pathutil.Abs(wsA)) {
		t.Fatalf("call 1 expected wsA, got=%+v err=%v", got1, err)
	}

	// Simulate notifications/roots/list_changed bumping rootsEpoch -> 1.
	rl.epoch = 1
	_, err = res.Resolve(context.Background(), ResolveOptions{
		Roots:            rl,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if err == nil || !strings.Contains(err.Error(), "roots/list_changed") {
		t.Fatalf("expected post-list_changed empty error instead of stale SQLite fallback, got err=%v", err)
	}
	if rl.calls != 2 {
		t.Fatalf("expected ListRoots to be re-queried on epoch change, calls=%d", rl.calls)
	}

	// Next call re-queries ListRoots and resolves wsC.
	got3, err := res.Resolve(context.Background(), ResolveOptions{
		Roots:            rl,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if err != nil || pathutil.Key(got3.Root.Logical()) != pathutil.Key(pathutil.Abs(wsC)) {
		t.Fatalf("call 3 expected wsC, got=%+v err=%v", got3, err)
	}
	if rl.calls != 3 {
		t.Fatalf("expected 3 ListRoots calls, got %d", rl.calls)
	}

	// Mid-flight roots/list_changed retries once and returns new root.
	rl2 := &scriptedRootsLister{
		supportsRoots: true,
		epoch:         1,
		replies: []scriptedRootsReply{
			{err: errors.New("roots_changed"), bump: true},
			{roots: []string{wsA}},
		},
	}
	res2 := NewResolver(config.NewProvider(env), env)
	gotMid, err := res2.Resolve(context.Background(), ResolveOptions{Roots: rl2, RequireConfirmed: true})
	if err != nil || pathutil.Key(gotMid.Root.Logical()) != pathutil.Key(pathutil.Abs(wsA)) || rl2.calls != 2 {
		t.Fatalf("expected mid-flight list_changed retry to resolve wsA, got=%+v calls=%d err=%v", gotMid, rl2.calls, err)
	}
}

func TestResolverRelativeCwdResolvesAgainstActiveWorkspaceAndFailsFastInsidePluginDir(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	pluginSrc := filepath.Join(pluginCwd, "src")
	if err := os.MkdirAll(pluginSrc, 0o755); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}

	// 1. No active workspace -> relative cwd "." / "src" / ".." must fail fast inside plugin dir.
	resNoWs := NewResolver(config.NewProvider(env), env)
	for _, rel := range []string{".", "src", ".."} {
		_, err := resNoWs.Resolve(context.Background(), ResolveOptions{CwdArg: rel})
		if err == nil || !strings.Contains(err.Error(), "inside plugin directory") {
			t.Fatalf("cwd=%q without active workspace: expected inside-plugin fail-fast error, got err=%v", rel, err)
		}
	}

	// 1b. Even when relative "src" does NOT exist inside plugin dir, Resolve must return clean inside-plugin guidance (not raw OS error).
	pluginCwdNoSrc := filepath.Join(t.TempDir(), ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwdNoSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	envNoSrc := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwdNoSrc,
	}
	resNoSrc := NewResolver(config.NewProvider(envNoSrc), envNoSrc)
	_, errNoSrc := resNoSrc.Resolve(context.Background(), ResolveOptions{CwdArg: "src"})
	if errNoSrc == nil || !strings.Contains(errNoSrc.Error(), "inside plugin directory") || !strings.Contains(errNoSrc.Error(), "Pass the active workspace absolute path in 'cwd'") {
		t.Fatalf("cwd='src' inside plugin dir without src/: expected inside-plugin guidance, got err=%v", errNoSrc)
	}

	// 2. Active workspace from roots/list -> relative "src" and "." resolve against wsDir!
	wsDir := t.TempDir()
	wsSrc := filepath.Join(wsDir, "src")
	if err := os.MkdirAll(wsSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	rl := &stubRootsLister{roots: []string{wsDir}}

	gotSrc, err := resNoWs.Resolve(context.Background(), ResolveOptions{
		CwdArg:           "src",
		Roots:            rl,
		RequireConfirmed: true,
	})
	if err != nil || !gotSrc.Confirmed || pathutil.Key(gotSrc.Root.Logical()) != pathutil.Key(pathutil.Abs(wsSrc)) {
		t.Fatalf("relative cwd='src' with roots/list failed: got=%+v err=%v", gotSrc, err)
	}

	gotDot, err := resNoWs.Resolve(context.Background(), ResolveOptions{
		CwdArg:           ".",
		Roots:            rl,
		RequireConfirmed: true,
	})
	if err != nil || !gotDot.Confirmed || pathutil.Key(gotDot.Root.Logical()) != pathutil.Key(pathutil.Abs(wsDir)) {
		t.Fatalf("relative cwd='.' with roots/list failed: got=%+v err=%v", gotDot, err)
	}

	// Root() compatibility check with relative cwdArg.
	rootSrc, confirmed, err := resNoWs.Root(context.Background(), "src", rl)
	if err != nil || !confirmed || pathutil.Key(rootSrc.Logical()) != pathutil.Key(pathutil.Abs(wsSrc)) {
		t.Fatalf("Root('src') failed: root=%+v confirmed=%v err=%v", rootSrc, confirmed, err)
	}

	// 3. Active workspace from SQLite session_workspace -> relative "src" resolves against wsDir2!
	wsDir2 := t.TempDir()
	wsSrc2 := filepath.Join(wsDir2, "src")
	if err := os.MkdirAll(wsSrc2, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-rel"), store.SessionWorkspace{
		Cwd:       wsDir2,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	resSQLite := NewResolver(config.NewProvider(env), env)
	resSQLite.SetExistingStore(func() (*store.DB, error) { return db, nil })

	gotSQLite, err := resSQLite.Resolve(context.Background(), ResolveOptions{
		CwdArg:           "src",
		ConversationID:   "conv-rel",
		RequireConfirmed: true,
	})
	if err != nil || !gotSQLite.Confirmed || pathutil.Key(gotSQLite.Root.Logical()) != pathutil.Key(pathutil.Abs(wsSrc2)) {
		t.Fatalf("relative cwd='src' with SQLite session failed: got=%+v err=%v", gotSQLite, err)
	}
}

type scriptedInitRootsLister struct {
	scriptedRootsLister
	initRoots []string
}

func (s *scriptedInitRootsLister) InitRoots() []string {
	return append([]string(nil), s.initRoots...)
}

func TestResolverInitRootsPrecedenceAmbiguityAndListChanged(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	wsA := t.TempDir()
	wsB := t.TempDir()
	wsC := t.TempDir()

	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-B"), store.SessionWorkspace{
		Cwd:       wsB,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}

	// 1. Single initRoot beats unrelated SQLite session B and skips ListRoots even if ListRoots would return -32601.
	res := NewResolver(config.NewProvider(env), env)
	res.SetExistingStore(func() (*store.DB, error) { return db, nil })
	rl := &scriptedInitRootsLister{
		initRoots: []string{wsA},
		scriptedRootsLister: scriptedRootsLister{
			replies: []scriptedRootsReply{
				{err: errors.New("roots/list error -32601: Method not found")},
			},
		},
	}
	gotA, err := res.Resolve(context.Background(), ResolveOptions{
		Roots:            rl,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if err != nil || !gotA.Confirmed || pathutil.Key(gotA.Root.Logical()) != pathutil.Key(pathutil.Abs(wsA)) {
		t.Fatalf("expected initRoots wsA without SQLite hijacking, got=%+v err=%v", gotA, err)
	}
	if rl.calls != 0 {
		t.Fatalf("expected 0 ListRoots calls when initRoots provides unique root, got %d", rl.calls)
	}

	// 2. Multiple valid initRoots fails fast with ambiguous workspace error.
	resAmb := NewResolver(config.NewProvider(env), env)
	resAmb.SetExistingStore(func() (*store.DB, error) { return db, nil })
	rlAmb := &scriptedInitRootsLister{
		initRoots: []string{wsA, wsB},
	}
	ambRes, errAmb := resAmb.Resolve(context.Background(), ResolveOptions{
		Roots:            rlAmb,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if errAmb == nil || !strings.Contains(errAmb.Error(), "2 active workspaces detected") || len(ambRes.AmbiguousDirs) != 2 {
		t.Fatalf("expected ambiguous error for 2 initRoots, got res=%+v err=%v", ambRes, errAmb)
	}

	// 3. After notifications/roots/list_changed clears initRoots and bumps epoch, ListRoots takes over (or fails fast).
	rl.initRoots = nil
	rl.epoch = 1
	rl.replies = []scriptedRootsReply{
		{roots: []string{wsC}},
		{roots: []string{}},
	}
	gotC, err := res.Resolve(context.Background(), ResolveOptions{
		Roots:            rl,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if err != nil || pathutil.Key(gotC.Root.Logical()) != pathutil.Key(pathutil.Abs(wsC)) || rl.calls != 1 {
		t.Fatalf("expected post-list_changed ListRoots to resolve wsC, got=%+v calls=%d err=%v", gotC, rl.calls, err)
	}

	rl.epoch = 2
	_, errEmpty := res.Resolve(context.Background(), ResolveOptions{
		Roots:            rl,
		ConversationID:   "conv-B",
		RequireConfirmed: true,
	})
	if errEmpty == nil || !strings.Contains(errEmpty.Error(), "roots/list_changed") {
		t.Fatalf("expected post-list_changed empty roots error, got err=%v", errEmpty)
	}
}
