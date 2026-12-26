package hostapi

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

var (
	reMessageUUID = lazyre.New(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	reIdleNotice  = lazyre.New(`^\[Notice\]\s+The conversation has been idle for \d+m with background tasks or subagents still running\.(?: You can check their status or stop anything that is stuck or no longer needed\.)?$`)
)

// UndeliveredNotice inspects <brainDir>/<convID>/.system_generated/messages/undelivered/
// for hub 2.38 pending system idle notices that have not yet been appended to transcript.jsonl.
func UndeliveredNotice(brainDir pathutil.Abs, c identity.ConvID) (string, bool) {
	safeID := identity.SanitizeConvID(string(c))
	if brainDir == "" || safeID == "" {
		return "", false
	}
	messagesDir := filepath.Join(string(brainDir), string(safeID), ".system_generated", "messages")
	undeliveredDir := filepath.Join(messagesDir, "undelivered")

	for _, d := range []string{messagesDir, undeliveredDir} {
		st, err := os.Lstat(d)
		if err != nil || !st.IsDir() {
			return "", false
		}
	}

	entries, err := os.ReadDir(undeliveredDir)
	if err != nil {
		return "", false
	}
	var ids []string
	for _, e := range entries {
		if len(ids) >= 32 || !e.Type().IsRegular() || !reMessageUUID.MatchString(e.Name()) {
			return "", false
		}
		info, err := e.Info()
		if err != nil || info.Size() != 0 {
			return "", false
		}
		ids = append(ids, e.Name())
	}
	if len(ids) == 0 {
		return "", false
	}
	sort.Strings(ids)

	var lastNotice string
	for _, id := range ids {
		msgPath := filepath.Join(messagesDir, id+".json")
		st, err := os.Lstat(msgPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 16384 {
			return "", false
		}
		data, err := os.ReadFile(msgPath)
		if err != nil {
			return "", false
		}
		var msg struct {
			ID        string `json:"id"`
			Recipient string `json:"recipient"`
			Sender    string `json:"sender"`
			Content   string `json:"content"`
		}
		if json.Unmarshal(data, &msg) != nil {
			return "", false
		}
		content := strings.TrimSpace(msg.Content)
		if msg.ID != id || msg.Recipient != string(safeID) || msg.Sender != "system" || !reIdleNotice.MatchString(content) {
			return "", false
		}
		lastNotice = content
	}
	return lastNotice, lastNotice != ""
}
