package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/utf8cap"
)

const maxCheckpointFiles = 30

type ModifiedFileEntry struct {
	Path      string `json:"path"`
	Edits     int    `json:"edits"`
	LastTool  string `json:"lastTool,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type VerificationSlot struct {
	Command        string `json:"command"`
	RuleID         string `json:"ruleId,omitempty"`
	CheckKey       string `json:"checkKey,omitempty"`
	OK             bool   `json:"ok"`
	Outcome        string `json:"outcome"`
	ExitCode       *int   `json:"exitCode"`
	Summary        string `json:"summary,omitempty"`
	FailureExcerpt string `json:"failureExcerpt,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	TimedOut       bool   `json:"timedOut,omitempty"`
	At             string `json:"at"`
}

type SessionCheckpoint struct {
	Worktree          string            `json:"worktree"`
	ModifiedFiles     []string          `json:"modifiedFiles"`
	ModifiedFileCount int               `json:"modifiedFileCount"`
	LastTest          *VerificationSlot `json:"lastTest"`
	LastBuild         *VerificationSlot `json:"lastBuild"`
	UpdatedAt         string            `json:"updatedAt,omitempty"`
}

type Verification struct {
	Kind           string
	Command        string
	RuleID         string
	CheckKey       string
	ExitCode       *int
	Passed         *bool
	Outcome        string
	TimedOut       bool
	Summary        string
	FailureExcerpt string
	SourceID       string
	Worktree       string
}

type FileStat struct {
	MtimeMs  float64
	FileSize int64
}

func normCheckpointFileKey(p string) string {
	slashed := strings.ReplaceAll(p, "\\", "/")
	if runtime.GOOS == "windows" {
		return strings.ToLower(slashed)
	}
	return slashed
}

func (q Q) Checkpoint(sess identity.SessionID) (SessionCheckpoint, error) {
	sid := normSessionID(sess)
	var row *sql.Row
	if sid == "all" || sid == "lifetime" || sid == "app" {
		row = q.qe.QueryRow("SELECT worktree, modified_files_json, last_test_json, last_build_json, updated_at FROM session_checkpoints ORDER BY updated_ts DESC LIMIT 1")
	} else {
		row = q.qe.QueryRow("SELECT worktree, modified_files_json, last_test_json, last_build_json, updated_at FROM session_checkpoints WHERE session_id = ?", sid)
	}

	var wt, modJSON, updatedAt string
	var testJSON, buildJSON sql.NullString
	err := row.Scan(&wt, &modJSON, &testJSON, &buildJSON, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionCheckpoint{ModifiedFiles: []string{}}, nil
	}
	if err != nil {
		return SessionCheckpoint{}, err
	}

	var entries []ModifiedFileEntry
	_ = json.Unmarshal([]byte(modJSON), &entries)
	files := make([]string, 0, min(20, len(entries)))
	for i := len(entries) - 1; i >= 0 && len(files) < 20; i-- {
		if entries[i].Path != "" {
			files = append(files, entries[i].Path)
		}
	}

	var lastTest, lastBuild *VerificationSlot
	if testJSON.Valid && testJSON.String != "" {
		var slot VerificationSlot
		if json.Unmarshal([]byte(testJSON.String), &slot) == nil {
			lastTest = &slot
		}
	}
	if buildJSON.Valid && buildJSON.String != "" {
		var slot VerificationSlot
		if json.Unmarshal([]byte(buildJSON.String), &slot) == nil {
			lastBuild = &slot
		}
	}

	return SessionCheckpoint{
		Worktree:          wt,
		ModifiedFiles:     files,
		ModifiedFileCount: len(entries),
		LastTest:          lastTest,
		LastBuild:         lastBuild,
		UpdatedAt:         updatedAt,
	}, nil
}

