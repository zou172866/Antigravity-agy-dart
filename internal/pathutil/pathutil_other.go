//go:build !windows

package pathutil

import "path/filepath"

func realPath(p Abs) (Abs, error) {
	resolved, err := filepath.EvalSymlinks(string(p))
	if err != nil {
		return "", err
	}
	return Abs(filepath.Clean(stripExtendedPrefix(resolved))), nil
}
