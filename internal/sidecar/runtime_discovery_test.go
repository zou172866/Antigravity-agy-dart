package sidecar

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestRuntimeDiscoveryHostedAndStandaloneVerification(t *testing.T) {
	home := t.TempDir()
	hosted, err := NewDashboardInstance("hosted")
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := NewDashboardInstance("standalone")
	if err != nil {
		t.Fatal(err)
	}

	var reqMu sync.Mutex
	var reqPaths []string
	srvHosted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqMu.Lock()
		reqPaths = append(reqPaths, r.URL.Path)
		reqMu.Unlock()
		for k, v := range hosted.Headers(r.URL.Path) {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("not part of doctor output"))
	}))
	defer srvHosted.Close()

	srvStandalone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqMu.Lock()
		reqPaths = append(reqPaths, r.URL.Path)
		reqMu.Unlock()
		for k, v := range standalone.Headers(r.URL.Path) {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srvStandalone.Close()

	portHosted := srvHosted.Listener.Addr().(*net.TCPAddr).Port
	portStandalone := srvStandalone.Listener.Addr().(*net.TCPAddr).Port

	relHosted := hosted.Register(home, portHosted, home)
	relStandalone := standalone.Register(home, portStandalone, home)
	// Stale/wrong-nonce registration on hosted port must not cause false match when hosted unregisters.
	otherInst, _ := NewDashboardInstance("standalone")
	relWrongNonce := otherInst.Register(home, portHosted, home)
	defer relHosted()
	defer relStandalone()
	defer relWrongNonce()

	rep := InspectDashboardRuntime(context.Background(), home, home, "")
	if rep.Status != "running" || len(rep.Instances) != 2 {
		t.Fatalf("expected running with 2 instances, got %+v", rep)
	}
	reqMu.Lock()
	pathsSnapshot := append([]string(nil), reqPaths...)
	reqMu.Unlock()
	for _, p := range pathsSnapshot {
		if p != RuntimeIconPath {
			t.Fatalf("probed unexpected path %q", p)
		}
	}
	var seenHosted, seenStandalone bool
	for _, inst := range rep.Instances {
		switch inst.Mode {
		case "hosted":
			seenHosted = true
			if inst.URL != PanelEntry {
				t.Fatalf("hosted instance must report PanelEntry, got %+v", inst)
			}
		case "standalone":
			seenStandalone = true
		default:
			t.Fatalf("unexpected instance mode %+v", inst)
		}
	}
	if !seenHosted || !seenStandalone {
		t.Fatalf("expected both hosted and standalone instances, got %+v", rep.Instances)
	}

	relHosted()
	relStandalone()
	repAfter := InspectDashboardRuntime(context.Background(), home, home, "")
	if repAfter.Status != "unverified" || len(repAfter.Instances) != 0 {
		t.Fatalf("wrong nonce on reused port must return unverified/0 instances, got %+v", repAfter)
	}
}

func TestRuntimeDiscoveryNoRedirectHungProbeAndCLISource(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "installed")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	inst, _ := NewDashboardInstance("standalone")

	// Redirect server must NOT be accepted.
	srvRedir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range inst.Headers(r.URL.Path) {
			w.Header().Set(k, v)
		}
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer srvRedir.Close()
	portRedir := srvRedir.Listener.Addr().(*net.TCPAddr).Port
	relRedir := inst.Register(home, portRedir, home)
	defer relRedir()

	repRedir := InspectDashboardRuntime(context.Background(), home, home, "")
	if repRedir.Status != "unverified" || len(repRedir.Instances) != 0 {
		t.Fatalf("redirect probe must not verify, got %+v", repRedir)
	}
	relRedir()

	// Unavailable registry (home is a file) fails open without crashing or claiming running.
	fileHome := filepath.Join(home, "file-home")
	if err := os.WriteFile(fileHome, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if unreg := inst.Register(home, portRedir, fileHome); unreg != nil {
		t.Fatalf("register with file home should return nil")
	}
	if r := InspectDashboardRuntime(context.Background(), home, fileHome, ""); r.Status == "running" {
		t.Fatalf("file home cannot report running: %+v", r)
	}

	// CLI standalone instance separated from plugin targetDir.
	srvCLI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range inst.Headers(r.URL.Path) {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srvCLI.Close()
	portCLI := srvCLI.Listener.Addr().(*net.TCPAddr).Port
	relCLI := inst.Register(home, portCLI, home)
	defer relCLI()

	if rNoCLI := InspectDashboardRuntime(context.Background(), target, home, ""); len(rNoCLI.Instances) != 0 {
		t.Fatalf("plugin target without cliDir should see 0 instances, got %+v", rNoCLI)
	}
	rCLI := InspectDashboardRuntime(context.Background(), target, home, home)
	want := []DashboardRuntimeInstance{{
		Mode:   "standalone",
		Port:   portCLI,
		Source: "cli",
		URL:    "http://127.0.0.1:" + strings.TrimPrefix(strings.TrimPrefix(srvCLI.URL, "http://127.0.0.1:"), "http://localhost:") + "/",
	}}
	if !reflect.DeepEqual(rCLI.Instances, want) {
		t.Fatalf("CLI discovery mismatch:\ngot:  %+v\nwant: %+v", rCLI.Instances, want)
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
