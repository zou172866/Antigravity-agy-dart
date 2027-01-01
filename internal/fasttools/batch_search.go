package fasttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-dart/internal/ignore"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/search"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const defaultBatchSearchTimeout = 60 * time.Second

type batchSearchArgs struct {
	Cwd      string                        `json:"cwd"`
	Queries  mcp.HostArray[searchQueryArg] `json:"queries"`
	MaxChars *int                          `json:"maxChars"`
}

type searchQueryArg struct {
	Type          string  `json:"type"`
	Pattern       string  `json:"pattern"`
	Path          string  `json:"path"`
	Cursor        *string `json:"cursor,omitempty"`
	Glob          string  `json:"glob"`
	CaseSensitive bool    `json:"caseSensitive"`
	FileType      string  `json:"fileType"`
	Multiline     bool    `json:"multiline"`
	Enclosing     bool    `json:"enclosing"`
	OutputMode    string  `json:"outputMode"`
	SortBy        string  `json:"sortBy"`
	ContextLines  *int    `json:"contextLines"`
	MaxResults    *int    `json:"maxResults"`
}

func (q searchQueryArg) toDomain(denySensitive bool) (search.Query, error) {
	if strings.TrimSpace(q.Pattern) == "" {
		return search.Query{}, fmt.Errorf("Query 'pattern' must be a non-empty string")
	}
	kind, err := search.ParseKind(q.Type)
	if err != nil {
		return search.Query{}, err
	}
	var outMode search.OutputMode
	switch strings.ToLower(strings.TrimSpace(q.OutputMode)) {
	case "", "content":
		outMode = search.OutputContent
	case "files_with_matches":
		outMode = search.OutputFilesWithMatches
	case "count":
		outMode = search.OutputCount
	default:
		return search.Query{}, fmt.Errorf("invalid outputMode %q", q.OutputMode)
	}
	var sortBy search.SortBy
	switch strings.ToLower(strings.TrimSpace(q.SortBy)) {
	case "", "path":
		sortBy = search.SortPath
	case "mtime":
		sortBy = search.SortMtime
	default:
		return search.Query{}, fmt.Errorf("invalid sortBy %q", q.SortBy)
	}
	ctxLines := clampIntPtr(q.ContextLines, 0, 0, 20)
	maxRes := clampIntPtr(q.MaxResults, 40, 1, 200)
	return search.Query{
		Kind:          kind,
		Pattern:       q.Pattern,
		SubPath:       q.Path,
		Glob:          strings.ReplaceAll(q.Glob, "\\", "/"),
		FileType:      q.FileType,
		CaseSensitive: q.CaseSensitive,
		Multiline:     q.Multiline,
		Output:        outMode,
		Sort:          sortBy,
		ContextLines:  ctxLines,
		MaxResults:    maxRes,
		DenySensitive: denySensitive,
	}, nil
}

func newBatchSearchTool(d Deps) mcp.Tool {
	return mcp.Tool{
		Name:        "batch_search",
		Description: "Batch text/regex/symbol/related/glob/git search (cwd; <=8800)",
		Schema:      batchSearchSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runBatchSearch(ctx, d, c)
		},
	}
}

