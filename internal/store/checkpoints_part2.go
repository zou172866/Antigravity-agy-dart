package store

import (
	"agy-dart/internal/checkid"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

func unmarshalVerificationSlot(raw, sid string, stripPrivate bool) (*VerificationSlot, error) {
	if raw == "" {
		return nil, nil
	}
	var slot VerificationSlot
	if decodeErr := json.Unmarshal([]byte(raw), &slot); decodeErr != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
			return nil, decodeErr
		}
		if ufRaw, ok := obj["unresolvedFailures"]; ok {
			trimmed := strings.TrimSpace(string(ufRaw))
			if !strings.HasPrefix(trimmed, "[") {
				delete(obj, "unresolvedFailures")
			}
		}
		cleaned, err := json.Marshal(obj)
		if err != nil || json.Unmarshal(cleaned, &slot) != nil {
			return nil, decodeErr
		}
	}
	// Workspace fallback IDs persist across unrelated runs. Only anonymous failures expire.
	if strings.HasPrefix(strings.ToLower(sid), "workspace:") {
		cutoff := time.Now().Add(-6 * time.Hour)
		expired := func(at string) bool {
			if at == "" {
				at = slot.At
			}
			ts, err := time.Parse(time.RFC3339Nano, at)
			return err == nil && ts.Before(cutoff)
		}
		hadFailures := len(slot.UnresolvedFailures) > 0
		slot.UnresolvedFailures = slices.DeleteFunc(slot.UnresolvedFailures, func(f UnresolvedFailure) bool { return expired(f.At) })
		if hadFailures {
			slot.UnresolvedCount = countUnresolvedFailures(slot.UnresolvedFailures)
		}
		if slot.PreviousFailure != nil && expired(slot.PreviousFailure.At) {
			slot.PreviousFailure = nil
		}
		if !slot.OK && !slot.TimedOut && slot.Outcome != "timeout" && len(slot.UnresolvedFailures) == 0 && (hadFailures || expired(slot.At)) {
			return nil, nil
		}
	}
	if len(slot.UnresolvedFailures) > 0 {
		filtered := slot.UnresolvedFailures[:0]
		for _, uf := range slot.UnresolvedFailures {
			if uf.Command == "" && uf.Name == "" && uf.CheckKey == "" && !uf.MissingDetails {
				continue
			}
			if stripPrivate {
				uf.FileScope = ""
				uf.ScopedBatch = false
			}
			filtered = append(filtered, uf)
		}
		slot.UnresolvedFailures = filtered
		if len(filtered) > 0 {
			slot.UnresolvedCount = countUnresolvedFailures(filtered)
		}
	}
	if stripPrivate && slot.PreviousFailure != nil {
		slot.PreviousFailure.FileScope = ""
		slot.PreviousFailure.ScopedBatch = false
	}
	return &slot, nil
}

// ExtractCheckIdentity redacts name/cmd and delegates normalized identity
// extraction (including Dart/Flutter suite targets) to internal/checkid.
func ExtractCheckIdentity(kind, name, cmd string) checkid.Identity {
	if kind == "" {
		kind = "test"
	}
	if name != "" {
		name, _ = security.Redact(name)
	}
	if cmd != "" {
		cmd, _ = security.Redact(cmd)
	}
	return checkid.ExtractCheckIdentity(kind, name, cmd)
}

// ExtractCheckIdentityWithCwd extracts a normalized check identity scoped by cwdKey.
func ExtractCheckIdentityWithCwd(kind, name, cmd, cwdKey string) checkid.Identity {
	id := ExtractCheckIdentity(kind, name, cmd)
	if cwdKey != "" && id.CheckKey != "" && checkid.CheckDirectory(id.CheckKey) == "" {
		id.CheckKey = cwdKey + id.CheckKey
	}
	return id
}

