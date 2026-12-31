package contexttools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"agy-dart/internal/config"
	"agy-dart/internal/filters"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/ignore"
	"agy-dart/internal/mcp"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
)

const (
	maxIndexFileBytes       = 2 * 1024 * 1024
	maxIndexDirBytes        = 32 * 1024 * 1024
	defaultIndexMaxFiles    = 100
	maxIndexMaxFiles        = 500
	defaultScanDepth        = 4
	maxIndexDepth           = 10
	maxFetchBodyBytes       = 10 * 1024 * 1024
	maxFetchRedirects       = 5
	maxOversizedStatEntries = 2000
	maxOversizedDirsOut     = 5
)

type indexArgs struct {
	Cwd       string `json:"cwd"`
	Path      string `json:"path"`
	Glob      string `json:"glob"`
	MaxFiles  *int   `json:"maxFiles"`
	Depth     *int   `json:"depth"`
	URL       string `json:"url"`
	Content   string `json:"content"`
	Label     string `json:"label"`
	SessionID string `json:"sessionId"`
}

// pathList accepts either a single JSON string or a JSON array of strings (or stringified array).
type pathList []string

func (p *pathList) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*p = nil
		return nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("invalid 'path' string: %w", err)
		}
		st := strings.TrimSpace(s)
		if strings.HasPrefix(st, "[") && strings.HasSuffix(st, "]") {
			var arr []string
			if json.Unmarshal([]byte(st), &arr) == nil {
				*p = cleanNonEmptyStrings(arr)
				return nil
			}
		}
		if st == "" {
			*p = nil
			return nil
		}
		*p = []string{st}
		return nil
	case '[':
		var rawElems []json.RawMessage
		if err := json.Unmarshal(trimmed, &rawElems); err != nil {
			return fmt.Errorf("invalid 'path' array: %w", err)
		}
		out := make([]string, 0, len(rawElems))
		for _, el := range rawElems {
			var s string
			if err := json.Unmarshal(el, &s); err != nil {
				return fmt.Errorf("invalid 'path' array element: %w", err)
			}
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		*p = out
		return nil
	default:
		return fmt.Errorf("parameter 'path' must be a string or array of strings")
	}
}

func cleanNonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

type searchArgs struct {
	Cwd           string                `json:"cwd"`
	Queries       mcp.HostArray[string] `json:"queries"`
	Path          pathList              `json:"path"`
	Reverse       bool                  `json:"reverse"`
	Depth         *int                  `json:"depth"`
	SourceID      string                `json:"sourceId"`
	Ord           *int                  `json:"ord"`
	ByteOffset    *int                  `json:"byteOffset"`
	ContextChunks *int                  `json:"contextChunks"`
	SessionID     string                `json:"sessionId"`
	Scope         string                `json:"scope"`
	Limit         *int                  `json:"limit"`
	Offset        *int                  `json:"offset"`
}

