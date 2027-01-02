package sqlite

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFTS5PorterTrigramAndWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "context.db")
	db, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}

	ddl := `
CREATE VIRTUAL TABLE chunks USING fts5(content, tokenize='porter unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE chunks_tri USING fts5(content, tokenize='trigram');
`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatalf("create fts5 tables: %v", err)
	}

	if _, err := db.Exec(`INSERT INTO chunks(content) VALUES ('configuring café stemming indexes')`); err != nil {
		t.Fatalf("insert porter: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO chunks_tri(content) VALUES ('sub_identifier_token_refresh')`); err != nil {
		t.Fatalf("insert trigram: %v", err)
	}

	var porterHits int
	if err := db.QueryRow(`SELECT count(*) FROM chunks WHERE chunks MATCH '"configure" "cafe" "stem"'`).Scan(&porterHits); err != nil {
		t.Fatalf("query porter: %v", err)
	}
	if porterHits != 1 {
		t.Fatalf("porterHits = %d, want 1", porterHits)
	}

	var triHits int
	if err := db.QueryRow(`SELECT count(*) FROM chunks_tri WHERE chunks_tri MATCH '"token_ref"'`).Scan(&triHits); err != nil {
		t.Fatalf("query trigram: %v", err)
	}
	if triHits != 1 {
		t.Fatalf("triHits = %d, want 1", triHits)
	}
}

func TestConcurrentGoroutineWritesSerialized(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")
	db, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, val TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	const workers = 12
	const writesPerWorker = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*writesPerWorker)

	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range writesPerWorker {
				if _, err := db.Exec(`INSERT INTO items(val) VALUES (?)`, fmt.Sprintf("w%d-%d", id, i)); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent insert failed: %v", err)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM items`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != workers*writesPerWorker {
		t.Fatalf("count = %d, want %d", count, workers*writesPerWorker)
	}
}

func TestReadOnlyRejectsMissingAndWrites(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	if _, err := Open(missing, Options{ReadOnly: true}); err == nil {
		t.Fatal("expected error opening missing DB with ReadOnly: true")
	}

	dbPath := filepath.Join(t.TempDir(), "ro.db")
	rw, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open rw: %v", err)
	}
	if _, err := rw.Exec(`CREATE TABLE t (x INT); INSERT INTO t VALUES (1);`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	_ = rw.Close()

	ro, err := Open(dbPath, Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("Open ro: %v", err)
	}
	defer ro.Close()

	if _, err := ro.Exec(`INSERT INTO t VALUES (2)`); err == nil {
		t.Fatal("expected write to fail on ReadOnly DB")
	}

	var got int
	if err := ro.QueryRow(`SELECT x FROM t`).Scan(&got); err != nil || got != 1 {
		t.Fatalf("expected ReadOnly select to succeed with 1, got %d err=%v", got, err)
	}
	if stats := ro.Stats(); stats.MaxOpenConnections != 1 {
		t.Fatalf("expected ReadOnly MaxOpenConnections=1, got %d", stats.MaxOpenConnections)
	}
}

func TestReadOnlyWALAllowsReadsRejectsWritesAndSkipsCheckpoint(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wal-ro.db")
	rw, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open rw: %v", err)
	}
	if _, err := rw.Exec(`CREATE TABLE items (v INT); INSERT INTO items VALUES (42);`); err != nil {
		_ = rw.Close()
		t.Fatalf("seed wal db: %v", err)
	}

	ro, err := Open(dbPath, Options{ReadOnly: true})
	if err != nil {
		_ = rw.Close()
		t.Fatalf("Open ro: %v", err)
	}

	var v int
	if err := ro.QueryRow(`SELECT v FROM items`).Scan(&v); err != nil || v != 42 {
		_ = ro.Close()
		_ = rw.Close()
		t.Fatalf("expected 42 from ro WAL read, got %d err=%v", v, err)
	}
	if _, err := ro.Exec(`INSERT INTO items VALUES (99)`); err == nil {
		_ = ro.Close()
		_ = rw.Close()
		t.Fatal("expected write to fail on ReadOnly WAL DB")
	}
	if err := ro.Close(); err != nil {
		_ = rw.Close()
		t.Fatalf("close ro: %v", err)
	}
	_ = rw.Close()
}

