package index

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"

	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
)

func isLegacySnapshotFile(filePath string) bool {
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var hdr [8]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	m := string(hdr[:])
	return m == snapshotMagic || m == snapshotMagicV2
}

const (
	snapshotMagicV4      = "AGYFST04"
	snapshotChangeTimeID = "CT01"
)

// --- 1996 Moffat & Stuiver Centered-Minimal Binary Interpolative Coding (BIC) ---

type bicBitWriter struct {
	buf   []byte
	acc   uint64
	nbits uint
}

func (w *bicBitWriter) writeBits(val uint64, n uint) {
	if n == 0 {
		return
	}
	w.acc |= (val & ((uint64(1) << n) - 1)) << w.nbits
	w.nbits += n
	for w.nbits >= 8 {
		w.buf = append(w.buf, byte(w.acc))
		w.acc >>= 8
		w.nbits -= 8
	}
}

func (w *bicBitWriter) writeCenteredMinimalBinary(x, r uint32) {
	if r == 0 {
		return
	}
	b := uint(bits.Len32(r))
	rngSize := uint64(r) + 1
	d := uint32((uint64(1) << b) - rngSize)
	if d == 0 {
		w.writeBits(uint64(x), b)
		return
	}
	lowHalf := uint32((rngSize - uint64(d)) >> 1)
	var v uint32
	if x >= lowHalf && x < lowHalf+d {
		v = x - lowHalf
	} else if x < lowHalf {
		v = d + x
	} else {
		v = x
	}
	if v < d {
		w.writeBits(uint64(v), b-1)
	} else {
		rem := v - d
		w.writeBits(uint64(d+(rem>>1)), b-1)
		w.writeBits(uint64(rem&1), 1)
	}
}

func (w *bicBitWriter) flush() []byte {
	if w.nbits > 0 {
		w.buf = append(w.buf, byte(w.acc))
		w.acc = 0
		w.nbits = 0
	}
	return w.buf
}

type bicBitReader struct {
	buf   []byte
	pos   int
	acc   uint64
	nbits uint
	err   error
}

func newBICBitReader(b []byte) *bicBitReader {
	return &bicBitReader{buf: b}
}

func (r *bicBitReader) refill() {
	for r.nbits <= 56 && r.pos < len(r.buf) {
		r.acc |= uint64(r.buf[r.pos]) << r.nbits
		r.pos++
		r.nbits += 8
	}
}

func (r *bicBitReader) hasTrailingData() bool {
	return r.pos < len(r.buf) || r.nbits >= 8 || r.acc != 0
}

func (r *bicBitReader) readBits(n uint) uint32 {
	if n == 0 {
		return 0
	}
	if r.nbits < n {
		r.refill()
		if r.nbits < n {
			r.err = io.ErrUnexpectedEOF
			return 0
		}
	}
	val := uint32(r.acc & ((uint64(1) << n) - 1))
	r.acc >>= n
	r.nbits -= n
	return val
}

func (r *bicBitReader) readCenteredMinimalBinary(rng uint32) uint32 {
	if rng == 0 {
		return 0
	}
	b := uint(bits.Len32(rng))
	rngSize := uint64(rng) + 1
	d := uint32((uint64(1) << b) - rngSize)
	if d == 0 {
		return r.readBits(b)
	}
	lowHalf := uint32((rngSize - uint64(d)) >> 1)
	p := r.readBits(b - 1)
	if r.err != nil {
		return 0
	}
	var v uint32
	if p < d {
		v = p
	} else {
		bit := r.readBits(1)
		if r.err != nil {
			return 0
		}
		v = d + (((p - d) << 1) | bit)
	}
	if v < d {
		return lowHalf + v
	}
	if v < d+lowHalf {
		return v - d
	}
	return v
}

func bicEncodePostings(w *bicBitWriter, fids []uint32, lo, hi uint32) {
	n := len(fids)
	if n == 0 {
		return
	}
	if n == 1 {
		w.writeCenteredMinimalBinary(fids[0]-lo, hi-lo)
		return
	}
	mid := n >> 1
	midLo := lo + uint32(mid)
	midHi := hi - uint32(n-1-mid)
	val := fids[mid]
	w.writeCenteredMinimalBinary(val-midLo, midHi-midLo)
	if mid > 0 {
		bicEncodePostings(w, fids[:mid], lo, val-1)
	}
	if mid+1 < n {
		bicEncodePostings(w, fids[mid+1:], val+1, hi)
	}
}