func runBatchSearch(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	var args batchSearchArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return mcp.Errorf("Error: invalid batch_search arguments (%v).", err)
	}
	if len(args.Queries) == 0 {
		return mcp.Errorf("Error: 'queries' must be a non-empty array of search queries.")
	}
	if len(args.Queries) > 20 {
		return mcp.Errorf("Error: 'queries' supports at most 20 queries per call.")
	}

	root, confirmed, err := d.resolveWorkspace(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Error: %v", err)
	}
	cfg := d.currentConfig()
	if confirmed {
		cfg = d.currentConfigFor(string(root.Logical()))
	}
	maxChars := sectionLimit(clampIntPtr(args.MaxChars, 8500, 500, defaultInlineCap), c.TextBudget)
	denySensitive := denySensitiveFor(cfg)
	sessID := d.sessionID(c, root)

	bypassCache := false
	typeSet := make(map[string]struct{})
	var summaryParts []string
	for _, q := range args.Queries {
		t := strings.ToLower(strings.TrimSpace(q.Type))
		if t == "" {
			t = "text"
		}
		typeSet[t] = struct{}{}
		// Dist and large named files aren't tracked by the normal index.
		// A cursor must always be checked against the current file revision.
		if t == "git" || t == "fuzzy" || t == "related" || strings.EqualFold(strings.TrimSpace(q.SortBy), "mtime") ||
			q.Cursor != nil {
			bypassCache = true
		}
		if !bypassCache && (q.Path != "" || q.Glob != "" || t == "glob") {
			dq, _ := q.toDomain(denySensitive)
			bypassCache = dq.ExplicitDist(string(root.Logical())) != ""
			if !bypassCache && q.Path != "" && (t == "text" || t == "regex") {
				if sp, err := root.ResolveSafe(strings.TrimSpace(q.Path)); err == nil {
					info, statErr := os.Stat(string(sp.Real()))
					bypassCache = statErr != nil || !info.IsDir()
				}
			}
		}
		if len(summaryParts) < 3 {
			summaryParts = append(summaryParts, t+":"+utf8cap.Truncate(q.Pattern, 32))
		}
	}
	typesList := make([]string, 0, len(typeSet))
	for t := range typeSet {
		typesList = append(typesList, t)
	}
	sort.Strings(typesList)
	event := store.Event{
		SessionID: sessID,
		Worktree:  string(root.Real()),
		Kind:      "fast_search",
		Tool:      "batch_search",
		Key:       strings.Join(typesList, ","),
		Path:      utf8cap.Truncate(strings.Join(summaryParts, ", "), 120),
	}

	var ws *index.Workspace
	var poolRev uint64
	gitOnly := len(typesList) == 1 && typesList[0] == "git"
	if d.Pool != nil && !gitOnly {
		ws = d.Pool.Get(root.Real())
		if ws == nil {
			poolRev = d.Pool.Revision(root.Real())
			ws = d.Pool.WaitBrief(root.Real(), 350*time.Millisecond)
		} else {
			_ = ws.Sync()
		}
	}

	ttl := searchCacheTTLFor(cfg)
	if bypassCache {
		ttl = 0
	}
	var cacheKey string
	var cacheEpoch uint64
	var preStats []trackedFileStat
	if ttl > 0 && d.Cache != nil {
		canon, _ := stablejson.Marshal(args.Queries)
		// Cache the fitted text by its effective limit and the archive owner.
		cacheKey = fmt.Sprintf("%s|%s|%d|deny=%t|%s", pathutil.Key(root.Real()), sessID, maxChars, denySensitive, canon)
		if ws != nil {
			cacheKey = fmt.Sprintf("%s|ws=%d|gen=%d", cacheKey, ws.ID(), ws.Generation())
		} else if d.Pool != nil {
			cacheKey = fmt.Sprintf("%s|cold=%d", cacheKey, poolRev)
		}
		if cachedText, cachedRaw, ok := d.Cache.Get(cacheKey, ttl); ok {
			event.OK = true
			event.Bytes, event.SandboxBytes = cachedRaw, cachedRaw
			return d.eventReply(c, event, func(b utf8cap.Budget) mcp.Payload {
				// A direct caller may provide a smaller budget at Fit time.
				if b <= 0 || int(b) >= maxChars {
					return mcp.Payload{Text: cachedText}
				}
				if idx := strings.LastIndex(cachedText, "\n... [full output archived: ctx_search(sourceId: "); idx >= 0 {
					return mcp.Payload{Text: appendArchiveFooterWithinBudget(cachedText[:idx], cachedText[idx:], int(b))}
				}
				return mcp.Payload{Text: fitSectionsWaterFillCustom([]string{cachedText}, nil, maxChars, b, "\n\n")}
			})
		}
		cacheEpoch = d.Cache.Epoch()
		if ws == nil {
			preStats = collectTrackedStats(string(root.Real()))
		}
	}

	searchCtx, cancel := context.WithTimeout(ctx, defaultBatchSearchTimeout)
	defer cancel()

	sections := make([]string, len(args.Queries))
	customFits := make([]func(int) string, len(args.Queries))
	var errorCount atomic.Int64

	var wg sync.WaitGroup
	for i, rawQ := range args.Queries {
		wg.Add(1)
		go func(idx int, arg searchQueryArg) {
			defer wg.Done()
			qType := strings.TrimSpace(arg.Type)
			if qType == "" {
				qType = "text"
			}
			header := fmt.Sprintf("## Query %d [%s] %s", idx+1, qType, arg.Pattern)
			if arg.Path != "" {
				header += fmt.Sprintf(" (in %s)", arg.Path)
			}

			dq, qErr := arg.toDomain(denySensitive)
			if qErr == nil && arg.Cursor != nil && (*arg.Cursor == "" || arg.Enclosing) {
				qErr = search.ErrStaleCursor
			}
			if qErr == nil && !arg.Enclosing {
				cursor := ""
				if arg.Cursor != nil {
					cursor = *arg.Cursor
				}
				var page *search.FilePage
				page, qErr = search.PageFile(searchCtx, root, dq, cursor)
				if qErr == nil && page != nil {
					sec := renderFilePage(header, page)
					sections[idx], customFits[idx] = sec.text, sec.customFit
					return
				}
			}
			if qErr != nil {
				errorCount.Add(1)
				sections[idx] = header + "\n" + formatQueryErrorLine(qErr)
				return
			}

			if dq.Kind == search.KindRelated {
				sec, rErr := runRelatedQuery(searchCtx, header, dq.Pattern, root, ws, denySensitive)
				if rErr != nil {
					errorCount.Add(1)
					sections[idx] = header + "\n" + formatQueryErrorLine(rErr)
					return
				}
				sections[idx] = sec.text
				customFits[idx] = sec.customFit
				return
			}

			summaryMode := dq.Output == search.OutputCount || dq.Output == search.OutputFilesWithMatches
			isSymbol := dq.Kind == search.KindSymbol
			enclosing := arg.Enclosing && (isSymbol || dq.Kind == search.KindText || dq.Kind == search.KindRegex)
			execQuery := dq
			if isSymbol || enclosing {
				// Symbol and enclosing renderers rank every returned line as a hit.
				execQuery.ContextLines = 0
			}
			if isSymbol && !summaryMode {
				execQuery.MaxResults = symbolScanCap
			}

			res, rErr := search.Run(searchCtx, ws, root.Real(), execQuery)
			if rErr != nil {
				errorCount.Add(1)
				sections[idx] = header + "\n" + formatQueryErrorLine(rErr)
				return
			}

			if summaryMode || len(res.Files) == 0 || (!isSymbol && !enclosing) {
				sections[idx] = header + "\n" + formatSearchResult(dq, res)
				return
			}
			var sec renderedSmartSection
			if enclosing {
				sec = buildEnclosingSection(header, root, ws, res, dq)
			} else {
				sec = buildSymbolSection(header, res, strings.TrimSpace(dq.Pattern), dq.CaseSensitive, dq.MaxResults)
			}
			sections[idx], customFits[idx] = sec.text, sec.customFit
		}(i, rawQ)
	}
	wg.Wait()

	fullJoined := strings.Join(sections, "\n\n")
	rawBytes := len(fullJoined)
	errs := int(errorCount.Load())
	event.OK = errs == 0
	event.Bytes, event.SandboxBytes = rawBytes, rawBytes

	return d.eventReply(c, event, func(b utf8cap.Budget) mcp.Payload {
		effLimit := sectionLimit(maxChars, b)
		text := fullJoined
		if !fitsToolBudget(fullJoined, effLimit, effLimit) {
			footer, _ := archiveOverflowToStoreWithMode(ctx, d, root, sessID, "batch_search", fullJoined, false)
			bodyLimit := effLimit - utf8cap.EscapedLen(footer)
			if bodyLimit <= 120 {
				footer, bodyLimit = "", effLimit
			}
			text = fitSectionsWaterFillCustom(sections, customFits, bodyLimit, b, "\n\n") + footer
		}
		if cacheKey != "" && errs == 0 && effLimit == maxChars {
			if ws != nil || (len(preStats) > 0 &&
				(d.Pool == nil || d.Pool.Revision(root.Real()) == poolRev) &&
				trackedStatsUnchanged(preStats)) {
				d.Cache.PutIfEpoch(cacheEpoch, cacheKey, text, rawBytes, preStats)
			}
		}
		return mcp.Payload{Text: text, IsError: errs >= len(args.Queries)}
	})
}

