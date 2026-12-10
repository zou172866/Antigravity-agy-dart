//go:build windows && (amd64 || arm64)

package islandwin

// run_windows.go ports native/island-win/src/main.cpp: process-wide setup,
// the loopback guard, the offline theme dump and the single-instance mutex
// around IslandHost.Run.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"unsafe"

	"agy-dart/internal/config"
	"agy-dart/internal/proc"
)

// Exit codes of "agy-dart island".
const (
	exitOK             = 0
	exitFatal          = 1
	exitInvalidAPIBase = 2
	exitParentGone     = 10
	exitAlreadyRunning = 11
)

const (
	gcPercent = 20

	// memoryLimitBytes sits above what the Go runtime maps for itself here
	// (~9 MB, with a live heap under 2 MB). At 8 MiB the limit can never be
	// met, so the collector runs on every animation frame.
	memoryLimitBytes = 16 << 20

	// mutexHandoverMs lets a relaunched island wait for the previous one to
	// finish closing before it reports "already running".
	mutexHandoverMs = 4500

	dumpDPI = 192

	errorAlreadyExists = syscall.Errno(183)
	waitObject0        = 0x00000000
	waitAbandoned      = 0x00000080

	dpiAwarenessPerMonitor   = ^uintptr(2) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE (-3)
	dpiAwarenessPerMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	processPerMonitorAware   = 2
)

var (
	modImm32  = syscall.NewLazyDLL("imm32.dll")
	modShcore = syscall.NewLazyDLL("shcore.dll")

	procCreateMutexW        = modKernel32.NewProc("CreateMutexW")
	procReleaseMutex        = modKernel32.NewProc("ReleaseMutex")
	procWaitForSingleObject = modKernel32.NewProc("WaitForSingleObject")

	procImmDisableIME              = modImm32.NewProc("ImmDisableIME")
	procImmDisableTextFrameService = modImm32.NewProc("ImmDisableTextFrameService")

	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareness        = modShcore.NewProc("SetProcessDpiAwareness")
)

// Main runs the Dynamic Island and returns the process exit code. args only
// carries --dock; the sidecar URL and token come from the environment.
func Main(args []string, io proc.Stdio, env config.Env) int {
	runtime.LockOSThread() // the window, its timers and COM live on this thread
	defer runtime.UnlockOSThread()
	debug.SetGCPercent(gcPercent)
	debug.SetMemoryLimit(memoryLimitBytes)

	cfg := LoadConfigFromEnv(args, env.Lookup)
	ConfigureCrashLog(cfg.CrashLogPath)

	if !cfg.IsDemoMode && cfg.APIPort == 0 {
		_, _ = fmt.Fprintf(io.Err, "agy-dart island: %s must be http://127.0.0.1:<port>, http://localhost:<port> or http://[::1]:<port>\n", EnvAPIBase)
		return exitInvalidAPIBase
	}

	disableTextInput()
	enablePerMonitorDPI()

	if cfg.IsDemoMode && cfg.DemoDumpDir != "" {
		defer initCOM()()
		if err := runDemoDump(cfg); err != nil {
			LogCrash("DemoDump", err.Error())
			_, _ = fmt.Fprintf(io.Err, "agy-dart island: theme dump failed: %v\n", err)
			return exitFatal
		}
		return exitOK
	}

	release, ok := acquireSingleInstance(BuildSingleInstanceMutexName(cfg.IsDemoMode, cfg.MutexSuffix))
	if !ok {
		_, _ = fmt.Fprintln(io.Err, "agy-dart island: another island is already running")
		return exitAlreadyRunning
	}
	defer release()
	captureRuntimeCrashes(cfg.CrashLogPath)
	return runHost(cfg)
}

func runHost(cfg IslandConfig) (code int) {
	defer func() {
		if p := recover(); p != nil {
			LogCrash("Main.Panic", fmt.Sprintf("%v\n%s", p, debug.Stack()))
			code = exitFatal
		}
	}()
	h := NewIslandHost(cfg)
	h.prewarm()
	defer initCOM()()
	return h.Run()
}

// initCOM enters the STA apartment and returns the matching leave function.
func initCOM() func() {
	if failed(uintptr(CoInitializeEx(coinitApartmentThreaded))) {
		return func() {}
	}
	return CoUninitialize
}

