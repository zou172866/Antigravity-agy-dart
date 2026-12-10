package archtest

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type goModule struct {
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Dir     string `json:"Dir"`
	Main    bool   `json:"Main"`
}

func TestThirdPartyLicensesStrictMITBSD(t *testing.T) {
	cmd := exec.Command("go", "list", "-m", "-json", "all")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -m -json all failed: %v\n%s", err, string(out))
	}

	dlDir := t.TempDir()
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

		licName, licText := readModuleLicense(t, mod.Dir, mod.Path)
		kind, ok := classifyLicense(licText)
		if !ok {
			t.Fatalf("module %s (%s) has disallowed or unrecognized license: %s", mod.Path, licName, kind)
		}
	}
}

func readModuleLicense(t *testing.T, dir, modPath string) (string, string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read module dir %s (%s): %v", dir, modPath, err)
	}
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
			return e.Name(), string(data)
		}
	}
	t.Fatalf("module %s in %s has no LICENSE/COPYING file", modPath, dir)
	return "", ""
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
