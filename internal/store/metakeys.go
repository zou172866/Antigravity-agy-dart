package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/stablejson"
)

type metaCodec[T any] interface {
	encode(T) (string, error)
	decode(string) (T, error)
}

type MetaKey[T any] struct {
	name  string
	codec metaCodec[T]
}

func (k MetaKey[T]) Name() string { return k.name }

type rawCodec struct{}

func (rawCodec) encode(v string) (string, error) { return v, nil }
func (rawCodec) decode(s string) (string, error) { return s, nil }

func raw(name string) MetaKey[string] {
	return MetaKey[string]{name: name, codec: rawCodec{}}
}

type intStrCodec struct{}

func (intStrCodec) encode(v int) (string, error) { return strconv.Itoa(v), nil }
func (intStrCodec) decode(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	return n, nil
}

func intStr(name string) MetaKey[int] {
	return MetaKey[int]{name: name, codec: intStrCodec{}}
}

type int64StrCodec struct{}

func (int64StrCodec) encode(v int64) (string, error) { return strconv.FormatInt(v, 10), nil }
func (int64StrCodec) decode(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, err
	}
	return n, nil
}

func int64Str(name string) MetaKey[int64] {
	return MetaKey[int64]{name: name, codec: int64StrCodec{}}
}

type Timed[T any] struct {
	V  T     `json:"v"`
	Ts int64 `json:"ts"`
}

type timedWire struct {
	V  any   `json:"v"`
	Ts int64 `json:"ts"`
}

type timedCodec[T any] struct{}

func (timedCodec[T]) encode(val Timed[T]) (string, error) {
	ts := val.Ts
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	var vStr string
	switch tv := any(val.V).(type) {
	case string:
		vStr = tv
	case int:
		vStr = strconv.Itoa(tv)
	case int64:
		vStr = strconv.FormatInt(tv, 10)
	case float64:
		vStr = strconv.FormatFloat(tv, 'f', -1, 64)
	case bool:
		vStr = strconv.FormatBool(tv)
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			return "", err
		}
		vStr = string(b)
	}
	b, err := json.Marshal(struct {
		V  string `json:"v"`
		Ts int64  `json:"ts"`
	}{V: vStr, Ts: ts})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (timedCodec[T]) decode(rawStr string) (Timed[T], error) {
	var out Timed[T]
	trimmed := strings.TrimSpace(rawStr)
	if trimmed == "" {
		return out, errors.New("store: empty timed meta value")
	}
	var wire timedWire
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
			return out, err
		}
	} else {
		wire.V = trimmed
	}
	out.Ts = wire.Ts

	var target T
	switch any(target).(type) {
	case string:
		var s string
		switch v := wire.V.(type) {
		case string:
			s = v
		case float64:
			s = strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			s = strconv.FormatBool(v)
		case nil:
			s = ""
		default:
			b, _ := json.Marshal(v)
			s = string(b)
		}
		out.V = any(s).(T)
		return out, nil
	case int:
		n, err := parseAnyInt64(wire.V)
		if err != nil {
			return out, err
		}
		out.V = any(int(n)).(T)
		return out, nil
	case int64:
		n, err := parseAnyInt64(wire.V)
		if err != nil {
			return out, err
		}
		out.V = any(n).(T)
		return out, nil
	case float64:
		f, err := parseAnyFloat64(wire.V)
		if err != nil {
			return out, err
		}
		out.V = any(f).(T)
		return out, nil
	case bool:
		b, err := parseAnyBool(wire.V)
		if err != nil {
			return out, err
		}
		out.V = any(b).(T)
		return out, nil
	default:
		var rawBytes []byte
		if s, ok := wire.V.(string); ok {
			rawBytes = []byte(s)
		} else {
			var err error
			rawBytes, err = json.Marshal(wire.V)
			if err != nil {
				return out, err
			}
		}
		if err := json.Unmarshal(rawBytes, &out.V); err != nil {
			return out, err
		}
		return out, nil
	}
}

func parseAnyInt64(v any) (int64, error) {
	switch tv := v.(type) {
	case float64:
		return int64(tv), nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(tv), 10, 64)
	case int64:
		return tv, nil
	case int:
		return int64(tv), nil
	default:
		return 0, fmt.Errorf("store: cannot parse %T as int64", v)
	}
}

