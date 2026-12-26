package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestWordSafeCutAndSplitWordSeamSearch(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "seam.db")
	db, err := Open(pathutil.Abs(dbPath), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Construct an oversized single line (> MaxChunkBytes) where a dense token or
	// CJK 2-char phrase crosses the chunk seam.
	densePrefix := strings.Repeat("A", MaxChunkBytes-3)
	content := densePrefix + "SEAMWORDXYZ" + strings.Repeat("B", 200)
	sess := identity.SessionID("conv-seam")
	var srcID string
	err = db.Update(context.Background(), func(tx *Tx) error {
		ref, iErr := tx.IndexContent(IndexInput{
			SessionID: sess,
			Worktree:  "/repo",
			Kind:      "execution",
			Label:     "seam-test",
			Content:   content,
		})
		srcID = ref.SourceID
		return iErr
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.Search(SearchQuery{
		Queries:   []string{"SEAMWORDXYZ"},
		SourceID:  srcID,
		SessionID: sess,
		Limit:     5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 {
		t.Fatalf("expected splitWordHits to find SEAMWORDXYZ across chunk seam")
	}

	// Verify CJK 2-char term split across oversized line seam is found.
	cjkPrefix := strings.Repeat("x", MaxChunkBytes-3)
	cjkContent := cjkPrefix + "安全边界" + strings.Repeat("y", 100)
	var cjkSrc string
	err = db.Update(context.Background(), func(tx *Tx) error {
		ref, iErr := tx.IndexContent(IndexInput{
			SessionID: sess,
			Worktree:  "/repo",
			Kind:      "execution",
			Label:     "cjk-seam",
			Content:   cjkContent,
		})
		cjkSrc = ref.SourceID
		return iErr
	})
	if err != nil {
		t.Fatal(err)
	}
	cjkRes, err := db.Search(SearchQuery{
		Queries:   []string{"安全"},
		SourceID:  cjkSrc,
		SessionID: sess,
		Limit:     5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cjkRes.Hits) == 0 {
		t.Fatalf("expected CJK seam search to find '安全'")
	}
}

func TestPruneExecutionSnapshotsCapsAtKeep(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "snap.db")
	db, err := Open(pathutil.Abs(dbPath), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sess := identity.SessionID("conv-snap")
	for i := 0; i < 6; i++ {
		err = db.Update(context.Background(), func(tx *Tx) error {
			_, iErr := tx.IndexContent(IndexInput{
				SessionID: sess,
				Kind:      "execution-snapshot",
				Label:     "snap",
				Content:   strings.Repeat("line\n", 10) + string(rune('a'+i)),
			})
			return iErr
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	pruned, err := db.PruneExecutionSnapshots(context.Background(), 3)
	if err != nil || pruned != 3 {
		t.Fatalf("expected 3 pruned snapshots, got pruned=%d err=%v", pruned, err)
	}
}

func TestSplitOversizedLineLargeSingleLinePerfAndExactness(t *testing.T) {
	var sb strings.Builder
	sb.WriteByte('{')
	for i := 0; sb.Len() < 2_600_000; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `"item_%d":"payload_value_%d_abcdefghij"`, i, i)
	}
	sb.WriteByte('}')
	line := sb.String()

	start := time.Now()
	parts := splitOversizedLine(line, MaxChunkBytes)
	elapsed := time.Since(start)

	if len(parts) < 500 {
		t.Fatalf("expected many chunks for %d-byte line, got %d", len(line), len(parts))
	}
	if got := strings.Join(parts, ""); got != line {
		t.Fatalf("reconstructed line differs: len got=%d want=%d", len(got), len(line))
	}
	if elapsed > 20*time.Millisecond {
		t.Fatalf("splitOversizedLine took %v (> 20ms) on %d-byte line", elapsed, len(line))
	}
	allocs := testing.AllocsPerRun(3, func() {
		_ = splitOversizedLine(line, MaxChunkBytes)
	})
	if allocs > 25 {
		t.Fatalf("splitOversizedLine allocated %.1f times (> 25) on %d-byte line", allocs, len(line))
	}
}

func TestChunkJSONArrayItemsMatchesMarshalIndent(t *testing.T) {
	rawItems := []string{
		`{"id":1,"msg":"hello <world> & friends"}`,
		`[1,2,{"nested":"value"}]`,
		`"plain string\nwith newline"`,
		`null`,
		`12345.67`,
		`{"a":"` + strings.Repeat("x", 1800) + `"}`,
		`{"b":"` + strings.Repeat("y", 1800) + `"}`,
		`{"c":true,"d":false}`,
	}
	arr := make([]json.RawMessage, len(rawItems))
	for i, s := range rawItems {
		arr[i] = json.RawMessage(s)
	}

	got := chunkJSONArrayItems(arr, 1, MaxChunkBytes)

	var want []Chunk
	var batch []json.RawMessage
	startIdx := 0
	for i, el := range arr {
		batch = append(batch, el)
		b, _ := json.MarshalIndent(batch, "", "  ")
		if len(b) >= MaxChunkBytes/2 || i == len(arr)-1 {
			want = append(want, Chunk{
				Scope:     fmt.Sprintf("items [%d..%d]", startIdx, i),
				Body:      string(b),
				StartLine: 1,
				EndLine:   1,
			})
			batch = nil
			startIdx = i + 1
		}
	}

	if len(got) != len(want) {
		t.Fatalf("chunk count mismatch: got=%d want=%d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chunk[%d] mismatch:\ngot:  %+v\nwant: %+v", i, got[i], want[i])
		}
	}
}
