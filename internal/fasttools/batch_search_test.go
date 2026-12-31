package fasttools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/search"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func TestBatchSearchFileContinuation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	var data strings.Builder
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&data, "hit-%02d %s\r\n", i, strings.Repeat("界", 48))
		data.WriteString(strings.Repeat("filler\n", 30000))
	}
	if err := os.WriteFile(file, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	page := func(pattern, cursor string, max int) mcp.Payload {
		t.Helper()
		query := map[string]any{"type": "regex", "pattern": pattern, "path": "sample.txt", "maxResults": max}
		if cursor != "" {
			query["cursor"] = cursor
		}
		args, _ := json.Marshal(map[string]any{"cwd": dir, "queries": []any{query}, "maxChars": 600})
		// No index or in-memory cache shared between requests.
		d := Deps{Workspace: workspace.NewResolver(nil, nil)}
		return runBatchSearch(context.Background(), d, mcp.Call{Args: args}).Fit(600)
	}
	re := regexp.MustCompile(`cursor=([\w-]+)`)
	hit := regexp.MustCompile(`hit-\d\d`)
	var cursor, first string
	want := 1
	for n := 0; n < 14; n++ {
		limit := 10
		if n == 0 {
			limit = 1
		}
		p := page("^hit-", cursor, limit)
		got := hit.FindAllString(p.Text, -1)
		if p.IsError || len(got) == 0 || len(got) > limit || utf8cap.EscapedLen(p.Text) > 600 {
			t.Fatal(p.Text)
		}
		for _, s := range got {
			if s != fmt.Sprintf("hit-%02d", want) {
				t.Fatalf("expected %d: %s", want, p.Text)
			}
			want++
		}
		m := re.FindStringSubmatch(p.Text)
		if m == nil {
			break
		}
		cursor = m[1]
		if n == 0 {
			first = cursor
		}
	}
	if want != 15 || first == "" {
		t.Fatalf("stopped before hit %d", want)
	}
	if got := page("other", first, 3); !got.IsError || !strings.Contains(got.Text, "Restart") {
		t.Fatalf("accepted different query: %s", got.Text)
	}
	rewritePreservingMtime(t, file, strings.Replace(data.String(), "hit-02", "hit-99", 1))
	if got := page("^hit-", first, 3); !got.IsError || !strings.Contains(got.Text, "Restart") {
		t.Fatalf("accepted stale cursor: %s", got.Text)
	}
	// An oversized first line must not advance the cursor past its unseen tail.
	if err := os.WriteFile(file, []byte(strings.Repeat("界", 240)+"hit-99\r\nhit-10\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := page("hit-", "", 10)
	m := re.FindStringSubmatch(p.Text)
	if m == nil {
		t.Fatalf("missing continuation: %s", p.Text)
	}
	last := page("hit-", m[1], 10)
	if last.IsError || !strings.Contains(last.Text, "hit-99\n  2: hit-10") {
		t.Fatalf("skipped tail: %s", last.Text)
	}
}

func TestBatchSearchContextContinuation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("begin\r\nX1\r\nY\r\nX2\r\nY\r\nend"), 0600); err != nil {
		t.Fatal(err)
	}
	d := Deps{Workspace: workspace.NewResolver(nil, nil)}
	query := map[string]any{"type": "regex", "path": "test.txt", "pattern": "X[0-9]\\nY", "multiline": true, "maxResults": 1, "contextLines": 2}
	call := func() string {
		args, _ := json.Marshal(map[string]any{"cwd": dir, "queries": []any{query}})
		return runBatchSearch(context.Background(), d, mcp.Call{Args: args}).Fit(8500).Text
	}
	first := call()
	body, cursor, ok := strings.Cut(first, "[Resume] cursor=")
	if !ok || !strings.Contains(body, "1- begin\n  2: X1") || strings.Contains(body, "X2") {
		t.Fatal(first)
	}
	query["cursor"] = cursor
	last := call()
	if !strings.Contains(last, "4: X2\n  5- Y\n  6- end") || strings.Contains(last, "X1") || strings.Contains(last, "[Resume]") {
		t.Fatal(last)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("a\nhit1\nb\ngap\nc\nhit2\nd\n"), 0600); err != nil {
		t.Fatal(err)
	}
	query = map[string]any{"pattern": "hit", "path": "test.txt", "maxResults": 1, "contextLines": 1}
	first = call()
	_, cursor, ok = strings.Cut(first, "[Resume] cursor=")
	query["cursor"] = cursor
	if last := call(); !ok || strings.Contains(first, "5- c") || !strings.Contains(last, "5- c\n  6: hit2\n  7- d") {
		t.Fatalf("separated leading context: %s\n%s", first, last)
	}
}

