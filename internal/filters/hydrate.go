package filters

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	maxHydrateSites     = 3
	maxHydrateFileBytes = 2 << 20
	hydrateContextLines = 2
)

var (
	// Matches an existing rendered source code frame such as Rust/Vitest/Jest/ESLint output:
	// "  12 |   let x = 1;" or "> 12 |   const x = 1;"
	existingCodeFrameLineRE = regexp.MustCompile(`(?m)^[ \t]*(?:>[ \t]*)?\d+[ \t]*\|[ \t]`)

	// Python tracebacks: File "app/main.py", line 42
	pyTracebackSiteRE = regexp.MustCompile(`File "([^"\r\n]+)", line (\d+)`)
	// MSBuild / TypeScript paren style: src/foo.ts(12,5)
	parenErrorSiteRE = regexp.MustCompile(`((?:[A-Za-z]:)?[^\s:()<>"'\[\]]+\.[A-Za-z0-9]{1,10})\((\d+),(\d+)\)`)
	// Compiler / test runner colon style: path/file.go:42:12 or file.rs:10
	colonErrorSiteRE = regexp.MustCompile(`((?:[A-Za-z]:)?[^\s:()<>"'\[\]]+\.[A-Za-z0-9]{1,10}):(\d+)(?::(\d+))?`)
)

type errorSite struct {
	rawPath string
	line    int
	col     int
}

func parseErrorSites(output string) []errorSite {
	var sites []errorSite
	for _, line := range strings.Split(output, "\n") {
		if m := pyTracebackSiteRE.FindStringSubmatch(line); m != nil {
			if ln, err := strconv.Atoi(m[2]); err == nil && ln > 0 {
				sites = append(sites, errorSite{rawPath: m[1], line: ln})
				continue
			}
		}
		if m := parenErrorSiteRE.FindStringSubmatch(line); m != nil {
			if ln, err := strconv.Atoi(m[2]); err == nil && ln > 0 {
				col, _ := strconv.Atoi(m[3])
				sites = append(sites, errorSite{rawPath: m[1], line: ln, col: col})
				continue
			}
		}
		if m := colonErrorSiteRE.FindStringSubmatch(line); m != nil {
			raw := strings.TrimPrefix(m[1], "file://")
			// Skip URLs like https://host:443/path or node:internal
			if strings.HasPrefix(raw, "//") || strings.Contains(raw, "://") {
				continue
			}
			if ln, err := strconv.Atoi(m[2]); err == nil && ln > 0 {
				col, _ := strconv.Atoi(m[3])
				sites = append(sites, errorSite{rawPath: raw, line: ln, col: col})
			}
		}
	}
	return sites
}

func resolveSiteInRoot(root pathutil.ConfirmedRoot, cwdRel, rawPath string) (pathutil.SafePath, bool) {
	clean := strings.TrimSpace(rawPath)
	if clean == "" {
		return pathutil.SafePath{}, false
	}
	if !filepath.IsAbs(clean) && cwdRel != "" && cwdRel != "." {
		joined := path.Join(filepath.ToSlash(cwdRel), filepath.ToSlash(clean))
		if sp, err := root.ResolveSafe(joined); err == nil {
			if st, sErr := os.Stat(string(sp.Real())); sErr == nil && st.Mode().IsRegular() && st.Size() <= maxHydrateFileBytes {
				return sp, true
			}
		}
	}
	sp, err := root.ResolveSafe(clean)
	if err != nil {
		return pathutil.SafePath{}, false
	}
	st, sErr := os.Stat(string(sp.Real()))
	if sErr != nil || !st.Mode().IsRegular() || st.Size() > maxHydrateFileBytes {
		return pathutil.SafePath{}, false
	}
	return sp, true
}

// HydrateErrorContext extracts up to 3 +/-2 line source frames for parsed
// compiler/test error locations inside workspace bounds, skipping if code
// frames already appear in output, target is sensitive, or maxBytes is too tight.
// Sensitive paths are always skipped regardless of denySensitive because error
// hydration reads unrequested file lines automatically.
func HydrateErrorContext(output string, root pathutil.ConfirmedRoot, cwdRel string, maxBytes int, denySensitive bool) string {
	_ = denySensitive
	if maxBytes < 140 || strings.TrimSpace(output) == "" {
		return ""
	}
	if len(existingCodeFrameLineRE.FindAllString(output, 2)) >= 2 {
		return ""
	}

	sites := parseErrorSites(output)
	if len(sites) == 0 {
		return ""
	}

	type renderedSite struct {
		block string
	}
	seen := make(map[string]bool)
	fileLinesCache := make(map[string][]string)
	var snippets []renderedSite

	for _, site := range sites {
		if len(snippets) >= maxHydrateSites {
			break
		}
		if security.IsSensitivePath(site.rawPath) {
			continue
		}
		sp, ok := resolveSiteInRoot(root, cwdRel, site.rawPath)
		if !ok {
			continue
		}
		rel := sp.Rel()
		if security.IsSensitivePath(rel) || security.IsSensitivePath(string(sp.Real())) {
			continue
		}
		dedupeKey := fmt.Sprintf("%s:%d", rel, site.line)
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true

		lines, cached := fileLinesCache[rel]
		if !cached {
			rawBytes, err := os.ReadFile(string(sp.Real()))
			if err != nil {
				continue
			}
			dec, dErr := utf8cap.DecodeText(rawBytes)
			if dErr != nil {
				continue
			}
			redacted, _ := security.Redact(string(dec.Data))
			lines = strings.Split(strings.ReplaceAll(redacted, "\r\n", "\n"), "\n")
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				lines = lines[:len(lines)-1]
			}
			fileLinesCache[rel] = lines
		}

		if site.line < 1 || site.line > len(lines) {
			continue
		}
		startLine := max(1, site.line-hydrateContextLines)
		endLine := min(len(lines), site.line+hydrateContextLines)
		width := len(strconv.Itoa(endLine))

		var b strings.Builder
		if site.col > 0 {
			fmt.Fprintf(&b, "%s:%d:%d:", rel, site.line, site.col)
		} else {
			fmt.Fprintf(&b, "%s:%d:", rel, site.line)
		}
		for ln := startLine; ln <= endLine; ln++ {
			marker := "  "
			if ln == site.line {
				marker = "> "
			}
			lineText := lines[ln-1]
			if len(lineText) > 160 {
				lineText = utf8cap.Truncate(lineText, 157) + "..."
			}
			fmt.Fprintf(&b, "\n%s%*d | %s", marker, width, ln, lineText)
		}
		snippets = append(snippets, renderedSite{block: b.String()})
	}

	if len(snippets) == 0 {
		return ""
	}

	header := "Error context:"
	var out strings.Builder
	out.WriteString(header)
	included := 0
	for _, s := range snippets {
		candidate := out.String() + "\n" + s.block
		if utf8cap.EscapedLen(candidate) > maxBytes {
			break
		}
		out.WriteByte('\n')
		out.WriteString(s.block)
		included++
	}
	if included == 0 {
		return ""
	}
	return out.String()
}
