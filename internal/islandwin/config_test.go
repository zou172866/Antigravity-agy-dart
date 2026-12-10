package islandwin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// TestLoopbackValidation ports TestLoopbackValidation from
// native/island-win/tests/unit_tests.cpp.
func TestLoopbackValidation(t *testing.T) {
	accept := []struct {
		raw  string
		host string
		port uint16
	}{
		{"http://127.0.0.1:18765", "127.0.0.1", 18765},
		{"http://127.0.0.1:8080/", "127.0.0.1", 8080},
		{"http://LOCALHOST:3000", "localhost", 3000},
		{"http://[::1]:65535", "::1", 65535},
	}
	for _, tc := range accept {
		host, port, ok := ParseSafeLoopbackBase(tc.raw)
		if !ok || host != tc.host || port != tc.port {
			t.Errorf("ParseSafeLoopbackBase(%q) = (%q, %d, %v), want (%q, %d, true)", tc.raw, host, port, ok, tc.host, tc.port)
		}
	}

	// Must reject invalid schemes, non-loopback hosts, missing/out-of-range ports, paths, userinfo.
	reject := []string{
		"",
		"https://127.0.0.1:8080",
		"https://evil.example:443",
		"http://127.0.0.2:8080",
		"http://127.0.0.1.evil.com:8080",
		"http://127.0.0.1:0",
		"http://127.0.0.1:65536",
		"http://127.0.0.1",
		"http://user@127.0.0.1:8080",
		"http://127.0.0.1:8080/api",
		"http://127.0.0.1:8080?x=1",
	}
	for _, raw := range reject {
		host, port, ok := ParseSafeLoopbackBase(raw)
		if ok || host != "" || port != 0 {
			t.Errorf("ParseSafeLoopbackBase(%q) = (%q, %d, %v), want rejection", raw, host, port, ok)
		}
	}
}

