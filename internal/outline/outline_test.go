package outline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/utf8cap"
)

func TestSymbolsMultiLanguageAndDepth(t *testing.T) {
	goSrc := `package demo

type Server struct {
	Port int
}

func (s *Server) Start(addr string) error {
	return nil
}

func Helper(x int) int {
	return x + 1
}
`
	syms := Symbols("server.go", []byte(goSrc), 0)
	if len(syms) != 3 {
		t.Fatalf("go symbols = %d, want 3: %+v", len(syms), syms)
	}
	if syms[0].Name != "Server" || syms[0].Kind != "struct" {
		t.Fatalf("unexpected first go symbol: %+v", syms[0])
	}
	if syms[1].Kind != "method" || syms[1].Name != "Server.Start" || !strings.Contains(syms[1].Signature, "Start(addr string) error") {
		t.Fatalf("unexpected go method symbol: %+v", syms[1])
	}

	twoGoSrc := `package demo

type A struct{}
type B struct{}
type Box[T any] struct{ v T }

func (a *A) Run() int { return 1 }
func (b B) Run() int { return 2 }
func (x *Box[T]) Run() {}
`
	twoSyms := Symbols("two.go", []byte(twoGoSrc), 0)
	if len(twoSyms) != 6 || twoSyms[3].Name != "A.Run" || twoSyms[4].Name != "B.Run" || twoSyms[5].Name != "Box.Run" {
		t.Fatalf("unexpected qualified Go receiver methods: %+v", twoSyms)
	}

	tsSrc := `export class Widget {
  render(width: number): string {
    return "";
  }
}
export const helper = (a: string): boolean => true;
`
	tsSyms := Symbols("widget.ts", []byte(tsSrc), 0)
	if len(tsSyms) != 2 || len(tsSyms[0].Children) != 1 {
		t.Fatalf("ts symbols = %+v", tsSyms)
	}
	if tsSyms[0].Children[0].Name != "render" || !strings.Contains(tsSyms[0].Children[0].Signature, "render(width: number): string") {
		t.Fatalf("unexpected ts method: %+v", tsSyms[0].Children[0])
	}
	tsTop := Symbols("widget.ts", []byte(tsSrc), 1)
	if len(tsTop[0].Children) != 0 {
		t.Fatalf("expected children pruned at maxDepth=1, got %+v", tsTop[0].Children)
	}

	pySrc := `class Worker:
    def run(self, x: int) -> bool:
        return True

def main():
    pass
`
	pySyms := Symbols("worker.py", []byte(pySrc), 0)
	if len(pySyms) != 2 || len(pySyms[0].Children) != 1 || pySyms[0].Children[0].Name != "run" {
		t.Fatalf("py symbols = %+v", pySyms)
	}

	rsSrc := `pub struct Store {
    n: usize,
}
impl Store {
    pub fn get(&self, id: u64) -> Option<u64> {
        None
    }
}
`
	rsSyms := Symbols("store.rs", []byte(rsSrc), 0)
	if len(rsSyms) != 2 || rsSyms[1].Kind != "impl" || len(rsSyms[1].Children) != 1 {
		t.Fatalf("rs symbols = %+v", rsSyms)
	}

	rsUnitAndGeneric := `pub struct A;
impl A {
    pub fn run(&self) -> i32 {
        1
    }
}
pub struct B<T>(T);
impl<T: Clone> Display for mod_x::B<T> {
    fn run(&self) -> i32 {
        2
    }
}
`
	rsUG := Symbols("r.rs", []byte(rsUnitAndGeneric), 0)
	if len(rsUG) != 4 || rsUG[1].Kind != "impl" || rsUG[1].Name != "A" || len(rsUG[1].Children) != 1 || rsUG[1].Children[0].Name != "run" ||
		rsUG[3].Kind != "impl" || rsUG[3].Name != "B" || len(rsUG[3].Children) != 1 || rsUG[3].Children[0].Name != "run" {
		t.Fatalf("unexpected Rust unit/generic impl symbols: %+v", rsUG)
	}
}

func TestSymbolsMarkdownJSONYAMLDiffAndRenderBudget(t *testing.T) {
	mdSrc := "# Title\n```go\n# Not a heading\n```\n## Sub\n"
	mdSyms := Symbols("README.md", []byte(mdSrc), 0)
	if len(mdSyms) != 1 || len(mdSyms[0].Children) != 1 || mdSyms[0].Children[0].Name != "Sub" {
		t.Fatalf("markdown symbols = %+v", mdSyms)
	}

	jsonSrc := "{\n  \"name\": \"agy-dart\",\n  \"version\": \"1.0\"\n}\n"
	jsonSyms := Symbols("package.json", []byte(jsonSrc), 0)
	if len(jsonSyms) != 2 || jsonSyms[0].Name != "name" || jsonSyms[1].Name != "version" {
		t.Fatalf("json symbols = %+v", jsonSyms)
	}

	yamlSrc := "service:\n  port: 8080\n  host: localhost\n"
	yamlSyms := Symbols("cfg.yaml", []byte(yamlSrc), 0)
	if len(yamlSyms) != 1 || len(yamlSyms[0].Children) != 2 {
		t.Fatalf("yaml symbols = %+v", yamlSyms)
	}

	diffSrc := `diff --git a/foo.go b/foo.go
--- a/foo.go
+++ b/foo.go
@@ -10,3 +10,4 @@ func Foo()
 context
+added
`
	diffSyms := Symbols("fix.patch", []byte(diffSrc), 0)
	if len(diffSyms) != 1 || diffSyms[0].Name != "foo.go" || len(diffSyms[0].Children) != 1 {
		t.Fatalf("diff symbols = %+v", diffSyms)
	}

	budget := utf8cap.Budget(60)
	out := Render("README.md", 5, mdSyms, budget)
	if utf8cap.EscapedLen(out) > int(budget) {
		t.Fatalf("Render exceeded budget: len=%d > %d\n%s", utf8cap.EscapedLen(out), budget, out)
	}
}

func TestRepoMapAndBuildCoreHubs(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("go.mod", "module example.com/demo\n\ngo 1.26\n")
	mustWrite("internal/core/core.go", "package core\nfunc Core() {}\n")
	mustWrite("internal/a/a.go", "package a\nimport \"example.com/demo/internal/core\"\n")
	mustWrite("internal/b/b.go", "package b\nimport \"example.com/demo/internal/core\"\n")
	mustWrite("cmd/main.go", "package main\nimport (\n\t\"example.com/demo/internal/a\"\n\t\"example.com/demo/internal/core\"\n)\n")

	tree, err := RepoMap(dir, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Files < 4 || tree.Dirs < 3 {
		t.Fatalf("unexpected tree counts: files=%d dirs=%d", tree.Files, tree.Dirs)
	}

	hubs, err := BuildCoreHubs(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hubs) < 2 {
		t.Fatalf("expected at least 2 hubs, got %+v", hubs)
	}
	if hubs[0].RelPosix != "internal/core/core.go" || hubs[0].InDegree != 3 {
		t.Fatalf("expected internal/core/core.go with inDegree 3 as top hub, got %+v", hubs[0])
	}
}
