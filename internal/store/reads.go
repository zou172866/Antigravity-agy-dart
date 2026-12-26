package store

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

type ReadKey struct {
	SessionID identity.SessionID
	FilePath  pathutil.Abs
	StartLine int
	EndLine   int
	MtimeMs   float64
	FileSize  int64
	CtimeMs   *float64
	Ino       string
}

type DedupWindow struct {
	MaxAgeMs             int64
	CurrentStepIdx       *int
	MaxStepGap           int
	CurrentTurnSeq       *int64
	MaxTurnGap           int64
	CurrentContextTokens *int64
	MaxDeltaTokens       int64
	OnStepRollback       func(FileRead)
}

type FileRead struct {
	SessionID         identity.SessionID `json:"sessionId"`
	FilePath          string             `json:"filePath"`
	StartLine         int                `json:"startLine"`
	EndLine           int                `json:"endLine"`
	MtimeMs           float64            `json:"mtimeMs"`
	FileSize          int64              `json:"fileSize"`
	CtimeMs           *float64           `json:"ctimeMs,omitempty"`
	Ino               string             `json:"ino,omitempty"`
	ByteEst           int64              `json:"byteEst"`
	ReadTs            int64              `json:"readTs"`
	BypassArmed       bool               `json:"bypassArmed"`
	ReadStep          *int               `json:"readStep,omitempty"`
	ReadTurnSeq       *int64             `json:"readTurnSeq,omitempty"`
	ReadContextTokens *int64             `json:"readContextTokens,omitempty"`
}

type FileSnapshot struct {
	SessionID   identity.SessionID `json:"sessionId"`
	FilePath    pathutil.Abs       `json:"filePath"`
	StartLine   int                `json:"startLine"`
	EndLine     int                `json:"endLine"`
	SHA256      string             `json:"sha256"`
	MtimeMs     float64            `json:"mtimeMs"`
	FileSize    int64              `json:"fileSize"`
	Ino         string             `json:"ino,omitempty"`
	RawBytes    int                `json:"rawBytes"`
	Content     string             `json:"content"`
	UpdatedTs   int64              `json:"updatedTs"`
	BypassArmed bool               `json:"bypassArmed"`
	FullReadTs  int64              `json:"fullReadTs"`
	FullReadSeq int64              `json:"fullReadSeq"`
	ReadStep    *int               `json:"readStep,omitempty"`
	IsExact     bool               `json:"isExactRange"`
	MaxPerSess  int                `json:"-"`
}

