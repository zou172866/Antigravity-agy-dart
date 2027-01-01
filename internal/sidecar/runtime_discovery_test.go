package sidecar

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	agydart "agy-dart"
	"agy-dart/internal/proc"
)

func TestRuntimeDiscoveryRegisterUnregisterAndStaleCleanup(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "plugin")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	hosted, err := NewDashboardInstance("hosted")
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := NewDashboardInstance("standalone")
	if err != nil {
		t.Fatal(err)
	}
	fallback, err := NewDashboardInstance("other")
	if err != nil {
		t.Fatal(err)
	}
	if hosted.Mode != "hosted" || standalone.Mode != "standalone" || fallback.Mode != "standalone" {
		t.Fatalf("unexpected modes: hosted=%q standalone=%q fallback=%q", hosted.Mode, standalone.Mode, fallback.Mode)
	}
	if len(hosted.Nonce) != 32 || len(standalone.Nonce) != 32 || hosted.Nonce == standalone.Nonce {
		t.Fatalf("unexpected nonces: hosted=%q standalone=%q", hosted.Nonce, standalone.Nonce)
	}

	dir, err := runtimeRegistryDir(root, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	stalePID := 0x7fffffff
	if proc.Alive(stalePID) {
		t.Fatalf("expected PID %d to be dead for stale marker test", stalePID)
	}
	const dummyNonce = "0123456789abcdef0123456789abcdef"
	staleMarker := filepath.Join(dir, fmt.Sprintf("%d-8765-%s.live", stalePID, dummyNonce))
	invalidPortMarker := filepath.Join(dir, fmt.Sprintf("%d-70000-%s.live", stalePID, dummyNonce))
	unrelatedFile := filepath.Join(dir, "keep.txt")
	nestedDir := filepath.Join(dir, fmt.Sprintf("%d-8766-%s.live", stalePID, dummyNonce))
	for _, p := range []string{staleMarker, invalidPortMarker, unrelatedFile} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(nestedDir, 0o700); err != nil {
		t.Fatal(err)
	}

	const portHosted = 18765
	const portStandalone = 18766
	relHosted := hosted.Register(root, portHosted, home)
	if relHosted == nil {
		t.Fatal("hosted.Register returned nil")
	}
	defer relHosted()

	hostedMarker := filepath.Join(dir, fmt.Sprintf("%d-%d-%s.live", os.Getpid(), portHosted, hosted.Nonce))
	if _, err := os.Stat(hostedMarker); err != nil {
		t.Fatalf("expected hosted marker %s: %v", hostedMarker, err)
	}
	if _, err := os.Stat(staleMarker); !os.IsNotExist(err) {
		t.Fatalf("expected stale marker removed, stat err=%v", err)
	}
	for _, kept := range []string{invalidPortMarker, unrelatedFile, nestedDir} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to remain untouched: %v", kept, err)
		}
	}
	if dup := hosted.Register(root, portHosted, home); dup != nil {
		dup()
		t.Fatal("duplicate Register for same pid/port/nonce should fail open with nil")
	}

	relStandalone := standalone.Register(root, portStandalone, home)
	if relStandalone == nil {
		t.Fatal("standalone.Register returned nil")
	}
	defer relStandalone()

	standaloneMarker := filepath.Join(dir, fmt.Sprintf("%d-%d-%s.live", os.Getpid(), portStandalone, standalone.Nonce))
	if _, err := os.Stat(hostedMarker); err != nil {
		t.Fatalf("live hosted marker must survive second Register: %v", err)
	}
	if _, err := os.Stat(standaloneMarker); err != nil {
		t.Fatalf("expected standalone marker %s: %v", standaloneMarker, err)
	}

	relHosted()
	if _, err := os.Stat(hostedMarker); !os.IsNotExist(err) {
		t.Fatalf("expected hosted marker removed on unregister, stat err=%v", err)
	}
	if _, err := os.Stat(standaloneMarker); err != nil {
		t.Fatalf("standalone marker must remain after hosted unregister: %v", err)
	}

	// Duplicate unregister must be an idempotent no-op.
	if err := os.WriteFile(hostedMarker, []byte("recreated"), 0o600); err != nil {
		t.Fatal(err)
	}
	relHosted()
	if _, err := os.Stat(hostedMarker); err != nil {
		t.Fatalf("duplicate unregister must not remove recreated marker: %v", err)
	}
	_ = os.Remove(hostedMarker)

	relStandalone()
	relStandalone()
	if _, err := os.Stat(standaloneMarker); !os.IsNotExist(err) {
		t.Fatalf("expected standalone marker removed, stat err=%v", err)
	}
}

