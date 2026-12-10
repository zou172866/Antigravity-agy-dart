package agydart

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
)

//go:embed all:sidecars/dashboard/index.html all:sidecars/dashboard/ui sidecars/dashboard/popout-island-win.ps1 sidecars/dashboard/popout-island-mac.js
var dashboard embed.FS

//go:embed context/ui/diagnostics.html
var diagnostics []byte

//go:embed all:skills all:rules dsh/plugin.mjs plugin.json
var bundle embed.FS

var diagnosticsAppInfoRe = regexp.MustCompile(`<script\s+type="application/json"\s+id="agy-app-info">\s*\{\s*"name"\s*:\s*"agy-dart-diagnostics"\s*,\s*"version"\s*:\s*"__AGY_DART_VERSION__"\s*\}\s*</script>`)

func Dashboard() fs.FS {
	sub, err := fs.Sub(dashboard, "sidecars/dashboard")
	if err != nil {
		panic(fmt.Sprintf("agydart: sub sidecars/dashboard: %v", err))
	}
	return sub
}

func Diagnostics(version string) []byte {
	matches := diagnosticsAppInfoRe.FindAllIndex(diagnostics, -1)
	if len(matches) != 1 {
		panic(fmt.Sprintf("agydart: expected 1 agy-app-info placeholder in diagnostics.html, got %d", len(matches)))
	}
	quotedVer, err := json.Marshal(version)
	if err != nil {
		panic(fmt.Sprintf("agydart: marshal version: %v", err))
	}
	replacement := []byte(fmt.Sprintf(`<script type="application/json" id="agy-app-info">{"name":"agy-dart-diagnostics","version":%s}</script>`, quotedVer))
	out := make([]byte, 0, len(diagnostics)+len(replacement))
	out = append(out, diagnostics[:matches[0][0]]...)
	out = append(out, replacement...)
	out = append(out, diagnostics[matches[0][1]:]...)
	return out
}

func Bundle() fs.FS {
	return bundle
}

func PopoutIslandWinScript() []byte {
	data, err := dashboard.ReadFile("sidecars/dashboard/popout-island-win.ps1")
	if err != nil {
		panic(fmt.Sprintf("agydart: read popout-island-win.ps1: %v", err))
	}
	return data
}

func PopoutIslandMacScript() []byte {
	data, err := dashboard.ReadFile("sidecars/dashboard/popout-island-mac.js")
	if err != nil {
		panic(fmt.Sprintf("agydart: read popout-island-mac.js: %v", err))
	}
	return data
}
