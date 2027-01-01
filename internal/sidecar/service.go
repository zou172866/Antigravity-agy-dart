package sidecar

import (
	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
	"agy-dart/internal/workspace"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	MaxSearchQueries       = 20
	MaxSearchQueryChars    = 256
	MaxIslandStreamClients = 16
)

type ServiceDeps struct {
	DB         *store.DB
	Watchdog   *watchdog.Monitor
	Host       hostapi.Conversations
	Update     *update.Coordinator
	Quota      *quota.Fetcher
	Config     *config.Provider
	Env        config.Env
	Popout     *PopoutManager
	OnRestart  func()
	StreamPing time.Duration
	StreamPoll time.Duration
	StartedTs  int64
}

type Service struct {
	deps      ServiceDeps
	stream    *IslandStreamHub
	follow    islandFollow
	taskLogs  taskLogMonitor
	startedTs int64
}

func NewService(deps ServiceDeps) *Service {
	if deps.Env == nil {
		deps.Env = config.OSEnv()
	}
	if deps.StreamPing <= 0 {
		deps.StreamPing = 15 * time.Second
	}
	if deps.StreamPoll <= 0 {
		deps.StreamPoll = 1 * time.Second
	}
	startedTs := deps.StartedTs
	if startedTs <= 0 {
		startedTs = time.Now().UnixMilli()
	}
	s := &Service{
		deps:      deps,
		follow:    islandFollow{dir: islandAnnotationsDir(deps), views: hostapi.NewBurstTracker(0)},
		startedTs: startedTs,
	}
	if deps.DB != nil {
		_ = store.SetMeta(deps.DB.Q, store.KeyAppStartTs(), s.startedTs)
	}
	if deps.Popout != nil {
		deps.Popout.AttachRuntime(deps.DB, deps.Config)
	}
	s.stream = NewIslandStreamHub(MaxIslandStreamClients)
	return s
}

