package sidecar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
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
}

type Service struct {
	deps      ServiceDeps
	stream    *IslandStreamHub
	startedTs int64

	mu         sync.Mutex
	paused     bool
	cliFilter  bool
	readDedup  bool
	exemptions []string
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
	s := &Service{
		deps:      deps,
		startedTs: time.Now().UnixMilli(),
		cliFilter: true,
		readDedup: true,
	}
	if deps.Config != nil {
		snap := deps.Config.Current()
		s.cliFilter = snap.CLIFilter
		s.readDedup = snap.ReadDedup
		s.exemptions = append([]string(nil), snap.ExemptExtensions...)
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
				WriteJSON(w, status, map[string]string{"error": err.Error()}, hdrs)
				return
			}
			res, err := fn(ctx, r, data)
			if err != nil {
				var ae *apiError
				if errors.As(err, &ae) {
					WriteJSON(w, ae.status, map[string]any{"ok": false, "error": ae.message})
					return
				}
				WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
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

func resolveSessionScope(data map[string]any) (scope string, sess identity.SessionID) {
	rawScope := strField(data, "scope")
	convID := strField(data, "conversationId")
	sessID := strField(data, "sessionId")
	switch rawScope {
	case "all", "lifetime":
		return "lifetime", identity.SessionID("all")
	case "app", "session":
		return "app", identity.SessionID("app")
	case "":
		if sessID == "all" {
			return "lifetime", identity.SessionID("all")
		}
		if sessID == "app" {
			return "app", identity.SessionID("app")
		}
	}
	if convID != "" {
		return "conversation", identity.SessionID(convID)
	}
	if sessID != "" {
		return "conversation", identity.SessionID(sessID)
	}
	return "conversation", identity.SessionID("default")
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
	return map[string]any{"ok": true}, nil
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
	return map[string]any{"ok": true, "conversationId": string(cid)}, nil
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
	return meta, nil
}

func (s *Service) handleStats(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "cwd"); err != nil {
		return nil, err
	}
	scope, sess := resolveSessionScope(data)
	var stats store.DBStats
	var roi store.ROIReport
	if s.deps.DB != nil {
		if st, err := s.deps.DB.Q.Stats(sess, 0); err == nil {
			stats = st
		}
		if r, err := s.deps.DB.Q.FeatureROI(sess, 0); err == nil {
			roi = r
		}
	}
	var qSnap quota.Snapshot
	if s.deps.Quota != nil {
		qSnap = s.deps.Quota.Snapshot(ctx)
	}
	s.mu.Lock()
	paused := s.paused
	cliFilter := s.cliFilter
	readDedup := s.readDedup
	s.mu.Unlock()
	return map[string]any{
		"ok":         true,
		"scope":      scope,
		"sessionId":  string(sess),
		"version":    buildinfo.Version,
		"stats":      stats,
		"featureRoi": roi,
		"quota":      qSnap,
		"paused":     paused,
		"cliFilter":  cliFilter,
		"readDedup":  readDedup,
	}, nil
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
	return map[string]any{
		"ok":        true,
		"version":   buildinfo.Version,
		"doctor":    doc,
		"config":    cfgSnap.Overrides(),
		"configErr": cfgSnap.ConfigError,
	}, nil
}

func (s *Service) handleResume(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "cwd"); err != nil {
		return nil, err
	}
	_, sess := resolveSessionScope(data)
	if s.deps.DB == nil {
		return map[string]any{"ok": true, "sessionId": string(sess)}, nil
	}
	cp, _ := s.deps.DB.Q.Checkpoint(sess)
	sources, _ := s.deps.DB.Q.RecentSources(sess, 10)
	events, _ := s.deps.DB.Q.RecentEvents(sess, 15)
	return map[string]any{
		"ok":                true,
		"sessionId":         string(sess),
		"sessionCheckpoint": cp,
		"recentSources":     sources,
		"recentEvents":      events,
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
		return map[string]any{"ok": true, "sourceId": sourceID, "chunks": []any{}}, nil
	}
	scope, sess := resolveSessionScope(data)
	storeScope := "session"
	if scope == "lifetime" || scope == "app" || (strField(data, "conversationId") == "" && strField(data, "sessionId") == "") {
		storeScope = "all"
	}
	res, err := s.deps.DB.Q.ChunkWindow(store.ChunkWindowQuery{
		SourceID:  sourceID,
		SessionID: sess,
		Scope:     storeScope,
		Around:    3,
	})
	if err != nil {
		return nil, err
	}
	chunks := []store.Chunk{}
	if res != nil && len(res.Chunks) > 0 {
		chunks = res.Chunks
	}
	return map[string]any{
		"ok":       true,
		"sourceId": sourceID,
		"chunks":   chunks,
	}, nil
}