type dirOversizeEntry struct {
	Dir   string `json:"dir"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

func (d Deps) callIndex(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[indexArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}

	rawURL := strings.TrimSpace(args.URL)
	rawPath := strings.TrimSpace(args.Path)
	rawContent := args.Content

	expandedPath := ""
	if rawPath != "" {
		expandedPath = pathutil.ExpandHome(rawPath, d.env().Home())
	}
	needsConfirmed := expandedPath != "" && !filepath.IsAbs(expandedPath)
	cr, confirmed, err := d.resolveCwd(ctx, c, args.Cwd, needsConfirmed)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}
	snap := d.snapshot()
	if confirmed {
		snap = d.snapshotFor(string(cr.Logical()))
	}
	sessionID, _ := d.resolveSession(c, cr, true, args.SessionID, "")
	anon := isAnonymousSession(sessionID)

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}

	resolvedLabel := strings.TrimSpace(args.Label)
	var kind string
	var textToIndex string
	var metaPath string
	var sensitiveWarning string
	redactedCount := 0

	if rawURL != "" {
		kind = "web"
		safeURL := sanitizeURLForDisplay(rawURL)
		if resolvedLabel == "" {
			resolvedLabel = safeURL
		}
		metaPath = safeURL
		fetched, fErr := d.fetchText(ctx, rawURL, security.FetchLimits{
			AllowPrivate: snap.AllowPrivateURLs,
			MaxRedirects: maxFetchRedirects,
			MaxBodyBytes: maxFetchBodyBytes,
		})
		if fErr != nil {
			return mcp.Errorf("Tool error (ctx_index): %v", fErr)
		}
		textToIndex = filters.StripANSIAndProgress(fetched)
	} else if expandedPath != "" {
		isRel := !filepath.IsAbs(expandedPath)
		resolvedAbs, rErr := pathutil.Resolve(string(cr.Logical()), expandedPath)
		if rErr != nil {
			return mcp.Errorf("Tool error (ctx_index): %v", rErr)
		}
		absPath := string(resolvedAbs)
		st, sErr := os.Stat(absPath)
		if sErr != nil {
			return mcp.Errorf("Tool error (ctx_index): File not found: %s", rawPath)
		}
		if st.IsDir() {
			insideWS := isRel || (cr.Logical() != "" && pathutil.Contains(cr.Logical(), pathutil.Abs(absPath)))
			return d.indexDirectory(ctx, c, db, cr, snap, sessionID, anon, absPath, rawPath, resolvedLabel, args.Glob, args.MaxFiles, args.Depth, insideWS)
		}
		if !st.Mode().IsRegular() {
			return mcp.Errorf("Tool error (ctx_index): Not a regular file or directory: %s", rawPath)
		}
		if st.Size() > maxIndexFileBytes {
			return mcp.Errorf("Tool error (ctx_index): File too large to index (%s exceeds %s limit): %s",
				formatBytes(st.Size()), formatBytes(maxIndexFileBytes), rawPath)
		}

		var realAbs string
		if isRel {
			resolvedReal, rErr := pathutil.Real(pathutil.Abs(absPath))
			if rErr != nil || !pathutil.Contains(cr.Real(), resolvedReal) {
				return mcp.Errorf("Tool error (ctx_index): Blocked indexing symlink escaping workspace: %s", rawPath)
			}
			realAbs = string(resolvedReal)
		} else {
			var escaped bool
			realAbs, escaped = checkSymlinkEscape(absPath, cr)
			if escaped {
				return mcp.Errorf("Tool error (ctx_index): Blocked indexing symlink escaping workspace: %s", rawPath)
			}
		}
		if security.IsSensitivePath(absPath) || security.IsSensitivePath(realAbs) {
			if denySensitiveFor(snap) {
				return mcp.Errorf("Tool error (ctx_index): Blocked indexing sensitive file %q because %s.", filepath.Base(absPath), snap.SensitiveFileGuardReason())
			}
			if snap.SecretRedaction {
				sensitiveWarning = fmt.Sprintf("Indexed file %q matches sensitive pattern; detected credentials were redacted before indexing.", filepath.Base(absPath))
			} else {
				sensitiveWarning = fmt.Sprintf("Indexed file %q matches sensitive pattern; warning: secret redaction is currently disabled.", filepath.Base(absPath))
			}
		}

		rawBytes, rErr := os.ReadFile(absPath)
		if rErr != nil {
			return mcp.Errorf("Tool error (ctx_index): %v", rErr)
		}
		decoded, decErr := utf8cap.DecodeText(rawBytes)
		if decErr != nil {
			return mcp.Errorf("Tool error (ctx_index): Binary file cannot be indexed as text: %s", rawPath)
		}
		kind = "file"
		if resolvedLabel == "" {
			resolvedLabel = rawPath
		}
		metaPath = rawPath
		textToIndex = filters.StripANSIAndProgress(decoded.Text)
	} else if rawContent != "" {
		kind = "text"
		if resolvedLabel == "" {
			resolvedLabel = "manual_index"
		}
		textToIndex = filters.StripANSIAndProgress(rawContent)
	} else {
		return mcp.Errorf("Tool error (ctx_index): No content, file path, or url provided to index")
	}

	if snap.SecretRedaction {
		if resolvedLabel != "" && !strings.HasPrefix(strings.ToLower(resolvedLabel), "http") {
			resolvedLabel, _ = security.Redact(resolvedLabel)
		}
		var hits int
		textToIndex, hits = security.Redact(textToIndex)
		redactedCount += hits
	}

	executionReceipt := ""
	if anon {
		executionReceipt = randomReceiptHex()
	}

	var ref store.SourceRef
	var reply mcp.Reply
	if err := db.Update(ctx, func(tx *store.Tx) error {
		var iErr error
		ref, iErr = tx.IndexContent(store.IndexInput{
			SessionID: sessionID,
			Worktree:  string(cr.Logical()),
			Agent:     "antigravity",
			Kind:      kind,
			Label:     resolvedLabel,
			Content:   textToIndex,
			Dedup:     !anon,
		})
		if iErr != nil {
			return iErr
		}

		msg := fmt.Sprintf("Indexed %s into %d chunks. Query with ctx_search.", formatBytes(int64(ref.BytesTotal)), ref.ChunkCount)
		if ref.Deduplicated {
			msg = fmt.Sprintf("Reused existing indexed source %s (%s, %d chunks, unchanged content). Query with ctx_search.",
				ref.SourceID, formatBytes(int64(ref.BytesTotal)), ref.ChunkCount)
		}

		var fields stablejson.Ordered
		if executionReceipt != "" {
			fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
		}
		fields = append(fields,
			stablejson.Field{Key: "sourceId", Value: ref.SourceID},
			stablejson.Field{Key: "label", Value: ref.Label},
			stablejson.Field{Key: "bytesTotal", Value: ref.BytesTotal},
			stablejson.Field{Key: "chunkCount", Value: ref.ChunkCount},
			stablejson.Field{Key: "deduplicated", Value: ref.Deduplicated},
		)
		if redactedCount > 0 {
			fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: redactedCount})
		}
		if sensitiveWarning != "" {
			fields = append(fields, stablejson.Field{Key: "sensitiveFileWarning", Value: sensitiveWarning})
		}
		fields = append(fields, stablejson.Field{Key: "message", Value: msg})

		evBytes := ref.BytesTotal
		if ref.Deduplicated {
			evBytes = 0
		}
		reply = recordReply(c, tx.Q, newShedReply(fields), store.Event{
			SessionID:        sessionID,
			Worktree:         string(cr.Logical()),
			Agent:            "antigravity",
			Kind:             "index",
			Tool:             "ctx_index",
			ExecutionReceipt: executionReceipt,
			SourceID:         ref.SourceID,
			Path:             metaPath,
			OK:               true,
			Bytes:            evBytes,
			Body:             msg,
			SandboxBytes:     evBytes,
		})
		return nil
	}); err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}

	if !ref.Deduplicated && snap.MaxDatabaseSizeMB > 0 {
		_, _ = db.EnforceMaxSize(ctx, int64(snap.MaxDatabaseSizeMB)*1024*1024)
	}

	return reply
}

func (d Deps) indexDirectory(
	ctx context.Context,
	c mcp.Call,
	db *store.DB,
	cr pathutil.ConfirmedRoot,
	cfgSnap config.Snapshot,
	sessionID identity.SessionID,
	anon bool,
	absDir, rawPath, label, globPattern string,
	maxFilesArg, depthArg *int,
	requireInsideWorkspace bool,
) mcp.Reply {
	dirRoot, err := pathutil.ConfirmRoot(absDir)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}
	if requireInsideWorkspace && !pathutil.Contains(cr.Real(), dirRoot.Real()) {
		return mcp.Errorf("Tool error (ctx_index): Blocked indexing directory escaping workspace: %s", rawPath)
	}
	if isUnsafeBroadDir(dirRoot.Real(), d.env().Home()) {
		return mcp.Errorf("Tool error (ctx_index): Refusing to index broad root/home directory %q", rawPath)
	}

	maxFiles := defaultIndexMaxFiles
	if maxFilesArg != nil && *maxFilesArg > 0 {
		maxFiles = min(*maxFilesArg, maxIndexMaxFiles)
	}
	effDepth := clampScanDepth(depthArg)

	matcher := ignore.Load(string(dirRoot.Real()), ignore.ProfileWalk)
	pruned := ignore.Pruned(ignore.ProfileWalk)

	skipped := map[string]int{
		"ignored":   0,
		"binary":    0,
		"sensitive": 0,
		"symlink":   0,
		"tooLarge":  0,
		"depth":     0,
	}
	var docs []string
	var totalBytes int64
	filesIndexed := 0
	truncatedByMaxFiles := false
	truncatedByBytes := false
	redactedCount := 0
	statEntries := 0
	dirStats := make(map[string]*dirOversizeEntry)

	rootStr := string(dirRoot.Real())
	_ = filepath.WalkDir(rootStr, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == rootStr {
			return nil
		}
		rel, rErr := filepath.Rel(rootStr, p)
		if rErr != nil {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		depth := strings.Count(relPosix, "/")
		if depth > effDepth {
			skipped["depth"]++
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		realTarget := p
		if entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			rt, eErr := pathutil.Real(pathutil.Abs(p))
			if eErr != nil || !pathutil.Contains(dirRoot.Real(), rt) {
				skipped["symlink"]++
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			realTarget = string(rt)
		}

		if entry.IsDir() {
			name := entry.Name()
			_, isPruned := pruned[name]
			if isPruned || matcher.Ignored(relPosix, true) {
				skipped["ignored"]++
				return filepath.SkipDir
			}
			return nil
		}

		if matcher.Ignored(relPosix, false) {
			skipped["ignored"]++
			return nil
		}
		if globPattern != "" && !ignore.GlobMatch(globPattern, relPosix) {
			return nil
		}
		if security.IsSensitivePath(relPosix) || security.IsSensitivePath(realTarget) {
			skipped["sensitive"]++
			return nil
		}
		info, iErr := entry.Info()
		if iErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > maxIndexFileBytes {
			skipped["tooLarge"]++
			return nil
		}

		recordDirStat(dirStats, relPosix, info.Size())

		if truncatedByMaxFiles || truncatedByBytes {
			statEntries++
			if statEntries >= maxOversizedStatEntries {
				return filepath.SkipAll
			}
			return nil
		}
		if filesIndexed >= maxFiles {
			truncatedByMaxFiles = true
			statEntries++
			return nil
		}
		if totalBytes+info.Size() > maxIndexDirBytes {
			truncatedByBytes = true
			statEntries++
			return nil
		}
		data, fErr := os.ReadFile(p)
		if fErr != nil {
			return nil
		}
		decoded, decErr := utf8cap.DecodeText(data)
		if decErr != nil {
			skipped["binary"]++
			return nil
		}
		content := filters.StripANSIAndProgress(decoded.Text)
		if cfgSnap.SecretRedaction {
			var hits int
			content, hits = security.Redact(content)
			redactedCount += hits
		}
		docs = append(docs, fmt.Sprintf("# File: %s\n\n%s\n", relPosix, content))
		totalBytes += int64(len(content))
		filesIndexed++
		return nil
	})

	if len(docs) == 0 {
		return mcp.Errorf("Tool error (ctx_index): No indexable text files found in directory %q", rawPath)
	}

	if label == "" {
		label = filepath.Base(string(dirRoot.Logical()))
		if label == "" || label == "." {
			label = "directory"
		}
	}
	if cfgSnap.SecretRedaction {
		label, _ = security.Redact(label)
	}

	executionReceipt := ""
	if anon {
		executionReceipt = randomReceiptHex()
	}

	nonZeroSkipped := make(map[string]int)
	for k, v := range skipped {
		if v > 0 {
			nonZeroSkipped[k] = v
		}
	}

	combined := strings.Join(docs, "\n")
	var ref store.SourceRef
	var reply mcp.Reply
	if err := db.Update(ctx, func(tx *store.Tx) error {
		var iErr error
		ref, iErr = tx.IndexContent(store.IndexInput{
			SessionID: sessionID,
			Worktree:  string(cr.Logical()),
			Agent:     "antigravity",
			Kind:      "directory",
			Label:     label,
			Content:   combined,
			Dedup:     !anon,
		})
		if iErr != nil {
			return iErr
		}

		msg := fmt.Sprintf("Indexed directory (%d files, %s, %d chunks) into %s. Query with ctx_search.",
			filesIndexed, formatBytes(int64(ref.BytesTotal)), ref.ChunkCount, ref.SourceID)
		if ref.Deduplicated {
			msg = fmt.Sprintf("Reused existing directory collection %s (%d files, %s, %d chunks, unchanged content). Query with ctx_search.",
				ref.SourceID, filesIndexed, formatBytes(int64(ref.BytesTotal)), ref.ChunkCount)
		}

		var fields stablejson.Ordered
		if executionReceipt != "" {
			fields = append(fields, stablejson.Field{Key: "executionReceipt", Value: executionReceipt})
		}
		fields = append(fields,
			stablejson.Field{Key: "sourceId", Value: ref.SourceID},
			stablejson.Field{Key: "kind", Value: "directory"},
			stablejson.Field{Key: "label", Value: ref.Label},
			stablejson.Field{Key: "filesIndexed", Value: filesIndexed},
			stablejson.Field{Key: "bytesTotal", Value: ref.BytesTotal},
			stablejson.Field{Key: "chunkCount", Value: ref.ChunkCount},
			stablejson.Field{Key: "deduplicated", Value: ref.Deduplicated},
		)
		if globPattern != "" {
			fields = append(fields, stablejson.Field{Key: "glob", Value: globPattern})
		}
		if len(nonZeroSkipped) > 0 {
			fields = append(fields, stablejson.Field{Key: "skipped", Value: nonZeroSkipped})
		}
		if truncatedByMaxFiles {
			fields = append(fields, stablejson.Field{Key: "truncatedByMaxFiles", Value: true})
		}
		if truncatedByBytes {
			fields = append(fields, stablejson.Field{Key: "truncatedByBytes", Value: true})
		}
		if truncatedByMaxFiles || truncatedByBytes {
			if oversized := topOversizedDirs(dirStats, maxOversizedDirsOut); len(oversized) > 0 {
				fields = append(fields, stablejson.Field{Key: "oversizedDirs", Value: oversized})
			}
		}
		if redactedCount > 0 {
			fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: redactedCount})
		}
		fields = append(fields, stablejson.Field{Key: "message", Value: msg})

		evBytes := ref.BytesTotal
		if ref.Deduplicated {
			evBytes = 0
		}
		reply = recordReply(c, tx.Q, newShedReply(fields), store.Event{
			SessionID:        sessionID,
			Worktree:         string(cr.Logical()),
			Agent:            "antigravity",
			Kind:             "index",
			Tool:             "ctx_index",
			ExecutionReceipt: executionReceipt,
			SourceID:         ref.SourceID,
			Path:             rawPath,
			OK:               true,
			Bytes:            evBytes,
			Body:             msg,
			SandboxBytes:     evBytes,
		})
		return nil
	}); err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}

	if !ref.Deduplicated && cfgSnap.MaxDatabaseSizeMB > 0 {
		_, _ = db.EnforceMaxSize(ctx, int64(cfgSnap.MaxDatabaseSizeMB)*1024*1024)
	}

	return reply
}

func recordReply(c mcp.Call, q store.Q, reply mcp.Reply, event store.Event) mcp.Reply {
	ready, payload := c.PrepareReply(reply)
	if !payload.IsError {
		event.BindReply(payload.Text)
		event.ReturnedBytes = len(payload.Text)
		_, _ = q.RecordEvent(event)
	}
	return ready
}

func matchInstructionSourceCandidates(sourceID, convID, boundWorkspace string, rules []string, incomplete bool) *handoff.UserInstructionSource {
	wsKey := rhWorkspaceKey(boundWorkspace)
	rawKey := rhRawWorkspaceKey(boundWorkspace)
	srcNode := handoff.BuildInstructionSource(convID, wsKey, rules, incomplete)
	if srcNode.SourceID == sourceID {
		return &srcNode
	}
	if rawKey != wsKey {
		srcRaw := handoff.BuildInstructionSource(convID, rawKey, rules, incomplete)
		if srcRaw.SourceID == sourceID {
			return &srcRaw
		}
	}
	srcLegacy := handoff.BuildInstructionSource(convID, boundWorkspace, rules, incomplete)
	if srcLegacy.SourceID == sourceID || sourceID == "user-instructions:"+convID {
		return &srcLegacy
	}
	return nil
}

func instructionWorkspaceMatches(cachedCwdKey, boundWorkspace string) bool {
	if cachedCwdKey == "" || boundWorkspace == "" {
		return false
	}
	wsKey := rhWorkspaceKey(boundWorkspace)
	rawKey := rhRawWorkspaceKey(boundWorkspace)
	if cachedCwdKey == wsKey || cachedCwdKey == rawKey || cachedCwdKey == boundWorkspace {
		return true
	}
	return rhWorkspaceKey(cachedCwdKey) == wsKey
}

// An issued handle is a cache key, never an identity or workspace credential.
// If live evidence exists it supersedes even a cached, previously valid page.
func (d Deps) instructionSource(owner identity.ConvID, workspace, sourceID string, includeDefault bool) *handoff.UserInstructionSource {
	if owner == "" {
		return nil
	}
	var path pathutil.Abs
	if dir, ok := handoff.ResolveConversationBrainDir(owner, d.BrainRoots, includeDefault); ok {
		path, _ = handoff.FindConversationTranscripts(dir)
	} else {
		path, _ = transcript.LocateTranscript(owner, d.BrainRoots...)
	}
	if path == "" {
		if d.issuedInstructions != nil {
			if ent, ok := d.issuedInstructions.Get(sourceID, d.now()); ok && ent.convID == owner && instructionWorkspaceMatches(ent.src.CwdKey, workspace) {
				return &ent.src
			}
		}
		return nil
	}
	rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
		ConvID: owner, TranscriptPath: path, BrainRoots: d.BrainRoots, IncludeDefaultRoots: includeDefault, ConstraintDetail: true,
	})
	if len(rec.FullUserConstraints) == 0 && !rec.UserConstraintsOmitted {
		return nil
	}
	if sourceID != "" {
		return matchInstructionSourceCandidates(sourceID, string(owner), workspace, rec.FullUserConstraints, rec.UserConstraintsIncomplete)
	}
	src := handoff.BuildInstructionSource(string(owner), rhWorkspaceKey(workspace), rec.FullUserConstraints, rec.UserConstraintsIncomplete)
	return &src
}

func (d Deps) callSearch(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[searchArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", err)
	}
	scope := strings.TrimSpace(args.Scope)
	if scope == "" {
		scope = "session"
	}
	if scope != "session" && scope != "worktree" && scope != "all" {
		return mcp.Errorf("Tool error (ctx_search): invalid scope %q", scope)
	}

	sourceID := strings.TrimSpace(args.SourceID)
	isInstructionSource := strings.HasPrefix(sourceID, "user-instructions:")
	isReadHistorySource := strings.HasPrefix(sourceID, "read-history:")
	if args.ByteOffset != nil {
		if *args.ByteOffset < 0 {
			return mcp.Errorf("Tool error (ctx_search): Parameter 'byteOffset' must be a non-negative integer")
		}
		if *args.ByteOffset > 0 && args.Ord == nil {
			return mcp.Errorf("Tool error (ctx_search): Parameter 'byteOffset' requires 'ord'")
		}
	}

	targetPaths := []string(args.Path)
	needsConfirmed := !isInstructionSource && (scope == "worktree" || hasRelativeLocalPath(targetPaths, d.env().Home()))
	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", err)
	}
	a, err := d.resolveRead(ctx, c, db.Q, args.Cwd, args.SessionID, scope, needsConfirmed)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", err)
	}
	cr, indexSessionID, directConvID := a.root, a.target, a.owner
	snap := d.snapshot()
	if a.confirmed || args.Cwd != "" {
		snap = d.snapshotFor(string(cr.Logical()))
	}
	sessionID := indexSessionID
	if scope != "session" {
		sessionID = ""
		directConvID = ""
	}
	q := db.ForSessionReads(cr)
	includeFamily := directConvID != "" && !isReadHistorySource && !isInstructionSource
	canWrite := scope == "session" && (directConvID != "" || isAnonymousSession(sessionID))
	explicitRecallSourceID := ""
	if sourceID != "" && !isReadHistorySource && !isInstructionSource {
		explicitRecallSourceID = sourceID
	}
	// Only the caller's writable session gets a byte count, never search text.
	searchReply := func(reply mcp.Reply, explicitSourceID string) mcp.Reply {
		if !canWrite {
			return reply
		}
		ready, payload := c.PrepareReply(reply)
		if !payload.IsError {
			ev := store.Event{
				SessionID:     sessionID,
				Worktree:      string(cr.Logical()),
				Agent:         "antigravity",
				Kind:          "retrieval",
				Tool:          "ctx_search",
				OK:            true,
				ReturnedBytes: len(payload.Text),
			}
			ev.BindReply(payload.Text)
			if explicitSourceID != "" && explicitRecallVerified(payload.Text, explicitSourceID, args.Ord != nil) {
				ev.SourceID = explicitSourceID
			}
			_, _ = db.Q.RecordEvent(ev)
		}
		return ready
	}
	// An explicit file lookup may be expanded on the next call, even when
	// the caller cannot write the selected session. Keep its JIT rows separate.
	if !canWrite && (len(targetPaths) > 0 || strings.HasPrefix(sourceID, "jit_")) {
		indexSessionID = identity.AnonymousSession(string(cr.Real()) + "\x00jit:" + string(a.target))
		if scope == "session" {
			sessionID = indexSessionID
		}
	}

	memEnabled := snap.MemoryBank
	if canWrite && memEnabled && cr.Logical() != "" && len(targetPaths) == 0 && (sourceID == "" || strings.HasPrefix(sourceID, "mem:")) {
		if bank, bErr := memorybank.ForWorkspace(string(cr.Logical()), d.env().Home(), snap.MemoryDir); bErr == nil {
			_, _ = bank.SyncToFTS(ctx, db, sessionID)
		}
	}

	if args.Ord != nil {
		if sourceID == "" {
			return mcp.Errorf("Tool error (ctx_search): Parameter 'sourceId' is required when expanding chunks by 'ord'")
		}
		if *args.Ord < 0 {
			return mcp.Errorf("Tool error (ctx_search): Parameter 'ord' must be a non-negative integer")
		}
		around := 0
		if args.ContextChunks != nil {
			around = *args.ContextChunks
			if around < 0 {
				around = 0
			}
			if around > 3 {
				around = 3
			}
		}

		var win *store.ChunkWindowResult
		includeDefault := !d.DisableDefaultBrainRoots && os.Getenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS") != "1"
		if isReadHistorySource {
			if directConvID != "" {
				win, _ = expandReadHistoryWindow(db, directConvID, string(cr.Logical()), sourceID, *args.Ord, around, d.BrainRoots, includeDefault)
			}
		} else if isInstructionSource {
			if src := d.instructionSource(directConvID, string(cr.Logical()), sourceID, includeDefault); src != nil {
				if w, ok := handoff.InstructionWindow(*src, *args.Ord, around); ok {
					win = &w
				}
			}
		} else {
			var wErr error
			win, wErr = q.ChunkWindow(store.ChunkWindowQuery{
				SourceID:      sourceID,
				Ord:           *args.Ord,
				Around:        around,
				SessionID:     sessionID,
				Worktree:      string(cr.Logical()),
				Scope:         scope,
				IncludeMemory: &memEnabled,
				IncludeFamily: includeFamily,
			})
			if wErr != nil {
				return mcp.Errorf("Tool error (ctx_search): %v", wErr)
			}
		}
		if win == nil || win.ChunkCount == 0 {
			return searchReply(newShedReply(stablejson.Ordered{
				{Key: "mode", Value: "chunk_window"},
				{Key: "sourceId", Value: sourceID},
				{Key: "ord", Value: *args.Ord},
				{Key: "found", Value: false},
				{Key: "chunkCount", Value: 0},
				{Key: "returned", Value: 0},
				{Key: "chunks", Value: []store.Chunk{}},
			}), "")
		}

		return searchReply(buildChunkWindowReply(win, *args.Ord, args.ByteOffset), explicitRecallSourceID)
	}

	var queries []string
	for _, q := range args.Queries {
		if qt := strings.TrimSpace(q); qt != "" {
			queries = append(queries, qt)
		}
	}
	if len(queries) == 0 {
		return mcp.Errorf("Tool error (ctx_search): Provide non-empty 'queries' (or 'sourceId' + 'ord' to expand a chunk)")
	}

	limit := 5
	if args.Limit != nil && *args.Limit > 0 {
		limit = *args.Limit
	}
	offset := 0
	if args.Offset != nil && *args.Offset >= 0 {
		offset = *args.Offset
	}

	var jitSourceIDs []string
	var oversizedDirs []dirOversizeEntry
	var jitIndexedFresh int
	if len(targetPaths) > 0 {
		var jitErr error
		jitSourceIDs, oversizedDirs, jitIndexedFresh, jitErr = d.jitIndexTargets(ctx, db, cr, snap, indexSessionID, targetPaths, args.Depth)
		if jitErr != nil {
			return mcp.Errorf("Tool error (ctx_search): %v", jitErr)
		}
	}

	echoed := make([]string, 0, min(len(queries), 20))
	for i := 0; i < len(queries) && i < 20; i++ {
		q := queries[i]
		if len(q) > 200 {
			q = utf8cap.Truncate(q, 196) + "..."
		}
		echoed = append(echoed, q)
	}

	if len(targetPaths) > 0 && len(jitSourceIDs) == 0 {
		fields := stablejson.Ordered{
			{Key: "queries", Value: echoed},
			{Key: "totalMatches", Value: 0},
			{Key: "returned", Value: 0},
			{Key: "offset", Value: offset},
			{Key: "hits", Value: []store.Hit{}},
		}
		if args.Reverse {
			fields = append(fields, stablejson.Field{Key: "reverse", Value: true})
		}
		if len(oversizedDirs) > 0 {
			fields = append(fields, stablejson.Field{Key: "oversizedDirs", Value: oversizedDirs})
		}
		return searchReply(newShedReply(fields), "")
	}

	res, sErr := q.Search(store.SearchQuery{
		Queries:       queries,
		SourceID:      sourceID,
		SourceIDs:     jitSourceIDs,
		SessionID:     sessionID,
		Worktree:      string(cr.Logical()),
		Scope:         scope,
		Limit:         limit,
		Offset:        offset,
		IncludeMemory: &memEnabled,
		IncludeFamily: includeFamily,
		Reverse:       args.Reverse,
	})
	if sErr != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", sErr)
	}

	if jitIndexedFresh > 0 && snap.MaxDatabaseSizeMB > 0 {
		_, _ = db.EnforceMaxSize(ctx, int64(snap.MaxDatabaseSizeMB)*1024*1024)
	}

	if len(targetPaths) == 0 && directConvID != "" && (sourceID == "" || isReadHistorySource || isInstructionSource) {
		includeDefault := !d.DisableDefaultBrainRoots && os.Getenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS") != "1"
		if sourceID == "" || isReadHistorySource {
			rhHits, rhMatches := searchReadHistory(db, directConvID, string(cr.Logical()), sourceID, queries, offset, limit, res.TotalMatches, d.BrainRoots, includeDefault)
			if rhMatches > 0 {
				rem := limit - len(res.Hits)
				if rem > 0 {
					if len(rhHits) > rem {
						rhHits = rhHits[:rem]
					}
					res.Hits = append(res.Hits, rhHits...)
				}
				res.TotalMatches += rhMatches
			}
		}
		if sourceID == "" || isInstructionSource {
			var matched []store.Hit
			if src := d.instructionSource(directConvID, string(cr.Logical()), sourceID, includeDefault); src != nil {
				matched = handoff.MatchInstructionSource(*src, queries, len(src.Chunks))
			}
			priorMatches := res.TotalMatches
			res.TotalMatches += len(matched)
			for i, mh := range matched {
				if priorMatches+i >= offset && len(res.Hits) < limit {
					res.Hits = append(res.Hits, mh)
				}
			}
		}
	}

	hits := make([]store.Hit, len(res.Hits))
	for i, h := range res.Hits {
		h.Title = searchLabel(h.Title)
		hits[i] = h
	}

	fields := stablejson.Ordered{
		{Key: "queries", Value: echoed},
		{Key: "totalMatches", Value: res.TotalMatches},
		{Key: "returned", Value: len(hits)},
		{Key: "offset", Value: res.Offset},
		{Key: "hits", Value: hits},
	}
	if args.Reverse {
		fields = append(fields, stablejson.Field{Key: "reverse", Value: true})
	}
	if len(oversizedDirs) > 0 {
		fields = append(fields, stablejson.Field{Key: "oversizedDirs", Value: oversizedDirs})
	}
	if res.HasTruncatedSnippet {
		fields = append(fields, stablejson.Field{Key: "expandHint", Value: expandSnippetHint})
	}
	return searchReply(mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		return fitSearchPage(fields, hits, queries, b)
	}), explicitRecallSourceID)
}

func explicitRecallVerified(payloadText, explicitSourceID string, isChunkWindow bool) bool {
	if explicitSourceID == "" || strings.TrimSpace(payloadText) == "" {
		return false
	}
	var wire struct {
		Found    bool `json:"found"`
		Returned int  `json:"returned"`
		Chunks   []struct {
			Body string `json:"body"`
		} `json:"chunks"`
		Hits []struct {
			SourceID string `json:"sourceId"`
			Snippet  string `json:"snippet"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(payloadText), &wire); err != nil || wire.Returned <= 0 {
		return false
	}
	if isChunkWindow {
		if !wire.Found {
			return false
		}
		for _, ch := range wire.Chunks {
			if ch.Body != "" {
				return true
			}
		}
		return false
	}
	for _, h := range wire.Hits {
		if h.SourceID == explicitSourceID && h.Snippet != "" {
			return true
		}
	}
	return false
}