func (s *Service) Routes() []Route {
	return []Route{
		s.jsonRoute("/_sidecar/send-message", KindHostRPC, s.handleHostSendMessage),
		s.jsonRoute("/_sidecar/new-conversation", KindHostRPC, s.handleHostNewConversation),
		s.jsonRoute("/_sidecar/get-conversation-metadata", KindHostRPC, s.handleHostGetMetadata),

		{Path: "/api/island-stream", Kind: KindStream, Handle: s.handleIslandStream},

		s.jsonRoute("/api/stats", KindRead, s.handleStats),
		s.jsonRoute("/api/cli-stats", KindRead, s.handleCLIStats),
		s.jsonRoute("/api/doctor", KindRead, s.handleDoctor),
		s.jsonRoute("/api/resume", KindRead, s.handleResume),
		s.jsonRoute("/api/source-chunks", KindRead, s.handleSourceChunks),
		s.jsonRoute("/api/cache-diag", KindRead, s.handleCacheDiag),
		s.jsonRoute("/api/kv", KindRead, s.handleCacheDiag),
		s.jsonRoute("/api/handoff", KindRead, s.handleHandoff),
		s.jsonRoute("/api/watchdog", KindRead, s.handleWatchdog),
		s.jsonRoute("/api/safety-audit", KindRead, s.handleSafetyAudit),
		s.jsonRoute("/api/island-state", KindRead, s.handleIslandState),

		s.jsonRoute("/api/search", KindMutate, s.handleSearch),
		s.jsonRoute("/api/version", KindMutate, s.handleVersion),
		s.jsonRoute("/api/quota", KindMutate, s.handleQuota),
		s.jsonRoute("/api/memory-migrate", KindMutate, s.handleMemoryMigrate),
		s.jsonRoute("/api/cutoff", KindMutate, s.handleCutoff),
		s.jsonRoute("/api/exemptions", KindMutate, s.handleExemptions),
		s.jsonRoute("/api/toggle-active", KindMutate, s.handleToggleActive),
		s.jsonRoute("/api/paused", KindMutate, s.handleToggleActive),
		s.jsonRoute("/api/purge", KindMutate, s.handlePurge),
		s.jsonRoute("/api/maintenance", KindMutate, s.handleMaintenance),
		s.jsonRoute("/api/cli-filter", KindMutate, s.handleCLIFilter),
		s.jsonRoute("/api/read-dedup", KindMutate, s.handleReadDedup),
		s.jsonRoute("/api/watchdog/action", KindMutate, s.handleWatchdogAction),
		s.jsonRoute("/api/remote-notify", KindMutate, s.handleRemoteNotify),
		s.jsonRoute("/api/star-prompt", KindMutate, s.handleStarPrompt),
		s.jsonRoute("/api/popout", KindMutate, s.handlePopout),
		s.jsonRoute("/api/auto-update", KindMutate, s.handleAutoUpdate),
		s.jsonRoute("/api/update", KindMutate, s.handleUpdate),
	}
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

func badRequest(msg string) error { return &apiError{status: http.StatusBadRequest, message: msg} }

func (s *Service) jsonRoute(
	path string,
	kind Kind,
	fn func(ctx context.Context, r *http.Request, data map[string]any) (any, error),
) Route {
	return Route{
		Path: path,
		Kind: kind,
		Handle: func(ctx context.Context, w http.ResponseWriter, r *http.Request, f Front) {
			data, status, err := decodeRequestData(r, f.Mode)
			if err != nil {
				hdrs := map[string]string(nil)
				if status == http.StatusRequestEntityTooLarge {
					hdrs = map[string]string{"Connection": "close"}
				}
				WriteJSON(w, status, ApiPlainError{Error: err.Error()}, hdrs)
				return
			}
			res, err := fn(ctx, r, data)
			if err != nil {
				var ae *apiError
				if errors.As(err, &ae) {
					WriteJSON(w, ae.status, ApiBadRequestError{OK: false, Error: ae.message})
					return
				}
				WriteJSON(w, http.StatusInternalServerError, ApiPlainError{Error: err.Error()})
				return
			}
			WriteJSON(w, http.StatusOK, res)
		},
	}
}

func decodeRequestData(r *http.Request, mode Mode) (map[string]any, int, error) {
	data := make(map[string]any)
	for k, vals := range r.URL.Query() {
		if mode == ModeSidecarApp && strings.EqualFold(k, "token") {
			continue
		}
		if len(vals) > 0 {
			data[k] = vals[0]
		}
	}
	if r.Method == http.MethodPost {
		bodyMap, status, err := ReadBoundedJSONBody(r, MaxRequestBodyBytes)
		if err != nil {
			return nil, status, err
		}
		for k, v := range bodyMap {
			data[k] = v
		}
	}
	return data, 0, nil
}

func validateStringFields(data map[string]any, fields ...string) error {
	for _, f := range fields {
		v, ok := data[f]
		if !ok || v == nil {
			continue
		}
		if _, isStr := v.(string); !isStr {
			return badRequest(fmt.Sprintf("Field '%s' must be a string", f))
		}
	}
	return nil
}

func strField(data map[string]any, key string) string {
	v, _ := data[key].(string)
	return strings.TrimSpace(v)
}

func parseOptionalInt64(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func boolField(data map[string]any, key string) (bool, bool, error) {
	v, ok := data[key]
	if !ok || v == nil {
		return false, false, nil
	}
	switch b := v.(type) {
	case bool:
		return b, true, nil
	case string:
		low := strings.ToLower(strings.TrimSpace(b))
		if low == "true" || low == "1" {
			return true, true, nil
		}
		if low == "false" || low == "0" {
			return false, true, nil
		}
	}
	return false, false, badRequest(fmt.Sprintf("Field '%s' must be a boolean", key))
}

func strictBoolField(data map[string]any, key string) (bool, bool, error) {
	v, ok := data[key]
	if !ok {
		return false, false, nil
	}
	b, isBool := v.(bool)
	if !isBool {
		return false, false, badRequest(fmt.Sprintf("Field '%s' must be a boolean", key))
	}
	return b, true, nil
}

func parseAutoFollowFlag(raw any) bool {
	if raw == nil {
		return true
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		if s == "" {
			return true
		}
		return s != "0" && s != "false" && s != "no"
	default:
		return true
	}
}

func (s *Service) handleHostSendMessage(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if s.deps.Host == nil {
		return nil, errors.New("hostapi unavailable")
	}
	convID := strField(data, "conversationId")
	msg, _ := data["message"].(string)
	if convID == "" || msg == "" {
		return nil, badRequest("conversationId and message are required")
	}
	err := s.deps.Host.Send(ctx, identity.ConvID(convID), msg, hostapi.SendOptions{
		Title:     strField(data, "title"),
		ProjectID: strField(data, "projectId"),
	})
	if err != nil {
		return nil, err
	}
	return OkResponse{OK: true}, nil
}

func (s *Service) handleHostNewConversation(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if s.deps.Host == nil {
		return nil, errors.New("hostapi unavailable")
	}
	msg, _ := data["message"].(string)
	model := strField(data, "model")
	if model == "" {
		model = "flash"
	}
	cid, err := s.deps.Host.Start(ctx, msg, hostapi.StartOptions{
		Model:     model,
		ProjectID: strField(data, "projectId"),
	})
	if err != nil {
		return nil, err
	}
	return HostNewConversationResponse{OK: true, ConversationID: string(cid)}, nil
}

func (s *Service) handleHostGetMetadata(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if s.deps.Host == nil {
		return nil, errors.New("hostapi unavailable")
	}
	convID := strField(data, "conversationId")
	if convID == "" {
		return nil, badRequest("conversationId is required")
	}
	meta, err := s.deps.Host.Metadata(ctx, identity.ConvID(convID))
	if err != nil {
		return nil, err
	}
	return hostConversationMetaFromDomain(meta), nil
}

func (s *Service) handleDoctor(_ context.Context, _ *http.Request, _ map[string]any) (any, error) {
	var doc store.DoctorInfo
	if s.deps.DB != nil {
		if d, err := s.deps.DB.DoctorSummary(); err == nil {
			doc = d
		}
	}
	var cfgSnap config.Snapshot
	if s.deps.Config != nil {
		cfgSnap = s.deps.Config.Current()
	}
	return DoctorResponse{
		OK:        true,
		Version:   buildinfo.Version,
		Doctor:    doc,
		Config:    cfgSnap.Overrides(),
		ConfigErr: cfgSnap.ConfigError,
	}, nil
}

func (s *Service) handleResume(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "cwd"); err != nil {
		return nil, err
	}
	scope, sess, err := resolveSessionScope(data)
	if err != nil {
		return nil, err
	}
	if s.deps.DB == nil {
		return ResumeResponse{
			OK:            true,
			SessionID:     string(sess),
			RecentSources: []store.SourceSummary{},
			RecentEvents:  []store.EventRow{},
		}, nil
	}
	var cpPtr *store.SessionCheckpoint
	if scope == "conversation" {
		cp, err := s.deps.DB.Q.Checkpoint(sess)
		if err != nil {
			return nil, err
		}
		cp = store.RedactSessionCheckpoint(cp)
		cp.ModifiedFiles = nonNilSlice(cp.ModifiedFiles)
		cpPtr = &cp
	}
	var since int64
	if scope == "app" {
		since = s.startedTs
	}
	sources, err := s.deps.DB.Q.RecentSourcesSince(sess, 10, since)
	if err != nil {
		return nil, err
	}
	events, err := s.deps.DB.Q.RecentEventsSince(sess, 15, since)
	if err != nil {
		return nil, err
	}
	return ResumeResponse{
		OK:                true,
		SessionID:         string(sess),
		SessionCheckpoint: cpPtr,
		RecentSources:     nonNilSlice(sources),
		RecentEvents:      nonNilSlice(events),
	}, nil
}

func (s *Service) handleSourceChunks(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "sourceId", "conversationId", "sessionId", "scope"); err != nil {
		return nil, err
	}
	sourceID := strField(data, "sourceId")
	if sourceID == "" {
		return nil, badRequest("sourceId is required")
	}
	if s.deps.DB == nil {
		return SourceChunksResponse{OK: true, SourceID: sourceID, Chunks: []store.Chunk{}}, nil
	}
	scope, sess, err := resolveSessionScope(data)
	if err != nil {
		return nil, err
	}
	storeScope := "session"
	if scope == "lifetime" || scope == "app" {
		storeScope = "all"
	}
	var ord int64
	if raw, ok := data["ord"]; ok {
		n, valid := parseOptionalInt64(raw)
		if !valid || n < 0 || n > math.MaxInt32 {
			return nil, badRequest("Invalid source ordinal")
		}
		ord = n
	}
	res, err := s.deps.DB.Q.ChunkWindow(store.ChunkWindowQuery{
		Ord:              int(ord),
		SourceID:         sourceID,
		SessionID:        sess,
		Scope:            storeScope,
		IncludeAnonymous: sess == "default",
		Around:           3,
	})
	if err != nil {
		return nil, err
	}
	out := SourceChunksResponse{OK: true, SourceID: sourceID, Chunks: []store.Chunk{}}
	if res != nil {
		out.ChunkCount = res.ChunkCount
		out.HasNext = res.HasNext
		out.EndOrd = res.EndOrd
		if res.Chunks != nil {
			out.Chunks = res.Chunks
		}
	}
	return out, nil
}