func parseAnyFloat64(v any) (float64, error) {
	switch tv := v.(type) {
	case float64:
		return tv, nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(tv), 64)
	default:
		return 0, fmt.Errorf("store: cannot parse %T as float64", v)
	}
}

func parseAnyBool(v any) (bool, error) {
	switch tv := v.(type) {
	case bool:
		return tv, nil
	case string:
		return strconv.ParseBool(strings.TrimSpace(tv))
	case float64:
		return tv != 0, nil
	default:
		return false, fmt.Errorf("store: cannot parse %T as bool", v)
	}
}

func timed[T any](name string) MetaKey[Timed[T]] {
	return MetaKey[Timed[T]]{name: name, codec: timedCodec[T]{}}
}

type jsonCodec[T any] struct{}

func (jsonCodec[T]) encode(v T) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (jsonCodec[T]) decode(s string) (T, error) {
	var v T
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}

func jsonOf[T any](name string) MetaKey[T] {
	return MetaKey[T]{name: name, codec: jsonCodec[T]{}}
}

type PendingRead struct {
	Ts           int64        `json:"ts"`
	Read         PendingRange `json:"read"`
	TrackDedup   bool         `json:"trackDedup"`
	SnapshotHash string       `json:"snapshotHash,omitempty"`
	Offset       int          `json:"offset"`
	Limit        *int         `json:"limit"`
}

type PendingRange struct {
	SessionID     string  `json:"sessionId"`
	FilePath      string  `json:"filePath"`
	StartLine     int     `json:"startLine"`
	EndLine       *int    `json:"endLine"`
	MtimeMs       float64 `json:"mtimeMs"`
	FileSize      int64   `json:"fileSize"`
	CtimeMs       float64 `json:"ctimeMs"`
	Ino           string  `json:"ino"`
	ByteEst       int64   `json:"byteEst"`
	StepIdx       *int    `json:"stepIdx,omitempty"`
	TurnSeq       *int64  `json:"turnSeq,omitempty"`
	ContextTokens *int64  `json:"contextTokens,omitempty"`
}

type SessionWorkspace struct {
	Workspace     string          `json:"workspace,omitempty"`
	Cwd           string          `json:"cwd,omitempty"`
	Active        *bool           `json:"active,omitempty"`
	UpdatedTs     int64           `json:"updatedTs"`
	IsSubagent    bool            `json:"isSubagent,omitempty"`
	RootSessionID identity.ConvID `json:"rootSessionId,omitempty"`
}

// Dir returns the workspace directory from either Node ("cwd") or Go ("workspace") JSON shapes.
func (s SessionWorkspace) Dir() string {
	if strings.TrimSpace(s.Cwd) != "" {
		return s.Cwd
	}
	return s.Workspace
}

// IsActive reports whether the session workspace record is explicitly marked active.
func (s SessionWorkspace) IsActive() bool {
	return s.Active != nil && *s.Active
}

type LastPrimaryTurn struct {
	ConversationID string `json:"conversationId"`
	Worktree       string `json:"worktree,omitempty"`
	UpdatedTs      int64  `json:"updatedTs"`
}

type UIAppearance struct {
	Theme           string `json:"theme,omitempty"`
	Palette         string `json:"palette,omitempty"`
	Lang            string `json:"lang,omitempty"`
	HandoffGreeting string `json:"handoffGreeting,omitempty"`
}

// UnmarshalJSON accepts both Go's "theme" and legacy Node v1's "themeMode" key.
func (a *UIAppearance) UnmarshalJSON(data []byte) error {
	type wire struct {
		Theme           string `json:"theme,omitempty"`
		ThemeMode       string `json:"themeMode,omitempty"`
		Palette         string `json:"palette,omitempty"`
		Lang            string `json:"lang,omitempty"`
		HandoffGreeting string `json:"handoffGreeting,omitempty"`
	}
	var w wire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	theme := w.Theme
	if strings.TrimSpace(theme) == "" {
		theme = w.ThemeMode
	}
	*a = UIAppearance{
		Theme:           theme,
		Palette:         w.Palette,
		Lang:            w.Lang,
		HandoffGreeting: w.HandoffGreeting,
	}
	return nil
}

type UIAppearancePatch struct {
	Theme           *string
	Palette         *string
	Lang            *string
	HandoffGreeting *string
}

