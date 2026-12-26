// Package fixture seeds isolated stores for the verification drivers.
package fixture

import (
	"os"
	"path/filepath"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func SeedHandoff(homeDir, dbPath, workspace string) error {
	logs := filepath.Join(homeDir, ".gemini", "antigravity", "brain", "verify-handoff", ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0700); err != nil {
		return err
	}
	input := `{"type":"USER_INPUT","step_index":1,"created_at":"2026-01-01T00:00:00Z","content":"禁止修改 VerifyTranscript.ts。"}`
	if err := os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte(input+"\n"), 0600); err != nil {
		return err
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("verify-handoff"), store.SessionWorkspace{Cwd: workspace, UpdatedTs: time.Now().UnixMilli()}); err != nil {
		return err
	}
	code, passed := 1, false
	_, err = db.RecordVerification("verify-handoff", store.Verification{
		Worktree: workspace, Kind: "test", Command: "go test ./VerifyCheckpoint", ExitCode: &code, Passed: &passed,
		Summary: "FAIL VerifyCheckpoint", FailureExcerpt: "FAIL VerifyCheckpoint",
	})
	return err
}

func SeedStats(dbPath string) error {
	// RecordEvent fills in missing output bytes. Only a pre-migration row has SQL NULL.
	db, err := sqlite.Open(dbPath, sqlite.Options{BusyTimeout: 5 * time.Second})
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO events
 (session_id,worktree,agent,kind,sandbox_bytes,returned_bytes,output_bytes,created_at)
 VALUES ('verify-cost','.','verify','execution',8,12,12,?1),
        ('verify-cost','.','verify','execution',900,500,NULL,?1),
        ('verify-cost','.','verify','dedup',300,7,7,?1),
        ('verify-cap','.','verify','execution',10000,1,1,?1)`, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
