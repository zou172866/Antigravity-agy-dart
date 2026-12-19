package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"agy-dart/internal/identity"
)

type StatsBreakdown struct {
	Interceptions       int64 `json:"interceptions"`
	CLIFilters          int64 `json:"cliFilters"`
	Dedups              int64 `json:"dedups"`
	Executions          int64 `json:"executions"`
	Indexes             int64 `json:"indexes"`
	FastTools           int64 `json:"fastTools"`
	CLIFilterSavedBytes int64 `json:"cliFilterSavedBytes"`
	DedupSavedBytes     int64 `json:"dedupSavedBytes"`
	FastToolSavedBytes  int64 `json:"fastToolSavedBytes"`
}

type DBStats struct {
	SessionID          string         `json:"sessionId"`
	Calls              int64          `json:"calls"`
	TotalRawBytes      int64          `json:"totalRawBytes"`
	TotalReturnedBytes int64          `json:"totalReturnedBytes"`
	KeptOutBytes       int64          `json:"keptOutBytes"`
	SavingsPercent     float64        `json:"savingsPercent"`
	TokensKeptOut      int64          `json:"tokensKeptOut"`
	SourcesCount       int64          `json:"sourcesCount"`
	ChunksCount        int64          `json:"chunksCount"`
	Breakdown          StatsBreakdown `json:"breakdown"`
}

type FeatureROIMetric struct {
	Calls                int64   `json:"calls"`
	SavedBytes           int64   `json:"savedBytes"`
	EstTokensSaved       int64   `json:"estTokensSaved"`
	AvgSavedBytesPerCall int64   `json:"avgSavedBytesPerCall"`
	ReductionPct         float64 `json:"reductionPct"`
	Status               string  `json:"status"`
	Bypasses             int64   `json:"bypasses,omitempty"`
	BypassRate           float64 `json:"bypassRate,omitempty"`
	EvictionEfficiency   float64 `json:"evictionEfficiency,omitempty"`
	GhostRecalls         int64   `json:"ghostRecalls,omitempty"`
}

type ROIReport struct {
	SessionID string                      `json:"sessionId"`
	Features  map[string]FeatureROIMetric `json:"features"`
}

type PurgeScope string

const (
	PurgeSession  PurgeScope = "session"
	PurgeWorktree PurgeScope = "worktree"
	PurgeAll      PurgeScope = "all"
	PurgeStale    PurgeScope = "stale"
)

type PurgeSpec struct {
	Scope         PurgeScope
	SessionID     identity.SessionID
	Worktree      string
	OlderThanDays int
}

type PurgeResult struct {
	OK          bool       `json:"ok"`
	Purged      PurgeScope `json:"purged"`
	DeletedRows int64      `json:"deletedRows"`
}

type Maintenance struct {
	OptimizeFTS   bool
	FullOptimize  bool
	Vacuum        bool
	WALCheckpoint bool
}

type MaintenanceResult struct {
	OK               bool          `json:"ok"`
	FTSOptimized     bool          `json:"ftsOptimized"`
	Vacuumed         bool          `json:"vacuumed"`
	CheckpointStatus string        `json:"checkpointStatus"`
	Health           StorageHealth `json:"storageHealth"`
}

type StorageHealth struct {
	DBSizeBytes      int64   `json:"dbSizeBytes"`
	WALSizeBytes     int64   `json:"walSizeBytes"`
	PageSize         int64   `json:"pageSize"`
	PageCount        int64   `json:"pageCount"`
	FreelistPages    int64   `json:"freelistPages"`
	ReclaimableBytes int64   `json:"reclaimableBytes"`
	ReclaimablePct   float64 `json:"reclaimablePct"`
	LastVacuumTs     int64   `json:"lastVacuumTs"`
}

type DoctorInfo struct {
	DBPath        string        `json:"dbPath"`
	SchemaVersion string        `json:"schemaVersion"`
	UserVersion   int           `json:"userVersion"`
	Integrity     string        `json:"integrity"`
	Health        StorageHealth `json:"health"`
}