func TestFilePageLateGB18030AndCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("hit1\nhit2\n\xd6\xd0\xce\xc4 hit3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	q := search.Query{Kind: search.KindText, Pattern: "hit", SubPath: "test.txt", MaxResults: 1, ContextLines: 1}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := search.PageFile(ctx, root, q, ""); err != context.Canceled {
		t.Errorf("cancelled context search returned %v", err)
	}
	q.ContextLines = 0
	cursor := ""
	for _, want := range []string{"hit1", "hit2", "中文 hit3"} {
		page, err := search.PageFile(context.Background(), root, q, cursor)
		if err != nil || page == nil || len(page.Lines) != 1 || page.Lines[0].Text != want {
			t.Fatalf("wanted %q, got %+v (%v)", want, page, err)
		}
		cursor = page.CursorAfter(1)
	}
}

func TestBatchSearchContinuationSharedBudget(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "both.txt"), []byte(strings.Repeat("alpha beta "+strings.Repeat("界", 12)+"\r\n", 12)), 0600); err != nil {
		t.Fatal(err)
	}
	d := Deps{Workspace: workspace.NewResolver(nil, nil)}
	queries := []map[string]any{{"type": "text", "pattern": "alpha", "path": "both.txt"}, {"type": "text", "pattern": "beta", "path": "both.txt"}}
	next := 1
	for i := 0; i < 12; i++ {
		args, _ := json.Marshal(map[string]any{"cwd": dir, "queries": queries, "maxChars": 600})
		p := runBatchSearch(context.Background(), d, mcp.Call{Args: args}).Fit(600)
		sections := strings.Split(p.Text, "\n\n")
		if len(sections) != 2 || p.IsError || utf8cap.EscapedLen(p.Text) > 600 {
			t.Fatal(p.Text)
		}
		n := 0
		for j, section := range sections {
			body, token, more := strings.Cut(section, "[Resume] cursor=")
			n = strings.Count(body, ": alpha beta")
			if n == 0 || !strings.Contains(body, fmt.Sprintf("  %d: alpha beta", next)) {
				t.Fatal(section)
			}
			if more {
				queries[j]["cursor"] = token
			} else if next+n != 13 {
				t.Fatal(section)
			}
		}
		next += n
		if next == 13 {
			return
		}
	}
	t.Fatalf("stopped at %d", next)
}

