// Package islandwin hosts the pure-Go Windows Dynamic Island ("agy-dart island").
// "The C++ island" in its comments is the standalone program this port
// replaced; its sources remain in git history.
//
// config.go is a 1:1 port of the C++ island's config.{h,cpp}: it parses
// the AGY_DART_ISLAND_* environment contract, validates every untrusted
// value (loopback-only API base, drive-rooted local paths, mutex suffixes)
// and owns the 128 KiB rolling crash log. It is platform independent and
// uses no Windows syscalls so it can be tested on any GOOS.
package islandwin

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Environment contract shared with internal/sidecar/popout.go. The URL and
// token travel only through the environment, never through argv.
const (
	EnvAPIBase     = "AGY_DART_ISLAND_API_BASE"
	EnvToken       = "AGY_DART_ISLAND_TOKEN"
	EnvTheme       = "AGY_DART_ISLAND_THEME"
	EnvPalette     = "AGY_DART_ISLAND_PALETTE"
	EnvLang        = "AGY_DART_ISLAND_LANG"
	EnvPin         = "AGY_DART_ISLAND_PIN"
	EnvShowQuota   = "AGY_DART_ISLAND_SHOW_QUOTA"
	EnvHostOnly    = "AGY_DART_ISLAND_HOST_ONLY"
	EnvAutoLaunch  = "AGY_DART_ISLAND_AUTO_LAUNCH"
	EnvConvID      = "AGY_DART_ISLAND_CONV_ID"
	EnvDemo        = "AGY_DART_ISLAND_DEMO"
	EnvParentPID   = "AGY_DART_ISLAND_PARENT_PID"
	EnvLogPath     = "AGY_DART_ISLAND_LOG_PATH"
	EnvMutexSuffix = "AGY_DART_ISLAND_MUTEX_SUFFIX"
	EnvSmokeExitMs = "AGY_DART_ISLAND_SMOKE_EXIT_MS"
	EnvDemoDumpDir = "AGY_DART_ISLAND_DEMO_DUMP_DIR"
)

// EnvNames lists every AGY_DART_ISLAND_* variable the island reads.
var EnvNames = [...]string{
	EnvAPIBase, EnvToken, EnvTheme, EnvPalette, EnvLang, EnvPin,
	EnvShowQuota, EnvHostOnly, EnvAutoLaunch, EnvConvID, EnvDemo,
	EnvParentPID, EnvLogPath, EnvMutexSuffix, EnvSmokeExitMs, EnvDemoDumpDir,
}

// CrashLogFileName is the fallback crash log file name inside the temp dir.
const CrashLogFileName = "agy-dart-island-crash.log"

// IslandConfig is the validated launch configuration.
type IslandConfig struct {
	APIBase        string
	APIHost        string
	APIPort        uint16
	APIToken       string
	InitTheme      string
	InitPalette    string
	InitLang       string
	InitPin        bool
	InitShowQuota  bool
	InitHostOnly   bool
	InitAutoLaunch bool
	InitConvID     string
	ParentPID      uint32
	CrashLogPath   string
	IsDemoMode     bool
	DockPosition   string
	SmokeExitMs    int
	DemoDumpDir    string
	MutexSuffix    string
}

func defaultConfig() IslandConfig {
	return IslandConfig{
		InitTheme:     "light",
		InitPalette:   "macaron",
		InitLang:      "zh",
		InitPin:       true,
		InitShowQuota: true,
		InitHostOnly:  true,
		DockPosition:  "top-center",
	}
}

func isTrimSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// trimASCII mirrors TrimAscii/TrimWide: strips only space, tab, CR and LF.
func trimASCII(s string) string {
	b := 0
	for b < len(s) && isTrimSpace(s[b]) {
		b++
	}
	e := len(s)
	for e > b && isTrimSpace(s[e-1]) {
		e--
	}
	return s[b:e]
}

// toLowerASCII mirrors ToLowerAscii: folds only A-Z.
func toLowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			buf := []byte(s)
			for j := i; j < len(buf); j++ {
				if buf[j] >= 'A' && buf[j] <= 'Z' {
					buf[j] += 'a' - 'A'
				}
			}
			return string(buf)
		}
	}
	return s
}