func (s *Service) handleCacheDiag(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	scope, sess, err := resolveSessionScope(data)
	if err != nil {
		return nil, err
	}
	nowMs := time.Now().UnixMilli()
	var cfgTTL, cfgWin, cfgWarn, cfgCrit int
	if s.deps.Config != nil {
		snap := s.deps.Config.Current()
		cfgTTL = positiveFloatPtrInt(snap.CacheTTLSec)
		cfgWin = positiveFloatPtrInt(snap.WindowTokens)
		cfgWarn = positiveFloatPtrInt(snap.WarnTokens)
		cfgCrit = positiveFloatPtrInt(snap.CriticalTokens)
	}
	initTTL := 300
	if cfgTTL > 0 {
		initTTL = cfgTTL
	}
	initWin := 200000
	if cfgWin > 0 {
		initWin = cfgWin
	}
	resp := CacheDiagResponse{
		OK:              true,
		SessionID:       string(sess),
		CacheTTLSec:     initTTL,
		EstimatedTTLSec: initTTL,
		Watermark:       "ok",
		ModelProfile: CacheDiagModelProfile{
			WindowTokens: initWin,
		},
	}
	if scope != "conversation" || isReservedIslandConvID(string(sess)) || !isSafeConvIDValue(string(sess)) {
		return resp, nil
	}
	var leaseModel string
	var leaseCtx int
	var hasLease bool
	var l lease.Lease
	if s.deps.DB != nil {
		if loadedLease, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyWatchdogLease(identity.ConvID(sess))); err == nil && ok {
			l = loadedLease
			hasLease = true
			leaseModel = strings.TrimSpace(l.Model)
			leaseCtx = l.ContextTokens
		}
	}
	var home, geminiDir string
	if s.deps.Env != nil {
		home = s.deps.Env.Home()
		geminiDir, _ = s.deps.Env.Lookup("ANTIGRAVITY_GEMINI_DIR")
	}
	applyLeaseFallback := func() {
		if leaseModel != "" {
			pol := transcript.ResolveContextPolicy(transcript.ContextPolicyInput{
				Model:                leaseModel,
				ContextTokens:        leaseCtx,
				ConfigWindowTokens:   cfgWin,
				ConfigWarnTokens:     cfgWarn,
				ConfigCriticalTokens: cfgCrit,
				AtMs:                 nowMs,
			})
			resp.ModelProfile.WindowTokens = pol.WindowTokens
			if leaseCtx > 0 {
				resp.Watermark = pol.Watermark
			}
			effTTL := s.resolveEffectiveTTLSec(pol.Profile, cfgTTL, hasLease, l, nowMs, false)
			resp.CacheTTLSec = effTTL
			resp.EstimatedTTLSec = effTTL
		}
		resp.IdleSec = computeCacheDiagIdleSec(hasLease, l, resp.CacheTTLSec, 0, nowMs)
	}
	txPath, sibCompact, err := transcript.LocateTranscriptForCacheDiagWithEnv(identity.ConvID(sess), home, geminiDir)
	if err != nil {
		applyLeaseFallback()
		return resp, nil
	}
	loaded, err := transcript.LoadTranscriptStepsForCacheDiag(txPath, sibCompact)
	if err != nil {
		applyLeaseFallback()
		return resp, nil
	}
	wsCwd := ""
	if s.deps.DB != nil {
		wsCwd = workspace.InferWorkspaceFromStore(s.deps.DB.Q, string(sess), nil, home)
	}
	diag, cs := loaded.AnalyzeCacheDiag(transcript.AnalyzeOptions{ConversationID: string(sess)}, wsCwd)
	resp.TranscriptFound = true
	resp.TurnsWithUsage = diag.TurnsWithUsage
	if diag.TurnsWithUsage > 0 {
		winOverride := cfgWin
		if winOverride <= 0 && diag.ModelProfile.WindowTokens > 0 {
			winOverride = diag.ModelProfile.WindowTokens
		}
		pol := transcript.ResolveContextPolicy(transcript.ContextPolicyInput{
			Model:                diag.CurrentModel,
			ContextTokens:        diag.CurrentContextTokens,
			ConfigWindowTokens:   winOverride,
			ConfigWarnTokens:     cfgWarn,
			ConfigCriticalTokens: cfgCrit,
			MaxOutputTokens:      diag.ModelProfile.ReservedOutputTokens,
			AtMs:                 nowMs,
		})
		resp.ModelProfile.WindowTokens = pol.WindowTokens
		resp.Watermark = pol.Watermark
		effTTL := s.resolveEffectiveTTLSec(pol.Profile, cfgTTL, hasLease, l, nowMs, false)
		resp.CacheTTLSec = effTTL
		resp.EstimatedTTLSec = effTTL
	}
	resp.IdleSec = computeCacheDiagIdleSec(hasLease, l, resp.CacheTTLSec, diag.LastPlannerAtMs, nowMs)
	if diag.ReportedInputTokens > 0 {
		hitPct := math.Round(diag.WeightedHitRate*1000) / 10
		resp.CacheHitRatePct = &hitPct
	}
	if diag.ContextOwnedCacheTurns > 0 {
		busts := diag.CacheBusts
		waste := diag.RePrefillWasteTokens
		resp.BustCount = &busts
		resp.RePrefillWasteTokens = &waste
		resp.LatestBustReason = diag.LatestBustCause
		if len(diag.RecentTurns) > 0 {
			turns := make([]CacheDiagTurnDTO, len(diag.RecentTurns))
			for i, t := range diag.RecentTurns {
				turns[i] = CacheDiagTurnDTO{
					CacheHitPct: t.CacheHitPct,
					Busted:      t.Busted,
				}
			}
			resp.RecentTurns = turns
		}
	}
	if comp := buildCompositionBreakdown(diag.ContextComposition); len(comp) > 0 {
		resp.CompositionBreakdown = comp
	}
	resp.CheckStatus = &cs
	resp.TranscriptSampling = &TranscriptSamplingDTO{
		Mode:          loaded.Sampling.Mode,
		IsTailSampled: loaded.Sampling.IsTailSampled,
		SourceBytes:   loaded.Sampling.SourceBytes,
		RetainedSteps: loaded.Sampling.RetainedSteps,
		DroppedSteps:  loaded.Sampling.DroppedSteps,
	}
	return resp, nil
}

func computeCacheDiagIdleSec(hasLease bool, l lease.Lease, effTTL int, lastPlannerAtMs, nowMs int64) *int {
	if hasLease {
		if l.Phase != lease.Idle {
			zero := 0
			return &zero
		}
		timing := keepalive.ComputeTiming(l, effTTL, nowMs)
		if timing.Valid {
			v := max(0, timing.IdleSec)
			return &v
		}
	}
	if lastPlannerAtMs > 0 && nowMs >= lastPlannerAtMs {
		v := int((nowMs - lastPlannerAtMs) / 1000)
		return &v
	}
	return nil
}

