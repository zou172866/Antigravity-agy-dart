package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	"agy-dart/internal/coexist"
	"agy-dart/internal/config"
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

const (
	maxDoctorBytes      = 7800
	maxDoctorApplied    = 24
	maxDoctorRejections = 12
	maxDoctorKeyLen     = 64
	maxDoctorValLen     = 64
	maxDoctorReasonLen  = 96
)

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
	cr, confirmed, err := d.resolveCwd(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}
	snap := d.snapshot()
	if confirmed {
		snap = d.snapshotFor(string(cr.Logical()))
	}
	sid, _ := d.resolveSession(c, cr, false, "", "")

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}

	prefs, err := db.Preferences(sid, snap)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_doctor): %v", err)
	}
	snap = prefs.Config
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
		"allOk":             isHealthy,
		"dbSizeBytes":       docSummary.Health.DBSizeBytes,
		"walSizeBytes":      docSummary.Health.WALSizeBytes,
		"freelistPages":     docSummary.Health.FreelistPages,
		"reclaimableBytes":  docSummary.Health.ReclaimableBytes,
		"reclaimablePct":    docSummary.Health.ReclaimablePct,
		"ok":                isHealthy,
		"status":            statusStr,
		"dbPath":            docSummary.DBPath,
		"schemaVersion":     docSummary.SchemaVersion,
		"userVersion":       docSummary.UserVersion,
		"integrity":         docSummary.Integrity,
		"maxDatabaseSizeMB": snap.MaxDatabaseSizeMB,
		"health":            docSummary.Health,
	}

	pDiag := filters.InspectProject(cr.Logical())
	projRej := pDiag.Rejected
	if projRej == nil {
		projRej = []filters.Rejection{}
	}
	projectFilters := map[string]any{
		"path":          pDiag.Path,
		"exists":        pDiag.Exists,
		"error":         pDiag.Error,
		"loadedCount":   pDiag.LoadedCount,
		"rejectedCount": pDiag.RejectedCount,
		"rejected":      projRej,
	}

	gDiag := filters.InspectGlobal(d.env(), "")
	globRej := gDiag.Rejected
	if globRej == nil {
		globRej = []filters.Rejection{}
	}
	sameAsProject := pDiag.Path != "" && gDiag.Path != "" &&
		filters.NormalizeFilterPathKey(pDiag.Path) == filters.NormalizeFilterPathKey(gDiag.Path)
	globalFilters := map[string]any{
		"path":          gDiag.Path,
		"exists":        gDiag.Exists,
		"error":         gDiag.Error,
		"loadedCount":   gDiag.LoadedCount,
		"rejectedCount": gDiag.RejectedCount,
		"rejected":      globRej,
	}
	if sameAsProject {
		globalFilters["sameAsProject"] = true
	}

	memDir := snap.MemoryDir
	bank, memStatErr := memorybank.ForWorkspace(string(cr.Logical()), d.env().Home(), memDir)
	if memStatErr == nil {
		memDir = string(bank.Root())
		_, memStatErr = os.Stat(memDir)
	}
	memObj := map[string]any{
		"enabled":     snap.MemoryBank,
		"autoDistill": snap.MemoryAutoDistill,
		"dir":         memDir,
		"exists":      memStatErr == nil,
		"topicCount":  0,
	}
	if memStatErr == nil {
		if rep, aErr := bank.Audit(); aErr == nil {
			memObj["topicCount"] = len(rep.Topics)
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
	if snap.SensitiveFileGuardInvalidSource != config.SourceDefault {
		features["sensitiveFileGuardWarning"] = snap.SensitiveFileGuardReason()
	}

	readGuard := map[string]any{
		"sourceCutoffBytes":     snap.MaxReadBytes,
		"sourceCutoffSource":    prefs.CutoffSource,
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
	var wsConfigObj map[string]any
	var boundedWSRej []config.WorkspaceRejection
	if snap.WorkspaceConfigPath != "" || snap.WorkspaceFileExists || snap.WorkspaceConfigError != "" || len(snap.WorkspaceRejections) > 0 {
		wsApplied, appliedTruncated := boundWorkspaceApplied(snap.WorkspaceApplied)
		var rejTruncated bool
		boundedWSRej, rejTruncated = boundWorkspaceRejections(snap.WorkspaceRejections)
		wsConfigObj = map[string]any{
			"path":          snap.WorkspaceConfigPath,
			"exists":        snap.WorkspaceFileExists,
			"loaded":        snap.WorkspaceFileExists && snap.WorkspaceConfigError == "",
			"error":         truncateDoctorStr(snap.WorkspaceConfigError, 200),
			"applied":       wsApplied,
			"rejected":      boundedWSRej,
			"rejectedTotal": len(snap.WorkspaceRejections),
		}
		if appliedTruncated {
			wsConfigObj["appliedTotal"] = len(snap.WorkspaceApplied)
			wsConfigObj["appliedTruncated"] = true
		}
		if rejTruncated {
			wsConfigObj["rejectedTruncated"] = true
		}
		configObj["workspace"] = wsConfigObj
	}

	runtimes := map[string]any{
		"go":       runtime.Version(),
		"platform": runtime.GOOS,
		"arch":     runtime.GOARCH,
		"tools":    sandbox.DetectRuntimes(),
	}

	coexistWarnings := coexist.ScanDirs(coexist.DiscoverPluginDirs(discoverOptionsFromDeps(d, string(cr.Logical())))...)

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
		{Key: "globalFilters", Value: globalFilters},
		{Key: "runtimes", Value: runtimes},
	}
	coexistIdx := -1
	if len(coexistWarnings) > 0 {
		coexistIdx = len(fields)
		fields = append(fields, stablejson.Field{Key: "coexistenceWarnings", Value: coexistWarnings})
	}

	doctorTooLarge := func() bool {
		raw, mErr := fields.MarshalJSON()
		return mErr == nil && utf8cap.EscapedLen(string(raw)) > maxDoctorBytes
	}

	if doctorTooLarge() {
		trimmedProj := append([]filters.Rejection(nil), projRej...)
		trimmedGlob := append([]filters.Rejection(nil), globRej...)
		for (len(trimmedProj) > 0 || len(trimmedGlob) > 0) && doctorTooLarge() {
			if len(trimmedGlob) >= len(trimmedProj) && len(trimmedGlob) > 0 {
				trimmedGlob = trimmedGlob[:len(trimmedGlob)-1]
				globalFilters["rejected"] = trimmedGlob
				globalFilters["rejectedTruncated"] = true
			} else if len(trimmedProj) > 0 {
				trimmedProj = trimmedProj[:len(trimmedProj)-1]
				projectFilters["rejected"] = trimmedProj
				projectFilters["rejectedTruncated"] = true
			}
		}
		if doctorTooLarge() && wsConfigObj != nil {
			trimmedWSRej := append([]config.WorkspaceRejection(nil), boundedWSRej...)
			for len(trimmedWSRej) > 0 {
				trimmedWSRej = trimmedWSRej[:len(trimmedWSRej)-1]
				wsConfigObj["rejected"] = trimmedWSRej
				wsConfigObj["rejectedTruncated"] = true
				if !doctorTooLarge() {
					break
				}
			}
		}
		if doctorTooLarge() && coexistIdx >= 0 {
			trimmedCW := append([]coexist.Warning(nil), coexistWarnings...)
			for i := range trimmedCW {
				trimmedCW[i].Reason = truncateDoctorStr(trimmedCW[i].Reason, 96)
				trimmedCW[i].Recommendation = truncateDoctorStr(trimmedCW[i].Recommendation, 96)
				trimmedCW[i].Path = truncateDoctorStr(trimmedCW[i].Path, 96)
			}
			fields[coexistIdx].Value = trimmedCW
			for len(trimmedCW) > 0 && doctorTooLarge() {
				trimmedCW = trimmedCW[:len(trimmedCW)-1]
				fields[coexistIdx].Value = trimmedCW
			}
		}
		if doctorTooLarge() {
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
			{Key: "projectFiltersLoaded", Value: pDiag.LoadedCount},
			{Key: "projectFiltersRejected", Value: pDiag.RejectedCount},
			{Key: "globalFiltersLoaded", Value: gDiag.LoadedCount},
			{Key: "globalFiltersRejected", Value: gDiag.RejectedCount},
			{Key: "uiRendered", Value: true},
		}
		if len(coexistWarnings) > 0 {
			summary = append(summary, stablejson.Field{Key: "coexistenceWarningsCount", Value: len(coexistWarnings)})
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

func discoverOptionsFromDeps(d Deps, wsDir string) coexist.DiscoverOptions {
	env := d.env()
	cfgDir := ""
	if v, ok := env.Lookup("ANTIGRAVITY_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
		cfgDir = strings.TrimSpace(v)
	} else if v, ok := env.Lookup("GEMINI_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
		cfgDir = strings.TrimSpace(v)
	}
	execPath, _ := os.Executable()
	return coexist.DiscoverOptions{
		HomeDir:      strings.TrimSpace(env.Home()),
		ConfigDir:    cfgDir,
		WorkspaceDir: strings.TrimSpace(wsDir),
		ExecPath:     execPath,
	}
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

	cr, confirmed, err := d.resolveCwd(ctx, c, args.Cwd, scope == store.PurgeWorktree)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_purge): %v", err)
	}
	snap := d.snapshot()
	if confirmed {
		snap = d.snapshotFor(string(cr.Logical()))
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
	maintainErr := ""
	var prunedDeleted, evictedSources int64
	maxDBBytes := int64(snap.MaxDatabaseSizeMB) * 1024 * 1024
	if vacuum || scope == store.PurgeStale || maxDBBytes > 0 {
		if mRes, mErr := db.Maintain(ctx, store.Maintenance{
			WALCheckpoint: vacuum,
			Vacuum:        vacuum,
			PruneDeleted:  vacuum || scope == store.PurgeStale,
			MaxDBBytes:    maxDBBytes,
		}); mErr == nil {
			vacuumed = mRes.Vacuumed
			checkpointStatus = mRes.CheckpointStatus
			prunedDeleted = mRes.PrunedDeleted
			evictedSources = mRes.EvictedSources
		} else {
			maintainErr = mErr.Error()
		}
	}

	okVal := res.OK && maintainErr == ""
	fields := stablejson.Ordered{
		{Key: "ok", Value: okVal},
		{Key: "purged", Value: string(res.Purged)},
		{Key: "deletedRows", Value: res.DeletedRows},
		{Key: "vacuumed", Value: vacuumed},
		{Key: "checkpointStatus", Value: checkpointStatus},
	}
	if maintainErr != "" {
		fields = append(fields, stablejson.Field{Key: "maintainError", Value: maintainErr})
	}
	if prunedDeleted > 0 {
		fields = append(fields, stablejson.Field{Key: "prunedDeleted", Value: prunedDeleted})
	}
	if evictedSources > 0 {
		fields = append(fields, stablejson.Field{Key: "evictedSources", Value: evictedSources})
	}
	reply := newShedReply(fields)
	if !okVal {
		reply.isError = true
	}
	return reply
}

func truncateDoctorStr(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return utf8cap.Truncate(s, maxLen)
	}
	return utf8cap.Truncate(s, maxLen-3) + "..."
}

func boundDoctorValue(v any) any {
	if v == nil {
		return nil
	}
	switch tv := v.(type) {
	case bool, float64, int, int64:
		return tv
	case string:
		return truncateDoctorStr(tv, maxDoctorValLen)
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			return "[unserializable]"
		}
		if len(b) <= maxDoctorValLen {
			return tv
		}
		return truncateDoctorStr(string(b), maxDoctorValLen)
	}
}

func boundWorkspaceApplied(applied []string) ([]string, bool) {
	out := make([]string, min(len(applied), maxDoctorApplied))
	for i := range out {
		out[i] = truncateDoctorStr(applied[i], maxDoctorKeyLen)
	}
	return out, len(applied) > len(out)
}

func workspaceRejectionTier(r config.WorkspaceRejection) int {
	switch r.Key {
	case "secretRedaction", "sensitiveFileGuard", "allowPrivateUrls", "readGuardMode", "idleWakeupGuard":
		return 0
	}
	if strings.Contains(r.Reason, "privileged or non-tightenable") {
		return 1
	}
	if r.Reason == "unknown or unsupported key in workspace config" {
		return 3
	}
	return 2
}

func boundWorkspaceRejections(rejections []config.WorkspaceRejection) ([]config.WorkspaceRejection, bool) {
	if len(rejections) == 0 {
		return []config.WorkspaceRejection{}, false
	}
	// 4-tier priority order (preserving alphabetical order within each tier):
	// Tier 0: protective security flags
	// Tier 1: privileged / cross-repo keys
	// Tier 2: numeric cap / other policy tightening rejections
	// Tier 3: unknown or unsupported keys
	var tiers [4][]config.WorkspaceRejection
	for _, r := range rejections {
		t := workspaceRejectionTier(r)
		tiers[t] = append(tiers[t], r)
	}
	out := make([]config.WorkspaceRejection, 0, min(len(rejections), maxDoctorRejections))
	for _, tier := range tiers {
		slices.SortStableFunc(tier, func(a, b config.WorkspaceRejection) int {
			return strings.Compare(a.Key, b.Key)
		})
		for _, r := range tier {
			if len(out) == maxDoctorRejections {
				return out, true
			}
			out = append(out, config.WorkspaceRejection{
				Key:    truncateDoctorStr(r.Key, maxDoctorKeyLen),
				Value:  boundDoctorValue(r.Value),
				Reason: truncateDoctorStr(r.Reason, maxDoctorReasonLen),
			})
		}
	}
	return out, false
}
