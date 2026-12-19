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

	"agy-dart/internal/ignore"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/search"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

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
	ctxLines := clampIntPtr(q.ContextLines, 0, 0, 5)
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
		Description: "Batch file/read-only git search (cwd; maxChars<=8800)",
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

	root, _, err := d.Workspace.Root(ctx, args.Cwd, c.Session)
	if err != nil {
		return mcp.Errorf("Error: %v", err)
	}
	maxChars := clampIntPtr(args.MaxChars, 8500, 500, defaultInlineCap)
	denySensitive := d.denySensitive()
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
		if t == "git" || t == "fuzzy" || strings.EqualFold(strings.TrimSpace(q.SortBy), "mtime") {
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
			d.Pool.EnsureAsync(root.Real())
		} else {
			_ = ws.Sync()
		}
	}

	ttl := d.searchCacheTTL()
	if bypassCache {
		ttl = 0
	}
	var cacheKey string
	var cacheEpoch uint64
	var preStats []trackedFileStat
	var preStatsOK bool
	if ttl > 0 && d.Cache != nil {
		canon, _ := stablejson.Marshal(args.Queries)
		cacheKey = fmt.Sprintf("%s|%d|%s", pathutil.Key(root.Real()), maxChars, string(canon))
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
				ReturnedBytes: len(cachedText),
			})
			return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
				return mcp.Payload{Text: fitSectionsWaterFill([]string{cachedText}, maxChars, b, "\n\n")}
			})
		}
		cacheEpoch = d.Cache.Epoch()
		if ws == nil {
			preStats, preStatsOK = collectTrackedStats(string(root.Real()), 512)
		}
	}

	sections := make([]string, len(args.Queries))
	var hasQueryError atomic.Bool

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
				hasQueryError.Store(true)
				sections[idx] = header + "\nERROR: " + qErr.Error()
				return
			}

			res, rErr := search.Run(ctx, ws, root.Real(), dq)
			if rErr != nil {
				hasQueryError.Store(true)
				sections[idx] = header + "\nERROR: " + rErr.Error()
				return
			}

			sections[idx] = header + "\n" + formatSearchResult(dq, res)
		}(i, rawQ)
	}
	wg.Wait()

	rawBytes := len(strings.Join(sections, "\n\n"))

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		text := fitSectionsWaterFill(sections, maxChars, b, "\n\n")
		if cacheKey != "" && !hasQueryError.Load() && d.Cache != nil {
			if ws != nil {
				d.Cache.PutIfEpoch(cacheEpoch, cacheKey, text, rawBytes, nil)
			} else if preStatsOK && len(preStats) > 0 && (d.Pool == nil || d.Pool.Revision(root.Real()) == poolRev) && trackedStatsUnchanged(preStats) {
				d.Cache.PutIfEpoch(cacheEpoch, cacheKey, text, rawBytes, preStats)
			}
		}
		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_search",
			Tool:          "batch_search",
			Key:           queryTypesKey,
			Path:          queryPathSummary,
			OK:            true,
			Bytes:         rawBytes,
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text}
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

func formatSearchResult(q search.Query, res search.Result) string {
	if q.Kind == search.KindGit {
		if strings.TrimSpace(res.GitOutput) == "" {
			return "(no output)"
		}
		return strings.TrimRight(res.GitOutput, "\r\n")
	}
	if len(res.Files) == 0 {
		return "(no matches)"
	}

	var b strings.Builder
	switch q.Output {
	case search.OutputFilesWithMatches:
		for i, fm := range res.Files {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(fm.File)
		}
		if res.Truncated {
			fmt.Fprintf(&b, "\n... [truncated; showing %d files]", len(res.Files))
		}
		return b.String()

	case search.OutputCount:
		unit := "matching lines"
		if q.Multiline {
			unit = "matches"
		}
		for i, fm := range res.Files {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%s: %d %s", fm.File, fm.Count, unit)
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
			b.WriteString(fm.File)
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
