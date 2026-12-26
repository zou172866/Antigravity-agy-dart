package sandbox

import (
	"agy-dart/internal/lazyre"
	"net/url"
	"os"
	"runtime"
	"strings"
)

var safeChildEnvAllowlist = map[string]bool{
	"PATH":                    true,
	"PATHEXT":                 true,
	"COMSPEC":                 true,
	"PSMODULEPATH":            true,
	"SYSTEMROOT":              true,
	"SYSTEMDRIVE":             true,
	"WINDIR":                  true,
	"OS":                      true,
	"TEMP":                    true,
	"TMP":                     true,
	"TMPDIR":                  true,
	"HOME":                    true,
	"USERPROFILE":             true,
	"HOMEDRIVE":               true,
	"HOMEPATH":                true,
	"APPDATA":                 true,
	"LOCALAPPDATA":            true,
	"PROGRAMDATA":             true,
	"PROGRAMFILES":            true,
	"PROGRAMFILES(X86)":       true,
	"PROGRAMW6432":            true,
	"COMMONPROGRAMFILES":      true,
	"COMMONPROGRAMFILES(X86)": true,
	"PUBLIC":                  true,
	"NUMBER_OF_PROCESSORS":    true,
	"PROCESSOR_ARCHITECTURE":  true,
	"PROCESSOR_IDENTIFIER":    true,
	"COMPUTERNAME":            true,
	"USERNAME":                true,
	"USER":                    true,
	"LOGNAME":                 true,
	"SHELL":                   true,
	"PWD":                     true,
	"LANG":                    true,
	"LANGUAGE":                true,
	"TZ":                      true,
	"TERM":                    true,
	"COLORTERM":               true,
	"NO_COLOR":                true,
	"FORCE_COLOR":             true,
	"CI":                      true,
	"NODE_ENV":                true,
	"NODE_PATH":               true,
	"NODE_OPTIONS":            true,
	"NODE_EXTRA_CA_CERTS":     true,
	"NVM_HOME":                true,
	"NVM_SYMLINK":             true,
	"NVM_DIR":                 true,
	"FNM_DIR":                 true,
	"VOLTA_HOME":              true,
	"PNPM_HOME":               true,
	"BUN_INSTALL":             true,
	"DENO_DIR":                true,
	"PYTHONHOME":              true,
	"PYTHONPATH":              true,
	"PYTHONIOENCODING":        true,
	"PYTHONUTF8":              true,
	"PYENV_ROOT":              true,
	"VIRTUAL_ENV":             true,
	"CONDA_PREFIX":            true,
	"CONDA_DEFAULT_ENV":       true,
	"GOPATH":                  true,
	"GOROOT":                  true,
	"GOMODCACHE":              true,
	"CARGO_HOME":              true,
	"RUSTUP_HOME":             true,
	"JAVA_HOME":               true,
	"DOTNET_ROOT":             true,
	"SSL_CERT_FILE":           true,
	"SSL_CERT_DIR":            true,
	"HTTP_PROXY":              true,
	"HTTPS_PROXY":             true,
	"NO_PROXY":                true,
	"ALL_PROXY":               true,
}

var proxyCredentialGuardKeys = map[string]bool{
	"HTTP_PROXY":  true,
	"HTTPS_PROXY": true,
	"ALL_PROXY":   true,
}

var sensitiveEnvKeyRE = lazyre.New(
	`(?i)(?:^|_)(?:API_?KEY|TOKEN|SECRET|PASS(?:WORD|WD)?|CREDENTIAL|CREDENTIALS|AUTH|PRIVATE_?KEY|ACCESS_?KEY|SESSION_?ID|COOKIE|SIGNING_?KEY|BEARER|JWT|OAUTH|WEBHOOK)(?:$|_)|^(?:AWS_(?:ACCESS|SECRET|SESSION|SECURITY|WEB_IDENTITY)|ANTHROPIC_|OPENAI_|GEMINI_|GOOGLE_API_|GOOGLE_APPLICATION_CREDENTIALS|AZURE_(?:CLIENT_SECRET|STORAGE_KEY|API_KEY)|GH_TOKEN|GITHUB_TOKEN|GITLAB_TOKEN|NPM_TOKEN|NODE_AUTH_TOKEN|PYPI_TOKEN|DOCKER_PASSWORD|HF_TOKEN|HUGGING_?FACE_HUB_TOKEN|SLACK_TOKEN|DISCORD_TOKEN|STRIPE_|TWILIO_|SENDGRID_|DATABASE_URL|POSTGRES_PASSWORD|MYSQL_PWD|REDIS_PASSWORD|PGPASSWORD|SSH_AUTH_SOCK|AGY_DART_UI_TOKEN|AGY_SIDECAR_TOKEN|ANTIGRAVITY_(?:TOKEN|SECRET|API_KEY|AUTH|COOKIE))`,
)

