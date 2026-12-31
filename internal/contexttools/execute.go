package contexttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/filters"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/security"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

type executeArgs struct {
	Intent     string                `json:"intent"`
	Language   string                `json:"language"`
	Code       string                `json:"code"`
	File       string                `json:"file"`
	Args       mcp.HostArray[string] `json:"args"`
	Cwd        string                `json:"cwd"`
	SessionID  string                `json:"sessionId"`
	TimeoutSec *float64              `json:"timeoutSec"`
}

type batchArgs struct {
	Commands mcp.HostArray[string] `json:"commands"`
	Cwd      string                `json:"cwd"`
	Queries  mcp.HostArray[string] `json:"queries"`
}

func (d Deps) callExecute(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[executeArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_execute): %v", err)
	}
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, true)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_execute): %v", err)
	}
	snap := d.snapshotFor(string(cr.Logical()))
	sessionID, _ := d.resolveSession(c, cr, true, args.SessionID, "")

	expandedFile := strings.TrimSpace(args.File)
	if expandedFile != "" {
		expandedFile = pathutil.ExpandHome(expandedFile, d.env().Home())
		absFile := expandedFile
		if !filepath.IsAbs(absFile) {
			absFile = filepath.Join(string(cr.Logical()), absFile)
		}
		absFile = filepath.Clean(absFile)
		realFile := absFile
		if denySensitiveFor(snap) {
			resolved, rErr := filepath.EvalSymlinks(absFile)
			if rErr != nil {
				isSymlink := false
				if fi, lErr := os.Lstat(absFile); lErr == nil && fi.Mode()&os.ModeSymlink != 0 {
					isSymlink = true
				}
				if !errors.Is(rErr, os.ErrNotExist) || isSymlink {
					return mcp.Errorf("Tool error (ctx_execute): Blocked executing %q because symlink resolution failed under sensitive file guard: %v.", filepath.Base(absFile), rErr)
				}
			} else {
				realFile = resolved
			}
		} else if resolved, rErr := filepath.EvalSymlinks(absFile); rErr == nil {
			realFile = resolved
		}
		if (security.IsSensitivePath(absFile) || security.IsSensitivePath(realFile)) &&
			denySensitiveFor(snap) {
			return mcp.Errorf("Tool error (ctx_execute): Blocked executing sensitive file %q because %s.", filepath.Base(absFile), snap.SensitiveFileGuardReason())
		}
		expandedFile = absFile
	}

	code := args.Code
	if expandedFile != "" && strings.TrimSpace(code) == "" {
		code = ""
	}
	lang := sandbox.Shell
	if strings.TrimSpace(args.Language) != "" {
		if parsed, ok := sandbox.ParseLanguage(args.Language); ok {
			lang = parsed
		} else {
			return mcp.Errorf("Tool error (ctx_execute): unsupported language %q", args.Language)
		}
	} else if expandedFile != "" {
		if inferred, ok := sandbox.InferLanguageFromFile(expandedFile); ok {
			lang = inferred
		}
	}

	timeout := time.Duration(snap.ExecTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if args.TimeoutSec != nil && *args.TimeoutSec > 0 {
		req := time.Duration(*args.TimeoutSec * float64(time.Second))
		if req < time.Second {
			req = time.Second
		}
		if req > 300*time.Second {
			req = 300 * time.Second
		}
		timeout = req
	}

	db, dbErr := d.openStore()
	var execSnap *sandbox.ExecutionSnapshot
	if dbErr == nil && db != nil {
		execSnap = sandbox.NewExecutionSnapshot(&dbSnapshotSink{
			ctx:       ctx,
			db:        db,
			sessionID: sessionID,
			worktree:  string(cr.Logical()),
		})
		defer execSnap.Stop()
	}

	start := d.now()
	out, runErr := sandbox.Run(ctx, sandbox.Job{
		Language:     lang,
		Code:         code,
		File:         expandedFile,
		Args:         []string(args.Args),
		Dir:          cr.Logical(),
		Timeout:      timeout,
		EnvAllowlist: snap.ExecEnvAllowlist,
		Snapshot:     execSnap,
	})
	if execSnap != nil {
		execSnap.EndCommand()
	}
	if runErr != nil && !out.TimedOut && out.ExitCode < 0 && out.Stderr == "" && out.Stdout == "" {
		return mcp.Errorf("Tool error (ctx_execute): %v", runErr)
	}

	elapsedMs := d.now().Sub(start).Milliseconds()
	if out.Elapsed > 0 {
		elapsedMs = out.Elapsed.Milliseconds()
	}

	timeoutHint := ""
	if out.TimedOut {
		timeoutHint = fmt.Sprintf("\n[ctx_execute timed out after %ds. For >60s builds/tests or background servers/watchers, use native run_command (WaitMsBeforeAsync <= 2000) instead of synchronous MCP.]", int(timeout.Seconds()))
	}

	rawCombined := out.Stdout
	if out.Stderr != "" {
		if rawCombined != "" {
			rawCombined += "\n"
		}
		rawCombined += out.Stderr
	}
	rawCombined += timeoutHint

	rawCombined = filters.StripANSIAndProgress(rawCombined)
	fullOutput, previewOutput, hits := executionTexts(rawCombined, snap.SecretRedaction)
	redactedCount := out.PEMRedactions + hits

	fullBytes := len(fullOutput)
	rawBytes := int(out.StdoutBytes + out.StderrBytes)
	if rawBytes < fullBytes {
		rawBytes = fullBytes
	}
	emittedRawBytes := fullBytes
	if out.Truncated {
		emittedRawBytes = rawBytes
	}

	anon := isAnonymousSession(sessionID)
	executionReceipt := ""
	if anon {
		executionReceipt = randomReceiptHex()
	}

	intent := strings.TrimSpace(args.Intent)
	label, wireIntent, _ := executionTexts(intent, snap.SecretRedaction)
	if label == "" {
		label = fmt.Sprintf("%s script (%dms)", lang.String(), elapsedMs)
	}

	var sourceID string
	var deduplicated bool
	if dbErr == nil && db != nil && fullBytes > 0 {
		_ = db.Update(ctx, func(tx *store.Tx) error {
			ref, iErr := tx.IndexContent(store.IndexInput{
				SessionID: sessionID,
				Worktree:  string(cr.Logical()),
				Agent:     "antigravity",
				Kind:      "execution",
				Label:     label,
				Content:   fullOutput,
				Dedup:     !anon,
			})
			if iErr == nil {
				sourceID = ref.SourceID
				deduplicated = ref.Deduplicated
			}
			return iErr
		})
		if execSnap != nil && sourceID != "" {
			execSnap.Discard()
		}
	} else if execSnap != nil {
		execSnap.Discard()
	}

	const previewCap = min(execPreviewBytes*2, maxInlinePreview)

	var returnedText string
	var previewFn func(string, int) string
	crushedJSON := false
	truncated := len(previewOutput) > previewCap
	if truncated && !out.Truncated && filters.IsJSONLike(previewOutput) {
		if crushed, ok := filters.CrushJSONWithOptions(previewOutput, filters.CrushOptions{
			MaxBytes:        min(previewCap, 6200),
			SourceID:        sourceID,
			EmittedRawBytes: emittedRawBytes,
		}); ok {
			returnedText = crushed.Text
			crushedJSON = true
		}
	}
	if !crushedJSON {
		returnedText, previewFn = executionPreviewForIntent(previewOutput, intent, previewCap)
	}

	if (truncated || out.Truncated) && !crushedJSON {
		if sourceID != "" {
			returnedText += fmt.Sprintf("\n\n... [truncated to protect context window; full output indexed into %s. Use ctx_search(queries: [...], sourceId: %q) to query it]", sourceID, sourceID)
		} else {
			returnedText += "\n\n... [truncated to protect context window]"
		}
	}

	var fields stablejson.Ordered
	if executionReceipt != "" {
		fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
	}
	fields = append(fields,
		stablejson.Field{Key: "ok", Value: out.OK},
		stablejson.Field{Key: "exitCode", Value: out.ExitCode},
	)
	if out.TimedOut {
		fields = append(fields, stablejson.Field{Key: "timedOut", Value: true})
	}
	fields = append(fields,
		stablejson.Field{Key: "elapsedMs", Value: elapsedMs},
		stablejson.Field{Key: "language", Value: lang.String()},
		stablejson.Field{Key: "intent", Value: nullableStr(wireIntent)},
		stablejson.Field{Key: "sourceId", Value: nullableStr(sourceID)},
		stablejson.Field{Key: "deduplicated", Value: deduplicated},
	)
	if crushedJSON {
		fields = append(fields, stablejson.Field{Key: "crushedJson", Value: true})
	}
	fields = append(fields,
		stablejson.Field{Key: "rawBytes", Value: emittedRawBytes},
		stablejson.Field{Key: "capturedBytes", Value: fullBytes},
		stablejson.Field{Key: "captureTruncated", Value: out.Truncated},
		stablejson.Field{Key: "returnedBytes", Value: len(returnedText)},
	)
	if redactedCount > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: redactedCount})
	}
	fields = append(fields, stablejson.Field{Key: "output", Value: returnedText})

	sr := newShedReply(fields)
	sr.fitBody = fitPreview(previewFn)
	if dbErr != nil || db == nil {
		return sr
	}
	exitCode := out.ExitCode
	sandboxBytes := emittedRawBytes
	if out.Truncated {
		sandboxBytes = 0
	}
	return recordExecutionReply(ctx, c, db, sr, store.Event{
		SessionID:        sessionID,
		Worktree:         string(cr.Logical()),
		Agent:            "antigravity",
		Kind:             "execution",
		Tool:             "ctx_execute",
		ExecutionReceipt: executionReceipt,
		SourceID:         sourceID,
		Key:              lang.String(),
		Path:             expandedFile,
		OK:               out.OK,
		ExitCode:         &exitCode,
		Bytes:            emittedRawBytes,
		Body:             returnedText,
		SandboxBytes:     sandboxBytes,
	})
}

