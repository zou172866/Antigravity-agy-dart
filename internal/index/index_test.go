package index

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
)

func absPath(t *testing.T, p string) pathutil.Abs {
	t.Helper()
	a, err := pathutil.Resolve("", p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPoolLRUEvictionAndSnapshotRoundTrip(t *testing.T) {
	pool := NewPool(2, 48*1024*1024)
	mk := func(name string) pathutil.Abs {
		d := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.js"), []byte("export const tok_"+name+" = 1;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return absPath(t, d)
	}
	d1, d2, d3 := mk("one"), mk("two"), mk("three")
	if _, err := pool.GetOrBuild(d1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.GetOrBuild(d2); err != nil {
		t.Fatal(err)
	}
	if pool.Get(d1) == nil {
		t.Fatal("d1 missing")
	}
	if _, err := pool.GetOrBuild(d3); err != nil {
		t.Fatal(err)
	}
	if pool.Get(d1) == nil || pool.Get(d3) == nil || pool.Get(d2) != nil {
		t.Fatalf("LRU eviction failed: d1=%v d2=%v d3=%v", pool.Get(d1) != nil, pool.Get(d2) != nil, pool.Get(d3) != nil)
	}

	badSnap := filepath.Join(t.TempDir(), "bad.snap")
	if err := os.WriteFile(badSnap, []byte("BADMAGIC1234"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(badSnap, d1, DefaultFullBudgetBytes); err == nil {
		t.Fatal("expected error on corrupt snapshot magic")
	}

	goodSnap := filepath.Join(t.TempDir(), "good.snap")
	if err := pool.Get(d1).SaveSnapshot(goodSnap); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(goodSnap, d3, DefaultFullBudgetBytes); err == nil {
		t.Fatal("expected error on snapshot root mismatch")
	}

	restored, err := LoadSnapshot(goodSnap, d1, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatalf("LoadSnapshot round-trip failed: %v", err)
	}
	if restored.Mode() != ModeTrigramOnly {
		t.Fatalf("expected trigram-only mode on snapshot restore, got %q", restored.Mode())
	}
	cands, ok := restored.LookupCandidates("tok_one", true)
	if !ok || len(cands) != 1 {
		t.Fatalf("expected 1 candidate on restored snapshot, got ok=%v cands=%v", ok, cands)
	}
	rec, data, fresh := restored.ReadFreshContent(int(cands[0]))
	if !fresh || rec.RelPosix != "a.js" || !strings.Contains(string(data), "tok_one") {
		t.Fatalf("ReadFreshContent failed on restored snapshot: fresh=%v rec=%+v", fresh, rec)
	}

	asciiOnlySnap := filepath.Join(t.TempDir(), "ascii.snap")
	dirMixed := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirMixed, "ascii.txt"), []byte("plain ascii content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirMixed, "kelvin.txt"), []byte("\u212aelvin sign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirMixed, "utf8.txt"), []byte("kelvin café\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wsMixed, err := BuildWorkspace(absPath(t, dirMixed), DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsMixed.SaveSnapshot(asciiOnlySnap); err != nil {
		t.Fatal(err)
	}
	restoredMixed, err := LoadSnapshot(asciiOnlySnap, absPath(t, dirMixed), DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	snaps := restoredMixed.FilesSnapshot()
	if len(snaps) != 3 || snaps[0].HasNonASCII || !snaps[1].HasNonASCII || !snaps[2].HasNonASCII {
		t.Fatalf("unexpected HasNonASCII flags after snapshot restore: %+v", snaps)
	}
	ciCands, ciOK := restoredMixed.LookupCandidates("unmatched_trigram", false)
	if !ciOK || len(ciCands) != 1 || snaps[ciCands[0]].RelPosix != "kelvin.txt" {
		t.Fatalf("expected only kelvin.txt as ASCII-fold fallback candidate, got ok=%v cands=%v", ciOK, ciCands)
	}
}

func TestPoolGetOrBuildSingleflight(t *testing.T) {
	pool := NewPool(4, 48*1024*1024)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "s.js"), []byte("export const sf = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := absPath(t, dir)
	const n = 8
	results := make(chan *Workspace, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			ws, err := pool.GetOrBuild(root)
			if err != nil {
				errs <- err
				return
			}
			results <- ws
		}()
	}
	var first *Workspace
	for i := 0; i < n; i++ {
		select {
		case err := <-errs:
			t.Fatalf("GetOrBuild error: %v", err)
		case ws := <-results:
			if ws == nil {
				t.Fatal("nil workspace")
			}
			if first == nil {
				first = ws
			} else if ws != first {
				t.Fatal("concurrent GetOrBuild did not coalesce onto singleflight workspace")
			}
		}
	}
}

func TestPoolInvalidateQueuedDuringInflightBuild(t *testing.T) {
	pool := NewPool(4, 48*1024*1024)
	dir := t.TempDir()
	for i := 0; i < 300; i++ {
		sub := filepath.Join(dir, "d"+string(rune('0'+(i%10))))
		_ = os.MkdirAll(sub, 0o755)
		p := filepath.Join(sub, "file_"+string(rune('a'+(i/26)%26))+string(rune('a'+i%26))+".js")
		if err := os.WriteFile(p, []byte("export const filler = 1;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := absPath(t, dir)
	pool.Warm(root)
	created := absPath(t, filepath.Join(dir, "created_mid_build.js"))
	if err := os.WriteFile(string(created), []byte("export const MidBuildSentinelToken = 777;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pool.Invalidate(root, []pathutil.Abs{created}); err != nil {
		t.Fatal(err)
	}
	ws, err := pool.GetOrBuild(root)
	if err != nil || ws == nil {
		t.Fatalf("GetOrBuild failed: %v", err)
	}
	cands, ok := ws.LookupCandidates("MidBuildSentinelToken", true)
	if !ok || len(cands) != 1 {
		t.Fatalf("created file invalidated mid-build was dropped: ok=%v cands=%v", ok, cands)
	}
}

func TestFullVsTrigramOnlyTieringAndEnvBudget(t *testing.T) {
	dir := t.TempDir()
	payload := strings.Repeat("alpha beta gamma delta\n", 100)
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	root := absPath(t, dir)

	wsFull, err := BuildWorkspace(root, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if wsFull.Mode() != ModeFull {
		t.Fatalf("expected ModeFull, got %q", wsFull.Mode())
	}
	if snaps := wsFull.FilesSnapshot(); len(snaps) != 1 || snaps[0].Content == nil {
		t.Fatalf("expected cached content in ModeFull")
	}

	wsTri, err := BuildWorkspace(root, 512)
	if err != nil {
		t.Fatal(err)
	}
	if wsTri.Mode() != ModeTrigramOnly {
		t.Fatalf("expected ModeTrigramOnly, got %q", wsTri.Mode())
	}
	if snaps := wsTri.FilesSnapshot(); len(snaps) != 1 || snaps[0].Content != nil {
		t.Fatalf("expected nil Content in ModeTrigramOnly")
	}
	_, data, ok := wsTri.ReadFreshContent(0)
	if !ok || len(data) != len(payload) {
		t.Fatalf("ReadFreshContent in ModeTrigramOnly failed: ok=%v len=%d", ok, len(data))
	}

	t.Setenv("AGY_FAST_FULL_BUDGET_MIB", "2")
	if got := DefaultBudgetFromEnv(); got != 2*1024*1024 {
		t.Fatalf("DefaultBudgetFromEnv() = %d, want %d", got, 2*1024*1024)
	}
}

func TestIgnoreFileInvalidationReloadsMatcherAndRebuilds(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "gen")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc keepToken() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "out.go"), []byte("package gen\nfunc ignoredLaterToken() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pool := NewPool(4, 48*1024*1024)
	root := absPath(t, dir)
	ws, err := pool.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("gen/out.go"); !ok {
		t.Fatal("expected gen/out.go to be indexed initially")
	}

	gi := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(gi, []byte("gen/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pool.Invalidate(root, []pathutil.Abs{absPath(t, gi)}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("gen/out.go"); ok {
		t.Fatal("expected gen/out.go to be excluded after .gitignore invalidation")
	}
	if _, ok := ws.LookupByRel("main.go"); !ok {
		t.Fatal("expected main.go to remain indexed")
	}
}

func TestUnicodeFoldingLookupCandidates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "uni.txt"), []byte("var \u212aelvin = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("var plain = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := BuildWorkspace(absPath(t, dir), 48*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	cands, ok := ws.LookupCandidates("kelvin", false)
	if !ok {
		t.Fatal("expected candidate lookup to succeed")
	}
	foundUni := false
	for _, fid := range cands {
		rec, _, _ := ws.ReadFreshContent(int(fid))
		if rec.RelPosix == "uni.txt" {
			foundUni = true
		}
	}
	if !foundUni {
		t.Fatal("expected non-ASCII file to be included in case-insensitive ASCII candidate set")
	}
}

func TestSyncSkipsUnchangedBinaries(t *testing.T) {
	dir := t.TempDir()
	binPayload := []byte{0x00, 0x01, 0x02, 0x03, 0x7f, 0x45, 0x4c, 0x46, 0x00, 0xff, 0xfe, 0x00, 0x10, 0x20, 0x30, 0x40}
	for i := 0; i < 3000; i++ {
		name := fmt.Sprintf("bin_%04d.bin", i)
		if err := os.WriteFile(filepath.Join(dir, name), binPayload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("txt_%02d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(fmt.Sprintf("hello text %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	root := absPath(t, dir)
	t0 := time.Now()
	ws, err := BuildWorkspace(root, DefaultFullBudgetBytes)
	buildDur := time.Since(t0)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 1 {
		t.Fatalf("expected initial generation 1, got %d", ws.Generation())
	}

	t1 := time.Now()
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	sync1Dur := time.Since(t1)
	if ws.Generation() != 1 {
		t.Fatalf("expected generation to stay 1 after no-op Sync, got %d", ws.Generation())
	}

	t2 := time.Now()
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	sync2Dur := time.Since(t2)
	if ws.Generation() != 1 {
		t.Fatalf("expected generation to stay 1 after second no-op Sync, got %d", ws.Generation())
	}
	t.Logf("build=%v sync1=%v sync2=%v", buildDur, sync1Dur, sync2Dur)
	if sync2Dur >= buildDur {
		t.Fatalf("expected Sync (%v) to be faster than BuildWorkspace (%v)", sync2Dur, buildDur)
	}

	targetBin := filepath.Join(dir, "bin_0000.bin")
	if err := os.WriteFile(targetBin, []byte("converted text CONVERTED_BIN_TOKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 2 {
		t.Fatalf("expected generation 2 after binary-to-text conversion, got %d", ws.Generation())
	}
	if _, ok := ws.LookupByRel("bin_0000.bin"); !ok {
		t.Fatal("expected converted bin_0000.bin to be indexed")
	}
	cands, ok := ws.LookupCandidates("CONVERTED_BIN_TOKEN", true)
	if !ok || len(cands) != 1 {
		t.Fatalf("expected 1 candidate for CONVERTED_BIN_TOKEN, got ok=%v cands=%v", ok, cands)
	}

	if err := os.Remove(filepath.Join(dir, "bin_0001.bin")); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 3 {
		t.Fatalf("expected generation 3 after deleting skipped binary, got %d", ws.Generation())
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 3 {
		t.Fatalf("expected generation to remain 3, got %d", ws.Generation())
	}
}

func TestWorkspaceIDMonotonicAcrossRebuildsAndSnapshots(t *testing.T) {
	pool := NewPool(1, 48*1024*1024)
	mk := func(name string) pathutil.Abs {
		d := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte("hello "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return absPath(t, d)
	}

	d1 := mk("first")
	d2 := mk("second")

	ws1, err := pool.GetOrBuild(d1)
	if err != nil {
		t.Fatal(err)
	}
	if ws1.ID() == 0 || ws1.Generation() != 1 || pool.Revision(d1) != 1 {
		t.Fatalf("unexpected initial ws1 identity: id=%d gen=%d rev=%d", ws1.ID(), ws1.Generation(), pool.Revision(d1))
	}

	ws2, err := pool.GetOrBuild(d2)
	if err != nil {
		t.Fatal(err)
	}
	if ws2.ID() <= ws1.ID() {
		t.Fatalf("expected strictly increasing ID: ws2.ID()=%d <= ws1.ID()=%d", ws2.ID(), ws1.ID())
	}
	if pool.Get(d1) != nil {
		t.Fatal("expected d1 to be evicted from 1-slot pool")
	}
	if pool.Revision(d1) != 2 {
		t.Fatalf("expected d1 revision 2 after eviction, got %d", pool.Revision(d1))
	}

	ws1Rebuilt, err := pool.GetOrBuild(d1)
	if err != nil {
		t.Fatal(err)
	}
	if ws1Rebuilt.ID() <= ws2.ID() || ws1Rebuilt.Generation() != 1 || pool.Revision(d1) != 3 {
		t.Fatalf("expected fresh monotonic ID, generation=1, rev=3 after rebuild: id=%d (ws2=%d) gen=%d rev=%d", ws1Rebuilt.ID(), ws2.ID(), ws1Rebuilt.Generation(), pool.Revision(d1))
	}

	snapPath := filepath.Join(t.TempDir(), "ws.snap")
	if err := ws1Rebuilt.SaveSnapshot(snapPath); err != nil {
		t.Fatal(err)
	}
	restored, err := LoadSnapshot(snapPath, d1, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID() <= ws1Rebuilt.ID() {
		t.Fatalf("expected snapshot workspace to receive fresh monotonic ID: restored=%d <= rebuilt=%d", restored.ID(), ws1Rebuilt.ID())
	}
}

func writeSyntheticLegacySnapshot(t *testing.T, filePath, magic string, ws *Workspace) {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString(magic)
	writeStr := func(s string) {
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(s)))
		buf.WriteString(s)
	}
	writeStr(string(ws.root))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(ws.files)))
	for _, rec := range ws.files {
		writeStr(rec.RelPosix)
		_ = binary.Write(&buf, binary.LittleEndian, uint64(rec.Size))
		_ = binary.Write(&buf, binary.LittleEndian, uint64(rec.ModTime))
		var flags uint8
		if rec.HasNonASCII {
			flags = 1
		}
		buf.WriteByte(flags)
	}
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(ws.postings)))
	if magic == snapshotMagic {
		var total uint64
		for _, fids := range ws.postings {
			total += uint64(len(fids))
		}
		_ = binary.Write(&buf, binary.LittleEndian, total)
	}
	for tri, fids := range ws.postings {
		_ = binary.Write(&buf, binary.LittleEndian, tri)
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(fids)))
		for _, fid := range fids {
			_ = binary.Write(&buf, binary.LittleEndian, fid)
		}
	}
	if magic == snapshotMagic {
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(ws.skippedBinary)))
		for rel, sk := range ws.skippedBinary {
			writeStr(rel)
			_ = binary.Write(&buf, binary.LittleEndian, uint64(sk.size))
			_ = binary.Write(&buf, binary.LittleEndian, uint64(sk.modTime))
		}
	}
	if err := os.WriteFile(filePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotV4RoundTripLegacyAndCorruptionFallback(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 40; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("pkg%d", i%5))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		content := fmt.Sprintf("package p%d\nconst SharedToken = %d\nconst Unique_%02d = \"value\"\n", i%5, i, i)
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f_%02d.go", i)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "kelvin.txt"), []byte("\u212aelvin temp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dotted.txt"), []byte("\u0130stanbul\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "longs.txt"), []byte("\u017felect\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cjk.txt"), []byte("中文註解 hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0x00, 0x01, 0x02, 0x03, 0xff, 0x00, 0x05}, 0o644); err != nil {
		t.Fatal(err)
	}
	root := absPath(t, dir)
	ws, err := BuildWorkspace(root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}

	snapDir := t.TempDir()
	snapPath := filepath.Join(snapDir, "v4.agyfst")
	if err := ws.SaveSnapshot(snapPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < len(snapshotMagicV4) || string(raw[:len(snapshotMagicV4)]) != snapshotMagicV4 {
		t.Fatalf("expected AGYFST04 header, got %q", raw[:min(len(raw), 8)])
	}
	if err := ws.saveSnapshotWithLimit(filepath.Join(snapDir, "tiny.agyfst"), 16); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("expected ErrSnapshotTooLarge, got %v", err)
	}

	restored, err := LoadSnapshot(snapPath, root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatalf("LoadSnapshot V4 failed: %v", err)
	}
	if !slices.Equal(restored.asciiFoldFids, ws.asciiFoldFids) || !slices.Equal(restored.nonASCIIFids, ws.nonASCIIFids) {
		t.Fatalf("fold sets mismatch: got asciiFold=%v nonASCII=%v want asciiFold=%v nonASCII=%v",
			restored.asciiFoldFids, restored.nonASCIIFids, ws.asciiFoldFids, ws.nonASCIIFids)
	}
	if len(restored.skippedBinary) != len(ws.skippedBinary) {
		t.Fatalf("skippedBinary count mismatch: got %d want %d", len(restored.skippedBinary), len(ws.skippedBinary))
	}
	for _, needle := range []string{"SharedToken", "Unique_17", "kelvin"} {
		want, wantOK := ws.LookupCandidates(needle, false)
		got, gotOK := restored.LookupCandidates(needle, false)
		if gotOK != wantOK || !slices.Equal(got, want) {
			t.Fatalf("candidate mismatch for %q: got (%v,%v) want (%v,%v)", needle, gotOK, got, wantOK, want)
		}
	}

	corruptCRC := append([]byte(nil), raw...)
	corruptCRC[len(corruptCRC)-1] ^= 0xff
	corruptPath := filepath.Join(snapDir, "crc.agyfst")
	if err := os.WriteFile(corruptPath, corruptCRC, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(corruptPath, root, DefaultFullBudgetBytes); err == nil {
		t.Fatal("expected CRC mismatch error")
	}

	truncPath := filepath.Join(snapDir, "trunc.agyfst")
	if err := os.WriteFile(truncPath, raw[:len(raw)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(truncPath, root, DefaultFullBudgetBytes); err == nil {
		t.Fatal("expected error on truncated AGYFST04 snapshot")
	}

	for _, magic := range []string{snapshotMagicV2, snapshotMagic} {
		legPath := filepath.Join(snapDir, magic+".agyfst")
		writeSyntheticLegacySnapshot(t, legPath, magic, ws)
		if !isLegacySnapshotFile(legPath) {
			t.Fatalf("expected %s to be detected as legacy", magic)
		}
		legWS, err := LoadSnapshot(legPath, root, DefaultFullBudgetBytes)
		if err != nil {
			t.Fatalf("LoadSnapshot legacy %s failed: %v", magic, err)
		}
		got, ok := legWS.LookupCandidates("Unique_23", true)
		if !ok || len(got) != 1 {
			t.Fatalf("legacy %s lookup failed: ok=%v got=%v", magic, ok, got)
		}
		if magic == snapshotMagic && len(legWS.skippedBinary) != len(ws.skippedBinary) {
			t.Fatalf("legacy V3 skippedBinary mismatch: got %d want %d", len(legWS.skippedBinary), len(ws.skippedBinary))
		}
	}

	emptyDir := t.TempDir()
	emptyRoot := absPath(t, emptyDir)
	emptyWS, err := BuildWorkspace(emptyRoot, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	emptySnap := filepath.Join(snapDir, "empty.agyfst")
	if err := emptyWS.SaveSnapshot(emptySnap); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(emptySnap, emptyRoot, DefaultFullBudgetBytes); err != nil {
		t.Fatalf("empty workspace snapshot round-trip failed: %v", err)
	}

	poolSnapDir := t.TempDir()
	key := NormalizeRoot(root)
	targetSnap := snapshotPathForKey(poolSnapDir, key)
	if err := os.WriteFile(targetSnap, []byte("AGYFST04corruptpayload"), 0o644); err != nil {
		t.Fatal(err)
	}
	pool := NewPool(2, DefaultFullBudgetBytes)
	pool.SetSnapshotDir(poolSnapDir)
	t.Cleanup(pool.Close)
	rebuilt, err := pool.GetOrBuild(root)
	if err != nil || rebuilt == nil {
		t.Fatalf("pool failed to fall back on corrupt snapshot: %v", err)
	}
	if cands, ok := rebuilt.LookupCandidates("Unique_05", true); !ok || len(cands) != 1 {
		t.Fatalf("fallback workspace missing Unique_05: ok=%v cands=%v", ok, cands)
	}
	deadline := time.Now().Add(3 * time.Second)
	var healed bool
	for time.Now().Before(deadline) {
		if wsHealed, loadErr := LoadSnapshot(targetSnap, root, DefaultFullBudgetBytes); loadErr == nil && wsHealed != nil {
			healed = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !healed {
		t.Fatalf("expected background snapshot rewrite to replace corrupt %s", targetSnap)
	}
}

func TestIntersectSortedGallopingAndFastTrigrams(t *testing.T) {
	naiveIntersect := func(a, b []uint32) []uint32 {
		set := make(map[uint32]bool, len(b))
		for _, v := range b {
			set[v] = true
		}
		var out []uint32
		for _, v := range a {
			if set[v] {
				out = append(out, v)
			}
		}
		return out
	}

	var large []uint32
	for i := uint32(0); i < 5000; i++ {
		large = append(large, i*3)
	}
	cases := []struct {
		name string
		a, b []uint32
	}{
		{"both_empty", nil, nil},
		{"a_empty", nil, []uint32{1, 2, 3}},
		{"b_empty", []uint32{1, 2, 3}, nil},
		{"linear_overlap", []uint32{1, 3, 5, 7}, []uint32{2, 3, 6, 7}},
		{"gallop_disjoint", []uint32{1, 2, 4, 5}, large},
		{"gallop_hits", []uint32{0, 15, 300, 301, 4500, 14997, 20000}, large},
		{"gallop_single_hit", []uint32{9999}, large},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aCopy := append([]uint32(nil), tc.a...)
			want := naiveIntersect(tc.a, tc.b)
			got := intersectSorted(aCopy, tc.b)
			if !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}

	inputs := [][]byte{
		[]byte(""),
		[]byte("ab"),
		[]byte("AbCdEfAbCdEf"),
		[]byte("Hello \u212aelvin 世界 café\r\nHELLO\n"),
	}
	tb := &trigramBitset{dirty: make([]uint32, 0, 64)}
	seenFast := make(map[uint32]int)
	seenRef := make(map[uint32]int)
	for i, in := range inputs {
		dstFast := make(map[uint32][]uint32)
		dstRef := make(map[uint32][]uint32)
		extractFileTrigramsFast(in, tb, seenFast, i+1, dstFast, uint32(i))
		extractFileTrigrams(in, seenRef, i+1, dstRef, uint32(i))
		if len(dstFast) != len(dstRef) {
			t.Fatalf("input %d trigram count mismatch: got %d want %d", i, len(dstFast), len(dstRef))
		}
		for tri, refFids := range dstRef {
			if !slices.Equal(dstFast[tri], refFids) {
				t.Fatalf("input %d tri %x mismatch: got %v want %v", i, tri, dstFast[tri], refFids)
			}
		}
	}
}

func TestPoolWaitBriefSnapshotGated(t *testing.T) {
	t.Run("no_snapshot_returns_immediately_even_during_slow_build", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc ColdToken() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		confirmed, err := pathutil.ConfirmRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		snapDir := t.TempDir()
		pool := NewPool(2, DefaultFullBudgetBytes)
		pool.SetSnapshotDir(snapDir)
		t.Cleanup(pool.Close)

		key := NormalizeRoot(confirmed.Real())
		slowFlight := &buildFlight{done: make(chan struct{})}
		pool.mu.Lock()
		pool.inflight[key] = slowFlight
		pool.mu.Unlock()
		defer close(slowFlight.done)

		start := time.Now()
		got := pool.WaitBrief(confirmed, 150*time.Millisecond)
		elapsed := time.Since(start)
		if got != nil {
			t.Fatalf("expected nil when no snapshot exists on disk, got %v", got)
		}
		if elapsed >= 5*time.Millisecond {
			t.Fatalf("WaitBrief blocked on cold build with no snapshot: elapsed=%v (>= 5ms)", elapsed)
		}
	})

	t.Run("valid_snapshot_waits_and_returns_workspace", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "warm.go"), []byte("package warm\nconst WarmSnapshotSentinel = 42\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		confirmed, err := pathutil.ConfirmRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		ws, err := BuildWorkspace(confirmed.Real(), DefaultFullBudgetBytes)
		if err != nil {
			t.Fatal(err)
		}
		snapDir := t.TempDir()
		snapPath := snapshotPathForKey(snapDir, NormalizeRoot(confirmed.Real()))
		if err := ws.SaveSnapshot(snapPath); err != nil {
			t.Fatal(err)
		}

		pool := NewPool(2, DefaultFullBudgetBytes)
		pool.SetSnapshotDir(snapDir)
		t.Cleanup(pool.Close)

		got := pool.WaitBrief(confirmed, 500*time.Millisecond)
		if got == nil {
			t.Fatal("expected WaitBrief to wait for snapshot reload and return ready workspace")
		}
		cands, ok := got.LookupCandidates("WarmSnapshotSentinel", true)
		if !ok || len(cands) != 1 {
			t.Fatalf("reloaded workspace missing WarmSnapshotSentinel: ok=%v cands=%v", ok, cands)
		}

		start := time.Now()
		gotWarm := pool.WaitBrief(confirmed, 150*time.Millisecond)
		if gotWarm != got || time.Since(start) >= 5*time.Millisecond {
			t.Fatalf("expected immediate warm hit from WaitBrief: same=%v elapsed=%v", gotWarm == got, time.Since(start))
		}
	})

	t.Run("empty_snapshot_dir_returns_nil_without_blocking", func(t *testing.T) {
		dir := t.TempDir()
		confirmed, err := pathutil.ConfirmRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		pool := NewPool(2, DefaultFullBudgetBytes)
		if got := pool.WaitBrief(confirmed, 150*time.Millisecond); got != nil {
			t.Fatalf("expected nil with no snapshotDir configured, got %v", got)
		}
	})
}

func TestSnapshotV4DetectsIdenticalStatWriteAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	testFile := filepath.Join(dir, "test.txt")
	const (
		firstContent = "firstword"
		otherContent = "otherword"
	)
	if len(firstContent) != len(otherContent) {
		t.Fatalf("test contents must have equal length: %d vs %d", len(firstContent), len(otherContent))
	}
	if err := os.WriteFile(testFile, []byte(firstContent), 0o644); err != nil {
		t.Fatal(err)
	}
	origInfo, err := os.Stat(testFile)
	if err != nil {
		t.Fatal(err)
	}

	root := absPath(t, dir)
	snapDir := t.TempDir()

	pool1 := NewPool(2, DefaultFullBudgetBytes)
	pool1.SetSnapshotDir(snapDir)
	ws1, err := pool1.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if cands, ok := ws1.LookupCandidates(firstContent, true); !ok || len(cands) != 1 {
		t.Fatalf("initial build missing %q: ok=%v cands=%v", firstContent, ok, cands)
	}
	pool1.Close()

	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(testFile, []byte(otherContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(testFile, origInfo.ModTime(), origInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(testFile)
	if err != nil {
		t.Fatal(err)
	}
	if afterInfo.Size() != origInfo.Size() || !afterInfo.ModTime().Equal(origInfo.ModTime()) {
		t.Fatalf("expected identical size/mtime: orig=(%d,%v) after=(%d,%v)",
			origInfo.Size(), origInfo.ModTime(), afterInfo.Size(), afterInfo.ModTime())
	}

	pool2 := NewPool(2, DefaultFullBudgetBytes)
	pool2.SetSnapshotDir(snapDir)
	ws2, err := pool2.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	cands2, ok2 := ws2.LookupCandidates(otherContent, true)
	if !ok2 || len(cands2) != 1 {
		pool2.Close()
		t.Fatalf("1st restart missed identical-stat overwrite %q: ok=%v cands=%v gen=%d", otherContent, ok2, cands2, ws2.Generation())
	}
	rec2, data2, fresh2 := ws2.ReadFreshContent(int(cands2[0]))
	if !fresh2 || rec2.RelPosix != "test.txt" || string(data2) != otherContent {
		pool2.Close()
		t.Fatalf("1st restart ReadFreshContent mismatch: fresh=%v rec=%+v data=%q", fresh2, rec2, string(data2))
	}
	if ws2.Generation() <= 1 {
		pool2.Close()
		t.Fatalf("expected 1st restart reconciliation to bump generation > 1, got %d", ws2.Generation())
	}
	pool2.Close()

	pool3 := NewPool(2, DefaultFullBudgetBytes)
	pool3.SetSnapshotDir(snapDir)
	ws3, err := pool3.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	defer pool3.Close()
	cands3, ok3 := ws3.LookupCandidates(otherContent, true)
	if !ok3 || len(cands3) != 1 {
		t.Fatalf("2nd restart missed %q: ok=%v cands=%v gen=%d", otherContent, ok3, cands3, ws3.Generation())
	}
	rec3, data3, fresh3 := ws3.ReadFreshContent(int(cands3[0]))
	if !fresh3 || rec3.RelPosix != "test.txt" || string(data3) != otherContent {
		t.Fatalf("2nd restart ReadFreshContent mismatch: fresh=%v rec=%+v data=%q", fresh3, rec3, string(data3))
	}
	if ws3.Generation() != 1 {
		t.Fatalf("expected 2nd restart to load reconciled snapshot cleanly (gen=1), got %d", ws3.Generation())
	}
}

func TestWarmSyncRebuildsMatcherOnExternalGitignore(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("secondword"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "nested.txt"), []byte("thirdword"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := BuildWorkspace(absPath(t, dir), DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("test.txt"); !ok {
		t.Fatal("expected test.txt indexed initially")
	}
	if _, ok := ws.LookupByRel("sub/nested.txt"); !ok {
		t.Fatal("expected sub/nested.txt indexed initially")
	}

	gi := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(gi, []byte("test.txt\nsub/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("test.txt"); ok {
		t.Fatal("expected test.txt removed after external .gitignore creation")
	}
	if _, ok := ws.LookupByRel("sub/nested.txt"); ok {
		t.Fatal("expected sub/nested.txt removed after external .gitignore creation")
	}
	if cands, ok := ws.LookupCandidates("secondword", true); !ok || len(cands) != 0 {
		t.Fatalf("expected no candidates for secondword after .gitignore creation, got ok=%v cands=%v", ok, cands)
	}
	if cands, ok := ws.LookupCandidates("thirdword", true); !ok || len(cands) != 0 {
		t.Fatalf("expected no candidates for thirdword after .gitignore creation, got ok=%v cands=%v", ok, cands)
	}

	if err := os.Remove(gi); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("test.txt"); !ok {
		t.Fatal("expected test.txt re-indexed after external .gitignore deletion")
	}
	if _, ok := ws.LookupByRel("sub/nested.txt"); !ok {
		t.Fatal("expected sub/nested.txt re-indexed after external .gitignore deletion")
	}
	if cands, ok := ws.LookupCandidates("secondword", true); !ok || len(cands) != 1 {
		t.Fatalf("expected 1 candidate for secondword after .gitignore deletion, got ok=%v cands=%v", ok, cands)
	}
	if cands, ok := ws.LookupCandidates("thirdword", true); !ok || len(cands) != 1 {
		t.Fatalf("expected 1 candidate for thirdword after .gitignore deletion, got ok=%v cands=%v", ok, cands)
	}
}

func stripCT01FromSnapshotV4(t *testing.T, snapPath string) {
	t.Helper()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	pos := len(snapshotMagicV4)
	rootLen := binary.LittleEndian.Uint32(raw[pos:])
	pos += 4 + int(rootLen) + 4
	header := raw[:pos]
	body := raw[pos:]

	bpos := 0
	for i := 0; i < 4; i++ {
		if _, err := readUvarint(body, &bpos); err != nil {
			t.Fatal(err)
		}
	}
	metaLenPos := bpos
	metaCompLen, err := readUvarint(body, &bpos)
	if err != nil {
		t.Fatal(err)
	}
	metaComp := body[bpos : bpos+int(metaCompLen)]
	bicStream := body[bpos+int(metaCompLen):]

	fr := flate.NewReader(bytes.NewReader(metaComp))
	metaRaw, err := io.ReadAll(fr)
	_ = fr.Close()
	if err != nil {
		t.Fatal(err)
	}
	idx := bytes.LastIndex(metaRaw, []byte(snapshotChangeTimeID))
	if idx < 0 {
		t.Fatalf("expected %s block in snapshot metadata", snapshotChangeTimeID)
	}
	stripped := metaRaw[:idx]
	var metaBuf bytes.Buffer
	fw, err := flate.NewWriter(&metaBuf, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(stripped); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	newMetaComp := metaBuf.Bytes()

	newBody := make([]byte, 0, metaLenPos+10+len(newMetaComp)+len(bicStream))
	newBody = append(newBody, body[:metaLenPos]...)
	newBody = appendUvarint(newBody, uint64(len(newMetaComp)))
	newBody = append(newBody, newMetaComp...)
	newBody = append(newBody, bicStream...)

	out := make([]byte, len(header)+len(newBody))
	copy(out, header)
	binary.LittleEndian.PutUint32(out[len(header)-4:], crc32.ChecksumIEEE(newBody))
	copy(out[len(header):], newBody)
	if err := os.WriteFile(snapPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPoolDiscardsPreCT01SnapshotWithIdenticalStatWrite(t *testing.T) {
	dir := t.TempDir()
	testFile := filepath.Join(dir, "test.txt")
	const (
		firstContent = "firstword"
		otherContent = "otherword"
	)
	if err := os.WriteFile(testFile, []byte(firstContent), 0o644); err != nil {
		t.Fatal(err)
	}
	origInfo, err := os.Stat(testFile)
	if err != nil {
		t.Fatal(err)
	}

	root := absPath(t, dir)
	snapDir := t.TempDir()
	snapPath := snapshotPathForKey(snapDir, NormalizeRoot(root))

	wsInit, err := BuildWorkspace(root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsInit.SaveSnapshot(snapPath); err != nil {
		t.Fatal(err)
	}
	stripCT01FromSnapshotV4(t, snapPath)

	direct, err := LoadSnapshot(snapPath, root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatalf("LoadSnapshot must stay backward-compatible for pre-CT01 AGYFST04: %v", err)
	}
	if direct.hasSnapChangeTime() {
		t.Fatal("expected stripped pre-CT01 snapshot to report hasSnapChangeTime=false")
	}

	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(testFile, []byte(otherContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(testFile, origInfo.ModTime(), origInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(testFile)
	if err != nil {
		t.Fatal(err)
	}
	if afterInfo.Size() != origInfo.Size() || !afterInfo.ModTime().Equal(origInfo.ModTime()) {
		t.Fatalf("expected identical size/mtime: orig=(%d,%v) after=(%d,%v)",
			origInfo.Size(), origInfo.ModTime(), afterInfo.Size(), afterInfo.ModTime())
	}

	pool1 := NewPool(2, DefaultFullBudgetBytes)
	pool1.SetSnapshotDir(snapDir)
	ws1, err := pool1.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if ws1.Mode() != ModeFull {
		pool1.Close()
		t.Fatalf("expected pool to discard pre-CT01 snapshot and run BuildWorkspace (ModeFull), got %q", ws1.Mode())
	}
	if cands, ok := ws1.LookupCandidates(otherContent, true); !ok || len(cands) != 1 {
		pool1.Close()
		t.Fatalf("expected %q indexed after pre-CT01 migration, got ok=%v cands=%v", otherContent, ok, cands)
	}
	if cands, ok := ws1.LookupCandidates(firstContent, true); !ok || len(cands) != 0 {
		pool1.Close()
		t.Fatalf("expected stale %q absent after pre-CT01 rebuild, got ok=%v cands=%v", firstContent, ok, cands)
	}
	pool1.Close()

	reloaded, err := LoadSnapshot(snapPath, root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.hasSnapChangeTime() {
		t.Fatal("expected rewritten snapshot after migration to contain CT01")
	}

	pool2 := NewPool(2, DefaultFullBudgetBytes)
	pool2.SetSnapshotDir(snapDir)
	defer pool2.Close()
	ws2, err := pool2.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if ws2.Mode() != ModeTrigramOnly || ws2.Generation() != 1 {
		t.Fatalf("expected 2nd restart to load clean CT01 snapshot (trigram-only, gen=1), got mode=%q gen=%d", ws2.Mode(), ws2.Generation())
	}
	if cands, ok := ws2.LookupCandidates(otherContent, true); !ok || len(cands) != 1 {
		t.Fatalf("expected %q in 2nd restart snapshot, got ok=%v cands=%v", otherContent, ok, cands)
	}
	if cands, ok := ws2.LookupCandidates(firstContent, true); !ok || len(cands) != 0 {
		t.Fatalf("expected stale %q absent in 2nd restart snapshot, got ok=%v cands=%v", firstContent, ok, cands)
	}
}

func TestWarmSyncDetectsPreservedStatGitignoreEdit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("secondword"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fake.txt"), []byte("fourthword"), 0o644); err != nil {
		t.Fatal(err)
	}
	gi := filepath.Join(dir, ".gitignore")
	const (
		ignoreFake = "fake.txt\n"
		ignoreTest = "test.txt\n"
	)
	if len(ignoreFake) != len(ignoreTest) {
		t.Fatalf("gitignore contents must have equal length: %d vs %d", len(ignoreFake), len(ignoreTest))
	}
	if err := os.WriteFile(gi, []byte(ignoreFake), 0o644); err != nil {
		t.Fatal(err)
	}
	giOrig, err := os.Stat(gi)
	if err != nil {
		t.Fatal(err)
	}

	ws, err := BuildWorkspace(absPath(t, dir), DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("test.txt"); !ok {
		t.Fatal("expected test.txt indexed initially")
	}
	if _, ok := ws.LookupByRel("fake.txt"); ok {
		t.Fatal("expected fake.txt ignored initially")
	}

	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(gi, []byte(ignoreTest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(gi, giOrig.ModTime(), giOrig.ModTime()); err != nil {
		t.Fatal(err)
	}
	giAfter, err := os.Stat(gi)
	if err != nil {
		t.Fatal(err)
	}
	if giAfter.Size() != giOrig.Size() || !giAfter.ModTime().Equal(giOrig.ModTime()) {
		t.Fatalf("expected identical .gitignore size/mtime: orig=(%d,%v) after=(%d,%v)",
			giOrig.Size(), giOrig.ModTime(), giAfter.Size(), giAfter.ModTime())
	}

	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("test.txt"); ok {
		t.Fatal("expected test.txt excluded after preserved-mtime .gitignore edit")
	}
	if cands, ok := ws.LookupCandidates("secondword", true); !ok || len(cands) != 0 {
		t.Fatalf("expected no candidates for secondword after preserved-mtime .gitignore edit, got ok=%v cands=%v", ok, cands)
	}
	if _, ok := ws.LookupByRel("fake.txt"); !ok {
		t.Fatal("expected fake.txt indexed after preserved-mtime .gitignore edit")
	}
	if cands, ok := ws.LookupCandidates("fourthword", true); !ok || len(cands) != 1 {
		t.Fatalf("expected 1 candidate for fourthword after preserved-mtime .gitignore edit, got ok=%v cands=%v", ok, cands)
	}
}

func TestPoolRebuildsWhenGitignoreCreatedOfflineBeforeSnapshotLoad(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("secondword"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "nested.txt"), []byte("thirdword"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := absPath(t, dir)
	snapDir := t.TempDir()

	pool1 := NewPool(2, DefaultFullBudgetBytes)
	pool1.SetSnapshotDir(snapDir)
	ws1, err := pool1.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ws1.LookupByRel("test.txt"); !ok {
		pool1.Close()
		t.Fatal("expected test.txt indexed initially")
	}
	pool1.Close()

	gi := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(gi, []byte("test.txt\nsub/\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pool2 := NewPool(2, DefaultFullBudgetBytes)
	pool2.SetSnapshotDir(snapDir)
	ws2, err := pool2.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ws2.LookupByRel("test.txt"); ok {
		pool2.Close()
		t.Fatal("expected test.txt removed after offline .gitignore creation")
	}
	if _, ok := ws2.LookupByRel("sub/nested.txt"); ok {
		pool2.Close()
		t.Fatal("expected sub/nested.txt removed after offline .gitignore creation")
	}
	if cands, ok := ws2.LookupCandidates("secondword", true); !ok || len(cands) != 0 {
		pool2.Close()
		t.Fatalf("expected no candidates for secondword after offline .gitignore creation, got ok=%v cands=%v", ok, cands)
	}
	if cands, ok := ws2.LookupCandidates("thirdword", true); !ok || len(cands) != 0 {
		pool2.Close()
		t.Fatalf("expected no candidates for thirdword after offline .gitignore creation, got ok=%v cands=%v", ok, cands)
	}
	pool2.Close()

	pool3 := NewPool(2, DefaultFullBudgetBytes)
	pool3.SetSnapshotDir(snapDir)
	ws3, err := pool3.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if ws3.Generation() != 1 {
		pool3.Close()
		t.Fatalf("expected clean rewritten snapshot (gen=1) on next restart, got %d", ws3.Generation())
	}
	if cands, ok := ws3.LookupCandidates("secondword", true); !ok || len(cands) != 0 {
		pool3.Close()
		t.Fatalf("expected no candidates for secondword on restart after offline .gitignore, got ok=%v cands=%v", ok, cands)
	}
	pool3.Close()

	if err := os.Remove(gi); err != nil {
		t.Fatal(err)
	}
	pool4 := NewPool(2, DefaultFullBudgetBytes)
	pool4.SetSnapshotDir(snapDir)
	defer pool4.Close()
	ws4, err := pool4.GetOrBuild(root)
	if err != nil {
		t.Fatal(err)
	}
	if cands, ok := ws4.LookupCandidates("secondword", true); !ok || len(cands) != 1 {
		t.Fatalf("expected test.txt restored after offline .gitignore deletion, got ok=%v cands=%v", ok, cands)
	}
	if cands, ok := ws4.LookupCandidates("thirdword", true); !ok || len(cands) != 1 {
		t.Fatalf("expected sub/nested.txt restored after offline .gitignore deletion, got ok=%v cands=%v", ok, cands)
	}
}

func appendTrailingBodyWithRecomputedCRC(t *testing.T, raw []byte, extra ...byte) []byte {
	t.Helper()
	pos := len(snapshotMagicV4)
	if len(raw)-pos < 4 {
		t.Fatalf("snapshot too short: %d", len(raw))
	}
	rootLen := int(binary.LittleEndian.Uint32(raw[pos:]))
	crcOffset := pos + 4 + rootLen
	if crcOffset+4 > len(raw) {
		t.Fatalf("snapshot header truncated: crcOffset=%d len=%d", crcOffset, len(raw))
	}
	body := append([]byte(nil), raw[crcOffset+4:]...)
	body = append(body, extra...)
	tampered := make([]byte, crcOffset+4+len(body))
	copy(tampered[:crcOffset], raw[:crcOffset])
	binary.LittleEndian.PutUint32(tampered[crcOffset:], crc32.ChecksumIEEE(body))
	copy(tampered[crcOffset+4:], body)
	return tampered
}

func TestSnapshotV4RejectsTrailingPostingsBytesWithRecomputedCRC(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha beta gamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("beta gamma delta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := absPath(t, dir)
	ws, err := BuildWorkspace(root, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(t.TempDir(), "snap.bin")
	if err := ws.SaveSnapshot(snapPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := appendTrailingBodyWithRecomputedCRC(t, raw, 0x21)
	tamperedPath := filepath.Join(t.TempDir(), "tampered.bin")
	if err := os.WriteFile(tamperedPath, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(tamperedPath, root, DefaultFullBudgetBytes); err == nil || !strings.Contains(err.Error(), "trailing bytes in snapshot postings") {
		t.Fatalf("expected trailing postings error with recomputed CRC, got %v", err)
	}

	// Also verify triCount == 0 rejects trailing postings bytes.
	emptyDir := t.TempDir()
	emptyRoot := absPath(t, emptyDir)
	emptyWS, err := BuildWorkspace(emptyRoot, DefaultFullBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	emptySnap := filepath.Join(t.TempDir(), "empty.bin")
	if err := emptyWS.SaveSnapshot(emptySnap); err != nil {
		t.Fatal(err)
	}
	emptyRaw, err := os.ReadFile(emptySnap)
	if err != nil {
		t.Fatal(err)
	}
	emptyTampered := appendTrailingBodyWithRecomputedCRC(t, emptyRaw, 0x00)
	emptyTamperedPath := filepath.Join(t.TempDir(), "empty-tampered.bin")
	if err := os.WriteFile(emptyTamperedPath, emptyTampered, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(emptyTamperedPath, emptyRoot, DefaultFullBudgetBytes); err == nil || !strings.Contains(err.Error(), "trailing bytes in snapshot postings") {
		t.Fatalf("expected trailing postings error on empty postings stream, got %v", err)
	}
}
