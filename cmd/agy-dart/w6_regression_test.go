package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/proc"
	"agy-dart/internal/utf8cap"
)

func TestCLISearchAllFailAndSliceContentNotMisclassified(t *testing.T) {
	ws := t.TempDir()
	// Literal text mimics old Markdown header parser failure pattern.
	doc := "header\n\n## Slice: fake.go (1 lines)\nERROR: not a real failure\n"
	if err := os.WriteFile(filepath.Join(ws, "doc.txt"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	env := config.MapEnv{HomeDir: ws, CwdDir: ws}

	var out, errBuf bytes.Buffer
	code := runWithEnv([]string{"search", "--cwd", ws, "--type", "regex", "[unclosed"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	}, env)
	if code != 1 {
		t.Fatalf("expected search with all failing queries to exit 1, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = runWithEnv([]string{"slice", "--cwd", ws, "doc.txt:1-5"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	}, env)
	if code != 0 {
		t.Fatalf("expected slice of file containing '## Slice:/ERROR:' literal to exit 0, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = runWithEnv([]string{"slice", "--cwd", ws, "missing.txt:1-5"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	}, env)
	if code != 1 {
		t.Fatalf("expected slice of missing file to exit 1, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
}

func TestRunOutlineGuardsAndRenderCompactAgentRules(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	var bigGo strings.Builder
	bigGo.WriteString("package big\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&bigGo, "func FuncNumber%03d() int { return %d }\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(ws, "big.go"), []byte(bigGo.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	envDeny := config.MapEnv{
		HomeDir: ws,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_SENSITIVE_FILE_GUARD": "deny"},
	}

	var out, errBuf bytes.Buffer
	if code := runWithEnv([]string{"outline", ".env"}, proc.Stdio{In: strings.NewReader(""), Out: &out, Err: &errBuf}, envDeny); code != 1 {
		t.Fatalf("expected outline .env blocked under deny, got code=%d stderr=%s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := runWithEnv([]string{"outline", "bin.dat"}, proc.Stdio{In: strings.NewReader(""), Out: &out, Err: &errBuf}, envDeny); code != 1 {
		t.Fatalf("expected outline binary file rejected, got code=%d stderr=%s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := runWithEnv([]string{"outline", "--json", "big.go"}, proc.Stdio{In: strings.NewReader(""), Out: &out, Err: &errBuf}, envDeny); code != 0 {
		t.Fatalf("expected outline --json big.go exit 0, got code=%d stderr=%s", code, errBuf.String())
	}
	if out.Len() > utf8cap.MaxWireBytes {
		t.Fatalf("expected outline --json capped <= %d bytes, got %d", utf8cap.MaxWireBytes, out.Len())
	}
	var doc struct {
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || !doc.Truncated {
		t.Fatalf("expected valid truncated JSON, err=%v truncated=%v", err, doc.Truncated)
	}

	onlyDoc := renderCompactAgentRules([]string{"ctx_doctor"}, "agy-dart")
	if !strings.Contains(onlyDoc, "`ctx_doctor`") || strings.Contains(onlyDoc, "`ctx_stats`") {
		t.Fatalf("expected only ctx_doctor in rules, got:\n%s", onlyDoc)
	}
	onlyStats := renderCompactAgentRules([]string{"ctx_stats"}, "agy-dart")
	if !strings.Contains(onlyStats, "`ctx_stats`") || strings.Contains(onlyStats, "`ctx_doctor`") {
		t.Fatalf("expected only ctx_stats in rules, got:\n%s", onlyStats)
	}
}
