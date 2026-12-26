package hooks

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

func makeNumberedLines(n int) []byte {
	var b bytes.Buffer
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %04d content\n", i)
	}
	return b.Bytes()
}

func TestReadDedupAntigravityPaginationAndInvertedRange(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	bigPath := filepath.Join(ws, "big1200.txt")
	if err := os.WriteFile(bigPath, makeNumberedLines(1200), 0o644); err != nil {
		t.Fatal(err)
	}
	smallPath := filepath.Join(ws, "small200.txt")
	if err := os.WriteFile(smallPath, makeNumberedLines(200), 0o644); err != nil {
		t.Fatal(err)
	}

	readFile := func(t *testing.T, dbPath, convID, path string, extraArgs map[string]any) map[string]any {
		t.Helper()
		args := map[string]any{"Path": path}
		for k, v := range extraArgs {
			args[k] = v
		}
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                    dbPath,
				"AGY_DART_READ_DEDUP":                 "1",
				"AGY_DART_READ_DEDUP_MIN_BYTES":       "1",
				"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
				"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
				"AGY_DART_MAX_READ_BYTES":             "65536",
			},
			HomeDir: tmp,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": args,
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	t.Run("pagination_after_unbounded_read_of_1200_line_file", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "pag.db")
		conv := "conv-pag-1"

		if m := readFile(t, dbPath, conv, bigPath, nil); m["decision"] == "deny" {
			t.Fatalf("step 1 initial read denied: %v", m)
		}
		if m := readFile(t, dbPath, conv, bigPath, nil); m["decision"] != "deny" || !strings.Contains(fmt.Sprint(m["reason"]), "lines 1..800") {
			t.Fatalf("step 2 duplicate read want deny with lines 1..800, got %v", m)
		}
		if m := readFile(t, dbPath, conv, bigPath, map[string]any{"StartLine": 801}); m["decision"] == "deny" {
			t.Fatalf("step 4 StartLine=801 falsely denied: %v", m)
		}
		if m := readFile(t, dbPath, conv, bigPath, map[string]any{"StartLine": 801, "EndLine": 1200}); m["decision"] != "deny" {
			t.Fatalf("step 5b range 801..1200 after step 4 want deny, got %v", m)
		}
	})

	t.Run("subrange_1_500_hits_dedup_after_step_1_alone", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "pag-sub.db")
		conv := "conv-pag-sub"
		if m := readFile(t, dbPath, conv, bigPath, nil); m["decision"] == "deny" {
			t.Fatalf("step 1 initial read denied: %v", m)
		}
		if m := readFile(t, dbPath, conv, bigPath, map[string]any{"StartLine": 1, "EndLine": 500}); m["decision"] != "deny" {
			t.Fatalf("step 3 subrange 1..500 want deny, got %v", m)
		}
	})

	t.Run("explicit_801_1200_and_795_allowed_after_step_1_alone", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "pag-after1.db")
		conv := "conv-pag-2"
		if m := readFile(t, dbPath, conv, bigPath, nil); m["decision"] == "deny" {
			t.Fatalf("initial read denied: %v", m)
		}
		if m := readFile(t, dbPath, conv, bigPath, map[string]any{"StartLine": 801, "EndLine": 1200}); m["decision"] == "deny" {
			t.Fatalf("range 801..1200 after step 1 falsely denied: %v", m)
		}

		dbPath2 := filepath.Join(tmp, "pag-795.db")
		conv2 := "conv-pag-3"
		if m := readFile(t, dbPath2, conv2, bigPath, nil); m["decision"] == "deny" {
			t.Fatalf("initial read denied: %v", m)
		}
		if m := readFile(t, dbPath2, conv2, bigPath, map[string]any{"StartLine": 795}); m["decision"] == "deny" {
			t.Fatalf("StartLine=795 after step 1 falsely denied: %v", m)
		}
	})

	t.Run("200_line_file_records_unbounded_minus_one", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "small.db")
		conv := "conv-small"
		if m := readFile(t, dbPath, conv, smallPath, nil); m["decision"] == "deny" {
			t.Fatalf("initial small read denied: %v", m)
		}
		if m := readFile(t, dbPath, conv, smallPath, nil); m["decision"] != "deny" {
			t.Fatalf("second small read want deny, got %v", m)
		}
		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		fr, err := db.FindDuplicateRead(store.ReadKey{
			SessionID: identity.SessionID(conv),
			FilePath:  pathutil.Abs(smallPath),
			StartLine: 1,
			EndLine:   -1,
			MtimeMs:   float64(mustStat(t, smallPath).ModTime().UnixMilli()),
			FileSize:  mustStat(t, smallPath).Size(),
		}, store.DedupWindow{})
		if err != nil || fr == nil || fr.EndLine != -1 {
			t.Fatalf("expected stored EndLine=-1 for 200-line file, got fr=%+v err=%v", fr, err)
		}
	})

	t.Run("inverted_range_passes_through_without_recording", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "inv.db")
		conv := "conv-inv"
		if m := readFile(t, dbPath, conv, bigPath, nil); m["decision"] == "deny" {
			t.Fatalf("initial read denied: %v", m)
		}
		for i := 0; i < 2; i++ {
			if m := readFile(t, dbPath, conv, bigPath, map[string]any{"StartLine": 151, "EndLine": 120}); m["decision"] == "deny" {
				t.Fatalf("attempt %d inverted range 151..120 falsely denied: %v", i+1, m)
			}
		}
	})
}

