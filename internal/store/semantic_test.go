package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
)

func TestIsMarkdownContentRejectsCodeAndConfigComments(t *testing.T) {
	cases := []struct {
		name  string
		label string
		text  string
		want  bool
	}{
		{
			name:  "explicit_md_ext",
			label: "guide.md",
			text:  "plain text without headings",
			want:  true,
		},
		{
			name:  "explicit_mdx_ext",
			label: "docs/intro.mdx",
			text:  "import Comp from './Comp'",
			want:  true,
		},
		{
			name:  "python_with_hash_headers",
			label: "script.py",
			text:  "# Section 1\nimport os\n\n# Section 2\ndef run():\n    return 1\n",
			want:  false,
		},
		{
			name:  "extensionless_python",
			label: "untitled",
			text:  "# Step 1: setup\nimport sys\n\n# Step 2: execute\ndef main():\n    print('hi')\n",
			want:  false,
		},
		{
			name:  "extensionless_shebang",
			label: "runner",
			text:  "#!/usr/bin/env bash\n# Section 1\necho hello\n# Section 2\necho world\n",
			want:  false,
		},
		{
			name:  "extensionless_yaml",
			label: "config_blob",
			text:  "# Server config\nhost: localhost\n# Port config\nport: 8080\n",
			want:  false,
		},
		{
			name:  "extensionless_toml_ini",
			label: "settings",
			text:  "# Package info\n[package]\nname = \"demo\"\n# Dependencies\n[dependencies]\n",
			want:  false,
		},
		{
			name:  "extensionless_dockerfile",
			label: "Dockerfile",
			text:  "# Build stage\nFROM golang:1.22\n# Run stage\nRUN go build ./...\n",
			want:  false,
		},
		{
			name:  "extensionless_makefile",
			label: "Makefile",
			text:  "# Build target\nall:\n\tgo build ./...\n# Test target\ntest:\n\tgo test ./...\n",
			want:  false,
		},
		{
			name:  "extensionless_ruby",
			label: "script",
			text:  "# Helper\ndef greet\n  puts 'hi'\nend\n# Runner\ndef run\nend\n",
			want:  false,
		},
		{
			name:  "extensionless_perl",
			label: "script_pl",
			text:  "# Init\nuse strict;\n# Sub\nsub main { return 1; }\n",
			want:  false,
		},
		{
			name:  "extensionless_r",
			label: "analysis",
			text:  "# Load\nlibrary(ggplot2)\n# Compute\nx <- c(1, 2, 3)\n",
			want:  false,
		},
		{
			name:  "genuine_extensionless_markdown",
			label: "arch-notes",
			text:  "# Architecture\n\nOverview of the indexing pipeline.\n\n## Storage\n\nUses SQLite FTS5.\n",
			want:  true,
		},
		{
			name:  "markdown_with_python_code_fence",
			label: "notes",
			text:  "# Usage\n\nSee example:\n\n```python\nimport os\n# comment inside fence\n```\n",
			want:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isMarkdownContent(tc.text, tc.label); got != tc.want {
				t.Fatalf("isMarkdownContent(%q) = %v, want %v", tc.label, got, tc.want)
			}
		})
	}
}

func TestPendingLinesBelongToNextChunk(t *testing.T) {
	for label, text := range map[string]string{
		"a.go": "package example\n// Run the task.\nfunc Run() {}",
		"a.ts": "const version = 'initial';\n// Run the task.\nexport function run() {}",
		"a.rs": "const VERSION: u32 = 123;\n#[inline]\nfn run() {}",
		"a.py": "import dataclasses\n@dataclasses.dataclass\nclass Task: pass",
	} {
		chunks := ChunkContentDetailed(text, 64, label, nil)
		if len(chunks) != 2 || chunks[0].EndLine != 1 || chunks[1].StartLine != 2 || chunks[0].Body+"\n"+chunks[1].Body != text {
			t.Errorf("%s: pending lines overlap or moved: %+v", label, chunks)
		}
	}
}

