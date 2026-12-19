package sidecar

import "strings"

func isAllowedFocusProcess(procLower string) bool {
	switch procLower {
	case "antigravity.exe", "electron.exe", "code.exe", "cursor.exe", "windsurf.exe":
		return true
	default:
		return false
	}
}

func scoreFocusWindow(title, procBase, hint string) int {
	titleLower := strings.ToLower(title)
	procLower := strings.ToLower(strings.TrimSpace(procBase))
	hintLower := strings.ToLower(strings.TrimSpace(hint))

	hasAntigravityTitle := strings.Contains(titleLower, "antigravity")
	if procLower != "" {
		if !isAllowedFocusProcess(procLower) {
			return 0
		}
	} else if !hasAntigravityTitle {
		return 0
	}
	if hintLower != "" && hintLower != "antigravity" && !strings.Contains(titleLower, hintLower) {
		return 0
	}

	score := 0
	if procLower == "antigravity.exe" {
		score += 100
	}
	if hasAntigravityTitle {
		score += 50
	}
	if hintLower != "" && strings.Contains(titleLower, hintLower) {
		score += 40
	}
	if hintLower != "" && (titleLower == hintLower || strings.HasPrefix(titleLower, hintLower)) {
		score += 20
	}
	return score
}