func (d Deps) callBatch(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[batchArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_batch): %v", err)
	}
	if len(args.Commands) == 0 {
		return mcp.Errorf("Tool error (ctx_batch): 'commands' must be a non-empty array")
	}
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, true)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_batch): %v", err)
	}
	snap := d.snapshotFor(string(cr.Logical()))
	sessionID, _ := d.resolveSession(c, cr, true, "", "")

	timeout := time.Duration(snap.ExecTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	var cmdList []string
	for _, cmd := range args.Commands {
		if strings.TrimSpace(cmd) != "" {
			cmdList = append(cmdList, cmd)
		}
	}
	if len(cmdList) == 0 {
		return mcp.Errorf("Tool error (ctx_batch): 'commands' must contain at least one non-empty command")
	}

	db, dbErr := d.openStore()
	var batchSnap *sandbox.ExecutionSnapshot
	if dbErr == nil && db != nil {
		batchSnap = sandbox.NewExecutionSnapshot(&dbSnapshotSink{
			ctx:       ctx,
			db:        db,
			sessionID: sessionID,
			worktree:  string(cr.Logical()),
		})
		defer batchSnap.Stop()
	}

	var sections []string
	var captureDelta int64
	anyTruncated := false
	pemRedactions := 0
	failed := make(map[int]bool)
	firstFailure := ""
	for i, cmd := range cmdList {
		res, runErr := sandbox.Run(ctx, sandbox.Job{
			Language:     sandbox.Shell,
			Code:         cmd,
			Dir:          cr.Logical(),
			Timeout:      timeout,
			EnvAllowlist: snap.ExecEnvAllowlist,
			Snapshot:     batchSnap,
		})
		if batchSnap != nil {
			batchSnap.EndCommand()
		}
		isSpawnErr := runErr != nil && !res.TimedOut && res.ExitCode == 0
		status := fmt.Sprintf("exit: %d", res.ExitCode)
		if isSpawnErr {
			status = fmt.Sprintf("spawn error: %v", runErr)
		}
		if isSpawnErr || !res.OK || res.ExitCode != 0 {
			failed[i] = true
			if firstFailure == "" {
				firstFailure = fmt.Sprintf("command %d (%s)", i+1, status)
			}
		}
		pemRedactions += res.PEMRedactions
		sec := fmt.Sprintf("=== Command: %s (%s) ===\n%s", cmd, status, res.Stdout)
		if res.Stderr != "" {
			sec += "\n[stderr]\n" + res.Stderr
		}
		sec += "\n"
		sec = filters.StripANSIAndProgress(sec)
		if snap.SecretRedaction {
			var hits int
			sec, hits = security.Redact(sec)
			pemRedactions += hits
		}
		if res.Truncated {
			anyTruncated = true
			delta := (res.StdoutBytes + res.StderrBytes) - int64(len(res.Stdout)+len(res.Stderr))
			if delta > 0 {
				captureDelta += delta
			}
		}
		sections = append(sections, sec)
	}

	combined := strings.Join(sections, "\n")
	totalRawBytes := int64(len(combined)) + captureDelta

	anon := isAnonymousSession(sessionID)
	executionReceipt := ""
	if anon {
		executionReceipt = randomReceiptHex()
	}

	var sourceID string
	var deduplicated bool
	if dbErr == nil && db != nil && len(combined) > 0 {
		_ = db.Update(ctx, func(tx *store.Tx) error {
			ref, iErr := tx.IndexContent(store.IndexInput{
				SessionID: sessionID,
				Worktree:  string(cr.Logical()),
				Agent:     "antigravity",
				Kind:      "batch",
				Label:     fmt.Sprintf("batch: %d commands", len(cmdList)),
				Content:   combined,
				Dedup:     !anon,
			})
			if iErr == nil {
				sourceID = ref.SourceID
				deduplicated = ref.Deduplicated
			}
			return iErr
		})
		if batchSnap != nil && sourceID != "" {
			batchSnap.Discard()
		}
	} else if batchSnap != nil {
		batchSnap.Discard()
	}

	var returnedContent string
	var batchFit bodyFitter
	var notice string
	if len(failed) > 0 {
		notice = fmt.Sprintf("[%d failed, first %s]", len(failed), firstFailure)
	}
	if len(args.Queries) > 0 && dbErr == nil && db != nil && sourceID != "" {
		sRes, sErr := db.Search(store.SearchQuery{
			Queries:   []string(args.Queries),
			SourceID:  sourceID,
			SessionID: sessionID,
			Limit:     10,
		})
		if sErr == nil {
			returnedContent, batchFit = previewMatches(sRes, sourceID, notice)
		} else {
			returnedContent = notice
		}
	} else {
		// Fit the same redacted text on both passes, including when local
		// storage keeps the original command output.
		if !snap.SecretRedaction {
			for i, sec := range sections {
				sections[i], _ = security.Redact(sec)
			}
		}
		var preview func(string, int) string
		returnedContent, preview = previewBatch(sections, failed, notice, sourceID)
		batchFit = fitPreview(preview)
	}

	returnedContent, wireContent, _ := executionTexts(returnedContent, snap.SecretRedaction)
	var fields stablejson.Ordered
	if executionReceipt != "" {
		fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
	}
	fields = append(fields,
		stablejson.Field{Key: "commandsRun", Value: len(cmdList)},
		stablejson.Field{Key: "sourceId", Value: nullableStr(sourceID)},
		stablejson.Field{Key: "deduplicated", Value: deduplicated},
		stablejson.Field{Key: "rawBytes", Value: totalRawBytes},
		stablejson.Field{Key: "returnedBytes", Value: len(wireContent)},
	)
	if pemRedactions > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: pemRedactions})
	}
	fields = append(fields, stablejson.Field{Key: "content", Value: wireContent})

	sr := newShedReply(fields)
	sr.fitBody = batchFit
	if dbErr != nil || db == nil {
		return sr
	}
	sandboxBytes := int(totalRawBytes)
	if anyTruncated {
		sandboxBytes = 0
	}
	return recordExecutionReply(ctx, c, db, sr, store.Event{
		SessionID:        sessionID,
		Worktree:         string(cr.Logical()),
		Agent:            "antigravity",
		Kind:             "batch",
		Tool:             "ctx_batch",
		ExecutionReceipt: executionReceipt,
		SourceID:         sourceID,
		OK:               len(failed) == 0,
		Bytes:            int(totalRawBytes),
		Body:             returnedContent,
		SandboxBytes:     sandboxBytes,
	})
}

