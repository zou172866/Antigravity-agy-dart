package sidecar

import (
	"bytes"
	"html"
	"io/fs"
	"strings"

	"agy-dart/internal/store"
)

const PopoutWindowTitle = "agy-dart Dynamic Island"

type PageRenderer struct {
	index   []byte
	version string
}

func NewPageRenderer(assets fs.FS, version string) (PageRenderer, error) {
	raw, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return PageRenderer{}, err
	}
	withVer := bytes.Replace(
		raw,
		[]byte(`id="dashboard-version">--</span>`),
		[]byte(`id="dashboard-version">v`+html.EscapeString(version)+`</span>`),
		1,
	)
	return PageRenderer{
		index:   withVer,
		version: version,
	}, nil
}

func (p PageRenderer) Render(appearance store.UIAppearance, hasSQLiteAppearance bool, token Token, popout bool) []byte {
	out := string(p.index)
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
		out = strings.Replace(out, `<html lang="en">`, `<html lang="en" `+strings.Join(attrs, " ")+`>`, 1)
	}
	if popout {
		out = strings.Replace(out, `<title>agy-dart Context Inspector</title>`, `<title>`+PopoutWindowTitle+`</title>`, 1)
	}
	tokenMeta := "  <meta name=\"agy-dart-token\" content=\"" + html.EscapeString(string(token)) + "\">\n</head>"
	if strings.Contains(out, "</head>") {
		out = strings.Replace(out, "</head>", tokenMeta, 1)
	}
	return []byte(out)
}
