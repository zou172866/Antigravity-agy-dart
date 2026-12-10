package contexttools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
	snap := d.snapshot()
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
		if resolved, rErr := filepath.EvalSymlinks(absFile); rErr == nil {
			realFile = resolved
		}
		if (security.IsSensitivePath(absFile) || security.IsSensitivePath(realFile)) &&
			strings.EqualFold(snap.SensitiveFileGuard, "deny") {
			return mcp.Errorf("Tool error (ctx_execute): Blocked executing sensitive file %q because sensitiveFileGuard is set to 'deny'.", filepath.Base(absFile))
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

	start := d.now()
	out, runErr := sandbox.Run(ctx, sandbox.Job{
		Language:     lang,
		Code:         code,
		File:         expandedFile,
		Args:         []string(args.Args),
		Dir:          cr.Logical(),
		Timeout:      timeout,
		EnvAllowlist: snap.ExecEnvAllowlist,
	})
	if runErr != nil && out.Stderr == "" && out.Stdout == "" {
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

	db, dbErr := d.openStore()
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
	}

	previewCap := execPreviewBytes * 2
	if previewCap > maxInlinePreview {
		previewCap = maxInlinePreview
	}

	returnedText := fullOutput
	crushedJSON := false
	truncated := false
	if fullBytes > previewCap {
		if !out.Truncated && IsJSONLike(fullOutput) {
			if crushed, ok := CrushJSONWithOptions(fullOutput, CrushOptions{
				MaxBytes:         minInt(previewCap, 6200),
				SourceID:         sourceID,
				CaptureTruncated: out.Truncated,
				EmittedRawBytes:  emittedRawBytes,
			}); ok {
				returnedText = crushed.Text
				crushedJSON = true
			}
		}
		if !crushedJSON {
			returnedText = executionPreview(fullOutput, previewCap)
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

	if dbErr == nil && db != nil {
		exitCode := out.ExitCode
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
				SandboxBytes:     emittedRawBytes,
				ReturnedBytes:    returnedBytes,
			})
			return rErr
		})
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
	snap := d.snapshot()
	sessionID, _ := d.resolveSession(c, cr, true, "", "")

	timeout := time.Duration(snap.ExecTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	var sections []string
	var captureDelta int64
	pemRedactions := 0
	for _, cmd := range args.Commands {
		if strings.TrimSpace(cmd) == "" {
			continue
		}
		res, _ := sandbox.ShellExec(ctx, cmd, cr.Logical(), timeout)
		pemRedactions += res.PEMRedactions
		sec := fmt.Sprintf("=== Command: %s (exit: %d) ===\n%s", cmd, res.ExitCode, res.Stdout)
		if res.Stderr != "" {
			sec += "\n[stderr]\n" + res.Stderr
		}
		sec += "\n"
		if snap.SecretRedaction {
			var hits int
			sec, hits = security.Redact(sec)
			pemRedactions += hits
		}
		if res.Truncated {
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

	db, dbErr := d.openStore()
	var sourceID string
	var deduplicated bool
	if dbErr == nil && db != nil && len(combined) > 0 {
		_ = db.Update(ctx, func(tx *store.Tx) error {
			ref, iErr := tx.IndexContent(store.IndexInput{
				SessionID: sessionID,
				Worktree:  string(cr.Logical()),
				Agent:     "antigravity",
				Kind:      "batch",
				Label:     fmt.Sprintf("batch: %d commands", len(args.Commands)),
				Content:   combined,
				Dedup:     !anon,
			})
			if iErr == nil {
				sourceID = ref.SourceID
				deduplicated = ref.Deduplicated
			}
			return iErr
		})
	}

	var returnedContent string
	batchTruncated := false
	if len(args.Queries) > 0 && dbErr == nil && db != nil && sourceID != "" {
		sRes, sErr := db.Search(store.SearchQuery{
			Queries:   []string(args.Queries),
			SourceID:  sourceID,
			SessionID: sessionID,
			Limit:     10,
		})
		if sErr == nil {
			var parts []string
			sep := "\n\n---\n\n"
			rem := maxInlinePreview
			for _, h := range sRes.Hits {
				part := fmt.Sprintf("[ord %d] %s", h.Ord, h.Snippet)
				cost := len(part)
				if len(parts) > 0 {
					cost += len(sep)
				}
				if cost > rem {
					batchTruncated = true
					break
				}
				parts = append(parts, part)
				rem -= cost
			}
			returnedContent = strings.Join(parts, sep)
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
	}

	if batchTruncated && sourceID != "" {
		returnedContent += fmt.Sprintf("\n\n... [truncated to stay <=8.8 KB inline; use ctx_search(queries: [...], sourceId: %q) to query captured output]", sourceID)
	}

	returnedBytes := len(returnedContent)
	if dbErr == nil && db != nil {
		_ = db.Update(ctx, func(tx *store.Tx) error {
			_, rErr := tx.RecordEvent(store.Event{
				SessionID:        sessionID,
				Worktree:         string(cr.Logical()),
				Agent:            "antigravity",
				Kind:             "batch",
				Tool:             "ctx_batch",
				ExecutionReceipt: executionReceipt,
				SourceID:         sourceID,
				OK:               true,
				Bytes:            int(totalRawBytes),
				Body:             returnedContent,
				SandboxBytes:     int(totalRawBytes),
				ReturnedBytes:    returnedBytes,
			})
			return rErr
		})
	}

	var fields stablejson.Ordered
	if executionReceipt != "" {
		fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
	}
	fields = append(fields,
		stablejson.Field{Key: "commandsRun", Value: len(args.Commands)},
		stablejson.Field{Key: "sourceId", Value: nullableStr(sourceID)},
		stablejson.Field{Key: "deduplicated", Value: deduplicated},
		stablejson.Field{Key: "rawBytes", Value: totalRawBytes},
		stablejson.Field{Key: "returnedBytes", Value: returnedBytes},
	)
	if pemRedactions > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: pemRedactions})
	}
	fields = append(fields, stablejson.Field{Key: "content", Value: returnedContent})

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