func bicDecodePostings(r *bicBitReader, out []uint32, lo, hi uint32) {
	n := len(out)
	if n == 0 || r.err != nil {
		return
	}
	if hi < lo {
		r.err = errors.New("snapshot bic range inverted")
		return
	}
	if n == 1 {
		v := lo + r.readCenteredMinimalBinary(hi-lo)
		if v > hi {
			r.err = errors.New("snapshot bic fid out of bounds")
			return
		}
		out[0] = v
		return
	}
	mid := n >> 1
	midLo := lo + uint32(mid)
	midHi := hi - uint32(n-1-mid)
	if midLo > midHi {
		r.err = errors.New("snapshot bic range inverted")
		return
	}
	val := midLo + r.readCenteredMinimalBinary(midHi-midLo)
	if r.err != nil || val > midHi {
		if r.err == nil {
			r.err = errors.New("snapshot bic midpoint out of bounds")
		}
		return
	}
	out[mid] = val
	if mid > 0 {
		bicDecodePostings(r, out[:mid], lo, val-1)
	}
	if mid+1 < n {
		bicDecodePostings(r, out[mid+1:], val+1, hi)
	}
}

func appendUvarint(dst []byte, v uint64) []byte {
	var b [binary.MaxVarintLen64]byte
	return append(dst, b[:binary.PutUvarint(b[:], v)]...)
}

func appendVarint(dst []byte, v int64) []byte {
	var b [binary.MaxVarintLen64]byte
	return append(dst, b[:binary.PutVarint(b[:], v)]...)
}

func readUvarint(b []byte, pos *int) (uint64, error) {
	v, n := binary.Uvarint(b[*pos:])
	if n <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	*pos += n
	return v, nil
}

func readVarint(b []byte, pos *int) (int64, error) {
	v, n := binary.Varint(b[*pos:])
	if n <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	*pos += n
	return v, nil
}

func encodeFrontCodedPath(dst []byte, prev, cur string) []byte {
	shared := 0
	maxShared := len(prev)
	if len(cur) < maxShared {
		maxShared = len(cur)
	}
	for shared < maxShared && prev[shared] == cur[shared] {
		shared++
	}
	suffix := cur[shared:]
	dst = appendUvarint(dst, uint64(shared))
	dst = appendUvarint(dst, uint64(len(suffix)))
	return append(dst, suffix...)
}

func decodeFrontCodedPath(b []byte, pos *int, prev string) (string, error) {
	sharedU, err := readUvarint(b, pos)
	if err != nil {
		return "", err
	}
	sufLenU, err := readUvarint(b, pos)
	if err != nil {
		return "", err
	}
	if sharedU > uint64(len(prev)) || sharedU+sufLenU > 16*1024 {
		return "", errors.New("corrupt front-coded path length")
	}
	if sufLenU > uint64(len(b)-*pos) {
		return "", io.ErrUnexpectedEOF
	}
	suf := string(b[*pos : *pos+int(sufLenU)])
	*pos += int(sufLenU)
	return prev[:int(sharedU)] + suf, nil
}

