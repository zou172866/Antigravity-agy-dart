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
	"time"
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

func runCmd(ctx context.Context, s Spec, stdout, stderr io.Writer) (int, bool, bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return -1, errors.Is(err, context.DeadlineExceeded), false, false, err
	}

	cmd := exec.Command(s.Path, s.Args...)
	cmd.Dir = s.Dir
	if len(s.Env) > 0 {
		cmd.Env = s.Env
	}
	cmd.Stdin = s.Stdin

	var (
		pipes   *drainablePipes
		pipeErr error
	)
	if s.DrainAfterExit > 0 {
		pipes, pipeErr = newDrainablePipes(stdout, stderr)
		if pipeErr != nil {
			return -1, false, false, false, pipeErr
		}
		cmd.Stdout = pipes.outW
		cmd.Stderr = pipes.errW
	} else {
		cmd.Stdout = stdout
		cmd.Stderr = stderr
	}

	attr := &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createSuspended | createNewProcessGroup,
	}
	if s.WindowsVerbatim {
		attr.CmdLine = buildVerbatimCmdLine(s.Path, s.Args)
	}
	cmd.SysProcAttr = attr

	// When DrainAfterExit is set, allow surviving detached grandchildren (e.g. build
	// daemons) to outlive normal child exit while still terminating the tree on ctx.Done.
	job, err := createJobObject(s.DrainAfterExit <= 0)
	if err != nil {
		return runWithoutJob(ctx, cmd, pipes, s.DrainAfterExit)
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
		if pipes != nil {
			pipes.closeAll()
		}
		return -1, false, false, false, err
	}
	if pipes != nil {
		pipes.startReaders()
	}

	pid := uint32(cmd.Process.Pid)
	if err := assignProcessToJob(job, pid); err != nil {
		_ = resumeProcessThreads(pid)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if pipes != nil {
			pipes.forceCloseReaders()
		}
		return -1, false, false, false, err
	}
	if err := resumeProcessThreads(pid); err != nil {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = cmd.Wait()
		if pipes != nil {
			pipes.forceCloseReaders()
		}
		return -1, false, false, false, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		var stdoutCut, stderrCut bool
		if pipes != nil {
			stdoutCut, stderrCut = pipes.drain(ctx, s.DrainAfterExit)
		}
		closeJob()
		return exitCodeFromErr(err), false, stdoutCut, stderrCut, err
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
		var stdoutCut, stderrCut bool
		if pipes != nil {
			stdoutCut, stderrCut = pipes.drainAfterKill(100 * time.Millisecond)
		}
		code := exitCodeFromErr(waitErr)
		if code == 0 {
			code = 1
		}
		return code, timedOut, stdoutCut, stderrCut, ctx.Err()
	}
}

type drainablePipes struct {
	outR, outW *os.File
	errR, errW *os.File
	stdout     io.Writer
	stderr     io.Writer
	outDone    chan struct{}
	errDone    chan struct{}
}

func newDrainablePipes(stdout, stderr io.Writer) (*drainablePipes, error) {
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return nil, err
	}
	return &drainablePipes{
		outR:   outR,
		outW:   outW,
		errR:   errR,
		errW:   errW,
		stdout: stdout,
		stderr: stderr,
	}, nil
}

func (p *drainablePipes) closeAll() {
	_ = p.outW.Close()
	_ = p.errW.Close()
	_ = p.outR.Close()
	_ = p.errR.Close()
}

func (p *drainablePipes) startReaders() {
	_ = p.outW.Close()
	_ = p.errW.Close()
	p.outDone = make(chan struct{})
	p.errDone = make(chan struct{})
	go func() {
		defer close(p.outDone)
		dst := p.stdout
		if dst == nil {
			dst = io.Discard
		}
		_, _ = io.Copy(dst, p.outR)
	}()
	go func() {
		defer close(p.errDone)
		dst := p.stderr
		if dst == nil {
			dst = io.Discard
		}
		_, _ = io.Copy(dst, p.errR)
	}()
}

func (p *drainablePipes) forceCloseReaders() {
	if p.outR != nil {
		_ = p.outR.Close()
	}
	if p.errR != nil {
		_ = p.errR.Close()
	}
	if p.outDone != nil {
		<-p.outDone
	}
	if p.errDone != nil {
		<-p.errDone
	}
}