// TestLogAndDirPathValidation ports TestLogAndDirPathValidation from
// native/island-win/tests/unit_tests.cpp.
func TestLogAndDirPathValidation(t *testing.T) {
	const fbDir = `C:\TempFallback`
	const fbExpected = `C:\TempFallback\agy-dart-island-crash.log`

	logCases := []struct{ raw, want string }{
		{"", fbExpected},
		{`\\server\share\x.log`, fbExpected},
		{"//server/share/x.log", fbExpected},
		{`C:\safe\..\escape.log`, fbExpected},
		{`relative\crash.log`, fbExpected},
		{"C:\\dir\\bad\n.log", fbExpected},
		{strings.Repeat("a", 600), fbExpected},
		{`C:\Users\test\island.log`, `C:\Users\test\island.log`},
	}
	for _, tc := range logCases {
		if got := ResolveSafeCrashLogPath(tc.raw, fbDir); got != tc.want {
			t.Errorf("ResolveSafeCrashLogPath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if got, ok := ValidateSafeLocalDirPath(`C:\Temp\dump_dir\`); !ok || got != `C:\Temp\dump_dir` {
		t.Errorf("ValidateSafeLocalDirPath(dump_dir) = (%q, %v)", got, ok)
	}
	for _, raw := range []string{`\\unc\share`, `C:\Temp\..\evil`, `relative\dir`} {
		if got, ok := ValidateSafeLocalDirPath(raw); ok || got != "" {
			t.Errorf("ValidateSafeLocalDirPath(%q) = (%q, %v), want rejection", raw, got, ok)
		}
	}

	smoke := []struct {
		raw  string
		want int
	}{
		{"1200", 1200}, {"200", 200}, {"30000", 30000},
		{"199", 0}, {"30001", 0}, {"abc", 0},
	}
	for _, tc := range smoke {
		if got := ParseSmokeExitMs(tc.raw); got != tc.want {
			t.Errorf("ParseSmokeExitMs(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}

	// Mutex suffix sanitization (^[A-Za-z0-9_-]{1,32}$).
	if got := SanitizeMutexSuffix("bench_01"); got != "bench_01" {
		t.Errorf("SanitizeMutexSuffix(bench_01) = %q", got)
	}
	if got := SanitizeMutexSuffix("  ci-Run_9  "); got != "ci-Run_9" {
		t.Errorf("SanitizeMutexSuffix(padded) = %q", got)
	}
	if got := SanitizeMutexSuffix(strings.Repeat("x", 32)); len(got) != 32 {
		t.Errorf("SanitizeMutexSuffix(32x) len = %d, want 32", len(got))
	}
	for _, raw := range []string{strings.Repeat("x", 33), "", "   ", "..", `a\b`, "a/b", `Global\x`, "bad space", "semi;col"} {
		if got := SanitizeMutexSuffix(raw); got != "" {
			t.Errorf("SanitizeMutexSuffix(%q) = %q, want empty", raw, got)
		}
	}

	mutexCases := []struct {
		demo   bool
		suffix string
		want   string
	}{
		{false, "", `Local\AgyDartCompanionIsland`},
		{true, "", `Local\AgyDartCompanionIslandDemo`},
		{false, "stress_1", `Local\AgyDartCompanionIsland_stress_1`},
		{true, "stress-2", `Local\AgyDartCompanionIslandDemo_stress-2`},
		{false, `..\evil`, `Local\AgyDartCompanionIsland`},
		{true, strings.Repeat("z", 33), `Local\AgyDartCompanionIslandDemo`},
	}
	for _, tc := range mutexCases {
		if got := BuildSingleInstanceMutexName(tc.demo, tc.suffix); got != tc.want {
			t.Errorf("BuildSingleInstanceMutexName(%v, %q) = %q, want %q", tc.demo, tc.suffix, got, tc.want)
		}
	}
}

// TestHostProcessImagePath ports TestHostProcessImagePath from
// native/island-win/tests/unit_tests.cpp.
func TestHostProcessImagePath(t *testing.T) {
	hosts := []string{
		`C:\Program Files\Antigravity\Antigravity.exe`,
		"C:/Apps/Antigravity IDE.exe",
		`D:\Bin\antigravity-ide.exe`,
		`D:\Bin\antigravity-desktop.exe`,
		`C:\Users\x\AppData\Local\Antigravity\electron.exe`,
		`C:\Program Files\Antigravity IDE\Electron.exe`,
	}
	for _, p := range hosts {
		if !IsHostProcessImagePath(p) {
			t.Errorf("IsHostProcessImagePath(%q) = false, want true", p)
		}
	}
	others := []string{
		"",
		`C:\Program Files\OtherApp\electron.exe`,
		`C:\Windows\System32\notepad.exe`,
		`C:\Program Files\Code\Code.exe`,
	}
	for _, p := range others {
		if IsHostProcessImagePath(p) {
			t.Errorf("IsHostProcessImagePath(%q) = true, want false", p)
		}
	}
}

func TestEnvNamesContract(t *testing.T) {
	if len(EnvNames) != 16 {
		t.Fatalf("EnvNames has %d entries, want 16", len(EnvNames))
	}
	seen := map[string]bool{}
	for _, n := range EnvNames {
		if !strings.HasPrefix(n, "AGY_DART_ISLAND_") || seen[n] {
			t.Errorf("bad or duplicate env name %q", n)
		}
		seen[n] = true
	}
}

func mapEnv(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadConfigFromEnvDefaults(t *testing.T) {
	cfg := LoadConfigFromEnv(nil, mapEnv(nil))
	if cfg.APIBase != "" || cfg.APIHost != "" || cfg.APIPort != 0 || cfg.APIToken != "" {
		t.Errorf("unexpected API fields: %+v", cfg)
	}
	if cfg.InitTheme != "light" || cfg.InitPalette != "macaron" || cfg.InitLang != "zh" {
		t.Errorf("unexpected appearance defaults: %+v", cfg)
	}
	if !cfg.InitPin || !cfg.InitShowQuota || !cfg.InitHostOnly || cfg.InitAutoLaunch {
		t.Errorf("unexpected flag defaults: %+v", cfg)
	}
	if cfg.IsDemoMode || cfg.ParentPID != 0 || cfg.SmokeExitMs != 0 || cfg.DemoDumpDir != "" || cfg.MutexSuffix != "" {
		t.Errorf("unexpected demo/pid defaults: %+v", cfg)
	}
	if cfg.DockPosition != "top-center" {
		t.Errorf("DockPosition = %q, want top-center", cfg.DockPosition)
	}
	if !strings.HasSuffix(cfg.CrashLogPath, CrashLogFileName) {
		t.Errorf("CrashLogPath = %q, want temp fallback", cfg.CrashLogPath)
	}
}

func TestLoadConfigFromEnvValues(t *testing.T) {
	longConv := strings.Repeat("c", 200)
	cfg := LoadConfigFromEnv([]string{"agy-dart.exe", " --DOCK=Top-Right "}, mapEnv(map[string]string{
		EnvAPIBase:     " http://127.0.0.1:18765// ",
		EnvToken:       "  tok-123  ",
		EnvTheme:       "MOCHA",
		EnvPalette:     " Candy ",
		EnvLang:        "EN",
		EnvPin:         "0",
		EnvShowQuota:   " 0 ",
		EnvHostOnly:    "0",
		EnvAutoLaunch:  "1",
		EnvConvID:      longConv,
		EnvParentPID:   "4242",
		EnvLogPath:     `C:\Logs\island.log`,
		EnvMutexSuffix: "ci_1",
	}))
	if cfg.APIBase != "http://127.0.0.1:18765" || cfg.APIHost != "127.0.0.1" || cfg.APIPort != 18765 {
		t.Errorf("API fields = %q %q %d", cfg.APIBase, cfg.APIHost, cfg.APIPort)
	}
	if cfg.APIToken != "tok-123" {
		t.Errorf("APIToken = %q", cfg.APIToken)
	}
	if cfg.InitTheme != "mocha" || cfg.InitPalette != "candy" || cfg.InitLang != "en" {
		t.Errorf("appearance = %q %q %q", cfg.InitTheme, cfg.InitPalette, cfg.InitLang)
	}
	if cfg.InitPin || cfg.InitShowQuota || cfg.InitHostOnly || !cfg.InitAutoLaunch {
		t.Errorf("flags = %+v", cfg)
	}
	if cfg.InitConvID != longConv[:128] {
		t.Errorf("InitConvID len = %d, want 128", len(cfg.InitConvID))
	}
	if cfg.ParentPID != 4242 {
		t.Errorf("ParentPID = %d", cfg.ParentPID)
	}
	if cfg.CrashLogPath != `C:\Logs\island.log` {
		t.Errorf("CrashLogPath = %q", cfg.CrashLogPath)
	}
	if cfg.MutexSuffix != "ci_1" {
		t.Errorf("MutexSuffix = %q", cfg.MutexSuffix)
	}
	if cfg.DockPosition != "top-right" {
		t.Errorf("DockPosition = %q, want top-right", cfg.DockPosition)
	}
}

func TestLoadConfigFromEnvUTF8TruncationAndFallbackSep(t *testing.T) {
	// 126 ASCII bytes + 3-byte '中' straddles byte 128; must drop the partial rune.
	straddle := strings.Repeat("a", 126) + "中b"
	cfg := LoadConfigFromEnv(nil, mapEnv(map[string]string{EnvConvID: straddle}))
	if !utf8.ValidString(cfg.InitConvID) {
		t.Fatalf("InitConvID is not valid UTF-8: %q", cfg.InitConvID)
	}
	if len(cfg.InitConvID) != 126 || cfg.InitConvID != strings.Repeat("a", 126) {
		t.Errorf("straddling InitConvID = len %d (%q), want 126 ASCII bytes", len(cfg.InitConvID), cfg.InitConvID)
	}

	// 125 ASCII bytes + 3-byte '中' == exact 128 bytes; must keep the rune intact.
	exact := strings.Repeat("a", 125) + "中z"
	cfgExact := LoadConfigFromEnv(nil, mapEnv(map[string]string{EnvConvID: exact}))
	if !utf8.ValidString(cfgExact.InitConvID) || len(cfgExact.InitConvID) != 128 || cfgExact.InitConvID != strings.Repeat("a", 125)+"中" {
		t.Errorf("exact-128 InitConvID = len %d (%q)", len(cfgExact.InitConvID), cfgExact.InitConvID)
	}

	// POSIX fallbackDir uses '/' instead of mixing '\', while Windows keeps '\'.
	if got := ResolveSafeCrashLogPath("", "/tmp"); got != "/tmp/"+CrashLogFileName {
		t.Errorf("POSIX fallback = %q, want /tmp/%s", got, CrashLogFileName)
	}
	if got := ResolveSafeCrashLogPath("", `C:\TempFallback`); got != `C:\TempFallback\`+CrashLogFileName {
		t.Errorf("Windows fallback = %q", got)
	}
}

func TestLoadConfigFromEnvInvalidFallsBack(t *testing.T) {
	cfg := LoadConfigFromEnv([]string{"--dock=bottom", "--token=x"}, mapEnv(map[string]string{
		EnvAPIBase:     "https://evil.example:443",
		EnvTheme:       "dark",
		EnvPalette:     "neon",
		EnvLang:        "fr",
		EnvAutoLaunch:  "yes",
		EnvParentPID:   "1",
		EnvLogPath:     `\\server\share\x.log`,
		EnvMutexSuffix: `..\evil`,
	}))
	if cfg.APIBase != "https://evil.example:443" || cfg.APIHost != "" || cfg.APIPort != 0 {
		t.Errorf("untrusted API base must keep raw value but no host/port: %q %q %d", cfg.APIBase, cfg.APIHost, cfg.APIPort)
	}
	if cfg.InitTheme != "light" || cfg.InitPalette != "macaron" || cfg.InitLang != "zh" || cfg.InitAutoLaunch {
		t.Errorf("invalid values must fall back: %+v", cfg)
	}
	if cfg.ParentPID != 0 {
		t.Errorf("ParentPID = %d, want 0 for pid 1", cfg.ParentPID)
	}
	if !strings.HasSuffix(cfg.CrashLogPath, CrashLogFileName) {
		t.Errorf("CrashLogPath = %q, want fallback", cfg.CrashLogPath)
	}
	if cfg.MutexSuffix != "" || cfg.DockPosition != "top-center" {
		t.Errorf("MutexSuffix=%q DockPosition=%q", cfg.MutexSuffix, cfg.DockPosition)
	}

	for _, pid := range []string{"4294967296", "12345678901", "12a", "-5"} {
		if got := LoadConfigFromEnv(nil, mapEnv(map[string]string{EnvParentPID: pid})).ParentPID; got != 0 {
			t.Errorf("ParentPID(%q) = %d, want 0", pid, got)
		}
	}
	if got := LoadConfigFromEnv(nil, mapEnv(map[string]string{EnvParentPID: "4294967295"})).ParentPID; got != 0xFFFFFFFF {
		t.Errorf("ParentPID(max) = %d", got)
	}
}

func TestLoadConfigFromEnvDemoHooksIsolated(t *testing.T) {
	hooks := map[string]string{
		EnvSmokeExitMs: "1200",
		EnvDemoDumpDir: `C:\Temp\dump\`,
	}
	cfg := LoadConfigFromEnv(nil, mapEnv(hooks))
	if cfg.IsDemoMode || cfg.SmokeExitMs != 0 || cfg.DemoDumpDir != "" {
		t.Errorf("demo hooks must be ignored without %s=1: %+v", EnvDemo, cfg)
	}

	hooks[EnvDemo] = "1"
	cfg = LoadConfigFromEnv(nil, mapEnv(hooks))
	if !cfg.IsDemoMode || cfg.SmokeExitMs != 1200 || cfg.DemoDumpDir != `C:\Temp\dump` {
		t.Errorf("demo hooks not applied: %+v", cfg)
	}

	hooks[EnvDemoDumpDir] = `C:\Temp\..\evil`
	hooks[EnvSmokeExitMs] = "50"
	cfg = LoadConfigFromEnv(nil, mapEnv(hooks))
	if cfg.SmokeExitMs != 0 || cfg.DemoDumpDir != "" {
		t.Errorf("invalid demo hooks must be dropped: %+v", cfg)
	}
}

func TestLoadConfigFromOSEnv(t *testing.T) {
	t.Setenv(EnvTheme, "mocha")
	t.Setenv(EnvDemo, "")
	if cfg := LoadConfigFromOSEnv(nil); cfg.InitTheme != "mocha" || cfg.IsDemoMode {
		t.Errorf("LoadConfigFromOSEnv = %+v", cfg)
	}
}

func TestCrashLogAppendAndRollover(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "sub", "island.log")
	var l CrashLogger

	l.Log("ignored", "no path configured")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("log written before Configure: %v", err)
	}

	l.Configure("   ")
	if l.Path() != "" {
		t.Fatalf("blank Configure must be ignored, got %q", l.Path())
	}
	l.Configure("  " + path + "  ")
	if l.Path() != path {
		t.Fatalf("Path() = %q, want %q", l.Path(), path)
	}

	ts := time.Date(2026, 12, 10, 1, 2, 3, 456_000_000, time.UTC)
	l.logAt(ts, "", "first")
	l.logAt(ts, "net", "second")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-12-10T01:02:03.456Z [unknown] first\r\n2026-12-10T01:02:03.456Z [net] second\r\n"
	if string(data) != want {
		t.Fatalf("log content = %q, want %q", data, want)
	}

	// Grow to just under the cap: next write still appends.
	if err := os.WriteFile(path, make([]byte, CrashLogMaxBytes-1), 0o644); err != nil {
		t.Fatal(err)
	}
	l.Log("a", "append")
	fi, _ := os.Stat(path)
	if fi.Size() <= CrashLogMaxBytes-1 {
		t.Fatalf("expected append below cap, size = %d", fi.Size())
	}

	// At or above the cap: next write truncates first.
	l.Log("roll", "after-cap")
	data, _ = os.ReadFile(path)
	if len(data) >= 200 || !strings.HasSuffix(string(data), " [roll] after-cap\r\n") {
		t.Fatalf("expected rolled log with single line, got %d bytes: %q", len(data), data)
	}
}

func TestCrashLogProcessWide(t *testing.T) {
	prev := GetCrashLogPath()
	t.Cleanup(func() {
		defaultCrashLog.mu.Lock()
		defaultCrashLog.path = prev
		defaultCrashLog.mu.Unlock()
	})
	path := filepath.Join(t.TempDir(), "global.log")
	ConfigureCrashLog(path)
	if GetCrashLogPath() != path {
		t.Fatalf("GetCrashLogPath() = %q", GetCrashLogPath())
	}
	LogCrash("main", "boom")
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(data), " [main] boom\r\n") {
		t.Fatalf("global log = %q, %v", data, err)
	}
}

func TestCrashLogConcurrentStress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stress.log")
	var l CrashLogger
	l.Configure(path)

	const workers = 8
	const perWorker = 60
	payload := strings.Repeat("x", 380) // 8*60*~420B > 190 KiB, triggers multiple 128 KiB rollovers

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			src := fmt.Sprintf("w%d", id)
			for i := 0; i < perWorker; i++ {
				l.Log(src, payload)
			}
		}(w)
	}
	wg.Wait()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stress log: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("stress log is empty")
	}
	if int64(len(data)) > CrashLogMaxBytes+1024 {
		t.Fatalf("stress log size %d exceeded rollover bound %d", len(data), CrashLogMaxBytes+1024)
	}
	if !strings.HasSuffix(string(data), "\r\n") {
		t.Fatal("stress log does not end with CRLF")
	}
}