const expandSnippetHint = "Use ctx_search(sourceId, ord, contextChunks) to expand truncated snippets."

// Fit a ranked prefix before shortening the first hit. Keep returned in sync
// with the page so callers can resume at offset + returned.
func fitSearchPage(fields stablejson.Ordered, hits []store.Hit, queries []string, b utf8cap.Budget) mcp.Payload {
	if len(hits) == 0 {
		return newShedReply(fields).Fit(b)
	}
	fields = cloneOrdered(fields)
	render := func() string {
		raw, _ := fields.MarshalJSON()
		return string(raw)
	}
	var p mcp.Payload
	fits := func() bool {
		p.Text = render()
		return utf8cap.EscapedLen(p.Text) <= int(b)
	}
	setHits := func(page []store.Hit) {
		setField(&fields, "wireTruncated", true)
		setField(&fields, "hits", page)
		setField(&fields, "returned", len(page))
	}

	// The snippets alone give a lower bound. Skip impossible page sizes
	// without serializing every combination of the remaining hits.
	n, used := 0, 0
	for _, hit := range hits {
		used += utf8cap.EscapedLen(hit.Snippet)
		if used > int(b) {
			break
		}
		n++
	}
	hasHint := hasField(fields, "expandHint")
	for {
		if n > 0 && n < len(hits) {
			setHits(hits[:n])
		}
		if n > 0 && fits() {
			return p
		}
		setField(&fields, "wireTruncated", true)
		// Shorten the request echo before giving up a result or its hint.
		if echoed, _ := getFieldVal(fields, "queries").([]string); len(echoed) > 1 {
			setField(&fields, "queries", echoed[:1])
			continue
		}
		if n == 0 {
			break
		}
		if hasHint {
			setField(&fields, "expandHint", "")
			if fits() {
				return p
			}
			setField(&fields, "expandHint", expandSnippetHint)
		}
		n--
	}

	// Size the escaped JSON string inside a fixed envelope. Use the original
	// queries, since the echoed list can omit the matching term entirely.
	page := []store.Hit{hits[0]}
	setHits(page)
	setField(&fields, "expandHint", expandSnippetHint)
	snippet, _ := security.Redact(page[0].Snippet)
	page[0].Snippet = ""
	remaining := int(b) - utf8cap.EscapedLen(render())
	page[0].Snippet = binarySearchWireString(snippet, "", hits[0].SnippetPreview(snippet, queries), func(candidate string) bool {
		quoted := marshalNoEscape(candidate)
		return utf8cap.EscapedLen(quoted[1:len(quoted)-1]) <= remaining
	})
	if fits() {
		return p
	}
	return newShedReply(fields).Fit(b)
}

