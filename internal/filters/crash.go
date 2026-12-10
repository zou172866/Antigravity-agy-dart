package filters

import (
	"fmt"
	"strings"
)

// FormatExitFailureLabel renders an informative failure badge for POSIX
// signals/exit codes (SIGKILL/137, SIGSEGV/139, SIGABRT/134) and Windows
// NTSTATUS exception codes (0xC0000005, 0xC00000FD, 0xC0000409) while keeping
// normal non-zero exit codes concise (`exit N`).
func FormatExitFailureLabel(exitCode int, signal string) string {
	sig := strings.TrimSpace(signal)
	switch {
	case sig == "SIGKILL" || exitCode == 137:
		return "SIGKILL / exit 137 - possible OOM killer"
	case sig == "SIGSEGV" || exitCode == 139:
		return "SIGSEGV / exit 139 - segmentation fault"
	case sig == "SIGABRT" || exitCode == 134:
		return "SIGABRT / exit 134 - aborted"
	case sig == "SIGBUS" || exitCode == 135:
		return "SIGBUS / exit 135 - bus error"
	case sig == "SIGILL" || exitCode == 132:
		return "SIGILL / exit 132 - illegal instruction"
	case sig == "SIGFPE" || exitCode == 136:
		return "SIGFPE / exit 136 - arithmetic exception"
	case sig != "":
		if exitCode > 0 {
			return fmt.Sprintf("%s / exit %d", sig, exitCode)
		}
		return sig
	}

	// Windows NTSTATUS exit codes can surface either as unsigned uint32 values
	// (>255, e.g. 3221225477) or signed int32 negative values (<-1, e.g. -1073741819).
	if exitCode > 255 || exitCode < -1 {
		code32 := uint32(exitCode)
		switch code32 {
		case 0xC0000005:
			return fmt.Sprintf("exit %d (0xC0000005 STATUS_ACCESS_VIOLATION)", code32)
		case 0xC00000FD:
			return fmt.Sprintf("exit %d (0xC00000FD STATUS_STACK_OVERFLOW)", code32)
		case 0xC0000409:
			return fmt.Sprintf("exit %d (0xC0000409 STATUS_STACK_BUFFER_OVERRUN)", code32)
		case 0xC000001D:
			return fmt.Sprintf("exit %d (0xC000001D STATUS_ILLEGAL_INSTRUCTION)", code32)
		case 0xC0000094:
			return fmt.Sprintf("exit %d (0xC0000094 STATUS_INTEGER_DIVIDE_BY_ZERO)", code32)
		case 0xC0000135:
			return fmt.Sprintf("exit %d (0xC0000135 STATUS_DLL_NOT_FOUND)", code32)
		}
		if code32 >= 0xC0000000 {
			return fmt.Sprintf("exit %d (0x%08X NTSTATUS crash)", code32, code32)
		}
	}

	return fmt.Sprintf("exit %d", exitCode)
}

// CrashDiagnosticNote returns an extra single-line diagnostic hint when a process
// terminated via a fatal crash signal, OOM exit code, or Windows NTSTATUS fault.
func CrashDiagnosticNote(exitCode int, signal string) string {
	sig := strings.TrimSpace(signal)
	switch {
	case sig == "SIGKILL" || exitCode == 137:
		return "Crash diagnostic: process killed by SIGKILL (137), commonly caused by OS OOM killer or external force-kill."
	case sig == "SIGSEGV" || exitCode == 139:
		return "Crash diagnostic: segmentation fault (SIGSEGV / 139) due to invalid memory access."
	case sig == "SIGABRT" || exitCode == 134:
		return "Crash diagnostic: abnormal process abort (SIGABRT / 134), often a fatal assertion or heap corruption check."
	}
	if exitCode > 255 || exitCode < -1 {
		switch uint32(exitCode) {
		case 0xC0000005:
			return "Crash diagnostic: Windows STATUS_ACCESS_VIOLATION (0xC0000005) — invalid memory dereference."
		case 0xC00000FD:
			return "Crash diagnostic: Windows STATUS_STACK_OVERFLOW (0xC00000FD) — unbounded recursion or oversized stack frame."
		case 0xC0000409:
			return "Crash diagnostic: Windows STATUS_STACK_BUFFER_OVERRUN (0xC0000409) — fast-fail security check or stack corruption."
		}
	}
	return ""
}