func buildCompositionBreakdown(c transcript.ContextComposition) map[string]int {
	out := make(map[string]int, 6)
	if c.Thinking > 0 {
		out["thinking"] = c.Thinking
	}
	if c.FileReads > 0 {
		out["file_reads"] = c.FileReads
	}
	if c.ToolResults > 0 {
		out["tool_results"] = c.ToolResults
	}
	if c.AssistantText > 0 {
		out["assistant"] = c.AssistantText
	}
	if c.UserPrompts > 0 {
		out["user"] = c.UserPrompts
	}
	if c.ToolCalls > 0 {
		out["tool_calls"] = c.ToolCalls
	}
	return out
}

func (s *Service) handleHandoff(ctx context.Context, r *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "cwd", "mode"); err != nil {
		return nil, err
	}
	convConfirmed, hasConvConfirmed, err := boolField(data, "conversationConfirmed")
	if err != nil {
		return nil, err
	}
	rawConfirmed, hasConfirmed, err := boolField(data, "confirmed")
	if err != nil {
		return nil, err
	}
	includeHandoffPrompt, _, err := boolField(data, "includeHandoffPrompt")
	if err != nil {
		return nil, err
	}
	if _, _, err := boolField(data, "fromSidecarHost"); err != nil {
		return nil, err
	}
	if _, _, err := boolField(data, "includeSafety"); err != nil {
		return nil, err
	}
	if rawForCopy, ok := data["forCopy"]; ok {
		if _, isBool := rawForCopy.(bool); !isBool {
			return nil, badRequest("forCopy must be a boolean")
		}
	}

	mode := strField(data, "mode")
	if mode == "agent" && r.Method != http.MethodPost {
		return nil, badRequest("mode=agent requires POST")
	}
	scope, sess, err := resolveSessionScope(data)
	if err != nil {
		return nil, err
	}
	responseConvID := ""
	if scope == "conversation" && !isReservedIslandConvID(string(sess)) && isSafeConvIDValue(string(sess)) {
		responseConvID = string(sess)
	}
	confirmed := scope != "conversation" || responseConvID != ""
	if hasConvConfirmed {
		confirmed = convConfirmed
	} else if hasConfirmed {
		confirmed = rawConfirmed
	}
	confirmedConv := confirmed && scope == "conversation" && responseConvID != ""
	briefConfirmed := confirmed
	if scope == "conversation" {
		briefConfirmed = confirmedConv
	}

	rawCwd := strField(data, "cwd")
	aggregate := scope != "conversation"
	skipWorkspaceInference := aggregate || (!confirmedConv && mode == "agent")
	var sinceTs *int64
	if scope == "app" {
		if v, ok := parseOptionalInt64(data["sinceTs"]); ok {
			sinceTs = &v
		}
	}

	var q store.Q
	var effectiveCwd string
	var home string
	if s.deps.Env != nil {
		home = s.deps.Env.Home()
	}
	if s.deps.DB != nil {
		q = s.deps.DB.Q
		if !skipWorkspaceInference {
			if rawCwd != "" {
				known := workspace.CollectKnownWorktrees(q, string(sess), sinceTs, home)
				effectiveCwd = workspace.ResolveAllowedHandoffCwd(rawCwd, known, home)
			} else {
				effectiveCwd = workspace.InferWorkspaceFromStore(q, string(sess), sinceTs, home)
			}
		}
	}

	var txPath pathutil.Abs
	if confirmedConv {
		var geminiDir string
		if s.deps.Env != nil {
			geminiDir, _ = s.deps.Env.Lookup("ANTIGRAVITY_GEMINI_DIR")
		}
		if p, _, err := transcript.LocateTranscriptForCacheDiagWithEnv(identity.ConvID(responseConvID), home, geminiDir); err == nil {
			txPath = p
		}
	}

	briefQ := q
	briefSess := sess
	if scope == "conversation" && !confirmedConv {
		briefQ = store.Q{}
		briefSess = ""
	} else if scope == "lifetime" {
		// Lifetime overview must not attribute the newest session's checkpoint to the entire app.
		// Scope "app" stays isolated by WHERE session_id = 'app' and preserves explicit app rows.
		briefQ = store.Q{}
	}
	brief := handoff.BuildBrief(ctx, briefQ, handoff.BriefOptions{
		SessionID:             briefSess,
		Workspace:             effectiveCwd,
		TranscriptPath:        txPath,
		ConversationConfirmed: &briefConfirmed,
	})
	brief.WorkspaceUnverified = brief.WorkspaceUnverified ||
		!confirmedConv ||
		!s.matchesSessionWorkspace(responseConvID, brief.Workspace)
	resp := HandoffResponse{
		OK:             true,
		Scope:          scope,
		ConversationID: responseConvID,
		SessionID:      string(sess),
		Mode:           mode,
		Markdown:       brief.Markdown,
		Summary:        brief.Summary,
		Bytes:          len(brief.Markdown),
		Truncated:      brief.Truncated,
		CompactCommand: buildCompactCommandLocalized(brief, briefConfirmed),
		Brief:          handoffBriefFromDomain(brief),
	}
	if mode == "agent" {
		sampledAt := time.Now().UTC().Format(time.RFC3339)
		secretRedaction := true
		if s.deps.Config != nil {
			secretRedaction = s.deps.Config.CurrentForWorkspace(effectiveCwd).SecretRedaction
		}
		anchors := buildHandoffAnchors(brief, confirmedConv, responseConvID, sess, sampledAt)
		resp.ConfirmedConversation = &confirmedConv
		resp.SecretRedactionEnabled = &secretRedaction
		resp.Anchors = anchors
		resp.SampledAt = sampledAt
		if includeHandoffPrompt && r.Method == http.MethodPost {
			if confirmedConv && anchors.Confirmed {
				greeting := handoff.NormalizeGreetingPref(handoff.GreetingPref{Raw: s.currentUIAppearance().HandoffGreeting})
				resp.HandoffPrompt = &LocalizedTextDTO{
					Zh: handoff.FormatSemanticPrompt(handoff.PromptInput{
						ConfirmedConversation:  true,
						SecretRedactionEnabled: &secretRedaction,
						Lang:                   "zh",
						Greeting:               greeting,
						Anchors:                anchors,
					}),
					En: handoff.FormatSemanticPrompt(handoff.PromptInput{
						ConfirmedConversation:  true,
						SecretRedactionEnabled: &secretRedaction,
						Lang:                   "en",
						Greeting:               greeting,
						Anchors:                anchors,
					}),
				}
			} else {
				resp.HandoffPrompt = &LocalizedTextDTO{Zh: "", En: ""}
			}
		}
	}
	return resp, nil
}