// utf16Len returns the length of s in UTF-16 code units, matching the
// std::wstring::size() checks in the C++ original.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r) // invalid bytes decode to U+FFFD, one unit
	}
	return n
}

// ParseSafeLoopbackBase accepts only http://127.0.0.1:<port>,
// http://localhost:<port> or http://[::1]:<port> (optional trailing slashes).
func ParseSafeLoopbackBase(raw string) (host string, port uint16, ok bool) {
	s := trimASCII(raw)
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	if len(s) < 10 || len(s) > 256 {
		return "", 0, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7F || c == '@' || c == '?' || c == '#' || c == '\\' {
			return "", 0, false
		}
	}
	if toLowerASCII(s[:7]) != "http://" {
		return "", 0, false
	}
	authority := s[7:]
	if authority == "" || strings.IndexByte(authority, '/') >= 0 {
		return "", 0, false
	}

	var portStr string
	if authority[0] == '[' {
		closeBracket := strings.IndexByte(authority, ']')
		if closeBracket < 0 {
			return "", 0, false
		}
		host = toLowerASCII(authority[1:closeBracket])
		if host != "::1" {
			return "", 0, false
		}
		if closeBracket+1 >= len(authority) || authority[closeBracket+1] != ':' {
			return "", 0, false
		}
		portStr = authority[closeBracket+2:]
	} else {
		colon := strings.IndexByte(authority, ':')
		if colon < 0 {
			return "", 0, false
		}
		host = toLowerASCII(authority[:colon])
		if host != "127.0.0.1" && host != "localhost" {
			return "", 0, false
		}
		portStr = authority[colon+1:]
	}

	if portStr == "" || len(portStr) > 5 {
		return "", 0, false
	}
	var p uint32
	for i := 0; i < len(portStr); i++ {
		c := portStr[i]
		if c < '0' || c > '9' {
			return "", 0, false
		}
		p = p*10 + uint32(c-'0')
	}
	if p < 1 || p > 65535 {
		return "", 0, false
	}
	return host, uint16(p), true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func hasIllegalWinPathChars(p string) bool {
	// Index in UTF-16 units so the "':' only at index 1" rule matches C++.
	idx := 0
	for _, r := range p {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		switch r {
		case '<', '>', '"', '|', '?', '*':
			return true
		case ':':
			if idx != 1 {
				return true
			}
		}
		idx += utf16.RuneLen(r)
	}
	return false
}

func hasDotDotSegment(p string) bool {
	for {
		next := strings.IndexAny(p, `\/`)
		seg := p
		if next >= 0 {
			seg = p[:next]
		}
		if seg == ".." {
			return true
		}
		if next < 0 {
			return false
		}
		p = p[next+1:]
	}
}

func isSafeRootedLocalPath(p string) bool {
	if p == "" || utf16Len(p) > 512 {
		return false
	}
	if hasIllegalWinPathChars(p) {
		return false
	}
	if len(p) >= 2 && ((p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/')) {
		return false // Reject UNC / device paths
	}
	if len(p) < 3 || !isASCIIAlpha(p[0]) || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false // Require explicit drive-rooted path
	}
	return !hasDotDotSegment(p)
}

func isSep(c byte) bool { return c == '\\' || c == '/' }

// ResolveSafeCrashLogPath returns raw when it is a safe drive-rooted file
// path, otherwise <fallbackDir>\agy-dart-island-crash.log. An empty
// fallbackDir uses os.TempDir().
func ResolveSafeCrashLogPath(raw, fallbackDir string) string {
	baseDir := fallbackDir
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	if baseDir != "" && !isSep(baseDir[len(baseDir)-1]) {
		sep := `\`
		if strings.ContainsRune(baseDir, '/') && !strings.ContainsRune(baseDir, '\\') {
			sep = "/"
		}
		baseDir += sep
	}
	fallback := baseDir + CrashLogFileName

	p := trimASCII(raw)
	if !isSafeRootedLocalPath(p) {
		return fallback
	}
	if isSep(p[len(p)-1]) {
		return fallback // a log file path must not end with a separator
	}
	return p
}

// ValidateSafeLocalDirPath validates a drive-rooted directory path and strips
// trailing separators (never below the "X:\" root).
func ValidateSafeLocalDirPath(raw string) (normalized string, ok bool) {
	p := trimASCII(raw)
	if !isSafeRootedLocalPath(p) {
		return "", false
	}
	for len(p) > 3 && isSep(p[len(p)-1]) {
		p = p[:len(p)-1]
	}
	return p, true
}

// ParseSmokeExitMs returns a value in [200, 30000] or 0 when invalid.
func ParseSmokeExitMs(raw string) int {
	s := trimASCII(raw)
	if s == "" || len(s) > 6 {
		return 0
	}
	val := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0
		}
		val = val*10 + int(c-'0')
	}
	if val < 200 || val > 30000 {
		return 0
	}
	return val
}

// SanitizeMutexSuffix returns raw (trimmed) when it matches
// ^[A-Za-z0-9_-]{1,32}$, otherwise "".
func SanitizeMutexSuffix(raw string) string {
	s := trimASCII(raw)
	if s == "" || len(s) > 32 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return ""
		}
	}
	return s
}

// BuildSingleInstanceMutexName returns the Local\ named mutex for the
// single-instance guard, optionally suffixed with a sanitized suffix.
func BuildSingleInstanceMutexName(isDemoMode bool, suffix string) string {
	name := `Local\AgyDartCompanionIsland`
	if isDemoMode {
		name = `Local\AgyDartCompanionIslandDemo`
	}
	if clean := SanitizeMutexSuffix(suffix); clean != "" {
		name += "_" + clean
	}
	return name
}

// IsHostProcessImagePath reports whether fullPath is an Antigravity host
// executable (or its bundled electron.exe).
func IsHostProcessImagePath(fullPath string) bool {
	trimmed := trimASCII(fullPath)
	if trimmed == "" {
		return false
	}
	norm := strings.ReplaceAll(trimmed, "/", `\`)
	fileName := norm
	if slash := strings.LastIndexByte(norm, '\\'); slash >= 0 {
		fileName = norm[slash+1:]
	}
	lowerFile := toLowerASCII(fileName)
	lowerFile = strings.TrimSuffix(lowerFile, ".exe")
	switch lowerFile {
	case "antigravity", "antigravity ide", "antigravity-ide", "antigravity-desktop":
		return true
	case "electron":
		lowerPath := toLowerASCII(norm)
		return strings.Contains(lowerPath, `\antigravity\`) || strings.Contains(lowerPath, `\antigravity ide\`)
	}
	return false
}

// IsValidPalette reports whether p is one of the eight shipped palettes.
func IsValidPalette(p string) bool {
	switch p {
	case "macaron", "sakura", "unit00", "kairos", "pandora", "echo3", "candy", "classic":
		return true
	}
	return false
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// LoadConfigFromEnv builds an IslandConfig from lookupEnv and the CLI args.
// Only the --dock=top-center|top-right flag is honoured from args; tokens and
// URLs are never read from argv. args may include or omit the program name.
func LoadConfigFromEnv(args []string, lookupEnv func(string) (string, bool)) IslandConfig {
	get := func(name string) string {
		if lookupEnv == nil {
			return ""
		}
		v, _ := lookupEnv(name)
		return v
	}

	cfg := defaultConfig()

	rawAPIBase := trimASCII(get(EnvAPIBase))
	for len(rawAPIBase) > 0 && rawAPIBase[len(rawAPIBase)-1] == '/' {
		rawAPIBase = rawAPIBase[:len(rawAPIBase)-1]
	}
	cfg.APIBase = rawAPIBase
	cfg.APIHost, cfg.APIPort, _ = ParseSafeLoopbackBase(cfg.APIBase)

	cfg.APIToken = trimASCII(get(EnvToken))

	if toLowerASCII(trimASCII(get(EnvTheme))) == "mocha" {
		cfg.InitTheme = "mocha"
	}
	if palette := toLowerASCII(trimASCII(get(EnvPalette))); IsValidPalette(palette) {
		cfg.InitPalette = palette
	}
	if toLowerASCII(trimASCII(get(EnvLang))) == "en" {
		cfg.InitLang = "en"
	}

	cfg.InitPin = trimASCII(get(EnvPin)) != "0"
	cfg.InitShowQuota = trimASCII(get(EnvShowQuota)) != "0"
	cfg.InitHostOnly = trimASCII(get(EnvHostOnly)) != "0"
	cfg.InitAutoLaunch = trimASCII(get(EnvAutoLaunch)) == "1"

	cfg.InitConvID = truncateUTF8(trimASCII(get(EnvConvID)), 128)

	cfg.IsDemoMode = trimASCII(get(EnvDemo)) == "1"

	if rawPid := trimASCII(get(EnvParentPID)); rawPid != "" && len(rawPid) <= 10 {
		var parsed uint64
		ok := true
		for i := 0; i < len(rawPid); i++ {
			c := rawPid[i]
			if c < '0' || c > '9' {
				ok = false
				break
			}
			parsed = parsed*10 + uint64(c-'0')
		}
		if ok && parsed > 1 && parsed <= 0xFFFFFFFF {
			cfg.ParentPID = uint32(parsed)
		}
	}

	cfg.CrashLogPath = ResolveSafeCrashLogPath(get(EnvLogPath), "")
	cfg.MutexSuffix = SanitizeMutexSuffix(get(EnvMutexSuffix))

	// Demo-only test hooks (strictly ignored unless AGY_DART_ISLAND_DEMO=1).
	if cfg.IsDemoMode {
		cfg.SmokeExitMs = ParseSmokeExitMs(get(EnvSmokeExitMs))
		if dumpDir, ok := ValidateSafeLocalDirPath(get(EnvDemoDumpDir)); ok {
			cfg.DemoDumpDir = dumpDir
		}
	}

	for _, a := range args {
		switch toLowerASCII(trimASCII(a)) {
		case "--dock=top-right":
			cfg.DockPosition = "top-right"
		case "--dock=top-center":
			cfg.DockPosition = "top-center"
		}
	}
	return cfg
}

// LoadConfigFromOSEnv is LoadConfigFromEnv backed by os.LookupEnv.
func LoadConfigFromOSEnv(args []string) IslandConfig {
	return LoadConfigFromEnv(args, os.LookupEnv)
}

// CrashLogMaxBytes is the rolling crash log cap; reaching it truncates the
// file before the next write.
const CrashLogMaxBytes = 131072

// CrashLogger is a mutex-guarded rolling crash log. The zero value is
// disabled until Configure is called with a non-empty path.
type CrashLogger struct {
	mu   sync.Mutex
	path string
}

// Configure sets the log path; an empty (after trim) path is ignored.
func (l *CrashLogger) Configure(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := trimASCII(path); p != "" {
		l.path = p
	}
}

// Path returns the configured log path.
func (l *CrashLogger) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Log appends "<UTC ts> [source] detail\r\n", truncating the file first when
// it has reached CrashLogMaxBytes. Failures are swallowed (fail-open).
func (l *CrashLogger) Log(source, detail string) {
	l.logAt(time.Now(), source, detail)
}

func (l *CrashLogger) logAt(now time.Time, source, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.path == "" {
		return
	}
	if source == "" {
		source = "unknown"
	}
	var b strings.Builder
	b.Grow(64 + len(source) + len(detail))
	b.WriteString(now.UTC().Format("2006-01-02T15:04:05.000Z"))
	b.WriteString(" [")
	b.WriteString(source)
	b.WriteString("] ")
	b.WriteString(detail)
	b.WriteString("\r\n")

	_ = os.MkdirAll(filepath.Dir(l.path), 0o755)

	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if fi, err := os.Stat(l.path); err == nil && fi.Size() >= CrashLogMaxBytes {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(l.path, flags, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(b.String())
	_ = f.Close()
}

var defaultCrashLog CrashLogger

// ConfigureCrashLog configures the process-wide crash log.
func ConfigureCrashLog(path string) { defaultCrashLog.Configure(path) }

// GetCrashLogPath returns the process-wide crash log path.
func GetCrashLogPath() string { return defaultCrashLog.Path() }

// LogCrash writes one line to the process-wide crash log.
func LogCrash(source, detail string) { defaultCrashLog.Log(source, detail) }
