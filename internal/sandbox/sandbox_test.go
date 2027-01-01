package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/proc"
)

func TestBuildSafeChildEnvStripsSecrets(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"LC_ALL=en_US.UTF-8",
		"OPENAI_API_KEY=sk-secret",
		"ANTHROPIC_API_KEY=sk-ant-secret",
		"GITHUB_TOKEN=ghp_secret",
		"AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE",
		"MY_CUSTOM_SECRET=xyz",
		"DB_PASSWORD=hunter2",
		"HTTP_PROXY=http://user:pass@proxy.internal:8080",
		"HTTPS_PROXY=https://proxy.example.com:8443",
		"CUSTOM_SAFE_VAR=hello",
	}

	got := BuildSafeChildEnv(base, []string{"CUSTOM_SAFE_VAR", "OPENAI_API_KEY", "MY_CUSTOM_SECRET"}, nil)
	envMap := make(map[string]string, len(got))
	for _, kv := range got {
		eq := strings.IndexByte(kv, '=')
		envMap[kv[:eq]] = kv[eq+1:]
	}

	for _, mustKeep := range []string{"PATH", "HOME", "LC_ALL", "HTTPS_PROXY", "CUSTOM_SAFE_VAR"} {
		if _, ok := envMap[mustKeep]; !ok {
			t.Fatalf("expected %s to be preserved, got %v", mustKeep, envMap)
		}
	}
	for _, mustDrop := range []string{
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
		"GITHUB_TOKEN",
		"AWS_ACCESS_KEY_ID",
		"MY_CUSTOM_SECRET",
		"DB_PASSWORD",
		"HTTP_PROXY",
	} {
		if _, ok := envMap[mustDrop]; ok {
			t.Fatalf("expected %s to be stripped", mustDrop)
		}
	}
}

