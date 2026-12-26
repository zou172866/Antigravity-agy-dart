package proc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPwshPoolUsesCaseSensitiveEnvRestore(t *testing.T) {
	script := buildPwshWorkerBootstrap(12345, "tok")
	if !strings.Contains(script, "[string]$__agyCurEnv[$__agyK] -cne $__agyVal") {
		t.Fatalf("expected case-sensitive -cne env comparison in worker bootstrap script")
	}
}

func TestStagePowerShellScriptRespectsChildEnv(t *testing.T) {
	binDir := t.TempDir()
	fakePwsh := filepath.Join(binDir, "pwsh")
	if err := os.WriteFile(fakePwsh, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HOST_ONLY_SENTINEL", "must-not-leak")
	childEnv := []string{"PATH=" + binDir, "CHILD_ONLY_SENTINEL=present"}
	spec, cleanup, err := StagePowerShellScriptWithOptions("Write-Output ok", nil, t.TempDir(), true, childEnv)
	if err != nil {
		t.Skipf("ResolvePowerShellBinary did not resolve fake pwsh on this OS: %v", err)
	}
	defer cleanup()

	var hasChild, hasHost bool
	for _, kv := range spec.Env {
		if kv == "CHILD_ONLY_SENTINEL=present" {
			hasChild = true
		}
		if strings.HasPrefix(kv, "HOST_ONLY_SENTINEL=") {
			hasHost = true
		}
	}
	if !hasChild || hasHost {
		t.Fatalf("StagePowerShellScriptWithOptions ignored childEnv: hasChild=%v hasHost=%v", hasChild, hasHost)
	}
}