func TestCapAntigravityReadEndLineBoundary(t *testing.T) {
	tmp := t.TempDir()
	patch500 := func() []byte {
		var b bytes.Buffer
		lineBody := strings.Repeat("x", 124) + "\n"
		for i := 0; i < 500; i++ {
			b.WriteString(lineBody)
		}
		return b.Bytes()
	}()
	cases := []struct {
		name          string
		content       []byte
		startLine     int
		reqEnd        int
		maxLines      int
		maxBytes      int64
		wantEnd       int
		wantSkip      bool
		wantByteTrunc bool
	}{
		{"empty_file", nil, 1, -1, 800, antigravityMaxReadBytes, -1, false, false},
		{"exact_800_trailing_nl", makeNumberedLines(800), 1, -1, 800, antigravityMaxReadBytes, -1, false, false},
		{"exact_800_no_trailing_nl", bytes.TrimSuffix(makeNumberedLines(800), []byte("\n")), 1, -1, 800, antigravityMaxReadBytes, -1, false, false},
		{"801_trailing_nl", makeNumberedLines(801), 1, -1, 800, antigravityMaxReadBytes, 800, false, false},
		{"801_no_trailing_nl", bytes.TrimSuffix(makeNumberedLines(801), []byte("\n")), 1, -1, 800, antigravityMaxReadBytes, 800, false, false},
		{"1200_from_801", makeNumberedLines(1200), 801, -1, 800, antigravityMaxReadBytes, -1, false, false},
		{"explicit_1_1200_capped_800", makeNumberedLines(1200), 1, 1200, 800, antigravityMaxReadBytes, 800, false, false},
		{"explicit_1_800_preserved", makeNumberedLines(1200), 1, 800, 800, antigravityMaxReadBytes, 800, false, false},
		{"patch_500_byte_cap_368", patch500, 1, -1, 800, antigravityMaxReadBytes, 368, false, true},
		{"single_line_over_max_bytes", []byte(strings.Repeat("a", antigravityMaxReadBytes+10)), 1, -1, 800, antigravityMaxReadBytes, -1, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(tmp, tc.name+".txt")
			if err := os.WriteFile(p, tc.content, 0o644); err != nil {
				t.Fatal(err)
			}
			gotEnd, gotSkip, gotByteTrunc := capAntigravityReadEndLine(p, tc.startLine, tc.reqEnd, tc.maxLines, tc.maxBytes)
			if gotEnd != tc.wantEnd || gotSkip != tc.wantSkip || gotByteTrunc != tc.wantByteTrunc {
				t.Fatalf("capAntigravityReadEndLine(%s)= (%d, %v, %v), want (%d, %v, %v)", tc.name, gotEnd, gotSkip, gotByteTrunc, tc.wantEnd, tc.wantSkip, tc.wantByteTrunc)
			}
		})
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestReadDedupSnapshotsFullFileAndGrowth(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	callRead := func(t *testing.T, dbPath, convID, path string, extraArgs map[string]any) map[string]any {
		t.Helper()
		args := map[string]any{"Path": path}
		for k, v := range extraArgs {
			args[k] = v
		}
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                    dbPath,
				"AGY_DART_READ_DEDUP":                 "1",
				"AGY_DART_ENABLE_DIFF_READ":           "1",
				"AGY_DART_READ_DEDUP_MIN_BYTES":       "1",
				"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
				"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
				"AGY_DART_MAX_READ_BYTES":             "65536",
			},
			HomeDir: tmp,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": args,
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	t.Run("conv-big_snapshot_hashes_and_v2_pagination", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "big-snap.db")
		conv := "conv-big"
		p := filepath.Join(ws, "big.txt")
		v1 := makeNumberedLines(1200)
		if err := os.WriteFile(p, v1, 0o644); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, conv, p, nil); m["decision"] == "deny" {
			t.Fatalf("initial v1 read denied: %v", m)
		}
		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		hashes, err := db.Q.SnapshotHashes(identity.SessionID(conv))
		_ = db.Close()
		if err != nil || len(hashes) == 0 {
			t.Fatalf("expected SnapshotHashes count > 0 for >800-line file, got len=%d err=%v", len(hashes), err)
		}

		v2 := bytes.Replace(v1, []byte("line 0900 content"), []byte("line 0900 updated"), 1)
		if err := os.WriteFile(p, v2, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mustStat(t, p).ModTime().Add(2e9), mustStat(t, p).ModTime().Add(2e9)); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, conv, p, nil); m["decision"] != "deny" || !strings.Contains(fmt.Sprint(m["reason"]), "compact unified diff") {
			t.Fatalf("v2 page 1 expected compact unified diff, got %v", m)
		}
		if m := callRead(t, dbPath, conv, p, map[string]any{"StartLine": 801}); m["decision"] == "deny" {
			t.Fatalf("v2 page 2 StartLine=801 falsely denied: %v", m)
		}
	})

	t.Run("conv-grow_790_to_850_lines", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "grow-snap.db")
		conv := "conv-grow"
		p := filepath.Join(ws, "grow.txt")
		if err := os.WriteFile(p, makeNumberedLines(790), 0o644); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, conv, p, nil); m["decision"] == "deny" {
			t.Fatalf("initial 790-line read denied: %v", m)
		}
		if err := os.WriteFile(p, makeNumberedLines(850), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mustStat(t, p).ModTime().Add(2e9), mustStat(t, p).ModTime().Add(2e9)); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, conv, p, nil); m["decision"] != "deny" || !strings.Contains(fmt.Sprint(m["reason"]), "compact unified diff") {
			t.Fatalf("850-line page 1 expected diff, got %v", m)
		}
		if m := callRead(t, dbPath, conv, p, map[string]any{"StartLine": 801}); m["decision"] == "deny" {
			t.Fatalf("first StartLine=801 after grow falsely denied: %v", m)
		}
		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		hashes, err := db.Q.SnapshotHashes(identity.SessionID(conv))
		_ = db.Close()
		if err != nil {
			t.Fatal(err)
		}
		probed := transcript.ProbeHotFilesOnDisk([]transcript.HotFile{{Path: "grow.txt", Role: "read"}}, ws, hashes)
		if len(probed) != 1 || probed[0].DiskStatus == transcript.DiskStatusModifiedExternal {
			t.Fatalf("expected ProbeHotFilesOnDisk != MODIFIED_EXTERNALLY, got %+v", probed)
		}
	})
}