type SnapshotResult struct {
	Saved           bool   `json:"saved"`
	Reason          string `json:"reason,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	RawBytes        int    `json:"rawBytes"`
	CompressedBytes int    `json:"compressedBytes"`
	StartLine       int    `json:"startLine"`
	EndLine         int    `json:"endLine"`
}

type GhostInterception struct {
	SessionID   identity.SessionID
	FilePath    pathutil.Abs
	FileSize    int64
	CutoffBytes int64
	NowMs       int64
}

type GhostStatsResult struct {
	TotalBlocked       int64   `json:"totalBlocked"`
	GhostRecalls       int64   `json:"ghostRecalls"`
	EvictionEfficiency float64 `json:"evictionEfficiency"`
	CurrentCutoff      int     `json:"currentCutoff"`
	RecommendationCode string  `json:"recommendationCode,omitempty"`
	Recommendation     string  `json:"recommendation,omitempty"`
}

func normalizeTrackPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		abs = filepath.Clean(trimmed)
	}
	slashed := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" {
		return strings.ToLower(slashed)
	}
	return slashed
}

func normSessionID(s identity.SessionID) string {
	trimmed := strings.TrimSpace(string(s))
	if trimmed == "" {
		return "default"
	}
	return trimmed
}

func normLineBounds(start, end int) (int, int) {
	if start <= 0 {
		start = 1
	}
	if end <= 0 {
		end = -1
	}
	return start, end
}

func (q Q) RecordRead(r FileRead) error {
	sid := normSessionID(r.SessionID)
	norm := normalizeTrackPath(r.FilePath)
	if norm == "" {
		return nil
	}
	reqStart, reqEnd := normLineBounds(r.StartLine, r.EndLine)
	now := r.ReadTs
	if now <= 0 {
		now = time.Now().UnixMilli()
	}

	var err error
	switch {
	case r.CtimeMs != nil && r.Ino != "":
		_, err = q.qe.Exec(`
			DELETE FROM file_reads
			WHERE session_id = ? AND file_path = ? AND (
				ABS(mtime_ms - ?) > 1 OR file_size != ?
				OR ctime_ms IS NULL OR ABS(ctime_ms - ?) > 0.01
				OR ino IS NULL OR ino != ?
			)
		`, sid, norm, r.MtimeMs, r.FileSize, *r.CtimeMs, r.Ino)
	case r.CtimeMs != nil:
		_, err = q.qe.Exec(`
			DELETE FROM file_reads
			WHERE session_id = ? AND file_path = ? AND (
				ABS(mtime_ms - ?) > 1 OR file_size != ?
				OR ctime_ms IS NULL OR ABS(ctime_ms - ?) > 0.01
			)
		`, sid, norm, r.MtimeMs, r.FileSize, *r.CtimeMs)
	case r.Ino != "":
		_, err = q.qe.Exec(`
			DELETE FROM file_reads
			WHERE session_id = ? AND file_path = ? AND (
				ABS(mtime_ms - ?) > 1 OR file_size != ?
				OR ino IS NULL OR ino != ?
			)
		`, sid, norm, r.MtimeMs, r.FileSize, r.Ino)
	default:
		_, err = q.qe.Exec(`
			DELETE FROM file_reads
			WHERE session_id = ? AND file_path = ? AND (ABS(mtime_ms - ?) > 1 OR file_size != ?)
		`, sid, norm, r.MtimeMs, r.FileSize)
	}
	if err != nil {
		return err
	}

	if _, err := q.qe.Exec(
		"UPDATE file_reads SET bypass_armed = 0 WHERE session_id = ? AND file_path = ? AND bypass_armed != 0",
		sid, norm,
	); err != nil {
		return err
	}

	var ctimeVal sql.NullFloat64
	if r.CtimeMs != nil {
		ctimeVal = sql.NullFloat64{Float64: *r.CtimeMs, Valid: true}
	}
	var inoVal sql.NullString
	if r.Ino != "" {
		inoVal = sql.NullString{String: r.Ino, Valid: true}
	}
	var stepVal, turnVal, tokVal sql.NullInt64
	if r.ReadStep != nil && *r.ReadStep >= 0 {
		stepVal = sql.NullInt64{Int64: int64(*r.ReadStep), Valid: true}
	}
	if r.ReadTurnSeq != nil && *r.ReadTurnSeq >= 0 {
		turnVal = sql.NullInt64{Int64: *r.ReadTurnSeq, Valid: true}
	}
	if r.ReadContextTokens != nil && *r.ReadContextTokens > 0 {
		tokVal = sql.NullInt64{Int64: *r.ReadContextTokens, Valid: true}
	}

	_, err = q.qe.Exec(`
		INSERT INTO file_reads (
			session_id, file_path, start_line, end_line, mtime_ms, file_size,
			ctime_ms, ino, byte_est, read_ts, bypass_armed, read_step, read_turn_seq, read_context_tokens
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)
		ON CONFLICT(session_id, file_path, start_line, end_line) DO UPDATE SET
			mtime_ms = excluded.mtime_ms,
			file_size = excluded.file_size,
			ctime_ms = excluded.ctime_ms,
			ino = excluded.ino,
			byte_est = excluded.byte_est,
			read_ts = excluded.read_ts,
			bypass_armed = 0,
			read_step = excluded.read_step,
			read_turn_seq = excluded.read_turn_seq,
			read_context_tokens = excluded.read_context_tokens
	`, sid, norm, reqStart, reqEnd, r.MtimeMs, r.FileSize, ctimeVal, inoVal, r.ByteEst, now, stepVal, turnVal, tokVal)
	return err
}

func (q Q) FindDuplicateRead(k ReadKey, w DedupWindow) (*FileRead, error) {
	sid := normSessionID(k.SessionID)
	norm := normalizeTrackPath(string(k.FilePath))
	if norm == "" {
		return nil, nil
	}
	reqStart, reqEnd := normLineBounds(k.StartLine, k.EndLine)
	var minTs int64
	if w.MaxAgeMs > 0 {
		minTs = time.Now().UnixMilli() - w.MaxAgeMs
	}

	rows, err := q.qe.Query(`
		SELECT start_line, end_line, mtime_ms, file_size, ctime_ms, ino, byte_est, read_ts,
		       bypass_armed, read_step, read_turn_seq, read_context_tokens
		FROM file_reads
		WHERE session_id = ? AND file_path = ?
	`, sid, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var fallback *FileRead
	for rows.Next() {
		var fr FileRead
		fr.SessionID = identity.SessionID(sid)
		fr.FilePath = norm
		var ctimeNull sql.NullFloat64
		var inoNull sql.NullString
		var bypassInt int
		var stepNull, turnNull, tokNull sql.NullInt64
		if err := rows.Scan(
			&fr.StartLine, &fr.EndLine, &fr.MtimeMs, &fr.FileSize,
			&ctimeNull, &inoNull, &fr.ByteEst, &fr.ReadTs,
			&bypassInt, &stepNull, &turnNull, &tokNull,
		); err != nil {
			return nil, err
		}
		fr.BypassArmed = bypassInt != 0
		if ctimeNull.Valid {
			v := ctimeNull.Float64
			fr.CtimeMs = &v
		}
		if inoNull.Valid {
			fr.Ino = inoNull.String
		}
		if stepNull.Valid {
			v := int(stepNull.Int64)
			fr.ReadStep = &v
		}
		if turnNull.Valid {
			v := turnNull.Int64
			fr.ReadTurnSeq = &v
		}
		if tokNull.Valid {
			v := tokNull.Int64
			fr.ReadContextTokens = &v
		}

		if math.Abs(fr.MtimeMs-k.MtimeMs) > 1 || fr.FileSize != k.FileSize {
			continue
		}
		if k.CtimeMs != nil {
			if fr.CtimeMs == nil || math.Abs(*fr.CtimeMs-*k.CtimeMs) > 0.01 {
				continue
			}
		}
		if k.Ino != "" {
			if fr.Ino != k.Ino {
				continue
			}
		}
		if minTs > 0 && fr.ReadTs < minTs {
			continue
		}
		coversStart := fr.StartLine <= reqStart
		coversEnd := fr.EndLine == -1 || (reqEnd != -1 && fr.EndLine >= reqEnd)
		if !coversStart || !coversEnd {
			continue
		}

		if w.CurrentStepIdx != nil && fr.ReadStep != nil {
			if *w.CurrentStepIdx < *fr.ReadStep {
				if w.OnStepRollback != nil {
					w.OnStepRollback(fr)
				}
				continue
			}
			if w.MaxStepGap > 0 && !fr.BypassArmed && (*w.CurrentStepIdx-*fr.ReadStep) > w.MaxStepGap {
				continue
			}
		}
		if w.CurrentTurnSeq != nil && fr.ReadTurnSeq != nil {
			if *w.CurrentTurnSeq < *fr.ReadTurnSeq {
				continue
			}
			if w.MaxTurnGap > 0 && !fr.BypassArmed && (*w.CurrentTurnSeq-*fr.ReadTurnSeq) > w.MaxTurnGap {
				continue
			}
		}
		if w.CurrentContextTokens != nil && w.MaxDeltaTokens > 0 && !fr.BypassArmed && fr.ReadContextTokens != nil && *fr.ReadContextTokens > 0 {
			if (*w.CurrentContextTokens - *fr.ReadContextTokens) > w.MaxDeltaTokens {
				continue
			}
		}

		if fr.BypassArmed {
			copyFr := fr
			return &copyFr, nil
		}
		if fallback == nil || (fr.StartLine == reqStart && fr.EndLine == reqEnd) {
			copyFr := fr
			fallback = &copyFr
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return fallback, nil
}

func (q Q) ArmReadBypass(k ReadKey) error {
	sid := normSessionID(k.SessionID)
	norm := normalizeTrackPath(string(k.FilePath))
	if norm == "" {
		return nil
	}
	reqStart, reqEnd := normLineBounds(k.StartLine, k.EndLine)
	_, err := q.qe.Exec(
		"UPDATE file_reads SET bypass_armed = 1 WHERE session_id = ? AND file_path = ? AND start_line = ? AND end_line = ?",
		sid, norm, reqStart, reqEnd,
	)
	return err
}

func (q Q) InvalidateReads(sess identity.SessionID, paths []pathutil.Abs) error {
	sid := normSessionID(sess)
	for _, p := range paths {
		norm := normalizeTrackPath(string(p))
		if norm == "" {
			continue
		}
		if _, err := q.qe.Exec("DELETE FROM file_reads WHERE session_id = ? AND file_path = ?", sid, norm); err != nil {
			return err
		}
		if _, err := q.qe.Exec("UPDATE file_snapshots SET bypass_armed = 0 WHERE session_id = ? AND file_path = ? AND bypass_armed != 0", sid, norm); err != nil {
			return err
		}
		if _, err := q.qe.Exec("UPDATE ghost_interceptions SET recall_closed = 1 WHERE session_id = ? AND file_path = ? AND recall_closed = 0", sid, norm); err != nil {
			return err
		}
	}
	return nil
}

func (q Q) ClearSessionReads(sess identity.SessionID) error {
	sid := normSessionID(sess)
	if _, err := q.qe.Exec("DELETE FROM file_reads WHERE session_id = ?", sid); err != nil {
		return err
	}
	if _, err := q.qe.Exec("DELETE FROM file_snapshots WHERE session_id = ?", sid); err != nil {
		return err
	}
	_, err := q.qe.Exec("DELETE FROM meta WHERE key = ?", "conv_ctx_tokens:"+sid)
	return err
}

// SnapshotHashes returns full-file SHA-256 baseline hashes keyed by normalized file path
// for sess, so compaction recovery can distinguish UNCHANGED vs MODIFIED_EXTERNALLY files.
func (q Q) SnapshotHashes(sess identity.SessionID) (map[string]string, error) {
	sid := normSessionID(sess)
	rows, err := q.qe.Query(`
		SELECT file_path, sha256
		FROM file_snapshots
		WHERE session_id = ? AND start_line = 1 AND end_line = -1 AND sha256 != ''
		ORDER BY updated_ts ASC
	`, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var fp, sha string
		if err := rows.Scan(&fp, &sha); err != nil {
			return nil, err
		}
		if fp != "" && sha != "" {
			out[fp] = sha
		}
	}
	return out, rows.Err()
}

func (q Q) PutSnapshot(s FileSnapshot) (SnapshotResult, error) {
	sid := normSessionID(s.SessionID)
	norm := normalizeTrackPath(string(s.FilePath))
	if norm == "" {
		return SnapshotResult{Saved: false, Reason: "invalid"}, nil
	}
	rawBytes := len(s.Content)
	if rawBytes > MaxSnapshotBytes {
		return SnapshotResult{Saved: false, Reason: "too_large", RawBytes: rawBytes}, nil
	}
	reqStart, reqEnd := normLineBounds(s.StartLine, s.EndLine)
	digest := s.SHA256
	if digest == "" {
		sum := sha256.Sum256([]byte(s.Content))
		digest = hex.EncodeToString(sum[:])
	}

	var gzBuf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestSpeed)
	if err != nil {
		return SnapshotResult{}, err
	}
	if _, err := gw.Write([]byte(s.Content)); err != nil {
		_ = gw.Close()
		return SnapshotResult{}, err
	}
	if err := gw.Close(); err != nil {
		return SnapshotResult{}, err
	}
	compressed := gzBuf.Bytes()

	now := s.UpdatedTs
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	fullTs := s.FullReadTs
	if fullTs <= 0 {
		fullTs = now
	}
	armedInt := 0
	if s.BypassArmed {
		armedInt = 1
	} else {
		if _, err := q.qe.Exec(
			"UPDATE file_snapshots SET bypass_armed = 0 WHERE session_id = ? AND file_path = ? AND bypass_armed != 0",
			sid, norm,
		); err != nil {
			return SnapshotResult{}, err
		}
	}

	var inoNull sql.NullString
	if s.Ino != "" {
		inoNull = sql.NullString{String: s.Ino, Valid: true}
	}
	var stepNull sql.NullInt64
	if s.ReadStep != nil && *s.ReadStep >= 0 {
		stepNull = sql.NullInt64{Int64: int64(*s.ReadStep), Valid: true}
	}

	if _, err := q.qe.Exec(`
		DELETE FROM file_snapshots
		WHERE session_id = ? AND file_path = ?
		  AND (? IS NULL OR ino IS NULL OR ino = ?)
		  AND start_line >= ?
		  AND (? = -1 OR (end_line != -1 AND end_line <= ?))
		  AND NOT (start_line = ? AND end_line = ?)
	`, sid, norm, inoNull, inoNull, reqStart, reqEnd, reqEnd, reqStart, reqEnd); err != nil {
		return SnapshotResult{}, err
	}

	if _, err := q.qe.Exec(`
		INSERT INTO file_snapshots (
			session_id, file_path, start_line, end_line, sha256, mtime_ms, file_size, ino,
			raw_bytes, content_gz, updated_ts, bypass_armed, full_read_ts, full_read_seq, read_step
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id, file_path, start_line, end_line) DO UPDATE SET
			sha256 = excluded.sha256,
			mtime_ms = excluded.mtime_ms,
			file_size = excluded.file_size,
			ino = excluded.ino,
			raw_bytes = excluded.raw_bytes,
			content_gz = excluded.content_gz,
			updated_ts = excluded.updated_ts,
			bypass_armed = excluded.bypass_armed,
			full_read_ts = excluded.full_read_ts,
			full_read_seq = excluded.full_read_seq,
			read_step = excluded.read_step
	`, sid, norm, reqStart, reqEnd, digest, s.MtimeMs, s.FileSize, inoNull, rawBytes, compressed, now, armedInt, fullTs, s.FullReadSeq, stepNull); err != nil {
		return SnapshotResult{}, err
	}

	capLimit := s.MaxPerSess
	if capLimit <= 0 {
		capLimit = MaxSnapshotsPerSession
	}
	var count int
	if err := q.qe.QueryRow("SELECT COUNT(*) FROM file_snapshots WHERE session_id = ?", sid).Scan(&count); err == nil && count > capLimit {
		excess := count - capLimit
		if _, err := q.qe.Exec(`
			DELETE FROM file_snapshots
			WHERE rowid IN (
				SELECT rowid FROM file_snapshots
				WHERE session_id = ?
				ORDER BY updated_ts ASC, rowid ASC
				LIMIT ?
			)
		`, sid, excess); err != nil {
			return SnapshotResult{}, err
		}
	}

	return SnapshotResult{
		Saved:           true,
		SHA256:          digest,
		RawBytes:        rawBytes,
		CompressedBytes: len(compressed),
		StartLine:       reqStart,
		EndLine:         reqEnd,
	}, nil
}

func (q Q) GetSnapshot(k ReadKey, maxAgeMs int64) (*FileSnapshot, error) {
	sid := normSessionID(k.SessionID)
	norm := normalizeTrackPath(string(k.FilePath))
	if norm == "" {
		return nil, nil
	}
	reqStart, reqEnd := normLineBounds(k.StartLine, k.EndLine)
	var minTs int64
	if maxAgeMs > 0 {
		minTs = time.Now().UnixMilli() - maxAgeMs
	}

	rows, err := q.qe.Query(`
		SELECT start_line, end_line, sha256, mtime_ms, file_size, ino, raw_bytes, content_gz,
		       updated_ts, bypass_armed, full_read_ts, full_read_seq, read_step
		FROM file_snapshots
		WHERE session_id = ? AND file_path = ?
		ORDER BY updated_ts DESC
	`, sid, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type candidate struct {
		snap FileSnapshot
		gz   []byte
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		c.snap.SessionID = identity.SessionID(sid)
		c.snap.FilePath = pathutil.Abs(norm)
		var inoNull sql.NullString
		var armedInt int
		var stepNull sql.NullInt64
		if err := rows.Scan(
			&c.snap.StartLine, &c.snap.EndLine, &c.snap.SHA256, &c.snap.MtimeMs, &c.snap.FileSize,
			&inoNull, &c.snap.RawBytes, &c.gz, &c.snap.UpdatedTs, &armedInt,
			&c.snap.FullReadTs, &c.snap.FullReadSeq, &stepNull,
		); err != nil {
			return nil, err
		}
		if minTs > 0 && c.snap.UpdatedTs < minTs {
			continue
		}
		if k.Ino != "" && inoNull.String != k.Ino {
			continue
		}
		c.snap.Ino = inoNull.String
		c.snap.BypassArmed = armedInt != 0
		if stepNull.Valid {
			v := int(stepNull.Int64)
			c.snap.ReadStep = &v
		}
		coversStart := c.snap.StartLine <= reqStart
		coversEnd := c.snap.EndLine == -1 || (reqEnd != -1 && c.snap.EndLine >= reqEnd)
		if coversStart && coversEnd {
			c.snap.IsExact = c.snap.StartLine == reqStart && c.snap.EndLine == reqEnd
			cands = append(cands, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, c := range cands {
		gr, err := gzip.NewReader(bytes.NewReader(c.gz))
		if err != nil {
			continue
		}
		limited := io.LimitReader(gr, MaxSnapshotBytes*8)
		raw, readErr := io.ReadAll(limited)
		_ = gr.Close()
		if readErr != nil {
			continue
		}
		c.snap.Content = string(raw)
		return &c.snap, nil
	}
	return nil, nil
}

func StageClaudeRead(q Q, sess identity.SessionID, callID string, p PendingRead) error {
	if p.Ts <= 0 {
		p.Ts = time.Now().UnixMilli()
	}
	return SetMeta(q, KeyClaudeReadPending(sess, callID), p)
}

func PopClaudeRead(q Q, sess identity.SessionID, callID string) (PendingRead, bool, error) {
	key := KeyClaudeReadPending(sess, callID)
	val, ok, err := GetMeta(q, key)
	if err != nil || !ok {
		return val, ok, err
	}
	if err := DelMeta(q, key); err != nil {
		return val, false, err
	}
	return val, true, nil
}

func BumpTurnSeq(tx *Tx, c identity.ConvID) (int64, error) {
	if tx == nil {
		return 0, errors.New("store: BumpTurnSeq requires non-nil Tx")
	}
	cid := c
	if cid == "" {
		cid = "default"
	}
	key := KeyTurnSeq(cid)
	cur, ok, err := GetMeta(tx.Q, key)
	var next int64 = 1
	if err == nil && ok && cur.V >= 0 {
		next = cur.V + 1
	}
	if err := SetMeta(tx.Q, key, Timed[int64]{V: next, Ts: time.Now().UnixMilli()}); err != nil {
		return 0, err
	}
	return next, nil
}

func SetCtxTokens(tx *Tx, c identity.ConvID, tokens int64, backfillMinTurnSeq *int64) error {
	if tx == nil {
		return errors.New("store: SetCtxTokens requires non-nil Tx")
	}
	if tokens <= 0 {
		return nil
	}
	cid := c
	if cid == "" {
		cid = "default"
	}
	if err := SetMeta(tx.Q, KeyCtxTokens(cid), Timed[int64]{V: tokens, Ts: time.Now().UnixMilli()}); err != nil {
		return err
	}
	if backfillMinTurnSeq != nil && *backfillMinTurnSeq >= 0 {
		_, err := tx.qe.Exec(`
			UPDATE file_reads
			SET read_context_tokens = ?
			WHERE session_id = ? AND read_context_tokens IS NULL AND (read_turn_seq IS NULL OR read_turn_seq >= ?)
		`, tokens, string(cid), *backfillMinTurnSeq)
		return err
	}
	return nil
}

func (q Q) RecordGhostInterception(g GhostInterception) error {
	sid := normSessionID(g.SessionID)
	norm := normalizeTrackPath(string(g.FilePath))
	if norm == "" {
		return nil
	}
	now := g.NowMs
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	cutoff := g.CutoffBytes
	if cutoff < 0 {
		cutoff = 0
	}
	if cutoff == 0 {
		cutoff = DefaultCutoffBytes
	}
	size := g.FileSize
	if size < 0 {
		size = 0
	}
	_, err := q.qe.Exec(`
		INSERT INTO ghost_interceptions (
			session_id, file_path, file_size, cutoff_bytes, blocked_ts, recall_reads, recall_bytes, recall_closed
		) VALUES (?, ?, ?, ?, ?, 0, 0, 0)
		ON CONFLICT(session_id, file_path) DO UPDATE SET
			file_size = excluded.file_size,
			cutoff_bytes = excluded.cutoff_bytes,
			blocked_ts = excluded.blocked_ts,
			recall_reads = 0,
			recall_bytes = 0,
			recall_closed = 0
	`, sid, norm, size, cutoff, now)
	return err
}

func (q Q) HasGhostInterception(sess identity.SessionID, p pathutil.Abs, nowMs int64) (bool, error) {
	sid := normSessionID(sess)
	norm := normalizeTrackPath(string(p))
	if norm == "" {
		return false, nil
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	var hit int
	err := q.qe.QueryRow(
		"SELECT 1 FROM ghost_interceptions WHERE session_id = ? AND file_path = ? AND recall_closed = 0 AND (? - blocked_ts) <= ? LIMIT 1",
		sid, norm, nowMs, int64(GhostRecallWindowMs),
	).Scan(&hit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (q Q) UpdateGhostRecall(sess identity.SessionID, p pathutil.Abs, bytesRead int64, nowMs int64) (int64, error) {
	sid := normSessionID(sess)
	norm := normalizeTrackPath(string(p))
	if norm == "" {
		return 0, nil
	}
	if bytesRead < 0 {
		bytesRead = 0
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	res, err := q.qe.Exec(`
		UPDATE ghost_interceptions
		SET recall_reads = recall_reads + 1,
		    recall_bytes = recall_bytes + ?
		WHERE session_id = ?
		  AND file_path = ?
		  AND recall_closed = 0
		  AND (? - blocked_ts) <= ?
	`, bytesRead, sid, norm, nowMs, int64(GhostRecallWindowMs))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (q Q) ClearGhostInterception(sess identity.SessionID, p pathutil.Abs) (int64, error) {
	sid := normSessionID(sess)
	norm := normalizeTrackPath(string(p))
	if norm == "" {
		return 0, nil
	}
	res, err := q.qe.Exec(
		"UPDATE ghost_interceptions SET recall_closed = 1 WHERE session_id = ? AND file_path = ? AND recall_closed = 0",
		sid, norm,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (q Q) GhostStats(sess identity.SessionID, sinceTs int64) (GhostStatsResult, error) {
	sid := normSessionID(sess)
	var totalBlocked, ghostRecalls int64
	var err error
	switch {
	case sid == "all" || sid == "lifetime":
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN recall_reads >= 2 AND file_size > 0 AND recall_bytes >= file_size * 0.7 THEN 1 ELSE 0 END), 0)
			FROM ghost_interceptions
		`).Scan(&totalBlocked, &ghostRecalls)
	case sid == "app" && sinceTs > 0:
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN recall_reads >= 2 AND file_size > 0 AND recall_bytes >= file_size * 0.7 THEN 1 ELSE 0 END), 0)
			FROM ghost_interceptions
			WHERE blocked_ts >= ?
		`, sinceTs).Scan(&totalBlocked, &ghostRecalls)
	default:
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN recall_reads >= 2 AND file_size > 0 AND recall_bytes >= file_size * 0.7 THEN 1 ELSE 0 END), 0)
			FROM ghost_interceptions
			WHERE session_id = ?
		`, sid).Scan(&totalBlocked, &ghostRecalls)
	}
	if err != nil {
		return GhostStatsResult{}, err
	}

	eff := 1.0
	if totalBlocked > 0 {
		eff = math.Round((1.0-float64(ghostRecalls)/float64(totalBlocked))*10000) / 10000
	}

	cutoff := DefaultCutoffBytes
	if sid != "all" && sid != "lifetime" {
		if c, ok, err := GetMeta(q, KeyCutoffSession(identity.SessionID(sid))); err == nil && ok && c > 0 {
			cutoff = c
		} else if c, ok, err := GetMeta(q, KeyCutoffGlobal()); err == nil && ok && c > 0 {
			cutoff = c
		}
	} else if c, ok, err := GetMeta(q, KeyCutoffGlobal()); err == nil && ok && c > 0 {
		cutoff = c
	}

	res := GhostStatsResult{
		TotalBlocked:       totalBlocked,
		GhostRecalls:       ghostRecalls,
		EvictionEfficiency: eff,
		CurrentCutoff:      cutoff,
	}
	if totalBlocked >= 3 && eff < 0.65 && cutoff > 0 {
		if cutoff < DefaultCutoffBytes {
			res.RecommendationCode = "raise_to_host_45k"
			res.Recommendation = "Cutoff may be too tight for this repo; consider switching to 45 KB (host-45k)."
		} else {
			res.RecommendationCode = "use_outlines_or_exempt"
			res.Recommendation = "Already at 45 KB host cap; multi-slice reads on >45 KB files are normal (use read_slices outlines or exemptPaths if needed)."
		}
	}
	return res, nil
}
