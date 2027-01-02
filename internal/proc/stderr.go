package proc

import "agy-dart/internal/mcpipc"

// SilenceStderr redirects process stderr to the OS null device once.
func SilenceStderr() {
	mcpipc.SilenceStderr()
}
