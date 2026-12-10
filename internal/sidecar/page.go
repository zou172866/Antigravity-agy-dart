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

type PageRenderer struct {
	index   []byte
	version string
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

	return PageRenderer{
		index:   withVer,
		version: version,
	}, nil
}

func renderTemplate(raw []byte, appearance store.UIAppearance, hasSQLiteAppearance bool, token Token, popout bool) []byte {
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
	return renderTemplate(p.index, appearance, hasSQLiteAppearance, token, popout)
}