type RemoteNotifyConfig struct {
	Enabled     bool   `json:"enabled"`
	Webhook     string `json:"webhook,omitempty"`
	Channel     string `json:"channel,omitempty"`
	CooldownSec int    `json:"cooldownSec,omitempty"`
	UpdatedTs   int64  `json:"updatedTs,omitempty"`
}

type StarPromptState struct {
	State     string `json:"state"`
	UpdatedTs int64  `json:"updatedTs,omitempty"`
}

type AutoUpdateInstall struct {
	Version   string `json:"version,omitempty"`
	Path      string `json:"path,omitempty"`
	UpdatedTs int64  `json:"updatedTs,omitempty"`
}

type AutoUpdateState struct {
	LastCheckTs       int64  `json:"lastCheckTs,omitempty"`
	LastAutoUpdatedTs int64  `json:"lastAutoUpdatedTs,omitempty"`
	LastAutoUpdatedTo string `json:"lastAutoUpdatedUrl,omitempty"`
	Status            string `json:"status,omitempty"`
}

type KeepaliveConvState struct {
	Enabled     *bool `json:"enabled,omitempty"`
	MaxCount    *int  `json:"maxCount,omitempty"`
	IntervalSec *int  `json:"intervalSec,omitempty"`
	UpdatedTs   int64 `json:"updatedTs,omitempty"`
}

type PendingJump struct {
	ConversationID string `json:"conversationId"`
	RequestedTs    int64  `json:"requestedTs"`
	Source         string `json:"source,omitempty"`
}

type JITSourceMeta struct {
	SourceID    string `json:"sourceId"`
	MtimeNs     int64  `json:"mtimeNs"`
	Size        int64  `json:"size"`
	ContentHash string `json:"contentHash,omitempty"`
	Redacted    bool   `json:"redacted"`
}

type TTLSample struct {
	GapSec int    `json:"gapSec"`
	AtMs   int64  `json:"atMs"`
	Conv   string `json:"conv"`
}

type TTLCalibrationRecord struct {
	V           int         `json:"v"`
	ProfileID   string      `json:"profileId"`
	Warm        []TTLSample `json:"warm"`
	Cold        []TTLSample `json:"cold"`
	Seen1hWrite bool        `json:"seen1hWrite"`
	UpdatedTs   int64       `json:"updatedTs"`
}

func KeySchemaVersion() MetaKey[string] {
	return raw("schema_version")
}

func KeyAppStartTs() MetaKey[int64] {
	return int64Str("app_start_ts")
}

func KeyWatchdogLease(c identity.ConvID) MetaKey[lease.Lease] {
	return jsonOf[lease.Lease]("watchdog_lease:" + string(c))
}

func KeyTurnSeq(c identity.ConvID) MetaKey[Timed[int64]] {
	return timed[int64]("conv_turn_seq:" + string(c))
}

func KeyCtxTokens(c identity.ConvID) MetaKey[Timed[int64]] {
	return timed[int64]("conv_ctx_tokens:" + string(c))
}

func KeyIdleBlockedTurn(c identity.ConvID) MetaKey[string] {
	return raw("idle_wakeup_guard:" + string(c) + ":blocked_turn")
}

func KeyIdleLastBlockTs(c identity.ConvID) MetaKey[Timed[int64]] {
	return timed[int64]("idle_wakeup_guard:" + string(c) + ":last_block_ts")
}

func KeyCompactInvalidated(c identity.ConvID) MetaKey[string] {
	return raw("compact_invalidated:" + string(c))
}

func KeyCompactAnchorInjected(c identity.ConvID) MetaKey[string] {
	return raw("compact_anchor_injected:" + string(c))
}

func KeyClaudeReadPending(s identity.SessionID, callID string) MetaKey[PendingRead] {
	payload, _ := json.Marshal([]string{string(s), callID})
	sum := sha256.Sum256(payload)
	return jsonOf[PendingRead]("claude_read_pending:" + hex.EncodeToString(sum[:]))
}

func KeyLargeReadConfirm(scope string, p pathutil.Abs, modeSig string) MetaKey[Timed[int]] {
	return timed[int]("large_read_confirm:" + scope + ":" + pathutil.Key(p) + ":" + modeSig)
}

