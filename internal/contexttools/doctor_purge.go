package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"agy-dart/internal/filters"
	"agy-dart/internal/mcp"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
)

const maxDoctorBytes = 8400

type doctorArgs struct {
	Cwd string `json:"cwd"`
}

type purgeArgs struct {
	Cwd           string `json:"cwd"`
	Scope         string `json:"scope"`
	SessionID     string `json:"sessionId"`
	OlderThanDays *int   `json:"olderThanDays"`
	Vacuum        *bool  `json:"vacuum"`
}

func (d Deps) callDoctor(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[doctorArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}
	snap := d.snapshot()
	_, _ = d.resolveSession(c, cr, false, "", "")

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}

	docSummary, err := db.DoctorSummary()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}
	isHealthy := strings.EqualFold(docSummary.Integrity, "ok")
	statusStr := "HEALTHY"
	if !isHealthy {
		statusStr = "DEGRADED"
	}
	doctorObj := map[string]any{
		"ok":            isHealthy,
		"status":        statusStr,
		"dbPath":        docSummary.DBPath,
		"schemaVersion": docSummary.SchemaVersion,
		"userVersion":   docSummary.UserVersion,
		"integrity":     docSummary.Integrity,
		"health":        docSummary.Health,
	}

	rules, rejected := filters.LoadProject(cr.Logical())
	filtersPath := filepath.Join(string(cr.Logical()), ".agy-dart", "filters.json")
	_, fStatErr := os.Stat(filtersPath)
	projectFilters := map[string]any{
		"path":          filtersPath,
		"exists":        fStatErr == nil,
		"loadedCount":   len(rules),
		"rejectedCount": len(rejected),
		"rejected":      rejected,
	}
	if rejected == nil {
		projectFilters["rejected"] = []filters.Rejection{}
	}

	memDir := snap.MemoryDir
	if memDir == "" {
		memDir = filepath.Join(string(cr.Logical()), ".agy-dart", "memory")
	}
	_, memStatErr := os.Stat(memDir)
	memObj := map[string]any{
		"enabled":     snap.MemoryBank,
		"autoDistill": snap.MemoryAutoDistill,
		"dir":         memDir,
		"exists":      memStatErr == nil,
		"topicCount":  0,
	}
	if memStatErr == nil {
		if bank, bErr := memorybank.New(memDir); bErr == nil {
			if rep, aErr := bank.Audit(); aErr == nil {
				memObj["topicCount"] = len(rep.Topics)
			}
		}
	}

	remoteNotify := map[string]any{
		"enabled":    snap.RemoteNotifyEnabled,
		"channel":    snap.RemoteNotifyChannel,
		"configured": snap.RemoteNotifyEnabled && (snap.RemoteNotifyURL != "" || snap.RemoteNotifyToken != ""),
		"source":     snap.SourceOf("remoteNotifyEnabled").String(),
	}

	features := map[string]any{
		"cliFilterEnabled":             snap.CLIFilter,
		"readDedupEnabled":             snap.ReadDedup,
		"diffReadEnabled":              snap.DiffRead,
		"headingAwareMarkdownChunking": true,
		"secretRedactionEnabled":       snap.SecretRedaction,
		"sensitiveFileGuardMode":       snap.SensitiveFileGuard,
		"readGuardMode":                snap.ReadGuardMode,
		"safetyAuditEnabled":           snap.SafetyAudit,
		"thinkingBurnAlertEnabled":     snap.CacheWatch && snap.ThinkingBurnAlert,
		"memoryBankEnabled":            snap.MemoryBank,
		"remoteNotifyEnabled":          snap.RemoteNotifyEnabled,
	}

	readGuard := map[string]any{
		"mode":                  snap.ReadGuardMode,
		"modeSource":            snap.SourceOf("readGuardMode").String(),
		"noiseMaxReadBytes":     snap.NoiseMaxReadBytes,
		"reviewMaxReadBytes":    snap.ReviewMaxReadBytes,
		"shellDumpMaxBytes":     snap.ShellDumpMaxBytes,
		"exemptPathsCount":      len(snap.ExemptPaths),
		"exemptExtensionsCount": len(snap.ExemptExtensions),
	}

	readDedup := map[string]any{
		"enabled":        snap.ReadDedup,
		"minBytes":       snap.ReadDedupMinBytes,
		"maxSteps":       snap.ReadDedupMaxSteps,
		"maxTurns":       snap.ReadDedupMaxTurns,
		"maxDeltaTokens": snap.ReadDedupMaxDeltaTokens,
	}

	thinkingBurn := map[string]any{
		"enabled":         snap.CacheWatch && snap.ThinkingBurnAlert,
		"flag":            snap.ThinkingBurnAlert,
		"minTokens":       snap.ThinkingBurnMinTokens,
		"minCostSharePct": snap.ThinkingBurnMinCostSharePct,
	}

	safetyStatus := "not_detected"
	safetySeverity := "none"
	safetyMonitor := map[string]any{
		"status":   safetyStatus,
		"severity": safetySeverity,
	}
	if len(snap.SafetyLogPaths) > 0 {
		var absLogs []pathutil.Abs
		for _, p := range snap.SafetyLogPaths {
			if a, aErr := pathutil.Resolve("", p); aErr == nil {
				absLogs = append(absLogs, a)
			}
		}
		if res, sErr := transcript.AuditSafetyLogs(absLogs, transcript.SafetyAuditOptions{}); sErr == nil {
			safetyStatus = res.Status
			if res.RateLimit429Count > 0 || res.FallbackEscalationCount > 0 {
				safetySeverity = "warn"
			}
			safetyMonitor = map[string]any{
				"status":             res.Status,
				"severity":           safetySeverity,
				"parseStatus":        string(res.ParseStatus),
				"precheckCalls":      res.PrecheckCalls,
				"heavyCalls":         res.HeavyCalls,
				"rateLimit429Count":  res.RateLimit429Count,
				"fallbackEscalation": res.FallbackEscalationCount,
			}
		}
	}

	rawOverrides := snap.Overrides()
	overridesOut := make(map[string]any, len(rawOverrides))
	for k, v := range rawOverrides {
		overridesOut[k] = map[string]any{
			"value":  v,
			"source": snap.SourceOf(k).String(),
		}
	}
	configObj := map[string]any{
		"path":      snap.ConfigPath,
		"loaded":    snap.FileExists && snap.ConfigError == "",
		"error":     snap.ConfigError,
		"overrides": overridesOut,
	}

	runtimes := map[string]any{
		"go":       runtime.Version(),
		"platform": runtime.GOOS,
		"arch":     runtime.GOARCH,
		"tools":    sandbox.DetectRuntimes(),
	}

	fields := stablejson.Ordered{
		{Key: "doctor", Value: doctorObj},
		{Key: "features", Value: features},
		{Key: "memoryBank", Value: memObj},
		{Key: "remoteNotify", Value: remoteNotify},
		{Key: "readGuard", Value: readGuard},
		{Key: "readDedup", Value: readDedup},
		{Key: "thinkingBurn", Value: thinkingBurn},
		{Key: "safetyMonitor", Value: safetyMonitor},
		{Key: "config", Value: configObj},
		{Key: "projectFilters", Value: projectFilters},
		{Key: "runtimes", Value: runtimes},
	}

	if raw, mErr := fields.MarshalJSON(); mErr == nil && len(raw) > maxDoctorBytes {
		trimmedRej := append([]filters.Rejection(nil), rejected...)
		for len(trimmedRej) > 0 {
			trimmedRej = trimmedRej[:len(trimmedRej)-1]
			projectFilters["rejected"] = trimmedRej
			projectFilters["rejectedTruncated"] = true
			if r2, _ := fields.MarshalJSON(); len(r2) <= maxDoctorBytes {
				break
			}
		}
		if r2, _ := fields.MarshalJSON(); len(r2) > maxDoctorBytes {
			memObj["dir"] = utf8cap.Truncate(memDir, 64)
		}
	}

	if uiSupported(c) {
		summary := stablejson.Ordered{
			{Key: "ok", Value: isHealthy},
			{Key: "status", Value: statusStr},
			{Key: "dbSizeBytes", Value: docSummary.Health.DBSizeBytes},
			{Key: "readGuardMode", Value: snap.ReadGuardMode},
			{Key: "cliFilterEnabled", Value: snap.CLIFilter},
			{Key: "readDedupEnabled", Value: snap.ReadDedup},
			{Key: "safetyStatus", Value: safetyStatus},
			{Key: "safetySeverity", Value: safetySeverity},
			{Key: "configLoaded", Value: snap.FileExists && snap.ConfigError == ""},
			{Key: "projectFiltersLoaded", Value: len(rules)},
			{Key: "projectFiltersRejected", Value: len(rejected)},
			{Key: "uiRendered", Value: true},
		}
		fullObj := make(map[string]any, len(fields)+1)
		fullObj["kind"] = "ctx_doctor"
		for _, f := range fields {
			fullObj[f.Key] = f.Value
		}
		structured, _ := json.Marshal(fullObj)
		sr := newShedReply(summary)
		sr.structured = structured
		sr.structuredKind = "ctx_doctor"
		return sr
	}

	return newShedReply(fields)
}

