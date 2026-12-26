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

type pageMarkerKind uint8

const (
	markerHTMLOpen pageMarkerKind = iota
	markerTitle
	markerHeadClose
)

type PageRenderer struct {
	index   []byte
	version string
	parts   [4][]byte
	order   [3]pageMarkerKind
	split   bool
}

func validateExactOnceMarkers(raw []byte, markers []string) error {
	for _, m := range markers {
		if n := bytes.Count(raw, []byte(m)); n != 1 {
			return fmt.Errorf("index.html expected marker %q exactly once, found %d", m, n)
		}
	}
	return nil
}

func splitPageMarkers(raw []byte) ([4][]byte, [3]pageMarkerKind, error) {
	type markerSpan struct {
		pos  int
		end  int
		kind pageMarkerKind
	}
	spans := [3]markerSpan{
		{pos: bytes.Index(raw, []byte(htmlOpenMarker)), end: 0, kind: markerHTMLOpen},
		{pos: bytes.Index(raw, []byte(titleMarker)), end: 0, kind: markerTitle},
		{pos: bytes.Index(raw, []byte(headCloseMarker)), end: 0, kind: markerHeadClose},
	}
	lens := [3]int{len(htmlOpenMarker), len(titleMarker), len(headCloseMarker)}
	for i := range spans {
		if spans[i].pos < 0 {
			return [4][]byte{}, [3]pageMarkerKind{}, fmt.Errorf("index.html missing marker %d", spans[i].kind)
		}
		spans[i].end = spans[i].pos + lens[i]
	}
	for i := 0; i < len(spans)-1; i++ {
		for j := i + 1; j < len(spans); j++ {
			if spans[j].pos < spans[i].pos {
				spans[i], spans[j] = spans[j], spans[i]
			}
		}
	}
	for i := 1; i < len(spans); i++ {
		if spans[i].pos < spans[i-1].end {
			return [4][]byte{}, [3]pageMarkerKind{}, fmt.Errorf("index.html markers overlap")
		}
	}
	parts := [4][]byte{
		raw[:spans[0].pos],
		raw[spans[0].end:spans[1].pos],
		raw[spans[1].end:spans[2].pos],
		raw[spans[2].end:],
	}
	order := [3]pageMarkerKind{spans[0].kind, spans[1].kind, spans[2].kind}
	return parts, order, nil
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
	parts, order, err := splitPageMarkers(withVer)
	if err != nil {
		return PageRenderer{}, err
	}

	return PageRenderer{
		index:   withVer,
		version: version,
		parts:   parts,
		order:   order,
		split:   true,
	}, nil
}

func renderSplitTemplate(
	baseLen int,
	parts [4][]byte,
	order [3]pageMarkerKind,
	appearance store.UIAppearance,
	hasSQLiteAppearance bool,
	token Token,
	popout bool,
) []byte {
	var themeEsc, paletteEsc string
	if hasSQLiteAppearance {
		if appearance.Theme != "" {
			themeEsc = html.EscapeString(appearance.Theme)
		}
		if appearance.Palette != "" {
			paletteEsc = html.EscapeString(appearance.Palette)
		}
	}
	tokenEsc := html.EscapeString(string(token))

	const (
		htmlOpenPrefix = `<html lang="en"`
		popoutAttr     = ` data-popout="1"`
		themePrefix    = ` data-saved-theme-mode="`
		palettePrefix  = ` data-saved-palette="`
		popoutTitleTag = `<title>` + PopoutWindowTitle + `</title>`
		tokenPrefix    = `  <meta name="agy-dart-token" content="`
		tokenSuffix    = "\">\n</head>"
	)

	extra := len(tokenPrefix) + len(tokenEsc) + len(tokenSuffix) - len(headCloseMarker)
	if popout {
		extra += len(popoutAttr) + len(popoutTitleTag) - len(titleMarker)
	}
	if themeEsc != "" {
		extra += len(themePrefix) + len(themeEsc) + 1
	}
	if paletteEsc != "" {
		extra += len(palettePrefix) + len(paletteEsc) + 1
	}
	var buf bytes.Buffer
	buf.Grow(baseLen + extra)
	buf.Write(parts[0])
	for i := 0; i < 3; i++ {
		switch order[i] {
		case markerHTMLOpen:
			buf.WriteString(htmlOpenPrefix)
			if popout {
				buf.WriteString(popoutAttr)
			}
			if themeEsc != "" {
				buf.WriteString(themePrefix)
				buf.WriteString(themeEsc)
				buf.WriteByte('"')
			}
			if paletteEsc != "" {
				buf.WriteString(palettePrefix)
				buf.WriteString(paletteEsc)
				buf.WriteByte('"')
			}
			buf.WriteByte('>')
		case markerTitle:
			if popout {
				buf.WriteString(popoutTitleTag)
			} else {
				buf.WriteString(titleMarker)
			}
		case markerHeadClose:
			buf.WriteString(tokenPrefix)
			buf.WriteString(tokenEsc)
			buf.WriteString(tokenSuffix)
		}
		buf.Write(parts[i+1])
	}
	return buf.Bytes()
}

func renderTemplate(raw []byte, appearance store.UIAppearance, hasSQLiteAppearance bool, token Token, popout bool) []byte {
	if len(raw) == 0 {
		return nil
	}
	if parts, order, err := splitPageMarkers(raw); err == nil {
		return renderSplitTemplate(len(raw), parts, order, appearance, hasSQLiteAppearance, token, popout)
	}
	out := string(raw)
	var attrs []string
	if popout {
		attrs = append(attrs, `data-popout="1"`)
	}
	if hasSQLiteAppearance {
		if appearance.Theme != "" {
			attrs = append(attrs, `data-saved-theme-mode="`+html.EscapeString(appearance.Theme)+`"`)
		}
		if appearance.Palette != "" {
			attrs = append(attrs, `data-saved-palette="`+html.EscapeString(appearance.Palette)+`"`)
		}
	}
	if len(attrs) > 0 {
		out = strings.Replace(out, htmlOpenMarker, `<html lang="en" `+strings.Join(attrs, " ")+`>`, 1)
	}
	if popout {
		out = strings.Replace(out, titleMarker, `<title>`+PopoutWindowTitle+`</title>`, 1)
	}
	tokenMeta := "  <meta name=\"agy-dart-token\" content=\"" + html.EscapeString(string(token)) + "\">\n</head>"
	if strings.Contains(out, headCloseMarker) {
		out = strings.Replace(out, headCloseMarker, tokenMeta, 1)
	}
	return []byte(out)
}

func (p PageRenderer) Render(appearance store.UIAppearance, hasSQLiteAppearance bool, token Token, popout bool) []byte {
	if !p.split {
		return renderTemplate(p.index, appearance, hasSQLiteAppearance, token, popout)
	}
	return renderSplitTemplate(len(p.index), p.parts, p.order, appearance, hasSQLiteAppearance, token, popout)
}