func KeySensitiveReadConfirm(scope string, p pathutil.Abs) MetaKey[Timed[int]] {
	return timed[int]("sensitive_read_confirm:" + scope + ":" + pathutil.Key(p))
}

func KeySessionWorkspace(c identity.ConvID) MetaKey[SessionWorkspace] {
	return jsonOf[SessionWorkspace]("session_workspace:" + string(c))
}

func KeyLastPrimaryTurn() MetaKey[LastPrimaryTurn] {
	return jsonOf[LastPrimaryTurn]("last_primary_turn")
}

func KeyCutoffGlobal() MetaKey[int] {
	return intStr("cutoff:global")
}

func KeyCutoffSession(s identity.SessionID) MetaKey[int] {
	return intStr("cutoff:session:" + string(s))
}

func KeyUIAppearance() MetaKey[UIAppearance] {
	return jsonOf[UIAppearance]("ui:appearance")
}

func KeyHandoffGreeting() MetaKey[string] {
	return raw("ui:handoff_greeting")
}

// LoadUIAppearance reads ui:appearance (accepting legacy "themeMode") and falls back
// to legacy Node v1 key ui:handoff_greeting when ui:appearance.handoffGreeting is empty.
// It returns raw stored fields without injecting synthetic display defaults.
func LoadUIAppearance(q Q) (UIAppearance, bool) {
	if q.qe == nil {
		return UIAppearance{}, false
	}
	var app UIAppearance
	hasApp := false
	if existing, ok, err := GetMeta(q, KeyUIAppearance()); err == nil && ok {
		app = existing
		hasApp = true
	}
	hasLegacyGreeting := false
	if strings.TrimSpace(app.HandoffGreeting) == "" {
		if legacy, ok, err := GetMeta(q, KeyHandoffGreeting()); err == nil && ok && strings.TrimSpace(legacy) != "" {
			app.HandoffGreeting = strings.TrimSpace(legacy)
			hasLegacyGreeting = true
		}
	}
	return app, hasApp || hasLegacyGreeting
}

// MergeUIAppearance atomically reads, merges only explicitly supplied patch fields,
// and writes ui:appearance inside the caller's write transaction.
func MergeUIAppearance(tx *Tx, patch UIAppearancePatch) (UIAppearance, error) {
	if tx == nil {
		return UIAppearance{}, errors.New("store: MergeUIAppearance requires non-nil Tx")
	}
	cur, _ := LoadUIAppearance(tx.Q)
	if patch.Theme != nil {
		cur.Theme = *patch.Theme
	}
	if patch.Palette != nil {
		cur.Palette = *patch.Palette
	}
	if patch.Lang != nil {
		cur.Lang = *patch.Lang
	}
	if patch.HandoffGreeting != nil {
		cur.HandoffGreeting = *patch.HandoffGreeting
	}
	if err := SetMeta(tx.Q, KeyUIAppearance(), cur); err != nil {
		return UIAppearance{}, err
	}
	return cur, nil
}

// UpdateUIAppearance transactionally merges patch into ui:appearance so concurrent
// updates to theme, palette, lang, and handoffGreeting do not clobber each other.
func UpdateUIAppearance(ctx context.Context, db *DB, patch UIAppearancePatch) (UIAppearance, error) {
	if db == nil {
		return UIAppearance{}, errors.New("store: UpdateUIAppearance requires non-nil DB")
	}
	var merged UIAppearance
	err := db.Update(ctx, func(tx *Tx) error {
		var mErr error
		merged, mErr = MergeUIAppearance(tx, patch)
		return mErr
	})
	return merged, err
}

func KeyRemoteNotifyConfig() MetaKey[RemoteNotifyConfig] {
	return jsonOf[RemoteNotifyConfig]("remote_notify:config")
}

func KeyStarPrompt() MetaKey[StarPromptState] {
	return jsonOf[StarPromptState]("star_prompt")
}

func KeyAutoUpdateInstall() MetaKey[AutoUpdateInstall] {
	return jsonOf[AutoUpdateInstall]("auto_update:install")
}

func KeyAutoUpdateState() MetaKey[AutoUpdateState] {
	return jsonOf[AutoUpdateState]("auto_update:state")
}

func KeyKeepaliveConv(c identity.ConvID) MetaKey[KeepaliveConvState] {
	return jsonOf[KeepaliveConvState]("cache:ttl_keepalive_state:" + string(c))
}