func TestSemanticChunkerMultiLanguageAndChunkMeta(t *testing.T) {
	goCode := `package demo

// Alpha does first thing.
func Alpha() int {
	return 1
}

type Server struct {
	Port int
}

// Handle serves requests.
func (s *Server) Handle() string {
	return "ok"
}
`
	goChunks := ChunkContentDetailed(goCode, MaxChunkBytes, "server.go", nil)
	if len(goChunks) < 2 {
		t.Fatalf("expected >=2 Go chunks, got %d: %+v", len(goChunks), goChunks)
	}
	foundMethod := false
	for _, ch := range goChunks {
		if ch.StartLine < 1 || ch.EndLine < ch.StartLine {
			t.Fatalf("invalid line bounds on Go chunk: %+v", ch)
		}
		if strings.Contains(ch.Scope, "Server.Handle") && strings.Contains(ch.Title, "server.go :: ") {
			foundMethod = true
		}
	}
	if !foundMethod {
		t.Fatalf("expected Server.Handle scope in Go chunks, got %+v", goChunks)
	}

	pyCode := `class Worker:
    @staticmethod
    def process(items):
        total = 0
        for x in items:
            total += x
        return total

async def fetch_all():
    return []
`
	pyChunks := ChunkContentDetailed(pyCode, MaxChunkBytes, "worker.py", nil)
	if len(pyChunks) < 2 {
		t.Fatalf("expected >=2 Python chunks, got %d: %+v", len(pyChunks), pyChunks)
	}
	if !strings.Contains(pyChunks[0].Scope, "Worker") || !strings.Contains(pyChunks[0].Body, "@staticmethod") {
		t.Fatalf("expected decorator + class scope in pyChunks[0]: %+v", pyChunks[0])
	}

	logText := "2026-12-10 10:00:00 INFO Startup complete\n" +
		strings.Repeat("2026-12-10 10:00:01 INFO Heartbeat ok padding text for log chunking threshold\n", 35) +
		"2026-12-10 10:05:00 ERROR NullPointerException\n    at service.Handle(service.java:42)\n    at main.Run(main.java:10)\n"
	logChunks := ChunkContentDetailed(logText, MaxChunkBytes, "app.log", nil)
	if len(logChunks) < 2 {
		t.Fatalf("expected >=2 log chunks, got %d", len(logChunks))
	}
	lastLog := logChunks[len(logChunks)-1]
	if !strings.Contains(lastLog.Body, "ERROR NullPointerException") || !strings.Contains(lastLog.Body, "at main.Run(main.java:10)") {
		t.Fatalf("expected stack trace kept attached to trigger line, got:\n%s", lastLog.Body)
	}

	diffText := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,4 @@\n+line\n" +
		"diff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -10,2 +10,3 @@\n+other\n"
	diffChunks := ChunkContentDetailed(diffText, MaxChunkBytes, "fix.patch", nil)
	if len(diffChunks) != 2 {
		t.Fatalf("expected 2 diff chunks, got %d: %+v", len(diffChunks), diffChunks)
	}

	for _, tc := range []struct {
		label string
		body  string
	}{
		{"app.ts", "export class Api {\n  async fetch(id: string) {\n    return id;\n  }\n}\n"},
		{"lib.rs", "pub fn compute(x: i32) -> i32 {\n    x * 2\n}\n"},
		{"run.sh", "#!/bin/bash\nbuild_all() {\n  echo ok\n}\n"},
		{"schema.sql", "CREATE TABLE users (id INT PRIMARY KEY);\nSELECT * FROM users;\n"},
		{"cfg.json", "{\n  \"a\": 1,\n  \"b\": 2\n}\n"},
		{"cfg.yaml", "service:\n  name: demo\nports:\n  - 8080\n"},
		{"cfg.toml", "[server]\nhost = \"127.0.0.1\"\n[db]\nport = 5432\n"},
		{"page.html", "<section>\n<h1>Hi</h1>\n</section>\n"},
		{"style.css", ".btn {\n  color: red;\n}\n"},
	} {
		chs := ChunkContentDetailed(tc.body, MaxChunkBytes, tc.label, nil)
		if len(chs) == 0 {
			t.Fatalf("expected non-empty chunks for %s", tc.label)
		}
		for _, ch := range chs {
			if len(ch.Body) > MaxChunkBytes {
				t.Fatalf("chunk for %s exceeded MaxChunkBytes: %d", tc.label, len(ch.Body))
			}
			if ch.StartLine < 1 || ch.EndLine < ch.StartLine {
				t.Fatalf("invalid line range for %s: %+v", tc.label, ch)
			}
		}
	}
}