func (q Q) Stats(sess identity.SessionID, sinceTs int64) (DBStats, error) {
	sid := normSessionID(sess)
	isAll := sid == "all" || sid == "lifetime"
	isApp := sid == "app" && sinceTs > 0
	sinceIso := ""
	if isApp {
		sinceIso = time.UnixMilli(sinceTs).UTC().Format(time.RFC3339Nano)
	}

	var calls, rawBytes, retBytes, keptBytes int64
	var err error
	switch {
	case isAll:
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(MAX(sandbox_bytes, bytes, returned_bytes)), 0),
			       COALESCE(SUM(returned_bytes), 0),
			       COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0)
			FROM events WHERE COALESCE(key, '') != 'dedup_bypass'
		`).Scan(&calls, &rawBytes, &retBytes, &keptBytes)
	case isApp:
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(MAX(sandbox_bytes, bytes, returned_bytes)), 0),
			       COALESCE(SUM(returned_bytes), 0),
			       COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0)
			FROM events WHERE created_at >= ? AND COALESCE(key, '') != 'dedup_bypass'
		`, sinceIso).Scan(&calls, &rawBytes, &retBytes, &keptBytes)
	default:
		err = q.qe.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(MAX(sandbox_bytes, bytes, returned_bytes)), 0),
			       COALESCE(SUM(returned_bytes), 0),
			       COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0)
			FROM events WHERE session_id = ? AND COALESCE(key, '') != 'dedup_bypass'
		`, sid).Scan(&calls, &rawBytes, &retBytes, &keptBytes)
	}
	if err != nil {
		return DBStats{}, err
	}

	var sourcesCount, chunksCount, unrecordedBytes int64
	switch {
	case isAll:
		_ = q.qe.QueryRow("SELECT COUNT(*), COALESCE(SUM(chunk_count), 0) FROM sources").Scan(&sourcesCount, &chunksCount)
		_ = q.qe.QueryRow(`
			SELECT COALESCE(SUM(bytes_total), 0) FROM sources s
			WHERE s.kind NOT IN ('execution', 'batch', 'tool_output', 'exec', 'memory')
			  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.tool = 'ctx_index' AND (e.source_id = s.id OR e.sandbox_bytes = s.bytes_total))
		`).Scan(&unrecordedBytes)
	case isApp:
		_ = q.qe.QueryRow("SELECT COUNT(*), COALESCE(SUM(chunk_count), 0) FROM sources WHERE created_at >= ? OR created_ts >= ?", sinceIso, sinceTs).Scan(&sourcesCount, &chunksCount)
		_ = q.qe.QueryRow(`
			SELECT COALESCE(SUM(bytes_total), 0) FROM sources s
			WHERE (created_at >= ? OR created_ts >= ?)
			  AND s.kind NOT IN ('execution', 'batch', 'tool_output', 'exec', 'memory')
			  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.tool = 'ctx_index' AND (e.source_id = s.id OR e.sandbox_bytes = s.bytes_total))
		`, sinceIso, sinceTs).Scan(&unrecordedBytes)
	default:
		_ = q.qe.QueryRow("SELECT COUNT(*), COALESCE(SUM(chunk_count), 0) FROM sources WHERE session_id = ?", sid).Scan(&sourcesCount, &chunksCount)
		_ = q.qe.QueryRow(`
			SELECT COALESCE(SUM(bytes_total), 0) FROM sources s
			WHERE s.session_id = ? AND s.kind NOT IN ('execution', 'batch', 'tool_output', 'exec')
			  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.session_id = ? AND e.tool = 'ctx_index' AND (e.source_id = s.id OR e.sandbox_bytes = s.bytes_total))
		`, sid, sid).Scan(&unrecordedBytes)
	}

	totalRaw := rawBytes + unrecordedBytes
	kept := keptBytes + unrecordedBytes
	var pct float64
	if totalRaw > 0 {
		pct = math.Round((float64(kept)/float64(totalRaw))*1000) / 10
	}

	var bRows *sql.Rows
	switch {
	case isAll:
		bRows, err = q.qe.Query("SELECT kind, COUNT(*), COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0) FROM events WHERE COALESCE(key, '') != 'dedup_bypass' GROUP BY kind")
	case isApp:
		bRows, err = q.qe.Query("SELECT kind, COUNT(*), COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0) FROM events WHERE created_at >= ? AND COALESCE(key, '') != 'dedup_bypass' GROUP BY kind", sinceIso)
	default:
		bRows, err = q.qe.Query("SELECT kind, COUNT(*), COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0) FROM events WHERE session_id = ? AND COALESCE(key, '') != 'dedup_bypass' GROUP BY kind", sid)
	}
	var bd StatsBreakdown
	if err == nil {
		defer bRows.Close()
		for bRows.Next() {
			var kind string
			var cnt, saved int64
			if bRows.Scan(&kind, &cnt, &saved) == nil {
				switch kind {
				case "interception":
					bd.Interceptions = cnt
				case "cli_filter":
					bd.CLIFilters = cnt
					bd.CLIFilterSavedBytes = saved
				case "dedup":
					bd.Dedups = cnt
					bd.DedupSavedBytes = saved
				case "execution", "batch":
					bd.Executions += cnt
				case "index":
					bd.Indexes = cnt
				case "fast_slice", "fast_check", "fast_search":
					bd.FastTools += cnt
					bd.FastToolSavedBytes += saved
				}
			}
		}
	}

	return DBStats{
		SessionID:          sid,
		Calls:              calls,
		TotalRawBytes:      totalRaw,
		TotalReturnedBytes: retBytes,
		KeptOutBytes:       kept,
		SavingsPercent:     pct,
		TokensKeptOut:      int64(math.Round(float64(kept) / 4.0)),
		SourcesCount:       sourcesCount,
		ChunksCount:        chunksCount,
		Breakdown:          bd,
	}, nil
}

func (q Q) FeatureROI(sess identity.SessionID, sinceTs int64) (ROIReport, error) {
	sid := normSessionID(sess)
	const baseSQL = `
		SELECT kind, COALESCE(key, '') AS key, COUNT(*) AS cnt,
		       COALESCE(SUM(MAX(sandbox_bytes, bytes, returned_bytes)), 0) AS raw_bytes,
		       COALESCE(SUM(returned_bytes), 0) AS returned_bytes,
		       COALESCE(SUM(MAX(0, MAX(sandbox_bytes, bytes, returned_bytes) - returned_bytes)), 0) AS saved_bytes
		FROM events
	`
	var rows *sql.Rows
	var err error
	switch {
	case sid == "all" || sid == "lifetime":
		rows, err = q.qe.Query(baseSQL + " GROUP BY kind, COALESCE(key, '')")
	case sid == "app" && sinceTs > 0:
		rows, err = q.qe.Query(baseSQL+" WHERE created_at >= ? GROUP BY kind, COALESCE(key, '')", time.UnixMilli(sinceTs).UTC().Format(time.RFC3339Nano))
	default:
		rows, err = q.qe.Query(baseSQL+" WHERE session_id = ? GROUP BY kind, COALESCE(key, '')", sid)
	}
	if err != nil {
		return ROIReport{}, err
	}
	defer rows.Close()

	type bucket struct {
		calls, raw, ret, saved int64
	}
	buckets := map[string]*bucket{
		"cli_filter":       {},
		"read_dedup":       {},
		"diff_read":        {},
		"large_file_guard": {},
		"sandbox_execute":  {},
		"fts_index":        {},
		"fast_tools":       {},
	}
	var dedupBypasses int64
	for rows.Next() {
		var kind, key string
		var cnt, raw, ret, saved int64
		if err := rows.Scan(&kind, &key, &cnt, &raw, &ret, &saved); err != nil {
			return ROIReport{}, err
		}
		var target string
		switch {
		case kind == "cli_filter":
			target = "cli_filter"
		case kind == "dedup" && key == "dedup_bypass":
			dedupBypasses += cnt
		case kind == "dedup" && key == "modified_diff":
			target = "diff_read"
		case kind == "dedup":
			target = "read_dedup"
		case kind == "interception":
			target = "large_file_guard"
		case kind == "execution" || kind == "batch":
			target = "sandbox_execute"
		case kind == "index":
			target = "fts_index"
		case kind == "fast_slice" || kind == "fast_check" || kind == "fast_search":
			target = "fast_tools"
		}
		if b, ok := buckets[target]; ok {
			b.calls += cnt
			b.raw += raw
			b.ret += ret
			b.saved += saved
		}
	}
	if err := rows.Err(); err != nil {
		return ROIReport{}, err
	}

	ghost, err := q.GhostStats(sess, sinceTs)
	if err != nil {
		return ROIReport{}, err
	}

	features := make(map[string]FeatureROIMetric, len(buckets))
	for name, b := range buckets {
		estTok := int64(math.Round(float64(b.saved) / 4.0))
		var avg int64
		if b.calls > 0 {
			avg = int64(math.Round(float64(b.saved) / float64(b.calls)))
		}
		var pct float64
		if b.raw > 0 {
			pct = math.Round((float64(b.saved)/float64(b.raw))*1000) / 10
		}
		status := "unused"
		if b.calls > 0 {
			if estTok >= 1000 || pct >= 50 {
				status = "high_roi"
			} else {
				status = "active"
			}
		}
		m := FeatureROIMetric{
			Calls:                b.calls,
			SavedBytes:           b.saved,
			EstTokensSaved:       estTok,
			AvgSavedBytesPerCall: avg,
			ReductionPct:         pct,
			Status:               status,
		}
		if name == "read_dedup" {
			m.Bypasses = dedupBypasses
			if b.calls > 0 {
				m.BypassRate = math.Round((float64(dedupBypasses)/float64(b.calls))*10000) / 10000
			}
		}
		if name == "large_file_guard" {
			m.EvictionEfficiency = ghost.EvictionEfficiency
			m.GhostRecalls = ghost.GhostRecalls
		}
		features[name] = m
	}

	return ROIReport{SessionID: sid, Features: features}, nil
}

func (q Q) Purge(p PurgeSpec) (PurgeResult, error) {
	var deleted int64
	execCount := func(query string, args ...any) error {
		res, err := q.qe.Exec(query, args...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		deleted += n
		return nil
	}

	switch p.Scope {
	case PurgeAll:
		for _, stmt := range []string{
			"DELETE FROM chunks",
			"INSERT INTO chunks(chunks) VALUES('rebuild')",
			"DELETE FROM chunks_tri",
			"INSERT INTO chunks_tri(chunks_tri) VALUES('rebuild')",
			"DELETE FROM sources",
			"DELETE FROM events",
			"DELETE FROM file_reads",
			"DELETE FROM file_snapshots",
			"DELETE FROM repo_cache",
			"DELETE FROM outline_cache",
			"DELETE FROM ghost_interceptions",
			"DELETE FROM session_checkpoints",
			`DELETE FROM meta WHERE key LIKE 'large_read_confirm:%'
			   OR key LIKE 'sensitive_read_confirm:%'
			   OR key LIKE 'claude_read_pending:%'
			   OR key LIKE 'cache_alert:%'
			   OR key LIKE 'compact_invalidated:%'
			   OR key LIKE 'compact_anchor_injected:%'
			   OR key LIKE 'read_history:%'
			   OR key LIKE 'conv_turn_seq:%'
			   OR key LIKE 'conv_ctx_tokens:%'
			   OR key LIKE 'ctx_tx_stat:%'
			   OR key LIKE 'session_workspace:%'
			   OR key LIKE 'watchdog_lease:%'
			   OR key LIKE 'memory_distill_fp:%'
			   OR key LIKE 'memory_archived:%'
			   OR key GLOB 'idle_wakeup:*'
			   OR key GLOB 'idle_wakeup_guard:*'`,
		} {
			if err := execCount(stmt); err != nil {
				return PurgeResult{}, err
			}
		}
		return PurgeResult{OK: true, Purged: PurgeAll, DeletedRows: deleted}, nil

	case PurgeWorktree:
		normWt := normalizeWorktreeForMatch(p.Worktree)
		if normWt == "" {
			return PurgeResult{}, errors.New("store: purge(worktree) requires non-empty worktree")
		}
		wtExpr := worktreeMatchSQL("worktree")
		repoExpr := worktreeMatchSQL("workspace_dir")
		for _, stmt := range []string{
			fmt.Sprintf("DELETE FROM chunks_tri WHERE source_id IN (SELECT id FROM sources WHERE %s)", wtExpr),
			fmt.Sprintf("DELETE FROM chunks WHERE %s", wtExpr),
			fmt.Sprintf("DELETE FROM sources WHERE %s", wtExpr),
			fmt.Sprintf("DELETE FROM events WHERE %s", wtExpr),
			fmt.Sprintf("DELETE FROM session_checkpoints WHERE %s", wtExpr),
			fmt.Sprintf("DELETE FROM repo_cache WHERE %s", repoExpr),
		} {
			if err := execCount(stmt, normWt); err != nil {
				return PurgeResult{}, err
			}
		}
		return PurgeResult{OK: true, Purged: PurgeWorktree, DeletedRows: deleted}, nil

	case PurgeSession:
		sid := normSessionID(p.SessionID)
		for _, tbl := range []string{"chunks", "chunks_tri", "sources", "events", "file_reads", "file_snapshots", "ghost_interceptions", "session_checkpoints"} {
			if err := execCount(fmt.Sprintf("DELETE FROM %s WHERE session_id = ?", tbl), sid); err != nil {
				return PurgeResult{}, err
			}
		}
		cid := identity.ConvID(sid)
		for _, mk := range convScopedExact {
			if err := execCount("DELETE FROM meta WHERE key = ?", mk(cid)); err != nil {
				return PurgeResult{}, err
			}
		}
		escSid := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(sid)
		if err := execCount(
			`DELETE FROM meta WHERE key LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\'`,
			"cache_alert:"+escSid+":%",
			"large_read_confirm:conv:"+escSid+":%",
			"large_read_confirm:sub:"+escSid+":%",
			"sensitive_read_confirm:"+escSid+":%",
			"sensitive_read_confirm:conv:"+escSid+":%",
			"sensitive_read_confirm:sub:"+escSid+":%",
		); err != nil {
			return PurgeResult{}, err
		}
		return PurgeResult{OK: true, Purged: PurgeSession, DeletedRows: deleted}, nil

	case PurgeStale:
		days := p.OlderThanDays
		if days <= 0 {
			days = 14
		}
		cutoffMs := time.Now().UnixMilli() - int64(days)*24*60*60*1000
		cutoffIso := time.UnixMilli(cutoffMs).UTC().Format(time.RFC3339Nano)
		for _, item := range []struct {
			sql string
			arg any
		}{
			{"DELETE FROM chunks WHERE source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)", cutoffMs},
			{"DELETE FROM chunks_tri WHERE source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)", cutoffMs},
			{"DELETE FROM sources WHERE accessed_ts < ?", cutoffMs},
			{"DELETE FROM events WHERE created_at < ?", cutoffIso},
			{"DELETE FROM file_reads WHERE read_ts < ?", cutoffMs},
			{"DELETE FROM file_snapshots WHERE updated_ts < ?", cutoffMs},
			{"DELETE FROM ghost_interceptions WHERE blocked_ts < ?", cutoffMs},
		} {
			if err := execCount(item.sql, item.arg); err != nil {
				return PurgeResult{}, err
			}
		}
		return PurgeResult{OK: true, Purged: PurgeStale, DeletedRows: deleted}, nil

	default:
		return PurgeResult{}, fmt.Errorf("store: invalid purge scope %q", p.Scope)
	}
}

