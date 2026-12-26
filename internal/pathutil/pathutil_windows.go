//go:build windows

package pathutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	volumeNameDOS  uint32 = 0x0
	volumeNameGUID uint32 = 0x1
)

func realPath(p Abs) (Abs, error) {
	raw := filepath.Clean(stripExtendedPrefix(string(p)))
	openPath := raw
	if len(openPath) >= 248 && !strings.HasPrefix(openPath, `\\?\`) {
		if strings.HasPrefix(openPath, `\\`) {
			openPath = `\\?\UNC\` + openPath[2:]
		} else if filepath.IsAbs(openPath) {
			openPath = `\\?\` + openPath
		}
	}
	u, err := windows.UTF16PtrFromString(openPath)
	if err != nil {
		return "", &os.PathError{Op: "Real", Path: raw, Err: err}
	}
	h, err := windows.CreateFile(
		u,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", &os.PathError{Op: "CreateFile", Path: raw, Err: err}
	}
	defer windows.CloseHandle(h)

	resolved, err := getFinalPath(h, volumeNameDOS)
	if err != nil && errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		// Real volume mount without an assigned DOS drive letter: fall back to Volume GUID path.
		resolved, err = getFinalPath(h, volumeNameGUID)
	}
	if err != nil {
		return "", &os.PathError{Op: "GetFinalPathNameByHandle", Path: raw, Err: err}
	}
	stripped := stripExtendedPrefix(resolved)
	if isWindowsVolumeGUIDPath(stripped) {
		return Abs(stripped), nil
	}
	return Abs(filepath.Clean(stripped)), nil
}

func getFinalPath(h windows.Handle, flags uint32) (string, error) {
	n, err := windows.GetFinalPathNameByHandle(h, nil, 0, flags)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", windows.ERROR_INVALID_PARAMETER
	}
	buf := make([]uint16, n)
	n2, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), flags)
	if err != nil {
		return "", err
	}
	if int(n2) > len(buf) {
		buf = make([]uint16, n2)
		n2, err = windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), flags)
		if err != nil {
			return "", err
		}
	}
	return windows.UTF16ToString(buf[:n2]), nil
}
