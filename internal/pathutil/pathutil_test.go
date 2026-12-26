package pathutil

import (
	"os"
	"os/exec"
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

func TestWindowsDirectoryJunctionResolution(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only directory junction test")
	}

	ws := t.TempDir()
	outside := t.TempDir()
	outsideSub := filepath.Join(outside, "sub")
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideSub, "file.txt")
	if err := os.WriteFile(outsideFile, []byte("outside secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	jn := filepath.Join(ws, "jn")
	out, err := exec.Command("cmd", "/c", "mklink", "/J", jn, outside).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J failed: %v\n%s", err, string(out))
	}
	t.Cleanup(func() { _ = os.Remove(jn) })

	outsideReal, err := Real(Abs(outside))
	if err != nil {
		t.Fatalf("Real(outside) failed: %v", err)
	}
	jnReal, err := Real(Abs(jn))
	if err != nil {
		t.Fatalf("Real(jn) failed: %v", err)
	}
	if !strings.EqualFold(string(jnReal), string(outsideReal)) {
		t.Fatalf("Real(jn) = %q, want %q", jnReal, outsideReal)
	}

	jnFileReal, err := Real(Abs(filepath.Join(jn, "sub", "file.txt")))
	if err != nil {
		t.Fatalf("Real(jn/sub/file.txt) failed: %v", err)
	}
	wantFileReal := filepath.Join(string(outsideReal), "sub", "file.txt")
	if !strings.EqualFold(string(jnFileReal), wantFileReal) {
		t.Fatalf("Real(jn/sub/file.txt) = %q, want %q", jnFileReal, wantFileReal)
	}

	root, err := ConfirmRoot(ws)
	if err != nil {
		t.Fatalf("ConfirmRoot(ws) failed: %v", err)
	}
	for _, escapeRel := range []string{"jn", "jn/sub/file.txt", "jn/sub/nonexistent.txt"} {
		if sp, err := root.ResolveSafe(escapeRel); err == nil {
			t.Fatalf("ResolveSafe(%q) unexpectedly succeeded through junction: %+v", escapeRel, sp)
		} else if !strings.Contains(err.Error(), "escapes root") {
			t.Fatalf("ResolveSafe(%q) err = %v, want escape error", escapeRel, err)
		}
	}

	// Internal junction within workspace should still resolve cleanly inside root.
	insideDir := filepath.Join(ws, "real_sub")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	insideFile := filepath.Join(insideDir, "ok.txt")
	if err := os.WriteFile(insideFile, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	insideJn := filepath.Join(ws, "in_jn")
	outIn, err := exec.Command("cmd", "/c", "mklink", "/J", insideJn, insideDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J internal failed: %v\n%s", err, string(outIn))
	}
	t.Cleanup(func() { _ = os.Remove(insideJn) })
	if sp, err := root.ResolveSafe("in_jn/ok.txt"); err != nil {
		t.Fatalf("ResolveSafe(in_jn/ok.txt) failed: %v", err)
	} else if !strings.EqualFold(string(sp.Real()), string(func() Abs { r, _ := Real(Abs(insideFile)); return r }())) {
		t.Fatalf("internal junction Real = %q", sp.Real())
	}

	// Volume GUID junction (mklink /J ws\vjunc \\?\Volume{...}\...\outside) MUST also resolve
	// to the real DOS target path and be rejected as an escape (including nonexistent children).
	volDrive := filepath.VolumeName(string(outsideReal))
	if len(volDrive) == 2 && volDrive[1] == ':' {
		volOut, vErr := exec.Command("mountvol", volDrive+`\`, "/L").CombinedOutput()
		volGUID := strings.TrimSpace(string(volOut))
		if vErr == nil && strings.HasPrefix(strings.ToLower(volGUID), `\\?\volume{`) {
			relWithoutDrive := strings.TrimLeft(string(outsideReal)[len(volDrive):], `\`)
			volTarget := strings.TrimRight(volGUID, `\`) + `\` + relWithoutDrive
			vjn := filepath.Join(ws, "vjunc")
			outV, mkErr := exec.Command("cmd", "/c", "mklink", "/J", vjn, volTarget).CombinedOutput()
			if mkErr != nil {
				t.Fatalf("mklink /J volume GUID failed: %v\n%s", mkErr, string(outV))
			}
			t.Cleanup(func() { _ = os.Remove(vjn) })

			vjnReal, rErr := Real(Abs(vjn))
			if rErr != nil {
				t.Fatalf("Real(vjunc) failed: %v", rErr)
			}
			if !strings.EqualFold(string(vjnReal), string(outsideReal)) {
				t.Fatalf("Real(vjunc) = %q, want %q", vjnReal, outsideReal)
			}
			vjnFileReal, rErr := Real(Abs(filepath.Join(vjn, "sub", "file.txt")))
			if rErr != nil {
				t.Fatalf("Real(vjunc/sub/file.txt) failed: %v", rErr)
			}
			if !strings.EqualFold(string(vjnFileReal), wantFileReal) {
				t.Fatalf("Real(vjunc/sub/file.txt) = %q, want %q", vjnFileReal, wantFileReal)
			}
			for _, escapeRel := range []string{"vjunc", "vjunc/sub/file.txt", "vjunc/pwn.txt", "vjunc/newdir/deep.txt"} {
				if sp, err := root.ResolveSafe(escapeRel); err == nil {
					t.Fatalf("ResolveSafe(%q) unexpectedly succeeded through Volume GUID junction: %+v", escapeRel, sp)
				} else if !strings.Contains(err.Error(), "escapes root") {
					t.Fatalf("ResolveSafe(%q) err = %v, want escape error", escapeRel, err)
				}
			}
		}
	}
}
