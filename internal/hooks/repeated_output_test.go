package hooks

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestPostToolUseRepeatedOutput(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "context.db")
	env := config.MapEnv{HomeDir: dir, CwdDir: dir, Vars: map[string]string{
		"AGY_DART_DB_PATH": dbPath, "AGY_DART_DISABLE_STALL_WATCHDOG": "1",
	}}
	const sid = "fold-owner"
	const command = "$v = 'job'; wsl echo $v"
	first := "log " + strings.Repeat("waiting ", 11) + "for input"
	second := "log " + strings.Repeat("运行中 ", 10) + "worker"
	raw := strings.Repeat(first+"\r\n"+second+"\r\n", 36) + "rollout_allowed=false\r\n" + first + "\r\n"
	post := func(result, cmd, failure string) string {
		t.Helper()
		code, out, stderr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": sid, "cwd": dir, "result": result, "error": failure,
			"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}, env)
		verdict := assertSingleJSONLineZeroStderr(t, code, out, stderr)
		replacement, _ := verdict["overwriteResult"].(string)
		return replacement
	}
	for _, tc := range []struct{ result, cmd, failure string }{
		{raw, command, "failed"},
		{"The tool's output was truncated\n" + raw, command, ""},
		{"Tool is running as a background task\n" + raw, command, ""},
		{raw, "agy-dart cli-filter --rule generic", ""},
		{raw + "\nAuthorization: Bearer abcdefghijklmnopqrstuvwxyz123456", command, ""},
		{raw + "[=L1]", command, ""},
		{raw + "\x00", command, ""},
		{raw + strings.Repeat("!", (10<<10)-len(raw)), command, ""},
		{strings.Repeat("x", 5000), command, ""},
	} {
		if out := post(tc.result, tc.cmd, tc.failure); out != "" {
			t.Fatalf("unexpected rewrite: %.100s", out)
		}
	}
	out := post(raw, command, "")
	if len(out) >= len(raw) || !strings.HasPrefix(out, first+"\r\n"+second+"\r\n[=L1]\r\n[=L2]\r\n") ||
		!strings.Contains(out, "\nrollout_allowed=false\r\n[=L1]") || strings.Count(out, "[=L1]") != 36 {
		t.Fatalf("expected lossless ordered repeat references, got %.300s", out)
	}
	source := regexp.MustCompile(`ctx_search\(sourceId:\s*"([^"]+)"`).FindStringSubmatch(out)
	if len(source) != 2 || !strings.Contains(out, sid) {
		t.Fatalf("missing original: %s", out)
	}
	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stats, err := db.Stats(sid, 0)
	if err != nil || stats.Calls != 1 || stats.TotalRawBytes != int64(len(raw)) || stats.TotalReturnedBytes != int64(len(out)) {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	window, err := db.ChunkWindow(store.ChunkWindowQuery{SessionID: sid, Worktree: dir, Scope: "session", SourceID: source[1], Around: 5})
	if err != nil || window == nil {
		t.Fatalf("read back: %v", err)
	}
	var chunks []string
	for _, chunk := range window.Chunks {
		chunks = append(chunks, chunk.Body)
	}
	if strings.Join(chunks, "") != raw {
		t.Fatal("stored log changed")
	}
	// A stale binding would make ctx_search reject the source after a workspace switch.
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(sid), store.SessionWorkspace{Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if post(raw, command, "") != "" {
		t.Fatal("rewrote a log that the bound workspace cannot open")
	}
	if err := store.DelMeta(db.Q, store.KeySessionWorkspace(sid)); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePreference(sid, "paused", true); err != nil {
		t.Fatal(err)
	}
	if post(raw, command, "") != "" {
		t.Fatal("rewrote a paused session")
	}
	env.Vars["AGY_DART_DB_PATH"] = dir
	if post(raw, command, "") != "" {
		t.Fatal("rewrote a result without a writable archive")
	}
}
