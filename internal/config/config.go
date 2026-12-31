package config

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Env interface {
	Lookup(key string) (string, bool)
	Home() string
	Cwd() string
}

type osEnv struct{}

func OSEnv() Env { return osEnv{} }

func (osEnv) Lookup(key string) (string, bool) { return os.LookupEnv(key) }

func (osEnv) Home() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return os.Getenv("USERPROFILE")
}

func (osEnv) Cwd() string {
	if d, err := os.Getwd(); err == nil {
		return d
	}
	return ""
}

type MapEnv struct {
	Vars    map[string]string
	HomeDir string
	CwdDir  string
}

func (m MapEnv) Lookup(key string) (string, bool) {
	if m.Vars == nil {
		return "", false
	}
	v, ok := m.Vars[key]
	return v, ok
}

func (m MapEnv) Home() string { return m.HomeDir }
func (m MapEnv) Cwd() string  { return m.CwdDir }

type sandboxEnv struct {
	base       Env
	configPath string
	dbPath     string
}

func WithSandboxTmp(env Env, enabled bool) Env {
	if env == nil {
		env = OSEnv()
	}
	if !enabled {
		return env
	}
	dir := filepath.Join(os.TempDir(), "agy-dart-sandbox")
	return sandboxEnv{
		base:       env,
		configPath: filepath.Join(dir, "config.json"),
		dbPath:     filepath.Join(dir, "context.db"),
	}
}

func (s sandboxEnv) Lookup(key string) (string, bool) {
	if v, ok := s.base.Lookup(key); ok && strings.TrimSpace(v) != "" {
		return v, true
	}
	switch key {
	case "AGY_DART_CONFIG_PATH":
		return s.configPath, true
	case "AGY_DART_DB_PATH":
		return s.dbPath, true
	}
	return s.base.Lookup(key)
}

func (s sandboxEnv) Home() string { return s.base.Home() }
func (s sandboxEnv) Cwd() string  { return s.base.Cwd() }

type Source uint8

const (
	SourceDefault Source = iota
	SourceFile
	SourceWorkspace
	SourceEnvLegacy
	SourceEnv
	SourceEnvDisable
)

func (s Source) String() string {
	switch s {
	case SourceFile:
		return "config"
	case SourceWorkspace:
		return "workspace"
	case SourceEnvLegacy:
		return "env_legacy"
	case SourceEnv:
		return "env"
	case SourceEnvDisable:
		return "env_disable"
	default:
		return "default"
	}
}

type WorkspaceRejection struct {
	Key    string `json:"key"`
	Value  any    `json:"value,omitempty"`
	Reason string `json:"reason"`
}

const (
	DefaultPostCompactAnchorMaxBytes = 2600
)

type Snapshot struct {
	ConfigPath  string
	FileExists  bool
	ConfigError string

	DBPath                          string
	DefaultCwd                      string
	CompileCache                    bool
	CompileCacheDir                 string
	StablePrefixOnly                bool
	SubagentIncludeGit              bool
	RepoHubs                        bool
	ReadHook                        bool
	ReadGuardMode                   string
	ReadGuardHeadOverwrite          bool
	ReadDedup                       bool
	ReadDedupMaxSteps               int
	ReadDedupMaxTurns               int
	ReadDedupMaxDeltaTokens         int
	ReadDedupMinBytes               int
	DiffRead                        bool
	DiffReadMaxTurns                int
	DiffReadMaxAgeMs                int
	MaxReadBytes                    int
	InlineOutlineMaxBytes           int
	NoiseMaxReadBytes               int
	ReviewMaxReadBytes              int
	ShellDumpMaxBytes               int
	ExemptExtensions                []string
	ExemptPaths                     []string
	MaxLineRange                    int
	MaxOutputBytes                  int
	ExecTimeoutMs                   int
	ExecEnvAllowlist                []string
	CLIFilter                       bool
	CLIFilterAsyncBypassMs          int
	OutlineDB                       bool
	SearchCacheTTLMs                int
	CacheWatch                      bool
	CacheWatchInlineAlerts          bool
	QuotaWatch                      bool
	ThinkingBurnAlert               bool
	ThinkingBurnMinTokens           int
	ThinkingBurnMinCostSharePct     int
	PostCompactAutoInject           bool
	PostCompactAnchorMaxBytes       int
	PostCompactInlineMaxTokens      int
	HighReasoningSoftCompactRatio   float64
	CacheTTLSec                     *float64
	WindowTokens                    *float64
	WarnTokens                      *float64
	CriticalTokens                  *float64
	SecretRedaction                 bool
	SensitiveFileGuard              string
	SensitiveFileGuardInvalidValue  string
	SensitiveFileGuardInvalidSource Source
	AllowPrivateURLs                bool
	StallWatchdog                   bool
	WatchdogPollMs                  int
	WatchdogTaskLogWarnBytes        int
	WatchdogTaskLogCriticalBytes    int
	WatchdogSuspectRatio            float64
	WatchdogLlmLowSec               int
	WatchdogLlmHighSec              int
	WatchdogLlmMultimodalSec        int
	WatchdogLlmReasoningSec         int
	WatchdogLlmCompoundSec          int
	WatchdogToolCmdSec              int
	WatchdogToolFastSec             int
	WatchdogSubagentSec             int
	WatchdogDesktopNotify           bool
	WatchdogNotifyCooldownSec       int
	IdleWakeupGuard                 string
	IdleWakeupDesktopNotify         bool
	IdleWakeupSpinCooldownSec       int
	DaemonAutoPromoteMinTimeoutSec  int
	TTLDesktopNotify                bool
	TTLNotifyLeadSec                int
	TTLNotifyMinTokens              int
	TTLKeepalive                    bool
	TTLKeepaliveMaxCount            int
	TTLKeepaliveIntervalSec         int
	TTLKeepaliveLeadSec             int
	TTLKeepaliveMinRemainSec        int
	TTLKeepaliveMinContextPct       int
	TTLKeepaliveMinTokens           int
	WatermarkDesktopNotify          *bool
	ToolLoading                     string
	AutoUpdateCheck                 bool
	AutoUpdateInstall               bool
	SafetyAudit                     bool
	SafetyDesktopNotify             bool
	SafetyLogPaths                  []string
	SafetyStatePath                 string
	SafetyWindowHours               int
	SafetyPrecheckWarnCount         int
	SafetyPrecheckLimit             int
	SafetyHeavyBurstCount           int
	SafetyHeavyBurstWindowMin       int
	SafetyStickyCharThreshold       int
	MemoryBank                      bool
	MemoryDir                       string
	MemoryAutoDistill               bool
	MemoryMaxIndexLines             int
	MemoryMaxTopicBytes             int
	RemoteNotifyEnabled             bool
	RemoteNotifyChannel             string
	RemoteNotifyURL                 string
	RemoteNotifyToken               string
	RemoteNotifyTarget              string
	RemoteNotifyEvents              []string
	RemoteNotifyCooldownSec         int
	RemoteNotifyTimeoutMs           int
	PopoutBrowser                   string
	PopoutBrowserPath               string
	IslandAutoLaunch                bool
	UILang                          string
	MaxDatabaseSizeMB               int

	WorkspaceConfigPath  string
	WorkspaceFileExists  bool
	WorkspaceConfigError string
	WorkspaceApplied     []string
	WorkspaceRejections  []WorkspaceRejection

	src    map[string]Source
	values map[string]any
}