func TestIsLikelyESMCode(t *testing.T) {
	cases := []struct {
		src  string
		want bool
	}{
		{`console.log("hello")`, false},
		{`const s = "import foo from 'bar'"; console.log(s);`, false},
		{"// import foo from 'bar'\nconsole.log(1);", false},
		{"const re = /import x/; console.log(re);", false},
		{"const fn = () => import('fs');", false},
		{"import fs from 'node:fs'; console.log(fs);", true},
		{"export const x = 42;", true},
		{"console.log(import.meta.url);", true},
	}
	for _, tc := range cases {
		if got := IsLikelyESMCode(tc.src); got != tc.want {
			t.Errorf("IsLikelyESMCode(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestRunPowerShellParamAndUTF8(t *testing.T) {
	if _, err := proc.ResolvePowerShellBinary(true, nil); err != nil {
		t.Skip("powershell not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := Run(ctx, Job{
		Language: PowerShell,
		Code:     "param([string]$first, [string]$second)\nWrite-Output \"arg1=$first arg2=$second 中文\"",
		Args:     []string{"hello world", "a&b"},
		Timeout:  30 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run PowerShell failed: %v (stderr=%q)", err, out.Stderr)
	}
	if !out.OK || out.ExitCode != 0 {
		t.Fatalf("unexpected PowerShell status: ok=%v code=%d stderr=%q", out.OK, out.ExitCode, out.Stderr)
	}
	if !strings.Contains(out.Stdout, "arg1=hello world") || !strings.Contains(out.Stdout, "arg2=a&b") || !strings.Contains(out.Stdout, "中文") {
		t.Fatalf("unexpected PowerShell stdout: %q", out.Stdout)
	}
}

func TestRunCmdVerbatimAndMultiline(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd test requires Windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := Run(ctx, Job{
		Language: Cmd,
		Code:     "echo first=\"%~1\"\r\necho second=\"%~2\"",
		Args:     []string{"foo bar", "baz&qux"},
		Timeout:  15 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run Cmd failed: %v (stderr=%q)", err, out.Stderr)
	}
	if !out.OK || out.ExitCode != 0 {
		t.Fatalf("unexpected Cmd status: ok=%v code=%d stderr=%q", out.OK, out.ExitCode, out.Stderr)
	}
	if !strings.Contains(out.Stdout, `first="foo bar"`) || !strings.Contains(out.Stdout, `second="baz&qux"`) {
		t.Fatalf("unexpected Cmd stdout: %q", out.Stdout)
	}
}

func TestRunNodeJSAndESM(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available in PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := Run(ctx, Job{
		Language: NodeJS,
		Code:     `import path from "node:path"; console.log("esm:" + path.basename("/a/b.txt") + ":" + process.argv[2]);`,
		Args:     []string{"ok"},
		Timeout:  15 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run NodeJS ESM failed: %v (stderr=%q)", err, out.Stderr)
	}
	if !out.OK || !strings.Contains(out.Stdout, "esm:b.txt:ok") {
		t.Fatalf("unexpected NodeJS stdout: ok=%v out=%q err=%q", out.OK, out.Stdout, out.Stderr)
	}
}

func TestPEMSplitChunkRedactionAndTruncation(t *testing.T) {
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA1234567890abcdef\n-----END RSA PRIVATE KEY-----"
	prefix := strings.Repeat("A", 4085)
	suffix := strings.Repeat("Z", 128)
	raw := prefix + pem + suffix
	tailRaw := "partial_prefix\nsafe_boundary\n" + pem + "\n" + suffix

	res := proc.Result{
		ExitCode: 0,
		Stdout: proc.Captured{
			Head:       []byte(raw),
			Tail:       []byte(tailRaw),
			TotalBytes: int64(len(raw)),
		},
	}
	out, err := finalizeOutput(res, nil, 512)
	if err != nil {
		t.Fatalf("finalizeOutput error: %v", err)
	}
	if out.PEMRedactions != 1 {
		t.Fatalf("expected 1 PEM redaction, got %d", out.PEMRedactions)
	}
	if !out.Truncated {
		t.Fatalf("expected Truncated=true when output exceeds MaxBytes=512")
	}
	if len(out.Stdout) > 512 {
		t.Fatalf("expected stdout preview <= 512 bytes, got %d", len(out.Stdout))
	}
	if strings.Contains(out.Stdout, "MIIEowIBAAKCAQEA") {
		t.Fatalf("raw PEM leaked into stdout preview")
	}
	if strings.Contains(out.StdoutTail, "MIIEowIBAAKCAQEA") || !strings.Contains(out.StdoutTail, "[REDACTED:PRIVATE_KEY]") || !strings.HasSuffix(out.StdoutTail, suffix) {
		t.Fatalf("expected redacted PEM and retained suffix in stdout tail, got %q", out.StdoutTail)
	}

	fullOut, err := finalizeOutput(res, nil, len(raw)+1024)
	if err != nil {
		t.Fatalf("finalizeOutput full error: %v", err)
	}
	if fullOut.PEMRedactions != 1 || fullOut.Truncated {
		t.Fatalf("expected 1 PEM redaction and Truncated=false, got redactions=%d truncated=%v", fullOut.PEMRedactions, fullOut.Truncated)
	}
	if strings.Contains(fullOut.Stdout, "MIIEowIBAAKCAQEA") || !strings.Contains(fullOut.Stdout, "[REDACTED:PRIVATE_KEY]") {
		t.Fatalf("expected redacted PEM in full stdout, got len=%d", len(fullOut.Stdout))
	}
	if !strings.HasSuffix(fullOut.Stdout, suffix) {
		t.Fatalf("expected full stdout to retain tail suffix")
	}
}

func TestTimeoutTreeKill(t *testing.T) {
	ctx := context.Background()
	var job Job
	if runtime.GOOS == "windows" {
		if _, err := proc.ResolvePowerShellBinary(true, nil); err != nil {
			t.Skip("powershell not available")
		}
		job = Job{
			Language: PowerShell,
			Code:     "Start-Sleep -Seconds 30",
			Timeout:  1 * time.Second,
		}
	} else {
		job = Job{
			Language: Shell,
			Code:     "sleep 30",
			Timeout:  1 * time.Second,
		}
	}
	out, _ := Run(ctx, job)
	if !out.TimedOut || out.ExitCode != 124 {
		t.Fatalf("expected TimedOut=true and ExitCode=124, got timedOut=%v exitCode=%d", out.TimedOut, out.ExitCode)
	}
}

func TestSafeLineBreakAndArchiveTail(t *testing.T) {
	text := "line1\nAuthorization: Bearer\n"
	idx := SafeLineBreak(text)
	if idx != len("line1\n") {
		t.Fatalf("SafeLineBreak(%q) = %d, want %d", text, idx, len("line1\n"))
	}
	tail := "cut_frag\nAuthorization: Bearer\nsafe_line\nkept_tail\n"
	if got := SafeArchiveTail(tail); got != "kept_tail\n" {
		t.Fatalf("SafeArchiveTail(%q) = %q, want %q", tail, got, "kept_tail\n")
	}
}

func TestDetectRuntimesAndSecretEnvInChild(t *testing.T) {
	runtimes := DetectRuntimes()
	if len(runtimes) == 0 {
		t.Fatal("expected non-empty runtime map")
	}

	if _, err := exec.LookPath("node"); err != nil {
		return
	}
	t.Setenv("OPENAI_API_KEY", "sk-should-not-leak-to-child-process")
	out, err := Run(context.Background(), Job{
		Language: NodeJS,
		Code:     `console.log(process.env.OPENAI_API_KEY || "STRIPPED");`,
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run node: %v", err)
	}
	if strings.TrimSpace(out.Stdout) != "STRIPPED" {
		t.Fatalf("expected OPENAI_API_KEY to be stripped in child, got %q", out.Stdout)
	}

	tmp := t.TempDir()
	script := filepath.Join(tmp, "hello.js")
	if err := os.WriteFile(script, []byte(`console.log("file-ok");`), 0o600); err != nil {
		t.Fatal(err)
	}
	out2, err := Run(context.Background(), Job{
		File:    script,
		Timeout: 10 * time.Second,
	})
	if err != nil || strings.TrimSpace(out2.Stdout) != "file-ok" {
		t.Fatalf("inferred JS file run failed: err=%v out=%q", err, out2.Stdout)
	}
}

func TestSplitSimpleWindowsTokens(t *testing.T) {
	accepted := []struct {
		in   string
		want []string
	}{
		{
			in:   `cmd /c type "C:\temp\a.json"`,
			want: []string{"cmd", "/c", "type", `C:\temp\a.json`},
		},
		{
			in:   `cmd /c type "C:\dir with space\big.json"`,
			want: []string{"cmd", "/c", "type", `C:\dir with space\big.json`},
		},
		{
			in:   `go test .\internal\sandbox`,
			want: []string{"go", "test", `.\internal\sandbox`},
		},
	}
	for _, tc := range accepted {
		got, ok := splitSimpleWindowsTokens(tc.in)
		if !ok {
			t.Fatalf("splitSimpleWindowsTokens(%q) rejected, want %v", tc.in, tc.want)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("splitSimpleWindowsTokens(%q) = %v, want %v", tc.in, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("splitSimpleWindowsTokens(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}

	rejected := []string{
		`cmd /c type "C:\temp\"`,
		`cmd /c type "C:\temp\\"`,
		`cmd /c echo "a\"b"`,
		`cmd /c echo a\"b`,
		`cmd /c type "C:\temp\unclosed.json`,
	}
	for _, in := range rejected {
		if got, ok := splitSimpleWindowsTokens(in); ok {
			t.Fatalf("splitSimpleWindowsTokens(%q) = %v, want rejected", in, got)
		}
	}
}

func TestTryDirectWindowsExecSpec(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("direct Windows exec test requires Windows")
	}
	hasGo := true
	if _, err := exec.LookPath("go"); err != nil {
		hasGo = false
	}

	accepted := []struct {
		cmd      string
		needGo   bool
		wantBase string
		wantArgs []string
	}{
		{
			cmd:      `cmd /c type "C:\temp\a.json"`,
			wantBase: "cmd.exe",
			wantArgs: []string{"/c", "type", `C:\temp\a.json`},
		},
		{
			cmd:      `cmd /c type C:\temp\a.json`,
			wantBase: "cmd.exe",
			wantArgs: []string{"/c", "type", `C:\temp\a.json`},
		},
		{
			cmd:      `cmd /c type "C:\dir with space\big.json"`,
			wantBase: "cmd.exe",
			wantArgs: []string{"/c", "type", `C:\dir with space\big.json`},
		},
		{
			cmd:      `cmd /c type "C:\Users\RUNNER~1\AppData\Local\Temp\a.json"`,
			wantBase: "cmd.exe",
			wantArgs: []string{"/c", "type", `C:\Users\RUNNER~1\AppData\Local\Temp\a.json`},
		},
		{
			cmd:      `go version`,
			needGo:   true,
			wantBase: "go.exe",
			wantArgs: []string{"version"},
		},
		{
			cmd:      `go test .\internal\sandbox`,
			needGo:   true,
			wantBase: "go.exe",
			wantArgs: []string{"test", `.\internal\sandbox`},
		},
		{
			cmd:      `go test .\pkg\...`,
			needGo:   true,
			wantBase: "go.exe",
			wantArgs: []string{"test", `.\pkg\...`},
		},
	}

	for _, tc := range accepted {
		if tc.needGo && !hasGo {
			continue
		}
		spec, ok := tryDirectWindowsExecSpec(tc.cmd, t.TempDir(), nil, proc.Capture{}, 5*time.Second)
		if !ok {
			t.Errorf("tryDirectWindowsExecSpec(%q) = rejected, want accepted", tc.cmd)
			continue
		}
		if !strings.EqualFold(filepath.Base(spec.Path), tc.wantBase) {
			t.Errorf("tryDirectWindowsExecSpec(%q).Path = %q, want base %q", tc.cmd, spec.Path, tc.wantBase)
		}
		if len(spec.Args) != len(tc.wantArgs) {
			t.Errorf("tryDirectWindowsExecSpec(%q).Args = %v, want %v", tc.cmd, spec.Args, tc.wantArgs)
			continue
		}
		for i := range tc.wantArgs {
			if spec.Args[i] != tc.wantArgs[i] {
				t.Errorf("tryDirectWindowsExecSpec(%q).Args[%d] = %q, want %q", tc.cmd, i, spec.Args[i], tc.wantArgs[i])
			}
		}
	}

	rejected := []string{
		`cmd /c type "C:\temp\"`,
		`cmd /c type "C:\temp\\"`,
		`cmd /c echo "a\"b"`,
		`cmd /c echo a\"b`,
		`cmd /c echo a^b`,
		`cmd /c echo a ^& echo b`,
		`cmd /c type C:\temp\a.json | findstr x`,
		`cmd /c type C:\temp\a.json & echo done`,
		`cmd /c echo %PATH%`,
		`cmd /c type C:\temp\a.json > C:\temp\out.txt`,
		`cmd /c type C:\temp\a.json; echo done`,
		`type "C:\temp\a.json"`,
		`Get-Content "C:\temp\a.json"`,
		`dir C:\temp`,
		`cmd /c type "C:\temp\unclosed.json`,
		`cmd /c type ~/a.json`,
		`go test ~/pkg`,
		`go test --dir=~/pkg`,
	}

	for _, cmd := range rejected {
		if spec, ok := tryDirectWindowsExecSpec(cmd, t.TempDir(), nil, proc.Capture{}, 5*time.Second); ok {
			t.Errorf("tryDirectWindowsExecSpec(%q) = accepted (%q %v), want rejected", cmd, spec.Path, spec.Args)
		}
	}
}

func TestRunShellDirectWindowsCmdTypeWithBackslashPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("direct Windows exec test requires Windows")
	}
	dir := filepath.Join(t.TempDir(), "dir with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := `{"ok":true,"path":"C:\\temp\\a.json"}`
	target := filepath.Join(dir, "sample.json")
	if err := os.WriteFile(target, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := `cmd /c type "` + target + `"`
	if _, ok := tryDirectWindowsExecSpec(cmd, dir, nil, proc.Capture{}, 15*time.Second); !ok {
		t.Fatalf("expected direct Windows exec fast path for %q", cmd)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := Run(ctx, Job{
		Language: Shell,
		Code:     cmd,
		Timeout:  15 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run(%q) failed: %v (stderr=%q)", cmd, err, out.Stderr)
	}
	if !out.OK || out.ExitCode != 0 {
		t.Fatalf("Run(%q) status ok=%v code=%d stderr=%q", cmd, out.OK, out.ExitCode, out.Stderr)
	}
	if out.Stdout != payload {
		t.Fatalf("Run(%q) stdout = %q, want %q", cmd, out.Stdout, payload)
	}
}