func TestSearchSnippetExpansionReverseAndLegacyOmit(t *testing.T) {
	db := openTestDB(t)

	// 1. Intact 1500B method returned without 800B truncation.
	methodBody := "func BigMethod() string {\n\t// unique_needle_big_method\n\treturn \"" + strings.Repeat("x", 1400) + "\"\n}\n"
	ref, err := db.IndexContent(IndexInput{
		SessionID: "sess-snip",
		Worktree:  "/repo",
		Kind:      "file",
		Label:     "big.go",
		Content:   methodBody,
	})
	if err != nil {
		t.Fatalf("IndexContent: %v", err)
	}
	res, err := db.Search(SearchQuery{
		Queries:   []string{"unique_needle_big_method"},
		SessionID: "sess-snip",
		Limit:     5,
	})
	if err != nil || len(res.Hits) != 1 {
		t.Fatalf("Search=%+v err=%v", res, err)
	}
	hit := res.Hits[0]
	if res.HasTruncatedSnippet || len(hit.Snippet) != strings.Index(methodBody, "}\n")+1 {
		// Compare trimmed body
		if res.HasTruncatedSnippet || !strings.Contains(hit.Snippet, "unique_needle_big_method") || !strings.HasSuffix(hit.Snippet, "}") {
			t.Fatalf("expected full intact ~1500B method without truncation, got trunc=%v len=%d", res.HasTruncatedSnippet, len(hit.Snippet))
		}
	}
	if hit.StartLine != 1 || hit.EndLine < 4 || hit.Context != "func BigMethod" {
		t.Fatalf("expected chunk_meta populated on Hit, got %+v", hit)
	}
	// Ignore unsearchable punctuation and map case-folded offsets back to the original.
	terms := prepareSnippetTerms([]string{"--", "targetdiagnostic"})
	for _, pad := range []string{"K", "Ⱥ", "--"} {
		line := strings.Repeat(pad, 1200) + " targetdiagnostic"
		snippet, truncated := extractMatchCenteredSnippet(line, terms, SnippetMaxBytes)
		if !truncated || len(snippet) > SnippetMaxBytes || !strings.Contains(snippet, "targetdiagnostic") {
			t.Errorf("snippet after %q prefix lost the matching term or exceeded budget (%d bytes)", pad, len(snippet))
		}
	}
	// Porter can select a different spelling from the one in the query.
	_, err = db.IndexContent(IndexInput{
		SessionID: "sess-snip", Worktree: "/repo", Kind: "file", Label: "result.log",
		Content: strings.Repeat("\x1f", 2700) + "tests completed",
	})
	if err != nil {
		t.Fatal(err)
	}
	stemmed, err := db.Search(SearchQuery{SessionID: "sess-snip", Queries: []string{"testing"}})
	if err != nil || len(stemmed.Hits) != 1 || !strings.Contains(stemmed.Hits[0].Snippet, "tests completed") {
		t.Fatalf("lost the stemmed match in the excerpt: hits=%d err=%v", len(stemmed.Hits), err)
	}

	// 2. Legacy Node-style 156 chunk without chunk_meta omits startLine/endLine/context cleanly.
	legacyDB := openLegacy156TestDB(t, filepath.Join(t.TempDir(), "legacy156.db"))
	defer legacyDB.Close()
	now := time.Now().UnixMilli()
	_, err = legacyDB.raw.Exec(
		"INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		"node-legacy-1", "sess-legacy", "/repo", "node", "doc", "legacy.md", 64, 1, now, "2026-12-10T00:00:00Z", now,
	)
	if err != nil {
		t.Fatal(err)
	}
	// Legacy indexes may assign the same rowid to chunks from different sources.
	_, err = legacyDB.raw.Exec(
		`INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title) VALUES
		 (101, 'other', 'other', '/other', 'node', 0, 'other payload', 'Other Doc'),
		 (102, ?, ?, ?, ?, ?, ?, ?)`,
		"node-legacy-1", "sess-legacy", "/repo", "node", 0, "legacy_node_payload_marker", "Legacy Doc",
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.raw.Exec(
		"INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body) VALUES (101, ?, ?, ?, ?)",
		"node-legacy-1", "sess-legacy", 0, "legacy_node_payload_marker",
	)
	if err != nil {
		t.Fatal(err)
	}
	legRes, err := legacyDB.Search(SearchQuery{
		Queries:   []string{"legacy_node_payload_marker"},
		SessionID: "sess-legacy",
		Limit:     5,
	})
	if err != nil || len(legRes.Hits) != 1 {
		t.Fatalf("legacy Search=%+v err=%v", legRes, err)
	}
	rawJSON, _ := json.Marshal(legRes.Hits[0])
	if strings.Contains(string(rawJSON), "startLine") || strings.Contains(string(rawJSON), "endLine") || strings.Contains(string(rawJSON), "context") {
		t.Fatalf("expected legacy chunk Hit to omit startLine/endLine/context, got %s", string(rawJSON))
	}
	tri, err := legacyDB.Search(SearchQuery{Queries: []string{"gacy_node_pay"}, SessionID: "sess-legacy", Reverse: true})
	if err != nil || len(tri.Hits) != 1 || tri.Hits[0].Matches != 1 || tri.Hits[0].Title != "Legacy Doc" ||
		!strings.Contains(tri.Hits[0].Snippet, "legacy_node_payload_marker") {
		t.Fatalf("legacy trigram-only hit with mismatched rowids=%+v err=%v", tri, err)
	}

	// 3. Reverse chronological/document order for logs.
	var logBuilder strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&logBuilder, "2026-12-10 10:%02d:00 ERROR reverse_log_needle entry_%02d %s\n", i, i, strings.Repeat("pad ", 30))
	}
	revRef, err := db.IndexContent(IndexInput{
		SessionID: "sess-rev",
		Worktree:  "/repo",
		Kind:      "file",
		Label:     "server.log",
		Content:   logBuilder.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if revRef.ChunkCount < 3 {
		t.Fatalf("expected >=3 log chunks, got %d", revRef.ChunkCount)
	}
	revRes, err := db.Search(SearchQuery{
		Queries:   []string{"reverse_log_needle"},
		SessionID: "sess-rev",
		Limit:     10,
		Reverse:   true,
	})
	if err != nil || len(revRes.Hits) < 2 {
		t.Fatalf("reverse Search=%+v err=%v", revRes, err)
	}
	for i := 1; i < len(revRes.Hits); i++ {
		if revRes.Hits[i].Ord >= revRes.Hits[i-1].Ord {
			t.Fatalf("expected descending ord in reverse mode, got %+v", revRes.Hits)
		}
	}

	// 4. Purge cleans chunk_meta without orphans.
	if _, err := db.Purge(PurgeSpec{Scope: PurgeSession, SessionID: "sess-snip"}); err != nil {
		t.Fatal(err)
	}
	var cmCount int
	_ = db.raw.QueryRow("SELECT COUNT(*) FROM chunk_meta WHERE source_id = ?", ref.SourceID).Scan(&cmCount)
	if cmCount != 0 {
		t.Fatalf("expected 0 chunk_meta rows after PurgeSession, got %d", cmCount)
	}
}

func TestPruneDeletedFilesEnforceMaxSizeAndTrueLRU(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "context.db")
	db, err := Open(pathutil.Abs(dbPath), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create two real files; delete one after indexing.
	keepPath := filepath.Join(tmpDir, "keep.txt")
	delPath := filepath.Join(tmpDir, "deleted.txt")
	if err := os.WriteFile(keepPath, []byte("keep_file_marker_alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delPath, []byte("deleted_file_marker_beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	keepRef, err := db.IndexContent(IndexInput{SessionID: "s1", Worktree: tmpDir, Kind: "file", Label: keepPath, Content: "keep_file_marker_alpha\n"})
	if err != nil {
		t.Fatal(err)
	}
	delRef, err := db.IndexContent(IndexInput{SessionID: "s1", Worktree: tmpDir, Kind: "file", Label: delPath, Content: "deleted_file_marker_beta\n"})
	if err != nil {
		t.Fatal(err)
	}
	relRef, err := db.IndexContent(IndexInput{SessionID: "s1", Worktree: tmpDir, Kind: "file", Label: "relative.txt", Content: "relative_marker\n"})
	if err != nil {
		t.Fatal(err)
	}
	memRef, err := db.IndexContent(IndexInput{SessionID: "memory:abc", Worktree: tmpDir, Kind: "memory", Label: "MEMORY.md", Content: "memory_marker\n"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(delPath); err != nil {
		t.Fatal(err)
	}
	pruned, err := db.PruneDeletedFiles(ctx)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneDeletedFiles=%d err=%v, want 1", pruned, err)
	}
	if db.SourceExists(delRef.SourceID) {
		t.Fatalf("expected deleted file source %s to be pruned", delRef.SourceID)
	}
	if !db.SourceExists(keepRef.SourceID) || !db.SourceExists(relRef.SourceID) || !db.SourceExists(memRef.SourceID) {
		t.Fatalf("expected existing, relative, and memory sources to survive pruning")
	}

	// Populate multiple bulky sources to test true LRU eviction.
	var bulkIDs []string
	for i := 0; i < 12; i++ {
		var payload strings.Builder
		for j := 0; j < 200; j++ {
			fmt.Fprintf(&payload, "source_%02d line_%03d unique_lru_token_%02d alpha beta gamma delta\n", i, j, i)
		}
		r, iErr := db.IndexContent(IndexInput{
			SessionID: "s-lru",
			Worktree:  tmpDir,
			Kind:      "content",
			Label:     fmt.Sprintf("bulk-%02d", i),
			Content:   payload.String(),
		})
		if iErr != nil {
			t.Fatal(iErr)
		}
		bulkIDs = append(bulkIDs, r.SourceID)
		// Stagger accessed_ts deterministically.
		_, _ = db.raw.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", int64(1000+i*10), r.SourceID)
	}

	// Touch bulkIDs[0] (oldest) via Search and bulkIDs[1] via ChunkWindow so they become MRU!
	time.Sleep(5 * time.Millisecond)
	if _, err := db.Search(SearchQuery{Queries: []string{"unique_lru_token_00"}, SessionID: "s-lru"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ChunkWindow(ChunkWindowQuery{SourceID: bulkIDs[1], Ord: 0, SessionID: "s-lru"}); err != nil {
		t.Fatal(err)
	}

	_, _ = db.Maintain(ctx, Maintenance{WALCheckpoint: true})
	healthBefore, _ := db.FragmentationInfo()
	capBytes := (healthBefore.DBSizeBytes * 60) / 100
	if capBytes < 64*1024 {
		capBytes = 64 * 1024
	}

	mRes, err := db.Maintain(ctx, Maintenance{MaxDBBytes: capBytes})
	if err != nil || mRes.EvictedSources == 0 {
		t.Fatalf("Maintain EnforceMaxSize=%+v err=%v", mRes, err)
	}
	if mRes.Health.DBSizeBytes+mRes.Health.WALSizeBytes > capBytes {
		t.Fatalf("expected DB+WAL <= %d after EnforceMaxSize, got %d+%d", capBytes, mRes.Health.DBSizeBytes, mRes.Health.WALSizeBytes)
	}

	// bulkIDs[0] and bulkIDs[1] were touched via Search/ChunkWindow, so they must survive
	// while older untouched sources (like bulkIDs[2]) were evicted first!
	if !db.SourceExists(bulkIDs[0]) || !db.SourceExists(bulkIDs[1]) {
		t.Fatalf("expected MRU touched sources [0,1] to survive LRU eviction")
	}
	if db.SourceExists(bulkIDs[2]) {
		t.Fatalf("expected untouched oldest source [2] to be evicted")
	}
	if !db.SourceExists(memRef.SourceID) {
		t.Fatalf("expected memory source to never be evicted")
	}

	// Verify 11-table legacy 156 DB (missing chunk_meta) upgrades cleanly to 12 tables.
	upPath := pathutil.Abs(filepath.Join(tmpDir, "upgrade.db"))
	upDB := openLegacy156TestDB(t, string(upPath))
	_, _ = upDB.raw.Exec("DROP TABLE chunk_meta")
	if upDB.probeFastPath() {
		t.Fatalf("expected probeFastPath=false when chunk_meta is missing")
	}
	_ = upDB.Close()

	upDB2, err := Open(upPath, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer upDB2.Close()
	if !upDB2.probeFastPath() {
		t.Fatalf("expected probeFastPath=true after auto-creating chunk_meta")
	}
}

func TestIsMarkdownLinesParityAndLargeSingleLineJSON(t *testing.T) {
	refIsMarkdownLines := func(lines []string) bool {
		if len(lines) == 0 {
			return false
		}
		lineAt := func(idx int) string {
			if idx == 0 {
				return strings.TrimPrefix(lines[0], "\xef\xbb\xbf")
			}
			return lines[idx]
		}
		firstNonEmpty := -1
		for i := range lines {
			if strings.TrimSpace(lineAt(i)) != "" {
				firstNonEmpty = i
				break
			}
		}
		if firstNonEmpty < 0 || strings.HasPrefix(strings.TrimSpace(lineAt(firstNonEmpty)), "#!") {
			return false
		}
		startIdx := 0
		if strings.TrimSpace(lineAt(firstNonEmpty)) == "---" {
			for j := firstNonEmpty + 1; j < len(lines) && j < firstNonEmpty+40; j++ {
				if strings.TrimSpace(lineAt(j)) == "---" {
					startIdx = j + 1
					break
				}
			}
		}
		inFence := false
		hasCompleteFence := false
		var fenceChar byte
		fenceLen := 0
		headings := 0
		mdSignals := 0
		kvSignals := 0
		hasTabRecipe := false
		hasYamlHeader := false
		for i := startIdx; i < len(lines); i++ {
			line := lineAt(i)
			if marker, rest, ok := parseMarkdownFence(line); ok {
				if !inFence {
					if marker[0] == '~' || !strings.Contains(rest, "`") {
						inFence = true
						fenceChar = marker[0]
						fenceLen = len(marker)
						mdSignals++
						continue
					}
				} else if marker[0] == fenceChar && len(marker) >= fenceLen && strings.TrimSpace(rest) == "" {
					inFence = false
					hasCompleteFence = true
					fenceChar = 0
					fenceLen = 0
					continue
				}
			}
			if inFence {
				continue
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if _, _, ok := parseMarkdownHeading(line); ok {
				headings++
				continue
			}
			if mdLinkSignalRE.MatchString(trimmed) {
				mdSignals++
			}
			if mdListSignalRE.MatchString(trimmed) {
				mdSignals++
			}
			if mdTableSignalRE.MatchString(trimmed) || mdBlockquoteRE.MatchString(trimmed) || mdHRRE.MatchString(trimmed) {
				mdSignals++
			}
			if codeHintLineRE.MatchString(trimmed) || tomlIniHeaderRE.MatchString(trimmed) {
				return false
			}
			if envAssignLineRE.MatchString(trimmed) && !strings.Contains(trimmed, "://") {
				return false
			}
			if codeAssignLineRE.MatchString(trimmed) && !strings.Contains(trimmed, "://") {
				kvSignals++
			}
			if strings.HasPrefix(line, "\t") && len(trimmed) > 0 {
				hasTabRecipe = true
			}
			if makefileTargetRE.MatchString(trimmed) {
				hasYamlHeader = true
			}
			if yamlKVLineRE.MatchString(trimmed) && !strings.HasPrefix(trimmed, "http:") && !strings.HasPrefix(trimmed, "https:") {
				if strings.HasPrefix(line, "  ") || strings.HasSuffix(trimmed, ":") {
					return false
				}
				kvSignals++
			}
			if strings.HasSuffix(trimmed, "{") || strings.HasSuffix(trimmed, ";") {
				return false
			}
			if strings.Contains(trimmed, "<-") && !strings.Contains(trimmed, "-->") {
				return false
			}
			if kvSignals >= 2 || (hasTabRecipe && hasYamlHeader) {
				return false
			}
		}
		if hasTabRecipe && hasYamlHeader {
			return false
		}
		if kvSignals >= 2 {
			return false
		}
		if headings >= 2 {
			return true
		}
		return headings >= 1 && (hasCompleteFence || mdSignals >= 2)
	}

	var jsonBuf strings.Builder
	jsonBuf.Grow(2700000)
	jsonBuf.WriteString(`{"results":[`)
	for i := 0; jsonBuf.Len() < 2600000; i++ {
		if i > 0 {
			jsonBuf.WriteByte(',')
		}
		fmt.Fprintf(&jsonBuf, `{"id":%d,"status":"ok","items":["a","b","c"],"msg":"entry payload text"}`, i)
	}
	jsonBuf.WriteString(`]}`)
	bigDoc := "## [PASS] run_checks\n" + jsonBuf.String() + "\n## [PASS] summary\nall green\n"
	bigLines := strings.Split(bigDoc, "\n")

	cases := []struct {
		name  string
		lines []string
	}{
		{"empty", nil},
		{"heading_link_list", []string{"# Title", "See [doc](https://example.com) here", "- item one"}},
		{"heading_table", []string{"# Title", "| a | b |", "| - | - |"}},
		{"heading_blockquote_hr", []string{"# Title", "> quote", "---"}},
		{"heading_plus_code_hint", []string{"# Title", "import os", "## Two"}},
		{"heading_plus_toml", []string{"# Title", "[section]", "## Two"}},
		{"heading_plus_env", []string{"# Title", "FOO=bar", "## Two"}},
		{"heading_plus_kv", []string{"# Title", "a = 1", "b = 2", "## Two"}},
		{"heading_plus_yaml_nested", []string{"# Title", "  host: localhost", "## Two"}},
		{"heading_plus_yaml_header", []string{"# Title", "service:", "## Two"}},
		{"heading_plus_arrow", []string{"# Title", "x <- c(1,2)", "## Two"}},
		{"heading_plus_comment_arrow", []string{"# Title", "a --> b", "## Two"}},
		{"heading_plus_tab_makefile", []string{"# Title", "build:", "\tgo build", "## Two"}},
		{"heading_plus_json_line_with_link", []string{"# Title", `{"url":"[click](https://example.com)"}`, "extra"}},
		{"heading_plus_json_line_with_arrow", []string{"# Title", `{"expr":"x <- 1"}`, "## Two"}},
		{"heading_plus_numbered_list", []string{"# Title", "1. first", "2. second"}},
		{"big_pass_wrapped_json", bigLines},
		{"big_pass_wrapped_json_single_heading", []string{"## [PASS] run_checks", jsonBuf.String()}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := refIsMarkdownLines(tc.lines)
			got := isMarkdownLines(tc.lines)
			if got != want {
				t.Fatalf("isMarkdownLines(%s) = %v, want %v", tc.name, got, want)
			}
		})
	}

	start := time.Now()
	chunks := ChunkContentDetailed(bigDoc, MaxChunkBytes, "run_checks", nil)
	elapsed := time.Since(start)
	t.Logf("ChunkContentDetailed(2.6MB ## [PASS] + single-line JSON): %v (%d chunks)", elapsed, len(chunks))
	budget := 10 * time.Millisecond
	if os.Getenv("CI") != "" {
		budget *= 5 // Allow for shared CI runner contention and race instrumentation.
	}
	if elapsed >= budget {
		t.Errorf("ChunkContentDetailed took %v, want < %v", elapsed, budget)
	}
	wantMD := refIsMarkdownLines(bigLines)
	if gotMD := isMarkdownLines(bigLines); gotMD != wantMD {
		t.Fatalf("isMarkdownLines(bigDoc) = %v, want %v", gotMD, wantMD)
	}
	refChunks := ChunkContentDetailed(bigDoc, MaxChunkBytes, "run_checks", &wantMD)
	if len(chunks) != len(refChunks) {
		t.Fatalf("chunk count = %d, want %d", len(chunks), len(refChunks))
	}
	for i := range chunks {
		if chunks[i] != refChunks[i] {
			t.Fatalf("chunk[%d] mismatch:\ngot:  %+v\nwant: %+v", i, chunks[i], refChunks[i])
		}
	}
}

func TestChunkScopeKeepsWholeUTF8(t *testing.T) {
	prefix := "INFO ID" + strings.Repeat("中", 24) // 79 bytes
	line := prefix + "文"
	for _, label := range []string{"a.log", "a.txt"} {
		chunks := ChunkContentDetailed(line+"\nINFO next entry here", 96, label, nil)
		if len(chunks) != 2 || chunks[0].Body != line {
			t.Fatalf("%s: unexpected chunks %+v", label, chunks)
		}
		if chunks[0].Scope != prefix || chunks[0].Title != label+" :: "+prefix {
			t.Errorf("%s: split UTF-8 in scope %q or title %q", label, chunks[0].Scope, chunks[0].Title)
		}
	}
}
