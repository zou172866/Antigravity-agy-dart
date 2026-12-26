package contexttools

import (
	"context"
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
	fullOutput := rawCombined
	redactedCount := out.PEMRedactions
	if snap.SecretRedaction {
		red, hits := security.Redact(rawCombined)
		fullOutput = red
		redactedCount += hits
	}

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
	label := intent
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

	previewCap := execPreviewBytes * 2
	if previewCap > maxInlinePreview {
		previewCap = maxInlinePreview
	}

	returnedText := fullOutput
	crushedJSON := false
	truncated := false
	if fullBytes > previewCap {
		if !out.Truncated && filters.IsJSONLike(fullOutput) {
			if crushed, ok := filters.CrushJSONWithOptions(fullOutput, filters.CrushOptions{
				MaxBytes:         min(previewCap, 6200),
				SourceID:         sourceID,
				CaptureTruncated: out.Truncated,
				EmittedRawBytes:  emittedRawBytes,
			}); ok {
				returnedText = crushed.Text
				crushedJSON = true
			}
		}
		if !crushedJSON {
			returnedText = executionPreviewForIntent(fullOutput, intent, previewCap)
			truncated = true
		}
	}

	if (truncated || out.Truncated) && !crushedJSON {
		if sourceID != "" {
			returnedText += fmt.Sprintf("\n\n... [truncated to protect context window; full output indexed into %s. Use ctx_search(queries: [...], sourceId: %q) to query it]", sourceID, sourceID)
		} else {
			returnedText += "\n\n... [truncated to protect context window]"
		}
	}

	returnedBytes := len(returnedText)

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
		stablejson.Field{Key: "intent", Value: nullableStr(intent)},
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
		stablejson.Field{Key: "returnedBytes", Value: returnedBytes},
	)
	if redactedCount > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: redactedCount})
	}
	fields = append(fields, stablejson.Field{Key: "output", Value: returnedText})

	if dbErr == nil && db != nil {
		exitCode := out.ExitCode
		sandboxBytes := emittedRawBytes
		if out.Truncated {
			sandboxBytes = 0
		}
		replyJSON, _ := fields.MarshalJSON()
		outBytes := len(replyJSON)
		_ = db.Update(ctx, func(tx *store.Tx) error {
			_, rErr := tx.RecordEvent(store.Event{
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
				ReturnedBytes:    returnedBytes,
				OutputBytes:      &outBytes,
			})
			return rErr
		})
	}

	sr := newShedReply(fields)
	sr.previewFn = executionPreview
	return sr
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
	failures := 0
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
		if isSpawnErr {
			failures++
			if firstFailure == "" {
				firstFailure = fmt.Sprintf("command %d (spawn error: %v)", i+1, runErr)
			}
		} else if !res.OK || res.ExitCode != 0 {
			failures++
			if firstFailure == "" {
				firstFailure = fmt.Sprintf("command %d (exit: %d)", i+1, res.ExitCode)
			}
		}
		pemRedactions += res.PEMRedactions
		var sec string
		if isSpawnErr {
			sec = fmt.Sprintf("=== Command: %s (spawn error: %v) ===\n%s", cmd, runErr, res.Stdout)
		} else {
			sec = fmt.Sprintf("=== Command: %s (exit: %d) ===\n%s", cmd, res.ExitCode, res.Stdout)
		}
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
	batchTruncated := false
	var notices []string
	if failures > 0 {
		notices = append(notices, fmt.Sprintf("[%d failed, first %s]", failures, firstFailure))
	}
	if len(args.Queries) > 0 && dbErr == nil && db != nil && sourceID != "" {
		sRes, sErr := db.Search(store.SearchQuery{
			Queries:   []string(args.Queries),
			SourceID:  sourceID,
			SessionID: sessionID,
			Limit:     10,
		})
		if sErr == nil {
			var parts []string
			for _, h := range sRes.Hits {
				parts = append(parts, fmt.Sprintf("[ord %d] %s", h.Ord, h.Snippet))
			}
			sep := "\n\n---\n\n"
			for {
				var curNotices []string
				curNotices = append(curNotices, notices...)
				if len(parts) < sRes.TotalMatches {
					batchTruncated = true
					curNotices = append(curNotices, fmt.Sprintf(
						"[Showing %d of %d matches. Repeat the same queries with ctx_search(queries: %q, sourceId: %q, offset: %d)]",
						len(parts), sRes.TotalMatches, []string(args.Queries), sourceID, len(parts),
					))
				}
				candidate := strings.Join(parts, sep)
				if len(curNotices) > 0 {
					if candidate != "" {
						candidate += "\n\n"
					}
					candidate += strings.Join(curNotices, "\n")
				}
				if len(candidate) <= maxInlinePreview-400 || len(parts) == 0 {
					returnedContent = candidate
					break
				}
				parts = parts[:len(parts)-1]
			}
		} else if len(notices) > 0 {
			returnedContent = strings.Join(notices, "\n")
		}
	} else {
		want := make([]int, len(sections))
		totalWant := 0
		for i, s := range sections {
			want[i] = len(s)
			totalWant += len(s)
		}
		alloc := utf8cap.WaterFill(want, execPreviewBytes*2)
		var parts []string
		for i, s := range sections {
			if alloc[i] < len(s) {
				batchTruncated = true
			}
			parts = append(parts, executionPreview(s, alloc[i]))
		}
		returnedContent = strings.Join(parts, "\n")
		if totalWant > execPreviewBytes*2 {
			batchTruncated = true
		}
		if len(notices) > 0 {
			if returnedContent != "" {
				returnedContent += "\n\n"
			}
			returnedContent += strings.Join(notices, "\n")
		}
		if batchTruncated && sourceID != "" {
			returnedContent += fmt.Sprintf("\n\n... [truncated to stay <=8.8 KB inline; use ctx_search(queries: [...], sourceId: %q) to query captured output]", sourceID)
		}
	}

	returnedBytes := len(returnedContent)
	var fields stablejson.Ordered
	if executionReceipt != "" {
		fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
	}
	fields = append(fields,
		stablejson.Field{Key: "commandsRun", Value: len(cmdList)},
		stablejson.Field{Key: "sourceId", Value: nullableStr(sourceID)},
		stablejson.Field{Key: "deduplicated", Value: deduplicated},
		stablejson.Field{Key: "rawBytes", Value: totalRawBytes},
		stablejson.Field{Key: "returnedBytes", Value: returnedBytes},
	)
	if pemRedactions > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: pemRedactions})
	}
	fields = append(fields, stablejson.Field{Key: "content", Value: returnedContent})

	if dbErr == nil && db != nil {
		sandboxBytes := int(totalRawBytes)
		if anyTruncated {
			sandboxBytes = 0
		}
		replyJSON, _ := fields.MarshalJSON()
		outBytes := len(replyJSON)
		_ = db.Update(ctx, func(tx *store.Tx) error {
			_, rErr := tx.RecordEvent(store.Event{
				SessionID:        sessionID,
				Worktree:         string(cr.Logical()),
				Agent:            "antigravity",
				Kind:             "batch",
				Tool:             "ctx_batch",
				ExecutionReceipt: executionReceipt,
				SourceID:         sourceID,
				OK:               failures == 0,
				Bytes:            int(totalRawBytes),
				Body:             returnedContent,
				SandboxBytes:     sandboxBytes,
				ReturnedBytes:    returnedBytes,
				OutputBytes:      &outBytes,
			})
			return rErr
		})
	}

	sr := newShedReply(fields)
	sr.previewFn = executionPreview
	return sr
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