func (s Snapshot) SourceOf(key string) Source {
	if s.src == nil {
		return SourceDefault
	}
	return s.src[key]
}

func (s Snapshot) Overrides() map[string]any {
	out := make(map[string]any)
	for k, src := range s.src {
		if src == SourceDefault {
			continue
		}
		v := s.values[k]
		if (k == "remoteNotifyToken" || k == "remoteNotifyUrl" || k == "remoteNotifyTarget") && v != "" {
			out[k] = "[REDACTED]"
		} else {
			out[k] = v
		}
	}
	return out
}

func ConfigPath(env Env) string {
	if env == nil {
		env = OSEnv()
	}
	if custom, ok := env.Lookup("AGY_DART_CONFIG_PATH"); ok {
		if trimmed := strings.TrimSpace(custom); trimmed != "" {
			if filepath.IsAbs(trimmed) {
				return filepath.Clean(trimmed)
			}
			if cwd := env.Cwd(); cwd != "" {
				return filepath.Clean(filepath.Join(cwd, trimmed))
			}
			if abs, err := filepath.Abs(trimmed); err == nil {
				return abs
			}
			return filepath.Clean(trimmed)
		}
	}
	return filepath.Join(env.Home(), ".agy-dart", "config.json")
}

// EffectiveDBPath returns the configured DBPath, falling back to
// ~/.agy-dart/context.db (matching Node store/schema.js getDefaultDbPath).
func (s Snapshot) EffectiveDBPath(env Env) string {
	if trimmed := strings.TrimSpace(s.DBPath); trimmed != "" {
		return trimmed
	}
	if env == nil {
		env = OSEnv()
	}
	if home := strings.TrimSpace(env.Home()); home != "" {
		return filepath.Join(home, ".agy-dart", "context.db")
	}
	return ""
}

type keySpec struct {
	name       string
	envKey     string
	altEnvKey  string
	legacyKey  string
	disableKey string
	defaultVal any
	parse      func(raw any, isEnv bool) (any, bool)
	apply      func(s *Snapshot, v any)
}

var (
	extRe     = lazyre.New(`(?i)^\.[a-z0-9][a-z0-9._+-]{0,31}$`)
	envNameRe = lazyre.New(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	ctrlRe    = lazyre.New(`[\x00-\x1f\x7f]`)
)

func parseBoolVal(raw any, _ bool) (any, bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true, true
		case "0", "false", "no", "off":
			return false, true
		}
	}
	return nil, false
}

func parseStrVal(raw any, _ bool) (any, bool) {
	s, ok := raw.(string)
	if !ok {
		return nil, false
	}
	t := strings.TrimSpace(s)
	if t == "" {
		return nil, false
	}
	return t, true
}

