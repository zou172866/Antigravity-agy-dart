package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/utf8cap"
)

func TestDenySensitiveForFailsClosed(t *testing.T) {
	cases := []struct {
		guard string
		want  bool
	}{
		{"off", false},
		{"OFF", false},
		{"allow", false},
		{"ignore", false},
		{"deny", true},
		{"strict", true},
		{"block", true},
		{"warn", true},
		{"unknown-typo", true},
		{"", true},
	}
	for _, tc := range cases {
		if got := denySensitiveFor(config.Snapshot{SensitiveFileGuard: tc.guard}); got != tc.want {
			t.Errorf("denySensitiveFor(%q) = %v, want %v", tc.guard, got, tc.want)
		}
	}
}

func TestSensitiveFileGuardFailClosedAndDirWalkConsistency(t *testing.T) {
	h := newTestHarness(t, mcp.Full, map[string]string{
		"AGY_DART_SENSITIVE_FILE_GUARD": "off",
	})
	if err := os.WriteFile(filepath.Join(h.wsDir, "ok.txt"), []byte("SAFE_NEEDLE ok content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.wsDir, ".env"), []byte("ENV_NEEDLE=top_secret_val\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Symlink(".env", filepath.Join(h.wsDir, "alias.txt"))
	}

	callTool := func(d Deps, name string, args map[string]any) mcp.Payload {
		t.Helper()
		raw, _ := json.Marshal(args)
		for _, tl := range Tools(d) {
			if tl.Name == name {
				return tl.Call(context.Background(), mcp.Call{Args: raw}).Fit(utf8cap.Budget(utf8cap.MaxWireBytes))
			}
		}
		t.Fatalf("tool %s not found", name)
		return mcp.Payload{}
	}

	// Directory walks always skip sensitive files even under explicit "off".
	dirOff := callTool(h.deps, "ctx_index", map[string]any{"cwd": h.wsDir, "path": "."})
	if dirOff.IsError {
		t.Fatalf("ctx_index dir (off) failed: %s", dirOff.Text)
	}
	var idxResp struct {
		SourceID string         `json:"sourceId"`
		Skipped  map[string]int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(dirOff.Text), &idxResp); err != nil {
		t.Fatalf("decode ctx_index (off) json: %v\n%s", err, dirOff.Text)
	}
	wantOffSkip := 1
	if runtime.GOOS != "windows" {
		wantOffSkip = 2
	}
	if idxResp.Skipped["sensitive"] < wantOffSkip {
		t.Fatalf("expected skipped.sensitive>=%d even when sensitiveFileGuard=off, got %v", wantOffSkip, idxResp.Skipped)
	}
	jitOff := callTool(h.deps, "ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    ".",
		"queries": []string{"ENV_NEEDLE"},
	})
	if jitOff.IsError || strings.Contains(jitOff.Text, "top_secret_val") || !strings.Contains(jitOff.Text, `"totalMatches":0`) {
		t.Fatalf("expected jitIndexTargets dir walk to skip .env even when sensitiveFileGuard=off, got (err=%v): %s", jitOff.IsError, jitOff.Text)
	}
	// Explicit single-file target still honors sensitiveFileGuard=off (with redaction).
	singleOff := callTool(h.deps, "ctx_index", map[string]any{"cwd": h.wsDir, "path": ".env"})
	if singleOff.IsError {
		t.Fatalf("expected explicit single-file ctx_index(.env) to succeed when sensitiveFileGuard=off, got: %s", singleOff.Text)
	}

	// Under "deny", indexDirectory skips .env AND symlink alias.txt -> .env via realTarget check.
	hDeny := newTestHarness(t, mcp.Full, map[string]string{
		"AGY_DART_SENSITIVE_FILE_GUARD": "deny",
	})
	if err := os.WriteFile(filepath.Join(hDeny.wsDir, "ok.txt"), []byte("SAFE_DENY ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hDeny.wsDir, ".env"), []byte("ENV_DENY=secret_deny_val\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(".env", filepath.Join(hDeny.wsDir, "alias.txt")); err != nil {
			t.Fatal(err)
		}
	}
	dirDeny := callTool(hDeny.deps, "ctx_index", map[string]any{"cwd": hDeny.wsDir, "path": "."})
	if dirDeny.IsError {
		t.Fatalf("ctx_index dir (deny) failed: %s", dirDeny.Text)
	}
	var denyResp struct {
		Skipped map[string]int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(dirDeny.Text), &denyResp); err != nil {
		t.Fatalf("decode ctx_index (deny) json: %v\n%s", err, dirDeny.Text)
	}
	wantSkip := 1
	if runtime.GOOS != "windows" {
		wantSkip = 2
	}
	if denyResp.Skipped["sensitive"] < wantSkip {
		t.Fatalf("expected skipped.sensitive>=%d under deny (including symlink realTarget), got %v", wantSkip, denyResp.Skipped)
	}

	// Direct indexDirectory and jitIndexTargets with unknown/typo mode must fail closed.
	db, err := hDeny.deps.openStore()
	if err != nil {
		t.Fatal(err)
	}
	cr, err := pathutil.ConfirmRoot(hDeny.wsDir)
	if err != nil {
		t.Fatal(err)
	}
	unknownSnap := config.Snapshot{SensitiveFileGuard: "unknown-mode", SecretRedaction: true}
	depth := 2
	_, _, _, jitErr := hDeny.deps.jitIndexTargets(context.Background(), db, cr, unknownSnap, identity.SessionID("s"), []string{".env"}, &depth)
	if jitErr == nil || !strings.Contains(strings.ToLower(jitErr.Error()), "blocked") {
		t.Fatalf("expected jitIndexTargets to fail closed on unknown sensitiveFileGuard, got: %v", jitErr)
	}
	if strings.Contains(jitErr.Error(), "set to 'deny'") || !strings.Contains(jitErr.Error(), `"unknown-mode"`) {
		t.Fatalf("expected jitIndexTargets error to report actual mode instead of 'deny', got: %v", jitErr)
	}

	// "warn" mode still fails closed in non-hook tools, but error message names 'warn' rather than 'deny'.
	hWarn := newTestHarness(t, mcp.Full, map[string]string{
		"AGY_DART_SENSITIVE_FILE_GUARD": "warn",
	})
	if err := os.WriteFile(filepath.Join(hWarn.wsDir, ".env"), []byte("WARN_SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	warnIdx := callTool(hWarn.deps, "ctx_index", map[string]any{"cwd": hWarn.wsDir, "path": ".env"})
	if !warnIdx.IsError || !strings.Contains(warnIdx.Text, "'warn'") || strings.Contains(warnIdx.Text, "set to 'deny'") {
		t.Fatalf("expected ctx_index(.env) under warn to report 'warn' rather than 'deny', got (err=%v): %s", warnIdx.IsError, warnIdx.Text)
	}

	// Invalid env value reports coerced diagnostic in both ctx_index and ctx_doctor.
	hBad := newTestHarness(t, mcp.Full, map[string]string{
		"AGY_DART_SENSITIVE_FILE_GUARD": "bogus-typo",
	})
	if err := os.WriteFile(filepath.Join(hBad.wsDir, ".env"), []byte("BAD_SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badIdx := callTool(hBad.deps, "ctx_index", map[string]any{"cwd": hBad.wsDir, "path": ".env"})
	if !badIdx.IsError || !strings.Contains(badIdx.Text, "bogus-typo") || !strings.Contains(badIdx.Text, "coerced to 'deny'") {
		t.Fatalf("expected ctx_index(.env) under invalid guard to report coercion, got (err=%v): %s", badIdx.IsError, badIdx.Text)
	}
	badDoc := callTool(hBad.deps, "ctx_doctor", map[string]any{"cwd": hBad.wsDir})
	if badDoc.IsError || !strings.Contains(badDoc.Text, "sensitiveFileGuardWarning") || !strings.Contains(badDoc.Text, "bogus-typo") {
		t.Fatalf("expected ctx_doctor to surface sensitiveFileGuardWarning for invalid guard, got (err=%v): %s", badDoc.IsError, badDoc.Text)
	}
}

func TestCtxExecuteFailsClosedOnUnresolvableSymlink(t *testing.T) {
	h := newTestHarness(t, mcp.Full, map[string]string{
		"AGY_DART_SENSITIVE_FILE_GUARD": "deny",
	})
	linkPath := filepath.Join(h.wsDir, "dangling_script.sh")
	if err := os.Symlink(filepath.Join(h.wsDir, "missing-target.sh"), linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on Windows without privilege: %v", err)
		}
		t.Fatalf("create dangling symlink: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{
		"cwd":      h.wsDir,
		"file":     "dangling_script.sh",
		"language": "shell",
	})
	var execTool mcp.Tool
	for _, tl := range Tools(h.deps) {
		if tl.Name == "ctx_execute" {
			execTool = tl
			break
		}
	}
	resp := execTool.Call(context.Background(), mcp.Call{Args: raw}).Fit(utf8cap.Budget(utf8cap.MaxWireBytes))
	if !resp.IsError || !strings.Contains(resp.Text, "symlink resolution failed") {
		t.Fatalf("expected ctx_execute to fail closed on dangling symlink, got (err=%v): %s", resp.IsError, resp.Text)
	}
}