func (s *Service) handleCacheDiag(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	_, sess := resolveSessionScope(data)
	ttlSec := 300
	windowTokens := 200000
	if s.deps.Config != nil {
		snap := s.deps.Config.Current()
		if snap.CacheTTLSec != nil && *snap.CacheTTLSec > 0 {
			ttlSec = int(*snap.CacheTTLSec)
		}
		if snap.WindowTokens != nil && *snap.WindowTokens > 0 {
			windowTokens = int(*snap.WindowTokens)
		}
	}
	return map[string]any{
		"ok":              true,
		"sessionId":       string(sess),
		"cacheTtlSec":     ttlSec,
		"estimatedTtlSec": ttlSec,
		"watermark":       "ok",
		"modelProfile": map[string]any{
			"windowTokens": windowTokens,
		},
	}, nil
}

func (s *Service) handleHandoff(ctx context.Context, r *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId", "cwd", "mode"); err != nil {
		return nil, err
	}
	mode := strField(data, "mode")
	if mode == "agent" && r.Method != http.MethodPost {
		return nil, badRequest("mode=agent requires POST")
	}
	_, sess := resolveSessionScope(data)
	var q store.Q
	if s.deps.DB != nil {
		q = s.deps.DB.Q
	}
	brief := handoff.BuildBrief(ctx, q, handoff.BriefOptions{
		SessionID: sess,
		Workspace: strField(data, "cwd"),
	})
	return map[string]any{
		"ok":        true,
		"sessionId": string(sess),
		"mode":      mode,
		"brief":     brief,
	}, nil
}