func (db *DB) Maintain(ctx context.Context, m Maintenance) (MaintenanceResult, error) {
	if db == nil || db.raw == nil {
		return MaintenanceResult{}, errors.New("store: db is closed")
	}
	res := MaintenanceResult{OK: true, CheckpointStatus: "skipped"}

	if m.OptimizeFTS {
		for _, tbl := range []string{"chunks", "chunks_tri"} {
			var stmt string
			if m.FullOptimize {
				stmt = fmt.Sprintf("INSERT INTO %s(%s) VALUES('optimize')", tbl, tbl)
			} else {
				stmt = fmt.Sprintf("INSERT INTO %s(%s, rank) VALUES('merge', -200)", tbl, tbl)
			}
			if _, err := db.raw.ExecContext(ctx, stmt); err != nil {
				res.OK = false
				return res, err
			}
		}
		res.FTSOptimized = true
	}

	if m.Vacuum {
		if _, err := db.raw.ExecContext(ctx, "VACUUM"); err != nil {
			res.OK = false
			return res, err
		}
		_ = SetMeta(db.Q, KeyLastVacuumTs(), time.Now().UnixMilli())
		res.Vacuumed = true
	}

	if m.WALCheckpoint || m.Vacuum {
		var busy, logPages, cpPages int
		err := db.raw.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &cpPages)
		if err != nil {
			res.CheckpointStatus = "failed"
			res.OK = false
			return res, err
		}
		if busy != 0 || (logPages > 0 && cpPages >= 0 && cpPages < logPages) {
			res.CheckpointStatus = "busy"
		} else {
			res.CheckpointStatus = "completed"
		}
	}

	health, _ := db.FragmentationInfo()
	res.Health = health
	return res, nil
}

