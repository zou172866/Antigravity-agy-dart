package fasttools

import (
	"agy-dart/internal/lazyre"
	"context"
	"fmt"
	"strings"

	"agy-dart/internal/filters"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const maxPEMSeamWindowBytes = 16512

var (
	pemBeginPrivateKeyRE = lazyre.New(`-----BEGIN (?:[A-Z0-9 ]{1,32} )?PRIVATE KEY(?: BLOCK)?-----`)
	pemEndPrivateKeyRE   = lazyre.New(`-----END (?:[A-Z0-9 ]{1,32} )?PRIVATE KEY(?: BLOCK)?-----`)
)

func scrubHeadSeam(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if norm == "" {
		return ""
	}
	var out string
	if strings.HasSuffix(norm, "\n") {
		out = strings.TrimRight(norm, "\n")
	} else if idx := strings.LastIndexByte(norm, '\n'); idx >= 0 {
		out = strings.TrimRight(norm[:idx], "\n")
	} else if sp := strings.LastIndexAny(norm, " \t\r"); sp >= 0 {
		out = strings.TrimRight(norm[:sp], " \t\r")
	}
	if out == "" {
		return ""
	}
	// Drop any unclosed PEM private-key block near the tail of head (bounded to
	// maxPEMSeamWindowBytes) so multi-line private keys sliced across [middle omitted]
	// never survive as raw lines while benign non-key headers cannot wipe logs.
	winStart := len(out) - maxPEMSeamWindowBytes
	if winStart < 0 {
		winStart = 0
	}
	tailWin := out[winStart:]
	if begins := pemBeginPrivateKeyRE.FindAllStringIndex(tailWin, -1); len(begins) > 0 {
		lastBegin := begins[len(begins)-1][0]
		lastEnd := -1
		if ends := pemEndPrivateKeyRE.FindAllStringIndex(tailWin, -1); len(ends) > 0 {
			lastEnd = ends[len(ends)-1][0]
		}
		if lastBegin > lastEnd {
			bIdx := winStart + lastBegin
			lineStart := strings.LastIndexByte(out[:bIdx], '\n')
			if lineStart < 0 {
				return ""
			}
			out = strings.TrimRight(out[:lineStart], "\n")
		}
	}
	return out
}

func scrubTailSeam(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if norm == "" {
		return ""
	}
	var out string
	if strings.HasPrefix(norm, "\n") {
		out = strings.Trim(norm, "\n")
	} else if idx := strings.IndexByte(norm, '\n'); idx >= 0 {
		out = strings.Trim(norm[idx+1:], "\n")
	} else if sp := strings.IndexAny(norm, " \t\r"); sp >= 0 {
		out = strings.TrimLeft(norm[sp:], " \t\r")
	}
	if out == "" {
		return ""
	}
	// Drop any orphaned PEM private-key tail ending near the start of tail before its
	// own BEGIN marker so partial multi-line private key bodies are never stored unredacted.
	winEnd := len(out)
	if winEnd > maxPEMSeamWindowBytes {
		winEnd = maxPEMSeamWindowBytes
	}
	headWin := out[:winEnd]
	if eLoc := pemEndPrivateKeyRE.FindStringIndex(headWin); eLoc != nil {
		bLoc := pemBeginPrivateKeyRE.FindStringIndex(headWin)
		if bLoc == nil || eLoc[0] < bLoc[0] {
			eIdx := eLoc[0]
			lineEnd := strings.IndexByte(out[eIdx:], '\n')
			if lineEnd < 0 {
				return ""
			}
			out = strings.Trim(out[eIdx+lineEnd+1:], "\n")
		}
	}
	return out
}

// Prepare the displayed text and recoverable output together. Only a captured
// tail can make the archive differ from the inline text.
func prepareCheckOutput(out sandbox.Output, spawnMsg string) (inline, archive string, partial bool, rawBytes int) {
	clean := func(s string) string {
		if spawnMsg != "" {
			if strings.TrimSpace(s) == "" {
				s = spawnMsg
			} else {
				s = spawnMsg + "\n" + s
			}
		}
		return sanitizeCheckText(s)
	}
	hasTail := out.StdoutTail != "" || out.StderrTail != ""
	// With no captured tail, truncation can affect either stream.
	head := func(s, tail string) string {
		if tail != "" || (out.Truncated && !hasTail) {
			return scrubHeadSeam(s)
		}
		return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	}
	stdout, stderr := head(out.Stdout, out.StdoutTail), head(out.Stderr, out.StderrTail)
	raw := joinCheckText(stdout, stderr)
	inline = clean(raw)
	archive = inline
	if hasTail {
		archive = clean(joinCheckText(withCheckTail(stdout, out.StdoutTail), withCheckTail(stderr, out.StderrTail)))
	}
	return inline, archive, out.Truncated || hasTail, len(raw)
}

func joinCheckText(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "\n" + b
}

func withCheckTail(head, tail string) string {
	if tail == "" {
		return head
	}
	tail = scrubTailSeam(tail)
	if head == "" && tail == "" {
		return ""
	}
	return joinCheckText(head, joinCheckText("... [middle omitted] ...", tail))
}

const overflowArchiveReserve = 128

func archiveOverflowToStoreWithMode(
	ctx context.Context,
	d Deps,
	root pathutil.ConfirmedRoot,
	sessID identity.SessionID,
	label string,
	rawContent string,
	partialCapture bool,
) (footer string, ok bool) {
	if d.Store == nil || strings.TrimSpace(rawContent) == "" {
		return "", false
	}
	cleaned := filters.StripANSIAndProgress(rawContent)
	if strings.TrimSpace(cleaned) == "" {
		return "", false
	}
	redacted, _ := security.Redact(cleaned)
	if strings.TrimSpace(redacted) == "" {
		return "", false
	}
	db, err := d.Store()
	if err != nil {
		return "", false
	}
	return storeOverflowContentWithDB(ctx, db, root, sessID, label, redacted, partialCapture)
}

func storeOverflowContentWithDB(
	ctx context.Context,
	db *store.DB,
	root pathutil.ConfirmedRoot,
	sessID identity.SessionID,
	label string,
	redacted string,
	partialCapture bool,
) (footer string, ok bool) {
	if db == nil || strings.TrimSpace(redacted) == "" {
		return "", false
	}

	var ref store.SourceRef
	err := db.Update(ctx, func(tx *store.Tx) error {
		var idxErr error
		ref, idxErr = tx.IndexContent(store.IndexInput{
			SessionID: sessID,
			Worktree:  string(root.Real()),
			Kind:      "tool_output",
			Label:     label,
			Content:   redacted,
			Dedup:     true,
		})
		return idxErr
	})
	if err != nil || ref.SourceID == "" {
		return "", false
	}
	status := "full output archived"
	if partialCapture {
		status = "captured output archived (middle omitted)"
	}
	return fmt.Sprintf("\n... [%s: ctx_search(sourceId: %q) with ord: 0 or queries]", status, ref.SourceID), true
}

func appendArchiveFooterWithinBudget(text, footer string, limit int) string {
	if footer == "" {
		return text
	}
	if limit <= 0 {
		return text + footer
	}
	footerCost := utf8cap.EscapedLen(footer)
	if footerCost >= limit {
		return utf8cap.TruncateEscaped(text, utf8cap.Budget(limit))
	}
	allowedBody := limit - footerCost
	if len(text) > allowedBody || utf8cap.EscapedLen(text) > allowedBody {
		text = utf8cap.TruncateEscaped(text, utf8cap.Budget(allowedBody))
	}
	return text + footer
}