func parseNumRaw(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		t := strings.TrimSpace(v)
		if t == "" {
			return 0, false
		}
		n, err := strconv.ParseFloat(t, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func posInt(minVal, maxVal int) func(any, bool) (any, bool) {
	return func(raw any, _ bool) (any, bool) {
		n, ok := parseNumRaw(raw)
		if !ok || n <= 0 {
			return nil, false
		}
		f := int(math.Floor(n))
		if f < 1 {
			return nil, false
		}
		if maxVal > 0 {
			if f < minVal {
				f = minVal
			} else if f > maxVal {
				f = maxVal
			}
		}
		return f, true
	}
}

func nonNegInt(minVal, maxVal int) func(any, bool) (any, bool) {
	return func(raw any, _ bool) (any, bool) {
		n, ok := parseNumRaw(raw)
		if !ok || n < 0 {
			return nil, false
		}
		f := int(math.Floor(n))
		if maxVal > 0 {
			if f < minVal {
				f = minVal
			} else if f > maxVal {
				f = maxVal
			}
		}
		return f, true
	}
}

func posFloatPtr(raw any, _ bool) (any, bool) {
	n, ok := parseNumRaw(raw)
	if !ok || n <= 0 {
		return nil, false
	}
	v := n
	return &v, true
}

func ratioClamped(minVal, maxVal float64, allowZero bool) func(any, bool) (any, bool) {
	return func(raw any, _ bool) (any, bool) {
		n, ok := parseNumRaw(raw)
		if !ok || n < 0 || (!allowZero && n == 0) {
			return nil, false
		}
		if allowZero && n == 0 {
			return 0.0, true
		}
		r := math.Round(n*1000) / 1000
		if r < minVal {
			r = minVal
		} else if r > maxVal {
			r = maxVal
		}
		return r, true
	}
}

func boolPtrVal(raw any, isEnv bool) (any, bool) {
	v, ok := parseBoolVal(raw, isEnv)
	if !ok {
		return nil, false
	}
	b := v.(bool)
	return &b, true
}

func parseReadGuardMode(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	switch strings.ToLower(s.(string)) {
	case "soft", "2-strike", "warn", "balanced":
		return "soft", true
	case "strict", "hard", "deny", "block":
		return "strict", true
	case "off", "disabled", "none", "0", "false":
		return "off", true
	}
	return nil, false
}

func parseGuardLevel(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	switch strings.ToLower(s.(string)) {
	case "deny", "block", "strict":
		return "deny", true
	case "warn", "1", "true", "remind":
		return "warn", true
	case "off", "0", "false", "none":
		return "off", true
	}
	return nil, false
}

func parseIdleWakeupGuard(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	switch strings.ToLower(s.(string)) {
	case "block", "observe", "off":
		return strings.ToLower(s.(string)), true
	}
	return nil, false
}

func parseToolLoading(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	switch strings.ToLower(s.(string)) {
	case "fast-eager", "fast_eager", "fasteager", "hybrid", "default":
		return "fast-eager", true
	case "lazy", "on-demand", "ondemand":
		return "lazy", true
	case "eager", "all-eager", "alleager", "all":
		return "eager", true
	}
	return nil, false
}

func parseKeepaliveInterval(raw any, _ bool) (any, bool) {
	if s, ok := raw.(string); ok {
		l := strings.ToLower(strings.TrimSpace(s))
		if l == "" {
			return nil, false
		}
		if l == "0" || l == "auto" || l == "adaptive" || l == "dynamic" {
			return 0, true
		}
	}
	n, ok := parseNumRaw(raw)
	if !ok {
		return nil, false
	}
	f := int(math.Floor(n))
	if f == 0 {
		return 0, true
	}
	if f < 60 {
		return nil, false
	}
	if f > 3600 {
		f = 3600
	}
	return f, true
}

func parseRemoteChannel(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	l := strings.ToLower(s.(string))
	if l == "lark" {
		return "feishu", true
	}
	switch l {
	case "webhook", "telegram", "feishu", "dingtalk", "bark", "ntfy":
		return l, true
	}
	return nil, false
}

func parseRemoteEvents(raw any, _ bool) (any, bool) {
	items, fromString, ok := splitStringOrSlice(raw, func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
		})
	})
	if !ok {
		return nil, false
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range items {
		c := strings.ToLower(strings.TrimSpace(it))
		switch c {
		case "stall", "safety_monitor", "watermark_critical", "keepalive_exhausted":
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	if fromString && len(out) == 0 {
		return nil, false
	}
	return out, true
}

func parsePopoutBrowser(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	switch strings.ToLower(s.(string)) {
	case "auto":
		return "auto", true
	case "island", "native", "wpf", "wpf-island":
		return "island", true
	case "firefox", "ff", "mozilla", "firefox-esr":
		return "firefox", true
	case "edge", "msedge":
		return "edge", true
	case "chrome", "google-chrome", "googlechrome":
		return "chrome", true
	case "brave", "brave-browser":
		return "brave", true
	case "chromium", "chromium-browser":
		return "chromium", true
	case "default", "system":
		return "default", true
	}
	return nil, false
}

func parsePopoutBrowserPath(raw any, _ bool) (any, bool) {
	s, ok := raw.(string)
	if !ok {
		return nil, false
	}
	t := strings.TrimSpace(s)
	if len(t) >= 2 && ((t[0] == '"' && t[len(t)-1] == '"') || (t[0] == '\'' && t[len(t)-1] == '\'')) {
		t = strings.TrimSpace(t[1 : len(t)-1])
	}
	if t == "" || len(t) > 360 || strings.ContainsAny(t, "\x00\r\n\"'<>`") {
		return nil, false
	}
	return t, true
}

func parseUILang(raw any, _ bool) (any, bool) {
	s, ok := parseStrVal(raw, false)
	if !ok {
		return nil, false
	}
	l := strings.ToLower(s.(string))
	if l == "zh" || l == "cn" || strings.HasPrefix(l, "zh-") || strings.HasPrefix(l, "zh_") {
		return "zh", true
	}
	if l == "en" || strings.HasPrefix(l, "en-") || strings.HasPrefix(l, "en_") {
		return "en", true
	}
	return nil, false
}

func splitStringOrSlice(raw any, split func(string) []string) (items []string, fromString bool, ok bool) {
	switch v := raw.(type) {
	case []any:
		for _, el := range v {
			if s, isStr := el.(string); isStr {
				items = append(items, s)
			}
		}
		return items, false, true
	case []string:
		return v, false, true
	case string:
		t := strings.TrimSpace(v)
		if t == "" {
			return nil, true, false
		}
		return split(t), true, true
	}
	return nil, false, false
}

func parseExemptExtensions(raw any, _ bool) (any, bool) {
	items, _, ok := splitStringOrSlice(raw, func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
		})
	})
	if !ok {
		return nil, false
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range items {
		c := strings.ToLower(strings.TrimSpace(it))
		if c == "" {
			continue
		}
		if !strings.HasPrefix(c, ".") {
			c = "." + c
		}
		if !extRe.MatchString(c) || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if len(out) >= 128 {
			break
		}
	}
	return out, true
}

