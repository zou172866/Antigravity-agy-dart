package textdiff

import (
	"fmt"
	"strings"
	"sync"
)

type OpKind uint8

const (
	OpEqual OpKind = iota
	OpDelete
	OpInsert
)

type LineOp struct {
	Kind   OpKind
	OldIdx int
	NewIdx int
	Line   string
}

type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Ops      []LineOp
}

type Options struct {
	StartLine    int
	ContextLines int
	MaxD         int
	MaxWork      int
}

const (
	defaultContextLines = 3
	maxMyersD           = 512
	defaultMaxWork      = 400000
)

type myersArena struct {
	v     []int32
	trace []int32
}

var arenaPool = sync.Pool{
	New: func() any {
		return &myersArena{
			v:     make([]int32, 2*maxMyersD+3),
			trace: make([]int32, maxMyersD*maxMyersD),
		}
	},
}

type rawOp struct {
	kind   OpKind
	oldIdx int
	newIdx int
	length int
}

func SplitLines(text string) []string {
	if text == "" {
		return nil
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func Unified(oldText, newText string, startLine int, contextLines int) string {
	oldLines := SplitLines(oldText)
	newLines := SplitLines(newText)
	hunks := Diff(oldLines, newLines, Options{
		StartLine:    startLine,
		ContextLines: contextLines,
	})
	if len(hunks) == 0 {
		return ""
	}
	var sb strings.Builder
	first := true
	for _, h := range hunks {
		if !first {
			sb.WriteByte('\n')
		}
		first = false
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@", h.OldStart, h.OldCount, h.NewStart, h.NewCount)
		for _, op := range h.Ops {
			sb.WriteByte('\n')
			switch op.Kind {
			case OpEqual:
				sb.WriteByte(' ')
			case OpDelete:
				sb.WriteByte('-')
			case OpInsert:
				sb.WriteByte('+')
			}
			sb.WriteString(op.Line)
		}
	}
	return sb.String()
}

func Diff(oldLines, newLines []string, opt Options) []Hunk {
	baseLine := opt.StartLine
	if baseLine < 1 {
		baseLine = 1
	}
	ctxLines := opt.ContextLines
	if ctxLines < 0 {
		ctxLines = defaultContextLines
	}
	maxD := opt.MaxD
	if maxD <= 0 || maxD > maxMyersD {
		maxD = maxMyersD
	}
	maxWork := opt.MaxWork
	if maxWork <= 0 {
		maxWork = defaultMaxWork
	}

	prefixLen := 0
	minLen := len(oldLines)
	if len(newLines) < minLen {
		minLen = len(newLines)
	}
	for prefixLen < minLen && oldLines[prefixLen] == newLines[prefixLen] {
		prefixLen++
	}
	if prefixLen == len(oldLines) && prefixLen == len(newLines) {
		return nil
	}

	suffixLen := 0
	maxSuffix := len(oldLines) - prefixLen
	if len(newLines)-prefixLen < maxSuffix {
		maxSuffix = len(newLines) - prefixLen
	}
	for suffixLen < maxSuffix && oldLines[len(oldLines)-1-suffixLen] == newLines[len(newLines)-1-suffixLen] {
		suffixLen++
	}

	aMid := oldLines[prefixLen : len(oldLines)-suffixLen]
	bMid := newLines[prefixLen : len(newLines)-suffixLen]

	midOps, ok := myersDiff(aMid, bMid, maxD, maxWork)
	if !ok {
		midOps = make([]rawOp, 0, len(aMid)+len(bMid))
		for i := range aMid {
			midOps = append(midOps, rawOp{kind: OpDelete, oldIdx: i, newIdx: 0, length: 1})
		}
		for j := range bMid {
			midOps = append(midOps, rawOp{kind: OpInsert, oldIdx: len(aMid), newIdx: j, length: 1})
		}
	} else {
		midOps = normalizeChangeRuns(midOps)
	}

	leadCtx := ctxLines
	if prefixLen < leadCtx {
		leadCtx = prefixLen
	}
	trailCtx := ctxLines
	if suffixLen < trailCtx {
		trailCtx = suffixLen
	}

	segments := make([]rawOp, 0, len(midOps)+2)
	if leadCtx > 0 {
		start := prefixLen - leadCtx
		segments = append(segments, rawOp{kind: OpEqual, oldIdx: start, newIdx: start, length: leadCtx})
	}
	hasChanges := false
	for _, op := range midOps {
		if op.kind != OpEqual {
			hasChanges = true
		}
		segments = append(segments, rawOp{
			kind:   op.kind,
			oldIdx: op.oldIdx + prefixLen,
			newIdx: op.newIdx + prefixLen,
			length: op.length,
		})
	}
	if !hasChanges {
		return nil
	}
	if trailCtx > 0 {
		segments = append(segments, rawOp{
			kind:   OpEqual,
			oldIdx: prefixLen + len(aMid),
			newIdx: prefixLen + len(bMid),
			length: trailCtx,
		})
	}

	return groupHunks(segments, oldLines, newLines, baseLine, ctxLines)
}

func myersDiff(a, b []string, maxD, maxWork int) ([]rawOp, bool) {
	n := len(a)
	m := len(b)
	if n == 0 && m == 0 {
		return nil, true
	}
	if n == 0 {
		ops := make([]rawOp, m)
		for j := 0; j < m; j++ {
			ops[j] = rawOp{kind: OpInsert, oldIdx: 0, newIdx: j, length: 1}
		}
		return ops, true
	}
	if m == 0 {
		ops := make([]rawOp, n)
		for i := 0; i < n; i++ {
			ops[i] = rawOp{kind: OpDelete, oldIdx: i, newIdx: 0, length: 1}
		}
		return ops, true
	}

	effMaxD := maxD
	if n+m < effMaxD {
		effMaxD = n + m
	}
	if effMaxD > maxMyersD {
		effMaxD = maxMyersD
	}
	offset := effMaxD + 1

	arena := arenaPool.Get().(*myersArena)
	defer arenaPool.Put(arena)

	v := arena.v[:2*effMaxD+3]
	clear(v)
	trace := arena.trace

	var aIDs, bIDs []int32
	interned := false
	work := 0
	finalD := -1

	for d := 0; d <= effMaxD; d++ {
		if !interned && d == 6 && n+m >= 128 {
			aIDs, bIDs = internLines(a, b)
			interned = true
		}
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = int(v[offset+k+1])
			} else {
				x = int(v[offset+k-1]) + 1
			}
			y := x - k
			if interned {
				for x < n && y < m && aIDs[x] == bIDs[y] {
					x++
					y++
					work++
				}
			} else {
				for x < n && y < m && a[x] == b[y] {
					x++
					y++
					work++
				}
			}
			work++
			v[offset+k] = int32(x)
			if x >= n && y >= m {
				finalD = d
				break
			}
			if work > maxWork {
				return nil, false
			}
		}
		if finalD != -1 {
			break
		}
		if d < effMaxD {
			copy(trace[d*d:d*d+2*d+1], v[offset-d:offset+d+1])
		}
	}

	if finalD == -1 {
		return nil, false
	}

	ops := make([]rawOp, 0, finalD+4)
	x, y := n, m
	for d := finalD; d >= 1; d-- {
		prevBase := (d - 1) * (d - 1)
		prevOff := d - 1
		k := x - y
		var prevK int
		if k == -d || (k != d && trace[prevBase+k-1+prevOff] < trace[prevBase+k+1+prevOff]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := int(trace[prevBase+prevK+prevOff])
		prevY := prevX - prevK

		diagLen := 0
		for x > prevX && y > prevY {
			x--
			y--
			diagLen++
		}
		if diagLen > 0 {
			ops = append(ops, rawOp{kind: OpEqual, oldIdx: x, newIdx: y, length: diagLen})
		}
		if x == prevX {
			y--
			ops = append(ops, rawOp{kind: OpInsert, oldIdx: x, newIdx: y, length: 1})
		} else {
			x--
			ops = append(ops, rawOp{kind: OpDelete, oldIdx: x, newIdx: y, length: 1})
		}
	}

	if x > 0 && y > 0 {
		diagLen := x
		if y < diagLen {
			diagLen = y
		}
		x -= diagLen
		y -= diagLen
		ops = append(ops, rawOp{kind: OpEqual, oldIdx: x, newIdx: y, length: diagLen})
	}

	for l, r := 0, len(ops)-1; l < r; l, r = l+1, r-1 {
		ops[l], ops[r] = ops[r], ops[l]
	}
	return ops, true
}

func internLines(a, b []string) ([]int32, []int32) {
	m := make(map[string]int32, len(a)+len(b))
	var nextID int32 = 1
	aIDs := make([]int32, len(a))
	for i, s := range a {
		id, ok := m[s]
		if !ok {
			id = nextID
			nextID++
			m[s] = id
		}
		aIDs[i] = id
	}
	bIDs := make([]int32, len(b))
	for j, s := range b {
		id, ok := m[s]
		if !ok {
			id = nextID
			nextID++
			m[s] = id
		}
		bIDs[j] = id
	}
	return aIDs, bIDs
}

func normalizeChangeRuns(ops []rawOp) []rawOp {
	out := make([]rawOp, 0, len(ops))
	for i := 0; i < len(ops); {
		if ops[i].kind == OpEqual {
			out = append(out, ops[i])
			i++
			continue
		}
		var dels, ins []rawOp
		for i < len(ops) && ops[i].kind != OpEqual {
			if ops[i].kind == OpDelete {
				dels = append(dels, ops[i])
			} else {
				ins = append(ins, ops[i])
			}
			i++
		}
		out = append(out, dels...)
		out = append(out, ins...)
	}
	return out
}

type hunkBuilder struct {
	items       []rawOp
	oldCount    int
	newCount    int
	firstOldIdx int
	firstNewIdx int
	prevOld     int
	prevNew     int
}

func groupHunks(segments []rawOp, oldLines, newLines []string, baseLine, ctxLines int) []Hunk {
	lastChange := -1
	for i := len(segments) - 1; i >= 0; i-- {
		if segments[i].kind != OpEqual {
			lastChange = i
			break
		}
	}

	var builders []hunkBuilder
	var cur *hunkBuilder

	for i, seg := range segments {
		if seg.kind == OpEqual {
			if cur == nil {
				continue
			}
			if i > lastChange || seg.length > 2*ctxLines {
				trail := ctxLines
				if seg.length < trail {
					trail = seg.length
				}
				if trail > 0 {
					if cur.firstOldIdx == -1 {
						cur.firstOldIdx = seg.oldIdx
					}
					if cur.firstNewIdx == -1 {
						cur.firstNewIdx = seg.newIdx
					}
					cur.items = append(cur.items, rawOp{kind: OpEqual, oldIdx: seg.oldIdx, newIdx: seg.newIdx, length: trail})
					cur.oldCount += trail
					cur.newCount += trail
				}
				builders = append(builders, *cur)
				cur = nil
			} else {
				if cur.firstOldIdx == -1 {
					cur.firstOldIdx = seg.oldIdx
				}
				if cur.firstNewIdx == -1 {
					cur.firstNewIdx = seg.newIdx
				}
				cur.items = append(cur.items, seg)
				cur.oldCount += seg.length
				cur.newCount += seg.length
			}
			continue
		}

		if cur == nil {
			cur = &hunkBuilder{
				firstOldIdx: -1,
				firstNewIdx: -1,
				prevOld:     seg.oldIdx,
				prevNew:     seg.newIdx,
			}
			if i > 0 && segments[i-1].kind == OpEqual {
				prevEq := segments[i-1]
				lead := ctxLines
				if prevEq.length < lead {
					lead = prevEq.length
				}
				if lead > 0 {
					startOld := prevEq.oldIdx + prevEq.length - lead
					startNew := prevEq.newIdx + prevEq.length - lead
					cur.items = append(cur.items, rawOp{kind: OpEqual, oldIdx: startOld, newIdx: startNew, length: lead})
					cur.firstOldIdx = startOld
					cur.firstNewIdx = startNew
					cur.oldCount += lead
					cur.newCount += lead
					cur.prevOld = startOld
					cur.prevNew = startNew
				}
			}
		}

		cur.items = append(cur.items, seg)
		if seg.kind == OpDelete {
			if cur.firstOldIdx == -1 {
				cur.firstOldIdx = seg.oldIdx
			}
			cur.oldCount++
		} else {
			if cur.firstNewIdx == -1 {
				cur.firstNewIdx = seg.newIdx
			}
			cur.newCount++
		}
	}
	if cur != nil {
		builders = append(builders, *cur)
	}

	hunks := make([]Hunk, 0, len(builders))
	for _, b := range builders {
		oldStart := baseLine + b.prevOld - 1
		if b.oldCount > 0 {
			oldStart = baseLine + b.firstOldIdx
		}
		newStart := baseLine + b.prevNew - 1
		if b.newCount > 0 {
			newStart = baseLine + b.firstNewIdx
		}
		ops := make([]LineOp, 0, b.oldCount+b.newCount)
		for _, item := range b.items {
			switch item.kind {
			case OpEqual:
				for k := 0; k < item.length; k++ {
					ops = append(ops, LineOp{
						Kind:   OpEqual,
						OldIdx: item.oldIdx + k,
						NewIdx: item.newIdx + k,
						Line:   oldLines[item.oldIdx+k],
					})
				}
			case OpDelete:
				ops = append(ops, LineOp{
					Kind:   OpDelete,
					OldIdx: item.oldIdx,
					NewIdx: item.newIdx,
					Line:   oldLines[item.oldIdx],
				})
			case OpInsert:
				ops = append(ops, LineOp{
					Kind:   OpInsert,
					OldIdx: item.oldIdx,
					NewIdx: item.newIdx,
					Line:   newLines[item.newIdx],
				})
			}
		}
		hunks = append(hunks, Hunk{
			OldStart: oldStart,
			OldCount: b.oldCount,
			NewStart: newStart,
			NewCount: b.newCount,
			Ops:      ops,
		})
	}
	return hunks
}
