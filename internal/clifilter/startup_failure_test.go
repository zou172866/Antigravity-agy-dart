package clifilter

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
)

func TestCLIStartupFailureReplacesPassAndRecordsZeroChildBytes(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
			"HOME":             ws,
			"USERPROFILE":      ws,
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	sess := identity.SessionID("cli-startup-test")
	passed := true
	ec0 := 0
	if _, err := db.RecordVerification(sess, store.Verification{
		Kind:     "test",
		Command:  "go test ./...",
		RuleID:   "test-runner",
		ExitCode: &ec0,
		Passed:   &passed,
		Outcome:  "pass",
		Summary:  "1 passed",
		Worktree: ws,
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	regFile := filepath.Join(ws, "regular.txt")
	if err := os.WriteFile(regFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for _, target := range []string{"missing_subdir", "regular.txt"} {
		cmd := "cd " + target + " && go test ./..."
		var stdout, stderr bytes.Buffer
		code := Main([]string{
			"--rule", "test-runner",
			"--b64", b64(cmd),
			"--session", b64(string(sess)),
		}, proc.Stdio{Out: &stdout, Err: &stderr}, env)
		if code != 1 {
			t.Fatalf("%s: expected exit 1, got %d (stderr=%q)", target, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), target) {
			t.Fatalf("%s: expected diagnostic on stderr, got %q", target, stderr.String())
		}
		db, err = store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() { _ = db.Close() }()
			cp, err := db.CheckpointRaw(sess)
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil || cp.LastTest.OK || cp.LastTest.Outcome != "fail" || !strings.Contains(cp.LastTest.Summary, target) {
				t.Fatalf("%s: expected failed lastTest replacing pass, got %+v", target, cp.LastTest)
			}
			st, err := db.Stats(sess, 0)
			if err != nil {
				t.Fatal(err)
			}
			if st.TotalRawBytes != 0 {
				t.Fatalf("%s: expected 0 raw child bytes on startup failure, got %d", target, st.TotalRawBytes)
			}
		}()
	}
}
