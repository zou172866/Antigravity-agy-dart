package hooks

import (
	"errors"
	"fmt"
	"strings"

	"agy-dart/internal/clifilter"
	"agy-dart/internal/identity"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const minRepeatSavings = 256 // Match the CLI filter's minimum reduction, including the archive link.

var incompleteCommandOutput = lazyre.New(`(?i)\b(?:truncated|here is a preview|running as a background task|still running in the background|background task with task id|exited with code [1-9])|\[agy-dart cli-filter:`)

// Only handle a completed host result. The command itself is never re-run.
func canFoldCommand(c Call) bool {
	if c.Dialect != Antigravity || c.Tool == nil || c.Tool.Name != "run_command" ||
		c.Cwd == "" || c.ID.Direct == "" || c.Result == nil || c.Result.IsError ||
		(c.Result.ExitCode != nil && *c.Result.ExitCode != 0) || firstNonEmptyStr(c.Raw, "error") != "" {
		return false
	}
	raw, _ := c.Raw["result"].(string)
	// At the host's 10 KiB boundary an apparently complete reply can be a preview.
	if len(raw) < 4<<10 || len(raw) >= 10<<10 || strings.ContainsAny(raw, "\x00\uFFFD") ||
		pathutil.InsideInstalledPlugin(c.Cwd) || identity.SanitizeConvID(identity.ExtractBag(c.Raw).ConversationID) != c.ID.Direct {
		return false
	}
	cmd := firstNonEmptyStr(c.Tool.Args, "CommandLine", "command", "cmd")
	daemon, _ := firstBoolVal(c.Tool.Args, "IsDaemon", "isDaemon")
	return !daemon && cmd != "" && !clifilter.IsSelfInvocation(cmd)
}

// Keep one output line per input line. Only identical bytes can share a reference.
func foldRepeatedLines(raw string) string {
	if strings.Contains(raw, "[=L") || incompleteCommandOutput.MatchString(raw) {
		return ""
	}
	lines := strings.Split(raw, "\n")
	first := make(map[string]int)
	for i, line := range lines {
		if len(line) <= len("[=L10240]\r") {
			continue
		}
		if n := first[line]; n != 0 {
			lines[i] = fmt.Sprintf("[=L%d]", n)
			if strings.HasSuffix(line, "\r") {
				lines[i] += "\r"
			}
		} else {
			first[line] = i + 1
		}
	}
	return strings.Join(lines, "\n")
}

func foldCommandOutput(rt *Runtime, c Call, db *store.DB) Outcome[PostToolVerdict] {
	pass := Emit(PostToolVerdict{})
	if !rt.Config.CLIFilter || !canFoldCommand(c) {
		return pass
	}
	prefs, err := db.Preferences(c.ID.Session, rt.Config)
	if err != nil || !prefs.Config.CLIFilter {
		return pass
	}
	raw := c.Raw["result"].(string)
	body := foldRepeatedLines(raw)
	if body == "" || len(raw)-len(body) < minRepeatSavings || len(body) >= utf8cap.MaxWireBytes {
		return pass
	}
	if _, hits := security.Redact(raw); hits != 0 {
		return pass
	}
	var output string
	return Outcome[PostToolVerdict]{
		Verdict: PostToolVerdict{replacement: &output},
		Sealed: func(tx *store.Tx) error {
			// ctx_search refuses an explicit session pointing at a different workspace.
			sw, bound, err := store.GetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct))
			if err != nil {
				return err
			}
			if bound && !store.SameWorktree(sw.Dir(), string(c.Cwd)) {
				return errors.New("workspace mismatch")
			}
			ref, err := tx.IndexContent(store.IndexInput{
				SessionID: c.ID.Session, Worktree: string(c.Cwd), Kind: "tool_output",
				Label: "run_command.log", Content: raw, Verbatim: true,
			})
			if err != nil {
				return err
			}
			output = body + fmt.Sprintf("\n[agy-dart cli-filter: [=LN] repeats line N; original: ctx_search(sourceId: %q, sessionId: %q, ord: 0)]", ref.SourceID, c.ID.Session)
			if len(raw)-len(output) < minRepeatSavings || len(output) > utf8cap.MaxWireBytes {
				return errors.New("insufficient savings after archive reference")
			}
			seq, err := tx.RecordEvent(store.Event{
				SessionID: c.ID.Session, Worktree: string(c.Cwd), Kind: "cli_filter", Tool: "run_command",
				Key: "exact-lines", OK: true, SourceID: ref.SourceID,
				Bytes: len(raw), SandboxBytes: len(raw), ReturnedBytes: len(output),
			})
			if err != nil {
				return err
			}
			return tx.EnsureCLIRecallTrackingSinceSeq(seq)
		},
	}
}
