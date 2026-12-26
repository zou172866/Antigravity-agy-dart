//go:build darwin

package index

import (
	"io/fs"
	"syscall"
)

func fileChangeTime(_ string, info fs.FileInfo) int64 {
	if info == nil {
		return 0
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0
	}
	return int64(st.Ctimespec.Sec)*1e9 + int64(st.Ctimespec.Nsec)
}