func parseExemptPaths(raw any, _ bool) (any, bool) {
	items, _, ok := splitStringOrSlice(raw, func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ';' || r == '\r' || r == '\n'
		})
	})
	if !ok {
		return nil, false
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range items {
		c := strings.ReplaceAll(strings.TrimSpace(it), `\`, `/`)
		if c == "" || len(c) > 256 || ctrlRe.MatchString(c) {
			continue
		}
		for strings.HasPrefix(c, "./") {
			c = c[2:]
		}
		for strings.Contains(c, "//") {
			c = strings.ReplaceAll(c, "//", "/")
		}
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if len(out) >= 64 {
			break
		}
	}
	return out, true
}

func parseSafetyLogPaths(raw any, _ bool) (any, bool) {
	items, _, ok := splitStringOrSlice(raw, func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool {
			if runtime.GOOS == "windows" {
				return r == ';' || r == '\r' || r == '\n'
			}
			return r == ':' || r == ';' || r == '\r' || r == '\n'
		})
	})
	if !ok {
		return nil, false
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range items {
		c := strings.TrimSpace(it)
		if c == "" || len(c) > 512 || ctrlRe.MatchString(c) || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if len(out) >= 16 {
			break
		}
	}
	return out, true
}

func parseEnvNameList(raw any, _ bool) (any, bool) {
	if s, isStr := raw.(string); isStr && strings.TrimSpace(s) == "" {
		return []string{}, true
	}
	items, _, ok := splitStringOrSlice(raw, func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
		})
	})
	if !ok {
		return nil, false
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range items {
		c := strings.TrimSpace(it)
		if c == "" || !envNameRe.MatchString(c) {
			continue
		}
		k := c
		if runtime.GOOS == "windows" {
			k = strings.ToUpper(c)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
		if len(out) >= 64 {
			break
		}
	}
	return out, true
}

var keys = []keySpec{
	{name: "dbPath", envKey: "AGY_DART_DB_PATH", legacyKey: "CONTEXT_MODE_DB_PATH", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.DBPath = v.(string) }},
	{name: "defaultCwd", envKey: "AGY_DART_WORKSPACE", altEnvKey: "AGY_DART_DEFAULT_CWD", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.DefaultCwd = v.(string) }},
	{name: "compileCache", disableKey: "AGY_DART_DISABLE_COMPILE_CACHE", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.CompileCache = v.(bool) }},
	{name: "compileCacheDir", envKey: "AGY_DART_COMPILE_CACHE_DIR", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.CompileCacheDir = v.(string) }},

	{name: "stablePrefixOnly", envKey: "AGY_DART_STABLE_PREFIX_ONLY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.StablePrefixOnly = v.(bool) }},
	{name: "subagentIncludeGit", envKey: "AGY_DART_SUBAGENT_INCLUDE_GIT", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.SubagentIncludeGit = v.(bool) }},
	{name: "repoHubs", disableKey: "AGY_DART_DISABLE_REPO_HUBS", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.RepoHubs = v.(bool) }},

	{name: "readHook", disableKey: "AGY_DART_DISABLE_READ_HOOK", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.ReadHook = v.(bool) }},
	{name: "readGuardMode", envKey: "AGY_DART_READ_GUARD_MODE", defaultVal: "soft", parse: parseReadGuardMode, apply: func(s *Snapshot, v any) { s.ReadGuardMode = v.(string) }},
	{name: "readGuardHeadOverwrite", envKey: "AGY_DART_READ_GUARD_HEAD_OVERWRITE", disableKey: "AGY_DART_DISABLE_READ_GUARD_HEAD_OVERWRITE", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.ReadGuardHeadOverwrite = v.(bool) }},
	{name: "readDedup", disableKey: "AGY_DART_DISABLE_READ_DEDUP", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.ReadDedup = v.(bool) }},
	{name: "readDedupMaxSteps", envKey: "AGY_DART_READ_DEDUP_MAX_STEPS", defaultVal: 40, parse: nonNegInt(0, 10000), apply: func(s *Snapshot, v any) { s.ReadDedupMaxSteps = v.(int) }},
	{name: "readDedupMaxTurns", envKey: "AGY_DART_READ_DEDUP_MAX_TURNS", defaultVal: 12, parse: nonNegInt(0, 10000), apply: func(s *Snapshot, v any) { s.ReadDedupMaxTurns = v.(int) }},
	{name: "readDedupMaxDeltaTokens", envKey: "AGY_DART_READ_DEDUP_MAX_DELTA_TOKENS", defaultVal: 50000, parse: nonNegInt(0, 2000000), apply: func(s *Snapshot, v any) { s.ReadDedupMaxDeltaTokens = v.(int) }},
	{name: "readDedupMinBytes", envKey: "AGY_DART_READ_DEDUP_MIN_BYTES", defaultVal: 4096, parse: nonNegInt(0, 10*1024*1024), apply: func(s *Snapshot, v any) { s.ReadDedupMinBytes = v.(int) }},
	{name: "diffRead", envKey: "AGY_DART_ENABLE_DIFF_READ", disableKey: "AGY_DART_DISABLE_DIFF_READ", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.DiffRead = v.(bool) }},
	{name: "diffReadMaxTurns", envKey: "AGY_DART_DIFF_READ_MAX_TURNS", defaultVal: 12, parse: posInt(0, 0), apply: func(s *Snapshot, v any) { s.DiffReadMaxTurns = v.(int) }},
	{name: "diffReadMaxAgeMs", envKey: "AGY_DART_DIFF_READ_MAX_AGE_MS", defaultVal: 900000, parse: posInt(0, 0), apply: func(s *Snapshot, v any) { s.DiffReadMaxAgeMs = v.(int) }},
	{name: "maxReadBytes", envKey: "AGY_DART_MAX_READ_BYTES", legacyKey: "CONTEXT_MODE_MAX_READ_BYTES", defaultVal: 46080, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.MaxReadBytes = v.(int) }},
	{name: "inlineOutlineMaxBytes", envKey: "AGY_DART_INLINE_OUTLINE_MAX_BYTES", defaultVal: 524288, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.InlineOutlineMaxBytes = v.(int) }},
	{name: "noiseMaxReadBytes", envKey: "AGY_DART_NOISE_MAX_READ_BYTES", defaultVal: 16384, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.NoiseMaxReadBytes = v.(int) }},
	{name: "reviewMaxReadBytes", envKey: "AGY_DART_REVIEW_MAX_READ_BYTES", defaultVal: 131072, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.ReviewMaxReadBytes = v.(int) }},
	{name: "shellDumpMaxBytes", envKey: "AGY_DART_SHELL_DUMP_MAX_BYTES", defaultVal: 16384, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.ShellDumpMaxBytes = v.(int) }},
	{name: "exemptExtensions", envKey: "AGY_DART_EXEMPT_EXTENSIONS", defaultVal: []string(nil), parse: parseExemptExtensions, apply: func(s *Snapshot, v any) { s.ExemptExtensions = v.([]string) }},
	{name: "exemptPaths", envKey: "AGY_DART_EXEMPT_PATHS", defaultVal: []string(nil), parse: parseExemptPaths, apply: func(s *Snapshot, v any) { s.ExemptPaths = v.([]string) }},
	{name: "maxLineRange", envKey: "AGY_DART_MAX_LINE_RANGE", legacyKey: "CONTEXT_MODE_MAX_LINE_RANGE", defaultVal: 800, parse: posInt(0, 0), apply: func(s *Snapshot, v any) { s.MaxLineRange = v.(int) }},
	{name: "maxOutputBytes", envKey: "AGY_DART_MAX_OUTPUT_BYTES", legacyKey: "CONTEXT_MODE_MAX_OUTPUT_BYTES", defaultVal: 8100, parse: posInt(0, 0), apply: func(s *Snapshot, v any) { s.MaxOutputBytes = v.(int) }},
	{name: "execTimeoutMs", envKey: "AGY_DART_EXEC_TIMEOUT_MS", defaultVal: 120000, parse: posInt(1000, 300000), apply: func(s *Snapshot, v any) { s.ExecTimeoutMs = v.(int) }},
	{name: "execEnvAllowlist", envKey: "AGY_DART_EXEC_ENV_ALLOWLIST", defaultVal: []string(nil), parse: parseEnvNameList, apply: func(s *Snapshot, v any) { s.ExecEnvAllowlist = v.([]string) }},

	{name: "cliFilter", disableKey: "AGY_DART_DISABLE_CLI_FILTER", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.CLIFilter = v.(bool) }},
	{name: "cliFilterAsyncBypassMs", envKey: "AGY_DART_CLI_FILTER_ASYNC_BYPASS_MS", defaultVal: 2000, parse: nonNegInt(0, 60000), apply: func(s *Snapshot, v any) { s.CLIFilterAsyncBypassMs = v.(int) }},
	{name: "outlineDB", disableKey: "AGY_DART_DISABLE_OUTLINE_DB", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.OutlineDB = v.(bool) }},
	{name: "searchCacheTtlMs", envKey: "AGY_DART_SEARCH_CACHE_TTL_MS", defaultVal: 15000, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.SearchCacheTTLMs = v.(int) }},

	{name: "cacheWatch", disableKey: "AGY_DART_DISABLE_CACHE_WATCH", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.CacheWatch = v.(bool) }},
	{name: "cacheWatchInlineAlerts", envKey: "AGY_DART_CACHE_WATCH_INLINE_ALERTS", disableKey: "AGY_DART_DISABLE_CACHE_WATCH_INLINE_ALERTS", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.CacheWatchInlineAlerts = v.(bool) }},
	{name: "quotaWatch", envKey: "AGY_DART_QUOTA_WATCH", disableKey: "AGY_DART_DISABLE_QUOTA_WATCH", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.QuotaWatch = v.(bool) }},
	{name: "thinkingBurnAlert", envKey: "AGY_DART_THINKING_BURN_ALERT", disableKey: "AGY_DART_DISABLE_THINKING_BURN_ALERT", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.ThinkingBurnAlert = v.(bool) }},
	{name: "thinkingBurnMinTokens", envKey: "AGY_DART_THINKING_BURN_MIN_TOKENS", defaultVal: 30000, parse: posInt(1000, 1000000), apply: func(s *Snapshot, v any) { s.ThinkingBurnMinTokens = v.(int) }},
	{name: "thinkingBurnMinCostSharePct", envKey: "AGY_DART_THINKING_BURN_MIN_COST_SHARE_PCT", defaultVal: 60, parse: posInt(1, 100), apply: func(s *Snapshot, v any) { s.ThinkingBurnMinCostSharePct = v.(int) }},
	{name: "postCompactAutoInject", envKey: "AGY_DART_POST_COMPACT_AUTO_INJECT", disableKey: "AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.PostCompactAutoInject = v.(bool) }},
	{name: "postCompactAnchorMaxBytes", envKey: "AGY_DART_POST_COMPACT_ANCHOR_MAX_BYTES", defaultVal: DefaultPostCompactAnchorMaxBytes, parse: posInt(400, 4000), apply: func(s *Snapshot, v any) { s.PostCompactAnchorMaxBytes = v.(int) }},
	{name: "postCompactInlineMaxTokens", envKey: "AGY_DART_POST_COMPACT_INLINE_MAX_TOKENS", defaultVal: 0, parse: nonNegInt(0, 12000), apply: func(s *Snapshot, v any) { s.PostCompactInlineMaxTokens = v.(int) }},
	{name: "highReasoningSoftCompactRatio", envKey: "AGY_DART_HIGH_REASONING_SOFT_COMPACT_RATIO", defaultVal: 0.50, parse: ratioClamped(0.25, 0.75, true), apply: func(s *Snapshot, v any) { s.HighReasoningSoftCompactRatio = v.(float64) }},
	{name: "cacheTtlSec", envKey: "AGY_DART_CACHE_TTL_SEC", defaultVal: (*float64)(nil), parse: posFloatPtr, apply: func(s *Snapshot, v any) { s.CacheTTLSec = v.(*float64) }},
	{name: "windowTokens", envKey: "AGY_DART_WINDOW_TOKENS", defaultVal: (*float64)(nil), parse: posFloatPtr, apply: func(s *Snapshot, v any) { s.WindowTokens = v.(*float64) }},
	{name: "warnTokens", envKey: "AGY_DART_WARN_TOKENS", defaultVal: (*float64)(nil), parse: posFloatPtr, apply: func(s *Snapshot, v any) { s.WarnTokens = v.(*float64) }},
	{name: "criticalTokens", envKey: "AGY_DART_CRITICAL_TOKENS", defaultVal: (*float64)(nil), parse: posFloatPtr, apply: func(s *Snapshot, v any) { s.CriticalTokens = v.(*float64) }},

	{name: "secretRedaction", envKey: "AGY_DART_SECRET_REDACTION", disableKey: "AGY_DART_DISABLE_SECRET_REDACTION", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.SecretRedaction = v.(bool) }},
	{name: "sensitiveFileGuard", envKey: "AGY_DART_SENSITIVE_FILE_GUARD", defaultVal: "off", parse: parseGuardLevel, apply: func(s *Snapshot, v any) { s.SensitiveFileGuard = v.(string) }},
	{name: "allowPrivateUrls", envKey: "AGY_DART_ALLOW_PRIVATE_URLS", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.AllowPrivateURLs = v.(bool) }},

	{name: "stallWatchdog", envKey: "AGY_DART_STALL_WATCHDOG", disableKey: "AGY_DART_DISABLE_STALL_WATCHDOG", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.StallWatchdog = v.(bool) }},
	{name: "watchdogPollMs", envKey: "AGY_DART_WATCHDOG_POLL_MS", defaultVal: 5000, parse: posInt(1000, 60000), apply: func(s *Snapshot, v any) { s.WatchdogPollMs = v.(int) }},
	{name: "watchdogTaskLogWarnBytes", envKey: "AGY_DART_WATCHDOG_TASK_LOG_WARN_BYTES", defaultVal: 5 << 20, parse: nonNegInt(0, 2<<30), apply: func(s *Snapshot, v any) { s.WatchdogTaskLogWarnBytes = v.(int) }},
	{name: "watchdogTaskLogCriticalBytes", envKey: "AGY_DART_WATCHDOG_TASK_LOG_CRITICAL_BYTES", defaultVal: 10 << 20, parse: nonNegInt(0, 2<<30), apply: func(s *Snapshot, v any) { s.WatchdogTaskLogCriticalBytes = v.(int) }},
	{name: "watchdogSuspectRatio", envKey: "AGY_DART_WATCHDOG_SUSPECT_RATIO", defaultVal: 0.6, parse: ratioClamped(0.25, 0.95, false), apply: func(s *Snapshot, v any) { s.WatchdogSuspectRatio = v.(float64) }},
	{name: "watchdogLlmLowSec", envKey: "AGY_DART_WATCHDOG_LLM_LOW_SEC", defaultVal: 120, parse: posInt(15, 3600), apply: func(s *Snapshot, v any) { s.WatchdogLlmLowSec = v.(int) }},
	{name: "watchdogLlmHighSec", envKey: "AGY_DART_WATCHDOG_LLM_HIGH_SEC", defaultVal: 240, parse: posInt(30, 7200), apply: func(s *Snapshot, v any) { s.WatchdogLlmHighSec = v.(int) }},
	{name: "watchdogLlmMultimodalSec", envKey: "AGY_DART_WATCHDOG_LLM_MULTIMODAL_SEC", defaultVal: 360, parse: posInt(30, 7200), apply: func(s *Snapshot, v any) { s.WatchdogLlmMultimodalSec = v.(int) }},
	{name: "watchdogLlmReasoningSec", envKey: "AGY_DART_WATCHDOG_LLM_REASONING_SEC", defaultVal: 600, parse: posInt(30, 7200), apply: func(s *Snapshot, v any) { s.WatchdogLlmReasoningSec = v.(int) }},
	{name: "watchdogLlmCompoundSec", envKey: "AGY_DART_WATCHDOG_LLM_COMPOUND_SEC", defaultVal: 900, parse: posInt(60, 14400), apply: func(s *Snapshot, v any) { s.WatchdogLlmCompoundSec = v.(int) }},
	{name: "watchdogToolCmdSec", envKey: "AGY_DART_WATCHDOG_TOOL_CMD_SEC", defaultVal: 300, parse: posInt(30, 7200), apply: func(s *Snapshot, v any) { s.WatchdogToolCmdSec = v.(int) }},
	{name: "watchdogToolFastSec", envKey: "AGY_DART_WATCHDOG_TOOL_FAST_SEC", defaultVal: 90, parse: posInt(15, 3600), apply: func(s *Snapshot, v any) { s.WatchdogToolFastSec = v.(int) }},
	{name: "watchdogSubagentSec", envKey: "AGY_DART_WATCHDOG_SUBAGENT_SEC", defaultVal: 1200, parse: posInt(60, 14400), apply: func(s *Snapshot, v any) { s.WatchdogSubagentSec = v.(int) }},
	{name: "watchdogDesktopNotify", envKey: "AGY_DART_WATCHDOG_DESKTOP_NOTIFY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.WatchdogDesktopNotify = v.(bool) }},
	{name: "watchdogNotifyCooldownSec", envKey: "AGY_DART_WATCHDOG_NOTIFY_COOLDOWN_SEC", defaultVal: 300, parse: posInt(30, 3600), apply: func(s *Snapshot, v any) { s.WatchdogNotifyCooldownSec = v.(int) }},
	{name: "idleWakeupGuard", envKey: "AGY_DART_IDLE_WAKEUP_GUARD", disableKey: "AGY_DART_DISABLE_IDLE_WAKEUP_GUARD", defaultVal: "block", parse: parseIdleWakeupGuard, apply: func(s *Snapshot, v any) { s.IdleWakeupGuard = v.(string) }},
	{name: "idleWakeupDesktopNotify", envKey: "AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.IdleWakeupDesktopNotify = v.(bool) }},
	{name: "idleWakeupSpinCooldownSec", envKey: "AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC", defaultVal: 300, parse: nonNegInt(60, 1800), apply: func(s *Snapshot, v any) { s.IdleWakeupSpinCooldownSec = v.(int) }},
	{name: "daemonAutoPromoteMinTimeoutSec", envKey: "AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC", defaultVal: 1800, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.DaemonAutoPromoteMinTimeoutSec = v.(int) }},
	{name: "ttlDesktopNotify", envKey: "AGY_DART_TTL_DESKTOP_NOTIFY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.TTLDesktopNotify = v.(bool) }},
	{name: "ttlNotifyLeadSec", envKey: "AGY_DART_TTL_NOTIFY_LEAD_SEC", defaultVal: 60, parse: posInt(15, 300), apply: func(s *Snapshot, v any) { s.TTLNotifyLeadSec = v.(int) }},
	{name: "ttlNotifyMinTokens", envKey: "AGY_DART_TTL_NOTIFY_MIN_TOKENS", defaultVal: 60000, parse: posInt(4000, 500000), apply: func(s *Snapshot, v any) { s.TTLNotifyMinTokens = v.(int) }},
	{name: "ttlKeepalive", envKey: "AGY_DART_TTL_KEEPALIVE", disableKey: "AGY_DART_DISABLE_TTL_KEEPALIVE", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.TTLKeepalive = v.(bool) }},
	{name: "ttlKeepaliveMaxCount", envKey: "AGY_DART_TTL_KEEPALIVE_MAX_COUNT", defaultVal: 1, parse: nonNegInt(0, 20), apply: func(s *Snapshot, v any) { s.TTLKeepaliveMaxCount = v.(int) }},
	{name: "ttlKeepaliveIntervalSec", envKey: "AGY_DART_TTL_KEEPALIVE_INTERVAL_SEC", defaultVal: 0, parse: parseKeepaliveInterval, apply: func(s *Snapshot, v any) { s.TTLKeepaliveIntervalSec = v.(int) }},
	{name: "ttlKeepaliveLeadSec", envKey: "AGY_DART_TTL_KEEPALIVE_LEAD_SEC", defaultVal: 60, parse: posInt(10, 180), apply: func(s *Snapshot, v any) { s.TTLKeepaliveLeadSec = v.(int) }},
	{name: "ttlKeepaliveMinRemainSec", envKey: "AGY_DART_TTL_KEEPALIVE_MIN_REMAIN_SEC", defaultVal: 15, parse: nonNegInt(0, 120), apply: func(s *Snapshot, v any) { s.TTLKeepaliveMinRemainSec = v.(int) }},
	{name: "ttlKeepaliveMinContextPct", envKey: "AGY_DART_TTL_KEEPALIVE_MIN_CONTEXT_PCT", defaultVal: 15, parse: nonNegInt(0, 100), apply: func(s *Snapshot, v any) { s.TTLKeepaliveMinContextPct = v.(int) }},
	{name: "ttlKeepaliveMinTokens", envKey: "AGY_DART_TTL_KEEPALIVE_MIN_TOKENS", defaultVal: 0, parse: nonNegInt(0, 500000), apply: func(s *Snapshot, v any) { s.TTLKeepaliveMinTokens = v.(int) }},
	{name: "watermarkDesktopNotify", envKey: "AGY_DART_WATERMARK_DESKTOP_NOTIFY", defaultVal: (*bool)(nil), parse: boolPtrVal, apply: func(s *Snapshot, v any) { s.WatermarkDesktopNotify = v.(*bool) }},
	{name: "toolLoading", envKey: "AGY_DART_TOOL_LOADING", defaultVal: "fast-eager", parse: parseToolLoading, apply: func(s *Snapshot, v any) { s.ToolLoading = v.(string) }},
	{name: "autoUpdateCheck", envKey: "AGY_DART_AUTO_UPDATE_CHECK", disableKey: "AGY_DART_DISABLE_AUTO_UPDATE_CHECK", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.AutoUpdateCheck = v.(bool) }},
	{name: "autoUpdateInstall", envKey: "AGY_DART_AUTO_UPDATE_INSTALL", disableKey: "AGY_DART_DISABLE_AUTO_UPDATE_INSTALL", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.AutoUpdateInstall = v.(bool) }},
	{name: "safetyAudit", envKey: "AGY_DART_SAFETY_AUDIT", disableKey: "AGY_DART_DISABLE_SAFETY_AUDIT", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.SafetyAudit = v.(bool) }},
	{name: "safetyDesktopNotify", envKey: "AGY_DART_SAFETY_DESKTOP_NOTIFY", disableKey: "AGY_DART_DISABLE_SAFETY_DESKTOP_NOTIFY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.SafetyDesktopNotify = v.(bool) }},
	{name: "safetyLogPaths", envKey: "AGY_DART_SAFETY_LOG_PATHS", defaultVal: []string(nil), parse: parseSafetyLogPaths, apply: func(s *Snapshot, v any) { s.SafetyLogPaths = v.([]string) }},
	{name: "safetyStatePath", envKey: "AGY_DART_SAFETY_STATE_PATH", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.SafetyStatePath = v.(string) }},
	{name: "safetyWindowHours", envKey: "AGY_DART_SAFETY_WINDOW_HOURS", defaultVal: 5, parse: posInt(1, 24), apply: func(s *Snapshot, v any) { s.SafetyWindowHours = v.(int) }},
	{name: "safetyPrecheckWarnCount", envKey: "AGY_DART_SAFETY_PRECHECK_WARN", defaultVal: 3500, parse: posInt(100, 50000), apply: func(s *Snapshot, v any) { s.SafetyPrecheckWarnCount = v.(int) }},
	{name: "safetyPrecheckLimit", envKey: "AGY_DART_SAFETY_PRECHECK_LIMIT", defaultVal: 4400, parse: posInt(100, 100000), apply: func(s *Snapshot, v any) { s.SafetyPrecheckLimit = v.(int) }},
	{name: "safetyHeavyBurstCount", envKey: "AGY_DART_SAFETY_HEAVY_BURST_COUNT", defaultVal: 3, parse: posInt(2, 100), apply: func(s *Snapshot, v any) { s.SafetyHeavyBurstCount = v.(int) }},
	{name: "safetyHeavyBurstWindowMin", envKey: "AGY_DART_SAFETY_HEAVY_BURST_WINDOW_MIN", defaultVal: 5, parse: posInt(1, 60), apply: func(s *Snapshot, v any) { s.SafetyHeavyBurstWindowMin = v.(int) }},
	{name: "safetyStickyCharThreshold", envKey: "AGY_DART_SAFETY_STICKY_CHARS", defaultVal: 150000, parse: posInt(10000, 1000000), apply: func(s *Snapshot, v any) { s.SafetyStickyCharThreshold = v.(int) }},

	{name: "memoryBank", envKey: "AGY_DART_MEMORY_BANK", disableKey: "AGY_DART_DISABLE_MEMORY_BANK", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.MemoryBank = v.(bool) }},
	{name: "memoryDir", envKey: "AGY_DART_MEMORY_DIR", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.MemoryDir = v.(string) }},
	{name: "memoryAutoDistill", envKey: "AGY_DART_MEMORY_AUTO_DISTILL", disableKey: "AGY_DART_DISABLE_MEMORY_AUTO_DISTILL", defaultVal: true, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.MemoryAutoDistill = v.(bool) }},
	{name: "memoryMaxIndexLines", envKey: "AGY_DART_MEMORY_MAX_INDEX_LINES", defaultVal: 200, parse: posInt(20, 500), apply: func(s *Snapshot, v any) { s.MemoryMaxIndexLines = v.(int) }},
	{name: "memoryMaxTopicBytes", envKey: "AGY_DART_MEMORY_MAX_TOPIC_BYTES", defaultVal: 32768, parse: posInt(4096, 262144), apply: func(s *Snapshot, v any) { s.MemoryMaxTopicBytes = v.(int) }},

	{name: "remoteNotifyEnabled", envKey: "AGY_DART_REMOTE_NOTIFY", disableKey: "AGY_DART_DISABLE_REMOTE_NOTIFY", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.RemoteNotifyEnabled = v.(bool) }},
	{name: "remoteNotifyChannel", envKey: "AGY_DART_REMOTE_NOTIFY_CHANNEL", defaultVal: "webhook", parse: parseRemoteChannel, apply: func(s *Snapshot, v any) { s.RemoteNotifyChannel = v.(string) }},
	{name: "remoteNotifyUrl", envKey: "AGY_DART_REMOTE_NOTIFY_URL", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.RemoteNotifyURL = v.(string) }},
	{name: "remoteNotifyToken", envKey: "AGY_DART_REMOTE_NOTIFY_TOKEN", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.RemoteNotifyToken = v.(string) }},
	{name: "remoteNotifyTarget", envKey: "AGY_DART_REMOTE_NOTIFY_TARGET", defaultVal: "", parse: parseStrVal, apply: func(s *Snapshot, v any) { s.RemoteNotifyTarget = v.(string) }},
	{name: "remoteNotifyEvents", envKey: "AGY_DART_REMOTE_NOTIFY_EVENTS", defaultVal: []string{"stall", "safety_monitor", "watermark_critical", "keepalive_exhausted"}, parse: parseRemoteEvents, apply: func(s *Snapshot, v any) { s.RemoteNotifyEvents = v.([]string) }},
	{name: "remoteNotifyCooldownSec", envKey: "AGY_DART_REMOTE_NOTIFY_COOLDOWN_SEC", defaultVal: 300, parse: posInt(30, 3600), apply: func(s *Snapshot, v any) { s.RemoteNotifyCooldownSec = v.(int) }},
	{name: "remoteNotifyTimeoutMs", envKey: "AGY_DART_REMOTE_NOTIFY_TIMEOUT_MS", defaultVal: 5000, parse: posInt(1000, 15000), apply: func(s *Snapshot, v any) { s.RemoteNotifyTimeoutMs = v.(int) }},
	{name: "popoutBrowser", envKey: "AGY_DART_POPOUT_BROWSER", defaultVal: "auto", parse: parsePopoutBrowser, apply: func(s *Snapshot, v any) { s.PopoutBrowser = v.(string) }},
	{name: "popoutBrowserPath", envKey: "AGY_DART_POPOUT_BROWSER_PATH", defaultVal: "", parse: parsePopoutBrowserPath, apply: func(s *Snapshot, v any) { s.PopoutBrowserPath = v.(string) }},
	{name: "islandAutoLaunch", envKey: "AGY_DART_ISLAND_AUTO_LAUNCH", defaultVal: false, parse: parseBoolVal, apply: func(s *Snapshot, v any) { s.IslandAutoLaunch = v.(bool) }},
	{name: "uiLang", envKey: "AGY_DART_LANG", defaultVal: "en", parse: parseUILang, apply: func(s *Snapshot, v any) { s.UILang = v.(string) }},
	{name: "maxDatabaseSizeMB", envKey: "AGY_DART_MAX_DB_SIZE_MB", legacyKey: "CONTEXT_MODE_MAX_DATABASE_SIZE_MB", defaultVal: 500, parse: nonNegInt(0, 0), apply: func(s *Snapshot, v any) { s.MaxDatabaseSizeMB = v.(int) }},
}

func Load(env Env) Snapshot {
	if env == nil {
		env = OSEnv()
	}
	cfgPath := ConfigPath(env)
	rawCfg, exists, cfgErr := readConfigFile(cfgPath)
	return resolveSnapshot(env, cfgPath, rawCfg, exists, cfgErr)
}

func LoadWithWorkspace(env Env, workspaceDir string) Snapshot {
	snap := Load(env)
	return ApplyWorkspaceLocal(snap, workspaceDir)
}

func readConfigFile(cfgPath string) (map[string]any, bool, string) {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, ""
		}
		return nil, true, err.Error()
	}
	return parseConfigJSON(raw)
}

func parseConfigJSON(raw []byte) (map[string]any, bool, string) {
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, true, err.Error()
	}
	obj, ok := parsed.(map[string]any)
	if !ok || obj == nil {
		return nil, true, "config.json root must be a JSON object"
	}
	return obj, true, ""
}

func resolveSnapshot(env Env, cfgPath string, rawCfg map[string]any, exists bool, cfgErr string) Snapshot {
	snap := Snapshot{
		ConfigPath:  cfgPath,
		FileExists:  exists,
		ConfigError: cfgErr,
		src:         make(map[string]Source, len(keys)),
		values:      make(map[string]any, len(keys)),
	}

	for _, spec := range keys {
		val := spec.defaultVal
		src := SourceDefault
		var invalidGuardRaw string
		invalidGuardSrc := SourceDefault

		if rawCfg != nil {
			// JSON null is treated as unset across all keys; non-null invalid
			// values (including "" and whitespace) fail closed below.
			if fileRaw, ok := rawCfg[spec.name]; ok && fileRaw != nil {
				if parsed, valid := spec.parse(fileRaw, false); valid {
					val = parsed
					src = SourceFile
				} else if spec.name == "sensitiveFileGuard" {
					val = "deny"
					src = SourceFile
					invalidGuardRaw = fmt.Sprint(fileRaw)
					invalidGuardSrc = SourceFile
				}
			} else if spec.name == "ttlKeepalive" {
				if maxRaw, ok := rawCfg["ttlKeepaliveMaxCount"]; ok {
					if maxVal, valid := nonNegInt(0, 20)(maxRaw, false); valid && maxVal.(int) > 0 {
						val = true
						src = SourceFile
					}
				}
			}
		}

		if spec.legacyKey != "" {
			if raw, ok := env.Lookup(spec.legacyKey); ok {
				if parsed, valid := spec.parse(raw, true); valid {
					val = parsed
					src = SourceEnvLegacy
				}
			}
		}

		if spec.altEnvKey != "" {
			if raw, ok := env.Lookup(spec.altEnvKey); ok {
				if parsed, valid := spec.parse(raw, true); valid {
					val = parsed
					src = SourceEnv
				}
			}
		}

		if spec.envKey != "" {
			if raw, ok := env.Lookup(spec.envKey); ok {
				if parsed, valid := spec.parse(raw, true); valid {
					val = parsed
					src = SourceEnv
					invalidGuardRaw = ""
					invalidGuardSrc = SourceDefault
				} else if spec.name == "sensitiveFileGuard" && strings.TrimSpace(raw) != "" {
					// Blank/whitespace env vars are treated as unset (shell wrapper convention).
					val = "deny"
					src = SourceEnv
					invalidGuardRaw = raw
					invalidGuardSrc = SourceEnv
				}
			}
		}

		if spec.disableKey != "" {
			if raw, ok := env.Lookup(spec.disableKey); ok {
				if parsed, valid := parseBoolVal(raw, true); valid {
					b := parsed.(bool)
					if spec.name == "idleWakeupGuard" {
						if b {
							val = "off"
							src = SourceEnvDisable
						}
					} else if b || src == SourceDefault || src == SourceFile {
						val = !b
						src = SourceEnvDisable
					}
				}
			}
		}

		spec.apply(&snap, val)
		if spec.name == "sensitiveFileGuard" && invalidGuardSrc != SourceDefault {
			snap.SensitiveFileGuardInvalidValue = invalidGuardRaw
			snap.SensitiveFileGuardInvalidSource = invalidGuardSrc
		}
		snap.src[spec.name] = src
		snap.values[spec.name] = val
	}

	return snap
}

// SensitiveFileGuardReason describes why sensitiveFileGuard is blocking non-hook access.
func (s Snapshot) SensitiveFileGuardReason() string {
	if s.SensitiveFileGuardInvalidSource != SourceDefault {
		return fmt.Sprintf("invalid sensitiveFileGuard %q (%s) coerced to 'deny'", s.SensitiveFileGuardInvalidValue, s.SensitiveFileGuardInvalidSource)
	}
	switch strings.ToLower(strings.TrimSpace(s.SensitiveFileGuard)) {
	case "deny":
		return "sensitiveFileGuard is set to 'deny'"
	case "warn":
		return "sensitiveFileGuard is set to 'warn' (non-hook tools fail closed; use 'off' to allow explicit file access)"
	case "":
		return "sensitiveFileGuard is empty (failing closed)"
	default:
		return fmt.Sprintf("sensitiveFileGuard is set to %q (failing closed)", s.SensitiveFileGuard)
	}
}