func renderFilePage(header string, page *search.FilePage) renderedSmartSection {
	if len(page.Lines) == 0 {
		return renderedSmartSection{text: header + "\n(no matches)"}
	}
	prefix := header + "\n" + formatSmartFileHeader(page.File, page.Encoding)
	var body strings.Builder
	body.WriteString(prefix)
	var ends, costs []int
	cost := utf8cap.EscapedLen(prefix)
	rowPrefix := func(line search.LineMatch) string {
		sep := "-"
		if line.IsMatch {
			sep = ":"
		}
		return fmt.Sprintf("\n  %d%s ", line.LineNumber, sep)
	}
	for _, line := range page.Lines {
		row := rowPrefix(line) + line.Text
		body.WriteString(row)
		cost += utf8cap.EscapedLen(row)
		ends = append(ends, body.Len())
		costs = append(costs, cost)
	}
	const resume = "\n[Resume] cursor="
	footer := func(n int) string {
		if cursor := page.CursorAfter(n); cursor != "" {
			return resume + cursor
		}
		return ""
	}
	text := body.String()
	return renderedSmartSection{text: text + footer(len(page.Lines)), customFit: func(budget int) string {
		// The unfitted page did not fit. Reserve the continuation before
		// choosing the last complete row to send to the caller.
		limit := budget - utf8cap.EscapedLen(resume) - len(page.CursorWithinFirst(0))
		n := sort.SearchInts(costs, limit+1)
		if n > 0 {
			return text[:ends[n-1]] + footer(n)
		}
		if limit < 48 {
			return utf8cap.TruncateEscaped("Retry query separately with larger maxChars", utf8cap.Budget(budget))
		}
		first := page.Lines[0]
		head := utf8cap.TruncateEscaped(prefix, utf8cap.Budget(limit/2)) + rowPrefix(first)
		part := utf8cap.TruncateEscaped(first.Text, utf8cap.Budget(limit-utf8cap.EscapedLen(head)))
		if part == first.Text {
			return head + part + footer(1)
		}
		return head + part + resume + page.CursorWithinFirst(len(part))
	}}
}