func (s *Service) handleWatchdog(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	if s.deps.Watchdog == nil {
		return map[string]any{"ok": true, "enabled": false, "sessions": []any{}}, nil
	}
	snap := s.deps.Watchdog.Snapshot()
	sessions := make([]watchdog.SessionStatus, 0, len(snap.Sessions))
	for _, st := range snap.Sessions {
		sessions = append(sessions, st)
	}
	return map[string]any{
		"ok":                         true,
		"enabled":                    snap.WatchdogEnabled,
		"lastTickTs":                 snap.LastTickTs,
		"keepaliveBusy":              snap.KeepaliveBusy,
		"globalTtlKeepaliveMaxCount": snap.GlobalKeepaliveMax,
		"sessions":                   sessions,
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
	return map[string]any{
		"ok":     true,
		"status": res.Status,
		"audit":  res,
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
	return low == "" || low == "default" || low == "__unbound__" || low == "all" || low == "app" || low == "lifetime"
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

func (s *Service) buildIslandSnapshot(ctx context.Context, convID string, autoFollow bool) map[string]any {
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

	sessions := make([]watchdog.SessionStatus, 0)
	if s.deps.Watchdog != nil {
		snap := s.deps.Watchdog.Snapshot()
		sessions = make([]watchdog.SessionStatus, 0, len(snap.Sessions))
		for _, st := range snap.Sessions {
			sessions = append(sessions, st)
		}
		sort.Slice(sessions, func(i, j int) bool {
			if sessions[i].UpdatedTs != sessions[j].UpdatedTs {
				return sessions[i].UpdatedTs > sessions[j].UpdatedTs
			}
			return sessions[i].ConversationID < sessions[j].ConversationID
		})
	}

	resolvedConvID := ""
	if !isReservedIslandConvID(convID) && isSafeConvIDValue(convID) {
		resolvedConvID = convID
	} else if autoFollow {
		var bestIdle string
		for _, st := range sessions {
			if st.IsSubagent || st.Subphase == "stale_cleanup" || st.Subphase == "disabled" {
				continue
			}
			cid := string(st.ConversationID)
			if isReservedIslandConvID(cid) {
				continue
			}
			if st.Phase != lease.Idle {
				resolvedConvID = cid
				break
			}
			if bestIdle == "" {
				bestIdle = cid
			}
		}
		if resolvedConvID == "" {
			resolvedConvID = bestIdle
		}
		if resolvedConvID == "" && s.deps.DB != nil {
			if pt, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyLastPrimaryTurn()); err == nil && ok {
				if !isReservedIslandConvID(pt.ConversationID) && isSafeConvIDValue(pt.ConversationID) {
					resolvedConvID = pt.ConversationID
				}
			}
		}
	}

	var matchedSession *watchdog.SessionStatus
	for i := range sessions {
		if string(sessions[i].ConversationID) == resolvedConvID && !sessions[i].IsSubagent {
			matchedSession = &sessions[i]
			break
		}
	}
	if matchedSession == nil && resolvedConvID != "" {
		for i := range sessions {
			if string(sessions[i].ConversationID) == resolvedConvID {
				matchedSession = &sessions[i]
				break
			}
		}
	}

	var l lease.Lease
	var hasLease bool
	if resolvedConvID != "" && s.deps.DB != nil {
		if loaded, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyWatchdogLease(identity.ConvID(resolvedConvID))); err == nil && ok {
			l = loaded
			hasLease = true
		}
	}

	activePhase := "IDLE"
	activeTitle := ""
	if matchedSession != nil {
		if p := matchedSession.Phase.String(); p != "" {
			activePhase = p
		}
		activeTitle = strings.TrimSpace(matchedSession.ConvTitle)
		if activeTitle == "" {
			activeTitle = strings.TrimSpace(matchedSession.WorkspaceLabel)
		}
	} else if hasLease {
		if p := l.Phase.String(); p != "" {
			activePhase = p
		}
		activeTitle = strings.TrimSpace(l.ConvTitle)
		if activeTitle == "" {
			activeTitle = strings.TrimSpace(l.WorkspaceLabel)
		}
	}
	if activeTitle == "" && resolvedConvID != "" && s.deps.Host != nil {
		if sum, ok := s.deps.Host.Summary(identity.ConvID(resolvedConvID)); ok && sum.Found {
			activeTitle = strings.TrimSpace(sum.Title)
		}
	}
	isBusy := activePhase == "LLM_INFLIGHT" || activePhase == "TOOL_RUNNING" || activePhase == "SUBAGENT_BG"

	windowTokens := 200000
	ttlMaxSec := 300
	var warnTokens, critTokens int
	if s.deps.Config != nil {
		cfg := s.deps.Config.Current()
		if cfg.WindowTokens != nil && *cfg.WindowTokens > 0 {
			windowTokens = int(*cfg.WindowTokens)
		}
		if cfg.CacheTTLSec != nil && *cfg.CacheTTLSec >= 30 {
			ttlMaxSec = int(*cfg.CacheTTLSec)
		}
		if cfg.WarnTokens != nil && *cfg.WarnTokens > 0 {
			warnTokens = int(*cfg.WarnTokens)
		}
		if cfg.CriticalTokens != nil && *cfg.CriticalTokens > 0 {
			critTokens = int(*cfg.CriticalTokens)
		}
	}
	if hasLease {
		if l.WindowTokens > 0 {
			windowTokens = l.WindowTokens
		}
		if l.CacheTtlSec >= 30 {
			ttlMaxSec = l.CacheTtlSec
		}
		if l.WarnTokens > 0 {
			warnTokens = l.WarnTokens
		}
		if l.CriticalTokens > 0 {
			critTokens = l.CriticalTokens
		}
	}

	contextTokens := 0
	if matchedSession != nil && matchedSession.ContextTokens > 0 {
		contextTokens = matchedSession.ContextTokens
	} else if hasLease && l.ContextTokens > 0 {
		contextTokens = l.ContextTokens
	} else if resolvedConvID != "" && s.deps.DB != nil {
		if timedTok, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyCtxTokens(identity.ConvID(resolvedConvID))); err == nil && ok && timedTok.V > 0 {
			contextTokens = int(timedTok.V)
		}
	}

	hasUsage := contextTokens > 0
	contextPct := 0
	watermark := "ok"
	ttlRemainingSec := -1
	if hasUsage {
		if windowTokens > 0 {
			contextPct = int(math.Round(float64(contextTokens*100) / float64(windowTokens)))
			if contextPct < 0 {
				contextPct = 0
			} else if contextPct > 100 {
				contextPct = 100
			}
		}
		if critTokens <= 0 {
			critTokens = (windowTokens * 80) / 100
		}
		if warnTokens <= 0 {
			warnTokens = (windowTokens * 65) / 100
		}
		if hasLease && (l.Watermark == "critical" || l.Watermark == "warn") {
			watermark = l.Watermark
		} else if contextTokens >= critTokens {
			watermark = "critical"
		} else if contextTokens >= warnTokens {
			watermark = "warn"
		}
		if hasLease {
			timing := keepalive.ComputeTiming(l, ttlMaxSec, time.Now().UnixMilli())
			if timing.Valid {
				if timing.RemSec > 0 {
					ttlRemainingSec = timing.RemSec
				} else {
					ttlRemainingSec = 0
				}
			}
		}
	}

	keepaliveObj := map[string]any{
		"enabled":   false,
		"usedCount": 0,
		"maxCount":  1,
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
		keepaliveObj = map[string]any{
			"enabled":   ka.Enabled,
			"usedCount": ka.UsedCount,
			"maxCount":  maxC,
		}
	}

	return map[string]any{
		"ok":                      true,
		"status":                  popSt,
		"autoFollow":              autoFollow,
		"activeConversationId":    resolvedConvID,
		"activeConversationTitle": activeTitle,
		"activePhase":             activePhase,
		"isBusy":                  isBusy,
		"hasUsage":                hasUsage,
		"contextTokens":           contextTokens,
		"windowTokens":            windowTokens,
		"contextPct":              contextPct,
		"watermark":               watermark,
		"ttlRemainingSec":         ttlRemainingSec,
		"ttlMaxSec":               ttlMaxSec,
		"keepalive":               keepaliveObj,
		"quota":                   qSnap,
		"sessions":                sessions,
	}
}

