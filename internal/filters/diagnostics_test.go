package filters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
)

func TestFormatExitFailureLabelAndCrashNote(t *testing.T) {
	if got := FormatExitFailureLabel(1, ""); got != "exit 1" {
		t.Fatalf("normal exit label = %q, want 'exit 1'", got)
	}
	if got := FormatExitFailureLabel(137, "SIGKILL"); !strings.Contains(got, "SIGKILL") || !strings.Contains(got, "OOM") {
		t.Fatalf("SIGKILL label = %q", got)
	}
	if got := FormatExitFailureLabel(139, "SIGSEGV"); !strings.Contains(got, "SIGSEGV") {
		t.Fatalf("SIGSEGV label = %q", got)
	}
	if got := FormatExitFailureLabel(134, ""); !strings.Contains(got, "SIGABRT") {
		t.Fatalf("exit 134 label = %q", got)
	}
	if got := FormatExitFailureLabel(3221225477, ""); !strings.Contains(got, "0xC0000005") || !strings.Contains(got, "STATUS_ACCESS_VIOLATION") {
		t.Fatalf("NTSTATUS unsigned label = %q", got)
	}
	if got := FormatExitFailureLabel(-1073741571, ""); !strings.Contains(got, "0xC00000FD") || !strings.Contains(got, "STATUS_STACK_OVERFLOW") {
		t.Fatalf("NTSTATUS signed overflow label = %q", got)
	}
	if got := FormatExitFailureLabel(3221226505, ""); !strings.Contains(got, "0xC0000409") || !strings.Contains(got, "STATUS_STACK_BUFFER_OVERRUN") {
		t.Fatalf("NTSTATUS buffer overrun label = %q", got)
	}
	if note := CrashDiagnosticNote(3221225477, ""); !strings.Contains(note, "STATUS_ACCESS_VIOLATION") {
		t.Fatalf("CrashDiagnosticNote = %q", note)
	}
}

func TestDetectWatchModeHint(t *testing.T) {
	if got := DetectWatchModeHint("npx vitest --watch"); got == "" {
		t.Fatal("expected watch hint for vitest --watch")
	}
	if got := DetectWatchModeHint("npm run dev"); got == "" {
		t.Fatal("expected watch hint for npm run dev")
	}
	if got := DetectWatchModeHint("vitest run"); got != "" {
		t.Fatalf("unexpected watch hint for finite command 'vitest run': %q", got)
	}
	if got := DetectWatchModeHint("git diff -w"); got != "" {
		t.Fatalf("unexpected watch hint for 'git diff -w': %q", got)
	}
}

func TestHydrateErrorContextBoundariesAndFrames(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()

	root, err := pathutil.ConfirmRoot(ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "main.go"), []byte("package main\n\nfunc run() {\n\tbadCall()\n\treturn\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=supersecret\nLINE2=ok\nLINE3=ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "leak.go")
	if err := os.WriteFile(outsideFile, []byte("package leak\nfunc x() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Normal workspace site gets +/-2 context lines.
	hydrated := HydrateErrorContext("src/main.go:4:2: undefined: badCall", root, "", 2000, true)
	if !strings.Contains(hydrated, "src/main.go:4:2:") || !strings.Contains(hydrated, "> 4 | \tbadCall()") {
		t.Fatalf("unexpected hydrated context:\n%s", hydrated)
	}

	// Already contains rendered code frames -> skip.
	withFrame := "error\n  3 | func run() {\n> 4 | \tbadCall()\nsrc/main.go:4:2: undefined"
	if got := HydrateErrorContext(withFrame, root, "", 2000, true); got != "" {
		t.Fatalf("expected skip when existing code frames present, got:\n%s", got)
	}

	// Sensitive files MUST be skipped even under default config (denySensitive = false).
	if err := os.MkdirAll(filepath.Join(ws, "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sens := range []string{".env.local", "id.pem", filepath.Join("conf", ".env")} {
		if err := os.WriteFile(filepath.Join(ws, sens), []byte("SECRET_TOKEN=leaked_value\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	absEnv := filepath.Join(ws, ".env")
	blocked := strings.Join([]string{
		".env:1: API_KEY problem",
		"./.env:1: API_KEY problem",
		"conf/.env:1: API_KEY problem",
		absEnv + ":2: LINE2 problem",
		".env.local:1: SECRET problem",
		"id.pem:1: KEY problem",
		outsideFile + ":1:1: escape",
	}, "\n")
	if got := HydrateErrorContext(blocked, root, "", 2000, false); got != "" {
		t.Fatalf("expected sensitive and escaping paths skipped even when denySensitive=false, got:\n%s", got)
	}
}

func TestCompactFailureSmallOutputNotMarkedTruncated(t *testing.T) {
	small := "FAIL: one short error\nexit 1"
	out, trunc := CompactFailureWithErrorAnchors(small, 2000)
	if out == "" {
		t.Fatal("expected small failure output returned")
	}
	if trunc {
		t.Fatalf("small failure output must not be marked truncated (got trunc=true)")
	}
}