// disableTextInput keeps IME and Text Services DLLs out of a process that
// never takes text input. It must run before the first window exists.
func disableTextInput() {
	const allThreads = 0xFFFFFFFF
	for _, p := range [...]*syscall.LazyProc{procImmDisableIME, procImmDisableTextFrameService} {
		if p.Find() == nil {
			p.Call(allThreads)
		}
	}
}

// enablePerMonitorDPI opts into per-monitor DPI at run time because
// agy-dart.exe carries no manifest, falling back on older Windows versions.
func enablePerMonitorDPI() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		for _, ctx := range [...]uintptr{dpiAwarenessPerMonitorV2, dpiAwarenessPerMonitor} {
			if r, _, _ := procSetProcessDpiAwarenessContext.Call(ctx); r != 0 {
				return
			}
		}
	}
	if procSetProcessDpiAwareness.Find() == nil {
		if hr, _, _ := procSetProcessDpiAwareness.Call(processPerMonitorAware); hr == hrSOK {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

// acquireSingleInstance takes the named mutex, waiting mutexHandoverMs for a
// closing predecessor. release must run on the same OS thread.
func acquireSingleInstance(name string) (release func(), ok bool) {
	mutex, _, err := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(mustUTF16Ptr(name))))
	if mutex == 0 {
		LogCrash("Main.Mutex", "CreateMutexW failed: "+err.Error())
		return nil, false
	}
	if err == errorAlreadyExists {
		r, _, _ := procWaitForSingleObject.Call(mutex, mutexHandoverMs)
		if r != waitObject0 && r != waitAbandoned {
			procCloseHandle.Call(mutex)
			return nil, false
		}
	}
	return func() {
		procReleaseMutex.Call(mutex)
		procCloseHandle.Call(mutex)
	}, true
}

// captureRuntimeCrashes also writes fatal Go runtime errors (a panic on a
// network goroutine, an access violation inside a system DLL) to the crash
// log, which recover cannot see. A clean run leaves the file empty.
func captureRuntimeCrashes(path string) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close() // SetCrashOutput keeps its own duplicate
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// runDemoDump renders every theme as <palette>_<mode>_{pill,expanded}.png
// into cfg.DemoDumpDir without creating a window.
func runDemoDump(cfg IslandConfig) error {
	r := NewIslandRenderer()
	defer r.Shutdown()
	if !r.Initialize() {
		return fmt.Errorf("Direct2D/DirectWrite initialization failed")
	}
	if err := os.MkdirAll(cfg.DemoDumpDir, 0o755); err != nil {
		return err
	}

	nowMs := NowUTCMs()
	st := NewIslandState()
	st.InitFromConfig(cfg, nowMs)
	spring := NewSpringEngine()
	pct := float64(clampi(st.ContextPct, 0, 100))

	for _, theme := range AllThemes() {
		st.ThemeKey = theme.Key
		base := filepath.Join(cfg.DemoDumpDir, theme.Palette+"_"+theme.Theme)
		m := r.ComputeLayoutMetrics(st)
		if !r.EnsureSurface(int(StageW), int(math.Ceil(m.MinWinH)), dumpDPI) {
			return fmt.Errorf("EnsureSurface failed for %s", theme.Key)
		}
		spring.SetDimensions(PillW, PillH, CardW, m.CardH)
		heroW := maxf(8.0, math.Round(m.HeroTubeInnerW*pct/100.0))
		ttlW := maxf(4.0, math.Round(m.TTLTrackInnerW*ttlFillRatio(st.TTLRem, st.TTLMax)))
		render := func(expanded bool, pillW float64) error {
			st.Expanded = expanded
			spring.SnapShell(expanded)
			spring.SetGaugeTargets(pillW, heroW, ttlW, true, true)
			if !r.RenderFrame(st, spring.Frame(), nowMs, HitNone, HitNone) {
				return fmt.Errorf("RenderFrame failed for %s", theme.Key)
			}
			return nil
		}

		// The first pill render only measures the gauge width.
		if err := render(false, 22.0); err != nil {
			return err
		}
		pillW := maxf(4.0, math.Round(r.LastPillTubeInnerW()*pct/100.0))
		for _, out := range [...]struct {
			expanded bool
			suffix   string
		}{{false, "_pill.png"}, {true, "_expanded.png"}} {
			if err := render(out.expanded, pillW); err != nil {
				return err
			}
			if err := r.SaveSurfaceToPNG(base + out.suffix); err != nil {
				return fmt.Errorf("%s: %w", theme.Key, err)
			}
		}
	}
	return nil
}
