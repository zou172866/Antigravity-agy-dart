package proc

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResolveWindowsPwshBinaryRejectsUntrustedRoots(t *testing.T) {
	var probed []string
	stat := func(p string) (os.FileInfo, error) {
		probed = append(probed, p)
		return nil, os.ErrNotExist
	}
	got := ResolveWindowsPwshBinary([]string{
		`ProgramW6432=\\evil\share`,
		`ProgramFiles=..\relative\dir`,
		`PROGRAMFILES=C:\Program Files;evil`,
	}, stat)
	if got != "" {
		t.Fatalf("expected empty path when all roots miss, got %q", got)
	}
	for _, p := range probed {
		if strings.Contains(p, `\\evil`) || strings.Contains(p, `..`) || strings.Contains(p, `;evil`) {
			t.Fatalf("probed untrusted root: %q", p)
		}
	}
}

func TestResolveWindowsPwshBinaryFindsAbsolutePathAndSkipsRelativeOrCWD(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only path resolution test")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := `D:\Program Files\PowerShell\7\7\pwsh.exe`
	fakeInfo, err := os.Stat(wd)
	if err != nil {
		t.Fatal(err)
	}
	// Make a non-dir FileInfo using os.Executable()
	exePath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(exePath)
	if err != nil || fakeInfo == nil {
		t.Fatal(err)
	}
	var probed []string
	stat := func(p string) (os.FileInfo, error) {
		probed = append(probed, p)
		if strings.EqualFold(p, want) {
			return fileInfo, nil
		}
		return nil, os.ErrNotExist
	}
	got := ResolveWindowsPwshBinary([]string{
		`ProgramFiles=Z:\NoSuchPF`,
		`PATH=.;..\rel;\\evil\share;` + wd + `;D:\Program Files\PowerShell\7\7`,
	}, stat)
	if !strings.EqualFold(got, want) {
		t.Fatalf("got %q, want %q (probed=%v)", got, want, probed)
	}
	for _, p := range probed {
		if strings.EqualFold(p, wd+`\pwsh.exe`) || strings.Contains(p, `\\evil`) || strings.Contains(p, `..`) {
			t.Fatalf("probed disallowed PATH entry: %q", p)
		}
	}
}

func TestStagePowerShellNonTerminatingErrorExitsNonZero(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := ResolvePowerShellBinary(true, nil); err != nil {
			t.Skip("pwsh not installed on non-windows")
		}
	}
	spec, cleanup, err := StagePowerShellScriptWithOptions(
		"Get-Item 'definitely_missing_agy_dart_file_987654321'",
		nil,
		t.TempDir(),
		true,
		nil,
	)
	if err != nil {
		t.Fatalf("StagePowerShellScriptWithOptions: %v", err)
	}
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, _ := Run(ctx, spec)
	if res.ExitCode == 0 {
		t.Fatalf("expected non-zero exit code for non-terminating PS error, got 0 (stdout=%q stderr=%q)", res.Stdout.String(), res.Stderr.String())
	}
}