func (q Q) RecordModifiedFile(sess identity.SessionID, filePaths []string, worktree, tool string) (SessionCheckpoint, error) {
	sid := normSessionID(sess)
	var cleaned []string
	for _, p := range filePaths {
		if t := strings.TrimSpace(p); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		return q.Checkpoint(sess)
	}

	now := time.Now().UnixMilli()
	nowIso := time.UnixMilli(now).UTC().Format(time.RFC3339Nano)

	var existingWt, modJSON string
	var testJSON, buildJSON sql.NullString
	err := q.qe.QueryRow(
		"SELECT worktree, modified_files_json, last_test_json, last_build_json FROM session_checkpoints WHERE session_id = ?",
		sid,
	).Scan(&existingWt, &modJSON, &testJSON, &buildJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SessionCheckpoint{}, err
	}

	var existing []ModifiedFileEntry
	if modJSON != "" {
		_ = json.Unmarshal([]byte(modJSON), &existing)
	}

	var orderedKeys []string
	byKey := make(map[string]ModifiedFileEntry)
	for _, item := range existing {
		if item.Path == "" {
			continue
		}
		k := normCheckpointFileKey(item.Path)
		if _, ok := byKey[k]; !ok {
			orderedKeys = append(orderedKeys, k)
		}
		byKey[k] = item
	}

	for _, rawPath := range cleaned {
		display := filepath.ToSlash(rawPath)
		if worktree != "" {
			if rel, relErr := filepath.Rel(worktree, rawPath); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel) {
				display = filepath.ToSlash(rel)
			}
		}
		k := normCheckpointFileKey(display)
		prev, existed := byKey[k]
		if existed {
			for i, ok := range orderedKeys {
				if ok == k {
					orderedKeys = append(orderedKeys[:i], orderedKeys[i+1:]...)
					break
				}
			}
		}
		lastTool := tool
		if lastTool == "" {
			lastTool = prev.LastTool
		}
		orderedKeys = append(orderedKeys, k)
		byKey[k] = ModifiedFileEntry{
			Path:      display,
			Edits:     prev.Edits + 1,
			LastTool:  lastTool,
			UpdatedAt: nowIso,
		}
	}

	if len(orderedKeys) > maxCheckpointFiles {
		orderedKeys = orderedKeys[len(orderedKeys)-maxCheckpointFiles:]
	}
	merged := make([]ModifiedFileEntry, 0, len(orderedKeys))
	for _, k := range orderedKeys {
		merged = append(merged, byKey[k])
	}
	mergedBytes, _ := json.Marshal(merged)
	effWt := worktree
	if effWt == "" {
		effWt = existingWt
	}

	if _, err := q.qe.Exec(`
		INSERT INTO session_checkpoints (session_id, worktree, modified_files_json, last_test_json, last_build_json, updated_ts, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			worktree = CASE WHEN excluded.worktree != '' THEN excluded.worktree ELSE session_checkpoints.worktree END,
			modified_files_json = excluded.modified_files_json,
			updated_ts = excluded.updated_ts,
			updated_at = excluded.updated_at
	`, sid, effWt, string(mergedBytes), testJSON, buildJSON, now, nowIso); err != nil {
		return SessionCheckpoint{}, err
	}

	return q.Checkpoint(sess)
}

func (q Q) RecordVerification(sess identity.SessionID, v Verification) (SessionCheckpoint, error) {
	sid := normSessionID(sess)
	now := time.Now().UnixMilli()
	nowIso := time.UnixMilli(now).UTC().Format(time.RFC3339Nano)
	isBuild := v.Kind == "build"
	isTimeout := v.Outcome == "timeout" || v.TimedOut

	ok := false
	if !isTimeout {
		if v.Passed != nil {
			ok = *v.Passed
		} else if v.ExitCode != nil {
			ok = *v.ExitCode == 0
		}
	}
	outcome := "fail"
	if isTimeout {
		outcome = "timeout"
	} else if ok {
		outcome = "pass"
	}

	slot := VerificationSlot{
		Command:  utf8cap.Truncate(strings.TrimSpace(v.Command), 140),
		RuleID:   v.RuleID,
		CheckKey: v.CheckKey,
		OK:       ok,
		Outcome:  outcome,
		ExitCode: v.ExitCode,
		Summary:  utf8cap.Truncate(strings.TrimSpace(v.Summary), 220),
		SourceID: v.SourceID,
		TimedOut: isTimeout,
		At:       nowIso,
	}
	if outcome == "fail" && strings.TrimSpace(v.FailureExcerpt) != "" {
		slot.FailureExcerpt = utf8cap.Truncate(strings.TrimSpace(v.FailureExcerpt), 500)
	}
	slotBytes, _ := json.Marshal(slot)
	slotStr := string(slotBytes)

	var testVal, buildVal sql.NullString
	if isBuild {
		buildVal = sql.NullString{String: slotStr, Valid: true}
	} else {
		testVal = sql.NullString{String: slotStr, Valid: true}
	}

	if _, err := q.qe.Exec(`
		INSERT INTO session_checkpoints (session_id, worktree, modified_files_json, last_test_json, last_build_json, updated_ts, updated_at)
		VALUES (?, ?, '[]', ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			worktree = CASE WHEN excluded.worktree != '' THEN excluded.worktree ELSE session_checkpoints.worktree END,
			last_test_json = CASE WHEN excluded.last_test_json IS NOT NULL THEN excluded.last_test_json ELSE session_checkpoints.last_test_json END,
			last_build_json = CASE WHEN excluded.last_build_json IS NOT NULL THEN excluded.last_build_json ELSE session_checkpoints.last_build_json END,
			updated_ts = excluded.updated_ts,
			updated_at = excluded.updated_at
	`, sid, v.Worktree, testVal, buildVal, now, nowIso); err != nil {
		return SessionCheckpoint{}, err
	}

	return q.Checkpoint(sess)
}