// matchesSessionWorkspace reports whether convID has a verified session_workspace
// binding in SQLite whose canonical root matches briefWorkspace and is not inside
// an installed plugin directory.
func (s *Service) matchesSessionWorkspace(convID, briefWorkspace string) bool {
	safeID := identity.SanitizeConvID(convID)
	ws := strings.TrimSpace(briefWorkspace)
	if safeID == "" || ws == "" || s.deps.DB == nil {
		return false
	}
	sw, bound, err := store.GetMeta(s.deps.DB.Q, store.KeySessionWorkspace(safeID))
	if err != nil || !bound {
		return false
	}
	boundDir := strings.TrimSpace(sw.Dir())
	if !filepath.IsAbs(boundDir) || !filepath.IsAbs(ws) {
		return false
	}
	binding, err := pathutil.ConfirmRoot(boundDir)
	if err != nil || pathutil.InsideInstalledPlugin(binding.Real()) {
		return false
	}
	briefRoot, err := pathutil.ConfirmRoot(ws)
	if err != nil || pathutil.InsideInstalledPlugin(briefRoot.Real()) {
		return false
	}
	return pathutil.Key(binding.Real()) == pathutil.Key(briefRoot.Real())
}

func (s *Service) handleWatchdog(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	if s.deps.Watchdog == nil {
		return WatchdogResponse{OK: true, Enabled: false, Sessions: []watchdog.SessionStatus{}}, nil
	}
	snap := s.deps.Watchdog.Snapshot()
	sessions := make([]watchdog.SessionStatus, 0, len(snap.Sessions))
	for _, st := range snap.Sessions {
		sessions = append(sessions, st)
	}
	lastTick := snap.LastTickTs
	busy := snap.KeepaliveBusy
	globalMax := snap.GlobalKeepaliveMax
	var alert *TaskLogAlert
	if scope, id, err := resolveSessionScope(data); err == nil && scope == "conversation" && snap.WatchdogEnabled {
		alert = s.taskLogs.check(s.deps.Env, string(id), s.loadConfigSnapshot(""), time.Now())
	}
	return WatchdogResponse{
		TaskLogAlert:               alert,
		OK:                         true,
		Enabled:                    snap.WatchdogEnabled,
		LastTickTs:                 &lastTick,
		KeepaliveBusy:              &busy,
		GlobalTtlKeepaliveMaxCount: &globalMax,
		Sessions:                   sessions,
	}, nil
}

func (s *Service) handleSafetyAudit(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "cwd"); err != nil {
		return nil, err
	}
	var paths []pathutil.Abs
	if s.deps.Config != nil {
		snap := s.deps.Config.Current()
		for _, p := range snap.SafetyLogPaths {
			if abs, err := pathutil.Resolve("", p); err == nil {
				paths = append(paths, abs)
			}
		}
	}
	res, err := transcript.AuditSafetyLogs(paths, transcript.SafetyAuditOptions{})
	if err != nil {
		return nil, err
	}
	return SafetyAuditResponse{
		OK:     true,
		Status: res.Status,
		Audit:  safetyAuditFromDomain(res),
	}, nil
}

func (s *Service) handleIslandState(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "conversationId", "sessionId", "scope"); err != nil {
		return nil, err
	}
	autoFollow := parseAutoFollowFlag(data["autoFollow"])
	return s.buildIslandSnapshot(ctx, strField(data, "conversationId"), autoFollow), nil
}

func isReservedIslandConvID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	return low == "" || low == "default" || low == "__unbound__" || low == "all" || low == "app" || low == "lifetime" || low == "global"
}

func isSafeConvIDValue(id string) bool {
	if id == "" || len(id) > 160 || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func positiveFloatPtrInt(p *float64) int {
	if p == nil || *p <= 0 {
		return 0
	}
	return int(*p)
}

func (s *Service) resolveEffectiveTTLSec(prof transcript.ModelProfile, cfgTTL int, hasLease bool, l lease.Lease, nowMs int64, minIslandFloor bool) int {
	minAllowed := 1
	if minIslandFloor {
		minAllowed = 30
	}
	if cfgTTL >= minAllowed {
		return cfgTTL
	}
	var hist *transcript.TTLCalibrationHistory
	if s.deps.DB != nil && prof.ID != "" {
		if rec, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyTTLCalibration(prof.ID)); err == nil && ok {
			toSamples := func(in []store.TTLSample) []transcript.TTLSample {
				out := make([]transcript.TTLSample, len(in))
				for i, item := range in {
					out[i] = transcript.TTLSample{GapSec: item.GapSec, AtMs: item.AtMs, Conv: item.Conv}
				}
				return out
			}
			hist = &transcript.TTLCalibrationHistory{
				Warm:        toSamples(rec.Warm),
				Cold:        toSamples(rec.Cold),
				Seen1hWrite: rec.Seen1hWrite,
				UpdatedTs:   rec.UpdatedTs,
			}
		}
	}
	if calTTL, src := transcript.EstimateCalibratedTTL(prof, 0, hist, nowMs); src == "empirical" && calTTL >= minAllowed {
		return calTTL
	}
	if hasLease && l.CacheTtlSec >= minAllowed && hist == nil {
		if strings.TrimSpace(l.Model) == "" || transcript.ResolveModelProfile(l.Model).ID == prof.ID {
			return l.CacheTtlSec
		}
	}
	if prof.TTLSec >= minAllowed {
		return prof.TTLSec
	}
	return 300
}

