package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
)

const (
	binShimMarker       = "agy-dart-bin-shim"
	maxBinShimBytes     = 8 * 1024
	posixShimBaseName   = "agy-dart"
	windowsShimBaseName = "agy-dart.cmd"
)

func resolveBinShimDir(l Layout, env config.Env, opts Options) (pathutil.Abs, error) {
	if strings.TrimSpace(opts.BinShimDir) != "" {
		expanded := pathutil.ExpandHome(strings.TrimSpace(opts.BinShimDir), string(l.Home))
		cwd := ""
		if env != nil {
			cwd = env.Cwd()
		}
		return pathutil.Resolve(cwd, expanded)
	}
	return pathutil.Abs(filepath.Join(string(l.Home), ".local", "bin")), nil
}

func shimTargetBinary(l Layout, targets []Target) pathutil.Abs {
	for _, t := range targets {
		if t.Name() == TargetAgy {
			if l.PluginBin != "" {
				return l.PluginBin
			}
		}
	}
	if l.Bin != "" {
		return l.Bin
	}
	return l.PluginBin
}

func shimFileNamesForOS() []string {
	if runtime.GOOS == "windows" {
		return []string{windowsShimBaseName, posixShimBaseName}
	}
	return []string{posixShimBaseName}
}

func hasBinShimMarker(raw []byte) bool {
	if len(raw) > maxBinShimBytes {
		return false
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "# "+binShimMarker || strings.EqualFold(t, "@rem "+binShimMarker) || strings.EqualFold(t, "rem "+binShimMarker) {
			return true
		}
	}
	return false
}

func renderPosixBinShim(targetBin string) string {
	ref := targetBin
	if runtime.GOOS == "windows" {
		ref = filepath.ToSlash(targetBin)
	}
	escaped := strings.ReplaceAll(ref, `'`, `'\''`)
	return strings.Join([]string{
		"#!/usr/bin/env sh",
		"# " + binShimMarker,
		fmt.Sprintf("exec '%s' \"$@\"", escaped),
		"",
	}, "\n")
}

func renderWindowsCmdBinShim(targetBin string) (string, error) {
	if strings.ContainsAny(targetBin, "\r\n\x00\"") {
		return "", fmt.Errorf("unsafe character in bin shim target path %q", targetBin)
	}
	escaped := strings.ReplaceAll(targetBin, "%", "%%")
	return strings.Join([]string{
		"@rem " + binShimMarker,
		"@setlocal DisableDelayedExpansion",
		fmt.Sprintf("@\"%s\" %%*", escaped),
		"",
	}, "\r\n"), nil
}

func checkBinShimWritable(shimPath string) error {
	info, err := os.Lstat(shimPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to overwrite non-agy-dart file at bin shim path %s", shimPath)
	}
	if info.Size() > maxBinShimBytes {
		return fmt.Errorf("refusing to overwrite non-agy-dart file at bin shim path %s", shimPath)
	}
	raw, err := os.ReadFile(shimPath)
	if err != nil {
		return err
	}
	if !hasBinShimMarker(raw) {
		return fmt.Errorf("refusing to overwrite non-agy-dart file at bin shim path %s", shimPath)
	}
	return nil
}

func checkBinShimPreconditions(shimDir pathutil.Abs) error {
	for _, name := range shimFileNamesForOS() {
		if err := checkBinShimWritable(filepath.Join(string(shimDir), name)); err != nil {
			return err
		}
	}
	return nil
}

func installBinShims(shimDir pathutil.Abs, targetBin pathutil.Abs) (int, error) {
	if err := checkBinShimPreconditions(shimDir); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(string(shimDir), 0o755); err != nil {
		return 0, err
	}
	changed := 0
	for _, name := range shimFileNamesForOS() {
		shimPath := filepath.Join(string(shimDir), name)
		var content string
		if name == windowsShimBaseName {
			var err error
			content, err = renderWindowsCmdBinShim(string(targetBin))
			if err != nil {
				return changed, err
			}
		} else {
			content = renderPosixBinShim(string(targetBin))
		}
		prev, rerr := os.ReadFile(shimPath)
		if rerr == nil && string(prev) == content {
			continue
		}
		if err := writeFileAtomic(shimPath, []byte(content), 0o755); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

func uninstallBinShims(shimDir pathutil.Abs) (int, error) {
	changed := 0
	for _, name := range shimFileNamesForOS() {
		shimPath := filepath.Join(string(shimDir), name)
		info, err := os.Lstat(shimPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return changed, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxBinShimBytes {
			continue
		}
		raw, err := os.ReadFile(shimPath)
		if err != nil {
			continue
		}
		if !hasBinShimMarker(raw) {
			continue
		}
		if err := os.Remove(shimPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