func (s *Service) handleIslandStream(ctx context.Context, w http.ResponseWriter, r *http.Request, _ Front) {
	convID := strings.TrimSpace(r.URL.Query().Get("conversationId"))
	autoFollow := parseAutoFollowFlag(r.URL.Query().Get("autoFollow"))
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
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
			if len(str) > MaxSearchQueryChars {
				str = str[:MaxSearchQueryChars]
			}
			queries = append(queries, str)
		}
	} else {
		if err := validateStringFields(data, "query"); err != nil {
			return nil, err
		}
		q := strField(data, "query")
		if len(q) > MaxSearchQueryChars {
			q = q[:MaxSearchQueryChars]
		}
		queries = []string{q}
	}
	if s.deps.DB == nil {
		return map[string]any{
			"ok":                   true,
			"hits":                 []any{},
			"totalMatches":         0,
			"returned":             0,
			"offset":               0,
			"limit":                10,
			"hasTruncatedSnippets": false,
			"truncatedHits":        []bool{},
		}, nil
	}
	scope, sess := resolveSessionScope(data)
	ftsScope := scope
	var sinceTs int64
	switch scope {
	case "lifetime":
		ftsScope = "all"
	case "app":
		ftsScope = "all"
		sinceTs = s.startedTs
	default:
		// Unbound standalone search (no conversationId/sessionId) spans workspace-anonymous and default chunks.
		if strField(data, "conversationId") == "" && strField(data, "sessionId") == "" {
			ftsScope = "all"
		}
	}
	res, err := s.deps.DB.Q.Search(store.SearchQuery{
		Queries:   queries,
		SourceID:  strField(data, "sourceId"),
		SessionID: sess,
		Scope:     ftsScope,
		SinceTs:   sinceTs,
		Limit:     10,
	})
	if err != nil {
		return nil, err
	}
	hits := res.Hits
	if hits == nil {
		hits = []store.Hit{}
	}
	truncatedHits := res.TruncatedHits
	if truncatedHits == nil {
		truncatedHits = []bool{}
	}
	return map[string]any{
		"ok":                   true,
		"hits":                 hits,
		"totalMatches":         res.TotalMatches,
		"returned":             res.Returned,
		"offset":               res.Offset,
		"limit":                res.Limit,
		"hasTruncatedSnippets": res.HasTruncatedSnippet,
		"truncatedHits":        truncatedHits,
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
		return map[string]any{
			"ok":             true,
			"status":         "idle",
			"currentVersion": buildinfo.Version,
			"state": update.State{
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
		return map[string]any{
			"ok":             true,
			"status":         versionStatusFromState(st),
			"currentVersion": st.CurrentVersion,
			"latestVersion":  st.LatestVersion,
			"state":          st,
		}, nil
	}
	rel, err := s.deps.Update.Check(ctx, update.Source(strField(data, "source")))
	st := s.deps.Update.State()
	if err != nil {
		if errors.Is(err, update.ErrInvalidSource) {
			return nil, badRequest(err.Error())
		}
		return map[string]any{
			"ok":             false,
			"status":         "error",
			"currentVersion": st.CurrentVersion,
			"reason":         "network",
			"error":          err.Error(),
			"state":          st,
		}, nil
	}
	status := "current"
	if rel.HasUpdate {
		status = "update"
	}
	return map[string]any{
		"ok":             true,
		"status":         status,
		"currentVersion": st.CurrentVersion,
		"latestVersion":  rel.Version,
		"releaseTag":     rel.Tag,
		"releaseUrl":     rel.ReleaseURL,
		"release":        rel,
		"state":          st,
	}, nil
}

func (s *Service) handleQuota(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if s.deps.Quota == nil {
		return map[string]any{"ok": true, "enabled": false}, nil
	}
	refresh, _, err := boolField(data, "refresh")
	if err != nil {
		return nil, err
	}
	snap, err := s.deps.Quota.Fetch(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "quota": snap}, nil
}

func (s *Service) handleCutoff(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	rawVal, ok := data["cutoffBytes"]
	if !ok {
		return nil, badRequest("cutoffBytes is required")
	}
	num, ok := rawVal.(float64)
	if !ok || num < 0 {
		return nil, badRequest("cutoffBytes must be a non-negative number")
	}
	if s.deps.DB != nil {
		scope, sess := resolveSessionScope(data)
		if scope == "app" || scope == "lifetime" {
			_ = store.SetMeta(s.deps.DB.Q, store.KeyCutoffGlobal(), int(num))
		} else {
			_ = store.SetMeta(s.deps.DB.Q, store.KeyCutoffSession(sess), int(num))
		}
	}
	return map[string]any{"ok": true, "cutoffBytes": int(num)}, nil
}

func (s *Service) handleExemptions(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "ext"); err != nil {
		return nil, err
	}
	action := strField(data, "action")
	ext := strField(data, "ext")
	s.mu.Lock()
	defer s.mu.Unlock()
	if action == "add" && ext != "" {
		s.exemptions = append(s.exemptions, ext)
	} else if action == "remove" && ext != "" {
		filtered := s.exemptions[:0]
		for _, item := range s.exemptions {
			if item != ext {
				filtered = append(filtered, item)
			}
		}
		s.exemptions = filtered
	}
	return map[string]any{"ok": true, "exemptions": append([]string(nil), s.exemptions...)}, nil
}

