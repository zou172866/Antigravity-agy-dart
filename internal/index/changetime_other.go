//go:build !linux && !darwin && !windows

package index

import "io/fs"

func fileChangeTime(_ string, _ fs.FileInfo) int64 {
	return 0
}
