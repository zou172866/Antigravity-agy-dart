package contexttools

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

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
	maxIndexFileBytes    = 2 * 1024 * 1024
	maxIndexDirBytes     = 32 * 1024 * 1024
	defaultIndexMaxFiles = 100
	maxIndexMaxFiles     = 500
	maxIndexDepth        = 10
	maxFetchBodyBytes    = 10 * 1024 * 1024
	maxFetchRedirects    = 5
)

type indexArgs struct {
	Cwd      string `json:"cwd"`
	Path     string `json:"path"`
	Glob     string `json:"glob"`
	MaxFiles *int   `json:"maxFiles"`
	URL      string `json:"url"`
	Content  string `json:"content"`
	Label    string `json:"label"`
}

type searchArgs struct {
	Cwd           string                `json:"cwd"`
	Queries       mcp.HostArray[string] `json:"queries"`
	SourceID      string                `json:"sourceId"`
	Ord           *int                  `json:"ord"`
	ContextChunks *int                  `json:"contextChunks"`
	ByteOffset    *int                  `json:"byteOffset"`
	SessionID     string                `json:"sessionId"`
	Scope         string                `json:"scope"`
	Limit         *int                  `json:"limit"`
	Offset        *int                  `json:"offset"`
}

func (d Deps) callIndex(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[indexArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}
	snap := d.snapshot()

	rawURL := strings.TrimSpace(args.URL)
	rawPath := strings.TrimSpace(args.Path)
	rawContent := args.Content

	expandedPath := ""
	if rawPath != "" {
		expandedPath = pathutil.ExpandHome(rawPath, d.env().Home())
	}
	needsConfirmed := expandedPath != "" && !filepath.IsAbs(expandedPath)
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, needsConfirmed)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}
	sessionID, _ := d.resolveSession(c, cr, true, "", "")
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
		textToIndex = fetched
	} else if expandedPath != "" {
		absPath := expandedPath
		if !filepath.IsAbs(absPath) {
			absPath = filepath.Join(string(cr.Logical()), absPath)
		}
		absPath = filepath.Clean(absPath)
		st, sErr := os.Stat(absPath)
		if sErr != nil {
			return mcp.Errorf("Tool error (ctx_index): File not found: %s", rawPath)
		}
		if st.IsDir() {
			return d.indexDirectory(ctx, db, cr, sessionID, anon, absPath, rawPath, resolvedLabel, args.Glob, args.MaxFiles)
		}
		if !st.Mode().IsRegular() {
			return mcp.Errorf("Tool error (ctx_index): Not a regular file or directory: %s", rawPath)
		}
		if st.Size() > maxIndexFileBytes {
			return mcp.Errorf("Tool error (ctx_index): File too large to index (%s exceeds %s limit): %s",
				formatBytes(st.Size()), formatBytes(maxIndexFileBytes), rawPath)
		}

		realAbs := absPath
		if r, rErr := filepath.EvalSymlinks(absPath); rErr == nil {
			realAbs = r
		}
		if security.IsSensitivePath(absPath) || security.IsSensitivePath(realAbs) {
			if strings.EqualFold(snap.SensitiveFileGuard, "deny") {
				return mcp.Errorf("Tool error (ctx_index): Blocked indexing sensitive file %q because sensitiveFileGuard is set to 'deny'.", filepath.Base(absPath))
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
		if ignore.LikelyBinary(rawBytes) {
			return mcp.Errorf("Tool error (ctx_index): Binary file cannot be indexed as text: %s", rawPath)
		}
		kind = "file"
		if resolvedLabel == "" {
			resolvedLabel = rawPath
		}
		metaPath = rawPath
		textToIndex = string(rawBytes)
	} else if rawContent != "" {
		kind = "text"
		if resolvedLabel == "" {
			resolvedLabel = "manual_index"
		}
		textToIndex = rawContent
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
		return iErr
	}); err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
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
	rawJSON, _ := fields.MarshalJSON()
	_ = db.Update(ctx, func(tx *store.Tx) error {
		_, rErr := tx.RecordEvent(store.Event{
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
			ReturnedBytes:    len(rawJSON),
		})
		return rErr
	})

	return newShedReply(fields)
}

