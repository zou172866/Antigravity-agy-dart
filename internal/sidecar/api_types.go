package sidecar

import (
	"context"
	"net/http"

	"agy-dart/internal/handoff"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
)

type UIPalette string
type UIThemeMode string
type EffectiveTheme string
type UILocale string
type PopoutAction string
type SearchScope string

type EnumRegistry struct {
	UIPalettes           []string
	UIThemeModes         []string
	EffectiveThemes      []string
	UILocales            []string
	LeasePhases          []string
	LeaseSeverities      []string
	WatchdogActions      []string
	PopoutActions        []string
	RemoteNotifyChannels []string
	UpdateSources        []string
	SearchScopes         []string
	PurgeScopes          []string
}

func EnumValues() EnumRegistry {
	return EnumRegistry{
		UIPalettes: []string{
			"macaron",
			"sakura",
			"unit00",
			"kairos",
			"pandora",
			"echo3",
			"candy",
			"classic",
		},
		UIThemeModes: []string{
			"auto",
			"light",
			"mocha",
		},
		EffectiveThemes: []string{
			"light",
			"mocha",
		},
		UILocales: []string{
			"zh",
			"en",
		},
		LeasePhases: []string{
			lease.Idle.String(),
			lease.LLMInflight.String(),
			lease.ToolRunning.String(),
			lease.SubagentBG.String(),
		},
		LeaseSeverities: []string{
			lease.SeverityIdle.String(),
			lease.SeverityActive.String(),
			lease.SeveritySuspect.String(),
			lease.SeverityStalled.String(),
			lease.SeveritySnoozed.String(),
		},
		WatchdogActions: []string{
			string(watchdog.ActionSnooze),
			string(watchdog.ActionMarkIdle),
			string(watchdog.ActionClearAllActive),
			string(watchdog.ActionManualKeepalive),
			string(watchdog.ActionSetConvKeepalive),
			string(watchdog.ActionSetTTLKeepalive),
			string(watchdog.ActionResetTTLKeepalive),
			string(watchdog.ActionResetTTLKeepaliveOverride),
			string(watchdog.ActionSetGlobalKA),
			string(watchdog.ActionSetDesktopNotify),
			string(watchdog.ActionSetTTLDesktopNotify),
			string(watchdog.ActionSetSafetyDesktopNotify),
			string(watchdog.ActionSetUIAppearance),
			string(watchdog.ActionSetUILang),
			string(watchdog.ActionFocus),
		},
		PopoutActions: []string{
			"status",
			"pin",
			"setAlwaysOnTop",
			"setShowQuota",
			"setHostOnly",
			"setAutoLaunch",
			"theme",
			"setTheme",
			"close",
			"open",
		},
		RemoteNotifyChannels: []string{
			string(notify.ChannelWebhook),
			string(notify.ChannelTelegram),
			string(notify.ChannelFeishu),
			string(notify.ChannelDingTalk),
			string(notify.ChannelBark),
			string(notify.ChannelNtfy),
		},
		UpdateSources: []string{
			string(update.SourceAuto),
			string(update.SourceOfficial),
			string(update.SourceCN),
		},
		SearchScopes: []string{
			"conversation",
			"app",
			"lifetime",
			"all",
			"session",
		},
		PurgeScopes: []string{
			string(store.PurgeSession),
			string(store.PurgeWorktree),
			string(store.PurgeAll),
			string(store.PurgeStale),
			string(store.PurgeApp),
		},
	}
}

func stringSet(vals []string) map[string]bool {
	out := make(map[string]bool, len(vals))
	for _, v := range vals {
		out[v] = true
	}
	return out
}

// --- Error envelopes ---

type ApiBadRequestError struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type ApiPlainError struct {
	Error string `json:"error"`
}

// --- Shared Request DTOs ---

type EmptyRequest struct{}

type SessionScopeRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
}

type ScopedSessionRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
	Cwd            string      `json:"cwd,omitempty"`
}

type CLIStatsRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
	Days           *int        `json:"days,omitempty"`
}

type HostSendMessageRequest struct {
	ConversationID string `json:"conversationId"`
	Message        string `json:"message"`
	Title          string `json:"title,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
}

type HostNewConversationRequest struct {
	Message   string `json:"message,omitempty"`
	Model     string `json:"model,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
}

type HostGetMetadataRequest struct {
	ConversationID string `json:"conversationId"`
}

type SourceChunksRequest struct {
	Ord            int         `json:"ord,omitempty"`
	SourceID       string      `json:"sourceId"`
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
}

type LocalizedTextDTO struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

type HandoffRequest struct {
	Scope                 SearchScope `json:"scope,omitempty"`
	ConversationID        string      `json:"conversationId,omitempty"`
	SessionID             string      `json:"sessionId,omitempty"`
	Cwd                   string      `json:"cwd,omitempty"`
	Mode                  string      `json:"mode,omitempty"`
	ConversationConfirmed *bool       `json:"conversationConfirmed,omitempty"`
	Confirmed             *bool       `json:"confirmed,omitempty"`
	IncludeHandoffPrompt  *bool       `json:"includeHandoffPrompt,omitempty"`
	FromSidecarHost       *bool       `json:"fromSidecarHost,omitempty"`
	IncludeSafety         *bool       `json:"includeSafety,omitempty"`
	ForCopy               *bool       `json:"forCopy,omitempty"`
}

