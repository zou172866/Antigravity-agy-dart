package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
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
	RequestedBytes      int64 `json:"requestedBytes"`
	UnknownRequests     int64 `json:"unknownRequests"`
	HintBytes           int64 `json:"hintBytes"`
	IndexedBytes        int64 `json:"indexedBytes"`
	RetrievedBytes      int64 `json:"retrievedBytes"`
	Bypasses            int64 `json:"bypasses"`
	GuardRetries        int64 `json:"guardRetries"`
	LegacyCalls         int64 `json:"legacyCalls"`
	IncompleteCalls     int64 `json:"incompleteCalls"`
	DirectNetBytes      int64 `json:"directNetBytes"`
}

type DBStats struct {
	SessionID          string         `json:"sessionId"`
	Calls              int64          `json:"calls"`
	TotalRawBytes      int64          `json:"totalRawBytes"`
	TotalReturnedBytes int64          `json:"totalReturnedBytes"`
	KeptOutBytes       int64          `json:"keptOutBytes"`
	NetBytes           int64          `json:"netBytes"`
	SavingsPercent     float64        `json:"savingsPercent"`
	TokensKeptOut      int64          `json:"tokensKeptOut"`
	TokenEstimate      string         `json:"tokenEstimate"`
	SourcesCount       int64          `json:"sourcesCount"`
	ChunksCount        int64          `json:"chunksCount"`
	Breakdown          StatsBreakdown `json:"breakdown"`
}

type FeatureROIMetric struct {
	Calls                int64   `json:"calls"`
	SavedBytes           int64   `json:"savedBytes"`
	NetBytes             int64   `json:"netBytes"`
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
	PurgeApp      PurgeScope = "app"
	PurgeStale    PurgeScope = "stale"
)

type PurgeSpec struct {
	SinceTs       int64
	Scope         PurgeScope
	SessionID     identity.SessionID
	Worktree      string
	OlderThanDays int
	NowMs         int64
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
	PruneDeleted  bool
	MaxDBBytes    int64
}

