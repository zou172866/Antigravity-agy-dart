package contexttools

import (
	"agy-dart/internal/mcp"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func searchLabel(s string) string {
	if len(s) <= 240 {
		return s
	}
	return utf8cap.Truncate(s, 237) + "..."
}

type chunkWindowReply struct {
	win        *store.ChunkWindowResult
	targetOrd  int
	byteOffset *int
}

func buildChunkWindowReply(win *store.ChunkWindowResult, targetOrd int, byteOffset *int) mcp.Reply {
	return chunkWindowReply{
		win:        win,
		targetOrd:  targetOrd,
		byteOffset: byteOffset,
	}
}

func (r chunkWindowReply) Fit(b utf8cap.Budget) mcp.Payload {
	maxPayload := int(b) - 150
	if maxPayload < 0 {
		maxPayload = 0
	}

	label := searchLabel(r.win.Label)
	byteOff := 0
	hasByteOff := r.byteOffset != nil && *r.byteOffset > 0
	if r.byteOffset != nil {
		byteOff = *r.byteOffset
	}

	var target *store.Chunk
	var neighbors []store.Chunk
	for _, ch := range r.win.Chunks {
		ch.Title = searchLabel(ch.Title)
		if ch.Ord == r.targetOrd {
			cp := ch
			target = &cp
		} else if !hasByteOff {
			neighbors = append(neighbors, ch)
		}
	}
	if target == nil && len(r.win.Chunks) > 0 {
		cp := r.win.Chunks[0]
		cp.Title = searchLabel(cp.Title)
		target = &cp
	}
	if target == nil {
		raw, _ := stablejson.Marshal(stablejson.Ordered{
			{Key: "mode", Value: "chunk_window"},
			{Key: "sourceId", Value: r.win.SourceID},
			{Key: "ord", Value: r.targetOrd},
			{Key: "found", Value: false},
			{Key: "chunkCount", Value: 0},
			{Key: "returned", Value: 0},
			{Key: "chunks", Value: []store.Chunk{}},
		})
		return mcp.Payload{Text: string(raw)}
	}

	if byteOff > 0 {
		if byteOff > len(target.Body) || (byteOff < len(target.Body) && (target.Body[byteOff]&0xc0) == 0x80) {
			return mcp.Payload{
				Text:    "Tool error (ctx_search): byteOffset must point to a UTF-8 boundary within this chunk",
				IsError: true,
			}
		}
		target.Body = target.Body[byteOff:]
	}

	renderFields := func(chunks []store.Chunk, truncated bool, nextByteOff int, hint string, startOrd, endOrd int, hasPrev, hasNext bool) (string, int) {
		fields := stablejson.Ordered{
			{Key: "mode", Value: "chunk_window"},
			{Key: "sourceId", Value: r.win.SourceID},
			{Key: "label", Value: label},
			{Key: "kind", Value: r.win.Kind},
			{Key: "found", Value: true},
			{Key: "ord", Value: r.targetOrd},
			{Key: "startOrd", Value: startOrd},
			{Key: "endOrd", Value: endOrd},
			{Key: "chunkCount", Value: r.win.ChunkCount},
			{Key: "hasPrev", Value: hasPrev},
			{Key: "hasNext", Value: hasNext},
			{Key: "returned", Value: len(chunks)},
		}
		if hasByteOff {
			fields = append(fields, stablejson.Field{Key: "byteOffset", Value: byteOff})
		}
		if truncated {
			fields = append(fields, stablejson.Field{Key: "truncated", Value: true})
		}
		if nextByteOff > 0 {
			fields = append(fields, stablejson.Field{Key: "nextByteOffset", Value: nextByteOff})
		}
		if hint != "" {
			fields = append(fields, stablejson.Field{Key: "hint", Value: hint})
		}
		fields = append(fields, stablejson.Field{Key: "chunks", Value: chunks})
		raw, _ := stablejson.Marshal(fields)
		s := string(raw)
		return s, utf8cap.EscapedLen(s)
	}

	const contHint = "Repeat ctx_search with the same sourceId and ord, setting byteOffset to nextByteOffset."

	// First check if target chunk alone fits.
	singleChunks := []store.Chunk{*target}
	text, size := renderFields(singleChunks, false, 0, "", target.Ord, target.Ord, target.Ord > 0, target.Ord < r.win.ChunkCount-1)
	if size > maxPayload {
		// Binary search the largest exact UTF-8 prefix of target.Body without adding any suffix to body.
		origBody := target.Body
		lo, hi := 0, len(origBody)
		best := ""
		for lo <= hi {
			mid := (lo + hi) / 2
			cand := utf8cap.Truncate(origBody, mid)
			tc := *target
			tc.Body = cand
			nextOff := byteOff + len(cand)
			_, sz := renderFields([]store.Chunk{tc}, true, nextOff, contHint, target.Ord, target.Ord, target.Ord > 0, true)
			if sz <= maxPayload {
				if len(cand) >= len(best) {
					best = cand
				}
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		if origBody != "" && best == "" {
			return mcp.Payload{
				Text:    "Tool error (ctx_search): Chunk metadata exceeds the response budget",
				IsError: true,
			}
		}
		tc := *target
		tc.Body = best
		nextOff := byteOff + len(best)
		hasNext := nextOff < byteOff+len(origBody) || target.Ord < r.win.ChunkCount-1
		outText, _ := renderFields([]store.Chunk{tc}, true, nextOff, contHint, target.Ord, target.Ord, target.Ord > 0, hasNext)
		return mcp.Payload{Text: outText}
	}

	if len(neighbors) == 0 {
		return mcp.Payload{Text: text}
	}

	// Add whole neighbors in order, stopping immediately on first overflow (never emit partial neighbor).
	kept := []store.Chunk{*target}
	truncatedNeighbors := false
	for _, nb := range neighbors {
		var cand []store.Chunk
		inserted := false
		for _, k := range kept {
			if !inserted && nb.Ord < k.Ord {
				cand = append(cand, nb)
				inserted = true
			}
			cand = append(cand, k)
		}
		if !inserted {
			cand = append(cand, nb)
		}
		sOrd := cand[0].Ord
		eOrd := cand[len(cand)-1].Ord
		_, sz := renderFields(cand, false, 0, "", sOrd, eOrd, sOrd > 0, eOrd < r.win.ChunkCount-1)
		if sz > maxPayload {
			truncatedNeighbors = true
			break
		}
		kept = cand
	}

	sOrd := kept[0].Ord
	eOrd := kept[len(kept)-1].Ord
	outText, _ := renderFields(kept, truncatedNeighbors, 0, "", sOrd, eOrd, sOrd > 0, eOrd < r.win.ChunkCount-1)
	return mcp.Payload{Text: outText}
}