func (d Deps) callPurge(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[purgeArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_purge): %v", err)
	}
	scopeStr := strings.TrimSpace(args.Scope)
	if scopeStr == "" {
		scopeStr = "session"
	}
	var scope store.PurgeScope
	switch scopeStr {
	case "session", "conversation":
		scope = store.PurgeSession
	case "worktree":
		scope = store.PurgeWorktree
	case "all":
		scope = store.PurgeAll
	case "stale":
		scope = store.PurgeStale
	default:
		return mcp.Errorf("Tool error (ctx_purge): invalid scope %q", scopeStr)
	}

	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, scope == store.PurgeWorktree)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_purge): %v", err)
	}
	sessionID, _ := d.resolveSession(c, cr, false, args.SessionID, "")

	olderThanDays := 14
	if args.OlderThanDays != nil && *args.OlderThanDays > 0 {
		olderThanDays = *args.OlderThanDays
	}

	vacuum := scope == store.PurgeAll
	if args.Vacuum != nil {
		vacuum = *args.Vacuum
	}

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_purge): %v", err)
	}

	var res store.PurgeResult
	if err := db.Update(ctx, func(tx *store.Tx) error {
		var pErr error
		res, pErr = tx.Purge(store.PurgeSpec{
			Scope:         scope,
			SessionID:     sessionID,
			Worktree:      string(cr.Logical()),
			OlderThanDays: olderThanDays,
		})
		return pErr
	}); err != nil {
		return mcp.Errorf("Tool error (ctx_purge): %v", err)
	}

	vacuumed := false
	checkpointStatus := ""
	if vacuum {
		if mRes, mErr := db.Maintain(ctx, store.Maintenance{
			WALCheckpoint: true,
			Vacuum:        true,
		}); mErr == nil {
			vacuumed = mRes.Vacuumed
			checkpointStatus = mRes.CheckpointStatus
		}
	}

	fields := stablejson.Ordered{
		{Key: "ok", Value: res.OK},
		{Key: "purged", Value: string(res.Purged)},
		{Key: "deletedRows", Value: res.DeletedRows},
		{Key: "vacuumed", Value: vacuumed},
		{Key: "checkpointStatus", Value: checkpointStatus},
	}
	return newShedReply(fields)
}