type SafetyAuditRequest struct {
	Cwd string `json:"cwd,omitempty"`
}

type IslandStateRequest struct {
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
	Scope          SearchScope `json:"scope,omitempty"`
	AutoFollow     *bool       `json:"autoFollow,omitempty"`
}

type SearchRequest struct {
	Query          string      `json:"query,omitempty"`
	Queries        []string    `json:"queries,omitempty"`
	SourceID       string      `json:"sourceId,omitempty"`
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
}

type VersionRequest struct {
	Source update.Source `json:"source,omitempty"`
	Mode   string        `json:"mode,omitempty"`
	Lang   UILocale      `json:"lang,omitempty"`
	Force  *bool         `json:"force,omitempty"`
	Fresh  *bool         `json:"fresh,omitempty"`
}

type MemoryMigrateRequest struct {
	SessionID   string `json:"sessionId"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Confirm     bool   `json:"confirm"`
}

type QuotaRequest struct {
	Refresh *bool `json:"refresh,omitempty"`
}

type CutoffRequest struct {
	CutoffBytes    float64     `json:"cutoffBytes"`
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	SessionID      string      `json:"sessionId,omitempty"`
}

type ExemptionsRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	Action         string      `json:"action,omitempty"`
	Ext            string      `json:"ext,omitempty"`
}

type ToggleActiveRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	Paused         *bool       `json:"paused,omitempty"`
}

type PurgeRequest struct {
	Scope          string `json:"scope,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	Worktree       string `json:"worktree,omitempty"`
}

type MaintenanceRequest struct {
	Action          string      `json:"action,omitempty"`
	Theme           UIThemeMode `json:"theme,omitempty"`
	Palette         UIPalette   `json:"palette,omitempty"`
	Lang            UILocale    `json:"lang,omitempty"`
	HandoffGreeting string      `json:"handoffGreeting,omitempty"`
}

type ToggleEnabledRequest struct {
	Scope          SearchScope `json:"scope,omitempty"`
	ConversationID string      `json:"conversationId,omitempty"`
	Enabled        *bool       `json:"enabled,omitempty"`
}

type WatchdogActionRequest struct {
	Action          watchdog.UserActionKind `json:"action"`
	ConversationID  string                  `json:"conversationId,omitempty"`
	SnoozeSec       *int                    `json:"snoozeSec,omitempty"`
	ThemeMode       UIThemeMode             `json:"themeMode,omitempty"`
	Theme           UIThemeMode             `json:"theme,omitempty"`
	Palette         UIPalette               `json:"palette,omitempty"`
	EffectiveTheme  EffectiveTheme          `json:"effectiveTheme,omitempty"`
	Lang            UILocale                `json:"lang,omitempty"`
	HandoffGreeting string                  `json:"handoffGreeting,omitempty"`
	Enabled         *bool                   `json:"enabled,omitempty"`
	MaxCount        *int                    `json:"maxCount,omitempty"`
	IntervalSec     *int                    `json:"intervalSec,omitempty"`
	FollowGlobal    *bool                   `json:"followGlobal,omitempty"`
	ResetCount      *bool                   `json:"resetCount,omitempty"`
}

type RemoteNotifyRequest struct {
	Action  string         `json:"action,omitempty"`
	Channel notify.Channel `json:"channel,omitempty"`
	Webhook string         `json:"webhook,omitempty"`
	URL     string         `json:"url,omitempty"`
}

type StarPromptRequest struct {
	State  string `json:"state,omitempty"`
	Action string `json:"action,omitempty"`
}

type AutoUpdateRequest struct {
	Source  update.Source `json:"source,omitempty"`
	Enabled *bool         `json:"enabled,omitempty"`
}

type UpdateRequest struct {
	Source  update.Source `json:"source,omitempty"`
	Version string        `json:"version,omitempty"`
}

// --- Response DTOs ---

type OkResponse struct {
	OK bool `json:"ok"`
}

type HostNewConversationResponse struct {
	OK             bool   `json:"ok"`
	ConversationID string `json:"conversationId"`
}

// The desktop preload expects the Agent API envelope. Keep the original
// flat fields alongside it for clients of the Go dashboard.
type HostMetadataResponse struct {
	ConversationMetadata HostMetadataEvent `json:"conversationMetadata"`
}

type HostMetadataEvent struct {
	ConversationID string              `json:"conversationId"`
	Metadata       HostProjectMetadata `json:"metadata"`
	Annotations    HostAnnotations     `json:"annotations"`
	RunState       string              `json:"runState,omitempty"`
}

type HostProjectMetadata struct {
	ProjectID            string `json:"projectId,omitempty"`
	ParentConversationID string `json:"parentConversationId,omitempty"`
	RootConversationID   string `json:"rootConversationId,omitempty"`
}

type HostAnnotations struct {
	Title    string `json:"title"`
	Archived bool   `json:"archived"`
}