func (d Deps) indexDirectory(
	ctx context.Context,
	db *store.DB,
	cr pathutil.ConfirmedRoot,
	sessionID identity.SessionID,
	anon bool,
	absDir, rawPath, label, globPattern string,
	maxFilesArg *int,
) mcp.Reply {
	cfgSnap := d.snapshot()
	dirRoot, err := pathutil.ConfirmRoot(absDir)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}
	if isUnsafeBroadDir(dirRoot.Real(), d.env().Home()) {
		return mcp.Errorf("Tool error (ctx_index): Refusing to index broad root/home directory %q", rawPath)
	}

	maxFiles := defaultIndexMaxFiles
	if maxFilesArg != nil && *maxFilesArg > 0 {
		maxFiles = minInt(*maxFilesArg, maxIndexMaxFiles)
	}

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
		if depth > maxIndexDepth {
			skipped["depth"]++
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if entry.Type()&os.ModeSymlink != 0 {
			realTarget, eErr := filepath.EvalSymlinks(p)
			if eErr != nil || !pathutil.Contains(dirRoot.Real(), pathutil.Abs(realTarget)) {
				skipped["symlink"]++
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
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
		if security.IsSensitivePath(relPosix) {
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
		if filesIndexed >= maxFiles {
			truncatedByMaxFiles = true
			return filepath.SkipAll
		}
		if totalBytes+info.Size() > maxIndexDirBytes {
			truncatedByBytes = true
			return filepath.SkipAll
		}
		data, fErr := os.ReadFile(p)
		if fErr != nil {
			return nil
		}
		if ignore.LikelyBinary(data) {
			skipped["binary"]++
			return nil
		}
		content := string(data)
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

	combined := strings.Join(docs, "\n")
	var ref store.SourceRef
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
		return iErr
	}); err != nil {
		return mcp.Errorf("Tool error (ctx_index): %v", err)
	}

	nonZeroSkipped := make(map[string]int)
	for k, v := range skipped {
		if v > 0 {
			nonZeroSkipped[k] = v
		}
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
	if redactedCount > 0 {
		fields = append(fields, stablejson.Field{Key: "redactedSecrets", Value: redactedCount})
	}
	fields = append(fields, stablejson.Field{Key: "message", Value: msg})

	evBytes := ref.BytesTotal
	if ref.Deduplicated {
		evBytes = 0
	}
	rawJSON, _ := fields.MarshalJSON()
	_ = db.Update(ctx, func(tx *store.Tx) error {
		_, rErr := tx.RecordEvent(store.Event{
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
			ReturnedBytes:    len(rawJSON),
		})
		return rErr
	})

	return newShedReply(fields)
}

func matchInstructionSourceCandidates(sourceID, convID, boundWorkspace string, rules []string, incomplete bool, allowBareConv bool) *handoff.UserInstructionSource {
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
	if srcLegacy.SourceID == sourceID || (allowBareConv && sourceID == "user-instructions:"+convID) {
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
	cr, confirmed, err := d.resolveCwd(ctx, c, args.Cwd, scope == "worktree")
	if err != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", err)
	}
	sessionID, directConvID := d.resolveSession(c, cr, false, args.SessionID, "")
	if scope == "all" || scope == "worktree" {
		sessionID = ""
	}
	hostConvID := identity.SanitizeConvID(c.Meta.ConversationID)
	if hostConvID == "" {
		hostConvID = identity.SanitizeConvID(c.Meta.SessionID)
	}
	argConvID := identity.SanitizeConvID(args.SessionID)
	identityMismatch := hostConvID != "" && argConvID != "" && hostConvID != argConvID

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", err)
	}

	snap := d.snapshot()
	memEnabled := snap.MemoryBank
	sourceID := strings.TrimSpace(args.SourceID)
	isReadHistorySource := strings.HasPrefix(sourceID, "read-history:")
	isInstructionSource := strings.HasPrefix(sourceID, "user-instructions:")
	includeDefault := !d.DisableDefaultBrainRoots && os.Getenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS") != "1"
	if memEnabled && cr.Logical() != "" && (sourceID == "" || strings.HasPrefix(sourceID, "mem:")) {
		memDir := snap.MemoryDir
		if memDir == "" {
			memDir = filepath.Join(string(cr.Logical()), ".agy-dart", "memory")
		}
		if bank, bErr := memorybank.New(memDir); bErr == nil {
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
		if isReadHistorySource && confirmed && directConvID != "" {
			if w, ok := expandReadHistoryWindow(db, directConvID, string(cr.Logical()), sourceID, *args.Ord, around, d.BrainRoots, includeDefault); ok {
				win = w
			}
		} else if isInstructionSource {
			var resolvedSrc *handoff.UserInstructionSource
			var ent *issuedInstructionEntry
			if !identityMismatch && d.issuedInstructions != nil {
				if e, ok := d.issuedInstructions.Get(sourceID, d.now()); ok {
					if e.convID == "" || e.convID == directConvID {
						ent = &e
					}
				}
			}
			boundWorkspace := string(cr.Logical())
			canUseBoundWorkspace := hostConvID == "" && !confirmed && strings.TrimSpace(args.Cwd) == "" && ent != nil && ent.convID == directConvID
			if canUseBoundWorkspace {
				boundWorkspace = ent.src.CwdKey
			}
			wsMatches := ent != nil && instructionWorkspaceMatches(ent.src.CwdKey, boundWorkspace)

			if !identityMismatch && directConvID != "" {
				var tPath pathutil.Abs
				if dir, ok := handoff.ResolveConversationBrainDir(directConvID, d.BrainRoots, includeDefault); ok {
					tPath, _ = handoff.FindConversationTranscripts(dir)
				} else if p, tErr := transcript.LocateTranscript(directConvID, d.BrainRoots...); tErr == nil {
					tPath = p
				}
				if tPath != "" {
					rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
						ConvID:              directConvID,
						TranscriptPath:      tPath,
						BrainRoots:          d.BrainRoots,
						IncludeDefaultRoots: includeDefault,
						ConstraintDetail:    true,
					})
					if len(rec.FullUserConstraints) > 0 || rec.UserConstraintsOmitted {
						if matchedSrc := matchInstructionSourceCandidates(sourceID, string(directConvID), boundWorkspace, rec.FullUserConstraints, rec.UserConstraintsIncomplete, true); matchedSrc != nil {
							resolvedSrc = matchedSrc
						}
					}
				} else if wsMatches {
					sCopy := ent.src
					resolvedSrc = &sCopy
				}
			} else if wsMatches {
				sCopy := ent.src
				resolvedSrc = &sCopy
			}
			if resolvedSrc != nil {
				if w, ok := handoff.InstructionWindow(*resolvedSrc, *args.Ord, around); ok {
					win = &w
				}
			}
		} else {
			var wErr error
			win, wErr = db.ChunkWindow(store.ChunkWindowQuery{
				SourceID:      sourceID,
				Ord:           *args.Ord,
				Around:        around,
				SessionID:     sessionID,
				Worktree:      string(cr.Logical()),
				Scope:         scope,
				IncludeMemory: &memEnabled,
			})
			if wErr != nil {
				return mcp.Errorf("Tool error (ctx_search): %v", wErr)
			}
		}
		if win == nil || win.ChunkCount == 0 {
			return newShedReply(stablejson.Ordered{
				{Key: "mode", Value: "chunk_window"},
				{Key: "sourceId", Value: sourceID},
				{Key: "ord", Value: *args.Ord},
				{Key: "found", Value: false},
				{Key: "chunkCount", Value: 0},
				{Key: "returned", Value: 0},
				{Key: "chunks", Value: []store.Chunk{}},
			})
		}

		return buildChunkWindowReply(win, *args.Ord, args.ByteOffset)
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

	res, sErr := db.Search(store.SearchQuery{
		Queries:       queries,
		SourceID:      sourceID,
		SessionID:     sessionID,
		Worktree:      string(cr.Logical()),
		Scope:         scope,
		Limit:         limit,
		Offset:        offset,
		IncludeMemory: &memEnabled,
	})
	if sErr != nil {
		return mcp.Errorf("Tool error (ctx_search): %v", sErr)
	}

	if scope == "session" && confirmed && directConvID != "" && (sourceID == "" || isReadHistorySource || isInstructionSource) {
		var tPath pathutil.Abs
		if dir, ok := handoff.ResolveConversationBrainDir(directConvID, d.BrainRoots, includeDefault); ok {
			tPath, _ = handoff.FindConversationTranscripts(dir)
		} else if p, tErr := transcript.LocateTranscript(directConvID, d.BrainRoots...); tErr == nil {
			tPath = p
		}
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
		if (sourceID == "" || isInstructionSource) && tPath != "" {
			var matched []store.Hit
			if !identityMismatch {
				rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
					ConvID:              directConvID,
					TranscriptPath:      tPath,
					BrainRoots:          d.BrainRoots,
					IncludeDefaultRoots: includeDefault,
					ConstraintDetail:    true,
				})
				if len(rec.FullUserConstraints) > 0 || rec.UserConstraintsOmitted {
					incomplete := rec.UserConstraintsIncomplete
					if !isInstructionSource {
						src := handoff.BuildInstructionSource(string(directConvID), rhWorkspaceKey(string(cr.Logical())), rec.FullUserConstraints, incomplete)
						matched = handoff.MatchInstructionSource(src, queries, len(src.Chunks))
					} else if matchedSrc := matchInstructionSourceCandidates(sourceID, string(directConvID), string(cr.Logical()), rec.FullUserConstraints, incomplete, false); matchedSrc != nil {
						matched = handoff.MatchInstructionSource(*matchedSrc, queries, len(matchedSrc.Chunks))
					}
				}
			}
			baseTotal := res.TotalMatches
			for idx, mh := range matched {
				if baseTotal+idx >= offset && len(res.Hits) < limit {
					res.Hits = append(res.Hits, mh)
				}
				res.TotalMatches++
			}
		}
	}

	echoed := make([]string, 0, minInt(len(queries), 20))
	for i := 0; i < len(queries) && i < 20; i++ {
		q := queries[i]
		if len(q) > 200 {
			q = utf8cap.Truncate(q, 196) + "..."
		}
		echoed = append(echoed, q)
	}

	hits := make([]store.Hit, len(res.Hits))
	for i, h := range res.Hits {
		if len(h.Title) > 240 {
			h.Title = utf8cap.Truncate(h.Title, 236) + "..."
		}
		hits[i] = h
	}

	fields := stablejson.Ordered{
		{Key: "queries", Value: echoed},
		{Key: "totalMatches", Value: res.TotalMatches},
		{Key: "returned", Value: len(hits)},
		{Key: "offset", Value: res.Offset},
		{Key: "hits", Value: hits},
	}
	if res.HasTruncatedSnippet {
		fields = append(fields, stablejson.Field{Key: "expandHint", Value: "Use ctx_search(sourceId, ord, contextChunks) to expand truncated snippets."})
	}
	return newShedReply(fields)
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
