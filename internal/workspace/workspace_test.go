package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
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