func (d Deps) jitIndexTargets(
	ctx context.Context,
	db *store.DB,
	cr pathutil.ConfirmedRoot,
	snap config.Snapshot,
	sessionID identity.SessionID,
	targets []string,
	depthArg *int,
) (sourceIDs []string, oversized []dirOversizeEntry, indexedFresh int, err error) {
	seenIDs := make(map[string]bool)
	addID := func(id string) {
		if id != "" && !seenIDs[id] {
			seenIDs[id] = true
			sourceIDs = append(sourceIDs, id)
		}
	}

	anon := isAnonymousSession(sessionID)
	effDepth := clampScanDepth(depthArg)
	dirStats := make(map[string]*dirOversizeEntry)
	anyDirTruncated := false

	for _, rawTarget := range targets {
		if isHTTPURL(rawTarget) {
			safeURL := sanitizeURLForDisplay(rawTarget)
			fetched, fErr := d.fetchText(ctx, rawTarget, security.FetchLimits{
				AllowPrivate: snap.AllowPrivateURLs,
				MaxRedirects: maxFetchRedirects,
				MaxBodyBytes: maxFetchBodyBytes,
			})
			if fErr != nil {
				return nil, nil, indexedFresh, fErr
			}
			processed := filters.StripANSIAndProgress(fetched)
			if snap.SecretRedaction {
				processed, _ = security.Redact(processed)
			}
			sum := sha256.Sum256([]byte(processed))
			contentHash := hex.EncodeToString(sum[:])

			mk := jitMetaKey(sessionID, string(cr.Logical()), "url:"+safeURL)
			prev, ok, _ := store.GetMeta(db.Q, mk)
			redactionStale := snap.SecretRedaction && !prev.Redacted
			hasDedicatedID := ok && prev.SourceID != "" && strings.HasPrefix(prev.SourceID, "jit_") && db.SourceExists(prev.SourceID)
			if hasDedicatedID && !redactionStale && prev.ContentHash == contentHash {
				db.TouchSource(prev.SourceID, d.now().UnixMilli())
				addID(prev.SourceID)
				continue
			}

			prevID := ""
			if hasDedicatedID {
				prevID = prev.SourceID
			}

			var ref store.SourceRef
			if uErr := db.Update(ctx, func(tx *store.Tx) error {
				var iErr error
				ref, iErr = tx.IndexContent(store.IndexInput{
					SessionID: sessionID,
					Worktree:  string(cr.Logical()),
					Agent:     "antigravity",
					Kind:      "web",
					Label:     safeURL,
					Content:   processed,
					SourceID:  prevID,
					Dedup:     false,
					JIT:       true,
				})
				if iErr != nil {
					return iErr
				}
				return store.SetMeta(tx.Q, mk, store.JITSourceMeta{
					SourceID:    ref.SourceID,
					ContentHash: contentHash,
					Redacted:    snap.SecretRedaction,
				})
			}); uErr != nil {
				return nil, nil, indexedFresh, uErr
			}
			if !ref.Deduplicated {
				indexedFresh++
			}
			addID(ref.SourceID)
			continue
		}

		expanded := pathutil.ExpandHome(rawTarget, d.env().Home())
		isRel := !filepath.IsAbs(expanded)
		resolvedAbs, rErr := pathutil.Resolve(string(cr.Logical()), expanded)
		if rErr != nil {
			return nil, nil, indexedFresh, rErr
		}
		absPath := string(resolvedAbs)

		st, sErr := os.Stat(absPath)
		if sErr != nil {
			return nil, nil, indexedFresh, fmt.Errorf("File not found: %s", rawTarget)
		}

		if st.IsDir() {
			dirRoot, rErr := pathutil.ConfirmRoot(absPath)
			if rErr != nil {
				return nil, nil, indexedFresh, rErr
			}
			insideWS := isRel || (cr.Logical() != "" && pathutil.Contains(cr.Logical(), pathutil.Abs(absPath)))
			if insideWS && !pathutil.Contains(cr.Real(), dirRoot.Real()) {
				return nil, nil, indexedFresh, fmt.Errorf("Blocked indexing directory escaping workspace: %s", rawTarget)
			}
			if isUnsafeBroadDir(dirRoot.Real(), d.env().Home()) {
				return nil, nil, indexedFresh, fmt.Errorf("Refusing to index broad root/home directory %q", rawTarget)
			}

			matcher := ignore.Load(string(dirRoot.Real()), ignore.ProfileWalk)
			pruned := ignore.Pruned(ignore.ProfileWalk)
			rootStr := string(dirRoot.Real())
			filesIndexed := 0
			var totalBytes int64
			truncFiles := false
			truncBytes := false
			statEntries := 0

			type fileCand struct {
				absPath  string
				realPath string
				mtimeNs  int64
				size     int64
			}
			var cands []fileCand

			_ = filepath.WalkDir(rootStr, func(p string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil || p == rootStr {
					return nil
				}
				rel, relErr := filepath.Rel(rootStr, p)
				if relErr != nil {
					return nil
				}
				relPosix := filepath.ToSlash(rel)
				depth := strings.Count(relPosix, "/")
				if depth > effDepth {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}

				realTarget := p
				if entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
					rt, eErr := pathutil.Real(pathutil.Abs(p))
					if eErr != nil || !pathutil.Contains(dirRoot.Real(), rt) {
						if entry.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					realTarget = string(rt)
				}

				if entry.IsDir() {
					_, isPruned := pruned[entry.Name()]
					if isPruned || matcher.Ignored(relPosix, true) {
						return filepath.SkipDir
					}
					return nil
				}
				if matcher.Ignored(relPosix, false) {
					return nil
				}
				if security.IsSensitivePath(relPosix) || security.IsSensitivePath(realTarget) {
					return nil
				}
				info, iErr := entry.Info()
				if iErr != nil || !info.Mode().IsRegular() || info.Size() > maxIndexFileBytes {
					return nil
				}

				recordDirStat(dirStats, relPosix, info.Size())

				if truncFiles || truncBytes {
					statEntries++
					if statEntries >= maxOversizedStatEntries {
						return filepath.SkipAll
					}
					return nil
				}
				if filesIndexed >= defaultIndexMaxFiles {
					truncFiles = true
					statEntries++
					return nil
				}
				if totalBytes+info.Size() > maxIndexDirBytes {
					truncBytes = true
					statEntries++
					return nil
				}
				cands = append(cands, fileCand{
					absPath:  p,
					realPath: realTarget,
					mtimeNs:  info.ModTime().UnixNano(),
					size:     info.Size(),
				})
				totalBytes += info.Size()
				filesIndexed++
				return nil
			})

			if truncFiles || truncBytes {
				anyDirTruncated = true
			}

			for _, cand := range cands {
				srcID, fresh, fErr := d.jitIndexFile(ctx, db, cr, snap, sessionID, anon, cand.absPath, cand.realPath, cand.mtimeNs, cand.size, false)
				if fErr != nil {
					continue // skip unreadable/binary files inside directory
				}
				if fresh {
					indexedFresh++
				}
				addID(srcID)
			}
			continue
		}

		if !st.Mode().IsRegular() {
			return nil, nil, indexedFresh, fmt.Errorf("Not a regular file or directory: %s", rawTarget)
		}
		if st.Size() > maxIndexFileBytes {
			return nil, nil, indexedFresh, fmt.Errorf("File too large to index (%s exceeds %s limit): %s",
				formatBytes(st.Size()), formatBytes(maxIndexFileBytes), rawTarget)
		}

		var realAbs string
		if isRel {
			resolvedReal, rErr := pathutil.Real(pathutil.Abs(absPath))
			if rErr != nil || !pathutil.Contains(cr.Real(), resolvedReal) {
				return nil, nil, indexedFresh, fmt.Errorf("Blocked indexing symlink escaping workspace: %s", rawTarget)
			}
			realAbs = string(resolvedReal)
		} else {
			var escaped bool
			realAbs, escaped = checkSymlinkEscape(absPath, cr)
			if escaped {
				return nil, nil, indexedFresh, fmt.Errorf("Blocked indexing symlink escaping workspace: %s", rawTarget)
			}
		}
		if security.IsSensitivePath(absPath) || security.IsSensitivePath(realAbs) {
			if denySensitiveFor(snap) {
				return nil, nil, indexedFresh, fmt.Errorf("Blocked indexing sensitive file %q because %s.", filepath.Base(absPath), snap.SensitiveFileGuardReason())
			}
		}

		srcID, fresh, fErr := d.jitIndexFile(ctx, db, cr, snap, sessionID, anon, absPath, realAbs, st.ModTime().UnixNano(), st.Size(), true)
		if fErr != nil {
			return nil, nil, indexedFresh, fmt.Errorf("%s: %w", rawTarget, fErr)
		}
		if fresh {
			indexedFresh++
		}
		addID(srcID)
	}

	if anyDirTruncated {
		oversized = topOversizedDirs(dirStats, maxOversizedDirsOut)
	}
	return sourceIDs, oversized, indexedFresh, nil
}

