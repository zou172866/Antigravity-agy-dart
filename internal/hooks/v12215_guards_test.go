package hooks

import (
	"os"
	"path/filepath"
	"testing"

	"agy-dart/internal/config"
)

func TestMissingConcretePowerShellReadAllowedAndDynamicDenied(t *testing.T) {
	ws := t.TempDir()
	missingFile := filepath.Join(ws, "does-not-exist.log")
	existingBig := filepath.Join(ws, "big.log")
	if err := os.WriteFile(existingBig, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}

	rt := &Runtime{
		Env: config.MapEnv{
			Vars:    map[string]string{"LOCALAPPDATA": ws},
			HomeDir: ws,
			CwdDir:  ws,
		},
		Config: config.Snapshot{
			ShellDumpMaxBytes: 1024,
		},
	}
	c := Call{CwdRaw: ws}

	if inspectShellDump(rt, c, `Get-Content "`+missingFile+`"`, nil).blocked {
		t.Fatalf("expected standalone missing concrete PowerShell Get-Content to be allowed")
	}
	if inspectShellDump(rt, c, `Get-Content "$env:LOCALAPPDATA\missing.log"`, nil).blocked {
		t.Fatalf("expected standalone missing $env:LOCALAPPDATA concrete path to be allowed")
	}
	if !inspectShellDump(rt, c, `Get-Content "`+missingFile+`"; Get-Content "`+existingBig+`"`, nil).blocked {
		t.Fatalf("expected multi-statement command containing big file to be denied")
	}
	if !inspectShellDump(rt, c, `Get-Content "`+ws+`\missing*.log"`, nil).blocked {
		t.Fatalf("expected wildcard missing read to stay denied")
	}
	if !inspectShellDump(rt, c, `Get-Content "$unknownVar\missing.log"`, nil).blocked {
		t.Fatalf("expected dynamic PowerShell variable read to stay denied")
	}
	if !inspectShellDump(rt, c, `Get-Content "%APPDATA%\missing.log"`, nil).blocked {
		t.Fatalf("expected unset %%APPDATA%% read to stay denied fail-closed")
	}
}

func TestOuterSummaryLimiterScopedPerStatementAndStage(t *testing.T) {
	ws := t.TempDir()
	bigFile := filepath.Join(ws, "big.log")
	if err := os.WriteFile(bigFile, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{
		Env:    config.MapEnv{Vars: map[string]string{}, HomeDir: ws, CwdDir: ws},
		Config: config.Snapshot{ShellDumpMaxBytes: 1024},
	}
	c := Call{CwdRaw: ws}

	// Trailing summary limiter on statement 2 must NOT exempt un-paged statement 1.
	stmtLeak := `Get-ChildItem | ForEach-Object { Get-Content $_.FullName }; Write-Output ok | Measure-Object`
	if !inspectShellDump(rt, c, stmtLeak, nil).blocked {
		t.Fatalf("summary limiter in second statement must not exempt first statement")
	}

	// Summary limiter on the SAME pipeline stage MUST still allow loop read.
	samePipe := `Get-ChildItem | ForEach-Object { Get-Content $_.FullName } | Measure-Object`
	if inspectShellDump(rt, c, samePipe, nil).blocked {
		t.Fatalf("downstream summary limiter on same pipeline should allow bounded loop")
	}

	// Explicit env expansion must NOT substitute APPDATA/LOCALAPPDATA/TEMP from home/other vars.
	if got := expandShellDumpPath(rt, `%APPDATA%\foo.txt`); got != `%APPDATA%\foo.txt` {
		t.Fatalf("unset %%APPDATA%% must remain unexpanded, got %q", got)
	}
	if got := expandShellDumpPath(rt, `$env:TEMP\foo.txt`); got != `$env:TEMP\foo.txt` {
		t.Fatalf("unset $env:TEMP must remain unexpanded, got %q", got)
	}
	// While explicit TMPDIR or automatic $HOME / ~ expand properly.
	rtSet := &Runtime{
		Env:    config.MapEnv{Vars: map[string]string{"APPDATA": ws}, HomeDir: "/fake/home", CwdDir: ws},
		Config: config.Snapshot{ShellDumpMaxBytes: 1024},
	}
	if got := expandShellDumpPath(rtSet, `%APPDATA%\foo.txt`); got != filepath.Join(ws, "foo.txt") {
		t.Fatalf("set %%APPDATA%% expected %q, got %q", filepath.Join(ws, "foo.txt"), got)
	}
	if got := expandShellDumpPath(rtSet, `%TEMP%\foo.txt`); got != `%TEMP%\foo.txt` {
		t.Fatalf("unset %%TEMP%% must remain unexpanded even when APPDATA set, got %q", got)
	}
}