type HostConversationMetaDTO struct {
	Response HostMetadataResponse `json:"response"`

	ID                   string `json:"id"`
	Title                string `json:"title"`
	ProjectID            string `json:"projectId"`
	ParentConversationID string `json:"parentConversationId"`
	RootConversationID   string `json:"rootConversationId"`
	IsBattleMode         bool   `json:"isBattleMode"`
	IsSubagent           bool   `json:"isSubagent"`
	Archived             bool   `json:"archived"`
	RunState             string `json:"runState"`
	IsRunning            bool   `json:"isRunning"`
	IsCancelling         bool   `json:"isCancelling"`
	UpdateTime           string `json:"updateTime"`
}

func hostConversationMetaFromDomain(m hostapi.ConversationMeta) HostConversationMetaDTO {
	return HostConversationMetaDTO{
		Response: HostMetadataResponse{ConversationMetadata: HostMetadataEvent{
			ConversationID: string(m.ID),
			Metadata: HostProjectMetadata{
				ProjectID:            m.ProjectID,
				ParentConversationID: string(m.ParentConversationID),
				RootConversationID:   string(m.RootConversationID),
			},
			Annotations: HostAnnotations{Title: m.Title, Archived: m.Archived},
			RunState:    m.RunState,
		}},
		ID:                   string(m.ID),
		Title:                m.Title,
		ProjectID:            m.ProjectID,
		ParentConversationID: string(m.ParentConversationID),
		RootConversationID:   string(m.RootConversationID),
		IsBattleMode:         m.IsBattleMode,
		IsSubagent:           m.IsSubagent,
		Archived:             m.Archived,
		RunState:             m.RunState,
		IsRunning:            m.IsRunning,
		IsCancelling:         m.IsCancelling,
		UpdateTime:           m.UpdateTime,
	}
}

