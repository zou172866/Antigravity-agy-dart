//go:build !windows

package contexttools

func rhIsReparsePoint(_ string) bool {
	return false
}