func TestChildProcessZeroByteStderr(t *testing.T) {
	if os.Getenv("AGY_DART_TEST_SQLITE_STDERR") == "1" {
		dbPath := os.Getenv("AGY_DART_TEST_SQLITE_DB")
		if dbPath == "" {
			dbPath = filepath.Join(os.TempDir(), fmt.Sprintf("agy-sqlite-stderr-%d.db", os.Getpid()))
		}

		db, err := Open(dbPath, Options{})
		if err != nil {
			os.Exit(2)
		}
		if _, err := db.Exec(`CREATE VIRTUAL TABLE f USING fts5(body, tokenize='porter unicode61 remove_diacritics 2'); INSERT INTO f(body) VALUES ('hello world');`); err != nil {
			_ = db.Close()
			os.Exit(3)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM f WHERE f MATCH 'hello'`).Scan(&n); err != nil || n != 1 {
			_ = db.Close()
			os.Exit(4)
		}
		_ = db.Close()
		os.Exit(0)
	}

	dbPath := filepath.Join(t.TempDir(), "stderr-test.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestChildProcessZeroByteStderr$")
	cmd.Env = append(os.Environ(),
		"AGY_DART_TEST_SQLITE_STDERR=1",
		"AGY_DART_TEST_SQLITE_DB="+dbPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("child failed: %v (stderr=%q)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected 0 bytes on stderr, got %d bytes: %q", stderr.Len(), stderr.String())
	}
}

func TestReadOnlyURIPathEscapesHashAndPercent(t *testing.T) {
	specialDir := filepath.Join(t.TempDir(), "dir#1%20test")
	dbPath := filepath.Join(specialDir, "wal#test%db.db")

	rw, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open rw: %v", err)
	}
	if _, err := rw.Exec(`CREATE TABLE notes (body TEXT); INSERT INTO notes VALUES ('escaped-ok');`); err != nil {
		_ = rw.Close()
		t.Fatalf("seed db: %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("close rw: %v", err)
	}

	ro, err := Open(dbPath, Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("Open ro with special chars: %v", err)
	}
	defer ro.Close()

	var body string
	if err := ro.QueryRow(`SELECT body FROM notes`).Scan(&body); err != nil || body != "escaped-ok" {
		t.Fatalf("expected 'escaped-ok' from ro db, got %q err=%v", body, err)
	}
	if _, err := ro.Exec(`INSERT INTO notes VALUES ('should-fail')`); err == nil {
		t.Fatal("expected write to fail on ReadOnly DB")
	}
}

func TestBackupToSafety(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src.db")
	rw, err := Open(src, Options{})
	if err != nil {
		t.Fatalf("Open src: %v", err)
	}
	if _, err := rw.Exec(`CREATE TABLE notes (id INT PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'snap-ok');`); err != nil {
		_ = rw.Close()
		t.Fatalf("seed src: %v", err)
	}
	// Keep rw open with uncheckpointed WAL data to verify WAL-safe read-only VACUUM INTO.
	dst := filepath.Join(tmp, "snap.db")
	if err := BackupTo(src, dst, 5*time.Second); err != nil {
		_ = rw.Close()
		t.Fatalf("BackupTo: %v", err)
	}
	_ = rw.Close()

	// Snapshot must be readable and WAL-free.
	if _, err := os.Stat(dst + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("expected WAL-free snapshot, found -wal sidecar")
	}
	ro, err := Open(dst, Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("Open snapshot: %v", err)
	}
	var body string
	if err := ro.QueryRow(`SELECT body FROM notes WHERE id = 1`).Scan(&body); err != nil || body != "snap-ok" {
		_ = ro.Close()
		t.Fatalf("snapshot body=%q err=%v, want snap-ok", body, err)
	}
	_ = ro.Close()

	// Refuses to overwrite existing destination file without modifying it.
	sentinel := []byte("preserve-existing-backup")
	existing := filepath.Join(tmp, "existing.db")
	if err := os.WriteFile(existing, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := BackupTo(src, existing, 5*time.Second); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist on existing target, got %v", err)
	}
	if got, _ := os.ReadFile(existing); string(got) != string(sentinel) {
		t.Fatalf("existing backup was modified")
	}

	// Refuses to overwrite when only a sidecar (-wal/-shm/-journal) exists.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		target := filepath.Join(tmp, "sidecar_"+suffix+".db")
		sidecar := target + suffix
		if err := os.WriteFile(sidecar, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := BackupTo(src, target, 5*time.Second); !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist when %s exists, got %v", suffix, err)
		}
		if got, _ := os.ReadFile(sidecar); string(got) != string(sentinel) {
			t.Fatalf("sidecar %s was modified", suffix)
		}
	}
}
