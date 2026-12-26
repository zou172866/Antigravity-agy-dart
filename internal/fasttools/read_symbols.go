package fasttools

import (
	"fmt"
	"strings"

	"agy-dart/internal/index"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/slice"
	"agy-dart/internal/utf8cap"
)

const maxSymbolHitsPerQuery = 3

type symbolSpec struct {
	Path  string
	Names []string
}

func parseSymbolSpec(raw string) (symbolSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return symbolSpec{}, fmt.Errorf("empty symbol spec")
	}
	idx := strings.Index(trimmed, "::")
	if idx <= 0 || idx+2 >= len(trimmed) {
		return symbolSpec{}, fmt.Errorf("invalid symbol spec %q (expected 'path::sym1,Cls.method')", raw)
	}
	filePath := strings.TrimSpace(trimmed[:idx])
	rawList := strings.TrimSpace(trimmed[idx+2:])
	if filePath == "" || rawList == "" {
		return symbolSpec{}, fmt.Errorf("invalid symbol spec %q (expected 'path::sym1,Cls.method')", raw)
	}
	parts := strings.Split(rawList, ",")
	seen := make(map[string]bool, len(parts))
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		n := strings.TrimSpace(p)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	if len(names) == 0 {
		return symbolSpec{}, fmt.Errorf("no symbol names parsed from %q", raw)
	}
	return symbolSpec{Path: filePath, Names: names}, nil
}

type indexedSymbol struct {
	sym      outline.Symbol
	qualName string
	bareName string
}