func TestReadDedupAntigravityExplicitRangeAndByteCap(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	callRead := func(t *testing.T, dbPath, convID, path string, extraArgs map[string]any) map[string]any {
		t.Helper()
		args := map[string]any{"Path": path}
		for k, v := range extraArgs {
			args[k] = v
		}
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                    dbPath,
				"AGY_DART_READ_DEDUP":                 "1",
				"AGY_DART_READ_DEDUP_MIN_BYTES":       "1",
				"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
				"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
				"AGY_DART_MAX_READ_BYTES":             "65536",
			},
			HomeDir: tmp,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": args,
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	t.Run("explicit_1_1200_allows_801_1200", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "exp1200.db")
		p := filepath.Join(ws, "exp1200.txt")
		if err := os.WriteFile(p, makeNumberedLines(1200), 0o644); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, "conv-exp", p, map[string]any{"StartLine": 1, "EndLine": 1200}); m["decision"] == "deny" {
			t.Fatalf("initial 1..1200 denied: %v", m)
		}
		if m := callRead(t, dbPath, "conv-exp", p, map[string]any{"StartLine": 1, "EndLine": 1200}); m["decision"] != "deny" || !strings.Contains(fmt.Sprint(m["reason"]), "lines 1..800") {
			t.Fatalf("repeat 1..1200 expected dedup lines 1..800, got %v", m)
		}
		if m := callRead(t, dbPath, "conv-exp", p, map[string]any{"StartLine": 801, "EndLine": 1200}); m["decision"] == "deny" {
			t.Fatalf("801..1200 after 1..1200 falsely denied: %v", m)
		}
	})

	t.Run("patch_500_lines_62_5KB_caps_bytes_and_allows_byteOffset", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "patch500.db")
		p := filepath.Join(ws, "big.patch")
		var b bytes.Buffer
		lineBody := strings.Repeat("x", 124) + "\n"
		for i := 0; i < 500; i++ {
			b.WriteString(lineBody)
		}
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, "conv-patch", p, nil); m["decision"] == "deny" {
			t.Fatalf("initial patch read denied: %v", m)
		}
		if m := callRead(t, dbPath, "conv-patch", p, nil); m["decision"] != "deny" || !strings.Contains(fmt.Sprint(m["reason"]), "lines 1..368") {
			t.Fatalf("repeat page 1 expected dedup lines 1..368, got %v", m)
		}
		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		st, err := db.Stats(identity.SessionID("conv-patch"), 0)
		_ = db.Close()
		if err != nil {
			t.Fatal(err)
		}
		// Upstream 0f41520: dedup requests report requestedBytes separately from comparable output TotalRawBytes.
		if st.TotalRawBytes != 0 || st.Breakdown.RequestedBytes != antigravityMaxReadBytes {
			t.Fatalf("byte-truncated patch TotalRawBytes=%d RequestedBytes=%d, want 0 / %d", st.TotalRawBytes, st.Breakdown.RequestedBytes, antigravityMaxReadBytes)
		}
		if m := callRead(t, dbPath, "conv-patch", p, map[string]any{"ByteOffset": 46080}); m["decision"] == "deny" {
			t.Fatalf("ByteOffset=46080 continuation falsely denied: %v", m)
		}
		if m := callRead(t, dbPath, "conv-patch", p, map[string]any{"StartLine": 369}); m["decision"] == "deny" {
			t.Fatalf("StartLine=369 continuation falsely denied: %v", m)
		}
	})

	t.Run("single_line_over_46080_skips_dedup", func(t *testing.T) {
		dbPath := filepath.Join(tmp, "singleline.db")
		p := filepath.Join(ws, "min.js")
		if err := os.WriteFile(p, []byte(strings.Repeat("a", 50000)), 0o644); err != nil {
			t.Fatal(err)
		}
		if m := callRead(t, dbPath, "conv-min", p, nil); m["decision"] == "deny" {
			t.Fatalf("first minified read denied: %v", m)
		}
		if m := callRead(t, dbPath, "conv-min", p, nil); m["decision"] == "deny" {
			t.Fatalf("second minified read falsely denied: %v", m)
		}
	})
}

