package sidecar

import (
	"encoding/json"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
)

func envSliceToMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// islandReportEnv names the file a re-executed test binary writes its launch
// report to. launchCompanionProcess starts os.Executable(), which under
// "go test" is the test binary itself.
const (
	islandReportEnv    = "AGY_DART_TEST_ISLAND_REPORT"
	islandHoldFileEnv  = "AGY_DART_TEST_ISLAND_HOLD_FILE"
	islandCountFileEnv = "AGY_DART_TEST_ISLAND_COUNT_FILE"
)

type islandLaunchReport struct {
	Args []string
	Env  map[string]string
}

// TestMain stands in for "agy-dart island" when the launcher under test
// starts this binary, and stops such a child from running the suite again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "island" {
		os.Exit(reportIslandLaunch(os.Getenv(islandReportEnv)))
	}
	os.Exit(m.Run())
}

func reportIslandLaunch(path string) int {
	if countPath := os.Getenv(islandCountFileEnv); countPath != "" {
		if f, err := os.OpenFile(countPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.WriteString("1\n")
			_ = f.Close()
		}
	}
	if path != "" {
		rep := islandLaunchReport{Args: os.Args[1:], Env: map[string]string{}}
		for k, v := range envSliceToMap(os.Environ()) {
			if strings.HasPrefix(k, "AGY_DART_ISLAND_") {
				rep.Env[k] = v
			}
		}
		raw, err := json.Marshal(rep)
		if err == nil {
			err = os.WriteFile(path+".tmp", raw, 0o600)
		}
		if err == nil {
			err = os.Rename(path+".tmp", path)
		}
		if err != nil {
			return 1
		}
	}
	if holdPath := os.Getenv(islandHoldFileEnv); holdPath != "" {
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			if _, err := os.Stat(holdPath); os.IsNotExist(err) {
				break
			}
		}
	}
	if path == "" && os.Getenv(islandHoldFileEnv) == "" {
		return 1
	}
	return 0
}