// A complete snapshot includes the root. A nil result disables cold caching.
func collectTrackedStats(root string) []trackedFileStat {
	const limit = 512
	pruned := ignore.Pruned(ignore.ProfileWalk)
	tracked := make([]trackedFileStat, 0, 32)
	gitDir := filepath.Join(root, ".git")
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var skip error
		if p == gitDir && !d.Type().IsRegular() {
			// Match the ignore reader without traversing .git. Worktrees use a regular file.
			p = filepath.Join(p, "info", "exclude")
			if d.IsDir() {
				skip = filepath.SkipDir
			}
		} else if p != root && d.IsDir() {
			if _, prunedDir := pruned[d.Name()]; prunedDir {
				return filepath.SkipDir
			}
		}
		stamp, err := readTrackedStamp(p)
		if err != nil {
			return err
		}
		tracked = append(tracked, trackedFileStat{absPath: p, stamp: stamp})
		if len(tracked) > limit {
			return filepath.SkipAll
		}
		return skip
	})
	if walkErr != nil || len(tracked) > limit {
		return nil
	}
	return tracked
}

// A missing optional exclude file must invalidate the cache when created.
func readTrackedStamp(p string) (index.FileStamp, error) {
	stamp, err := index.ReadStamp(p)
	if errors.Is(err, fs.ErrNotExist) {
		return index.FileStamp{Size: -1}, nil
	}
	return stamp, err
}

