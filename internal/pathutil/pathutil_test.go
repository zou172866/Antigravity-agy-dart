package pathutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStripNTFS(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`\\?\C:\repo\.env:Zone.Identifier`, `C:/repo/.env`},
		{`\\?\UNC\server\share\dir\file.txt . `, `//server/share/dir/file.txt`},
		{`C:secret.txt:stream.. `, `C:secret.txt`},
		{`a/b./c /d.txt`, `a/b/c/d.txt`},
		{`./../foo`, `./../foo`},
	}
	for _, tc := range cases {
		if got := StripNTFS(tc.in); got != tc.want {
			t.Errorf("StripNTFS(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExpandHome(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "alice")
	if got := ExpandHome("~", home); got != home {
		t.Fatalf("ExpandHome(~) = %q, want %q", got, home)
	}
	if got := ExpandHome("~/.config/app", home); got != filepath.Join(home, ".config", "app") {
		t.Fatalf("ExpandHome(~/.config/app) = %q", got)
	}
	if got := ExpandHome("/etc/hosts", home); got != "/etc/hosts" {
		t.Fatalf("ExpandHome(/etc/hosts) = %q", got)
	}
}

func TestContainsAndKey(t *testing.T) {
	root, err := Resolve("", t.TempDir())
	if err != nil {
		t.Fatalf("Resolve temp dir: %v", err)
	}
	child, err := Resolve(string(root), "sub/file.txt")
	if err != nil {
		t.Fatalf("Resolve child: %v", err)
	}
	sibling := Abs(string(root) + "2")

	if !Contains(root, root) {
		t.Fatalf("Contains(root, root) should be true")
	}
	if !Contains(root, child) {
		t.Fatalf("Contains(root, child) should be true")
	}
	if Contains(root, sibling) {
		t.Fatalf("Contains(root, sibling) should be false")
	}

	if runtime.GOOS == "windows" {
		k := Key(Abs(`C:\Users\Alice\Repo\`))
		if k != "c:/Users/Alice/Repo" {
			t.Fatalf("Key = %q", k)
		}
		upperChild := Abs(strings.ToUpper(string(child)))
		if !Contains(root, upperChild) {
			t.Fatalf("Windows Contains should be case-insensitive")
		}
	}
}

func TestConfirmRootAndResolveSafe(t *testing.T) {
	tmp := t.TempDir()
	outside := t.TempDir()

	root, err := ConfirmRoot(tmp)
	if err != nil {
		t.Fatalf("ConfirmRoot failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	sp, err := root.ResolveSafe("sub/newfile.txt")
	if err != nil {
		t.Fatalf("ResolveSafe valid new file failed: %v", err)
	}
	if sp.Rel() != "sub/newfile.txt" {
		t.Fatalf("SafePath.Rel() = %q, want sub/newfile.txt", sp.Rel())
	}

	if _, err := root.ResolveSafe("../escape.txt"); err == nil {
		t.Fatalf("expected error for ../escape.txt")
	}
	if _, err := root.ResolveSafe(filepath.Join(outside, "x.txt")); err == nil {
		t.Fatalf("expected error for outside path")
	}

	linkPath := filepath.Join(tmp, "escape_link")
	if err := os.Symlink(outside, linkPath); err == nil {
		if _, err := root.ResolveSafe("escape_link/secret.txt"); err == nil {
			t.Fatalf("expected symlink escape to be rejected")
		}
	}
}

func TestInsideInstalledPlugin(t *testing.T) {
	p1 := Abs(`/home/u/.agents/plugins/agy-dart/fast/mcp-server.mjs`)
	if !InsideInstalledPlugin(p1) {
		t.Fatalf("expected InsideInstalledPlugin(%q) = true", p1)
	}
	p2 := Abs(`/home/u/.t3/userdata/providers/antigravity/abc/.gemini/config/plugins/agy-dart`)
	if !InsideInstalledPlugin(p2) {
		t.Fatalf("expected InsideInstalledPlugin(%q) = true", p2)
	}
	extra := Abs(`/opt/custom-plugin`)
	if !InsideInstalledPlugin(Abs(`/opt/custom-plugin/sub/file.go`), extra) {
		t.Fatalf("expected InsideInstalledPlugin with extraRoot = true")
	}
	if InsideInstalledPlugin(Abs(`/home/u/projects/agy-dart/main.go`)) {
		t.Fatalf("expected normal workspace path = false")
	}
}

func TestUnshimScoop(t *testing.T) {
	dir := t.TempDir()
	realBin := filepath.Join(dir, "apps", "rg.exe")
	if err := os.MkdirAll(filepath.Dir(realBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realBin, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}

	shimExe := filepath.Join(dir, "rg.exe")
	shimFile := filepath.Join(dir, "rg.shim")
	if err := os.WriteFile(shimFile, []byte("path = \""+realBin+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := UnshimScoop(shimExe); got != realBin {
		t.Fatalf("UnshimScoop = %q, want %q", got, realBin)
	}

	if err := os.WriteFile(shimFile, []byte("path = \""+realBin+"\"\nargs = --foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UnshimScoop(shimExe); got != shimExe {
		t.Fatalf("UnshimScoop with args = %q, want %q", got, shimExe)
	}
}