// islandConfigKeys returns the AGY_DART_ISLAND_* variables that
// internal/islandwin/config.go really reads. The file is parsed as text
// because sidecar and islandwin share a layer and must not import each other.
func islandConfigKeys(t *testing.T) map[string]bool {
	t.Helper()
	path := filepath.Join("..", "islandwin", "config.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	names := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(Env\w+)\s*=\s*"(AGY_DART_ISLAND_[A-Z0-9_]+)"`).FindAllStringSubmatch(string(raw), -1) {
		names[m[1]] = m[2]
	}
	keys := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bget\((Env\w+)\)`).FindAllStringSubmatch(string(raw), -1) {
		if names[m[1]] == "" {
			t.Fatalf("%s reads %s but does not define it", path, m[1])
		}
		keys[names[m[1]]] = true
	}
	if len(keys) == 0 {
		t.Fatalf("failed to extract AGY_DART_ISLAND_* keys from %s", path)
	}
	return keys
}

func TestBuildWindowsIslandEnv_MatchesIslandConfigContract(t *testing.T) {
	islandKeys := islandConfigKeys(t)

	st := PopoutStatus{
		AlwaysOnTop: true,
		Theme:       "mocha",
		Palette:     "sakura",
		Lang:        "zh",
		ShowQuota:   true,
		HostOnly:    true,
		AutoLaunch:  false,
	}
	env := buildWindowsIslandEnv("http://127.0.0.1:43210/", "tok-secret-123", st, PopoutRequest{}, 4242)
	emitted := envSliceToMap(env)

	for k := range emitted {
		if !islandKeys[k] {
			t.Errorf("buildWindowsIslandEnv emitted key %q not read by internal/islandwin/config.go", k)
		}
	}
	if emitted["AGY_DART_ISLAND_API_BASE"] != "http://127.0.0.1:43210" {
		t.Errorf("AGY_DART_ISLAND_API_BASE = %q, want http://127.0.0.1:43210", emitted["AGY_DART_ISLAND_API_BASE"])
	}
	if emitted["AGY_DART_ISLAND_TOKEN"] != "tok-secret-123" {
		t.Errorf("AGY_DART_ISLAND_TOKEN = %q", emitted["AGY_DART_ISLAND_TOKEN"])
	}
	if _, bad := emitted["AGY_DART_ISLAND_URL"]; bad {
		t.Errorf("the Windows island must not use AGY_DART_ISLAND_URL; it reads AGY_DART_ISLAND_API_BASE")
	}
	if emitted["AGY_DART_ISLAND_PARENT_PID"] != "4242" {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want 4242", emitted["AGY_DART_ISLAND_PARENT_PID"])
	}
}

// TestNativeWindowsIslandSupported_MatchesBuildConstraint keeps the launcher
// in step with the platforms internal/islandwin compiles the real island for.
func TestNativeWindowsIslandSupported_MatchesBuildConstraint(t *testing.T) {
	path := filepath.Join("..", "islandwin", "run_windows.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	expr, err := constraint.Parse(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse build constraint of %s: %v", path, err)
	}
	for _, tc := range []struct {
		goos, goarch string
		want         bool
	}{
		{"windows", "amd64", true},
		{"windows", "arm64", true},
		{"windows", "386", false},
		{"linux", "amd64", false},
		{"darwin", "arm64", false},
	} {
		if got := nativeWindowsIslandSupported(tc.goos, tc.goarch); got != tc.want {
			t.Errorf("nativeWindowsIslandSupported(%s, %s) = %v, want %v", tc.goos, tc.goarch, got, tc.want)
		}
		if built := expr.Eval(func(tag string) bool { return tag == tc.goos || tag == tc.goarch }); built != tc.want {
			t.Errorf("%s is built for %s/%s = %v, want %v", path, tc.goos, tc.goarch, built, tc.want)
		}
	}
}

// TestPopoutLauncherNeverDownloads pins that opening the island needs no
// network: the launcher may not reach the updater or any HTTP client.
func TestPopoutLauncherNeverDownloads(t *testing.T) {
	files, err := filepath.Glob("popout*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob popout*.go: %v %v", files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, raw, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "agy-dart/internal/update" {
				t.Errorf("%s imports %s", name, p)
			}
		}
		if m := regexp.MustCompile(`http\.(Get|Post|Client|DefaultClient|NewRequest)\b`).Find(raw); m != nil {
			t.Errorf("%s uses %s", name, m)
		}
	}
}

// TestPopoutOpenLaunchesOwnIslandSubcommand drives the real "open" action and
// inspects the process it starts (this test binary, see TestMain).
func TestPopoutOpenLaunchesOwnIslandSubcommand(t *testing.T) {
	if !nativeWindowsIslandSupported(runtime.GOOS, runtime.GOARCH) {
		t.Skip("the built-in island supports only windows/amd64 and windows/arm64")
	}
	const base, token = "http://127.0.0.1:43210", "tok-secret-123"
	report := filepath.Join(t.TempDir(), "island.json")
	t.Setenv(islandReportEnv, report)
	home := t.TempDir()
	m := NewPopoutManager(config.MapEnv{Vars: map[string]string{"HOME": home, "USERPROFILE": home}}, ModeStandalone, base, token, nil)

	st := m.Handle(t.Context(), PopoutRequest{Action: "open"})
	if !st.OK || st.Browser != "native-island-win" || st.Mode != "island" {
		t.Fatalf("open = %+v, want ok with browser native-island-win in island mode", st)
	}

	var raw []byte
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if raw, err = os.ReadFile(report); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the launched island never reported: %v", err)
		}
	}
	var rep islandLaunchReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Args, []string{"island"}) {
		t.Errorf("child argv = %q, want only \"island\"", rep.Args)
	}
	if rep.Env["AGY_DART_ISLAND_API_BASE"] != base || rep.Env["AGY_DART_ISLAND_TOKEN"] != token {
		t.Errorf("child environment lacks the API base or token: %v", rep.Env)
	}
	if want := strconv.Itoa(os.Getpid()); rep.Env["AGY_DART_ISLAND_PARENT_PID"] != want {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want %s", rep.Env["AGY_DART_ISLAND_PARENT_PID"], want)
	}
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 {
		t.Errorf("launching wrote %v into the home directory (err %v)", left, err)
	}
}

func TestBuildMacOSIslandEnv_MatchesJXAContract(t *testing.T) {
	jxaPath := filepath.Join("..", "..", "sidecars", "dashboard", "popout-island-mac.js")
	raw, err := os.ReadFile(jxaPath)
	if err != nil {
		t.Fatalf("read %s: %v", jxaPath, err)
	}
	re := regexp.MustCompile(`readEnv\("(AGY_DART_ISLAND_[A-Z0-9_]+)"`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	jxaKeys := make(map[string]bool, len(matches))
	for _, m := range matches {
		jxaKeys[m[1]] = true
	}
	if len(jxaKeys) == 0 {
		t.Fatalf("failed to extract AGY_DART_ISLAND_* keys from %s", jxaPath)
	}

	st := PopoutStatus{
		AlwaysOnTop: true,
		Theme:       "light",
		Palette:     "macaron",
		Lang:        "en",
		HostOnly:    false,
	}
	env := buildMacOSIslandEnv("http://127.0.0.1:54321/", st, PopoutRequest{}, 7777)
	emitted := envSliceToMap(env)

	for k := range emitted {
		if !jxaKeys[k] {
			t.Errorf("buildMacOSIslandEnv emitted key %q not read by sidecars/dashboard/popout-island-mac.js", k)
		}
	}
	if _, hasTok := emitted["AGY_DART_ISLAND_TOKEN"]; hasTok {
		t.Errorf("buildMacOSIslandEnv must not emit unused AGY_DART_ISLAND_TOKEN")
	}
	u := emitted["AGY_DART_ISLAND_URL"]
	if !strings.HasPrefix(u, "http://127.0.0.1:54321/?") || !strings.Contains(u, "frameless=1") || !strings.Contains(u, "popout=1") {
		t.Errorf("unexpected macOS AGY_DART_ISLAND_URL = %q", u)
	}
	if strings.Contains(u, "token=") {
		t.Errorf("AGY_DART_ISLAND_URL must not embed ?token= (causes api-client sidecar-app misclassification): %q", u)
	}
	if strings.Contains(u, "lang=") {
		t.Errorf("AGY_DART_ISLAND_URL must not bake default ?lang= when request does not override it: %q", u)
	}
	overrideEnv := envSliceToMap(buildMacOSIslandEnv("http://127.0.0.1:54321/", st, PopoutRequest{Lang: "zh"}, 7777))
	if !strings.Contains(overrideEnv["AGY_DART_ISLAND_URL"], "lang=zh") {
		t.Errorf("expected explicit PopoutRequest.Lang=zh in URL, got %q", overrideEnv["AGY_DART_ISLAND_URL"])
	}
	if emitted["AGY_DART_ISLAND_HOST_ONLY"] != "0" {
		t.Errorf("AGY_DART_ISLAND_HOST_ONLY = %q, want 0", emitted["AGY_DART_ISLAND_HOST_ONLY"])
	}
	if emitted["AGY_DART_ISLAND_PARENT_PID"] != "7777" {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want 7777", emitted["AGY_DART_ISLAND_PARENT_PID"])
	}
}

func TestWriteTempMacOSIslandScript_ExclusivePrivateAndCleanup(t *testing.T) {
	payload := []byte("// test-island-script\n")
	p1, c1, err := writeTempMacOSIslandScript(payload)
	if err != nil {
		t.Fatalf("first writeTempMacOSIslandScript: %v", err)
	}
	defer c1()
	p2, c2, err := writeTempMacOSIslandScript(payload)
	if err != nil {
		t.Fatalf("second writeTempMacOSIslandScript: %v", err)
	}
	defer c2()
	if p1 == p2 {
		t.Fatalf("expected distinct unpredictable script paths, both were %q", p1)
	}
	predictable := filepath.Join(os.TempDir(), "agy-dart-island-"+strconv.Itoa(os.Getpid())+".js")
	if p1 == predictable || p2 == predictable {
		t.Fatalf("temp script path must not match predictable pid path %q", predictable)
	}
	info, err := os.Stat(p1)
	if err != nil {
		t.Fatalf("stat %s: %v", p1, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("temp script mode = %o, want 0600", info.Mode().Perm())
	}
	got, err := os.ReadFile(p1)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("temp script content = %q (err=%v), want %q", got, err, payload)
	}
	c1()
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("expected cleanup to remove %s, stat err=%v", p1, err)
	}
}

func TestPageAndAssetResponsesSetReferrerPolicyNoReferrer(t *testing.T) {
	h, _, _, _ := newTestSetup(t, ModeStandalone, "tok-ref-policy-test")
	for _, path := range []string{"/", "/preload.js", "/ui/favicon.svg"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Fatalf("GET %s: Referrer-Policy=%q, want no-referrer", path, got)
		}
	}
}

func TestReportIslandLaunchEmptyPathDoesNotWriteTmp(t *testing.T) {
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	if rc := reportIslandLaunch(""); rc != 1 {
		t.Fatalf("reportIslandLaunch(\"\") = %d, want 1", rc)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("reportIslandLaunch(\"\") created stray files: %v", entries)
	}
}

func TestBoundedStderrBuffer(t *testing.T) {
	b := &boundedStderrBuffer{limit: 16}
	n, err := b.Write([]byte("  hello world  "))
	if err != nil || n != 15 {
		t.Fatalf("Write() = (%d, %v), want (15, nil)", n, err)
	}
	if got := b.String(); got != "hello world" {
		t.Fatalf("String() = %q, want %q", got, "hello world")
	}

	n, err = b.Write([]byte("0123456789"))
	if err != nil || n != 10 {
		t.Fatalf("second Write() = (%d, %v), want (10, nil)", n, err)
	}
	if got := b.String(); !strings.HasSuffix(got, "(truncated)") || len(b.buf) != 16 {
		t.Fatalf("expected truncated buffer of len 16, got len=%d str=%q", len(b.buf), got)
	}

	// Subsequent writes continue reporting full byte count without overflowing.
	n, err = b.Write([]byte("more"))
	if err != nil || n != 4 || len(b.buf) != 16 {
		t.Fatalf("third Write() = (%d, %v) len=%d, want (4, nil) len=16", n, err, len(b.buf))
	}

	zero := &boundedStderrBuffer{limit: 0}
	if n, err := zero.Write([]byte("ignored")); err != nil || n != 7 || zero.String() != "" {
		t.Fatalf("zero-limit Write() = (%d, %v) str=%q", n, err, zero.String())
	}
}

func TestMergeWindowsIslandEnvStripsDemoAndDeduplicates(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"AGY_DART_ISLAND_DEMO=1",
		"agy_dart_island_demo_dump_dir=/tmp/dump",
		"AGY_DART_ISLAND_SMOKE_EXIT_MS=200",
		"AGY_DART_ISLAND_CONV_ID=stale-conv",
		"agy_dart_island_token=old-token",
		"AGY_DART_ISLAND_MUTEX_SUFFIX=-e2e-123",
		"AGY_DART_ISLAND_LOG_PATH=/tmp/island.log",
	}
	override := []string{
		"AGY_DART_ISLAND_API_BASE=http://127.0.0.1:1234",
		"AGY_DART_ISLAND_TOKEN=new-token",
	}
	got := mergeWindowsIslandEnv(base, override)
	m := envSliceToMap(got)
	for _, stripped := range []string{
		"AGY_DART_ISLAND_DEMO",
		"agy_dart_island_demo_dump_dir",
		"AGY_DART_ISLAND_SMOKE_EXIT_MS",
		"AGY_DART_ISLAND_CONV_ID",
		"agy_dart_island_token",
	} {
		if _, exists := m[stripped]; exists {
			t.Fatalf("expected %q to be stripped/replaced, got env=%v", stripped, got)
		}
	}
	if m["AGY_DART_ISLAND_TOKEN"] != "new-token" || m["AGY_DART_ISLAND_API_BASE"] != "http://127.0.0.1:1234" {
		t.Fatalf("override missing: %v", m)
	}
	if m["AGY_DART_ISLAND_MUTEX_SUFFIX"] != "-e2e-123" || m["AGY_DART_ISLAND_LOG_PATH"] != "/tmp/island.log" {
		t.Fatalf("E2E isolation vars must be preserved: %v", m)
	}
	tokenCount := 0
	for _, kv := range got {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "AGY_DART_ISLAND_TOKEN") {
			tokenCount++
		}
	}
	if tokenCount != 1 {
		t.Fatalf("expected 1 AGY_DART_ISLAND_TOKEN entry, got %d in %v", tokenCount, got)
	}
}

func TestPopoutCloseClearsSidecarAppStateAndUnknownActionNoMutation(t *testing.T) {
	pm := NewPopoutManager(config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}, ModeSidecarApp, "", "", func(tok string) http.Handler {
		return http.NewServeMux()
	})
	st1 := pm.Handle(t.Context(), PopoutRequest{Action: "open"})
	if !st1.OK || st1.PopoutURL == "" {
		t.Fatalf("first open failed: %+v", st1)
	}
	pm.Close()
	stClosed := pm.Status()
	if stClosed.PopoutURL != "" {
		t.Fatalf("Close() in sidecar-app mode left stale PopoutURL=%q", stClosed.PopoutURL)
	}
	st2 := pm.Handle(t.Context(), PopoutRequest{Action: "open"})
	if !st2.OK || st2.PopoutURL == "" {
		t.Fatalf("reopen after Close() failed: %+v", st2)
	}
	pm.Close()

	tru := true
	bad := pm.Handle(t.Context(), PopoutRequest{Action: "bogus", AlwaysOnTop: &tru})
	if bad.OK || pm.Status().AlwaysOnTop {
		t.Fatalf("unknown action must fail without mutating AlwaysOnTop: bad=%+v status=%+v", bad, pm.Status())
	}
}

func TestPopoutSingletonLockExitCallbackAndLangSync(t *testing.T) {
	if !nativeWindowsIslandSupported(runtime.GOOS, runtime.GOARCH) {
		t.Skip("the built-in island supports only windows/amd64 and windows/arm64")
	}
	const base, token = "http://127.0.0.1:43210", "tok-singleton-123"
	tmp := t.TempDir()
	report := filepath.Join(tmp, "island.json")
	holdFile := filepath.Join(tmp, "hold.lock")
	countFile := filepath.Join(tmp, "count.txt")
	if err := os.WriteFile(holdFile, []byte("hold"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(holdFile) })

	t.Setenv(islandReportEnv, report)
	t.Setenv(islandHoldFileEnv, holdFile)
	t.Setenv(islandCountFileEnv, countFile)

	home := t.TempDir()
	m := NewPopoutManager(config.MapEnv{Vars: map[string]string{"HOME": home, "USERPROFILE": home}}, ModeStandalone, base, token, nil)
	t.Cleanup(m.Close)

	// Default status with no configured lang must NOT force "en".
	initStatus := m.Status()
	if initStatus.Lang == "en" {
		t.Fatalf("unconfigured PopoutManager.Status().Lang = %q, must not force default 'en'", initStatus.Lang)
	}

	toMap := func(st PopoutStatus) map[string]any {
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1st open with explicit lang="zh": launches 1 child with AGY_DART_ISLAND_LANG=zh and reports open=true.
	st1 := m.Handle(t.Context(), PopoutRequest{Action: "open", Lang: "zh"})
	m1 := toMap(st1)
	if !st1.OK || m1["open"] != true || st1.Lang != "zh" {
		t.Fatalf("first open = %+v (json=%v), want ok=true open=true lang=zh", st1, m1)
	}
	var raw []byte
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if raw, err = os.ReadFile(report); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("launched island never reported: %v", err)
		}
	}
	var rep islandLaunchReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Env["AGY_DART_ISLAND_LANG"] != "zh" {
		t.Fatalf("AGY_DART_ISLAND_LANG = %q, want zh", rep.Env["AGY_DART_ISLAND_LANG"])
	}

	// 2nd open while child is alive: must NOT spawn a 2nd process; must bump focusSeq and report focusedExisting=true.
	st2 := m.Handle(t.Context(), PopoutRequest{Action: "open", Lang: "zh"})
	m2 := toMap(st2)
	if !st2.OK || m2["open"] != true || m2["focusedExisting"] != true || st2.FocusSeq != 1 {
		t.Fatalf("second open while running = %+v (json=%v), want open=true focusedExisting=true focusSeq=1", st2, m2)
	}
	time.Sleep(120 * time.Millisecond)
	countBytes, _ := os.ReadFile(countFile)
	if lines := strings.Fields(string(countBytes)); len(lines) != 1 {
		t.Fatalf("second open spawned duplicate instance(s): launch count=%d (%q)", len(lines), string(countBytes))
	}

	// Release child to simulate user closing the island: exit callback must clear open/mode/browser.
	if err := os.Remove(holdFile); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		cur := m.Status()
		cm := toMap(cur)
		if cm["open"] == false && cur.Mode == "" && cur.Browser == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("exit callback never cleared popout status: %+v (json=%v)", cur, cm)
		}
	}

	// 3rd open after exit: spawns a fresh child cleanly (focusedExisting=false/omitted, launch count becomes 2).
	if err := os.WriteFile(holdFile, []byte("hold2"), 0o600); err != nil {
		t.Fatal(err)
	}
	st3 := m.Handle(t.Context(), PopoutRequest{Action: "open", Lang: "zh"})
	m3 := toMap(st3)
	if !st3.OK || m3["open"] != true || m3["focusedExisting"] == true {
		t.Fatalf("reopen after close = %+v (json=%v), want open=true and not focusedExisting", st3, m3)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(countFile)
		if len(strings.Fields(string(b))) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reopen did not launch second process, count=%q", string(b))
		}
	}
}
