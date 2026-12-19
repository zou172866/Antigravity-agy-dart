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

type BatchCheckItem struct {
	Name           string `json:"name,omitempty"`
	Command        string `json:"command"`
	Cwd            string `json:"-"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	FailureExcerpt string `json:"failureExcerpt,omitempty"`
}

type UnresolvedFailure struct {
	Kind           string `json:"kind,omitempty"`
	Name           string `json:"name,omitempty"`
	Command        string `json:"command"`
	CheckKey       string `json:"checkKey,omitempty"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	Summary        string `json:"summary,omitempty"`
	FailureExcerpt string `json:"failureExcerpt,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	At             string `json:"at,omitempty"`
}

type VerificationSlot struct {
	Command                   string              `json:"command"`
	Name                      string              `json:"name,omitempty"`
	RuleID                    string              `json:"ruleId,omitempty"`
	CheckKey                  string              `json:"checkKey,omitempty"`
	OK                        bool                `json:"ok"`
	Outcome                   string              `json:"outcome"`
	ExitCode                  *int                `json:"exitCode"`
	Summary                   string              `json:"summary,omitempty"`
	FailureExcerpt            string              `json:"failureExcerpt,omitempty"`
	SourceID                  string              `json:"sourceId,omitempty"`
	TimedOut                  bool                `json:"timedOut,omitempty"`
	BatchTotalCount           int                 `json:"batchTotalCount,omitempty"`
	BatchCommands             []BatchCheckItem    `json:"batchCommands,omitempty"`
	UnresolvedCount           int                 `json:"unresolvedCount,omitempty"`
	UnresolvedFailures        []UnresolvedFailure `json:"unresolvedFailures,omitempty"`
	UnresolvedFailuresOmitted int                 `json:"unresolvedFailuresOmitted,omitempty"`
	At                        string              `json:"at"`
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
	Kind            string
	Name            string
	Command         string
	RuleID          string
	CheckKey        string
	ExitCode        *int
	Passed          *bool
	Outcome         string
	TimedOut        bool
	Summary         string
	FailureExcerpt  string
	SourceID        string
	Worktree        string
	Cwd             string
	BatchCommands   []BatchCheckItem
	PassedCommands  []BatchCheckItem
	FailedCommands  []BatchCheckItem
	BatchTotalCount int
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

func normalizeSlotUnresolvedCount(slot *VerificationSlot) {
	if slot == nil || len(slot.UnresolvedFailures) == 0 {
		return
	}
	if slot.UnresolvedCount < len(slot.UnresolvedFailures) {
		slot.UnresolvedCount = len(slot.UnresolvedFailures)
	}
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
			normalizeSlotUnresolvedCount(&slot)
			lastTest = &slot
		}
	}
	if buildJSON.Valid && buildJSON.String != "" {
		var slot VerificationSlot
		if json.Unmarshal([]byte(buildJSON.String), &slot) == nil {
			normalizeSlotUnresolvedCount(&slot)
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

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func extractPriorFailures(raw sql.NullString, fallbackKind string) (VerificationSlot, []UnresolvedFailure, bool) {
	if !raw.Valid || raw.String == "" {
		return VerificationSlot{}, nil, false
	}
	var s VerificationSlot
	if json.Unmarshal([]byte(raw.String), &s) != nil {
		return VerificationSlot{}, nil, false
	}
	var failures []UnresolvedFailure
	if len(s.UnresolvedFailures) > 0 {
		for _, f := range s.UnresolvedFailures {
			if f.Kind == "" {
				f.Kind = fallbackKind
			}
			f.CheckKey = canonicalizeCheckKey(f.CheckKey, f.Kind, f.Name, f.Command, "", "")
			failures = append(failures, f)
		}
	} else if !s.OK && !s.TimedOut && s.Command != "" {
		ck := canonicalizeCheckKey(s.CheckKey, fallbackKind, s.Name, s.Command, "", "")
		failures = append(failures, UnresolvedFailure{
			Kind:           fallbackKind,
			Name:           s.Name,
			Command:        s.Command,
			CheckKey:       ck,
			ExitCode:       cloneIntPtr(s.ExitCode),
			Summary:        s.Summary,
			FailureExcerpt: s.FailureExcerpt,
			SourceID:       s.SourceID,
			At:             s.At,
		})
	}
	return s, failures, true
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

	kindName := "test"
	col := "last_test_json"
	if isBuild {
		kindName = "build"
		col = "last_build_json"
	}
	effBase := v.Cwd
	if effBase == "" {
		effBase = v.Worktree
	}

	slot := VerificationSlot{
		Command:         utf8cap.Truncate(strings.TrimSpace(v.Command), 140),
		Name:            utf8cap.Truncate(strings.TrimSpace(v.Name), 60),
		RuleID:          v.RuleID,
		CheckKey:        v.CheckKey,
		OK:              ok,
		Outcome:         outcome,
		ExitCode:        cloneIntPtr(v.ExitCode),
		Summary:         utf8cap.Truncate(strings.TrimSpace(v.Summary), 220),
		SourceID:        v.SourceID,
		TimedOut:        isTimeout,
		BatchTotalCount: v.BatchTotalCount,
		At:              nowIso,
	}
	if slot.CheckKey == "" && (v.Command != "" || v.Name != "") {
		slot.CheckKey = buildCheckKey(kindName, slot.Name, v.Command, effBase, v.Worktree)
	}
	if outcome == "fail" && strings.TrimSpace(v.FailureExcerpt) != "" {
		slot.FailureExcerpt = utf8cap.Truncate(strings.TrimSpace(v.FailureExcerpt), 500)
	}

	isBatch := v.RuleID == "run_checks" || len(v.BatchCommands) > 0 || len(v.PassedCommands) > 0 || len(v.FailedCommands) > 0 || v.BatchTotalCount > 0
	if len(v.BatchCommands) > 0 {
		stored := make([]BatchCheckItem, 0, min(12, len(v.BatchCommands)))
		for _, bc := range v.BatchCommands {
			name := utf8cap.Truncate(strings.TrimSpace(bc.Name), 60)
			cmd := utf8cap.Truncate(strings.TrimSpace(bc.Command), 200)
			if name == "" && cmd == "" {
				continue
			}
			stored = append(stored, BatchCheckItem{
				Name:    name,
				Command: cmd,
			})
			if len(stored) >= 12 {
				break
			}
		}
		if len(stored) > 0 {
			slot.BatchCommands = stored
		}
	}

	var prevJSON sql.NullString
	_ = q.qe.QueryRow("SELECT "+col+" FROM session_checkpoints WHERE session_id = ?", sid).Scan(&prevJSON)
	prevSlot, existingFailures, hasPrev := extractPriorFailures(prevJSON, kindName)
	prevByKey := make(map[string]UnresolvedFailure, len(existingFailures))
	for _, pf := range existingFailures {
		if pf.CheckKey != "" {
			if _, exists := prevByKey[pf.CheckKey]; !exists {
				prevByKey[pf.CheckKey] = pf
			}
		}
	}

	passKeys := make(map[string]bool)
	if !isTimeout {
		addPassItem := func(item BatchCheckItem) {
			cwd := item.Cwd
			if cwd == "" {
				cwd = effBase
			}
			if k := buildCheckKey(kindName, item.Name, item.Command, cwd, v.Worktree); k != "" {
				passKeys[k] = true
			}
		}
		if isBatch {
			for _, pc := range v.PassedCommands {
				addPassItem(pc)
			}
		} else if ok && (v.Command != "" || v.Name != "") {
			if k := buildCheckKey(kindName, slot.Name, v.Command, effBase, v.Worktree); k != "" {
				passKeys[k] = true
			}
		}
	}

	remainingPrior := make([]UnresolvedFailure, 0, len(existingFailures))
	for _, f := range existingFailures {
		if f.CheckKey != "" && passKeys[f.CheckKey] {
			continue
		}
		remainingPrior = append(remainingPrior, f)
	}

	switch {
	case isTimeout:
		if len(existingFailures) > 0 {
			slot.UnresolvedFailures = existingFailures
		}
	case outcome == "pass":
		if len(remainingPrior) > 0 {
			slot.UnresolvedFailures = remainingPrior
		}
	case outcome == "fail":
		if len(v.FailedCommands) > 0 {
			newFailures := make([]UnresolvedFailure, 0, len(v.FailedCommands))
			seenNew := make(map[string]bool, len(v.FailedCommands))
			for _, fc := range v.FailedCommands {
				fName := utf8cap.Truncate(strings.TrimSpace(fc.Name), 60)
				fCmdRaw := strings.TrimSpace(fc.Command)
				fCmd := utf8cap.Truncate(fCmdRaw, 140)
				fCwd := fc.Cwd
				if fCwd == "" {
					fCwd = effBase
				}
				fKey := buildCheckKey(kindName, fName, fCmdRaw, fCwd, v.Worktree)
				fcExit := cloneIntPtr(fc.ExitCode)
				if fcExit == nil && !isBatch && len(v.FailedCommands) == 1 {
					fcExit = cloneIntPtr(slot.ExitCode)
				}
				fcExcerpt := utf8cap.Truncate(strings.TrimSpace(fc.FailureExcerpt), 500)
				if fcExcerpt == "" && !isBatch && len(v.FailedCommands) == 1 {
					fcExcerpt = slot.FailureExcerpt
				}
				if prev, matched := prevByKey[fKey]; matched {
					if fcExit == nil && prev.ExitCode != nil {
						fcExit = cloneIntPtr(prev.ExitCode)
					}
					if fcExcerpt == "" && prev.FailureExcerpt != "" {
						fcExcerpt = prev.FailureExcerpt
					}
					if fName == "" && prev.Name != "" {
						fName = prev.Name
					}
					if fCmd == "" && prev.Command != "" {
						fCmd = prev.Command
					}
				}
				if fKey != "" {
					seenNew[fKey] = true
				}
				newFailures = append(newFailures, UnresolvedFailure{
					Kind:           kindName,
					Name:           fName,
					Command:        fCmd,
					CheckKey:       fKey,
					ExitCode:       fcExit,
					FailureExcerpt: fcExcerpt,
					At:             nowIso,
				})
			}
			merged := make([]UnresolvedFailure, 0, len(newFailures)+len(remainingPrior))
			merged = append(merged, newFailures...)
			for _, pf := range remainingPrior {
				if pf.CheckKey != "" && seenNew[pf.CheckKey] {
					continue
				}
				merged = append(merged, pf)
			}
			slot.UnresolvedFailures = merged
		} else {
			isDegradedBatch := isBatch && len(remainingPrior) > 0 &&
				(slot.Command == "" || slot.Command == "run_checks" || (slot.ExitCode == nil && slot.FailureExcerpt == ""))
			if isDegradedBatch {
				slot.UnresolvedFailures = remainingPrior
			} else {
				entry := UnresolvedFailure{
					Kind:           kindName,
					Name:           slot.Name,
					Command:        slot.Command,
					CheckKey:       slot.CheckKey,
					ExitCode:       cloneIntPtr(slot.ExitCode),
					Summary:        slot.Summary,
					FailureExcerpt: slot.FailureExcerpt,
					SourceID:       slot.SourceID,
					At:             nowIso,
				}
				if prev, matched := prevByKey[slot.CheckKey]; matched {
					if entry.ExitCode == nil && prev.ExitCode != nil {
						entry.ExitCode = cloneIntPtr(prev.ExitCode)
						slot.ExitCode = cloneIntPtr(prev.ExitCode)
					}
					if entry.FailureExcerpt == "" && prev.FailureExcerpt != "" {
						entry.FailureExcerpt = prev.FailureExcerpt
						slot.FailureExcerpt = prev.FailureExcerpt
					}
					if entry.Name == "" && prev.Name != "" {
						entry.Name = prev.Name
						slot.Name = prev.Name
					}
					if entry.Summary == "" && prev.Summary != "" {
						entry.Summary = prev.Summary
						slot.Summary = prev.Summary
					}
					if entry.SourceID == "" && prev.SourceID != "" {
						entry.SourceID = prev.SourceID
						slot.SourceID = prev.SourceID
					}
				}
				merged := make([]UnresolvedFailure, 0, 1+len(remainingPrior))
				merged = append(merged, entry)
				for _, pf := range remainingPrior {
					if pf.CheckKey != "" && pf.CheckKey == entry.CheckKey {
						continue
					}
					merged = append(merged, pf)
				}
				slot.UnresolvedFailures = merged
			}
		}

		if len(slot.UnresolvedFailures) > 0 {
			head := slot.UnresolvedFailures[0]
			if slot.ExitCode == nil && head.ExitCode != nil {
				slot.ExitCode = cloneIntPtr(head.ExitCode)
			}
			if slot.FailureExcerpt == "" && head.FailureExcerpt != "" {
				slot.FailureExcerpt = head.FailureExcerpt
			}
			if (slot.Command == "" || slot.Command == "run_checks") && head.Command != "" {
				slot.Command = head.Command
			}
			if slot.Name == "" && head.Name != "" {
				slot.Name = head.Name
			}
		}
		if hasPrev && isBatch {
			if len(slot.BatchCommands) == 0 && len(prevSlot.BatchCommands) > 0 {
				slot.BatchCommands = prevSlot.BatchCommands
			}
			if slot.BatchTotalCount == 0 && prevSlot.BatchTotalCount > 0 {
				slot.BatchTotalCount = prevSlot.BatchTotalCount
			}
		}
	}

	if len(slot.UnresolvedFailures) > 0 {
		slot.UnresolvedCount = len(slot.UnresolvedFailures)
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

func (q Q) GetReadHistoryMeta(convID string) (string, bool) {
	if q.qe == nil || strings.TrimSpace(convID) == "" {
		return "", false
	}
	var val string
	err := q.qe.QueryRow("SELECT value FROM meta WHERE key = ?", "read_history:"+strings.TrimSpace(convID)).Scan(&val)
	if err != nil || strings.TrimSpace(val) == "" {
		return "", false
	}
	return val, true
}

func (q Q) SetReadHistoryMeta(convID, val string) error {
	if q.qe == nil || strings.TrimSpace(convID) == "" {
		return nil
	}
	_, err := q.qe.Exec(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, "read_history:"+strings.TrimSpace(convID), val)
	return err
}
