package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
)

const instructionChunkMaxBytes = 1200

// InstructionChunk represents one bounded chunk of a recovered user instruction.
type InstructionChunk struct {
	Ord   int
	Title string
	Body  string
}

// UserInstructionSource is an on-demand paginated view of recovered user instructions.
type UserInstructionSource struct {
	SourceID   string
	SessionID  string
	CwdKey     string
	Incomplete bool
	Label      string
	Chunks     []InstructionChunk
}

// BuildInstructionSource builds a deterministic `user-instructions:<sha256>` source
// splitting each rule into rune-safe <= 1200-byte chunks.
func BuildInstructionSource(sessionID, cwdKey string, rules []string, incomplete bool) UserInstructionSource {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode([]any{sessionID, cwdKey, incomplete, rules})
	payload := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	sum := sha256.Sum256(payload)
	sourceID := "user-instructions:" + hex.EncodeToString(sum[:])

	label := "User instructions"
	if incomplete {
		label = "User instructions (partial evidence)"
	}

	var chunks []InstructionChunk
	for idx, rule := range rules {
		parts := splitInstructionChunks(rule)
		for pIdx, part := range parts {
			title := fmt.Sprintf("User instruction %d", idx+1)
			if incomplete {
				title += " (partial evidence)"
			}
			if len(parts) > 1 {
				title += fmt.Sprintf(" (part %d/%d)", pIdx+1, len(parts))
			}
			chunks = append(chunks, InstructionChunk{
				Ord:   len(chunks),
				Title: title,
				Body:  part,
			})
		}
	}

	return UserInstructionSource{
		SourceID:   sourceID,
		SessionID:  sessionID,
		CwdKey:     cwdKey,
		Incomplete: incomplete,
		Label:      label,
		Chunks:     chunks,
	}
}

func splitInstructionChunks(s string) []string {
	var out []string
	rem := s
	for len(rem) > instructionChunkMaxBytes {
		part := utf8cap.Truncate(rem, instructionChunkMaxBytes)
		if part == "" {
			break
		}
		out = append(out, part)
		rem = rem[len(part):]
	}
	if rem != "" {
		out = append(out, rem)
	}
	return out
}

// BuildInstructionPreview selects up to 3 whole rules totaling <= 320 UTF-8 bytes,
// prioritizing index 0, first restriction/release-condition/revocation, first scope,
// first grant, then remaining rules in order.
func BuildInstructionPreview(rules []string, kindOf func(string) transcript.InstructionKind) (preview []string, omitted bool) {
	if len(rules) == 0 {
		return nil, false
	}
	if kindOf == nil {
		kindOf = ClassifyRecoveryKind
	}

	var order []int
	seen := make(map[int]bool)
	pushIdx := func(i int) {
		if i < 0 || i >= len(rules) || seen[i] {
			return
		}
		seen[i] = true
		order = append(order, i)
	}

	pushIdx(0)
	firstByKinds := func(wants ...transcript.InstructionKind) int {
		for i, r := range rules {
			k := kindOf(r)
			for _, w := range wants {
				if k == w {
					return i
				}
			}
		}
		return -1
	}
	pushIdx(firstByKinds(transcript.InstructionRestriction, transcript.InstructionReleaseCondition, transcript.InstructionRevocation))
	pushIdx(firstByKinds(transcript.InstructionScope))
	pushIdx(firstByKinds(transcript.InstructionGrant))
	for i := range rules {
		pushIdx(i)
	}

	const maxPreviewItems = 3
	const maxPreviewBytes = 320
	usedBytes := 0
	for _, i := range order {
		if len(preview) >= maxPreviewItems {
			omitted = true
			break
		}
		rule := strings.TrimSpace(rules[i])
		if rule == "" {
			continue
		}
		if len(preview) > 0 && usedBytes+len(rule) > maxPreviewBytes {
			omitted = true
			continue
		}
		if len(preview) == 0 && len(rule) > maxPreviewBytes {
			preview = append(preview, utf8cap.Truncate(rule, maxPreviewBytes-3)+"...")
			omitted = true
			break
		}
		preview = append(preview, rule)
		usedBytes += len(rule)
	}
	if len(preview) < len(rules) {
		omitted = true
	}
	return preview, omitted
}