func (p *drainablePipes) drain(ctx context.Context, limit time.Duration) (stdoutCut, stderrCut bool) {
	outCh := p.outDone
	errCh := p.errDone
	timer := time.NewTimer(limit)
	defer timer.Stop()

	for outCh != nil || errCh != nil {
		select {
		case <-outCh:
			outCh = nil
		case <-errCh:
			errCh = nil
		case <-timer.C:
			stdoutCut, stderrCut = p.cutOpen(outCh, errCh)
			return stdoutCut, stderrCut
		case <-ctx.Done():
			stdoutCut, stderrCut = p.cutOpen(outCh, errCh)
			return stdoutCut, stderrCut
		}
	}
	_ = p.outR.Close()
	_ = p.errR.Close()
	return false, false
}

func (p *drainablePipes) drainAfterKill(limit time.Duration) (stdoutCut, stderrCut bool) {
	outCh := p.outDone
	errCh := p.errDone
	timer := time.NewTimer(limit)
	defer timer.Stop()

	for outCh != nil || errCh != nil {
		select {
		case <-outCh:
			outCh = nil
		case <-errCh:
			errCh = nil
		case <-timer.C:
			return p.cutOpen(outCh, errCh)
		}
	}
	_ = p.outR.Close()
	_ = p.errR.Close()
	return false, false
}

func (p *drainablePipes) cutOpen(outCh, errCh chan struct{}) (stdoutCut, stderrCut bool) {
	if outCh != nil {
		stdoutCut = true
		_ = p.outR.Close()
		<-outCh
	} else {
		_ = p.outR.Close()
	}
	if errCh != nil {
		stderrCut = true
		_ = p.errR.Close()
		<-errCh
	} else {
		_ = p.errR.Close()
	}
	return stdoutCut, stderrCut
}

func runWithoutJob(ctx context.Context, cmd *exec.Cmd, pipes *drainablePipes, drainLimit time.Duration) (int, bool, bool, bool, error) {
	cmd.SysProcAttr.CreationFlags &^= createSuspended
	if err := cmd.Start(); err != nil {
		if pipes != nil {
			pipes.closeAll()
		}
		return -1, false, false, false, err
	}
	if pipes != nil {
		pipes.startReaders()
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		var stdoutCut, stderrCut bool
		if pipes != nil {
			stdoutCut, stderrCut = pipes.drain(ctx, drainLimit)
		}
		return exitCodeFromErr(err), false, stdoutCut, stderrCut, err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		waitErr := <-done
		var stdoutCut, stderrCut bool
		if pipes != nil {
			stdoutCut, stderrCut = pipes.drainAfterKill(100 * time.Millisecond)
		}
		code := exitCodeFromErr(waitErr)
		if code == 0 {
			code = 1
		}
		return code, errors.Is(ctx.Err(), context.DeadlineExceeded), stdoutCut, stderrCut, ctx.Err()
	}
}

func createKillOnCloseJob() (syscall.Handle, error) {
	return createJobObject(true)
}

func createJobObject(killOnClose bool) (syscall.Handle, error) {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return 0, fmt.Errorf("CreateJobObjectW: %w", err)
	}
	if killOnClose {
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

func startPersistentProcess(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createSuspended | createNewProcessGroup,
	}
	job, err := createKillOnCloseJob()
	if err != nil {
		cmd.SysProcAttr.CreationFlags &^= createSuspended
		if startErr := cmd.Start(); startErr != nil {
			return nil, startErr
		}
		var once sync.Once
		return func() {
			once.Do(func() {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
			})
		}, nil
	}
	if err := cmd.Start(); err != nil {
		_ = syscall.CloseHandle(job)
		return nil, err
	}
	pid := uint32(cmd.Process.Pid)
	if err := assignProcessToJob(job, pid); err != nil {
		_ = resumeProcessThreads(pid)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = syscall.CloseHandle(job)
		return nil, err
	}
	if err := resumeProcessThreads(pid); err != nil {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = cmd.Wait()
		_ = syscall.CloseHandle(job)
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
			_ = syscall.CloseHandle(job)
		})
	}, nil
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