func (d Deps) jitIndexFile(
	ctx context.Context,
	db *store.DB,
	cr pathutil.ConfirmedRoot,
	snap config.Snapshot,
	sessionID identity.SessionID,
	anon bool,
	absPath, realAbs string,
	mtimeNs, size int64,
	strictSingle bool,
) (sourceID string, indexedFresh bool, err error) {
	mk := jitMetaKey(sessionID, string(cr.Logical()), "file:"+normalizeJITPath(realAbs))
	prev, ok, _ := store.GetMeta(db.Q, mk)
	redactionStale := snap.SecretRedaction && !prev.Redacted
	hasDedicatedID := ok && prev.SourceID != "" && strings.HasPrefix(prev.SourceID, "jit_") && db.SourceExists(prev.SourceID)
	if hasDedicatedID && !redactionStale && prev.MtimeNs == mtimeNs && prev.Size == size {
		db.TouchSource(prev.SourceID, d.now().UnixMilli())
		return prev.SourceID, false, nil
	}

	rawBytes, rErr := os.ReadFile(absPath)
	if rErr != nil {
		return "", false, rErr
	}
	decoded, decErr := utf8cap.DecodeText(rawBytes)
	if decErr != nil {
		if strictSingle {
			return "", false, fmt.Errorf("Binary file cannot be indexed as text")
		}
		return "", false, decErr
	}

	textToIndex := filters.StripANSIAndProgress(decoded.Text)
	label := absPath
	if snap.SecretRedaction {
		label, _ = security.Redact(label)
		textToIndex, _ = security.Redact(textToIndex)
	}

	prevID := ""
	if hasDedicatedID {
		prevID = prev.SourceID
	}

	var ref store.SourceRef
	if uErr := db.Update(ctx, func(tx *store.Tx) error {
		var iErr error
		ref, iErr = tx.IndexContent(store.IndexInput{
			SessionID: sessionID,
			Worktree:  string(cr.Logical()),
			Agent:     "antigravity",
			Kind:      "file",
			Label:     label,
			Content:   textToIndex,
			SourceID:  prevID,
			Dedup:     false,
			JIT:       true,
		})
		if iErr != nil {
			return iErr
		}
		return store.SetMeta(tx.Q, mk, store.JITSourceMeta{
			SourceID:    ref.SourceID,
			MtimeNs:     mtimeNs,
			Size:        size,
			ContentHash: ref.ContentHash,
			Redacted:    snap.SecretRedaction,
		})
	}); uErr != nil {
		return "", false, uErr
	}
	return ref.SourceID, true, nil
}