type MemoryMigration struct {
	SessionID   string `json:"sessionId"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Blocked     bool   `json:"blocked"`
}

type CLIStatsResponse struct {
	OK        bool                 `json:"ok"`
	Scope     string               `json:"scope"`
	SessionID string               `json:"sessionId"`
	Report    store.CLIStatsReport `json:"report"`
}

type StatsResponse struct {
	MemoryMigration     *MemoryMigration   `json:"memoryMigration,omitempty"`
	CutoffBytes         int                `json:"cutoffBytes"`
	CustomExtensions    []string           `json:"customExtensions"`
	ActiveCategories    []string           `json:"activeCategories"`
	AutoUpdateEnabled   bool               `json:"autoUpdateEnabled"`
	AutoUpdateAvailable bool               `json:"autoUpdateAvailable"`
	OK                  bool               `json:"ok"`
	Scope               string             `json:"scope"`
	SessionID           string             `json:"sessionId"`
	Version             string             `json:"version"`
	Stats               store.DBStats      `json:"stats"`
	FeatureROI          store.ROIReport    `json:"featureRoi"`
	NetROI              store.NetROIReport `json:"netRoi"`
	Quota               quota.Snapshot     `json:"quota"`
	Paused              bool               `json:"paused"`
	CLIFilter           bool               `json:"cliFilter"`
	ReadDedup           bool               `json:"readDedup"`
}

type DoctorResponse struct {
	OK        bool             `json:"ok"`
	Version   string           `json:"version"`
	Doctor    store.DoctorInfo `json:"doctor"`
	Config    map[string]any   `json:"config"`
	ConfigErr string           `json:"configErr"`
}

type ResumeResponse struct {
	OK                bool                     `json:"ok"`
	SessionID         string                   `json:"sessionId"`
	SessionCheckpoint *store.SessionCheckpoint `json:"sessionCheckpoint"`
	RecentSources     []store.SourceSummary    `json:"recentSources"`
	RecentEvents      []store.EventRow         `json:"recentEvents"`
}

type SourceChunksResponse struct {
	ChunkCount int           `json:"chunkCount"`
	HasNext    bool          `json:"hasNext"`
	EndOrd     int           `json:"endOrd"`
	OK         bool          `json:"ok"`
	SourceID   string        `json:"sourceId"`
	Chunks     []store.Chunk `json:"chunks"`
}

type CacheDiagModelProfile struct {
	WindowTokens int `json:"windowTokens"`
}

type TranscriptSamplingDTO struct {
	Mode          string `json:"mode"`
	IsTailSampled bool   `json:"isTailSampled"`
	SourceBytes   int64  `json:"sourceBytes"`
	RetainedSteps int    `json:"retainedSteps"`
	DroppedSteps  int    `json:"droppedSteps"`
}

type CacheDiagTurnDTO struct {
	CacheHitPct float64 `json:"cacheHitPct"`
	Busted      bool    `json:"busted"`
}

type CacheDiagResponse struct {
	OK                   bool                    `json:"ok"`
	SessionID            string                  `json:"sessionId"`
	CacheTTLSec          int                     `json:"cacheTtlSec"`
	EstimatedTTLSec      int                     `json:"estimatedTtlSec"`
	Watermark            string                  `json:"watermark"`
	ModelProfile         CacheDiagModelProfile   `json:"modelProfile"`
	TranscriptFound      bool                    `json:"transcriptFound,omitempty"`
	TurnsWithUsage       int                     `json:"turnsWithUsage,omitempty"`
	IdleSec              *int                    `json:"idleSec,omitempty"`
	CacheHitRatePct      *float64                `json:"cacheHitRatePct,omitempty"`
	BustCount            *int                    `json:"bustCount,omitempty"`
	RePrefillWasteTokens *int                    `json:"rePrefillWasteTokens,omitempty"`
	LatestBustReason     string                  `json:"latestBustReason,omitempty"`
	RecentTurns          []CacheDiagTurnDTO      `json:"recentTurns,omitempty"`
	CompositionBreakdown map[string]int          `json:"compositionBreakdown,omitempty"`
	CheckStatus          *transcript.CheckStatus `json:"checkStatus,omitempty"`
	TranscriptSampling   *TranscriptSamplingDTO  `json:"transcriptSampling,omitempty"`
}

type HandoffStallContextDTO struct {
	Severity          string   `json:"severity"`
	Phase             string   `json:"phase"`
	Subphase          string   `json:"subphase"`
	SilentSec         float64  `json:"silentSec"`
	ThresholdSec      float64  `json:"thresholdSec"`
	ContextTokens     int      `json:"contextTokens"`
	Model             string   `json:"model"`
	CauseID           string   `json:"causeId"`
	CauseLabel        string   `json:"causeLabel"`
	ActiveTool        string   `json:"activeTool"`
	LastCompletedTool string   `json:"lastCompletedTool"`
	ActiveToolSummary string   `json:"activeToolSummary"`
	LastUserInput     string   `json:"lastUserInput"`
	Tips              []string `json:"tips"`
}

type HandoffBriefDTO struct {
	SessionID       string                  `json:"sessionId"`
	Workspace       string                  `json:"workspace"`
	Branch          string                  `json:"branch"`
	GitDiffStat     string                  `json:"gitDiffStat"`
	StallContext    *HandoffStallContextDTO `json:"stallContext"`
	Checkpoint      store.SessionCheckpoint `json:"checkpoint"`
	RecentSources   []store.SourceSummary   `json:"recentSources"`
	UserConstraints []string                `json:"userConstraints"`
	OpenTasks       []string                `json:"openTasks"`
	Summary         string                  `json:"summary"`
	Markdown        string                  `json:"markdown"`
	RedactedSecrets int                     `json:"redactedSecrets"`
	Truncated       bool                    `json:"truncated"`
}

// nonNilSlice ensures empty lists encode as [] in dashboard responses.
func nonNilSlice[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func handoffBriefFromDomain(b handoff.Brief) HandoffBriefDTO {
	cp := store.RedactSessionCheckpoint(b.Checkpoint)
	cp.ModifiedFiles = nonNilSlice(cp.ModifiedFiles)
	var stall *HandoffStallContextDTO
	if b.StallContext != nil {
		stall = &HandoffStallContextDTO{
			Severity:          b.StallContext.Severity,
			Phase:             b.StallContext.Phase,
			Subphase:          b.StallContext.Subphase,
			SilentSec:         b.StallContext.SilentSec,
			ThresholdSec:      b.StallContext.ThresholdSec,
			ContextTokens:     b.StallContext.ContextTokens,
			Model:             b.StallContext.Model,
			CauseID:           b.StallContext.CauseID,
			CauseLabel:        b.StallContext.CauseLabel,
			ActiveTool:        b.StallContext.ActiveTool,
			LastCompletedTool: b.StallContext.LastCompletedTool,
			ActiveToolSummary: b.StallContext.ActiveToolSummary,
			LastUserInput:     b.StallContext.LastUserInput,
			Tips:              nonNilSlice(b.StallContext.Tips),
		}
	}
	return HandoffBriefDTO{
		SessionID:       b.SessionID,
		Workspace:       b.Workspace,
		Branch:          b.Branch,
		GitDiffStat:     b.GitDiffStat,
		StallContext:    stall,
		Checkpoint:      cp,
		RecentSources:   nonNilSlice(b.RecentSources),
		UserConstraints: nonNilSlice(b.UserConstraints),
		OpenTasks:       nonNilSlice(b.OpenTasks),
		Summary:         b.Summary,
		Markdown:        b.Markdown,
		RedactedSecrets: b.RedactedSecrets,
		Truncated:       b.Truncated,
	}
}

type HandoffResponse struct {
	OK                     bool                   `json:"ok"`
	Scope                  string                 `json:"scope"`
	ConversationID         string                 `json:"conversationId"`
	SessionID              string                 `json:"sessionId"`
	Mode                   string                 `json:"mode"`
	Markdown               string                 `json:"markdown"`
	Summary                string                 `json:"summary"`
	Bytes                  int                    `json:"bytes"`
	Truncated              bool                   `json:"truncated"`
	CompactCommand         *LocalizedTextDTO      `json:"compactCommand,omitempty"`
	ConfirmedConversation  *bool                  `json:"confirmedConversation,omitempty"`
	SecretRedactionEnabled *bool                  `json:"secretRedactionEnabled,omitempty"`
	Anchors                *handoff.PromptAnchors `json:"anchors,omitempty"`
	SampledAt              string                 `json:"sampledAt,omitempty"`
	HandoffPrompt          *LocalizedTextDTO      `json:"handoffPrompt,omitempty"`
	Brief                  HandoffBriefDTO        `json:"brief"`
}

type WatchdogResponse struct {
	TaskLogAlert                  *TaskLogAlert            `json:"taskLogAlert,omitempty"`
	OK                            bool                     `json:"ok"`
	Enabled                       bool                     `json:"enabled"`
	DesktopNotifyEnabled          *bool                    `json:"desktopNotifyEnabled,omitempty"`
	TTLDesktopNotifyEnabled       *bool                    `json:"ttlDesktopNotifyEnabled,omitempty"`
	LastTickTs                    *int64                   `json:"lastTickTs,omitempty"`
	KeepaliveBusy                 *bool                    `json:"keepaliveBusy,omitempty"`
	GlobalTtlKeepaliveMaxCount    *int                     `json:"globalTtlKeepaliveMaxCount,omitempty"`
	GlobalTtlKeepaliveIntervalSec *int                     `json:"globalTtlKeepaliveIntervalSec,omitempty"`
	Sessions                      []watchdog.SessionStatus `json:"sessions"`
}

type SafetyLogCursorDTO struct {
	Offset      int64 `json:"offset"`
	Size        int64 `json:"size"`
	ModTimeUnix int64 `json:"modTimeUnix"`
}

type SafetyAuditDTO struct {
	Status                  string             `json:"status"`
	ParseStatus             string             `json:"parseStatus"`
	RecognizedLines         int                `json:"recognizedLines"`
	OversizedLinesSkipped   int                `json:"oversizedLinesSkipped"`
	BytesScanned            int64              `json:"bytesScanned"`
	TruncatedRestart        bool               `json:"truncatedRestart"`
	Stage1Total             int                `json:"stage1Total"`
	PrecheckCalls           int                `json:"precheckCalls"`
	HeavyCalls              int                `json:"heavyCalls"`
	HeavyCharsTotal         int64              `json:"heavyCharsTotal"`
	RateLimit429Count       int                `json:"rateLimit429Count"`
	FallbackEscalationCount int                `json:"fallbackEscalationCount"`
	NextCursor              SafetyLogCursorDTO `json:"nextCursor"`
}

func safetyAuditFromDomain(r transcript.SafetyAuditResult) SafetyAuditDTO {
	return SafetyAuditDTO{
		Status:                  r.Status,
		ParseStatus:             string(r.ParseStatus),
		RecognizedLines:         r.RecognizedLines,
		OversizedLinesSkipped:   r.OversizedLinesSkipped,
		BytesScanned:            r.BytesScanned,
		TruncatedRestart:        r.TruncatedRestart,
		Stage1Total:             r.Stage1Total,
		PrecheckCalls:           r.PrecheckCalls,
		HeavyCalls:              r.HeavyCalls,
		HeavyCharsTotal:         r.HeavyCharsTotal,
		RateLimit429Count:       r.RateLimit429Count,
		FallbackEscalationCount: r.FallbackEscalationCount,
		NextCursor: SafetyLogCursorDTO{
			Offset:      r.NextCursor.Offset,
			Size:        r.NextCursor.Size,
			ModTimeUnix: r.NextCursor.ModTimeUnix,
		},
	}
}

type SafetyAuditResponse struct {
	OK                   bool           `json:"ok"`
	Status               string         `json:"status"`
	DesktopNotifyEnabled *bool          `json:"desktopNotifyEnabled,omitempty"`
	Audit                SafetyAuditDTO `json:"audit"`
}

type IslandKeepaliveDTO struct {
	Enabled     bool `json:"enabled"`
	UsedCount   int  `json:"usedCount"`
	MaxCount    int  `json:"maxCount"`
	IntervalSec *int `json:"intervalSec,omitempty"`
}

type IslandSnapshotResponse struct {
	OK                      bool                     `json:"ok"`
	Status                  PopoutStatus             `json:"status"`
	AutoFollow              bool                     `json:"autoFollow"`
	ActiveConversationID    string                   `json:"activeConversationId"`
	ActiveConversationTitle string                   `json:"activeConversationTitle"`
	ActivePhase             lease.Phase              `json:"activePhase"`
	IsBusy                  bool                     `json:"isBusy"`
	HasUsage                bool                     `json:"hasUsage"`
	ContextTokens           int                      `json:"contextTokens"`
	WindowTokens            int                      `json:"windowTokens"`
	ContextPct              int                      `json:"contextPct"`
	Watermark               string                   `json:"watermark"`
	TTLRemainingSec         int                      `json:"ttlRemainingSec"`
	TTLMaxSec               int                      `json:"ttlMaxSec"`
	Keepalive               IslandKeepaliveDTO       `json:"keepalive"`
	Quota                   quota.Snapshot           `json:"quota"`
	Sessions                []watchdog.SessionStatus `json:"sessions"`
}

type SearchResponse struct {
	OK                   bool        `json:"ok"`
	Hits                 []store.Hit `json:"hits"`
	TotalMatches         int         `json:"totalMatches"`
	Returned             int         `json:"returned"`
	Offset               int         `json:"offset"`
	Limit                int         `json:"limit"`
	HasTruncatedSnippets bool        `json:"hasTruncatedSnippets"`
	TruncatedHits        []bool      `json:"truncatedHits"`
}

type VersionStatusResponse struct {
	OK             bool            `json:"ok"`
	Status         string          `json:"status"`
	CurrentVersion string          `json:"currentVersion"`
	LatestVersion  *string         `json:"latestVersion,omitempty"`
	ReleaseTag     string          `json:"releaseTag,omitempty"`
	ReleaseURL     string          `json:"releaseUrl,omitempty"`
	Release        *update.Release `json:"release,omitempty"`
	State          update.State    `json:"state"`
}

type VersionErrorResponse struct {
	OK             bool         `json:"ok"`
	Status         string       `json:"status"`
	CurrentVersion string       `json:"currentVersion"`
	Reason         string       `json:"reason"`
	Error          string       `json:"error"`
	State          update.State `json:"state"`
}

type QuotaDisabledResponse struct {
	OK      bool `json:"ok"`
	Enabled bool `json:"enabled"`
}

type QuotaSnapshotResponse struct {
	OK    bool           `json:"ok"`
	Quota quota.Snapshot `json:"quota"`
}

type CutoffResponse struct {
	OK          bool `json:"ok"`
	CutoffBytes int  `json:"cutoffBytes"`
}

type ExemptionsResponse struct {
	OK               bool     `json:"ok"`
	Exemptions       []string `json:"exemptions"`
	ActiveCategories []string `json:"activeCategories,omitempty"`
}

type ToggleActiveResponse struct {
	OK     bool `json:"ok"`
	Paused bool `json:"paused"`
}

type MaintenanceUIAppearanceResponse struct {
	OK         bool               `json:"ok"`
	Appearance store.UIAppearance `json:"appearance"`
}

type ToggleEnabledResponse struct {
	OK      bool `json:"ok"`
	Enabled bool `json:"enabled"`
}

type UIAppearancePayload struct {
	ThemeMode       string `json:"themeMode"`
	Palette         string `json:"palette"`
	HandoffGreeting string `json:"handoffGreeting,omitempty"`
	Source          string `json:"source"`
}

type WatchdogUIAppearanceResponse struct {
	OK           bool                `json:"ok"`
	Action       string              `json:"action,omitempty"`
	UIAppearance UIAppearancePayload `json:"uiAppearance"`
}

type WatchdogUILangResponse struct {
	OK           bool     `json:"ok"`
	Action       string   `json:"action,omitempty"`
	UILang       UILocale `json:"uiLang"`
	UILangSource string   `json:"uiLangSource,omitempty"`
}

type WatchdogGlobalKeepaliveResponse struct {
	OK                            bool   `json:"ok"`
	Action                        string `json:"action"`
	GlobalTtlKeepaliveMaxCount    int    `json:"globalTtlKeepaliveMaxCount"`
	GlobalTtlKeepaliveIntervalSec *int   `json:"globalTtlKeepaliveIntervalSec,omitempty"`
}

type WatchdogKeepaliveResponse struct {
	OK                      bool   `json:"ok"`
	Action                  string `json:"action"`
	ConversationID          string `json:"conversationId"`
	IsCustomOverride        *bool  `json:"isCustomOverride,omitempty"`
	TTLKeepaliveEnabled     *bool  `json:"ttlKeepaliveEnabled,omitempty"`
	TTLKeepaliveMaxCount    *int   `json:"ttlKeepaliveMaxCount,omitempty"`
	TTLKeepaliveIntervalSec *int   `json:"ttlKeepaliveIntervalSec,omitempty"`
}

type WatchdogFallbackActionResponse struct {
	OK     bool   `json:"ok"`
	Action string `json:"action"`
}

type RemoteNotifyResponse struct {
	OK     bool  `json:"ok"`
	Tested *bool `json:"tested,omitempty"`
}

type StarPromptResponse struct {
	OK    bool   `json:"ok"`
	State string `json:"state"`
}

type UpdateAppliedResponse struct {
	OK      bool   `json:"ok"`
	Updated bool   `json:"updated"`
	Version string `json:"version"`
}

type UpdateUnavailableResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// --- Endpoint & Overload Registry ---

type EndpointSpec struct {
	Path             string
	Kind             Kind
	Request          any
	Response         any
	ResponseUnion    string
	ResponseVariants []any
	jsonHandler      func(*Service, context.Context, *http.Request, map[string]any) (any, error)
	rawHandler       func(*Service, context.Context, http.ResponseWriter, *http.Request, Front)
}

type OverloadEntry struct {
	Key      string
	Request  any
	Variants []any
}

type OverloadGroup struct {
	Name    string
	Entries []OverloadEntry
}

func EndpointRegistry() []EndpointSpec {
	return []EndpointSpec{
		{Path: "/_sidecar/send-message", Kind: KindHostRPC, Request: HostSendMessageRequest{}, Response: OkResponse{}, jsonHandler: (*Service).handleHostSendMessage},
		{Path: "/_sidecar/new-conversation", Kind: KindHostRPC, Request: HostNewConversationRequest{}, Response: HostNewConversationResponse{}, jsonHandler: (*Service).handleHostNewConversation},
		{Path: "/_sidecar/get-conversation-metadata", Kind: KindHostRPC, Request: HostGetMetadataRequest{}, Response: HostConversationMetaDTO{}, jsonHandler: (*Service).handleHostGetMetadata},

		{Path: "/api/island-stream", Kind: KindStream, Request: IslandStateRequest{}, Response: IslandSnapshotResponse{}, rawHandler: (*Service).handleIslandStream},

		{Path: "/api/stats", Kind: KindRead, Request: ScopedSessionRequest{}, Response: StatsResponse{}, jsonHandler: (*Service).handleStats},
		{Path: "/api/cli-stats", Kind: KindRead, Request: CLIStatsRequest{}, Response: CLIStatsResponse{}, jsonHandler: (*Service).handleCLIStats},
		{Path: "/api/doctor", Kind: KindRead, Request: EmptyRequest{}, Response: DoctorResponse{}, jsonHandler: (*Service).handleDoctor},
		{Path: "/api/resume", Kind: KindRead, Request: ScopedSessionRequest{}, Response: ResumeResponse{}, jsonHandler: (*Service).handleResume},
		{Path: "/api/source-chunks", Kind: KindRead, Request: SourceChunksRequest{}, Response: SourceChunksResponse{}, jsonHandler: (*Service).handleSourceChunks},
		{Path: "/api/cache-diag", Kind: KindRead, Request: SessionScopeRequest{}, Response: CacheDiagResponse{}, jsonHandler: (*Service).handleCacheDiag},
		{Path: "/api/kv", Kind: KindRead, Request: SessionScopeRequest{}, Response: CacheDiagResponse{}, jsonHandler: (*Service).handleCacheDiag},
		{Path: "/api/handoff", Kind: KindRead, Request: HandoffRequest{}, Response: HandoffResponse{}, jsonHandler: (*Service).handleHandoff},
		{Path: "/api/watchdog", Kind: KindRead, Request: SessionScopeRequest{}, Response: WatchdogResponse{}, jsonHandler: (*Service).handleWatchdog},
		{Path: "/api/safety-audit", Kind: KindRead, Request: SafetyAuditRequest{}, Response: SafetyAuditResponse{}, jsonHandler: (*Service).handleSafetyAudit},
		{Path: "/api/island-state", Kind: KindRead, Request: IslandStateRequest{}, Response: IslandSnapshotResponse{}, jsonHandler: (*Service).handleIslandState},

		{Path: "/api/search", Kind: KindMutate, Request: SearchRequest{}, Response: SearchResponse{}, jsonHandler: (*Service).handleSearch},
		{
			Path:             "/api/version",
			Kind:             KindMutate,
			Request:          VersionRequest{},
			ResponseUnion:    "VersionResponse",
			ResponseVariants: []any{VersionStatusResponse{}, VersionErrorResponse{}},
			jsonHandler:      (*Service).handleVersion,
		},
		{
			Path:             "/api/quota",
			Kind:             KindMutate,
			Request:          QuotaRequest{},
			ResponseUnion:    "QuotaResponse",
			ResponseVariants: []any{QuotaDisabledResponse{}, QuotaSnapshotResponse{}},
			jsonHandler:      (*Service).handleQuota,
		},
		{Path: "/api/memory-migrate", Kind: KindMutate, Request: MemoryMigrateRequest{}, Response: OkResponse{}, jsonHandler: (*Service).handleMemoryMigrate},
		{Path: "/api/cutoff", Kind: KindMutate, Request: CutoffRequest{}, Response: CutoffResponse{}, jsonHandler: (*Service).handleCutoff},
		{Path: "/api/exemptions", Kind: KindMutate, Request: ExemptionsRequest{}, Response: ExemptionsResponse{}, jsonHandler: (*Service).handleExemptions},
		{Path: "/api/toggle-active", Kind: KindMutate, Request: ToggleActiveRequest{}, Response: ToggleActiveResponse{}, jsonHandler: (*Service).handleToggleActive},
		{Path: "/api/paused", Kind: KindMutate, Request: ToggleActiveRequest{}, Response: ToggleActiveResponse{}, jsonHandler: (*Service).handleToggleActive},
		{Path: "/api/purge", Kind: KindMutate, Request: PurgeRequest{}, Response: store.PurgeResult{}, jsonHandler: (*Service).handlePurge},
		{
			Path:             "/api/maintenance",
			Kind:             KindMutate,
			Request:          MaintenanceRequest{},
			ResponseUnion:    "MaintenanceResponse",
			ResponseVariants: []any{MaintenanceUIAppearanceResponse{}, store.MaintenanceResult{}},
			jsonHandler:      (*Service).handleMaintenance,
		},
		{Path: "/api/cli-filter", Kind: KindMutate, Request: ToggleEnabledRequest{}, Response: ToggleEnabledResponse{}, jsonHandler: (*Service).handleCLIFilter},
		{Path: "/api/read-dedup", Kind: KindMutate, Request: ToggleEnabledRequest{}, Response: ToggleEnabledResponse{}, jsonHandler: (*Service).handleReadDedup},
		{
			Path:          "/api/watchdog/action",
			Kind:          KindMutate,
			Request:       WatchdogActionRequest{},
			ResponseUnion: "WatchdogActionResponse",
			ResponseVariants: []any{
				watchdog.ActionResult{},
				WatchdogFallbackActionResponse{},
				WatchdogGlobalKeepaliveResponse{},
				WatchdogKeepaliveResponse{},
				WatchdogUIAppearanceResponse{},
				WatchdogUILangResponse{},
			},
			jsonHandler: (*Service).handleWatchdogAction,
		},
		{Path: "/api/remote-notify", Kind: KindMutate, Request: RemoteNotifyRequest{}, Response: RemoteNotifyResponse{}, jsonHandler: (*Service).handleRemoteNotify},
		{Path: "/api/star-prompt", Kind: KindMutate, Request: StarPromptRequest{}, Response: StarPromptResponse{}, jsonHandler: (*Service).handleStarPrompt},
		{Path: "/api/popout", Kind: KindMutate, Request: PopoutRequest{}, Response: PopoutStatus{}, jsonHandler: (*Service).handlePopout},
		{Path: "/api/auto-update", Kind: KindMutate, Request: AutoUpdateRequest{}, Response: ToggleEnabledResponse{}, jsonHandler: (*Service).handleAutoUpdate},
		{
			Path:             "/api/update",
			Kind:             KindMutate,
			Request:          UpdateRequest{},
			ResponseUnion:    "UpdateResponse",
			ResponseVariants: []any{UpdateAppliedResponse{}, UpdateUnavailableResponse{}},
			jsonHandler:      (*Service).handleUpdate,
		},
	}
}

func ActionOverloadRegistry() []OverloadGroup {
	return []OverloadGroup{
		{
			Name: "WatchdogActionOverloads",
			Entries: []OverloadEntry{
				{Key: string(watchdog.ActionSnooze), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionMarkIdle), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionClearAllActive), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionManualKeepalive), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionSetConvKeepalive), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionSetTTLKeepalive), Request: WatchdogActionRequest{}, Variants: []any{WatchdogKeepaliveResponse{}}},
				{Key: string(watchdog.ActionResetTTLKeepalive), Request: WatchdogActionRequest{}, Variants: []any{WatchdogKeepaliveResponse{}}},
				{Key: string(watchdog.ActionResetTTLKeepaliveOverride), Request: WatchdogActionRequest{}, Variants: []any{WatchdogKeepaliveResponse{}}},
				{Key: string(watchdog.ActionSetGlobalKA), Request: WatchdogActionRequest{}, Variants: []any{WatchdogGlobalKeepaliveResponse{}}},
				{Key: string(watchdog.ActionSetDesktopNotify), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionSetTTLDesktopNotify), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionSetSafetyDesktopNotify), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
				{Key: string(watchdog.ActionSetUIAppearance), Request: WatchdogActionRequest{}, Variants: []any{WatchdogUIAppearanceResponse{}}},
				{Key: string(watchdog.ActionSetUILang), Request: WatchdogActionRequest{}, Variants: []any{WatchdogUILangResponse{}}},
				{Key: string(watchdog.ActionFocus), Request: WatchdogActionRequest{}, Variants: []any{watchdog.ActionResult{}, WatchdogFallbackActionResponse{}}},
			},
		},
		{
			Name: "MaintenanceActionOverloads",
			Entries: []OverloadEntry{
				{Key: "", Request: MaintenanceRequest{}, Variants: []any{store.MaintenanceResult{}}},
				{Key: "optimize", Request: MaintenanceRequest{}, Variants: []any{store.MaintenanceResult{}}},
				{Key: "vacuum", Request: MaintenanceRequest{}, Variants: []any{store.MaintenanceResult{}}},
				{Key: "checkpoint", Request: MaintenanceRequest{}, Variants: []any{store.MaintenanceResult{}}},
				{Key: "uiAppearance", Request: MaintenanceRequest{}, Variants: []any{MaintenanceUIAppearanceResponse{}}},
			},
		},
		{
			Name: "VersionModeOverloads",
			Entries: []OverloadEntry{
				{Key: "cached", Request: VersionRequest{}, Variants: []any{VersionStatusResponse{}}},
				{Key: "check", Request: VersionRequest{}, Variants: []any{VersionStatusResponse{}, VersionErrorResponse{}}},
			},
		},
		{
			Name: "QuotaModeOverloads",
			Entries: []OverloadEntry{
				{Key: "disabled", Request: QuotaRequest{}, Variants: []any{QuotaDisabledResponse{}}},
				{Key: "enabled", Request: QuotaRequest{}, Variants: []any{QuotaSnapshotResponse{}}},
			},
		},
	}
}