// saveSnapshotV4WithLimit writes the compact AGYFST04 binary snapshot using
// front-coded metadata (flate-compressed) and 1996 Moffat & Stuiver Binary
// Interpolative Coding for all sorted trigram posting lists.
func (ws *Workspace) saveSnapshotV4WithLimit(filePath string, maxBytes int) error {
	ws.mu.RLock()
	rootStr := string(ws.root)
	fileCount := len(ws.files)
	triCount := len(ws.postings)
	skippedCount := len(ws.skippedBinary)

	// Build ASCII-fold lookup bitset so V4 preserves exact asciiFoldFids.
	foldSet := make(map[uint32]struct{}, len(ws.asciiFoldFids))
	for _, fid := range ws.asciiFoldFids {
		foldSet[fid] = struct{}{}
	}

	// Copy & sort trigrams ascending for delta encoding.
	type triEntry struct {
		tri  uint32
		fids []uint32
	}
	tris := make([]triEntry, 0, triCount)
	var totalPostings uint64
	for tri, fids := range ws.postings {
		if len(fids) == 0 {
			continue
		}
		totalPostings += uint64(len(fids))
		tris = append(tris, triEntry{tri: tri, fids: fids})
	}
	slices.SortFunc(tris, func(a, b triEntry) int {
		if a.tri < b.tri {
			return -1
		}
		if a.tri > b.tri {
			return 1
		}
		return 0
	})
	triCount = len(tris)

	// Encode metadata section: files + sorted trigram key deltas + posting counts + skippedBinary.
	metaRaw := make([]byte, 0, fileCount*28+triCount*6+skippedCount*24)
	prevPath := ""
	var prevMod int64
	for i, rec := range ws.files {
		metaRaw = encodeFrontCodedPath(metaRaw, prevPath, rec.RelPosix)
		metaRaw = appendVarint(metaRaw, rec.Size)
		metaRaw = appendVarint(metaRaw, rec.ModTime-prevMod)
		var flags uint8
		if rec.HasNonASCII {
			flags |= 1
		}
		if _, isFold := foldSet[uint32(i)]; isFold {
			flags |= 2
		}
		metaRaw = append(metaRaw, flags)
		prevPath = rec.RelPosix
		prevMod = rec.ModTime
	}

	var prevTri uint32
	for i, te := range tris {
		if i == 0 {
			metaRaw = appendUvarint(metaRaw, uint64(te.tri))
		} else {
			metaRaw = appendUvarint(metaRaw, uint64(te.tri-prevTri-1))
		}
		prevTri = te.tri
	}
	for _, te := range tris {
		metaRaw = appendUvarint(metaRaw, uint64(len(te.fids)))
	}

	type skipEntry struct {
		rel string
		sk  fileStatKey
	}
	skips := make([]skipEntry, 0, skippedCount)
	for rel, sk := range ws.skippedBinary {
		skips = append(skips, skipEntry{rel: rel, sk: sk})
	}
	slices.SortFunc(skips, func(a, b skipEntry) int {
		if a.rel < b.rel {
			return -1
		}
		if a.rel > b.rel {
			return 1
		}
		return 0
	})
	prevSkip := ""
	var prevSkipMod int64
	for _, s := range skips {
		metaRaw = encodeFrontCodedPath(metaRaw, prevSkip, s.rel)
		metaRaw = appendVarint(metaRaw, s.sk.size)
		metaRaw = appendVarint(metaRaw, s.sk.modTime-prevSkipMod)
		prevSkip = s.rel
		prevSkipMod = s.sk.modTime
	}

	metaRaw = append(metaRaw, snapshotChangeTimeID...)
	var prevCT int64
	for _, rec := range ws.files {
		metaRaw = appendVarint(metaRaw, rec.ChangeTime-prevCT)
		prevCT = rec.ChangeTime
	}

	// Encode all posting lists with 1996 Binary Interpolative Coding while holding RLock.
	var bw bicBitWriter
	bw.buf = make([]byte, 0, int(totalPostings/2)+16)
	if fileCount > 0 {
		hi := uint32(fileCount - 1)
		for _, te := range tris {
			bicEncodePostings(&bw, te.fids, 0, hi)
		}
	}
	bicStream := bw.flush()
	ws.mu.RUnlock()

	var metaCompBuf bytes.Buffer
	fw, err := flate.NewWriter(&metaCompBuf, flate.DefaultCompression)
	if err != nil {
		return err
	}
	if _, err := fw.Write(metaRaw); err != nil {
		_ = fw.Close()
		return err
	}
	if err := fw.Close(); err != nil {
		return err
	}
	metaComp := metaCompBuf.Bytes()

	// Assemble body after [magic][rootLen][root][crc32].
	body := make([]byte, 0, 40+len(metaComp)+len(bicStream))
	body = appendUvarint(body, uint64(fileCount))
	body = appendUvarint(body, uint64(triCount))
	body = appendUvarint(body, totalPostings)
	body = appendUvarint(body, uint64(skippedCount))
	body = appendUvarint(body, uint64(len(metaComp)))
	body = append(body, metaComp...)
	body = append(body, bicStream...)

	totalBytes := len(snapshotMagicV4) + 4 + len(rootStr) + 4 + len(body)
	if maxBytes > 0 && totalBytes > maxBytes {
		_ = os.Remove(filePath)
		return ErrSnapshotTooLarge
	}

	out := make([]byte, totalBytes)
	pos := copy(out, snapshotMagicV4)
	binary.LittleEndian.PutUint32(out[pos:], uint32(len(rootStr)))
	pos += 4
	pos += copy(out[pos:], rootStr)
	binary.LittleEndian.PutUint32(out[pos:], crc32.ChecksumIEEE(body))
	pos += 4
	copy(out[pos:], body)

	return writeSnapshotAtomic(filePath, out)
}