func jitMetaKey(sessionID identity.SessionID, worktree, target string) store.MetaKey[store.JITSourceMeta] {
	wt := filepath.ToSlash(filepath.Clean(worktree))
	if runtime.GOOS == "windows" {
		wt = strings.ToLower(wt)
	}
	sum := sha256.Sum256([]byte(string(sessionID) + "\x00" + wt + "\x00" + target))
	return store.KeyJITSource(hex.EncodeToString(sum[:16]))
}

func normalizeJITPath(p string) string {
	s := filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		return strings.ToLower(s)
	}
	return s
}

func isHTTPURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func hasRelativeLocalPath(paths []string, home string) bool {
	for _, p := range paths {
		if isHTTPURL(p) {
			continue
		}
		expanded := pathutil.ExpandHome(p, home)
		if !filepath.IsAbs(expanded) {
			return true
		}
	}
	return false
}

func checkSymlinkEscape(absPath string, cr pathutil.ConfirmedRoot) (realAbs string, escaped bool) {
	normAbs := pathutil.Abs(absPath)
	if r, err := pathutil.Resolve("", absPath); err == nil {
		normAbs = r
	}
	inWS := pathutil.Contains(cr.Logical(), normAbs) || pathutil.Contains(cr.Real(), normAbs)
	resolved, rErr := pathutil.Real(normAbs)
	if rErr != nil {
		if inWS {
			return absPath, true
		}
		return absPath, false
	}
	realAbs = string(resolved)
	if !inWS {
		return realAbs, false
	}
	if !pathutil.Contains(cr.Real(), resolved) {
		return realAbs, true
	}
	return realAbs, false
}