func (s *Service) buildIslandSnapshot(ctx context.Context, convID string, autoFollow bool) IslandSnapshotResponse {
	var popSt PopoutStatus
	if s.deps.Popout != nil {
		popSt = s.deps.Popout.Status()
	} else {
		popSt = PopoutStatus{
			OK:          true,
			WindowTitle: PopoutWindowTitle,
			ShowQuota:   true,
			HostOnly:    true,
			Theme:       "light",
			Palette:     "macaron",
			Lang:        "en",
		}
	}
	var qSnap quota.Snapshot
	if s.deps.Quota != nil {
		qSnap = s.deps.Quota.Snapshot(ctx)
	}

	var byID map[identity.ConvID]watchdog.SessionStatus
	if s.deps.Watchdog != nil {
		byID = s.deps.Watchdog.Snapshot().Sessions
	}
	sessions := make([]watchdog.SessionStatus, 0, len(byID))
	for _, st := range byID {
		sessions = append(sessions, st)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedTs != sessions[j].UpdatedTs {
			return sessions[i].UpdatedTs > sessions[j].UpdatedTs
		}
		return sessions[i].ConversationID < sessions[j].ConversationID
	})

	resolvedConvID := s.followedIslandConversation(sessions, byID)
	if !isReservedIslandConvID(convID) && isSafeConvIDValue(convID) {
		resolvedConvID = convID
	} else if !autoFollow {
		resolvedConvID = ""
	}

	matchedSession, matched := byID[identity.ConvID(resolvedConvID)]
	var l lease.Lease
	var hasLease bool
	if resolvedConvID != "" && s.deps.DB != nil {
		if loaded, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyWatchdogLease(identity.ConvID(resolvedConvID))); err == nil && ok {
			l = loaded
			hasLease = true
		}
	}

	// The selected conversation may have changed (or had compacted context zeroed) since the last Watchdog tick.
	if hasLease && l.UpdatedTs >= matchedSession.UpdatedTs {
		matched = false
	}
	activePhase := lease.Idle
	activeTitle := ""
	activeModel := ""
	if matched {
		activePhase = matchedSession.Phase
		activeModel = strings.TrimSpace(matchedSession.Model)
		activeTitle = strings.TrimSpace(matchedSession.ConvTitle)
		if activeTitle == "" {
			activeTitle = strings.TrimSpace(matchedSession.WorkspaceLabel)
		}
	} else if hasLease {
		activePhase = l.Phase
		activeModel = strings.TrimSpace(l.Model)
		activeTitle = strings.TrimSpace(l.ConvTitle)
		if activeTitle == "" {
			activeTitle = strings.TrimSpace(l.WorkspaceLabel)
		}
	}
	if viewedTitle := strings.TrimSpace(s.follow.views.Title(identity.ConvID(resolvedConvID))); viewedTitle != "" {
		activeTitle = viewedTitle
	}
	if activeTitle == "" && resolvedConvID != "" && s.deps.Host != nil {
		if sum, ok := s.deps.Host.Summary(identity.ConvID(resolvedConvID)); ok && sum.Found {
			activeTitle = strings.TrimSpace(sum.Title)
		}
	}
	isBusy := activePhase == lease.LLMInflight || activePhase == lease.ToolRunning || activePhase == lease.SubagentBG

	nowMs := time.Now().UnixMilli()
	var cfgWin, cfgWarn, cfgCrit, cfgTTL int
	if s.deps.Config != nil {
		cfg := s.deps.Config.Current()
		cfgWin = positiveFloatPtrInt(cfg.WindowTokens)
		cfgWarn = positiveFloatPtrInt(cfg.WarnTokens)
		cfgCrit = positiveFloatPtrInt(cfg.CriticalTokens)
		cfgTTL = positiveFloatPtrInt(cfg.CacheTTLSec)
	}

	contextTokens := 0
	if matched && matchedSession.ContextTokens > 0 {
		contextTokens = matchedSession.ContextTokens
	} else if hasLease {
		if l.ContextTokens > 0 {
			contextTokens = l.ContextTokens
		}
	} else if resolvedConvID != "" && s.deps.DB != nil {
		if timedTok, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyCtxTokens(identity.ConvID(resolvedConvID))); err == nil && ok && timedTok.V > 0 {
			contextTokens = int(timedTok.V)
		}
	}

	fallbackWin := 0
	if hasLease && l.WindowTokens > 0 {
		fallbackWin = l.WindowTokens
	}
	pol := transcript.ResolveContextPolicy(transcript.ContextPolicyInput{
		Model:                activeModel,
		ContextTokens:        contextTokens,
		ConfigWindowTokens:   cfgWin,
		ConfigWarnTokens:     cfgWarn,
		ConfigCriticalTokens: cfgCrit,
		FallbackWindowTokens: fallbackWin,
		AtMs:                 nowMs,
	})
	windowTokens := pol.WindowTokens
	ttlMaxSec := s.resolveEffectiveTTLSec(pol.Profile, cfgTTL, hasLease, l, nowMs, true)

	hasUsage := contextTokens > 0
	contextPct := 0
	watermark := "ok"
	ttlRemainingSec := -1
	if hasUsage {
		contextPct = pol.ContextPct
		watermark = pol.Watermark
		if hasLease {
			timing := keepalive.ComputeTiming(l, ttlMaxSec, nowMs)
			if timing.Valid {
				if timing.RemSec > 0 {
					ttlRemainingSec = timing.RemSec
				} else {
					ttlRemainingSec = 0
				}
			}
		}
	}

	keepaliveObj := IslandKeepaliveDTO{
		Enabled:   false,
		UsedCount: 0,
		MaxCount:  1,
	}
	if s.deps.Watchdog != nil {
		kaTarget := identity.ConvID(resolvedConvID)
		if kaTarget == "" {
			kaTarget = identity.ConvID("__unbound__")
		}
		ka := s.deps.Watchdog.KeepaliveInfo(kaTarget)
		maxC := ka.MaxCount
		if maxC < 1 {
			maxC = 1
		} else if maxC > 20 {
			maxC = 20
		}
		keepaliveObj = IslandKeepaliveDTO{
			Enabled:   ka.Enabled,
			UsedCount: ka.UsedCount,
			MaxCount:  maxC,
		}
	}

	return IslandSnapshotResponse{
		OK:                      true,
		Status:                  popSt,
		AutoFollow:              autoFollow,
		ActiveConversationID:    resolvedConvID,
		ActiveConversationTitle: activeTitle,
		ActivePhase:             activePhase,
		IsBusy:                  isBusy,
		HasUsage:                hasUsage,
		ContextTokens:           contextTokens,
		WindowTokens:            windowTokens,
		ContextPct:              contextPct,
		Watermark:               watermark,
		TTLRemainingSec:         ttlRemainingSec,
		TTLMaxSec:               ttlMaxSec,
		Keepalive:               keepaliveObj,
		Quota:                   qSnap,
		Sessions:                sessions,
	}
}

func (s *Service) handleIslandStream(ctx context.Context, w http.ResponseWriter, r *http.Request, _ Front) {
	convID := strings.TrimSpace(r.URL.Query().Get("conversationId"))
	autoFollow := parseAutoFollowFlag(r.URL.Query().Get("autoFollow"))
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteJSON(w, http.StatusInternalServerError, ApiPlainError{Error: "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	client := s.stream.add()
	defer s.stream.remove(client)

	writeSnapshot := func() bool {
		payload := s.buildIslandSnapshot(ctx, convID, autoFollow)
		raw, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		_, err = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", raw)
		if err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !writeSnapshot() {
		return
	}

	pingTicker := time.NewTicker(s.deps.StreamPing)
	defer pingTicker.Stop()
	pollTicker := time.NewTicker(s.deps.StreamPoll)
	defer pollTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-client.evict:
			return
		case <-pingTicker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-pollTicker.C:
			if !writeSnapshot() {
				return
			}
		}
	}
}

type sseClient struct {
	evict chan struct{}
}

type IslandStreamHub struct {
	mu      sync.Mutex
	max     int
	clients []*sseClient
}

func NewIslandStreamHub(maxClients int) *IslandStreamHub {
	if maxClients <= 0 {
		maxClients = MaxIslandStreamClients
	}
	return &IslandStreamHub{max: maxClients}
}

func (h *IslandStreamHub) add() *sseClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= h.max {
		oldest := h.clients[0]
		h.clients = h.clients[1:]
		close(oldest.evict)
	}
	c := &sseClient{evict: make(chan struct{})}
	h.clients = append(h.clients, c)
	return c
}

