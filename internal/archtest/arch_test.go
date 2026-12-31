package archtest

import (
	"bytes"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"testing"
)

const modPrefix = "agy-dart/"

type goPackage struct {
	ImportPath   string   `json:"ImportPath"`
	Imports      []string `json:"Imports"`
	TestImports  []string `json:"TestImports"`
	XTestImports []string `json:"XTestImports"`
}

var pkgLayer = map[string]int{
	"agy-dart":                       0,
	"agy-dart/internal/buildinfo":    0,
	"agy-dart/internal/diag":         0,
	"agy-dart/internal/lockfile":     0,
	"agy-dart/internal/lazyre":       0,
	"agy-dart/internal/utf8cap":      0,
	"agy-dart/internal/stablejson":   0,
	"agy-dart/internal/pathutil":     0,
	"agy-dart/internal/identity":     0,
	"agy-dart/internal/textdiff":     0,
	"agy-dart/internal/cli":          0,
	"agy-dart/internal/checkid":      0,
	"agy-dart/internal/coexist":      0,
	"agy-dart/internal/mcpipc":       0,
	"agy-dart/internal/lease":        1,
	"agy-dart/internal/keepalive":    1,
	"agy-dart/internal/sqlite":       2,
	"agy-dart/internal/config":       2,
	"agy-dart/internal/proc":         2,
	"agy-dart/internal/ignore":       2,
	"agy-dart/internal/security":     2,
	"agy-dart/internal/store":        3,
	"agy-dart/internal/mcp":          3,
	"agy-dart/internal/sandbox":      3,
	"agy-dart/internal/index":        3,
	"agy-dart/internal/search":       3,
	"agy-dart/internal/slice":        3,
	"agy-dart/internal/edit":         3,
	"agy-dart/internal/outline":      3,
	"agy-dart/internal/filters":      3,
	"agy-dart/internal/transcript":   3,
	"agy-dart/internal/hostapi":      3,
	"agy-dart/internal/notify":       3,
	"agy-dart/internal/watchdog":     4,
	"agy-dart/internal/clifilter":    4,
	"agy-dart/internal/handoff":      4,
	"agy-dart/internal/memorybank":   4,
	"agy-dart/internal/update":       4,
	"agy-dart/internal/quota":        4,
	"agy-dart/internal/workspace":    4,
	"agy-dart/internal/mcpdaemon":    4,
	"agy-dart/internal/hooks":        5,
	"agy-dart/internal/fasttools":    5,
	"agy-dart/internal/contexttools": 5,
	"agy-dart/internal/sidecar":      5,
	"agy-dart/internal/installer":    5,
	"agy-dart/internal/devtools":     5,
	"agy-dart/internal/islandwin":    5,
	"agy-dart/cmd/agy-dart":          6,
	"agy-dart/cmd/agy-dart-upgrade":  6,
	"agy-dart/cmd/agy-dart-shim":     6,
	"agy-dart/cmd/gen-ui-types":      6,
	"agy-dart/internal/archtest":     6,
}

var sameRowAllow = map[string]map[string]bool{
	"agy-dart/internal/keepalive": {
		"agy-dart/internal/lease": true,
	},
	"agy-dart/internal/search": {
		"agy-dart/internal/index": true,
	},
	"agy-dart/internal/slice": {
		"agy-dart/internal/index": true,
	},
	"agy-dart/internal/checkid": {
		"agy-dart/internal/lazyre": true,
	},
	"agy-dart/internal/identity": {
		"agy-dart/internal/lazyre": true,
	},
	"agy-dart/internal/pathutil": {
		"agy-dart/internal/lazyre": true,
	},
}

func TestImportDAGAndSQLiteBoundary(t *testing.T) {
	pkgs := loadPackages(t)

	for _, pkg := range pkgs {
		srcLayer, known := pkgLayer[pkg.ImportPath]
		if !known {
			t.Fatalf("package %q is not registered in archtest pkgLayer DAG", pkg.ImportPath)
		}

		allImports := make([]string, 0, len(pkg.Imports)+len(pkg.TestImports)+len(pkg.XTestImports))
		allImports = append(allImports, pkg.Imports...)
		allImports = append(allImports, pkg.TestImports...)
		allImports = append(allImports, pkg.XTestImports...)

		for _, imp := range allImports {
			if imp == "github.com/ncruces/go-sqlite3/embed" {
				t.Fatalf("package %q imports forbidden github.com/ncruces/go-sqlite3/embed (writes to stderr)", pkg.ImportPath)
			}
			if strings.HasPrefix(imp, "github.com/ncruces/go-sqlite3") && pkg.ImportPath != "agy-dart/internal/sqlite" {
				t.Fatalf("package %q imports %q; only agy-dart/internal/sqlite may import ncruces/go-sqlite3", pkg.ImportPath, imp)
			}

			if imp != "agy-dart" && !strings.HasPrefix(imp, modPrefix) {
				continue
			}

			dstLayer, dstKnown := pkgLayer[imp]
			if !dstKnown {
				t.Fatalf("package %q imports unknown internal package %q", pkg.ImportPath, imp)
			}

			if imp == "agy-dart" && srcLayer < 5 {
				t.Fatalf("package %q (layer %d) cannot import root embed package agy-dart (L4+ only)", pkg.ImportPath, srcLayer)
			}

			if dstLayer < srcLayer {
				continue
			}
			if dstLayer == srcLayer && sameRowAllow[pkg.ImportPath][imp] {
				continue
			}
			t.Fatalf("forbidden import edge: %q (L%d) -> %q (L%d)", pkg.ImportPath, srcLayer, imp, dstLayer)
		}
	}
}

func loadPackages(t *testing.T) []goPackage {
	t.Helper()
	cmd := exec.Command("go", "list", "-json", "./...")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -json ./... failed: %v\n%s", err, string(out))
	}

	var pkgs []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg goPackage
		err := dec.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, pkg)
	}
	return pkgs
}