func KeyKeepaliveSentTs(c identity.ConvID) MetaKey[int64] {
	return int64Str("cache:ttl_keepalive_sent_ts:" + string(c))
}

func KeyKeepaliveGlobalMax() MetaKey[int64] {
	return int64Str("cache:ttl_keepalive_global_max_count")
}

func KeyKeepaliveGlobalIntervalSec() MetaKey[int64] {
	return int64Str("cache:ttl_keepalive_global_interval_sec")
}

func KeyKeepaliveLastNonZeroMax() MetaKey[int64] {
	return int64Str("cache:ttl_keepalive_last_nonzero_max")
}

func KeyTTLCalibration(profileID string) MetaKey[TTLCalibrationRecord] {
	return jsonOf[TTLCalibrationRecord]("ttl_calibration:v1:" + strings.TrimSpace(profileID))
}

const (
	ttlCalMaxSamples       = 20
	ttlCalMaxAgeMs   int64 = 14 * 24 * 3600 * 1000
	ttlCalWarmMinSec       = 180
	ttlCalMaxSec           = 14400
)

// MergeTTLCalibration merges one incremental warm/cold or 1h-write observation
// into a bounded 20-entry per-profile ring buffer. Returns changed=false when
// no new evidence was added so callers avoid redundant SQLite writes.
func MergeTTLCalibration(
	existing TTLCalibrationRecord,
	profileID string,
	warmIn, coldIn *TTLSample,
	seen1h bool,
	coldFloorSec int,
	nowMs int64,
) (TTLCalibrationRecord, bool) {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return existing, false
	}
	if coldFloorSec <= 0 {
		coldFloorSec = 300
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	if existing.UpdatedTs > 0 && nowMs-existing.UpdatedTs > ttlCalMaxAgeMs {
		existing = TTLCalibrationRecord{}
	}

	mergeRing := func(prev []TTLSample, inc *TTLSample, minSec int) ([]TTLSample, bool) {
		seen := make(map[TTLSample]struct{}, len(prev)+1)
		out := make([]TTLSample, 0, len(prev)+1)
		add := func(s TTLSample) bool {
			if s.GapSec < minSec || s.GapSec > ttlCalMaxSec {
				return false
			}
			if s.AtMs > 0 && nowMs-s.AtMs > ttlCalMaxAgeMs {
				return false
			}
			if len(s.Conv) > 96 {
				s.Conv = s.Conv[:96]
			}
			if _, dup := seen[s]; dup {
				return false
			}
			seen[s] = struct{}{}
			out = append(out, s)
			return true
		}
		for _, s := range prev {
			add(s)
		}
		added := false
		if inc != nil {
			s := *inc
			if s.AtMs <= 0 {
				s.AtMs = nowMs
			}
			added = add(s)
		}
		slices.SortStableFunc(out, func(a, b TTLSample) int {
			return cmp.Compare(a.AtMs, b.AtMs)
		})
		if len(out) > ttlCalMaxSamples {
			out = out[len(out)-ttlCalMaxSamples:]
		}
		return out, added
	}

	warmOut, warmAdded := mergeRing(existing.Warm, warmIn, ttlCalWarmMinSec)
	coldOut, coldAdded := mergeRing(existing.Cold, coldIn, coldFloorSec)
	next1h := existing.Seen1hWrite || seen1h
	if !warmAdded && !coldAdded && next1h == existing.Seen1hWrite {
		return existing, false
	}
	return TTLCalibrationRecord{
		V:           1,
		ProfileID:   pid,
		Warm:        warmOut,
		Cold:        coldOut,
		Seen1hWrite: next1h,
		UpdatedTs:   nowMs,
	}, true
}

func KeyIslandShowQuota() MetaKey[string] {
	return raw("island_show_quota")
}

func KeyIslandHostOnly() MetaKey[string] {
	return raw("island_host_only")
}

func KeyIslandAutoLaunch() MetaKey[string] {
	return raw("island_auto_launch")
}

func KeyPendingJump() MetaKey[PendingJump] {
	return jsonOf[PendingJump]("watchdog:pending_jump")
}

func KeyWatchdogDesktopNotify() MetaKey[string] {
	return raw("watchdog:desktop_notify")
}

func KeyTTLDesktopNotify() MetaKey[string] {
	return raw("cache:ttl_desktop_notify")
}