func (q Q) GetOutline(p pathutil.Abs, st FileStat, version string) ([]byte, int, bool) {
	norm := normalizeTrackPath(string(p))
	if norm == "" {
		return nil, 0, false
	}
	var mtime float64
	var size int64
	var lineCount int
	var symbolsJSON string
	err := q.qe.QueryRow(
		"SELECT mtime_ms, file_size, line_count, symbols_json FROM outline_cache WHERE file_path = ?",
		norm,
	).Scan(&mtime, &size, &lineCount, &symbolsJSON)
	if err != nil {
		return nil, 0, false
	}
	if math.Abs(mtime-st.MtimeMs) > 1 || size != st.FileSize {
		return nil, 0, false
	}
	if version != "" {
		var env struct {
			Version string          `json:"version"`
			Symbols json.RawMessage `json:"symbols"`
		}
		if json.Unmarshal([]byte(symbolsJSON), &env) != nil || env.Version != version || len(env.Symbols) == 0 {
			return nil, 0, false
		}
		_, _ = q.qe.Exec("UPDATE outline_cache SET updated_ts = ? WHERE file_path = ?", time.Now().UnixMilli(), norm)
		return env.Symbols, lineCount, true
	}
	_, _ = q.qe.Exec("UPDATE outline_cache SET updated_ts = ? WHERE file_path = ?", time.Now().UnixMilli(), norm)
	return []byte(symbolsJSON), lineCount, true
}

func (q Q) PutOutline(p pathutil.Abs, st FileStat, lineCount int, symbolsJSON []byte, maxEntries int) (bool, error) {
	norm := normalizeTrackPath(string(p))
	if norm == "" || len(symbolsJSON) == 0 || len(symbolsJSON) > MaxOutlineJSONBytes {
		return false, nil
	}
	if lineCount < 0 {
		lineCount = 0
	}
	now := time.Now().UnixMilli()
	if _, err := q.qe.Exec(`
		INSERT INTO outline_cache (file_path, mtime_ms, file_size, line_count, symbols_json, updated_ts)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(file_path) DO UPDATE SET
			mtime_ms = excluded.mtime_ms,
			file_size = excluded.file_size,
			line_count = excluded.line_count,
			symbols_json = excluded.symbols_json,
			updated_ts = excluded.updated_ts
	`, norm, st.MtimeMs, st.FileSize, lineCount, string(symbolsJSON), now); err != nil {
		return false, err
	}

	capLimit := maxEntries
	if capLimit <= 0 {
		capLimit = MaxOutlineCacheEntries
	}
	var cnt int
	if err := q.qe.QueryRow("SELECT COUNT(*) FROM outline_cache").Scan(&cnt); err == nil && cnt > capLimit {
		excess := cnt - capLimit
		if _, err := q.qe.Exec(`
			DELETE FROM outline_cache
			WHERE rowid IN (
				SELECT rowid FROM outline_cache
				ORDER BY updated_ts ASC, rowid ASC
				LIMIT ?
			)
		`, excess); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (q Q) DeleteOutline(paths []pathutil.Abs) (int64, error) {
	if len(paths) == 0 {
		res, err := q.qe.Exec("DELETE FROM outline_cache")
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	var total int64
	for _, p := range paths {
		norm := normalizeTrackPath(string(p))
		if norm == "" {
			continue
		}
		res, err := q.qe.Exec("DELETE FROM outline_cache WHERE file_path = ?", norm)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

func (q Q) GetRepoCache(workspaceDir pathutil.Abs, headSHA, kind string, maxAgeMs int64) (string, bool, error) {
	normDir := normalizeTrackPath(string(workspaceDir))
	if headSHA == "" {
		headSHA = "nogit"
	}
	if kind == "" {
		kind = "hotspots"
	}
	var payload string
	var updatedTs int64
	err := q.qe.QueryRow(
		"SELECT payload, updated_ts FROM repo_cache WHERE workspace_dir = ? AND head_sha = ? AND kind = ?",
		normDir, headSHA, kind,
	).Scan(&payload, &updatedTs)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if maxAgeMs > 0 && time.Now().UnixMilli()-updatedTs > maxAgeMs {
		return "", false, nil
	}
	return payload, true, nil
}

func (q Q) PutRepoCache(workspaceDir pathutil.Abs, headSHA, kind, payload string) error {
	normDir := normalizeTrackPath(string(workspaceDir))
	if headSHA == "" {
		headSHA = "nogit"
	}
	if kind == "" {
		kind = "hotspots"
	}
	now := time.Now().UnixMilli()
	if _, err := q.qe.Exec(
		"DELETE FROM repo_cache WHERE workspace_dir = ? AND kind = ? AND head_sha != ?",
		normDir, kind, headSHA,
	); err != nil {
		return fmt.Errorf("store: prune repo_cache: %w", err)
	}
	_, err := q.qe.Exec(`
		INSERT INTO repo_cache (workspace_dir, head_sha, kind, payload, updated_ts)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(workspace_dir, head_sha, kind) DO UPDATE SET
			payload = excluded.payload,
			updated_ts = excluded.updated_ts
	`, normDir, headSHA, kind, payload, now)
	return err
}
