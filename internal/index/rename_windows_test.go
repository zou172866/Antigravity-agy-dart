//go:build windows

package index

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"testing"
)

func TestIsTransientSnapshotRenameErrWindows(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil",
			err:  nil,
			want: false,
		},
		{
			name: "link error ERROR_ACCESS_DENIED",
			err:  &os.LinkError{Op: "rename", Err: syscall.Errno(5)},
			want: true,
		},
		{
			name: "link error ERROR_SHARING_VIOLATION",
			err:  &os.LinkError{Op: "rename", Err: syscall.Errno(32)},
			want: true,
		},
		{
			name: "path error ERROR_ACCESS_DENIED",
			err:  &os.PathError{Op: "rename", Err: syscall.Errno(5)},
			want: true,
		},
		{
			name: "path error ERROR_SHARING_VIOLATION",
			err:  &os.PathError{Op: "rename", Err: syscall.Errno(32)},
			want: true,
		},
		{
			name: "direct ERROR_ACCESS_DENIED",
			err:  syscall.Errno(5),
			want: true,
		},
		{
			name: "direct ERROR_SHARING_VIOLATION",
			err:  syscall.Errno(32),
			want: true,
		},
		{
			name: "fmt wrapped ERROR_ACCESS_DENIED",
			err:  fmt.Errorf("wrapped: %w", syscall.Errno(5)),
			want: true,
		},
		{
			name: "errors.Join ERROR_SHARING_VIOLATION",
			err:  errors.Join(errors.New("other"), syscall.Errno(32)),
			want: true,
		},
		{
			name: "link error ERROR_FILE_NOT_FOUND",
			err:  &os.LinkError{Op: "rename", Err: syscall.Errno(2)},
			want: false,
		},
		{
			name: "link error ERROR_LOCK_VIOLATION",
			err:  &os.LinkError{Op: "rename", Err: syscall.Errno(33)},
			want: false,
		},
		{
			name: "link error ERROR_INVALID_PARAMETER",
			err:  &os.LinkError{Op: "rename", Err: syscall.Errno(87)},
			want: false,
		},
		{
			name: "fs.ErrPermission",
			err:  fs.ErrPermission,
			want: false,
		},
		{
			name: "link error fs.ErrPermission",
			err:  &os.LinkError{Op: "rename", Err: fs.ErrPermission},
			want: false,
		},
		{
			name: "string access denied",
			err:  errors.New("Access is denied."),
			want: false,
		},
		{
			name: "string sharing violation message",
			err:  errors.New("The process cannot access the file because it is being used by another process."),
			want: false,
		},
		{
			name: "string sharing violation",
			err:  errors.New("sharing violation"),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientSnapshotRenameErr(tc.err); got != tc.want {
				t.Fatalf("isTransientSnapshotRenameErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
