package hooks

import (
	"bytes"
	"context"
	"io"
	"os"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/diag"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
)

const (
	defaultStdinDeadline      = 1500 * time.Millisecond
	fastStdinDeadline         = 1000 * time.Millisecond
	defaultHookCtxTimeout     = 8 * time.Second
	fastHookCtxTimeout        = 3500 * time.Millisecond
	sessionStartHookCtxTimout = 6 * time.Second
)

func hookCtxTimeout(ev Event) time.Duration {
	switch ev {
	case PostToolUse, PreInvocation, Stop:
		return fastHookCtxTimeout
	case SessionStart:
		return sessionStartHookCtxTimout
	default:
		return defaultHookCtxTimeout
	}
}

type Step[V verdict] struct {
	done       bool
	verdict    V
	needStore  bool
	presence   store.Presence
	failClosed bool
}

func Done[V verdict](v V) Step[V] {
	return Step[V]{done: true, verdict: v}
}

func Continue[V verdict]() Step[V] {
	return Step[V]{needStore: true, presence: store.CreateIfMissing}
}

func ContinueFailClosed[V verdict](fallback V) Step[V] {
	return Step[V]{needStore: true, presence: store.CreateIfMissing, failClosed: true, verdict: fallback}
}

func NeedStore[V verdict](p store.Presence) Step[V] {
	return Step[V]{needStore: true, presence: p}
}

type Outcome[V verdict] struct {
	Verdict V
	Sealed  func(*store.Tx) error
}

func Emit[V verdict](v V) Outcome[V] {
	return Outcome[V]{Verdict: v}
}

type Handler[V verdict] interface {
	Gate(rt *Runtime) Step[V]
	Fast(rt *Runtime, c Call) Step[V]
	Slow(rt *Runtime, c Call, db *store.DB) Outcome[V]
}

type Runtime struct {
	Ctx    context.Context
	Config config.Snapshot
	Env    config.Env
	Diag   *diag.Log
	Now    func() int64
}

func (rt *Runtime) DBExists() bool {
	rawDB := rt.Config.EffectiveDBPath(rt.Env)
	if rawDB == "" {
		return false
	}
	abs, err := pathutil.Resolve("", rawDB)
	if err != nil {
		return false
	}
	_, err = os.Stat(string(abs))
	return err == nil
}

func Run(ev Event, ioStreams proc.Stdio, env config.Env) int {
	switch ev {
	case SessionStart:
		return runHandler(ev, sessionStartHandler{}, ioStreams, env, nil)
	case PreToolUse:
		return runHandler(ev, preToolUseHandler{}, ioStreams, env, nil)
	case PostToolUse:
		return runHandler(ev, postToolUseHandler{}, ioStreams, env, nil)
	case PreInvocation:
		return runHandler(ev, preInvocationHandler{}, ioStreams, env, nil)
	case Stop:
		return runHandler(ev, stopHandler{}, ioStreams, env, nil)
	default:
		if ioStreams.Out != nil {
			_, _ = ioStreams.Out.Write([]byte("{}\n"))
		}
		return 0
	}
}