// The continuation offset counts complete hits. Refit whole prefixes of the
// same ranking when the outer JSON envelope needs more room.
func previewMatches(result store.SearchResult, sourceID, failure string) (string, bodyFitter) {
	var matches strings.Builder
	ends := make([]int, len(result.Hits)+1)
	for i, hit := range result.Hits {
		if i > 0 {
			matches.WriteString("\n\n---\n\n")
		}
		fmt.Fprintf(&matches, "[ord %d] %s", hit.Ord, hit.Snippet)
		ends[i+1] = matches.Len()
	}
	page := func(n int) string {
		notice := failure
		if n < result.TotalMatches {
			if notice != "" {
				notice += "\n"
			}
			if n == 0 && len(result.Hits) > 0 {
				notice += fmt.Sprintf("[Showing 0 of %d matches. Start with ctx_search(sourceId: %q, ord: %d). Repeat the same queries from the beginning (offset: 0)]",
					result.TotalMatches, sourceID, result.Hits[0].Ord)
			} else {
				// Replaying redacted query terms would change the ranking.
				notice += fmt.Sprintf("[Showing %d of %d matches. Repeat the original queries in ctx_search (sourceId: %q, offset: %d)]",
					n, result.TotalMatches, sourceID, n)
			}
		}
		if n > 0 && notice != "" {
			notice = "\n\n" + notice
		}
		return matches.String()[:ends[n]] + notice
	}
	n := len(result.Hits)
	content := page(n)
	for n > 0 && len(content) > maxInlinePreview-400 {
		n--
		content = page(n)
	}
	return content, func(_, suffix string, fits func(string) bool) string {
		for i := n - 1; i >= 0; i-- {
			candidate, _ := security.Redact(page(i))
			if fits(candidate) {
				return candidate
			}
		}
		if fits(suffix) {
			return suffix
		}
		return ""
	}
}