func (s *Service) handleToggleActive(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	paused, hasPaused, err := boolField(data, "paused")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if hasPaused {
		s.paused = paused
	} else {
		s.paused = !s.paused
	}
	cur := s.paused
	s.mu.Unlock()
	return map[string]any{"ok": true, "paused": cur}, nil
}

func (s *Service) handlePurge(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "scope", "conversationId", "sessionId"); err != nil {
		return nil, err
	}
	if s.deps.DB == nil {
		return store.PurgeResult{OK: true}, nil
	}
	scope, sess := resolveSessionScope(data)
	pScope := store.PurgeSession
	switch scope {
	case "lifetime":
		pScope = store.PurgeAll
	case "stale":
		pScope = store.PurgeStale
	}
	return s.deps.DB.Q.Purge(store.PurgeSpec{
		Scope:         pScope,
		SessionID:     sess,
		OlderThanDays: 14,
	})
}

func (s *Service) handleMaintenance(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "theme", "palette", "lang"); err != nil {
		return nil, err
	}
	action := strField(data, "action")
	if action == "uiAppearance" && s.deps.DB != nil {
		app := store.UIAppearance{
			Theme:   strField(data, "theme"),
			Palette: strField(data, "palette"),
			Lang:    strField(data, "lang"),
		}
		if err := store.SetMeta(s.deps.DB.Q, store.KeyUIAppearance(), app); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "appearance": app}, nil
	}
	if s.deps.DB == nil {
		return store.MaintenanceResult{OK: true}, nil
	}
	return s.deps.DB.Maintain(ctx, store.Maintenance{
		OptimizeFTS:   action == "optimize" || action == "",
		Vacuum:        action == "vacuum",
		WALCheckpoint: action == "checkpoint" || action == "vacuum",
	})
}

func (s *Service) handleCLIFilter(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	enabled, hasVal, err := boolField(data, "enabled")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if hasVal {
		s.cliFilter = enabled
	} else {
		s.cliFilter = !s.cliFilter
	}
	cur := s.cliFilter
	s.mu.Unlock()
	return map[string]any{"ok": true, "enabled": cur}, nil
}

