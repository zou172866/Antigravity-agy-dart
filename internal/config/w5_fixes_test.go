package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSameFilePathCaseSensitiveOnPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("POSIX case-sensitive path check")
	}
	dir := t.TempDir()
	if sameFilePath(filepath.Join(dir, "Foo.json"), filepath.Join(dir, "foo.json")) {
		t.Fatalf("sameFilePath folded case on POSIX")
	}
}

func TestUnknownSensitiveFileGuardFailsClosedToDeny(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".agy-dart")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"sensitiveFileGuard":"bogus-typo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snapFile := Load(MapEnv{HomeDir: home, CwdDir: home})
	if snapFile.SensitiveFileGuard != "deny" || snapFile.SourceOf("sensitiveFileGuard") != SourceFile {
		t.Fatalf("expected file typo sensitiveFileGuard to fail closed to deny (SourceFile), got %q (%v)", snapFile.SensitiveFileGuard, snapFile.SourceOf("sensitiveFileGuard"))
	}
	if snapFile.SensitiveFileGuardInvalidValue != "bogus-typo" || snapFile.SensitiveFileGuardInvalidSource != SourceFile {
		t.Fatalf("expected invalid file guard diagnostic recorded, got %q (%v)", snapFile.SensitiveFileGuardInvalidValue, snapFile.SensitiveFileGuardInvalidSource)
	}
	if got := snapFile.SensitiveFileGuardReason(); !strings.Contains(got, "bogus-typo") || !strings.Contains(got, "coerced to 'deny'") {
		t.Fatalf("unexpected invalid file guard reason: %q", got)
	}
	envTmp := t.TempDir()
	snapEnv := Load(MapEnv{
		HomeDir: envTmp,
		CwdDir:  envTmp,
		Vars:    map[string]string{"AGY_DART_SENSITIVE_FILE_GUARD": "bogus-env"},
	})
	if snapEnv.SensitiveFileGuard != "deny" || snapEnv.SourceOf("sensitiveFileGuard") != SourceEnv {
		t.Fatalf("expected env typo sensitiveFileGuard to fail closed to deny (SourceEnv), got %q (%v)", snapEnv.SensitiveFileGuard, snapEnv.SourceOf("sensitiveFileGuard"))
	}
	if snapEnv.SensitiveFileGuardInvalidValue != "bogus-env" || snapEnv.SensitiveFileGuardInvalidSource != SourceEnv {
		t.Fatalf("expected invalid env guard diagnostic recorded, got %q (%v)", snapEnv.SensitiveFileGuardInvalidValue, snapEnv.SensitiveFileGuardInvalidSource)
	}
	snapOverride := Load(MapEnv{
		HomeDir: home,
		CwdDir:  home,
		Vars:    map[string]string{"AGY_DART_SENSITIVE_FILE_GUARD": "warn"},
	})
	if snapOverride.SensitiveFileGuard != "warn" || snapOverride.SensitiveFileGuardInvalidValue != "" {
		t.Fatalf("expected valid env override to clear invalid file guard diagnostic, got %q (%q)", snapOverride.SensitiveFileGuard, snapOverride.SensitiveFileGuardInvalidValue)
	}
	if got := snapOverride.SensitiveFileGuardReason(); !strings.Contains(got, "'warn'") || strings.Contains(got, "set to 'deny'") {
		t.Fatalf("unexpected warn guard reason: %q", got)
	}

	emptyHome := t.TempDir()
	emptyCfgDir := filepath.Join(emptyHome, ".agy-dart")
	if err := os.MkdirAll(emptyCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(emptyCfgDir, "config.json"), []byte(`{"sensitiveFileGuard":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snapEmpty := Load(MapEnv{HomeDir: emptyHome, CwdDir: emptyHome})
	if snapEmpty.SensitiveFileGuard != "deny" || snapEmpty.SourceOf("sensitiveFileGuard") != SourceFile {
		t.Fatalf("expected empty config sensitiveFileGuard to fail closed to deny (SourceFile), got %q (%v)", snapEmpty.SensitiveFileGuard, snapEmpty.SourceOf("sensitiveFileGuard"))
	}
	if snapEmpty.SensitiveFileGuardInvalidSource != SourceFile || snapEmpty.SensitiveFileGuardInvalidValue != "" {
		t.Fatalf("expected empty invalid guard diagnostic recorded, got %q (%v)", snapEmpty.SensitiveFileGuardInvalidValue, snapEmpty.SensitiveFileGuardInvalidSource)
	}
	if got := snapEmpty.SensitiveFileGuardReason(); got != `invalid sensitiveFileGuard "" (config) coerced to 'deny'` {
		t.Fatalf("unexpected empty file guard reason: %q", got)
	}
}

func TestSensitiveFileGuardNullAndBlankEnvUnsetSemantics(t *testing.T) {
	nullHome := t.TempDir()
	nullCfgDir := filepath.Join(nullHome, ".agy-dart")
	if err := os.MkdirAll(nullCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nullCfgDir, "config.json"), []byte(`{"sensitiveFileGuard":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snapNull := Load(MapEnv{HomeDir: nullHome, CwdDir: nullHome})
	if snapNull.SensitiveFileGuard != "off" || snapNull.SourceOf("sensitiveFileGuard") != SourceDefault {
		t.Fatalf("expected JSON null sensitiveFileGuard to stay off (SourceDefault), got %q (%v)", snapNull.SensitiveFileGuard, snapNull.SourceOf("sensitiveFileGuard"))
	}
	if snapNull.SensitiveFileGuardInvalidSource != SourceDefault || snapNull.SensitiveFileGuardInvalidValue != "" {
		t.Fatalf("expected no invalid diagnostic for JSON null sensitiveFileGuard, got %q (%v)", snapNull.SensitiveFileGuardInvalidValue, snapNull.SensitiveFileGuardInvalidSource)
	}

	warnHome := t.TempDir()
	warnCfgDir := filepath.Join(warnHome, ".agy-dart")
	if err := os.MkdirAll(warnCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(warnCfgDir, "config.json"), []byte(`{"sensitiveFileGuard":"warn"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, blank := range []string{"", "   "} {
		snapBlank := Load(MapEnv{
			HomeDir: warnHome,
			CwdDir:  warnHome,
			Vars:    map[string]string{"AGY_DART_SENSITIVE_FILE_GUARD": blank},
		})
		if snapBlank.SensitiveFileGuard != "warn" || snapBlank.SourceOf("sensitiveFileGuard") != SourceFile {
			t.Fatalf("expected blank env %q to leave config warn untouched (SourceFile), got %q (%v)", blank, snapBlank.SensitiveFileGuard, snapBlank.SourceOf("sensitiveFileGuard"))
		}
		if snapBlank.SensitiveFileGuardInvalidSource != SourceDefault || snapBlank.SensitiveFileGuardInvalidValue != "" {
			t.Fatalf("expected no invalid diagnostic for blank env %q, got %q (%v)", blank, snapBlank.SensitiveFileGuardInvalidValue, snapBlank.SensitiveFileGuardInvalidSource)
		}
	}

	wsHome := t.TempDir()
	wsCfgDir := filepath.Join(wsHome, ".agy-dart")
	if err := os.MkdirAll(wsCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCfgDir, "config.json"), []byte(`{"sensitiveFileGuard":"   "}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snapWS := Load(MapEnv{HomeDir: wsHome, CwdDir: wsHome})
	if snapWS.SensitiveFileGuard != "deny" || snapWS.SourceOf("sensitiveFileGuard") != SourceFile {
		t.Fatalf("expected whitespace config sensitiveFileGuard to fail closed to deny (SourceFile), got %q (%v)", snapWS.SensitiveFileGuard, snapWS.SourceOf("sensitiveFileGuard"))
	}
	if snapWS.SensitiveFileGuardInvalidSource != SourceFile || snapWS.SensitiveFileGuardInvalidValue != "   " {
		t.Fatalf("expected invalid diagnostic recorded for whitespace config sensitiveFileGuard, got %q (%v)", snapWS.SensitiveFileGuardInvalidValue, snapWS.SensitiveFileGuardInvalidSource)
	}
}
