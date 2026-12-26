package fasttools

import (
	"context"
	"encoding/json"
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
	Type          string `json:"type"`
	Pattern       string `json:"pattern"`
	Path          string `json:"path"`
	Glob          string `json:"glob"`
	CaseSensitive bool   `json:"caseSensitive"`
	FileType      string `json:"fileType"`
	Multiline     bool   `json:"multiline"`
	Enclosing     bool   `json:"enclosing"`
	OutputMode    string `json:"outputMode"`
	SortBy        string `json:"sortBy"`
	ContextLines  *int   `json:"contextLines"`
	MaxResults    *int   `json:"maxResults"`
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
	maxChars := clampIntPtr(args.MaxChars, 8500, 500, defaultInlineCap)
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
		if t == "git" || t == "fuzzy" || t == "related" || strings.EqualFold(strings.TrimSpace(q.SortBy), "mtime") {
			bypassCache = true
		}
		if len(summaryParts) < 3 {
			pat := q.Pattern
			if len(pat) > 32 {
				pat = pat[:32]
			}
			summaryParts = append(summaryParts, t+":"+pat)
		}
	}
	typesList := make([]string, 0, len(typeSet))
	for t := range typeSet {
		typesList = append(typesList, t)
	}
	sort.Strings(typesList)
	queryTypesKey := strings.Join(typesList, ",")
	queryPathSummary := utf8cap.Truncate(strings.Join(summaryParts, ", "), 120)

	var ws *index.Workspace
	var poolRev uint64
	if d.Pool != nil {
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
	var preStatsOK bool
	if ttl > 0 && d.Cache != nil {
		canon, _ := stablejson.Marshal(args.Queries)
		cacheKey = fmt.Sprintf("%s|%d|deny=%t|%s", pathutil.Key(root.Real()), maxChars, denySensitive, string(canon))
		if ws != nil {
			cacheKey = fmt.Sprintf("%s|ws=%d|gen=%d", cacheKey, ws.ID(), ws.Generation())
		} else if d.Pool != nil {
			cacheKey = fmt.Sprintf("%s|cold=%d", cacheKey, poolRev)
		}
		if cachedText, cachedRaw, ok := d.Cache.Get(cacheKey, ttl); ok {
			d.recordEvent(store.Event{
				SessionID:     sessID,
				Worktree:      string(root.Real()),
				Kind:          "fast_search",
				Tool:          "batch_search",
				Key:           queryTypesKey,
				Path:          queryPathSummary,
				OK:            true,
				Bytes:         cachedRaw,
				SandboxBytes:  cachedRaw,
				ReturnedBytes: len(cachedText),
			})
			return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
				limit := int(b)
				if maxChars > 0 && (limit <= 0 || maxChars < limit) {
					limit = maxChars
				}
				if limit > 0 && utf8cap.EscapedLen(cachedText) > limit {
					if idx := strings.LastIndex(cachedText, "\n... [full output archived: ctx_search(sourceId: "); idx >= 0 {
						body := cachedText[:idx]
						footer := cachedText[idx:]
						return mcp.Payload{Text: appendArchiveFooterWithinBudget(body, footer, limit)}
					}
				}
				return mcp.Payload{Text: fitSectionsWaterFill([]string{cachedText}, maxChars, b, "\n\n")}
			})
		}
		cacheEpoch = d.Cache.Epoch()
		if ws == nil {
			preStats, preStatsOK = collectTrackedStats(string(root.Real()), 512)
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
			requestedMax := dq.MaxResults
			execQuery := dq
			if isSymbol {
				symName := strings.TrimSpace(dq.Pattern)
				if symName == "" {
					errorCount.Add(1)
					sections[idx] = header + "\nERROR: symbol 'pattern' must be a non-empty identifier"
					return
				}
				execQuery.Kind = search.KindRegex
				execQuery.Pattern = search.BuildSymbolRegexPattern(symName)
				execQuery.Multiline = false
				execQuery.ContextLines = 0
				if !summaryMode && execQuery.MaxResults < symbolScanCap {
					execQuery.MaxResults = symbolScanCap
				}
			} else if arg.Enclosing && !summaryMode && (dq.Kind == search.KindText || dq.Kind == search.KindRegex) {
				execQuery.ContextLines = 0
			}

			res, rErr := search.Run(searchCtx, ws, root.Real(), execQuery)
			if rErr != nil {
				errorCount.Add(1)
				sections[idx] = header + "\n" + formatQueryErrorLine(rErr)
				return
			}

			if summaryMode {
				sections[idx] = header + "\n" + formatSearchResult(dq, res)
				return
			}

			if arg.Enclosing && (isSymbol || dq.Kind == search.KindText || dq.Kind == search.KindRegex) {
				var symMode *struct {
					symbol        string
					caseSensitive bool
					maxResults    int
				}
				if isSymbol {
					symMode = &struct {
						symbol        string
						caseSensitive bool
						maxResults    int
					}{
						symbol:        strings.TrimSpace(dq.Pattern),
						caseSensitive: dq.CaseSensitive,
						maxResults:    requestedMax,
					}
				}
				sec := buildEnclosingSection(header, root, ws, res, symMode)
				sections[idx] = sec.text
				customFits[idx] = sec.customFit
				return
			}

			if isSymbol {
				sec := buildSymbolSection(header, res, strings.TrimSpace(dq.Pattern), dq.CaseSensitive, requestedMax)
				sections[idx] = sec.text
				customFits[idx] = sec.customFit
				return
			}

			sections[idx] = header + "\n" + formatSearchResult(dq, res)
		}(i, rawQ)
	}
	wg.Wait()

	fullJoined := strings.Join(sections, "\n\n")
	rawBytes := len(fullJoined)
	fullEscaped := utf8cap.EscapedLen(fullJoined)

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		effLimit := int(b)
		if maxChars > 0 && (effLimit <= 0 || maxChars < effLimit) {
			effLimit = maxChars
		}
		text := fitSectionsWaterFillCustom(sections, customFits, maxChars, b, "\n\n")
		cacheText := text
		if effLimit > 0 && (fullEscaped > effLimit || utf8cap.EscapedLen(text) < fullEscaped) {
			if footer, ok := archiveOverflowToStore(ctx, d, root, sessID, "batch_search", fullJoined); ok && effLimit > utf8cap.EscapedLen(footer)+120 {
				footerCost := utf8cap.EscapedLen(footer)
				packed := fitSectionsWaterFillCustom(sections, customFits, effLimit-footerCost, utf8cap.Budget(effLimit-footerCost), "\n\n")
				text = appendArchiveFooterWithinBudget(packed, footer, effLimit)
				cacheText = text
			}
		}
		errs := int(errorCount.Load())
		allFailed := errs >= len(args.Queries)
		if cacheKey != "" && errs == 0 && d.Cache != nil {
			if ws != nil {
				d.Cache.PutIfEpoch(cacheEpoch, cacheKey, cacheText, rawBytes, nil)
			} else if preStatsOK && len(preStats) > 0 && (d.Pool == nil || d.Pool.Revision(root.Real()) == poolRev) && trackedStatsUnchanged(preStats) {
				d.Cache.PutIfEpoch(cacheEpoch, cacheKey, cacheText, rawBytes, preStats)
			}
		}
		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_search",
			Tool:          "batch_search",
			Key:           queryTypesKey,
			Path:          queryPathSummary,
			OK:            errs == 0,
			Bytes:         rawBytes,
			SandboxBytes:  rawBytes,
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text, IsError: allFailed}
	})
}