func KeySafetyDesktopNotify() MetaKey[string] {
	return raw("safety_desktop_notify")
}

// ParseMetaBool parses persisted boolean preference values ("true"/"false"/"1"/"0").
func ParseMetaBool(rawVal string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(rawVal)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	default:
		return false, false
	}
}

func KeyLastMaintenanceTs() MetaKey[int64] {
	return int64Str("last_maintenance_ts")
}

func KeyLastVacuumTs() MetaKey[int64] {
	return int64Str("last_vacuum_ts")
}

func KeyQuotaCache() MetaKey[string] {
	return raw("quota_cache_v1")
}

func KeyJITSource(keyHash string) MetaKey[JITSourceMeta] {
	return jsonOf[JITSourceMeta]("jit_idx:" + keyHash)
}

func KeyMemoryDistillFP(c identity.ConvID) MetaKey[Timed[string]] {
	return timed[string]("memory_distill_fp:" + string(c))
}

func KeyCLIRecallTrackingSinceSeq() MetaKey[int64] {
	return int64Str("cli_recall_tracking_since_seq")
}

// EnsureCLIRecallTrackingSinceSeq idempotently records the earliest tracked
// cli_filter event sequence number in the meta table without schema migration.
func (q Q) EnsureCLIRecallTrackingSinceSeq(seq int64) error {
	if q.qe == nil || seq <= 0 {
		return nil
	}
	_, err := q.qe.Exec(
		"INSERT OR IGNORE INTO meta (key, value) VALUES (?, ?)",
		KeyCLIRecallTrackingSinceSeq().name,
		strconv.FormatInt(seq, 10),
	)
	return err
}

var convScopedExact = []func(identity.ConvID) string{
	func(c identity.ConvID) string { return "idle_wakeup:session:" + string(c) },
	func(c identity.ConvID) string { return "idle_wakeup_guard:" + string(c) + ":last_block_ts" },
	func(c identity.ConvID) string { return "idle_wakeup_guard:" + string(c) + ":blocked_turn" },
	func(c identity.ConvID) string { return "compact_anchor_injected:" + string(c) },
	func(c identity.ConvID) string { return "read_history:" + string(c) },
	func(c identity.ConvID) string { return "compact_invalidated:" + string(c) },
	func(c identity.ConvID) string { return "compact_invalidated:steps:" + string(c) },
	func(c identity.ConvID) string { return "compact_invalidated:tx_stat:" + string(c) },
	func(c identity.ConvID) string { return "compact_invalidated:cmd:" + string(c) },
	func(c identity.ConvID) string { return "conv_turn_seq:" + string(c) },
	func(c identity.ConvID) string { return "conv_ctx_tokens:" + string(c) },
	func(c identity.ConvID) string { return "ctx_tx_stat:" + string(c) },
	func(c identity.ConvID) string { return "session_workspace:" + string(c) },
	func(c identity.ConvID) string { return "watchdog_lease:" + string(c) },
	func(c identity.ConvID) string { return "cache:ttl_keepalive_sent_ts:" + string(c) },
	func(c identity.ConvID) string { return "memory_distill_fp:" + string(c) },
	func(c identity.ConvID) string { return "memory_archived:" + string(c) },
}

func GetMeta[T any](q Q, k MetaKey[T]) (T, bool, error) {
	var zero T
	var rawVal string
	err := q.qe.QueryRow("SELECT value FROM meta WHERE key = ?", k.name).Scan(&rawVal)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return zero, false, nil
		}
		return zero, false, err
	}
	val, err := k.codec.decode(rawVal)
	if err != nil {
		return zero, false, err
	}
	return val, true, nil
}

func SetMeta[T any](q Q, k MetaKey[T], v T) error {
	encoded, err := k.codec.encode(v)
	if err != nil {
		return err
	}
	_, err = q.qe.Exec(
		"INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		k.name, encoded,
	)
	return err
}

func DelMeta[T any](q Q, k MetaKey[T]) error {
	_, err := q.qe.Exec("DELETE FROM meta WHERE key = ?", k.name)
	return err
}