func runHandler[V verdict](ev Event, h Handler[V], ioStreams proc.Stdio, env config.Env, nowFn func() int64) int {
	if env == nil {
		env = config.OSEnv()
	}
	if ioStreams.Out == nil {
		ioStreams.Out = io.Discard
	}
	if nowFn == nil {
		nowFn = func() int64 { return time.Now().UnixMilli() }
	}

	emitted := false
	emitOnce := func(b []byte) error {
		if emitted {
			return nil
		}
		emitted = true
		line := make([]byte, len(b)+1)
		copy(line, b)
		line[len(b)] = '\n'
		_, err := ioStreams.Out.Write(line)
		return err
	}

	dlog := diag.FromEnv()
	defer func() {
		if r := recover(); r != nil {
			dlog.Err("hook_panic", errPanic{val: r})
			if !emitted {
				_ = emitOnce(failOpenBytes(ev))
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), hookCtxTimeout(ev))
	defer cancel()

	baseCfg := config.Load(env)
	cfg := baseCfg
	if envCwd := env.Cwd(); envCwd != "" {
		cfg = config.ApplyWorkspaceLocal(baseCfg, envCwd)
	}
	rt := &Runtime{
		Ctx:    ctx,
		Config: cfg,
		Env:    env,
		Diag:   dlog,
		Now:    nowFn,
	}

	if s := h.Gate(rt); s.done {
		_ = emitOnce(s.verdict.render(Antigravity, nil))
		return 0
	}

	deadline := defaultStdinDeadline
	if ev == PreInvocation || ev == Stop {
		deadline = fastStdinDeadline
	}
	raw, ok := readStdinWithDeadline(ioStreams.In, deadline)
	if !ok {
		_ = emitOnce(failOpenBytes(ev))
		return 0
	}

	c, parsed := parseCall(ev, raw, env)
	if !parsed {
		_ = emitOnce(failOpenBytes(ev))
		return 0
	}

	if wsDir := resolveHookWorkspaceDir(c, env); wsDir != "" {
		rt.Config = config.ApplyWorkspaceLocal(baseCfg, wsDir)
	} else {
		rt.Config = baseCfg
	}

	s := h.Fast(rt, c)
	if s.done {
		_ = emitOnce(s.verdict.render(c.Dialect, &c))
		return 0
	}

	emitStoreFallback := func() int {
		if s.failClosed {
			_ = emitOnce(s.verdict.render(c.Dialect, &c))
			return 0
		}
		_ = emitOnce(failOpenBytes(ev))
		return 0
	}

	dbPath, err := pathutil.Resolve("", rt.Config.EffectiveDBPath(rt.Env))
	if err != nil {
		dlog.Err("resolve_db", err)
		return emitStoreFallback()
	}
	presence := s.presence
	if !s.needStore {
		presence = store.CreateIfMissing
	}
	db, err := store.Open(dbPath, presence, store.HookProfile)
	if err != nil {
		dlog.Err("open_db", err)
		return emitStoreFallback()
	}
	defer func() { _ = db.Close() }()

	if rt.Ctx.Err() != nil {
		dlog.Err("ctx_expired", rt.Ctx.Err())
		return emitStoreFallback()
	}
	out := h.Slow(rt, c, db)
	if out.Sealed != nil {
		txErr := db.UpdateOnce(rt.Ctx, out.Sealed)
		if txErr != nil {
			dlog.Err("sealed_tx", txErr)
			_ = emitOnce(failOpenBytes(ev))
			return 0
		}
		_ = emitOnce(out.Verdict.render(c.Dialect, &c))
		return 0
	}

	_ = emitOnce(out.Verdict.render(c.Dialect, &c))
	return 0
}

type errPanic struct{ val any }

func (e errPanic) Error() string { return "panic in hook" }

func resolveHookWorkspaceDir(c Call, env config.Env) string {
	if c.Cwd != "" && config.WorkspaceConfigPath(string(c.Cwd)) != "" {
		return string(c.Cwd)
	}
	for _, w := range c.Workspaces {
		if w != "" && config.WorkspaceConfigPath(string(w)) != "" {
			return string(w)
		}
	}
	if env != nil {
		if cwd := env.Cwd(); cwd != "" && config.WorkspaceConfigPath(cwd) != "" {
			return cwd
		}
	}
	return ""
}

func readStdinWithDeadline(r io.Reader, d time.Duration) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	type readRes struct {
		data []byte
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r, 4<<20))
		ch <- readRes{data: b, err: err}
	}()

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, false
		}
		trimmed := bytes.TrimSpace(res.data)
		if len(trimmed) == 0 {
			return nil, false
		}
		return trimmed, true
	case <-timer.C:
		return nil, false
	}
}