func (s *Service) handleReadDedup(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	enabled, hasVal, err := boolField(data, "enabled")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if hasVal {
		s.readDedup = enabled
	} else {
		s.readDedup = !s.readDedup
	}
	cur := s.readDedup
	s.mu.Unlock()
	return map[string]any{"ok": true, "enabled": cur}, nil
}

var (
	validUIThemeModes    = map[string]bool{"auto": true, "light": true, "mocha": true}
	validEffectiveThemes = map[string]bool{"light": true, "mocha": true}
	validUIPalettes      = map[string]bool{
		"macaron": true,
		"sakura":  true,
		"unit00":  true,
		"kairos":  true,
		"pandora": true,
		"echo3":   true,
		"candy":   true,
		"classic": true,
	}
)

func (s *Service) currentUIAppearance() store.UIAppearance {
	var app store.UIAppearance
	if s.deps.DB != nil {
		if existing, ok, err := store.GetMeta(s.deps.DB.Q, store.KeyUIAppearance()); err == nil && ok {
			app = existing
		}
	}
	if app.Theme == "" {
		app.Theme = "auto"
	}
	if app.Palette == "" {
		app.Palette = "macaron"
	}
	return app
}

func (s *Service) handleWatchdogAction(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "conversationId"); err != nil {
		return nil, err
	}
	action := strField(data, "action")
	if action == "" {
		return nil, badRequest("action is required")
	}

	ua := watchdog.UserAction{
		Kind:           watchdog.UserActionKind(action),
		ConversationID: identity.ConvID(strField(data, "conversationId")),
	}

	switch ua.Kind {
	case watchdog.ActionSetUIAppearance:
		if err := validateStringFields(data, "themeMode", "theme", "palette", "effectiveTheme"); err != nil {
			return nil, err
		}
		hasThemeMode := data["themeMode"] != nil
		hasTheme := data["theme"] != nil
		hasPalette := data["palette"] != nil
		if !hasThemeMode && !hasTheme && !hasPalette {
			return nil, badRequest("Expected at least one of 'themeMode' or 'palette'")
		}
		app := s.currentUIAppearance()
		if hasThemeMode {
			tm := strings.ToLower(strField(data, "themeMode"))
			if !validUIThemeModes[tm] {
				return nil, badRequest("Invalid 'themeMode' value: expected one of auto, light, mocha")
			}
			app.Theme = tm
		} else if hasTheme {
			tm := strings.ToLower(strField(data, "theme"))
			if !validUIThemeModes[tm] {
				return nil, badRequest("Invalid 'theme' value: expected one of auto, light, mocha")
			}
			app.Theme = tm
		}
		if hasPalette {
			pal := strings.ToLower(strField(data, "palette"))
			if !validUIPalettes[pal] {
				return nil, badRequest("Invalid 'palette' value: expected a supported palette")
			}
			app.Palette = pal
		}
		if data["effectiveTheme"] != nil {
			eff := strings.ToLower(strField(data, "effectiveTheme"))
			if !validEffectiveThemes[eff] {
				return nil, badRequest("Invalid 'effectiveTheme' value: expected 'light' or 'mocha'")
			}
		}
		ua.UIAppearance = &app
		if s.deps.Watchdog == nil {
			return map[string]any{
				"ok":     true,
				"action": action,
				"uiAppearance": map[string]any{
					"themeMode": app.Theme,
					"palette":   app.Palette,
					"source":    "sqlite",
				},
			}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, err
		}
		if s.deps.Popout != nil {
			eff := strings.ToLower(strField(data, "effectiveTheme"))
			if eff == "" && validEffectiveThemes[app.Theme] {
				eff = app.Theme
			}
			s.deps.Popout.SyncAppearance(eff, app.Palette, "", true)
		}
		return map[string]any{
			"ok": true,
			"uiAppearance": map[string]any{
				"themeMode": app.Theme,
				"palette":   app.Palette,
				"source":    "sqlite",
			},
		}, nil

	case watchdog.ActionSetUILang:
		if err := validateStringFields(data, "lang"); err != nil {
			return nil, err
		}
		lang := strings.ToLower(strField(data, "lang"))
		if lang != "zh" && lang != "en" {
			return nil, badRequest("Invalid 'lang' value: expected 'zh' or 'en'")
		}
		app := s.currentUIAppearance()
		app.Lang = lang
		ua.UIAppearance = &app
		if s.deps.Watchdog == nil {
			if s.deps.Popout != nil {
				s.deps.Popout.SyncAppearance("", "", lang, true)
			}
			return map[string]any{"ok": true, "action": action, "uiLang": lang}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, err
		}
		if s.deps.Popout != nil {
			s.deps.Popout.SyncAppearance("", "", lang, true)
		}
		return map[string]any{
			"ok":           true,
			"uiLang":       lang,
			"uiLangSource": "sqlite",
		}, nil

	case watchdog.ActionSetGlobalKA:
		if rawMax, exists := data["maxCount"]; exists {
			n, err := parseStrictKeepaliveInt(rawMax, 0, 20, "Invalid 'maxCount' value: expected integer between 0 and 20")
			if err != nil {
				return nil, err
			}
			ua.MaxCount = &n
		}
		if rawEnabled, exists := data["enabled"]; exists {
			if rawEnabled == nil {
				return nil, badRequest("Field 'enabled' must be a boolean")
			}
			en, _, err := boolField(data, "enabled")
			if err != nil {
				return nil, err
			}
			ua.Enabled = &en
		}
		if s.deps.Watchdog == nil {
			maxVal := 0
			if ua.MaxCount != nil {
				maxVal = *ua.MaxCount
			}
			return map[string]any{"ok": true, "action": action, "globalTtlKeepaliveMaxCount": maxVal}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, badRequest(err.Error())
		}
		snap := s.deps.Watchdog.Snapshot()
		return map[string]any{
			"ok":                         true,
			"action":                     action,
			"globalTtlKeepaliveMaxCount": snap.GlobalKeepaliveMax,
		}, nil

	case watchdog.ActionSetTTLKeepalive:
		rawConv := strField(data, "conversationId")
		if rawConv != "" && !isReservedIslandConvID(rawConv) && !isSafeConvIDValue(rawConv) {
			return nil, badRequest("Invalid 'conversationId' value")
		}
		if rawEnabled, exists := data["enabled"]; exists {
			if rawEnabled == nil {
				return nil, badRequest("Field 'enabled' must be a boolean")
			}
			en, _, err := boolField(data, "enabled")
			if err != nil {
				return nil, err
			}
			ua.Enabled = &en
		}
		if rawMax, exists := data["maxCount"]; exists {
			n, err := parseStrictKeepaliveInt(rawMax, 1, 20, "Invalid 'maxCount' value: expected integer between 1 and 20")
			if err != nil {
				return nil, err
			}
			ua.MaxCount = &n
		}
		if rawInterval, exists := data["intervalSec"]; exists {
			if rawInterval == nil {
				zero := 0
				ua.IntervalSec = &zero
			} else {
				n, err := parseStrictKeepaliveInterval(rawInterval)
				if err != nil {
					return nil, err
				}
				ua.IntervalSec = &n
			}
		}
		if fg, hasFg, err := boolField(data, "followGlobal"); err != nil {
			return nil, err
		} else if hasFg {
			ua.FollowGlobal = fg
		}
		if rc, hasRc, err := boolField(data, "resetCount"); err != nil {
			return nil, err
		} else if hasRc {
			ua.ResetCount = rc
		}
		if s.deps.Watchdog == nil {
			return map[string]any{"ok": true, "action": action, "conversationId": string(ua.ConversationID)}, nil
		}
		res, err := s.deps.Watchdog.Act(ctx, ua)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		ka := s.deps.Watchdog.KeepaliveInfo(res.ConversationID)
		return map[string]any{
			"ok":                      true,
			"action":                  action,
			"conversationId":          string(res.ConversationID),
			"isCustomOverride":        ka.IsCustomOverride,
			"ttlKeepaliveEnabled":     ka.Enabled,
			"ttlKeepaliveMaxCount":    ka.MaxCount,
			"ttlKeepaliveIntervalSec": ka.IntervalSec,
		}, nil
	}

	if s.deps.Watchdog == nil {
		return map[string]any{"ok": true, "action": action}, nil
	}
	return s.deps.Watchdog.Act(ctx, ua)
}