func TestRuntimeDiscoveryInvalidDirAndArgsFailOpen(t *testing.T) {
	home := t.TempDir()
	inst, err := NewDashboardInstance("standalone")
	if err != nil {
		t.Fatal(err)
	}

	// Unavailable registry (home is a regular file) fails open.
	fileHome := filepath.Join(home, "file-home")
	if err := os.WriteFile(fileHome, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if unreg := inst.Register(home, 8765, fileHome); unreg != nil {
		unreg()
		t.Fatal("register with file home should return nil")
	}

	// Missing or blank root fails open.
	if unreg := inst.Register(filepath.Join(home, "missing-root"), 8765, home); unreg != nil {
		unreg()
		t.Fatal("register with missing root should return nil")
	}
	if unreg := inst.Register("   ", 8765, home); unreg != nil {
		unreg()
		t.Fatal("register with blank root should return nil")
	}

	// Invalid ports, nil receiver, and empty nonce fail open.
	for _, port := range []int{-1, 0, 65536} {
		if unreg := inst.Register(home, port, home); unreg != nil {
			unreg()
			t.Fatalf("register with invalid port %d should return nil", port)
		}
	}
	var nilInst *DashboardInstance
	if unreg := nilInst.Register(home, 8765, home); unreg != nil {
		unreg()
		t.Fatal("nil instance Register should return nil")
	}
	if unreg := (&DashboardInstance{Mode: "standalone"}).Register(home, 8765, home); unreg != nil {
		unreg()
		t.Fatal("empty-nonce Register should return nil")
	}
}

func TestRuntimeDiscoveryHostedAndStandaloneResponseHeaders(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}

	hostedFront, err := SidecarAppFront(tok, func() []byte { return []byte("// preload\n") })
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		mode  string
		front Front
	}{
		{mode: "hosted", front: hostedFront},
		{mode: "standalone", front: StandaloneFront(tok)},
	}

	for _, tc := range cases {
		inst, err := NewDashboardInstance(tc.mode)
		if err != nil {
			t.Fatal(err)
		}
		f := tc.front
		f.AssetHeaders = inst.Headers
		h := NewHandler(nil, f, assets, page, nil)

		reqIcon := httptest.NewRequest(http.MethodGet, RuntimeIconPath, nil)
		reqIcon.Host = "127.0.0.1:8765"
		recIcon := httptest.NewRecorder()
		h.ServeHTTP(recIcon, reqIcon)
		if recIcon.Code != http.StatusOK {
			t.Fatalf("%s GET %s: got %d, want 200", tc.mode, RuntimeIconPath, recIcon.Code)
		}
		wantHdr := tc.mode + "/" + inst.Nonce
		if got := recIcon.Header().Get(RuntimeInstanceHeader); got != wantHdr {
			t.Fatalf("%s %s header = %q, want %q", tc.mode, RuntimeIconPath, got, wantHdr)
		}

		reqJS := httptest.NewRequest(http.MethodGet, "/ui/app.js", nil)
		reqJS.Host = "127.0.0.1:8765"
		recJS := httptest.NewRecorder()
		h.ServeHTTP(recJS, reqJS)
		if recJS.Code != http.StatusOK {
			t.Fatalf("%s GET /ui/app.js: got %d, want 200", tc.mode, recJS.Code)
		}
		if got := recJS.Header().Get(RuntimeInstanceHeader); got != "" {
			t.Fatalf("%s non-favicon route must omit %s, got %q", tc.mode, RuntimeInstanceHeader, got)
		}
	}

	var nilInst *DashboardInstance
	if hdrs := nilInst.Headers(RuntimeIconPath); len(hdrs) != 0 {
		t.Fatalf("nil instance must return no headers, got %v", hdrs)
	}
	if hdrs := (&DashboardInstance{Mode: "hosted"}).Headers(RuntimeIconPath); len(hdrs) != 0 {
		t.Fatalf("empty nonce must return no headers, got %v", hdrs)
	}
}

func TestNewHandlerServesInstanceHeaderOnlyOnFavicon(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)
	_ = h

	inst, _ := NewDashboardInstance("standalone")
	if hdrs := inst.Headers("/ui/app.js"); len(hdrs) != 0 {
		t.Fatalf("non-favicon route must not get instance header: %v", hdrs)
	}
	if hdrs := inst.Headers(RuntimeIconPath); hdrs[RuntimeInstanceHeader] != "standalone/"+inst.Nonce {
		t.Fatalf("unexpected favicon header: %v", hdrs)
	}
}
