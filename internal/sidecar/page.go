package sidecar

import (
	"bytes"
	"fmt"
	"html"
	"io/fs"
	"strings"

	"agy-dart/internal/store"
)

const PopoutWindowTitle = "agy-dart Dynamic Island"

const (
	versionMetaPlaceholder = `<meta name="agy-dart-version" content="__AGY_DART_VERSION__">`
	htmlOpenMarker         = `<html lang="en">`
	titleMarker            = `<title>agy-dart Context Inspector</title>`
	headCloseMarker        = `</head>`
)

type pagePartKind uint8

const (
	pagePartHTMLOpen pagePartKind = iota
	pagePartTitle
	pagePartHeadClose
)

type pageSegment struct {
	before []byte
	kind   pagePartKind
}

type PageRenderer struct {
	indexLen int
	parts    [3]pageSegment
	tail     []byte
}

func validateExactOnceMarkers(raw []byte, markers []string) error {
	for _, m := range markers {
		if n := bytes.Count(raw, []byte(m)); n != 1 {
			return fmt.Errorf("index.html expected marker %q exactly once, found %d", m, n)
		}
	}
	return nil
}

func NewPageRenderer(assets fs.FS, version string) (PageRenderer, error) {
	raw, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return PageRenderer{}, fmt.Errorf("read index.html: %w", err)
	}
	if err := validateExactOnceMarkers(raw, []string{
		htmlOpenMarker,
		titleMarker,
		versionMetaPlaceholder,
		headCloseMarker,
	}); err != nil {
		return PageRenderer{}, err
	}
	prefixedVer := "v" + strings.TrimPrefix(version, "v")
	withVer := bytes.Replace(
		raw,
		[]byte(versionMetaPlaceholder),
		[]byte(`<meta name="agy-dart-version" content="`+html.EscapeString(prefixedVer)+`">`),
		1,
	)

	pr := PageRenderer{indexLen: len(withVer)}
	type markerDef struct {
		marker []byte
		kind   pagePartKind
		pos    int
	}
	defs := [3]markerDef{
		{marker: []byte(htmlOpenMarker), kind: pagePartHTMLOpen},
		{marker: []byte(titleMarker), kind: pagePartTitle},
		{marker: []byte(headCloseMarker), kind: pagePartHeadClose},
	}
	for i := range defs {
		defs[i].pos = bytes.Index(withVer, defs[i].marker)
	}
	for i := 0; i < 2; i++ {
		for j := i + 1; j < 3; j++ {
			if defs[j].pos < defs[i].pos {
				defs[i], defs[j] = defs[j], defs[i]
			}
		}
	}
	cursor := 0
	for i, d := range defs {
		pr.parts[i] = pageSegment{
			before: withVer[cursor:d.pos],
			kind:   d.kind,
		}
		cursor = d.pos + len(d.marker)
	}
	pr.tail = withVer[cursor:]

	return pr, nil
}

func (p PageRenderer) Render(appearance store.UIAppearance, hasSQLiteAppearance bool, token Token, popout bool) []byte {
	var buf bytes.Buffer
	buf.Grow(p.indexLen + len(token) + 160)
	for _, seg := range p.parts {
		buf.Write(seg.before)
		switch seg.kind {
		case pagePartHTMLOpen:
			savedLang := ""
			if hasSQLiteAppearance {
				if low := strings.ToLower(strings.TrimSpace(appearance.Lang)); validUILocales[low] {
					savedLang = low
				}
			}
			hasAttrs := popout || (hasSQLiteAppearance && (appearance.Theme != "" || appearance.Palette != "" || appearance.HandoffGreeting != "" || savedLang != ""))
			if !hasAttrs {
				buf.WriteString(htmlOpenMarker)
			} else {
				buf.WriteString(`<html lang="`)
				if savedLang != "" {
					buf.WriteString(savedLang)
				} else {
					buf.WriteString("en")
				}
				buf.WriteByte('"')
				if popout {
					buf.WriteString(` data-popout="1"`)
				}
				if hasSQLiteAppearance {
					if appearance.Theme != "" {
						buf.WriteString(` data-saved-theme-mode="`)
						buf.WriteString(html.EscapeString(appearance.Theme))
						buf.WriteByte('"')
					}
					if appearance.Palette != "" {
						buf.WriteString(` data-saved-palette="`)
						buf.WriteString(html.EscapeString(appearance.Palette))
						buf.WriteByte('"')
					}
					if savedLang != "" {
						buf.WriteString(` data-saved-lang="`)
						buf.WriteString(savedLang)
						buf.WriteByte('"')
					}
					if appearance.HandoffGreeting != "" {
						buf.WriteString(` data-saved-handoff-greeting="`)
						buf.WriteString(html.EscapeString(appearance.HandoffGreeting))
						buf.WriteByte('"')
					}
				}
				buf.WriteByte('>')
			}
		case pagePartTitle:
			if popout {
				buf.WriteString(`<title>`)
				buf.WriteString(PopoutWindowTitle)
				buf.WriteString(`</title>`)
			} else {
				buf.WriteString(titleMarker)
			}
		case pagePartHeadClose:
			buf.WriteString(`  <meta name="agy-dart-token" content="`)
			buf.WriteString(html.EscapeString(string(token)))
			buf.WriteString("\">\n</head>")
		}
	}
	buf.Write(p.tail)
	return buf.Bytes()
}
