package filters

import (
	"regexp"
	"strings"
)

var (
	watchToolRE = regexp.MustCompile(`(?i)(?:^|[\s;|&])(?:nodemon|ts-node-dev|webpack-dev-server|webpack\s+serve|tsx\s+watch|cargo\s+watch|tsc\s+(?:--watch|-w)(?:\s|$)|jest\s+.*--watch(?:All)?(?:\s|$)|vitest(?:\s+watch)?(?:\s|$)|vite(?:\s+dev)?(?:\s|$)|next\s+dev(?:\s|$)|nuxt\s+dev(?:\s|$)|astro\s+dev(?:\s|$)|(?:npm|pnpm|yarn|bun)\s+(?:run\s+)?(?:dev|start|watch)(?:\s|$)|bun\s+--watch(?:\s|$))`)
	watchOptRE  = regexp.MustCompile(`(?i)(?:^|\s)--watch(?:=true)?(?:\s|$)`)
	oneShotRE   = regexp.MustCompile(`(?i)(?:^|\s)(?:--watch=false|--watchAll=false|--run|vitest\s+run|tsc\s+.*--noEmit\s*$)(?:\s|$)`)
)

const watchModeHintText = "Hint: Command matches a watch/dev-server pattern and timed out. Prefer a single-run flag (e.g. '--run', '--watch=false') or increase timeoutSec."

// DetectWatchModeHint returns a concise hint if a timed-out command appears to be
// running in watch or dev-server mode rather than a finite batch execution.
func DetectWatchModeHint(cmd string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	if oneShotRE.MatchString(trimmed) && !strings.Contains(strings.ToLower(trimmed), "nodemon") {
		return ""
	}
	if watchToolRE.MatchString(trimmed) || watchOptRE.MatchString(trimmed) {
		return watchModeHintText
	}
	return ""
}
