package archtest

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type goModule struct {
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Dir     string `json:"Dir"`
	Main    bool   `json:"Main"`
}

func linkedExternalModules(t *testing.T, root string, patterns ...string) map[string]string {
	t.Helper()
	args := append([]string{"list", "-f", "{{if and .Module (not .Module.Main)}}{{.Module.Path}} {{.Module.Version}}{{end}}", "-deps"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	seen := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		modPath := fields[0]
		modVer := ""
		if len(fields) > 1 {
			modVer = fields[1]
		}
		seen[modPath] = modVer
	}
	if len(seen) == 0 {
		t.Fatalf("go %s returned 0 linked external modules (broken cwd or query)", strings.Join(args, " "))
	}
	return seen
}

func TestThirdPartyLicensesStrictMITBSD(t *testing.T) {
	root := repoRootDir(t)
	linked := linkedExternalModules(t, root, "-test", "./...")
	for m, v := range linkedExternalModules(t, root, "./cmd/...") {
		linked[m] = v
	}

	cmd := exec.Command("go", "list", "-m", "-json", "all")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -m -json all failed: %v\n%s", err, string(out))
	}

	dlDir := t.TempDir()
	checkedLinked := 0
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var mod goModule
		err := dec.Decode(&mod)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode go list -m output: %v", err)
		}
		if mod.Main {
			continue
		}
		// Only modules actually compiled/linked into our packages, commands, or tests
		// enter the artifact; upstream test-only modules in the MVS graph are skipped
		// here and guaranteed unlinked by linkedExternalModules above.
		if _, isLinked := linked[mod.Path]; !isLinked {
			continue
		}
		checkedLinked++
		if mod.Dir == "" {
			spec := mod.Path
			if mod.Version != "" {
				spec = mod.Path + "@" + mod.Version
			}
			dl := exec.Command("go", "mod", "download", "-json", spec)
			dl.Dir = dlDir
			dlOut, dlErr := dl.CombinedOutput()
			if dlErr != nil {
				t.Fatalf("module %s has empty Dir and go mod download failed: %v\n%s", mod.Path, dlErr, string(dlOut))
			}
			var downloaded goModule
			if err := json.Unmarshal(dlOut, &downloaded); err != nil || downloaded.Dir == "" {
				t.Fatalf("module %s still has empty Dir after download: %v", mod.Path, err)
			}
			mod.Dir = downloaded.Dir
		}

		licFiles := readModuleLicenses(t, mod.Dir, mod.Path)
		for _, lf := range licFiles {
			kind, ok := classifyLicense(lf.text)
			if !ok {
				t.Fatalf("linked module %s (%s) has disallowed or unrecognized license: %s", mod.Path, lf.name, kind)
			}
		}
	}
	if checkedLinked != len(linked) {
		t.Fatalf("checked %d linked modules, want %d (missing from go list -m all)", checkedLinked, len(linked))
	}
}

type licenseFile struct {
	name string
	text string
}

func readModuleLicenses(t *testing.T, dir, modPath string) []licenseFile {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read module dir %s (%s): %v", dir, modPath, err)
	}
	var out []licenseFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		upper := strings.ToUpper(e.Name())
		if strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING") {
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatalf("read license %s for %s: %v", e.Name(), modPath, err)
			}
			out = append(out, licenseFile{name: e.Name(), text: string(data)})
		}
	}
	if len(out) == 0 {
		t.Fatalf("module %s in %s has no LICENSE/COPYING file", modPath, dir)
	}
	return out
}

func TestClassifyLicenseRejectsForbidden(t *testing.T) {
	if kind, ok := classifyLicense("Apache License Version 2.0"); ok || kind != "Apache-2.0" {
		t.Fatalf("expected Apache-2.0 rejected, got (%q, %v)", kind, ok)
	}
	if kind, ok := classifyLicense("GNU General Public License v3"); ok || kind != "GPL" {
		t.Fatalf("expected GPL rejected, got (%q, %v)", kind, ok)
	}
	if kind, ok := classifyLicense("Permission is hereby granted, free of charge"); !ok || kind != "MIT" {
		t.Fatalf("expected MIT accepted, got (%q, %v)", kind, ok)
	}
}

func classifyLicense(text string) (string, bool) {
	lower := strings.Join(strings.Fields(strings.ToLower(text)), " ")

	forbidden := []struct {
		marker string
		name   string
	}{
		{"apache license", "Apache-2.0"},
		{"gnu affero general public license", "AGPL"},
		{"gnu lesser general public license", "LGPL"},
		{"gnu general public license", "GPL"},
		{"mozilla public license", "MPL"},
		{"elastic license", "ELv2"},
		{"business source license", "BUSL"},
	}
	for _, f := range forbidden {
		if strings.Contains(lower, f.marker) {
			return f.name, false
		}
	}

	switch {
	case strings.Contains(lower, "mit no attribution"):
		return "MIT-0", true
	case strings.Contains(lower, "permission is hereby granted, free of charge"):
		return "MIT", true
	case strings.Contains(lower, "redistribution and use in source and binary forms, with or without modification"):
		if strings.Contains(lower, "neither the name") || strings.Contains(lower, "names of its contributors") {
			return "BSD-3-Clause", true
		}
		return "BSD-2-Clause", true
	case strings.Contains(lower, "permission to use, copy, modify, and/or distribute this software for any purpose with or without fee"):
		return "ISC", true
	case strings.Contains(lower, "this is free and unencumbered software released into the public domain") ||
		strings.Contains(lower, "cc0 1.0 universal"):
		return "Public-Domain", true
	default:
		return "unrecognized", false
	}
}

func TestThirdPartyNoticesCoversLinkedGoModules(t *testing.T) {
	root := repoRootDir(t)
	noticesRaw, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatalf("read THIRD_PARTY_NOTICES.md: %v", err)
	}
	notices := string(noticesRaw)

	cmd := exec.Command("go", "list", "-f", "{{if and .Module (not .Module.Main)}}{{.Module.Path}} {{.Module.Version}}{{end}}", "-deps", "./cmd/...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/... failed: %v\n%s", err, string(out))
	}

	seen := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		modPath := fields[0]
		modVer := ""
		if len(fields) > 1 {
			modVer = fields[1]
		}
		seen[modPath] = modVer
	}
	if len(seen) == 0 {
		t.Fatal("expected at least one linked external Go module")
	}

	var mods []string
	for m := range seen {
		mods = append(mods, m)
	}
	sort.Strings(mods)

	for _, modPath := range mods {
		if !containsModuleToken(notices, modPath) {
			t.Errorf("THIRD_PARTY_NOTICES.md missing linked Go module %q", modPath)
		}
		if ver := seen[modPath]; ver != "" && !strings.Contains(notices, ver) {
			t.Errorf("THIRD_PARTY_NOTICES.md missing version %q for linked Go module %q", ver, modPath)
		}
	}
}

func containsModuleToken(doc, modPath string) bool {
	idx := 0
	for {
		found := strings.Index(doc[idx:], modPath)
		if found < 0 {
			return false
		}
		start := idx + found
		end := start + len(modPath)
		leftOK := start == 0 || !isModTokenChar(doc[start-1])
		rightOK := end == len(doc) || !isModTokenChar(doc[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isModTokenChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_' || b == '.' || b == '/'
}
