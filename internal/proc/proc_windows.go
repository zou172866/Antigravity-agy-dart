package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	stillActive               = 259
	processTerminate          = 0x0001
	processSetQuota           = 0x0100
	processQueryLimitedInfo   = 0x1000
	createSuspended           = 0x00000004
	createNewProcessGroup     = 0x00000200
	th32csSnapThread          = 0x00000004
	threadSuspendResume       = 0x0002
	jobObjectExtendedLimitCls = 9
	jobObjectLimitKillOnClose = 0x00002000
	errorAccessDenied         = syscall.Errno(5)
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procGetExitCodeProcess       = kernel32.NewProc("GetExitCodeProcess")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procThread32First            = kernel32.NewProc("Thread32First")
	procThread32Next             = kernel32.NewProc("Thread32Next")
	procOpenThread               = kernel32.NewProc("OpenThread")
	procResumeThread             = kernel32.NewProc("ResumeThread")
)

type jobObjectBasicLimitInfo struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInfo struct {
	BasicLimitInformation jobObjectBasicLimitInfo
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, errno := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return errno == errorAccessDenied
	}
	defer syscall.CloseHandle(syscall.Handle(h))

	var exitCode uint32
	r, _, _ := procGetExitCodeProcess.Call(h, uintptr(unsafe.Pointer(&exitCode)))
	if r == 0 {
		return false
	}
	return exitCode == stillActive
}

func SystemBinary(name string) (string, error) {
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, "/\x00;") {
		return "", fmt.Errorf("proc: invalid system binary name %q", name)
	}
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	if strings.ContainsAny(sysRoot, ";\"\x00") {
		return "", fmt.Errorf("proc: unsafe SystemRoot %q", sysRoot)
	}
	sysRoot = filepath.Clean(sysRoot)
	if !filepath.IsAbs(sysRoot) {
		return "", fmt.Errorf("proc: non-absolute SystemRoot %q", sysRoot)
	}
	info, err := os.Stat(sysRoot)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("proc: SystemRoot %q unavailable", sysRoot)
	}

	candidates := []string{filepath.Join(sysRoot, "System32", name)}
	if !strings.EqualFold(filepath.Ext(name), ".exe") {
		candidates = append(candidates, filepath.Join(sysRoot, "System32", name+".exe"))
	}
	for _, cand := range candidates {
		st, err := os.Stat(cand)
		if err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("proc: system binary %q not found in System32", name)
}

func runCmd(ctx context.Context, s Spec, stdout, stderr io.Writer) (int, bool, error) {
	if err := ctx.Err(); err != nil {
		return -1, errors.Is(err, context.DeadlineExceeded), err
	}

	cmd := exec.Command(s.Path, s.Args...)
	cmd.Dir = s.Dir
	if len(s.Env) > 0 {
		cmd.Env = s.Env
	}
	cmd.Stdin = s.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	attr := &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createSuspended | createNewProcessGroup,
	}
	if s.WindowsVerbatim {
		attr.CmdLine = buildVerbatimCmdLine(s.Path, s.Args)
	}
	cmd.SysProcAttr = attr

	job, err := createKillOnCloseJob()
	if err != nil {
		return runWithoutJob(ctx, cmd)
	}

	var (
		mu     sync.Mutex
		closed bool
	)
	closeJob := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed && job != 0 {
			closed = true
			_ = syscall.CloseHandle(job)
			job = 0
		}
	}
	defer closeJob()

	if err := cmd.Start(); err != nil {
		return -1, false, err
	}

	pid := uint32(cmd.Process.Pid)
	if err := assignProcessToJob(job, pid); err != nil {
		_ = resumeProcessThreads(pid)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return -1, false, err
	}
	if err := resumeProcessThreads(pid); err != nil {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = cmd.Wait()
		return -1, false, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		closeJob()
		return exitCodeFromErr(err), false, err
	case <-ctx.Done():
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		mu.Lock()
		h := job
		mu.Unlock()
		if h != 0 {
			_, _, _ = procTerminateJobObject.Call(uintptr(h), 1)
		}
		closeJob()
		waitErr := <-done
		code := exitCodeFromErr(waitErr)
		if code == 0 {
			code = 1
		}
		return code, timedOut, ctx.Err()
	}
}

func runWithoutJob(ctx context.Context, cmd *exec.Cmd) (int, bool, error) {
	cmd.SysProcAttr.CreationFlags &^= createSuspended
	if err := cmd.Start(); err != nil {
		return -1, false, err
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		return exitCodeFromErr(err), false, err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		waitErr := <-done
		code := exitCodeFromErr(waitErr)
		if code == 0 {
			code = 1
		}
		return code, errors.Is(ctx.Err(), context.DeadlineExceeded), ctx.Err()
	}
}

func createKillOnCloseJob() (syscall.Handle, error) {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return 0, fmt.Errorf("CreateJobObjectW: %w", err)
	}
	var info jobObjectExtendedLimitInfo
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnClose
	r, _, err := procSetInformationJobObject.Call(
		h,
		jobObjectExtendedLimitCls,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r == 0 {
		_ = syscall.CloseHandle(syscall.Handle(h))
		return 0, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	return syscall.Handle(h), nil
}

func assignProcessToJob(job syscall.Handle, pid uint32) error {
	ph, _, err := procOpenProcess.Call(processTerminate|processSetQuota, 0, uintptr(pid))
	if ph == 0 {
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer syscall.CloseHandle(syscall.Handle(ph))

	r, _, err := procAssignProcessToJobObject.Call(uintptr(job), ph)
	if r == 0 {
		return fmt.Errorf("AssignProcessToJobObject(%d): %w", pid, err)
	}
	return nil
}

func resumeProcessThreads(pid uint32) error {
	snap, _, err := procCreateToolhelp32Snapshot.Call(th32csSnapThread, 0)
	if snap == uintptr(syscall.InvalidHandle) || snap == 0 {
		return fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var entry threadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	r, _, err := procThread32First.Call(snap, uintptr(unsafe.Pointer(&entry)))
	if r == 0 {
		return fmt.Errorf("Thread32First: %w", err)
	}

	resumed := 0
	for {
		if entry.OwnerProcessID == pid {
			th, _, _ := procOpenThread.Call(threadSuspendResume, 0, uintptr(entry.ThreadID))
			if th != 0 {
				_, _, _ = procResumeThread.Call(th)
				_ = syscall.CloseHandle(syscall.Handle(th))
				resumed++
			}
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		next, _, _ := procThread32Next.Call(snap, uintptr(unsafe.Pointer(&entry)))
		if next == 0 {
			break
		}
	}
	if resumed == 0 {
		return fmt.Errorf("no threads resumed for pid %d", pid)
	}
	return nil
}

func buildVerbatimCmdLine(path string, args []string) string {
	quotedPath := path
	if strings.ContainsAny(path, " \t") && !strings.HasPrefix(path, `"`) {
		quotedPath = `"` + path + `"`
	}
	if len(args) == 0 {
		return quotedPath
	}
	return quotedPath + " " + strings.Join(args, " ")
}

func exitCodeFromErr(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func exitSignalFromErr(error) string {
	return ""
}