type MaintenanceResult struct {
	OK               bool          `json:"ok"`
	FTSOptimized     bool          `json:"ftsOptimized"`
	Vacuumed         bool          `json:"vacuumed"`
	CheckpointStatus string        `json:"checkpointStatus"`
	PrunedDeleted    int64         `json:"prunedDeleted,omitempty"`
	EvictedSources   int64         `json:"evictedSources,omitempty"`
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

// Only paired output streams and pre-budget search results supply a baseline.
// Index sizes and denied requests are volume indicators, never avoided output.
var outputFeatures = map[string]string{
	"execution":   "sandbox_execute",
	"batch":       "sandbox_execute",
	"cli_filter":  "cli_filter",
	"fast_search": "fast_tools",
	"fast_check":  "fast_tools",
}

var otherFeatures = map[string]string{
	"fast_slice":    "fast_tools",
	"fast_read":     "fast_tools",
	"fast_edit":     "fast_tools",
	"index":         "fts_index",
	"retrieval":     "retrieval",
	"interception":  "large_file_guard",
	"command_guard": "command_guard",
	"dedup":         "read_dedup",
	"modified_diff": "diff_read",
	"diff_read":     "diff_read",
}

const tokenEstimateLabel = "4 B/token equivalent, not billed usage"

type byteBalanceResult struct {
	netBytes       int64
	keptOutBytes   int64
	savingsPercent float64
	tokensKeptOut  int64
}

func computeByteBalance(raw, returned int64) byteBalanceResult {
	netBytes := raw - returned
	keptOut := max(int64(0), netBytes)
	var pct float64
	if raw > 0 {
		pct = math.Round((1000.0*float64(keptOut))/float64(raw)) / 10.0
	}
	if returned > 0 && pct > 99.9 {
		pct = 99.9
	}
	return byteBalanceResult{
		netBytes:       netBytes,
		keptOutBytes:   keptOut,
		savingsPercent: pct,
		tokensKeptOut:  int64(math.Round(float64(keptOut) / 4.0)),
	}
}

type ledgerFeature struct {
	calls, raw, returned int64
}

type ledgerResult struct {
	calls              int64
	totalRawBytes      int64
	totalReturnedBytes int64
	features           map[string]*ledgerFeature
	breakdown          StatsBreakdown
}

// The host can identify a conversation after an anonymous MCP reply. Match
// that receipt for statistics only, never for recovery or reading sources.
const statsOwnerFilter = `(session_id = ? OR (claim_fingerprint IS NOT NULL AND claimed_conv = ?))`

func (q Q) outputLedger(sess identity.SessionID, sinceTs int64) (ledgerResult, error) {
	sid := normSessionID(sess)
	isAll := sid == "all" || sid == "lifetime"
	isApp := sid == "app" && sinceTs > 0

	features := make(map[string]*ledgerFeature, len(outputFeatures)+len(otherFeatures))
	for _, name := range outputFeatures {
		if _, ok := features[name]; !ok {
			features[name] = &ledgerFeature{}
		}
	}
	for _, name := range otherFeatures {
		if _, ok := features[name]; !ok {
			features[name] = &ledgerFeature{}
		}
	}

	var res ledgerResult
	res.features = features

	applyRow := func(cat string, cnt, volume, delivered, unknown, incomplete int64) {
		switch cat {
		case "dedup_bypass":
			res.breakdown.Bypasses += cnt
			return
		case "guard_retry":
			res.breakdown.GuardRetries += cnt
			return
		}
		res.calls += cnt
		if cat == "legacy" {
			res.breakdown.LegacyCalls += cnt
			return
		}
		directName, isDirect := outputFeatures[cat]
		featName := directName
		if !isDirect {
			featName = otherFeatures[cat]
		}
		feat := features[featName]
		if feat == nil {
			return
		}
		feat.calls += cnt
		switch cat {
		case "interception", "command_guard", "dedup", "modified_diff", "diff_read":
			res.breakdown.RequestedBytes += volume
			res.breakdown.UnknownRequests += unknown
			res.breakdown.HintBytes += delivered
			return
		}
		if isDirect {
			feat.raw += volume
			res.totalRawBytes += volume
			res.breakdown.DirectNetBytes += volume - delivered
			res.breakdown.IncompleteCalls += incomplete
		}
		if cat == "index" {
			res.breakdown.IndexedBytes += volume
		}
		if cat == "retrieval" {
			res.breakdown.RetrievedBytes += delivered
		}
		res.totalReturnedBytes += delivered
		feat.returned += delivered
	}

	const catExpr = `CASE
		WHEN output_bytes IS NULL THEN 'legacy'
		WHEN kind = 'dedup' AND key IN ('dedup_bypass', 'modified_diff', 'diff_read') THEN key
		WHEN kind = 'interception' AND key = 'command_guard' THEN key
		ELSE kind END`

	if isApp {
		rows, err := q.qe.Query(fmt.Sprintf(`
			SELECT %s, sandbox_bytes, COALESCE(output_bytes, 0),
			       CASE WHEN sandbox_bytes = 0 THEN 1 ELSE 0 END,
			       CASE WHEN bytes > 0 AND sandbox_bytes = 0 THEN 1 ELSE 0 END,
			       created_at
			FROM events
			WHERE created_at >= ?
		`, catExpr), sinceFloorISO(sinceTs))
		if err != nil {
			return ledgerResult{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var cat, createdAt string
			var vol, del, unk, inc int64
			if err := rows.Scan(&cat, &vol, &del, &unk, &inc, &createdAt); err != nil {
				return ledgerResult{}, err
			}
			if !createdAtOnOrAfter(createdAt, sinceTs) {
				continue
			}
			applyRow(cat, 1, vol, del, unk, inc)
		}
		if err := rows.Err(); err != nil {
			return ledgerResult{}, err
		}
	} else {
		sqlText := fmt.Sprintf(`
			SELECT %s AS category, COUNT(*),
			       COALESCE(SUM(sandbox_bytes), 0),
			       COALESCE(SUM(COALESCE(output_bytes, 0)), 0),
			       COALESCE(SUM(CASE WHEN sandbox_bytes = 0 THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN bytes > 0 AND sandbox_bytes = 0 THEN 1 ELSE 0 END), 0)
			FROM events`, catExpr)
		var rows *sql.Rows
		var err error
		if isAll {
			rows, err = q.qe.Query(sqlText + " GROUP BY category")
		} else {
			rows, err = q.qe.Query(sqlText+" WHERE "+statsOwnerFilter+" GROUP BY category", sid, sid)
		}
		if err != nil {
			return ledgerResult{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var cat string
			var cnt, vol, del, unk, inc int64
			if err := rows.Scan(&cat, &cnt, &vol, &del, &unk, &inc); err != nil {
				return ledgerResult{}, err
			}
			applyRow(cat, cnt, vol, del, unk, inc)
		}
		if err := rows.Err(); err != nil {
			return ledgerResult{}, err
		}
	}

	savedOf := func(f *ledgerFeature) int64 {
		if f == nil || f.raw <= f.returned {
			return 0
		}
		return f.raw - f.returned
	}
	res.breakdown.Interceptions = features["large_file_guard"].calls + features["command_guard"].calls
	res.breakdown.CLIFilters = features["cli_filter"].calls
	res.breakdown.CLIFilterSavedBytes = savedOf(features["cli_filter"])
	res.breakdown.Dedups = features["read_dedup"].calls + features["diff_read"].calls
	res.breakdown.Executions = features["sandbox_execute"].calls
	res.breakdown.Indexes = features["fts_index"].calls
	res.breakdown.FastTools = features["fast_tools"].calls
	res.breakdown.FastToolSavedBytes = savedOf(features["fast_tools"])
	return res, nil
}

// StatsAndFeatureROI derives both views from the same event rows, even when
// another session records a call while we read sources and ghost statistics.
func (q Q) StatsAndFeatureROI(sess identity.SessionID, sinceTs int64) (DBStats, ROIReport, error) {
	ledger, err := q.outputLedger(sess, sinceTs)
	if err != nil {
		return DBStats{}, ROIReport{}, err
	}
	stats, err := q.statsFromLedger(sess, sinceTs, ledger)
	if err != nil {
		return DBStats{}, ROIReport{}, err
	}
	roi, err := q.featureROIFromLedger(sess, sinceTs, ledger)
	return stats, roi, err
}

func (q Q) Stats(sess identity.SessionID, sinceTs int64) (DBStats, error) {
	ledger, err := q.outputLedger(sess, sinceTs)
	if err != nil {
		return DBStats{}, err
	}
	return q.statsFromLedger(sess, sinceTs, ledger)
}

func (q Q) statsFromLedger(sess identity.SessionID, sinceTs int64, ledger ledgerResult) (DBStats, error) {
	sid := normSessionID(sess)
	isAll := sid == "all" || sid == "lifetime"
	isApp := sid == "app" && sinceTs > 0

	var sourcesCount, chunksCount int64
	switch {
	case isApp:
		sRows, sErr := q.qe.Query(`
			SELECT chunk_count, created_at, created_ts
			FROM sources
			WHERE created_at >= ? OR created_ts >= ?
		`, sinceFloorISO(sinceTs), sinceTs)
		if sErr != nil {
			return DBStats{}, sErr
		}
		for sRows.Next() {
			var chunkCnt, createdTs int64
			var createdAt string
			if scanErr := sRows.Scan(&chunkCnt, &createdAt, &createdTs); scanErr != nil {
				_ = sRows.Close()
				return DBStats{}, scanErr
			}
			if createdTs < sinceTs && !createdAtOnOrAfter(createdAt, sinceTs) {
				continue
			}
			sourcesCount++
			chunksCount += chunkCnt
		}
		if rErr := sRows.Err(); rErr != nil {
			_ = sRows.Close()
			return DBStats{}, rErr
		}
		_ = sRows.Close()
	case isAll:
		if err := q.qe.QueryRow("SELECT COUNT(*), COALESCE(SUM(chunk_count), 0) FROM sources").Scan(&sourcesCount, &chunksCount); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return DBStats{}, err
		}
	default:
		if err := q.qe.QueryRow("SELECT COUNT(*), COALESCE(SUM(chunk_count), 0) FROM sources WHERE session_id = ?", sid).Scan(&sourcesCount, &chunksCount); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return DBStats{}, err
		}
	}

	bal := computeByteBalance(ledger.totalRawBytes, ledger.totalReturnedBytes)
	return DBStats{
		SessionID:          sid,
		Calls:              ledger.calls,
		TotalRawBytes:      ledger.totalRawBytes,
		TotalReturnedBytes: ledger.totalReturnedBytes,
		KeptOutBytes:       bal.keptOutBytes,
		NetBytes:           bal.netBytes,
		SavingsPercent:     bal.savingsPercent,
		TokensKeptOut:      bal.tokensKeptOut,
		TokenEstimate:      tokenEstimateLabel,
		SourcesCount:       sourcesCount,
		ChunksCount:        chunksCount,
		Breakdown:          ledger.breakdown,
	}, nil
}

func (q Q) FeatureROI(sess identity.SessionID, sinceTs int64) (ROIReport, error) {
	ledger, err := q.outputLedger(sess, sinceTs)
	if err != nil {
		return ROIReport{}, err
	}
	return q.featureROIFromLedger(sess, sinceTs, ledger)
}

func (q Q) featureROIFromLedger(sess identity.SessionID, sinceTs int64, ledger ledgerResult) (ROIReport, error) {
	sid := normSessionID(sess)
	ghost, err := q.GhostStats(sess, sinceTs)
	if err != nil {
		return ROIReport{}, err
	}

	features := make(map[string]FeatureROIMetric, len(ledger.features))
	for name, b := range ledger.features {
		bal := computeByteBalance(b.raw, b.returned)
		var avg int64
		if b.calls > 0 {
			avg = int64(math.Round(float64(bal.keptOutBytes) / float64(b.calls)))
		}
		status := "unused"
		if b.calls > 0 {
			if bal.tokensKeptOut >= 1000 || bal.savingsPercent >= 50 {
				status = "high_roi"
			} else {
				status = "active"
			}
		}
		m := FeatureROIMetric{
			Calls:                b.calls,
			SavedBytes:           bal.keptOutBytes,
			NetBytes:             bal.netBytes,
			EstTokensSaved:       bal.tokensKeptOut,
			AvgSavedBytesPerCall: avg,
			ReductionPct:         bal.savingsPercent,
			Status:               status,
		}
		if name == "read_dedup" {
			m.Bypasses = ledger.breakdown.Bypasses
			if b.calls > 0 {
				m.BypassRate = math.Round((float64(m.Bypasses)/float64(b.calls))*10000) / 10000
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

const appSourceFilter = "created_ts >= ? OR (created_ts <= 0 AND julianday(created_at) >= julianday(?))"

func appStartISO(ts int64) string { return time.UnixMilli(ts).UTC().Format("2006-01-02T15:04:05.000Z") }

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
	deleteChunks157 := func(whereSQL string, args ...any) error {
		countSQL := "SELECT COUNT(*) FROM chunk_meta WHERE start_line IS NOT NULL"
		delSQL := "DELETE FROM chunk_meta"
		if whereSQL != "" {
			countSQL += " AND (" + whereSQL + ")"
			delSQL += " WHERE " + whereSQL
		}
		var metaCount int64
		if err := q.qe.QueryRow(countSQL, args...).Scan(&metaCount); err != nil {
			return err
		}
		res, err := q.qe.Exec(delSQL, args...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		// SQLite RowsAffected() excludes rows removed by chunk_meta_ad triggers on
		// chunks and chunks_tri. Count 2*n (FTS tables) + metaCount (legacy chunk_meta
		// parity for rows with non-NULL line metadata).
		deleted += 2*n + metaCount
		return nil
	}

	switch p.Scope {
	case PurgeAll:
		var chunkStmts []string
		if q.isV157 {
			if err := deleteChunks157(""); err != nil {
				return PurgeResult{}, err
			}
			chunkStmts = []string{
				"INSERT INTO chunks(chunks) VALUES('rebuild')",
				"INSERT INTO chunks_tri(chunks_tri) VALUES('rebuild')",
			}
		} else {
			chunkStmts = []string{
				"DELETE FROM chunks",
				"INSERT INTO chunks(chunks) VALUES('rebuild')",
				"DELETE FROM chunks_tri",
				"INSERT INTO chunks_tri(chunks_tri) VALUES('rebuild')",
				"DELETE FROM chunk_meta",
			}
		}
		tailStmts := []string{
			"DELETE FROM sources",
			"DELETE FROM events",
			"DELETE FROM file_reads",
			"DELETE FROM file_snapshots",
			"DELETE FROM repo_cache",
			"DELETE FROM outline_cache",
			"DELETE FROM ghost_interceptions",
			"DELETE FROM session_checkpoints",
			`DELETE FROM meta WHERE key LIKE 'large\_read\_confirm:%' ESCAPE '\'
			   OR key LIKE 'sensitive\_read\_confirm:%' ESCAPE '\'
			   OR key LIKE 'claude\_read\_pending:%' ESCAPE '\'
			   OR key LIKE 'cache\_alert:%' ESCAPE '\'
			   OR key LIKE 'compact\_invalidated:%' ESCAPE '\'
			   OR key LIKE 'compact\_anchor\_injected:%' ESCAPE '\'
			   OR key LIKE 'read\_history:%' ESCAPE '\'
			   OR key LIKE 'conv\_turn\_seq:%' ESCAPE '\'
			   OR key LIKE 'conv\_ctx\_tokens:%' ESCAPE '\'
			   OR key LIKE 'ctx\_tx\_stat:%' ESCAPE '\'
			   OR key LIKE 'session\_workspace:%' ESCAPE '\'
			   OR key LIKE 'watchdog\_lease:%' ESCAPE '\'
			   OR key LIKE 'cache:ttl\_keepalive\_sent\_ts:%' ESCAPE '\'
			   OR key LIKE 'memory\_distill\_fp:%' ESCAPE '\'
			   OR key LIKE 'memory\_archived:%' ESCAPE '\'
			   OR key LIKE 'jit\_idx:%' ESCAPE '\'
			   OR key GLOB 'idle_wakeup:*'
			   OR key GLOB 'idle_wakeup_guard:*'`,
		}
		for _, stmt := range append(chunkStmts, tailStmts...) {
			if err := execCount(stmt); err != nil {
				return PurgeResult{}, err
			}
		}
		return PurgeResult{OK: true, Purged: PurgeAll, DeletedRows: deleted}, nil

	case PurgeApp:
		if p.SinceTs <= 0 {
			return PurgeResult{}, errors.New("store: missing application start")
		}
		// Select the same sources for each FTS table before deleting their metadata.
		since := appStartISO(p.SinceTs)
		if q.isV157 {
			if err := deleteChunks157("source_id IN (SELECT id FROM sources WHERE "+appSourceFilter+")", p.SinceTs, since); err != nil {
				return PurgeResult{}, err
			}
		} else {
			for _, tbl := range []string{"chunks", "chunks_tri", "chunk_meta"} {
				if err := execCount("DELETE FROM "+tbl+" WHERE source_id IN (SELECT id FROM sources WHERE "+appSourceFilter+")", p.SinceTs, since); err != nil {
					return PurgeResult{}, err
				}
			}
		}
		if err := execCount("DELETE FROM sources WHERE "+appSourceFilter, p.SinceTs, since); err != nil {
			return PurgeResult{}, err
		}
		if err := execCount("DELETE FROM events WHERE julianday(created_at) >= julianday(?)", since); err != nil {
			return PurgeResult{}, err
		}
		for _, stmt := range []string{
			"DELETE FROM file_reads WHERE read_ts >= ?",
			"DELETE FROM file_snapshots WHERE updated_ts >= ?",
			"DELETE FROM ghost_interceptions WHERE blocked_ts >= ?",
			"DELETE FROM session_checkpoints WHERE updated_ts >= ?",
		} {
			if err := execCount(stmt, p.SinceTs); err != nil {
				return PurgeResult{}, err
			}
		}
		return PurgeResult{OK: true, Purged: PurgeApp, DeletedRows: deleted}, nil
	case PurgeWorktree:
		normWt := normalizeWorktreeForMatch(p.Worktree)
		if normWt == "" {
			return PurgeResult{}, errors.New("store: purge(worktree) requires non-empty worktree")
		}
		if err := purgeWorktreeReadHistoryMeta(q, p.Worktree, normWt); err != nil {
			return PurgeResult{}, err
		}
		wtExpr := worktreeMatchSQL("worktree")
		repoExpr := worktreeMatchSQL("workspace_dir")
		if q.isV157 {
			if err := deleteChunks157(
				fmt.Sprintf("%s OR source_id IN (SELECT id FROM sources WHERE %s)", wtExpr, wtExpr),
				normWt, normWt,
			); err != nil {
				return PurgeResult{}, err
			}
		} else {
			for _, stmt := range []string{
				fmt.Sprintf("DELETE FROM chunks_tri WHERE source_id IN (SELECT id FROM sources WHERE %s)", wtExpr),
				fmt.Sprintf("DELETE FROM chunk_meta WHERE source_id IN (SELECT id FROM sources WHERE %s)", wtExpr),
				fmt.Sprintf("DELETE FROM chunks WHERE %s", wtExpr),
			} {
				if err := execCount(stmt, normWt); err != nil {
					return PurgeResult{}, err
				}
			}
		}
		for _, stmt := range []string{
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
		if _, err := q.qe.Exec("UPDATE events SET claimed_conv = NULL, claim_fingerprint = NULL WHERE claim_fingerprint IS NOT NULL AND claimed_conv = ?", sid); err != nil {
			return PurgeResult{}, err
		}
		var sessionTables []string
		if q.isV157 {
			if err := deleteChunks157("session_id = ? OR source_id IN (SELECT id FROM sources WHERE session_id = ?)", sid, sid); err != nil {
				return PurgeResult{}, err
			}
			sessionTables = []string{"sources", "events", "file_reads", "file_snapshots", "ghost_interceptions", "session_checkpoints"}
		} else {
			if err := execCount("DELETE FROM chunk_meta WHERE source_id IN (SELECT id FROM sources WHERE session_id = ?)", sid); err != nil {
				return PurgeResult{}, err
			}
			sessionTables = []string{"chunks", "chunks_tri", "sources", "events", "file_reads", "file_snapshots", "ghost_interceptions", "session_checkpoints"}
		}
		for _, tbl := range sessionTables {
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
		nowMs := p.NowMs
		if nowMs <= 0 {
			nowMs = time.Now().UnixMilli()
		}
		cutoffMs := nowMs - int64(days)*24*60*60*1000
		evDeleted, err := q.purgeStaleEvents(cutoffMs)
		if err != nil {
			return PurgeResult{}, err
		}
		deleted += evDeleted
		if q.isV157 {
			if err := deleteChunks157("source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)", cutoffMs); err != nil {
				return PurgeResult{}, err
			}
		} else {
			for _, stmt := range []string{
				"DELETE FROM chunks WHERE source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)",
				"DELETE FROM chunks_tri WHERE source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)",
				"DELETE FROM chunk_meta WHERE source_id IN (SELECT id FROM sources WHERE accessed_ts < ?)",
			} {
				if err := execCount(stmt, cutoffMs); err != nil {
					return PurgeResult{}, err
				}
			}
		}
		for _, item := range []struct {
			sql string
			arg any
		}{
			{"DELETE FROM sources WHERE accessed_ts < ?", cutoffMs},
			{"DELETE FROM file_reads WHERE read_ts < ?", cutoffMs},
			{"DELETE FROM file_snapshots WHERE updated_ts < ?", cutoffMs},
			{"DELETE FROM ghost_interceptions WHERE blocked_ts < ?", cutoffMs},
			{"DELETE FROM session_checkpoints WHERE updated_ts < ?", cutoffMs},
			{"DELETE FROM outline_cache WHERE updated_ts < ?", cutoffMs},
			{"DELETE FROM repo_cache WHERE updated_ts < ?", cutoffMs},
		} {
			if err := execCount(item.sql, item.arg); err != nil {
				return PurgeResult{}, err
			}
		}
		metaDeleted, err := q.pruneStaleMeta(cutoffMs)
		if err != nil {
			return PurgeResult{}, err
		}
		deleted += metaDeleted
		return PurgeResult{OK: true, Purged: PurgeStale, DeletedRows: deleted}, nil

	default:
		return PurgeResult{}, fmt.Errorf("store: invalid purge scope %q", p.Scope)
	}
}

func (q Q) purgeStaleEvents(cutoffMs int64) (int64, error) {
	cutoffFloor := time.UnixMilli(cutoffMs).UTC().Add(-24 * time.Hour).Format("2006-01-02T15:04:05")
	fastRes, err := q.qe.Exec(`
		DELETE FROM events
		WHERE created_at < ?
		  AND (
			created_at GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-5][0-9]Z'
			OR (
				length(created_at) >= 22
				AND length(created_at) <= 30
				AND created_at GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-5][0-9].[0-9]*Z'
				AND substr(created_at, 21, length(created_at) - 21) NOT GLOB '*[^0-9]*'
			)
		  )
		  AND strftime('%Y-%m-%dT%H:%M:%S', substr(created_at, 1, 19)) = substr(created_at, 1, 19)
	`, cutoffFloor)
	if err != nil {
		return 0, err
	}
	deleted, _ := fastRes.RowsAffected()

	rows, err := q.qe.Query("SELECT seq, created_at FROM events WHERE created_at < ?", cutoffCeilISO(cutoffMs))
	if err != nil {
		return deleted, err
	}
	var staleSeqs []int64
	for rows.Next() {
		var seq int64
		var createdAt string
		if sErr := rows.Scan(&seq, &createdAt); sErr != nil {
			_ = rows.Close()
			return deleted, sErr
		}
		if createdAtBefore(createdAt, cutoffMs) {
			staleSeqs = append(staleSeqs, seq)
		}
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return deleted, rErr
	}
	_ = rows.Close()

	const batchSize = 500
	for start := 0; start < len(staleSeqs); start += batchSize {
		end := start + batchSize
		if end > len(staleSeqs) {
			end = len(staleSeqs)
		}
		chunk := staleSeqs[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, seq := range chunk {
			placeholders[i] = "?"
			args[i] = seq
		}
		res, delErr := q.qe.Exec("DELETE FROM events WHERE seq IN ("+strings.Join(placeholders, ",")+")", args...)
		if delErr != nil {
			return deleted, delErr
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return deleted, nil
}

func (q Q) pruneStaleMeta(cutoffMs int64) (int64, error) {
	activeConvs := make(map[string]struct{})
	for _, tbl := range []string{"sources", "events", "file_reads", "file_snapshots", "ghost_interceptions", "session_checkpoints"} {
		rows, err := q.qe.Query("SELECT DISTINCT session_id FROM " + tbl)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var sid string
			if sErr := rows.Scan(&sid); sErr != nil {
				_ = rows.Close()
				return 0, sErr
			}
			if sid != "" {
				activeConvs[sid] = struct{}{}
			}
		}
		if rErr := rows.Err(); rErr != nil {
			_ = rows.Close()
			return 0, rErr
		}
		_ = rows.Close()
	}
	if lpt, ok, err := GetMeta(q, KeyLastPrimaryTurn()); err == nil && ok && lpt.ConversationID != "" {
		activeConvs[lpt.ConversationID] = struct{}{}
	}

	liveSources := make(map[string]struct{})
	sRows, err := q.qe.Query("SELECT id FROM sources")
	if err != nil {
		return 0, err
	}
	for sRows.Next() {
		var id string
		if sErr := sRows.Scan(&id); sErr != nil {
			_ = sRows.Close()
			return 0, sErr
		}
		if id != "" {
			liveSources[id] = struct{}{}
		}
	}
	if rErr := sRows.Err(); rErr != nil {
		_ = sRows.Close()
		return 0, rErr
	}
	_ = sRows.Close()

	rows, err := q.qe.Query(`
		SELECT key, value FROM meta
		WHERE key LIKE 'conv\_turn\_seq:%' ESCAPE '\'
		   OR key LIKE 'conv\_ctx\_tokens:%' ESCAPE '\'
		   OR key LIKE 'watchdog\_lease:%' ESCAPE '\'
		   OR key LIKE 'session\_workspace:%' ESCAPE '\'
		   OR key LIKE 'compact\_invalidated:%' ESCAPE '\'
		   OR key LIKE 'compact\_anchor\_injected:%' ESCAPE '\'
		   OR key LIKE 'idle\_wakeup:%' ESCAPE '\'
		   OR key LIKE 'idle\_wakeup\_guard:%' ESCAPE '\'
		   OR key LIKE 'read\_history:%' ESCAPE '\'
		   OR key LIKE 'ctx\_tx\_stat:%' ESCAPE '\'
		   OR key LIKE 'cache\_alert:%' ESCAPE '\'
		   OR key LIKE 'large\_read\_confirm:%' ESCAPE '\'
		   OR key LIKE 'sensitive\_read\_confirm:%' ESCAPE '\'
		   OR key LIKE 'claude\_read\_pending:%' ESCAPE '\'
		   OR key LIKE 'cache:ttl\_keepalive\_state:%' ESCAPE '\'
		   OR key LIKE 'cache:ttl\_keepalive\_sent\_ts:%' ESCAPE '\'
		   OR key LIKE 'cutoff:session:%' ESCAPE '\'
		   OR key LIKE 'memory\_distill\_fp:%' ESCAPE '\'
		   OR key LIKE 'memory\_archived:%' ESCAPE '\'
		   OR key LIKE 'jit\_idx:%' ESCAPE '\'
	`)
	if err != nil {
		return 0, err
	}
	type kv struct{ k, v string }
	var candidates []kv
	for rows.Next() {
		var k, v string
		if sErr := rows.Scan(&k, &v); sErr != nil {
			_ = rows.Close()
			return 0, sErr
		}
		candidates = append(candidates, kv{k: k, v: v})
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return 0, rErr
	}
	_ = rows.Close()

	if len(candidates) == 0 {
		return 0, nil
	}

	// Pass 1: evaluate timestamped keys and promote fresh conversations into activeConvs.
	var toDelete []string
	var deferred []kv
	for _, c := range candidates {
		switch {
		case strings.HasPrefix(c.k, "jit_idx:"):
			var jm JITSourceMeta
			if err := json.Unmarshal([]byte(c.v), &jm); err != nil || jm.SourceID == "" {
				toDelete = append(toDelete, c.k)
			} else if _, alive := liveSources[jm.SourceID]; !alive {
				toDelete = append(toDelete, c.k)
			}
		case strings.HasPrefix(c.k, "large_read_confirm:"),
			strings.HasPrefix(c.k, "sensitive_read_confirm:"),
			strings.HasPrefix(c.k, "claude_read_pending:"):
			ts := extractMetaJSONTimestamp(c.v)
			if ts <= 0 || ts < cutoffMs {
				toDelete = append(toDelete, c.k)
			}
		case strings.HasPrefix(c.k, "conv_turn_seq:"),
			strings.HasPrefix(c.k, "conv_ctx_tokens:"),
			strings.HasPrefix(c.k, "watchdog_lease:"),
			strings.HasPrefix(c.k, "session_workspace:"),
			strings.HasPrefix(c.k, "cache:ttl_keepalive_state:"),
			(strings.HasPrefix(c.k, "idle_wakeup_guard:") && strings.HasSuffix(c.k, ":last_block_ts")):
			cid := extractConvIDFromMetaKey(c.k)
			ts := extractMetaJSONTimestamp(c.v)
			if ts >= cutoffMs {
				if cid != "" {
					activeConvs[cid] = struct{}{}
				}
			} else if ts > 0 {
				toDelete = append(toDelete, c.k)
			} else if _, alive := activeConvs[cid]; !alive {
				toDelete = append(toDelete, c.k)
			}
		default:
			deferred = append(deferred, c)
		}
	}

	// Pass 2: prune non-timestamped per-conversation keys whose conversation is no longer active.
	for _, c := range deferred {
		cid := extractConvIDFromMetaKey(c.k)
		if cid == "" {
			continue
		}
		if _, alive := activeConvs[cid]; !alive {
			toDelete = append(toDelete, c.k)
		}
	}

	var deleted int64
	for _, k := range toDelete {
		res, err := q.qe.Exec("DELETE FROM meta WHERE key = ?", k)
		if err != nil {
			return deleted, err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return deleted, nil
}

func extractMetaJSONTimestamp(raw string) int64 {
	ts, ok := parseMetaTimestampMs(raw)
	if !ok {
		return 0
	}
	return ts
}

func extractConvIDFromMetaKey(k string) string {
	for _, prefix := range []string{
		"compact_invalidated:steps:",
		"compact_invalidated:tx_stat:",
		"compact_invalidated:cmd:",
		"compact_invalidated:",
		"compact_anchor_injected:",
		"conv_turn_seq:",
		"conv_ctx_tokens:",
		"watchdog_lease:",
		"session_workspace:",
		"cache:ttl_keepalive_state:",
		"cache:ttl_keepalive_sent_ts:",
		"idle_wakeup:session:",
		"read_history:",
		"ctx_tx_stat:",
		"memory_distill_fp:",
		"memory_archived:",
		"cutoff:session:",
	} {
		if strings.HasPrefix(k, prefix) {
			return strings.TrimPrefix(k, prefix)
		}
	}
	if strings.HasPrefix(k, "idle_wakeup_guard:") {
		rest := strings.TrimPrefix(k, "idle_wakeup_guard:")
		if idx := strings.LastIndex(rest, ":"); idx > 0 {
			return rest[:idx]
		}
		return rest
	}
	if strings.HasPrefix(k, "cache_alert:") {
		rest := strings.TrimPrefix(k, "cache_alert:")
		if idx := strings.Index(rest, ":"); idx > 0 {
			return rest[:idx]
		}
		return rest
	}
	return ""
}

func (db *DB) PruneDeletedFiles(ctx context.Context) (int64, error) {
	if db == nil || db.raw == nil {
		return 0, errors.New("store: db is closed")
	}
	rows, err := db.raw.QueryContext(ctx, "SELECT id, label FROM sources WHERE kind = 'file'")
	if err != nil {
		return 0, err
	}
	var missingIDs []string
	for rows.Next() {
		var id, label string
		if sErr := rows.Scan(&id, &label); sErr != nil {
			_ = rows.Close()
			return 0, sErr
		}
		trimmed := strings.TrimSpace(label)
		if trimmed == "" || strings.Contains(trimmed, "://") || !isAbsoluteLocalPath(trimmed) {
			continue
		}
		if _, stErr := os.Stat(trimmed); errors.Is(stErr, os.ErrNotExist) {
			missingIDs = append(missingIDs, id)
		}
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return 0, rErr
	}
	_ = rows.Close()

	if len(missingIDs) == 0 {
		return 0, nil
	}

	if err := db.Update(ctx, func(tx *Tx) error {
		for _, id := range missingIDs {
			if err := deleteSourceCascade(tx.Q, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return int64(len(missingIDs)), nil
}

func isAbsoluteLocalPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return true
	}
	if len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return true
	}
	return false
}

func deleteSourceCascade(q Q, sourceID string) error {
	stmts := []string{
		"DELETE FROM chunks WHERE source_id = ?",
		"DELETE FROM chunks_tri WHERE source_id = ?",
		"DELETE FROM chunk_meta WHERE source_id = ?",
		"DELETE FROM sources WHERE id = ?",
	}
	if q.isV157 {
		stmts = []string{
			"DELETE FROM chunk_meta WHERE source_id = ?",
			"DELETE FROM sources WHERE id = ?",
		}
	}
	for _, stmt := range stmts {
		if _, err := q.qe.Exec(stmt, sourceID); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) EnforceMaxSize(ctx context.Context, maxBytes int64) (int64, error) {
	if db == nil || db.raw == nil {
		return 0, errors.New("store: db is closed")
	}
	if maxBytes <= 0 {
		return 0, nil
	}

	if db.path != "" && db.path != ":memory:" && !strings.HasPrefix(db.path, "file::memory:") {
		if st, err := os.Stat(db.path); err == nil {
			totalSize := st.Size()
			if wst, wErr := os.Stat(db.path + "-wal"); wErr == nil {
				totalSize += wst.Size()
			}
			if totalSize <= maxBytes {
				return 0, nil
			}
		}
	}

	targetBytes := (maxBytes * 85) / 100
	if targetBytes < 1 {
		targetBytes = maxBytes
	}

	var totalEvicted int64
	for pass := 0; pass < 5; pass++ {
		if err := ctx.Err(); err != nil {
			return totalEvicted, err
		}
		health, err := db.FragmentationInfo()
		if err != nil {
			return totalEvicted, err
		}
		totalSize := health.DBSizeBytes + health.WALSizeBytes
		if totalSize <= maxBytes {
			return totalEvicted, nil
		}

		// Checkpoint WAL first so uncheckpointed WAL pages do not inflate totalSize.
		if health.WALSizeBytes > 0 {
			if _, cpErr := db.raw.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); cpErr == nil {
				if h2, hErr := db.FragmentationInfo(); hErr == nil {
					health = h2
					totalSize = health.DBSizeBytes + health.WALSizeBytes
					if totalSize <= maxBytes {
						return totalEvicted, nil
					}
				}
			}
		}

		// Reclaim existing freelist/WAL bloat first if that alone brings us below target.
		if health.ReclaimableBytes >= 32*1024 && (health.DBSizeBytes-health.ReclaimableBytes) <= targetBytes {
			if err := db.checkpointAndVacuum(ctx); err != nil {
				return totalEvicted, err
			}
			continue
		}

		needToFree := totalSize - targetBytes
		var passEvicted int64
		var hasMore bool
		_, _ = db.PruneExecutionSnapshots(ctx, 32)
		err = db.Update(ctx, func(tx *Tx) error {
			rows, qErr := tx.qe.Query(`
				SELECT id, bytes_total
				FROM sources
				WHERE session_id NOT LIKE 'memory:%' AND kind NOT IN ('memory', 'execution-snapshot')
				ORDER BY accessed_ts ASC, created_ts ASC, rowid ASC
			`)
			if qErr != nil {
				return qErr
			}
			type candidate struct {
				id    string
				bytes int64
			}
			var cands []candidate
			var totalCandBytes int64
			for rows.Next() {
				var c candidate
				if sErr := rows.Scan(&c.id, &c.bytes); sErr != nil {
					_ = rows.Close()
					return sErr
				}
				if c.bytes < 1 {
					c.bytes = 1
				}
				cands = append(cands, c)
				totalCandBytes += c.bytes
			}
			if rErr := rows.Err(); rErr != nil {
				_ = rows.Close()
				return rErr
			}
			_ = rows.Close()

			if len(cands) == 0 || totalCandBytes <= 0 {
				return nil
			}

			var estFreed int64
			for i, c := range cands {
				if dErr := deleteSourceCascade(tx.Q, c.id); dErr != nil {
					return dErr
				}
				passEvicted++
				estShare := (totalSize * c.bytes) / totalCandBytes
				if estShare < 4096 {
					estShare = 4096
				}
				estFreed += estShare
				if estFreed >= needToFree {
					hasMore = i+1 < len(cands)
					break
				}
			}
			return nil
		})
		if err != nil {
			return totalEvicted, err
		}
		totalEvicted += passEvicted

		if passEvicted == 0 {
			// Nothing left to evict; checkpoint/vacuum if reclaimable space exists, then stop.
			if health.WALSizeBytes > 0 || health.ReclaimableBytes >= 32*1024 {
				_ = db.checkpointAndVacuum(ctx)
			}
			return totalEvicted, nil
		}

		after, _ := db.FragmentationInfo()
		if after.ReclaimableBytes >= 32*1024 || after.ReclaimablePct >= 5.0 || (after.DBSizeBytes+after.WALSizeBytes) > maxBytes {
			if err := db.checkpointAndVacuum(ctx); err != nil {
				return totalEvicted, err
			}
		}
		if !hasMore {
			return totalEvicted, nil
		}
	}
	return totalEvicted, nil
}

func (db *DB) checkpointAndVacuum(ctx context.Context) error {
	_, _ = db.raw.ExecContext(ctx, "INSERT INTO chunks(chunks) VALUES('optimize')")
	_, _ = db.raw.ExecContext(ctx, "INSERT INTO chunks_tri(chunks_tri) VALUES('optimize')")
	if _, err := db.raw.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	if _, err := db.raw.ExecContext(ctx, "VACUUM"); err != nil {
		return err
	}
	_ = SetMeta(db.Q, KeyLastVacuumTs(), time.Now().UnixMilli())
	_, err := db.raw.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func (db *DB) Maintain(ctx context.Context, m Maintenance) (MaintenanceResult, error) {
	if db == nil || db.raw == nil {
		return MaintenanceResult{}, errors.New("store: db is closed")
	}
	res := MaintenanceResult{OK: true, CheckpointStatus: "skipped"}

	if m.PruneDeleted {
		pruned, err := db.PruneDeletedFiles(ctx)
		if err != nil {
			res.OK = false
			return res, err
		}
		res.PrunedDeleted = pruned
	}

	if m.MaxDBBytes > 0 {
		evicted, err := db.EnforceMaxSize(ctx, m.MaxDBBytes)
		if err != nil {
			res.OK = false
			return res, err
		}
		res.EvictedSources = evicted
	}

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

// PruneExecutionSnapshots keeps at most keep (default 32) most-recent
// execution-snapshot sources so in-flight snapshots never displace durable sources.
func (db *DB) PruneExecutionSnapshots(ctx context.Context, keep int) (int64, error) {
	if db == nil || db.raw == nil {
		return 0, nil
	}
	if keep <= 0 {
		keep = 32
	}
	var pruned int64
	err := db.Update(ctx, func(tx *Tx) error {
		rows, err := tx.qe.Query(
			"SELECT id FROM sources WHERE kind = 'execution-snapshot' ORDER BY created_ts DESC, rowid DESC LIMIT -1 OFFSET ?",
			keep,
		)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if sErr := rows.Scan(&id); sErr != nil {
				_ = rows.Close()
				return sErr
			}
			if id != "" {
				ids = append(ids, id)
			}
		}
		if rErr := rows.Err(); rErr != nil {
			_ = rows.Close()
			return rErr
		}
		_ = rows.Close()
		for _, id := range ids {
			if err := deleteSourceCascade(tx.Q, id); err != nil {
				return err
			}
			pruned++
		}
		if pruned > 0 {
			_, _ = tx.qe.Exec("INSERT OR REPLACE INTO meta(key, value) VALUES ('fts_dirty', '1')")
		}
		return nil
	})
	return pruned, err
}

// DeleteSourceByID removes a single source and its FTS chunks cleanly.
func (db *DB) DeleteSourceByID(ctx context.Context, id string) error {
	if db == nil || db.raw == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	return db.Update(ctx, func(tx *Tx) error {
		if err := deleteSourceCascade(tx.Q, id); err != nil {
			return err
		}
		_, _ = tx.qe.Exec("INSERT OR REPLACE INTO meta(key, value) VALUES ('fts_dirty', '1')")
		return nil
	})
}

func purgeWorktreeReadHistoryMeta(q Q, rawWorktree, normWt string) error {
	candidates := map[string]bool{}
	addHash := func(s string) {
		if s == "" {
			return
		}
		sum := sha256.Sum256([]byte(s))
		candidates[hex.EncodeToString(sum[:])] = true
	}
	addHash(normWt)
	if resolved, err := filepath.Abs(rawWorktree); err == nil {
		if realP, err := filepath.EvalSymlinks(resolved); err == nil {
			resolved = realP
		}
		slash := filepath.ToSlash(filepath.Clean(resolved))
		if runtime.GOOS == "windows" {
			slash = strings.ToLower(slash)
		}
		addHash(slash)
	}
	rows, err := q.qe.Query(`SELECT key, value FROM meta WHERE key LIKE 'read\_history:%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	var toDelete []string
	for rows.Next() {
		var k, v string
		if scanErr := rows.Scan(&k, &v); scanErr != nil {
			continue
		}
		ws := extractReadHistoryWs(v)
		if ws != "" && candidates[ws] {
			toDelete = append(toDelete, k)
		}
	}
	_ = rows.Close()
	for _, k := range toDelete {
		if _, delErr := q.qe.Exec("DELETE FROM meta WHERE key = ?", k); delErr != nil {
			return delErr
		}
	}
	return nil
}

func extractReadHistoryWs(raw string) string {
	var env struct {
		V json.RawMessage `json:"v"`
	}
	if json.Unmarshal([]byte(raw), &env) == nil && len(env.V) > 0 && env.V[0] == '"' {
		var inner string
		if json.Unmarshal(env.V, &inner) == nil {
			var doc struct {
				Ws string `json:"ws"`
			}
			if json.Unmarshal([]byte(inner), &doc) == nil {
				return doc.Ws
			}
		}
	}
	var doc struct {
		Ws string `json:"ws"`
	}
	if json.Unmarshal([]byte(raw), &doc) == nil {
		return doc.Ws
	}
	return ""
}