func collectTrackedStats(root string, limit int) ([]trackedFileStat, bool) {
	if limit <= 0 {
		return nil, false
	}
	pruned := ignore.Pruned(ignore.ProfileWalk)
	tracked := make([]trackedFileStat, 0, 32)
	failed := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			failed = true
			return filepath.SkipAll
		}
		if p != root && d.IsDir() {
			if _, skip := pruned[d.Name()]; skip {
				return filepath.SkipDir
			}
		}
		st, sErr := os.Stat(p)
		if sErr != nil {
			failed = true
			return filepath.SkipAll
		}
		tracked = append(tracked, trackedFileStat{
			absPath: p,
			mtimeNs: st.ModTime().UnixNano(),
			size:    st.Size(),
		})
		if len(tracked) > limit {
			failed = true
			return filepath.SkipAll
		}
		return nil
	})
	if failed {
		return nil, false
	}
	return tracked, true
}

func trackedStatsUnchanged(tracked []trackedFileStat) bool {
	for _, tf := range tracked {
		st, err := os.Stat(tf.absPath)
		if err != nil || st.ModTime().UnixNano() != tf.mtimeNs || st.Size() != tf.size {
			return false
		}
	}
	return true
}

func fitSectionsWaterFillCustom(sections []string, customFits []func(int) string, maxChars int, budget utf8cap.Budget, sep string) string {
	if len(sections) == 0 {
		return ""
	}
	totalLimit := int(budget)
	if maxChars > 0 && (totalLimit <= 0 || maxChars < totalLimit) {
		totalLimit = maxChars
	}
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