func extractCompoundPassIdentities(kind, name, cmd string) []checkid.Identity {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		if name == "" {
			return nil
		}
		return []checkid.Identity{ExtractCheckIdentity(kind, name, "")}
	}
	clauses, hasOr := checkid.SplitShellClauses(trimmed)
	if hasOr || len(clauses) <= 1 {
		id := ExtractCheckIdentity(kind, name, trimmed)
		if hasOr && !checkid.IsRealVerifyCommand(firstPipeStageFast(clauses[len(clauses)-1])) {
			return nil
		}
		return []checkid.Identity{id}
	}
	var out []checkid.Identity
	seen := make(map[string]bool)
	for _, c := range clauses {
		stage := stripEnvPrefixSimple(firstPipeStageFast(c))
		if stage == "" || isSetupStageSimple(stage) {
			continue
		}
		if !checkid.IsRealVerifyCommand(stage) {
			continue
		}
		id := ExtractCheckIdentity(kind, name, stage)
		if id.CheckKey != "" && !seen[id.CheckKey] {
			seen[id.CheckKey] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return []checkid.Identity{ExtractCheckIdentity(kind, name, trimmed)}
	}
	return out
}

func extractCompoundPassIdentitiesWithCwd(kind, name, cmd, cwdKey string) []checkid.Identity {
	ids := extractCompoundPassIdentities(kind, name, cmd)
	if cwdKey == "" {
		return ids
	}
	for i := range ids {
		if ids[i].CheckKey != "" && checkid.CheckDirectory(ids[i].CheckKey) == "" {
			ids[i].CheckKey = cwdKey + ids[i].CheckKey
		}
	}
	return ids
}

func extractCompoundFailUnresolved(slot VerificationSlot, cmd, cwd, baseWorktree, nowIso string) []UnresolvedFailure {
	trimmed := strings.TrimSpace(cmd)
	clauses, hasOr := checkid.SplitShellClauses(trimmed)
	if hasOr || len(clauses) <= 1 {
		return nil
	}
	var out []UnresolvedFailure
	seen := make(map[string]bool)
	for _, item := range checkid.ResolveClauseCwds(trimmed, cwd, baseWorktree) {
		stage := item.Stage
		if stage == "" || isSetupStageSimple(stage) || !checkid.IsRealVerifyCommand(stage) {
			continue
		}
		fKind := checkid.ClassifyCheckKind("", stage)
		cwdKey := checkid.CheckDirectoryKey(item.Cwd, baseWorktree)
		id := ExtractCheckIdentityWithCwd(fKind, "", stage, cwdKey)
		if id.CheckKey == "" || seen[id.CheckKey] {
			continue
		}
		seen[id.CheckKey] = true
		fileScope := ""
		if len(stage) >= 137 {
			fileScope = checkid.CheckFileScope(id)
		}
		out = append(out, UnresolvedFailure{
			Kind:           fKind,
			Command:        redactAndPreviewCmd(stage, 140, id.CheckKey),
			CheckKey:       id.CheckKey,
			ExitCode:       slot.ExitCode,
			FailureExcerpt: slot.FailureExcerpt,
			SourceID:       slot.SourceID,
			FileScope:      fileScope,
			At:             nowIso,
		})
	}
	return out
}

