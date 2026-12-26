package sidecar

import (
	"encoding/json"
	"go/build/constraint"
	"go/parser"
	"go/token"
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
const islandReportEnv = "AGY_DART_TEST_ISLAND_REPORT"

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
	if path == "" {
		return 1
	}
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
	env := buildMacOSIslandEnv("http://127.0.0.1:54321/", "tok-mac-999", st, PopoutRequest{}, 7777)
	emitted := envSliceToMap(env)

	for k := range emitted {
		if !jxaKeys[k] {
			t.Errorf("buildMacOSIslandEnv emitted key %q not read by sidecars/dashboard/popout-island-mac.js", k)
		}
	}
	u := emitted["AGY_DART_ISLAND_URL"]
	if !strings.HasPrefix(u, "http://127.0.0.1:54321/?") || !strings.Contains(u, "frameless=1") || !strings.Contains(u, "popout=1") {
		t.Errorf("unexpected macOS AGY_DART_ISLAND_URL = %q", u)
	}
	if emitted["AGY_DART_ISLAND_HOST_ONLY"] != "0" {
		t.Errorf("AGY_DART_ISLAND_HOST_ONLY = %q, want 0", emitted["AGY_DART_ISLAND_HOST_ONLY"])
	}
	if emitted["AGY_DART_ISLAND_PARENT_PID"] != "7777" {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want 7777", emitted["AGY_DART_ISLAND_PARENT_PID"])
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