func IsSensitiveEnvKey(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	return sensitiveEnvKeyRE.MatchString(trimmed)
}

func HasEmbeddedProxyCredentials(rawValue string) bool {
	trimmed := strings.TrimSpace(rawValue)
	if trimmed == "" {
		return false
	}
	candidate := trimmed
	if !strings.Contains(trimmed, "://") {
		candidate = "http://" + trimmed
	}
	if u, err := url.Parse(candidate); err == nil && u.User != nil {
		if u.User.Username() != "" {
			return true
		}
		if _, hasPass := u.User.Password(); hasPass {
			return true
		}
	}
	withoutScheme := trimmed
	if idx := strings.Index(trimmed, "://"); idx >= 0 {
		withoutScheme = trimmed[idx+3:]
	}
	authority := withoutScheme
	if idx := strings.IndexAny(authority, "/?#"); idx >= 0 {
		authority = authority[:idx]
	}
	lastAt := strings.LastIndexByte(authority, '@')
	return lastAt > 0 && strings.ContainsRune(authority[:lastAt], ':')
}

func BuildSafeChildEnv(baseEnv []string, allowlist []string, extraEnv map[string]string) []string {
	if baseEnv == nil {
		baseEnv = os.Environ()
	}

	extraAllowedExact := make(map[string]bool, len(allowlist))
	extraAllowedUpper := make(map[string]bool, len(allowlist))
	for _, name := range allowlist {
		clean := strings.TrimSpace(name)
		if clean == "" {
			continue
		}
		extraAllowedExact[clean] = true
		extraAllowedUpper[strings.ToUpper(clean)] = true
	}

	isWin := runtime.GOOS == "windows"
	entries := make(map[string]string)
	keyOrder := make([]string, 0, len(baseEnv))
	normKey := func(k string) string {
		if isWin {
			return strings.ToUpper(k)
		}
		return k
	}
	setEntry := func(k, v string) {
		nk := normKey(k)
		if _, exists := entries[nk]; !exists {
			keyOrder = append(keyOrder, nk)
		}
		entries[nk] = k + "=" + v
	}

	for _, kv := range baseEnv {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		v := kv[eq+1:]
		if IsSensitiveEnvKey(k) {
			continue
		}
		upper := strings.ToUpper(k)
		allowedByDefault := safeChildEnvAllowlist[upper] || strings.HasPrefix(upper, "LC_")
		if allowedByDefault && proxyCredentialGuardKeys[upper] && HasEmbeddedProxyCredentials(v) {
			allowedByDefault = false
		}
		allowedByConfig := extraAllowedExact[k]
		if isWin {
			allowedByConfig = extraAllowedUpper[upper]
		}
		if allowedByDefault || allowedByConfig {
			setEntry(k, v)
		}
	}

	for k, v := range extraEnv {
		if strings.TrimSpace(k) == "" {
			continue
		}
		setEntry(k, v)
	}

	out := make([]string, 0, len(keyOrder))
	for _, nk := range keyOrder {
		out = append(out, entries[nk])
	}
	return out
}

// BuildNonInteractiveCheckEnv constructs the sanitized child environment for
// run_checks and apply_edits(verify), defaulting CI=1 only when CI is not
// already present in the inherited environment (preserving CI="" / CI=0).
func BuildNonInteractiveCheckEnv(baseEnv []string) []string {
	out := BuildSafeChildEnv(baseEnv, nil, nil)
	isWin := runtime.GOOS == "windows"
	for _, kv := range out {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		if isWin {
			if strings.EqualFold(k, "CI") {
				return out
			}
		} else if k == "CI" {
			return out
		}
	}
	return append(out, "CI=1")
}