func extractCompoundPassIdentitiesWithRawCwd(kind, name, cmd, cwd, baseWorktree string) []checkid.Identity {
	trimmed := strings.TrimSpace(cmd)
	clauses, hasOr := checkid.SplitShellClauses(trimmed)
	if hasOr || len(clauses) <= 1 {
		effDir := checkid.ResolveCommandCwd(trimmed, cwd, baseWorktree)
		cwdKey := checkid.CheckDirectoryKey(effDir, baseWorktree)
		return extractCompoundPassIdentitiesWithCwd(kind, name, cmd, cwdKey)
	}
	var out []checkid.Identity
	seen := make(map[string]bool)
	for _, item := range checkid.ResolveClauseCwds(trimmed, cwd, baseWorktree) {
		stage := item.Stage
		if stage == "" || isSetupStageSimple(stage) || !checkid.IsRealVerifyCommand(stage) {
			continue
		}
		cwdKey := checkid.CheckDirectoryKey(item.Cwd, baseWorktree)
		id := ExtractCheckIdentityWithCwd(kind, "", stage, cwdKey)
		if id.CheckKey != "" && !seen[id.CheckKey] {
			seen[id.CheckKey] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		effDir := checkid.ResolveCommandCwd(trimmed, cwd, baseWorktree)
		cwdKey := checkid.CheckDirectoryKey(effDir, baseWorktree)
		return extractCompoundPassIdentitiesWithCwd(kind, name, trimmed, cwdKey)
	}
	return out
}

func extractBatchCheckIdentities(commands []BatchCheckItem, passing bool, baseWorktree string) (identities []checkid.Identity, batchKeys []string, stored []BatchCheckItem) {
	seenKey := make(map[string]bool)
	for _, item := range commands {
		name := strings.TrimSpace(item.Name)
		cmd := strings.TrimSpace(item.Command)
		if name == "" && cmd == "" {
			continue
		}
		kind := checkid.ClassifyCheckKind(name, cmd)
		if passing {
			for _, id := range extractCompoundPassIdentitiesWithRawCwd(kind, name, cmd, item.Cwd, baseWorktree) {
				if !seenKey[id.CheckKey] {
					seenKey[id.CheckKey] = true
					identities = append(identities, id)
					batchKeys = append(batchKeys, id.CheckKey)
				}
			}
			continue
		}
		effDir := checkid.ResolveCommandCwd(cmd, item.Cwd, baseWorktree)
		cwdKey := checkid.CheckDirectoryKey(effDir, baseWorktree)
		id := ExtractCheckIdentityWithCwd(kind, name, cmd, cwdKey)
		if seenKey[id.CheckKey] {
			continue
		}
		seenKey[id.CheckKey] = true
		identities = append(identities, id)
		batchKeys = append(batchKeys, id.CheckKey)
		if len(stored) < 12 {
			stored = append(stored, BatchCheckItem{
				Name:    redactAndTruncate(name, 60),
				Command: redactAndPreviewCmd(cmd, 120, id.CheckKey),
			})
		}
	}
	return identities, batchKeys, stored
}

// IsAdhocProbe reports whether failure is a non-verification ad-hoc probe rather than a real check suite.
func IsAdhocProbe(failure UnresolvedFailure, afterSuite bool) bool {
	return checkid.IsAdhocProbe(failure.Kind, failure.Name, failure.Command, failure.MissingDetails, afterSuite)
}

func checkResolution(passes []checkid.Identity, batch bool) func(UnresolvedFailure) bool {
	fn := checkid.CheckResolution(passes, batch)
	return func(failure UnresolvedFailure) bool {
		ref := toFailureRef(failure)
		if failure.MissingDetails && len(failure.BatchKeys) == 0 && len(failure.BatchCommands) == 0 && failure.BatchTotalCount == 0 && failure.CheckKey != "" {
			// Individual unaccounted check from a partial run_checks receipt resolves by its own key.
			ref.MissingDetails = false
		}
		return fn(ref)
	}
}

// GetReadHistoryMeta reads the persisted read_history:<convID> metadata index from SQLite meta.
func (q Q) GetReadHistoryMeta(convID string) (string, bool) {
	if q.qe == nil || strings.TrimSpace(convID) == "" {
		return "", false
	}
	var val string
	err := q.qe.QueryRow("SELECT value FROM meta WHERE key = ?", "read_history:"+strings.TrimSpace(convID)).Scan(&val)
	if err != nil || strings.TrimSpace(val) == "" {
		return "", false
	}
	return val, true
}

// SetReadHistoryMeta persists the read_history:<convID> metadata index (pointers/hashes only, never content).
func (q Q) SetReadHistoryMeta(convID, val string) error {
	if q.qe == nil || strings.TrimSpace(convID) == "" {
		return nil
	}
	_, err := q.qe.Exec(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, "read_history:"+strings.TrimSpace(convID), val)
	return err
}

func redactAndTruncate(s string, maxBytes int) string {
	if s == "" || maxBytes <= 0 {
		return ""
	}
	redacted, _ := security.Redact(s)
	return utf8cap.Truncate(redacted, maxBytes)
}

func redactAndPreviewCmd(cmd string, budget int, checkKey string) string {
	if cmd == "" || budget <= 0 {
		return ""
	}
	redacted, _ := security.Redact(cmd)
	return utf8cap.CheckCommandPreview(redacted, budget, checkKey)
}

func redactBatchItems(items []BatchCheckItem) []BatchCheckItem {
	if len(items) == 0 {
		return items
	}
	out := make([]BatchCheckItem, len(items))
	for i, it := range items {
		cp := it
		if cp.Name != "" {
			cp.Name, _ = security.Redact(cp.Name)
		}
		if cp.Command != "" {
			cp.Command, _ = security.Redact(cp.Command)
		}
		if cp.FailureExcerpt != "" {
			cp.FailureExcerpt, _ = security.Redact(cp.FailureExcerpt)
		}
		out[i] = cp
	}
	return out
}

func redactStringSlice(items []string) []string {
	if len(items) == 0 {
		return items
	}
	out := make([]string, len(items))
	for i, s := range items {
		if s != "" {
			out[i], _ = security.Redact(s)
		}
	}
	return out
}

func redactUnresolvedFailure(f UnresolvedFailure) UnresolvedFailure {
	cp := f
	if cp.Name != "" {
		cp.Name, _ = security.Redact(cp.Name)
	}
	if cp.Command != "" {
		cp.Command, _ = security.Redact(cp.Command)
	}
	if cp.CheckKey != "" {
		cp.CheckKey, _ = security.Redact(cp.CheckKey)
	}
	if cp.Summary != "" {
		cp.Summary, _ = security.Redact(cp.Summary)
	}
	if cp.FailureExcerpt != "" {
		cp.FailureExcerpt, _ = security.Redact(cp.FailureExcerpt)
	}
	if len(cp.BatchKeys) > 0 {
		cp.BatchKeys = redactStringSlice(cp.BatchKeys)
	}
	if len(cp.BatchCommands) > 0 {
		cp.BatchCommands = redactBatchItems(cp.BatchCommands)
	}
	return cp
}

func redactVerificationSlot(slot *VerificationSlot) *VerificationSlot {
	if slot == nil {
		return nil
	}
	cp := *slot
	if cp.Command != "" {
		cp.Command, _ = security.Redact(cp.Command)
	}
	if cp.Name != "" {
		cp.Name, _ = security.Redact(cp.Name)
	}
	if cp.CheckKey != "" {
		cp.CheckKey, _ = security.Redact(cp.CheckKey)
	}
	if cp.Summary != "" {
		cp.Summary, _ = security.Redact(cp.Summary)
	}
	if cp.FailureExcerpt != "" {
		cp.FailureExcerpt, _ = security.Redact(cp.FailureExcerpt)
	}
	if len(cp.BatchKeys) > 0 {
		cp.BatchKeys = redactStringSlice(cp.BatchKeys)
	}
	if len(cp.BatchCommands) > 0 {
		cp.BatchCommands = redactBatchItems(cp.BatchCommands)
	}
	if len(cp.UnresolvedFailures) > 0 {
		redacted := make([]UnresolvedFailure, len(cp.UnresolvedFailures))
		for i, uf := range cp.UnresolvedFailures {
			redacted[i] = redactUnresolvedFailure(uf)
		}
		cp.UnresolvedFailures = redacted
	}
	if cp.PreviousFailure != nil {
		pf := redactUnresolvedFailure(*cp.PreviousFailure)
		cp.PreviousFailure = &pf
	}
	return &cp
}

// RedactSessionCheckpoint returns a copy of cp with secrets redacted across all
// user-facing verification command, name, summary, and excerpt fields.
func RedactSessionCheckpoint(cp SessionCheckpoint) SessionCheckpoint {
	out := cp
	out.LastTest = redactVerificationSlot(cp.LastTest)
	out.LastBuild = redactVerificationSlot(cp.LastBuild)
	return out
}
