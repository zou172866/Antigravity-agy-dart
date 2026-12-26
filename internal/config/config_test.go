package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	tmp := t.TempDir()
	s := Load(MapEnv{HomeDir: tmp, CwdDir: tmp})

	if s.FileExists {
		t.Fatalf("expected FileExists=false")
	}
	if !s.ReadHook || s.ReadGuardMode != "soft" || !s.ReadDedup || s.DiffRead {
		t.Fatalf("unexpected read guard defaults: %+v", s)
	}
	if s.MaxReadBytes != 46080 || s.NoiseMaxReadBytes != 16384 || s.ReviewMaxReadBytes != 131072 || s.ShellDumpMaxBytes != 16384 {
		t.Fatalf("unexpected byte limits: max=%d noise=%d review=%d shell=%d", s.MaxReadBytes, s.NoiseMaxReadBytes, s.ReviewMaxReadBytes, s.ShellDumpMaxBytes)
	}
	if s.MaxLineRange != 800 || s.MaxOutputBytes != 8100 {
		t.Fatalf("unexpected line/output limits: lines=%d out=%d", s.MaxLineRange, s.MaxOutputBytes)
	}
	if !s.CLIFilter || s.CLIFilterAsyncBypassMs != 2000 || s.DaemonAutoPromoteMinTimeoutSec != 1800 {
		t.Fatalf("unexpected cli/daemon defaults")
	}
	if !s.OutlineDB || s.SearchCacheTTLMs != 15000 || !s.CacheWatch || s.CacheWatchInlineAlerts || !s.QuotaWatch {
		t.Fatalf("unexpected cache/quota defaults")
	}
	if !s.ThinkingBurnAlert || s.ThinkingBurnMinTokens != 30000 || s.ThinkingBurnMinCostSharePct != 60 {
		t.Fatalf("unexpected thinking burn defaults")
	}
	if !s.PostCompactAutoInject || DefaultPostCompactAnchorMaxBytes != 2600 || s.PostCompactAnchorMaxBytes != DefaultPostCompactAnchorMaxBytes || s.PostCompactInlineMaxTokens != 0 {
		t.Fatalf("unexpected post-compact defaults: auto=%v maxBytes=%d inlineTokens=%d", s.PostCompactAutoInject, s.PostCompactAnchorMaxBytes, s.PostCompactInlineMaxTokens)
	}
	if !s.SecretRedaction || s.SensitiveFileGuard != "off" || s.AllowPrivateURLs {
		t.Fatalf("unexpected security defaults")
	}
	if !s.StallWatchdog || s.WatchdogPollMs != 5000 || s.WatchdogSuspectRatio != 0.6 {
		t.Fatalf("unexpected watchdog defaults")
	}
	if s.WatchdogLlmLowSec != 120 || s.WatchdogLlmHighSec != 240 || s.WatchdogLlmMultimodalSec != 360 ||
		s.WatchdogLlmReasoningSec != 600 || s.WatchdogLlmCompoundSec != 900 ||
		s.WatchdogToolFastSec != 90 || s.WatchdogToolCmdSec != 300 || s.WatchdogSubagentSec != 1200 {
		t.Fatalf("unexpected watchdog threshold defaults")
	}
	if s.WatchdogDesktopNotify || s.WatchdogNotifyCooldownSec != 300 {
		t.Fatalf("unexpected watchdog notify defaults")
	}
	if s.TTLDesktopNotify || s.TTLNotifyLeadSec != 60 || s.TTLNotifyMinTokens != 60000 {
		t.Fatalf("unexpected ttl notify defaults")
	}
	if s.TTLKeepalive || s.TTLKeepaliveMaxCount != 1 || s.TTLKeepaliveLeadSec != 60 || s.TTLKeepaliveMinContextPct != 15 {
		t.Fatalf("unexpected keepalive defaults")
	}
	if s.IdleWakeupGuard != "block" || s.IdleWakeupSpinCooldownSec != 300 || s.UILang != "en" {
		t.Fatalf("unexpected idle/lang defaults")
	}
	if s.SourceOf("readHook") != SourceDefault {
		t.Fatalf("expected SourceDefault, got %v", s.SourceOf("readHook"))
	}
	wantDB := filepath.Join(tmp, ".agy-dart", "context.db")
	if got := s.EffectiveDBPath(MapEnv{HomeDir: tmp, CwdDir: tmp}); got != wantDB {
		t.Fatalf("expected EffectiveDBPath fallback %q, got %q", wantDB, got)
	}
	if got := s.EffectiveDBPath(MapEnv{}); got != "" {
		t.Fatalf("expected empty EffectiveDBPath with empty HomeDir, got %q", got)
	}
}