func (h *IslandStreamHub) remove(target *sseClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, c := range h.clients {
		if c == target {
			h.clients = append(h.clients[:i], h.clients[i+1:]...)
			return
		}
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func (s *Service) handleSearch(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "sourceId", "conversationId", "sessionId", "scope"); err != nil {
		return nil, err
	}
	var queries []string
	if rawQueries, exists := data["queries"]; exists && rawQueries != nil {
		arr, ok := rawQueries.([]any)
		if !ok {
			return nil, badRequest("Field 'queries' must be an array of strings")
		}
		if len(arr) > MaxSearchQueries {
			return nil, badRequest(fmt.Sprintf("At most %d search queries are allowed per request", MaxSearchQueries))
		}
		for _, item := range arr {
			str, ok := item.(string)
			if !ok {
				return nil, badRequest("Each item in 'queries' must be a string")
			}
			queries = append(queries, truncateRunes(str, MaxSearchQueryChars))
		}
	} else {
		if err := validateStringFields(data, "query"); err != nil {
			return nil, err
		}
		queries = []string{truncateRunes(strField(data, "query"), MaxSearchQueryChars)}
	}
	if s.deps.DB == nil {
		return SearchResponse{
			OK:                   true,
			Hits:                 []store.Hit{},
			TotalMatches:         0,
			Returned:             0,
			Offset:               0,
			Limit:                10,
			HasTruncatedSnippets: false,
			TruncatedHits:        []bool{},
		}, nil
	}
	scope, sess, err := resolveSessionScope(data)
	if err != nil {
		return nil, err
	}
	ftsScope := scope
	var sinceTs int64
	switch scope {
	case "lifetime":
		ftsScope = "all"
	case "app":
		ftsScope = "all"
		sinceTs = s.startedTs

	}
	res, err := s.deps.DB.Q.Search(store.SearchQuery{
		Queries:          queries,
		SourceID:         strField(data, "sourceId"),
		SessionID:        sess,
		Scope:            ftsScope,
		IncludeAnonymous: sess == "default",
		SinceTs:          sinceTs,
		Limit:            10,
	})
	if err != nil {
		return nil, err
	}
	return SearchResponse{
		OK:                   true,
		Hits:                 nonNilSlice(res.Hits),
		TotalMatches:         res.TotalMatches,
		Returned:             res.Returned,
		Offset:               res.Offset,
		Limit:                res.Limit,
		HasTruncatedSnippets: res.HasTruncatedSnippet,
		TruncatedHits:        nonNilSlice(res.TruncatedHits),
	}, nil
}

func versionStatusFromState(st update.State) string {
	switch st.Status {
	case "error":
		return "error"
	case "checked":
		if st.LatestVersion != "" {
			curVer, errCur := update.ParseSemVer(st.CurrentVersion)
			latVer, errLat := update.ParseSemVer(st.LatestVersion)
			if errCur == nil && errLat == nil && latVer.Compare(curVer) > 0 {
				return "update"
			}
		}
		return "current"
	case "updated":
		return "current"
	default:
		return "idle"
	}
}

func (s *Service) handleVersion(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source", "mode", "lang"); err != nil {
		return nil, err
	}
	if s.deps.Update == nil {
		return VersionStatusResponse{
			OK:             true,
			Status:         "idle",
			CurrentVersion: buildinfo.Version,
			State: update.State{
				Status:         "idle",
				CurrentVersion: buildinfo.Version,
			},
		}, nil
	}
	force, _, err := boolField(data, "force")
	if err != nil {
		return nil, err
	}
	fresh, _, err := boolField(data, "fresh")
	if err != nil {
		return nil, err
	}
	if !force && !fresh {
		st := s.deps.Update.State()
		latest := st.LatestVersion
		return VersionStatusResponse{
			OK:             true,
			Status:         versionStatusFromState(st),
			CurrentVersion: st.CurrentVersion,
			LatestVersion:  &latest,
			State:          st,
		}, nil
	}
	rel, err := s.deps.Update.Check(ctx, update.Source(strField(data, "source")))
	st := s.deps.Update.State()
	if err != nil {
		if errors.Is(err, update.ErrInvalidSource) {
			return nil, badRequest(err.Error())
		}
		return VersionErrorResponse{
			OK:             false,
			Status:         "error",
			CurrentVersion: st.CurrentVersion,
			Reason:         "network",
			Error:          err.Error(),
			State:          st,
		}, nil
	}
	status := "current"
	if rel.HasUpdate {
		status = "update"
	}
	latest := rel.Version
	return VersionStatusResponse{
		OK:             true,
		Status:         status,
		CurrentVersion: st.CurrentVersion,
		LatestVersion:  &latest,
		ReleaseTag:     rel.Tag,
		ReleaseURL:     rel.ReleaseURL,
		Release:        &rel,
		State:          st,
	}, nil
}