func trackedStatsUnchanged(tracked []trackedFileStat) bool {
	for _, tf := range tracked {
		stamp, err := readTrackedStamp(tf.absPath)
		if err != nil || stamp != tf.stamp {
			return false
		}
	}
	return true
}

func sectionLimit(maxChars int, b utf8cap.Budget) int {
	if maxChars > 0 && (b <= 0 || maxChars < int(b)) {
		return maxChars
	}
	return int(b)
}

func fitSectionsWaterFillCustom(sections []string, customFits []func(int) string, maxChars int, budget utf8cap.Budget, sep string) string {
	if len(sections) == 0 {
		return ""
	}
	totalLimit := sectionLimit(maxChars, budget)
	if totalLimit <= 0 {
		return ""
	}
	sepCost := utf8cap.EscapedLen(sep) * (len(sections) - 1)
	avail := totalLimit - sepCost
	if avail <= 0 {
		return utf8cap.TruncateEscaped(strings.Join(sections, sep), utf8cap.Budget(totalLimit))
	}
	wants := make([]int, len(sections))
	totalWant := 0
	for i, s := range sections {
		w := utf8cap.EscapedLen(s)
		wants[i] = w
		totalWant += w
	}
	if totalWant <= avail {
		return strings.Join(sections, sep)
	}
	allocs := utf8cap.WaterFill(wants, avail)
	out := make([]string, len(sections))
	const truncMarker = "\n... (truncated)"
	markerCost := utf8cap.EscapedLen(truncMarker)
	for i, s := range sections {
		if wants[i] <= allocs[i] {
			out[i] = s
			continue
		}
		b := allocs[i]
		if i < len(customFits) && customFits[i] != nil {
			cand := customFits[i](b)
			if utf8cap.EscapedLen(cand) <= b {
				out[i] = cand
				continue
			}
		}
		if b > markerCost+20 {
			out[i] = utf8cap.TruncateEscaped(s, utf8cap.Budget(b-markerCost)) + truncMarker
		} else {
			out[i] = utf8cap.TruncateEscaped(s, utf8cap.Budget(b))
		}
	}
	return strings.Join(out, sep)
}

func formatSearchResult(q search.Query, res search.Result) string {
	if q.Kind == search.KindGit {
		if strings.TrimSpace(res.GitOutput) == "" {
			return "(no output)"
		}
		return strings.TrimRight(res.GitOutput, "\r\n")
	}
	if len(res.Files) == 0 {
		if res.Truncated {
			return "(no matches before scan budget reached — narrow 'path' or 'glob')"
		}
		return "(no matches)"
	}

	var b strings.Builder
	switch q.Output {
	case search.OutputFilesWithMatches:
		for i, fm := range res.Files {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(formatSmartFileHeader(fm.File, fm.Encoding))
		}
		if res.Truncated {
			fmt.Fprintf(&b, "\n... [truncated; showing %d files]", len(res.Files))
		}
		return b.String()

	case search.OutputCount:
		unit := "matching lines"
		if q.Multiline && q.Kind != search.KindSymbol {
			unit = "matches"
		}
		for i, fm := range res.Files {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%s: %d %s", formatSmartFileHeader(fm.File, fm.Encoding), fm.Count, unit)
		}
		if res.Truncated {
			fmt.Fprintf(&b, "\n... [truncated; showing %d files]", len(res.Files))
		}
		return b.String()

	default:
		for i, fm := range res.Files {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(formatSmartFileHeader(fm.File, fm.Encoding))
			for _, lm := range fm.Lines {
				sep := ":"
				if !lm.IsMatch {
					sep = "-"
				}
				fmt.Fprintf(&b, "\n  %d%s %s", lm.LineNumber, sep, lm.Text)
			}
		}
		if res.Truncated {
			fmt.Fprintf(&b, "\n... [truncated; %d matches shown]", res.TotalMatches)
		}
		return b.String()
	}
}

func formatQueryErrorLine(err error) string {
	msg := err.Error()
	if strings.HasPrefix(msg, "ERROR: ") {
		return msg
	}
	return "ERROR: " + msg
}