func parseStrictKeepaliveInt(raw any, minVal, maxVal int, errMsg string) (int, error) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, badRequest(errMsg)
		}
		n := int(v)
		if n < minVal || n > maxVal {
			return 0, badRequest(errMsg)
		}
		return n, nil
	case int:
		if v < minVal || v > maxVal {
			return 0, badRequest(errMsg)
		}
		return v, nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, badRequest(errMsg)
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < minVal || n > maxVal {
			return 0, badRequest(errMsg)
		}
		return n, nil
	default:
		return 0, badRequest(errMsg)
	}
}

func parseStrictKeepaliveInterval(raw any) (int, error) {
	const errMsg = "Invalid 'intervalSec' value: expected 0 (auto), integer between 60 and 3600, or null"
	n, err := parseStrictKeepaliveInt(raw, 0, 3600, errMsg)
	if err != nil {
		return 0, err
	}
	if n != 0 && n < 60 {
		return 0, badRequest(errMsg)
	}
	return n, nil
}

func (s *Service) handleRemoteNotify(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "channel", "webhook", "url"); err != nil {
		return nil, err
	}
	if strField(data, "action") == "test" {
		rn := notify.NewRemote(notify.RemoteConfig{
			Enabled: true,
			Channel: notify.Channel(strField(data, "channel")),
			URL:     strField(data, "url"),
		}, false)
		if err := rn.TestSend(ctx); err != nil {
			return nil, badRequest(err.Error())
		}
		return map[string]any{"ok": true, "tested": true}, nil
	}
	if s.deps.DB != nil {
		cfg := store.RemoteNotifyConfig{
			Enabled:   true,
			Channel:   strField(data, "channel"),
			Webhook:   strField(data, "webhook"),
			UpdatedTs: time.Now().UnixMilli(),
		}
		_ = store.SetMeta(s.deps.DB.Q, store.KeyRemoteNotifyConfig(), cfg)
	}
	return map[string]any{"ok": true}, nil
}