// InstructionWindow returns a store.ChunkWindowResult over a UserInstructionSource.
func InstructionWindow(src UserInstructionSource, ord, contextChunks int) (store.ChunkWindowResult, bool) {
	if len(src.Chunks) == 0 || ord < 0 || ord >= len(src.Chunks) {
		return store.ChunkWindowResult{}, false
	}
	around := min(max(contextChunks, 0), 3)
	start := max(0, ord-around)
	end := min(len(src.Chunks)-1, ord+around)

	chunks := make([]store.Chunk, 0, end-start+1)
	for i := start; i <= end; i++ {
		chunks = append(chunks, store.Chunk{
			Ord:   src.Chunks[i].Ord,
			Title: src.Chunks[i].Title,
			Body:  src.Chunks[i].Body,
		})
	}
	return store.ChunkWindowResult{
		SourceID:   src.SourceID,
		Label:      src.Label,
		Kind:       "user_instructions",
		ChunkCount: len(src.Chunks),
		Ord:        ord,
		StartOrd:   start,
		EndOrd:     end,
		HasPrev:    start > 0,
		HasNext:    end < len(src.Chunks)-1,
		Chunks:     chunks,
	}, true
}

// MatchRecoveryBody matches lowercased query terms against a chunk body and lookahead
// suffix, mapping folded hit offsets back to whole original code points so previews
// extend only through matching original characters without splitting UTF-8.
func MatchRecoveryBody(body, fullText string, startByte int, lowTerms []string, maxTermLen int) (matches int, snippet string, ok bool) {
	if body == "" || len(lowTerms) == 0 {
		return 0, "", false
	}
	win := body
	if startByte >= 0 && startByte+len(body) <= len(fullText) {
		end := startByte + len(body) + maxTermLen
		if end > len(fullText) {
			end = len(fullText)
		}
		for end < len(fullText) && (fullText[end]&0xc0) == 0x80 {
			end++
		}
		win = fullText[startByte:end]
	}

	folded := strings.ToLower(win)
	suffix := win[len(body):]
	foldedSuffix := strings.ToLower(suffix)
	boundary := len(folded) - len(foldedSuffix)
	first, end := boundary, boundary
	for _, term := range lowTerms {
		at := strings.Index(folded, term)
		if at >= 0 && at < boundary {
			matches++
			first = min(first, at)
			end = max(end, at+len(term))
		}
	}
	if matches == 0 {
		return 0, "", false
	}
	preview := win[:len(body)+store.SnippetOffset(suffix, foldedSuffix, end-boundary)]
	if len(preview) > store.SnippetMaxBytes {
		anchor := store.SnippetOffset(win, folded, first)
		preview, _ = store.ExcerptAt(preview, anchor, store.SnippetMaxBytes)
	}
	return matches, preview, true
}

// MatchInstructionSource performs literal substring matching across a
// UserInstructionSource including cross-chunk suffix lookahead so terms split
// across a 1200-byte boundary resolve to their starting chunk ordinal.
func MatchInstructionSource(src UserInstructionSource, queries []string, maxHits int) []store.Hit {
	if len(src.Chunks) == 0 || len(queries) == 0 {
		return nil
	}
	if maxHits <= 0 {
		maxHits = 10
	}
	var lowTerms []string
	maxTermLen := 0
	seenTerm := make(map[string]bool)
	for _, q := range queries {
		t := strings.ToLower(strings.TrimSpace(q))
		if t == "" || seenTerm[t] {
			continue
		}
		seenTerm[t] = true
		lowTerms = append(lowTerms, t)
		if len(t) > maxTermLen {
			maxTermLen = len(t)
		}
	}
	if len(lowTerms) == 0 {
		return nil
	}

	var hits []store.Hit
	for i, ch := range src.Chunks {
		full := ch.Body
		if i+1 < len(src.Chunks) && maxTermLen > 1 {
			full += src.Chunks[i+1].Body
		}
		cnt, snip, matched := MatchRecoveryBody(ch.Body, full, 0, lowTerms, maxTermLen)
		if !matched {
			continue
		}
		hits = append(hits, store.Hit{
			SourceID: src.SourceID,
			Ord:      ch.Ord,
			Title:    ch.Title,
			RRFScore: 1.0,
			Matches:  cnt,
			Snippet:  snip,
		})
		if len(hits) >= maxHits {
			break
		}
	}
	return hits
}