func (s *Service) handleQuota(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if s.deps.Quota == nil {
		return QuotaDisabledResponse{OK: true, Enabled: false}, nil
	}
	refresh, _, err := boolField(data, "refresh")
	if err != nil {
		return nil, err
	}
	if strField(data, "reason") == "reset_crossed" {
		refresh = false
	}
	snap, err := s.deps.Quota.Fetch(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return QuotaSnapshotResponse{OK: true, Quota: snap}, nil
}

func isReservedPurgeScopeToken(s string) bool {
	switch s {
	case "app", "session", "all", "lifetime":
		return true
	default:
		return false
	}
}

func resolvePurgeTarget(data map[string]any) (store.PurgeScope, identity.SessionID, string, error) {
	rawScope := strings.ToLower(strings.TrimSpace(strField(data, "scope")))
	convID := strField(data, "conversationId")
	sessID := strField(data, "sessionId")
	convLower := strings.ToLower(strings.TrimSpace(convID))
	sessLower := strings.ToLower(strings.TrimSpace(sessID))
	invalidScopeErr := func(val string) error {
		return badRequest(fmt.Sprintf("Invalid 'scope' value %q: expected conversation, app, stale, worktree, lifetime, or all", val))
	}
	resolveTargetSession := func() (identity.SessionID, error) {
		if convLower == "default" || sessLower == "default" {
			return "", badRequest("A single bound conversation is required for purge")
		}
		if isReservedPurgeScopeToken(convLower) {
			return "", invalidScopeErr(convLower)
		}
		if isReservedPurgeScopeToken(sessLower) {
			return "", invalidScopeErr(sessLower)
		}
		if convID != "" {
			return identity.SessionID(convID), nil
		}
		if sessID != "" {
			return identity.SessionID(sessID), nil
		}
		if rawScope == "worktree" {
			return "", nil
		}
		return "", badRequest("A bound conversation is required for purge")
	}

	switch rawScope {
	case "app":
		return store.PurgeApp, "", "", nil
	case "stale":
		return store.PurgeStale, "", "", nil
	case "worktree":
		worktree := strings.TrimSpace(strField(data, "worktree"))
		if worktree == "" {
			return "", "", "", badRequest("Field 'worktree' is required for purge scope 'worktree'")
		}
		sess, err := resolveTargetSession()
		if err != nil {
			return "", "", "", err
		}
		return store.PurgeWorktree, sess, worktree, nil
	case "all", "lifetime":
		return store.PurgeAll, identity.SessionID("all"), "", nil
	case "", "conversation":
		sess, err := resolveTargetSession()
		if err != nil {
			return "", "", "", err
		}
		return store.PurgeSession, sess, "", nil
	default:
		return "", "", "", invalidScopeErr(rawScope)
	}
}

func (s *Service) handlePurge(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "worktree"); err != nil {
		return nil, err
	}
	pScope, sess, worktree, err := resolvePurgeTarget(data)
	if err != nil {
		return nil, err
	}
	if s.deps.DB == nil {
		return nil, &apiError{status: http.StatusServiceUnavailable, message: "Database unavailable; purge was not executed"}
	}
	var result store.PurgeResult
	err = s.deps.DB.Update(ctx, func(tx *store.Tx) error {
		var purgeErr error
		result, purgeErr = tx.Purge(store.PurgeSpec{Scope: pScope, SessionID: sess, Worktree: worktree, OlderThanDays: 14, SinceTs: s.startedTs})
		return purgeErr
	})
	return result, err
}

func (s *Service) handleMaintenance(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "theme", "palette", "lang", "handoffGreeting"); err != nil {
		return nil, err
	}
	action := strField(data, "action")
	if action == "uiAppearance" {
		var patch store.UIAppearancePatch
		if data["theme"] != nil {
			theme := strings.ToLower(strField(data, "theme"))
			if !validUIThemeModes[theme] {
				return nil, badRequest("Invalid 'theme' value: expected one of auto, light, mocha")
			}
			patch.Theme = &theme
		}
		if data["palette"] != nil {
			palette := strings.ToLower(strField(data, "palette"))
			if !validUIPalettes[palette] {
				return nil, badRequest("Invalid 'palette' value: expected a supported palette")
			}
			patch.Palette = &palette
		}
		if data["lang"] != nil {
			lang := strings.ToLower(strField(data, "lang"))
			if !validUILocales[lang] {
				return nil, badRequest("Invalid 'lang' value: expected 'zh' or 'en'")
			}
			patch.Lang = &lang
		}
		if data["handoffGreeting"] != nil {
			greeting, err := parseAndNormalizeHandoffGreeting(strField(data, "handoffGreeting"))
			if err != nil {
				return nil, err
			}
			patch.HandoffGreeting = &greeting
		}
		if s.deps.DB == nil {
			return nil, &apiError{status: http.StatusServiceUnavailable, message: "Database unavailable; UI appearance changes were not persisted"}
		}
		merged, err := store.UpdateUIAppearance(ctx, s.deps.DB, patch)
		if err != nil {
			return nil, err
		}
		return MaintenanceUIAppearanceResponse{OK: true, Appearance: withDisplayUIAppearanceDefaults(merged)}, nil
	}
	if s.deps.DB == nil {
		return nil, &apiError{status: http.StatusServiceUnavailable, message: "Database unavailable; maintenance changes were not persisted"}
	}
	return s.deps.DB.Maintain(ctx, store.Maintenance{
		OptimizeFTS:   action == "optimize" || action == "",
		Vacuum:        action == "vacuum",
		WALCheckpoint: action == "checkpoint" || action == "vacuum",
	})
}

var (
	enumReg                   = EnumValues()
	validUIThemeModes         = stringSet(enumReg.UIThemeModes)
	validEffectiveThemes      = stringSet(enumReg.EffectiveThemes)
	validUIPalettes           = stringSet(enumReg.UIPalettes)
	validUILocales            = stringSet(enumReg.UILocales)
	validHandoffGreetingModes = stringSet([]string{"baby", "partner", "wingman", "none", "custom"})
)

func parseAndNormalizeHandoffGreeting(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 256 {
		return "", badRequest("Invalid 'handoffGreeting' value: expected mode or JSON object (1..256 bytes)")
	}
	var pref handoff.GreetingPref
	if strings.HasPrefix(trimmed, "{") {
		var wire struct {
			Mode   string `json:"mode"`
			Custom string `json:"custom"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
			return "", badRequest("Invalid 'handoffGreeting' JSON")
		}
		mode := strings.ToLower(strings.TrimSpace(wire.Mode))
		if !validHandoffGreetingModes[mode] {
			return "", badRequest("Invalid 'handoffGreeting' mode: expected one of baby, partner, wingman, none, custom")
		}
		if len([]rune(wire.Custom)) > 120 {
			return "", badRequest("Invalid 'handoffGreeting' custom value: expected at most 120 characters")
		}
		pref = handoff.NormalizeGreetingPref(handoff.GreetingPref{Mode: mode, Custom: wire.Custom})
	} else {
		mode := strings.ToLower(trimmed)
		if !validHandoffGreetingModes[mode] {
			return "", badRequest("Invalid 'handoffGreeting' mode: expected one of baby, partner, wingman, none, custom")
		}
		pref = handoff.NormalizeGreetingPref(handoff.GreetingPref{Mode: mode})
	}
	encoded, err := json.Marshal(struct {
		Mode   string `json:"mode"`
		Custom string `json:"custom"`
	}{
		Mode:   pref.Mode,
		Custom: pref.Custom,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func withDisplayUIAppearanceDefaults(app store.UIAppearance) store.UIAppearance {
	if strings.TrimSpace(app.Theme) == "" {
		app.Theme = "auto"
	}
	if strings.TrimSpace(app.Palette) == "" {
		app.Palette = "macaron"
	}
	return app
}

func (s *Service) currentUIAppearance() store.UIAppearance {
	var app store.UIAppearance
	if s.deps.DB != nil {
		if existing, ok := store.LoadUIAppearance(s.deps.DB.Q); ok {
			app = existing
		}
	}
	return withDisplayUIAppearanceDefaults(app)
}
