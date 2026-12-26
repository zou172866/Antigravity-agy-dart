//go:build darwin

package contexttools

import (
	"os"
	"syscall"
)

type rhFileIdentity struct {
	Dev         uint64
	Ino         uint64
	BirthtimeMs float64
	Size        int64
	MtimeMs     float64
}

func statToIdentity(st os.FileInfo) (rhFileIdentity, bool) {
	if st == nil || !st.Mode().IsRegular() {
		return rhFileIdentity{}, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys == nil {
		return rhFileIdentity{}, false
	}
	birthMs := float64(sys.Birthtimespec.Sec)*1000.0 + float64(sys.Birthtimespec.Nsec)/1e6
	return rhFileIdentity{
		Dev:         uint64(sys.Dev),
		Ino:         uint64(sys.Ino),
		BirthtimeMs: birthMs,
		Size:        st.Size(),
		MtimeMs:     float64(st.ModTime().UnixNano()) / 1e6,
	}, true
}

func fstatIdentity(f *os.File) (rhFileIdentity, bool) {
	if f == nil {
		return rhFileIdentity{}, false
	}
	st, err := f.Stat()
	if err != nil {
		return rhFileIdentity{}, false
	}
	return statToIdentity(st)
}

func pathStatIdentity(p string) (rhFileIdentity, bool) {
	st, err := os.Stat(p)
	if err != nil {
		return rhFileIdentity{}, false
	}
	return statToIdentity(st)
}

func isReparsePointInfo(os.FileInfo) bool {
	return false
}