func (db *DB) FragmentationInfo() (StorageHealth, error) {
	if db == nil || db.raw == nil {
		return StorageHealth{}, errors.New("store: db is closed")
	}
	var h StorageHealth
	h.PageSize = 4096
	_ = db.raw.QueryRow("PRAGMA page_size").Scan(&h.PageSize)
	_ = db.raw.QueryRow("PRAGMA page_count").Scan(&h.PageCount)
	_ = db.raw.QueryRow("PRAGMA freelist_count").Scan(&h.FreelistPages)

	if st, err := os.Stat(db.path); err == nil {
		h.DBSizeBytes = st.Size()
	} else {
		h.DBSizeBytes = h.PageCount * h.PageSize
	}
	if wst, err := os.Stat(db.path + "-wal"); err == nil {
		h.WALSizeBytes = wst.Size()
	}

	logicalBytes := h.PageCount * h.PageSize
	h.ReclaimableBytes = h.FreelistPages * h.PageSize
	denom := h.DBSizeBytes
	if logicalBytes > denom {
		denom = logicalBytes
	}
	if denom > 0 {
		h.ReclaimablePct = math.Round((float64(h.ReclaimableBytes)/float64(denom))*1000) / 10
	}
	if ts, ok, err := GetMeta(db.Q, KeyLastVacuumTs()); err == nil && ok {
		h.LastVacuumTs = ts
	}
	return h, nil
}

func (db *DB) DoctorSummary() (DoctorInfo, error) {
	if db == nil || db.raw == nil {
		return DoctorInfo{}, errors.New("store: db is closed")
	}
	var uv int
	_ = db.raw.QueryRow("PRAGMA user_version").Scan(&uv)
	sv, _, _ := GetMeta(db.Q, KeySchemaVersion())
	integrity, err := db.IntegrityCheck()
	if err != nil {
		integrity = err.Error()
	}
	health, _ := db.FragmentationInfo()
	return DoctorInfo{
		DBPath:        db.path,
		SchemaVersion: sv,
		UserVersion:   uv,
		Integrity:     integrity,
		Health:        health,
	}, nil
}
