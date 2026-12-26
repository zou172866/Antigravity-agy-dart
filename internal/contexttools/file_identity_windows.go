//go:build windows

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

func fstatIdentity(f *os.File) (rhFileIdentity, bool) {
	if f == nil {
		return rhFileIdentity{}, false
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return rhFileIdentity{}, false
	}
	return rhFileIdentity{
		Dev:         uint64(info.VolumeSerialNumber),
		Ino:         (uint64(info.FileIndexHigh) << 32) | uint64(info.FileIndexLow),
		BirthtimeMs: float64(info.CreationTime.Nanoseconds()) / 1e6,
		Size:        (int64(info.FileSizeHigh) << 32) | int64(info.FileSizeLow),
		MtimeMs:     float64(info.LastWriteTime.Nanoseconds()) / 1e6,
	}, true
}

func pathStatIdentity(p string) (rhFileIdentity, bool) {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return rhFileIdentity{}, false
	}
	var birthMs float64
	if attr, ok := st.Sys().(*syscall.Win32FileAttributeData); ok && attr != nil {
		birthMs = float64(attr.CreationTime.Nanoseconds()) / 1e6
	}
	return rhFileIdentity{
		Dev:         0,
		Ino:         0,
		BirthtimeMs: birthMs,
		Size:        st.Size(),
		MtimeMs:     float64(st.ModTime().UnixNano()) / 1e6,
	}, true
}

func isReparsePointInfo(fi os.FileInfo) bool {
	if fi == nil {
		return false
	}
	if attr, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && attr != nil {
		return attr.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}