// previewBatch keeps each command's share when escaping requires a second cut.
// Scan for diagnostics only on failed commands.
func previewBatch(sections []string, failed map[int]bool, notice, sourceID string) (string, func(string, int) string) {
	want := make([]int, len(sections))
	for i, sec := range sections {
		want[i] = len(sec)
	}
	alloc := utf8cap.WaterFill(want, execPreviewBytes*2)
	parts := make([]string, len(sections))
	fit := make([]func(string, int) string, len(sections))
	truncated := false
	for i, sec := range sections {
		truncated = truncated || len(sec) > alloc[i]
		if failed[i] {
			parts[i], fit[i] = rankedExecutionPreview(sec, "", alloc[i], true)
		} else {
			fit[i] = executionPreview
			parts[i] = executionPreview(sec, alloc[i])
		}
		want[i] = len(parts[i])
	}
	if notice != "" {
		notice = "\n\n" + notice
	}
	text := strings.Join(parts, "\n") + notice
	if truncated && sourceID != "" {
		text += fmt.Sprintf("\n\n... [truncated to stay <=8.8 KB inline; use ctx_search(queries: [...], sourceId: %q) to query captured output]", sourceID)
	}
	return text, func(_ string, limit int) string {
		available := limit - len(notice) - len(parts) + 1
		if available <= 0 {
			return utf8cap.Truncate(notice, limit)
		}
		budgets := utf8cap.WaterFill(want, available)
		var b strings.Builder
		for i, part := range parts {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(fit[i](part, budgets[i]))
		}
		b.WriteString(notice)
		return b.String()
	}
}

// The index follows the local setting. MCP always redacts its reply, so build
// previews from the safe text before any shortening or byte accounting.
func executionTexts(text string, redactLocal bool) (local, wire string, localHits int) {
	safe, hits := security.Redact(text)
	if redactLocal {
		return safe, safe, hits
	}
	return text, safe, 0
}

func recordExecutionReply(ctx context.Context, c mcp.Call, db *store.DB, reply mcp.Reply, event store.Event) mcp.Reply {
	ready, payload := c.PrepareReply(reply)
	// Keep the original diagnostic preview for recovery. The counters describe
	// only the delivered body and the complete inner tool reply, respectively.
	var delivered struct {
		Output  string `json:"output"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal([]byte(payload.Text), &delivered)
	event.BindReply(payload.Text)
	event.ReturnedBytes = len(delivered.Output) + len(delivered.Content)
	n := len(payload.Text)
	event.OutputBytes = &n
	_ = db.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.RecordEvent(event)
		return err
	})
	return ready
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