// CompareAndSwapMeta atomically compares the stored value against expect (or absence when !expectExists)
// inside the caller's BEGIN IMMEDIATE transaction and writes next only on match.
func CompareAndSwapMeta[T any](tx *Tx, k MetaKey[T], expectExists bool, expect, next T) (bool, error) {
	if tx == nil {
		return false, errors.New("store: CompareAndSwapMeta requires non-nil Tx")
	}
	var rawVal string
	err := tx.qe.QueryRow("SELECT value FROM meta WHERE key = ?", k.name).Scan(&rawVal)
	exists := true
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		exists = false
	}

	if exists != expectExists {
		return false, nil
	}
	if exists {
		cur, err := k.codec.decode(rawVal)
		if err != nil {
			return false, err
		}
		if !metaValuesEqual(cur, expect) {
			return false, nil
		}
	}

	if err := SetMeta(tx.Q, k, next); err != nil {
		return false, err
	}
	return true, nil
}

func metaValuesEqual[T any](a, b T) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	ab, aErr := stablejson.Marshal(a)
	bb, bErr := stablejson.Marshal(b)
	return aErr == nil && bErr == nil && string(ab) == string(bb)
}

func decodeLeaseOrReset(q Q, key MetaKey[lease.Lease], c identity.ConvID) lease.Lease {
	cur, ok, err := GetMeta(q, key)
	if err != nil || !ok {
		return lease.Lease{V: 1, ConversationID: c}
	}
	if cur.ConversationID == "" {
		cur.ConversationID = c
	}
	if cur.V == 0 {
		cur.V = 1
	}
	return cur
}

// UpdateLease performs a read-modify-write on watchdog_lease:<convId> inside tx.
// If fn returns changed == false, nothing is written.
func UpdateLease(tx *Tx, c identity.ConvID, fn func(lease.Lease) (lease.Lease, bool)) error {
	if tx == nil {
		return errors.New("store: UpdateLease requires non-nil Tx")
	}
	if c.IsDefaultOrEmpty() {
		return nil
	}
	key := KeyWatchdogLease(c)
	cur := decodeLeaseOrReset(tx.Q, key, c)

	next, changed := fn(cur)
	if !changed {
		return nil
	}
	if next.ConversationID == "" {
		next.ConversationID = c
	}
	if next.V == 0 {
		next.V = 1
	}
	return SetMeta(tx.Q, key, next)
}

// DeleteLeaseIfUnchanged deletes watchdog_lease:<c> inside tx only if the stored row
// still matches expectUpdatedTs and expectPhase. If another writer modified the row,
// deleted is false and current returns the latest stored lease.
func DeleteLeaseIfUnchanged(tx *Tx, c identity.ConvID, expectUpdatedTs int64, expectPhase lease.Phase) (deleted bool, current *lease.Lease, err error) {
	if tx == nil {
		return false, nil, errors.New("store: DeleteLeaseIfUnchanged requires non-nil Tx")
	}
	if c.IsDefaultOrEmpty() {
		return false, nil, nil
	}
	key := KeyWatchdogLease(c)
	cur, ok, err := GetMeta(tx.Q, key)
	if err != nil {
		return false, nil, err
	}
	if !ok {
		return true, nil, nil
	}
	if cur.UpdatedTs != expectUpdatedTs || cur.Phase != expectPhase {
		return false, &cur, nil
	}
	if err := DelMeta(tx.Q, key); err != nil {
		return false, nil, err
	}
	return true, nil, nil
}

type LeaseRow struct {
	ConvID identity.ConvID
	Lease  lease.Lease
}

func AllLeases(q Q) ([]LeaseRow, error) {
	rows, err := q.qe.Query("SELECT key, value FROM meta WHERE key >= 'watchdog_lease:' AND key < 'watchdog_lease;'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LeaseRow
	const prefix = "watchdog_lease:"
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		cid := identity.ConvID(k[len(prefix):])
		var l lease.Lease
		if err := json.Unmarshal([]byte(v), &l); err != nil {
			continue
		}
		if l.ConversationID == "" {
			l.ConversationID = cid
		}
		out = append(out, LeaseRow{ConvID: cid, Lease: l})
	}
	return out, rows.Err()
}

func ActiveLeases(q Q) ([]LeaseRow, error) {
	all, err := AllLeases(q)
	if err != nil {
		return nil, err
	}
	out := make([]LeaseRow, 0, len(all))
	for _, r := range all {
		if r.Lease.Phase != lease.Idle {
			out = append(out, r)
		}
	}
	return out, nil
}