func TestReadDedupNativeRawBytesUsesDedupEndLine(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ws, "big2400.txt")
	data := makeNumberedLines(2400)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "rawbytes.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                    dbPath,
			"AGY_DART_READ_DEDUP":                 "1",
			"AGY_DART_READ_DEDUP_MIN_BYTES":       "1",
			"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
			"AGY_DART_MAX_READ_BYTES":             "65536",
		},
		HomeDir: tmp,
		CwdDir:  ws,
	}
	call := func() map[string]any {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-raw-2400",
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": map[string]any{"Path": p},
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}
	if m := call(); m["decision"] == "deny" {
		t.Fatalf("initial read denied: %v", m)
	}
	if m := call(); m["decision"] != "deny" {
		t.Fatalf("duplicate read expected deny, got %v", m)
	}
	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st, err := db.Stats(identity.SessionID("conv-raw-2400"), 0)
	if err != nil {
		t.Fatal(err)
	}
	wantRaw := sliceRangeBytes(data, 1, 800)
	// Upstream 0f41520: dedup requests report requestedBytes separately from comparable output TotalRawBytes.
	if st.TotalRawBytes != 0 || st.Breakdown.RequestedBytes != wantRaw {
		t.Fatalf("TotalRawBytes=%d RequestedBytes=%d, want 0 / %d (lines 1..800 only)", st.TotalRawBytes, st.Breakdown.RequestedBytes, wantRaw)
	}
}