func loadSnapshotV4(data []byte, expectedRoot pathutil.Abs, budgetBytes int64) (*Workspace, error) {
	pos := len(snapshotMagicV4)
	if len(data)-pos < 4 {
		return nil, io.ErrUnexpectedEOF
	}
	rootLen := binary.LittleEndian.Uint32(data[pos:])
	pos += 4
	if rootLen == 0 || rootLen > 16*1024 || uint64(rootLen)+4 > uint64(len(data)-pos) {
		return nil, errors.New("corrupt snapshot root header")
	}
	root := pathutil.Abs(string(data[pos : pos+int(rootLen)]))
	pos += int(rootLen)
	if expectedRoot != "" && NormalizeRoot(root) != NormalizeRoot(expectedRoot) {
		return nil, errors.New("snapshot root mismatch")
	}

	wantCRC := binary.LittleEndian.Uint32(data[pos:])
	pos += 4
	body := data[pos:]
	if crc32.ChecksumIEEE(body) != wantCRC {
		return nil, errors.New("snapshot crc32 mismatch")
	}

	bpos := 0
	fileCountU, err := readUvarint(body, &bpos)
	if err != nil {
		return nil, err
	}
	if fileCountU > 500000 {
		return nil, errors.New("snapshot fileCount exceeds safety limit")
	}
	triCountU, err := readUvarint(body, &bpos)
	if err != nil {
		return nil, err
	}
	if triCountU > 2000000 {
		return nil, errors.New("snapshot triCount exceeds safety limit")
	}
	totalPostings, err := readUvarint(body, &bpos)
	if err != nil {
		return nil, err
	}
	if totalPostings > uint64(fileCountU)*uint64(triCountU) && totalPostings > 0 {
		return nil, errors.New("snapshot totalPostings exceeds upper bound")
	}
	if totalPostings > 100_000_000 {
		return nil, errors.New("snapshot totalPostings exceeds safety limit")
	}
	skippedCountU, err := readUvarint(body, &bpos)
	if err != nil {
		return nil, err
	}
	if skippedCountU > 500000 {
		return nil, errors.New("snapshot skippedBinary exceeds safety limit")
	}
	metaCompLenU, err := readUvarint(body, &bpos)
	if err != nil {
		return nil, err
	}
	if metaCompLenU > uint64(len(body)-bpos) {
		return nil, io.ErrUnexpectedEOF
	}

	metaComp := body[bpos : bpos+int(metaCompLenU)]
	bicStream := body[bpos+int(metaCompLenU):]

	// Inflate bounded metadata section.
	fr := flate.NewReader(bytes.NewReader(metaComp))
	metaRaw, err := io.ReadAll(io.LimitReader(fr, 128*1024*1024+1))
	closeErr := fr.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(metaRaw) > 128*1024*1024 {
		return nil, errors.New("snapshot metadata exceeds safety limit")
	}

	mpos := 0
	fileCount := uint32(fileCountU)
	triCount := uint32(triCountU)
	skippedCount := uint32(skippedCountU)

	cleanRoot := filepath.Clean(string(root))
	rootPrefix := cleanRoot
	if len(rootPrefix) > 0 && rootPrefix[len(rootPrefix)-1] != os.PathSeparator {
		rootPrefix += string(os.PathSeparator)
	}

	files := make([]FileRecord, fileCount)
	byRel := make(map[string]int, fileCount)
	var nonASCIIFids []uint32
	var asciiFoldFids []uint32
	var corpusBytes int64
	prevPath := ""
	var prevMod int64

	for i := uint32(0); i < fileCount; i++ {
		rel, err := decodeFrontCodedPath(metaRaw, &mpos, prevPath)
		if err != nil {
			return nil, err
		}
		if !isValidSnapshotRel(rel) {
			return nil, errors.New("invalid relative path in snapshot")
		}
		sz, err := readVarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		dMod, err := readVarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		if mpos >= len(metaRaw) {
			return nil, io.ErrUnexpectedEOF
		}
		flags := metaRaw[mpos]
		mpos++
		mt := prevMod + dMod
		prevPath = rel
		prevMod = mt

		hasNonASCII := (flags & 1) != 0
		hasASCIIFold := (flags & 2) != 0
		files[i] = FileRecord{
			RelPosix:    rel,
			AbsPath:     pathutil.Abs(joinCleanRel(rootPrefix, cleanRoot, rel)),
			Size:        sz,
			ModTime:     mt,
			Sensitive:   security.IsSensitivePath(rel),
			HasNonASCII: hasNonASCII,
		}
		if hasNonASCII {
			nonASCIIFids = append(nonASCIIFids, i)
		}
		if hasASCIIFold {
			asciiFoldFids = append(asciiFoldFids, i)
		}
		byRel[rel] = int(i)
		corpusBytes += sz
	}

	triKeys := make([]uint32, triCount)
	var prevTri uint32
	for i := uint32(0); i < triCount; i++ {
		dTri, err := readUvarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		var triU uint64
		if i == 0 {
			triU = dTri
		} else {
			triU = uint64(prevTri) + 1 + dTri
		}
		if triU > 0xffffff {
			return nil, errors.New("snapshot trigram out of 24-bit range")
		}
		tri := uint32(triU)
		triKeys[i] = tri
		prevTri = tri
	}

	triCounts := make([]uint32, triCount)
	var sumCounts uint64
	for i := uint32(0); i < triCount; i++ {
		cntU, err := readUvarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		if cntU == 0 || cntU > uint64(fileCount) {
			return nil, errors.New("snapshot posting list exceeds fileCount")
		}
		triCounts[i] = uint32(cntU)
		sumCounts += cntU
	}
	if sumCounts != totalPostings {
		return nil, errors.New("snapshot posting total mismatch")
	}

	skippedBinary := make(map[string]fileStatKey, skippedCount)
	prevSkip := ""
	var prevSkipMod int64
	for i := uint32(0); i < skippedCount; i++ {
		rel, err := decodeFrontCodedPath(metaRaw, &mpos, prevSkip)
		if err != nil {
			return nil, err
		}
		if !isValidSnapshotRel(rel) {
			return nil, errors.New("invalid relative path in snapshot")
		}
		sz, err := readVarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		dMod, err := readVarint(metaRaw, &mpos)
		if err != nil {
			return nil, err
		}
		mt := prevSkipMod + dMod
		prevSkip = rel
		prevSkipMod = mt
		skippedBinary[rel] = fileStatKey{modTime: mt, size: sz}
	}
	hasChangeTime := false
	if len(metaRaw)-mpos >= len(snapshotChangeTimeID) && string(metaRaw[mpos:mpos+len(snapshotChangeTimeID)]) == snapshotChangeTimeID {
		mpos += len(snapshotChangeTimeID)
		var prevCT int64
		for i := uint32(0); i < fileCount; i++ {
			dCT, err := readVarint(metaRaw, &mpos)
			if err != nil {
				return nil, err
			}
			ct := prevCT + dCT
			prevCT = ct
			files[i].ChangeTime = ct
		}
		hasChangeTime = true
	}
	if mpos != len(metaRaw) {
		return nil, errors.New("trailing bytes in snapshot metadata")
	}

	// Decode all BIC posting lists into a single exact-cap arena.
	postings := make(map[uint32][]uint32, triCount)
	if triCount > 0 {
		arena := make([]uint32, totalPostings)
		arenaPos := 0
		br := newBICBitReader(bicStream)
		hi := fileCount - 1
		for i := uint32(0); i < triCount; i++ {
			n := int(triCounts[i])
			fids := arena[arenaPos : arenaPos+n : arenaPos+n]
			arenaPos += n
			bicDecodePostings(br, fids, 0, hi)
			if br.err != nil {
				return nil, br.err
			}
			postings[triKeys[i]] = fids
		}
		if br.hasTrailingData() {
			return nil, errors.New("trailing bytes in snapshot postings")
		}
	} else if len(bicStream) != 0 {
		return nil, errors.New("trailing bytes in snapshot postings")
	}

	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	matcher := ignore.Load(string(root), ignore.ProfileWalk)
	return &Workspace{
		id:                nextWorkspaceID.Add(1),
		root:              root,
		budgetBytes:       budgetBytes,
		mode:              ModeTrigramOnly,
		files:             files,
		byRel:             byRel,
		skippedBinary:     skippedBinary,
		ignoreFiles:       collectIgnoreFiles(string(root), matcher),
		postings:          postings,
		nonASCIIFids:      nonASCIIFids,
		asciiFoldFids:     asciiFoldFids,
		corpusBytes:       corpusBytes,
		generation:        1,
		snapHasChangeTime: hasChangeTime,
		matcher:           matcher,
	}, nil
}