func (s *Service) handleStarPrompt(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "state", "action"); err != nil {
		return nil, err
	}
	state := strField(data, "state")
	if state == "" {
		state = strField(data, "action")
	}
	if state == "" {
		state = "dismissed"
	}
	if s.deps.DB != nil {
		_ = store.SetMeta(s.deps.DB.Q, store.KeyStarPrompt(), store.StarPromptState{
			State:     state,
			UpdatedTs: time.Now().UnixMilli(),
		})
	}
	return map[string]any{"ok": true, "state": state}, nil
}

func (s *Service) handlePopout(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "theme", "palette", "lang", "browser"); err != nil {
		return nil, err
	}
	if s.deps.Popout == nil {
		return PopoutStatus{OK: false, Error: "popout unavailable"}, nil
	}
	action := strings.ToLower(strField(data, "action"))
	var enabledPtr *bool
	switch action {
	case "setalwaysontop", "setshowquota", "sethostonly", "setautolaunch":
		en, hasEn, err := strictBoolField(data, "enabled")
		if err != nil {
			return nil, err
		}
		if !hasEn {
			return nil, badRequest("Field 'enabled' must be a boolean")
		}
		enabledPtr = &en
	}
	var pinPtr *bool
	if v, ok, err := boolField(data, "alwaysOnTop"); err != nil {
		return nil, err
	} else if ok {
		pinPtr = &v
	}
	res := s.deps.Popout.Handle(ctx, PopoutRequest{
		Action:      strField(data, "action"),
		Enabled:     enabledPtr,
		AlwaysOnTop: pinPtr,
		Theme:       strField(data, "theme"),
		Palette:     strField(data, "palette"),
		Lang:        strField(data, "lang"),
		Browser:     strField(data, "browser"),
	})
	if !res.OK {
		return nil, badRequest(res.Error)
	}
	return res, nil
}

func (s *Service) handleAutoUpdate(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source"); err != nil {
		return nil, err
	}
	enabled, _, err := boolField(data, "enabled")
	if err != nil {
		return nil, err
	}
	if s.deps.DB != nil {
		_ = store.SetMeta(s.deps.DB.Q, store.KeyAutoUpdateState(), store.AutoUpdateState{
			LastCheckTs: time.Now().UnixMilli(),
			Status:      fmt.Sprintf("enabled=%v", enabled),
		})
	}
	return map[string]any{"ok": true, "enabled": enabled}, nil
}

func (s *Service) handleUpdate(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source", "version"); err != nil {
		return nil, err
	}
	if s.deps.Update == nil {
		return map[string]any{"ok": false, "error": "updater unavailable"}, nil
	}
	rel, err := s.deps.Update.Check(ctx, update.Source(strField(data, "source")))
	if err != nil {
		return nil, err
	}
	if err := s.deps.Update.Apply(ctx, rel); err != nil {
		return nil, err
	}
	if s.deps.OnRestart != nil {
		s.deps.OnRestart()
	}
	return map[string]any{"ok": true, "updated": true, "version": rel.Version}, nil
}