func stripGenericSuffix(name string) string {
	s := strings.TrimSpace(name)
	if idx := strings.IndexByte(s, '('); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if idx := strings.IndexByte(s, '<'); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if idx := strings.IndexByte(s, '['); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func normalizeContainerName(name string) string {
	s := strings.TrimSpace(name)
	for _, kw := range []string{
		"impl ", "class ", "struct ", "trait ", "enum ",
		"protocol ", "extension ", "mixin ", "module ", "mod ",
		"namespace ", "interface ", "actor ",
	} {
		if strings.HasPrefix(s, kw) {
			s = strings.TrimSpace(s[len(kw):])
			break
		}
	}
	if forIdx := strings.Index(s, " for "); forIdx >= 0 {
		s = strings.TrimSpace(s[forIdx+len(" for "):])
	}
	s = stripGenericSuffix(s)
	return strings.TrimRight(s, ": {")
}

func flattenIndexedSymbols(syms []outline.Symbol, parentQual string, out *[]indexedSymbol) {
	for _, sym := range syms {
		bare := stripGenericSuffix(sym.Name)
		if bare == "" {
			bare = sym.Name
		}
		qual := bare
		bareName := bare
		if parentQual != "" {
			qual = parentQual + "." + bare
		} else if dot := strings.LastIndexByte(bare, '.'); dot > 0 && dot+1 < len(bare) {
			bareName = bare[dot+1:]
		}
		*out = append(*out, indexedSymbol{
			sym:      sym,
			qualName: qual,
			bareName: bareName,
		})
		if len(sym.Children) > 0 {
			childParent := normalizeContainerName(qual)
			flattenIndexedSymbols(sym.Children, childParent, out)
		}
	}
}

func matchSymbolQuery(all []indexedSymbol, rawQuery string) []indexedSymbol {
	q := strings.ReplaceAll(strings.TrimSpace(rawQuery), "::", ".")
	if q == "" {
		return nil
	}
	qBare := stripGenericSuffix(q)
	hasDot := strings.Contains(q, ".")

	var exact, ciExact, fuzzy []indexedSymbol
	for _, item := range all {
		switch {
		case item.qualName == q || item.sym.Name == q || (!hasDot && item.bareName == qBare):
			exact = append(exact, item)
		case strings.EqualFold(item.qualName, q) || strings.EqualFold(item.sym.Name, q) || (!hasDot && strings.EqualFold(item.bareName, qBare)):
			ciExact = append(ciExact, item)
		case item.sym.Detail != "" && strings.Contains(strings.ToLower(item.sym.Detail), strings.ToLower(q)):
			fuzzy = append(fuzzy, item)
		case strings.Contains(strings.ToLower(item.qualName), strings.ToLower(q)):
			fuzzy = append(fuzzy, item)
		}
	}

	picked := exact
	if len(picked) == 0 {
		picked = ciExact
	}
	if len(picked) == 0 {
		picked = fuzzy
	}
	if len(picked) > maxSymbolHitsPerQuery {
		picked = picked[:maxSymbolHitsPerQuery]
	}
	return picked
}

func readOneSymbolSpec(d Deps, root pathutil.ConfirmedRoot, ws *index.Workspace, spec symbolSpec, denySensitive bool, guardReason string, useOutlineDB bool) ([]string, string, int64, string, int, int) {
	res := outlineOneFile(d, root, ws, spec.Path, denySensitive, guardReason, useOutlineDB, "outline")
	if !res.ok {
		msg := strings.Replace(res.preview, "## Outline:", "## Symbol Slice:", 1)
		return []string{msg}, "", 0, "", 0, 1
	}

	var all []indexedSymbol
	flattenIndexedSymbols(res.symbols, "", &all)

	type matchedSpan struct {
		item indexedSymbol
		rng  slice.Range
	}
	var spans []matchedSpan
	var notFound []string
	seenSpan := make(map[string]bool)

	for _, name := range spec.Names {
		hits := matchSymbolQuery(all, name)
		if len(hits) == 0 {
			notFound = append(notFound, name)
			continue
		}
		for _, h := range hits {
			sLine := max(1, h.sym.StartLine)
			eLine := max(sLine, h.sym.EndLine)
			key := fmt.Sprintf("%d:%d", sLine, eLine)
			if seenSpan[key] {
				continue
			}
			seenSpan[key] = true
			spans = append(spans, matchedSpan{
				item: h,
				rng:  slice.Range{Start: sLine, End: eLine},
			})
		}
	}

	var blocks []string
	if len(spans) > 0 {
		ranges := make([]slice.Range, len(spans))
		for i, sp := range spans {
			ranges[i] = sp.rng
		}
		resp, err := slice.ReadSafe(ws, res.safePath, ranges, denySensitive)
		if err != nil {
			return []string{fmt.Sprintf("## Symbol Slice: %s\nERROR: %v", res.relPath, err)}, "", 0, "", 0, 1
		}
		encSuffix := ""
		if tag := utf8cap.FormatReadOnlyEncodingTag(resp.Encoding); tag != "" {
			encSuffix = " " + tag
		}
		for i, seg := range resp.Segments {
			var b strings.Builder
			if i == 0 {
				fmt.Fprintf(&b, "## Symbol Slice: %s (%d lines)%s\n", resp.File, resp.TotalLines, encSuffix)
			}
			m := spans[i].item
			detail := ""
			if m.sym.Detail != "" {
				detail = " " + m.sym.Detail
			}
			fmt.Fprintf(&b, "--- [%s] %s%s L%d-L%d (of %d) ---",
				m.sym.Kind, m.qualName, detail, seg.Start, seg.End, resp.TotalLines)
			width := len(fmt.Sprintf("%d", seg.End))
			for j, line := range seg.Lines {
				fmt.Fprintf(&b, "\n%*d: %s", width, seg.Start+j, line)
			}
			blocks = append(blocks, b.String())
		}
	}

	if len(notFound) > 0 {
		var avail []string
		for i := 0; i < len(all) && i < 6; i++ {
			avail = append(avail, all[i].qualName)
		}
		availNote := ""
		if len(avail) > 0 {
			availNote = " (available: " + strings.Join(avail, ", ") + ")"
		}
		var b strings.Builder
		if len(blocks) == 0 {
			fmt.Fprintf(&b, "## Symbol Slice: %s (%d lines)\n", res.relPath, res.lineCount)
		}
		fmt.Fprintf(&b, "--- [not found] %s%s ---", strings.Join(notFound, ", "), availNote)
		blocks = append(blocks, b.String())
	}

	return blocks, res.cacheKey, res.fileSize, res.relPath, len(spans), len(notFound)
}