func clampScanDepth(depthArg *int) int {
	if depthArg == nil {
		return defaultScanDepth
	}
	d := *depthArg
	if d < 0 {
		return 0
	}
	if d > maxIndexDepth {
		return maxIndexDepth
	}
	return d
}

func recordDirStat(stats map[string]*dirOversizeEntry, relPosix string, size int64) {
	sub := "."
	if idx := strings.IndexByte(relPosix, '/'); idx > 0 {
		sub = relPosix[:idx]
	}
	ent, ok := stats[sub]
	if !ok {
		ent = &dirOversizeEntry{Dir: sub}
		stats[sub] = ent
	}
	ent.Files++
	ent.Bytes += size
}

func topOversizedDirs(stats map[string]*dirOversizeEntry, limit int) []dirOversizeEntry {
	if len(stats) == 0 || limit <= 0 {
		return nil
	}
	out := make([]dirOversizeEntry, 0, len(stats))
	for _, ent := range stats {
		out = append(out, *ent)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		if out[i].Files != out[j].Files {
			return out[i].Files > out[j].Files
		}
		return out[i].Dir < out[j].Dir
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func matchesAnyQuery(text string, queries []string) bool {
	lower := strings.ToLower(text)
	for _, q := range queries {
		if strings.Contains(lower, strings.ToLower(q)) {
			return true
		}
	}
	return false
}

func isUnsafeBroadDir(realDir pathutil.Abs, home string) bool {
	s := filepath.Clean(string(realDir))
	if s == "/" || s == `\` || (len(s) == 3 && s[1] == ':' && (s[2] == '\\' || s[2] == '/')) {
		return true
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		if realHome, err := filepath.EvalSymlinks(home); err == nil {
			home = realHome
		}
		if strings.EqualFold(filepath.Clean(home), s) {
			return true
		}
	}
	return false
}

func sanitizeURLForDisplay(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