func TestBatchSearchExplicitDist(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "dist", "bundle.js")
	if err := os.WriteFile(file, []byte("DIST_V1"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, pool := range []*index.Pool{nil, index.NewPool(1, index.DefaultFullBudgetBytes)} {
		if pool != nil {
			t.Cleanup(pool.Close)
			if _, err := pool.GetOrBuild(pathutil.Abs(dir)); err != nil {
				t.Fatal(err)
			}
		}
		d := Deps{Workspace: workspace.NewResolver(nil, nil), Pool: pool, Cache: NewSearchCache()}
		lookup := func(path, glob string) string {
			args, _ := json.Marshal(map[string]any{"cwd": dir, "queries": []any{map[string]any{"type": "text", "pattern": "DIST_V", "path": path, "glob": glob}}})
			return runBatchSearch(context.Background(), d, mcp.Call{Args: args}).Fit(8500).Text
		}
		if got := lookup("", "**/*.js"); strings.Contains(got, "DIST_V1") {
			t.Fatal(got)
		}
		if got := lookup("", "dist/**/*.js"); !strings.Contains(got, "DIST_V1") {
			t.Fatal(got)
		}
		if err := os.WriteFile(file, []byte("DIST_V2"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := lookup("", "dist/**/*.js"); !strings.Contains(got, "DIST_V2") {
			t.Fatal(got)
		}
		if got := lookup("dist/bundle.js", ""); !strings.Contains(got, "DIST_V2") {
			t.Fatal(got)
		}
		for rel, pattern := range map[string]string{".antigravityignore": "dist/", "dist/.gitignore": "bundle.js", "dist/.antigravityignore": "*.js"} {
			ignore := filepath.Join(dir, rel)
			if err := os.WriteFile(ignore, []byte(pattern+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, got := range []string{lookup("dist/bundle.js", ""), lookup("", "dist/**/*.js")} {
				if strings.Contains(got, "DIST_V2") {
					t.Fatal(got)
				}
			}
			if err := os.Remove(ignore); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(file, []byte("DIST_V1"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBatchSearchColdCachePostReadStatRace(t *testing.T) {
	t.Run("external_write_between_cold_read_and_fit", func(t *testing.T) {
		wsDir := t.TempDir()
		infoDir := filepath.Join(wsDir, ".git", "info")
		if err := os.MkdirAll(infoDir, 0o755); err != nil {
			t.Fatal(err)
		}
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_RACE_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		deps := Deps{
			Workspace: workspace.NewResolver(nil, nil),
			Cache:     NewSearchCache(),
		}
		rawArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_RACE_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		call := mcp.Call{Args: rawArgs}

		reply1 := runBatchSearch(context.Background(), deps, call)

		if err := os.WriteFile(filePath, []byte("COLD_RACE_V2_UPDATED\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_ = reply1.Fit(utf8cap.Budget(8500))

		reply2 := runBatchSearch(context.Background(), deps, call)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_RACE_V1") || !strings.Contains(payload2.Text, "COLD_RACE_V2_UPDATED") {
			t.Fatalf("stale ColdSearch cache entry served after concurrent write:\n%s", payload2.Text)
		}

		rewritePreservingMtime(t, filePath, "COLD_RACE_V3_UPDATED\n")
		if got := runBatchSearch(context.Background(), deps, call).Fit(8500).Text; !strings.Contains(got, "COLD_RACE_V3_UPDATED") {
			t.Fatalf("stale search after external edit with preserved mtime:\n%s", got)
		}
		if len(deps.Cache.items) == 0 {
			t.Fatal("expected a cold cache entry before adding local git exclusions")
		}
		if err := os.WriteFile(filepath.Join(infoDir, "exclude"), []byte("a.txt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := runBatchSearch(context.Background(), deps, call).Fit(8500).Text; !strings.Contains(got, "(no matches)") {
			t.Fatalf("stale search after local git exclusion:\n%s", got)
		}
	})

	t.Run("stealth_apply_edits_between_cold_read_and_fit", func(t *testing.T) {
		wsDir := t.TempDir()
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_STEALTH_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		beforeStat, err := os.Stat(filePath)
		if err != nil {
			t.Fatal(err)
		}

		deps := Deps{
			Workspace: workspace.NewResolver(nil, nil),
			Cache:     NewSearchCache(),
		}
		searchArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_STEALTH_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		searchCall := mcp.Call{Args: searchArgs}

		reply1 := runBatchSearch(context.Background(), deps, searchCall)

		editArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"edits": []map[string]any{{
				"path": "a.txt",
				"hunks": []map[string]any{{
					"target":      "COLD_STEALTH_V1",
					"replacement": "COLD_STEALTH_V2",
				}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		editPayload := runApplyEdits(context.Background(), deps, mcp.Call{Args: editArgs}).Fit(utf8cap.Budget(8500))
		if editPayload.IsError {
			t.Fatalf("apply_edits failed: %s", editPayload.Text)
		}
		if err := os.Chtimes(filePath, beforeStat.ModTime(), beforeStat.ModTime()); err != nil {
			t.Fatal(err)
		}

		_ = reply1.Fit(utf8cap.Budget(8500))

		reply2 := runBatchSearch(context.Background(), deps, searchCall)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_STEALTH_V1") || !strings.Contains(payload2.Text, "COLD_STEALTH_V2") {
			t.Fatalf("stale ColdSearch cache entry served after stealth apply_edits:\n%s", payload2.Text)
		}
	})

	t.Run("cold_cache_isolated_across_pool_build_and_eviction", func(t *testing.T) {
		wsDir := t.TempDir()
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_POOL_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		beforeStat, err := os.Stat(filePath)
		if err != nil {
			t.Fatal(err)
		}
		sibDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(sibDir, "s.txt"), []byte("sib\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := workspace.NewResolver(nil, nil)
		root1, _, err := res.Root(context.Background(), wsDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		rootSib, _, err := res.Root(context.Background(), sibDir, nil)
		if err != nil {
			t.Fatal(err)
		}

		pool := index.NewPool(1, index.DefaultFullBudgetBytes)
		deps := Deps{
			Workspace: res,
			Pool:      pool,
			Cache:     NewSearchCache(),
		}
		searchArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_POOL_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		searchCall := mcp.Call{Args: searchArgs}

		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}

		reply1 := runBatchSearch(context.Background(), deps, searchCall)
		_ = reply1.Fit(utf8cap.Budget(8500))

		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filePath, []byte("COLD_POOL_V2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filePath, beforeStat.ModTime(), beforeStat.ModTime()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}
		if pool.Get(root1.Real()) != nil {
			t.Fatal("expected wsDir to be evicted from 1-slot pool")
		}

		reply2 := runBatchSearch(context.Background(), deps, searchCall)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_POOL_V1") || !strings.Contains(payload2.Text, "COLD_POOL_V2") {
			t.Fatalf("stale pre-build ColdSearch cache entry served after Pool build and eviction:\n%s", payload2.Text)
		}
	})
}