func TestPrecedenceAndDisableAlwaysWins(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{
		"maxReadBytes": 16384,
		"maxLineRange": 400,
		"secretRedaction": true,
		"ttlKeepaliveMaxCount": 3,
		"remoteNotifyToken": "tok-secret-123"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := MapEnv{
		HomeDir: tmp,
		CwdDir:  tmp,
		Vars: map[string]string{
			"AGY_DART_CONFIG_PATH":               cfgPath,
			"CONTEXT_MODE_MAX_READ_BYTES":        "32768",
			"AGY_DART_MAX_READ_BYTES":            "24576",
			"CONTEXT_MODE_MAX_LINE_RANGE":        "600",
			"AGY_DART_SECRET_REDACTION":          "true",
			"AGY_DART_DISABLE_SECRET_REDACTION":  "1",
			"AGY_DART_DISABLE_TTL_KEEPALIVE":     "true",
			"AGY_DART_TTL_KEEPALIVE":             "1",
			"AGY_DART_DISABLE_IDLE_WAKEUP_GUARD": "true",
			"AGY_DART_IDLE_WAKEUP_GUARD":         "block",
			"AGY_DART_LANG":                      "zh-TW",
		},
	}

	s := Load(env)
	if !s.FileExists || s.ConfigError != "" {
		t.Fatalf("expected valid config file, exists=%v err=%q", s.FileExists, s.ConfigError)
	}
	if s.MaxReadBytes != 24576 || s.SourceOf("maxReadBytes") != SourceEnv {
		t.Fatalf("expected AGY_DART_MAX_READ_BYTES=24576 (SourceEnv), got %d (%v)", s.MaxReadBytes, s.SourceOf("maxReadBytes"))
	}
	if s.MaxLineRange != 600 || s.SourceOf("maxLineRange") != SourceEnvLegacy {
		t.Fatalf("expected CONTEXT_MODE_MAX_LINE_RANGE=600 (SourceEnvLegacy), got %d (%v)", s.MaxLineRange, s.SourceOf("maxLineRange"))
	}
	if s.SecretRedaction || s.SourceOf("secretRedaction") != SourceEnvDisable {
		t.Fatalf("expected AGY_DART_DISABLE_SECRET_REDACTION to win, got %v (%v)", s.SecretRedaction, s.SourceOf("secretRedaction"))
	}
	if s.TTLKeepalive || s.SourceOf("ttlKeepalive") != SourceEnvDisable {
		t.Fatalf("expected AGY_DART_DISABLE_TTL_KEEPALIVE to win over AGY_DART_TTL_KEEPALIVE, got %v (%v)", s.TTLKeepalive, s.SourceOf("ttlKeepalive"))
	}
	if s.IdleWakeupGuard != "off" || s.SourceOf("idleWakeupGuard") != SourceEnvDisable {
		t.Fatalf("expected AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=true -> off, got %q (%v)", s.IdleWakeupGuard, s.SourceOf("idleWakeupGuard"))
	}
	if s.UILang != "zh" {
		t.Fatalf("expected uiLang=zh, got %q", s.UILang)
	}
	if s.SourceOf("remoteNotifyToken") != SourceFile {
		t.Fatalf("expected SourceFile for remoteNotifyToken, got %v", s.SourceOf("remoteNotifyToken"))
	}
	ovr := s.Overrides()
	if ovr["remoteNotifyToken"] != "[REDACTED]" {
		t.Fatalf("expected masked remoteNotifyToken in Overrides, got %v", ovr["remoteNotifyToken"])
	}
}

func TestClampsAndFailOpenMalformedJSON(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bad.json")
	if err := os.WriteFile(cfgPath, []byte(`{not valid json`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := Load(MapEnv{
		HomeDir: tmp,
		CwdDir:  tmp,
		Vars: map[string]string{
			"AGY_DART_CONFIG_PATH":             cfgPath,
			"AGY_DART_EXEC_TIMEOUT_MS":         "50",
			"AGY_DART_WATCHDOG_POLL_MS":        "999999",
			"AGY_DART_WATCHDOG_SUSPECT_RATIO":  "0.1",
			"AGY_DART_TTL_KEEPALIVE_MAX_COUNT": "99",
		},
	})
	if !s.FileExists || s.ConfigError == "" {
		t.Fatalf("expected fail-open ConfigError on malformed JSON")
	}
	if s.ExecTimeoutMs != 1000 {
		t.Fatalf("expected ExecTimeoutMs clamped to 1000, got %d", s.ExecTimeoutMs)
	}
	if s.WatchdogPollMs != 60000 {
		t.Fatalf("expected WatchdogPollMs clamped to 60000, got %d", s.WatchdogPollMs)
	}
	if s.WatchdogSuspectRatio != 0.25 {
		t.Fatalf("expected WatchdogSuspectRatio clamped to 0.25, got %v", s.WatchdogSuspectRatio)
	}
	if s.TTLKeepaliveMaxCount != 20 {
		t.Fatalf("expected TTLKeepaliveMaxCount clamped to 20, got %d", s.TTLKeepaliveMaxCount)
	}
}

func TestWithSandboxTmp(t *testing.T) {
	base := MapEnv{HomeDir: "/home/u", CwdDir: "/work", Vars: map[string]string{}}
	sb := WithSandboxTmp(base, true)
	cfg, ok := sb.Lookup("AGY_DART_CONFIG_PATH")
	if !ok || filepath.Dir(cfg) != filepath.Join(os.TempDir(), "agy-dart-sandbox") {
		t.Fatalf("unexpected sandbox config path: %q (ok=%v)", cfg, ok)
	}
	db, ok := sb.Lookup("AGY_DART_DB_PATH")
	if !ok || filepath.Dir(db) != filepath.Join(os.TempDir(), "agy-dart-sandbox") {
		t.Fatalf("unexpected sandbox db path: %q (ok=%v)", db, ok)
	}

	explicit := WithSandboxTmp(MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": "/custom/db"}}, true)
	if v, _ := explicit.Lookup("AGY_DART_DB_PATH"); v != "/custom/db" {
		t.Fatalf("expected explicit DB path to win, got %q", v)
	}
}

func TestProviderHotReloadAndConcurrency(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"maxOutputBytes": 4096}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(MapEnv{
		HomeDir: tmp,
		CwdDir:  tmp,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": cfgPath},
	})
	s1 := p.Current()
	if s1.MaxOutputBytes != 4096 {
		t.Fatalf("expected 4096, got %d", s1.MaxOutputBytes)
	}

	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(cfgPath, []byte(`{"maxOutputBytes": 12345}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := p.Current()
	if s2.MaxOutputBytes != 12345 {
		t.Fatalf("expected hot-reloaded 12345, got %d", s2.MaxOutputBytes)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap := p.Current()
			if snap.MaxOutputBytes != 12345 {
				t.Errorf("unexpected MaxOutputBytes: %d", snap.MaxOutputBytes)
			}
		}()
	}
	wg.Wait()
}
