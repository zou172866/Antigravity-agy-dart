package proc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	pwshPoolMaxIdlePerKey = 4
	pwshPoolIdleTTL       = 60 * time.Second
	pwshReadChunkBytes    = 32 * 1024
)

// PowerShellPoolOptions configures an inline PowerShell execution on the
// persistent PowerShell worker pool.
type PowerShellPoolOptions struct {
	Code       string
	Dir        string
	Env        []string
	PreferPwsh bool
	Capture    Capture
	Timeout    time.Duration
	OnStdout   func([]byte)
	OnStderr   func([]byte)
}

type pwshPoolKey struct {
	bin     string
	envHash string
}

type pwshPoolManager struct {
	mu      sync.Mutex
	idle    map[pwshPoolKey][]*pwshWorker
	reaping bool
}

var defaultPwshPool = &pwshPoolManager{
	idle: make(map[pwshPoolKey][]*pwshWorker),
}

// ClosePowerShellPool terminates all idle pooled PowerShell workers.
func ClosePowerShellPool() {
	defaultPwshPool.mu.Lock()
	var victims []*pwshWorker
	for k, list := range defaultPwshPool.idle {
		victims = append(victims, list...)
		delete(defaultPwshPool.idle, k)
	}
	defaultPwshPool.mu.Unlock()
	for _, w := range victims {
		w.close()
	}
}

func envFingerprint(env []string) string {
	sorted := make([]string, len(env))
	copy(sorted, env)
	sort.Strings(sorted)
	h := sha256.New()
	for _, kv := range sorted {
		h.Write([]byte(kv))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *pwshPoolManager) acquire(ctx context.Context, key pwshPoolKey, env []string) (*pwshWorker, error) {
	m.mu.Lock()
	list := m.idle[key]
	for len(list) > 0 {
		w := list[len(list)-1]
		list = list[:len(list)-1]
		if w.isAlive() {
			if len(list) == 0 {
				delete(m.idle, key)
			} else {
				m.idle[key] = list
			}
			m.mu.Unlock()
			return w, nil
		}
		w.close()
	}
	delete(m.idle, key)
	m.mu.Unlock()

	return spawnPwshWorker(ctx, key, env)
}

func (m *pwshPoolManager) release(w *pwshWorker) {
	if w == nil || !w.isAlive() {
		if w != nil {
			w.close()
		}
		return
	}
	w.lastUsed = time.Now()
	m.mu.Lock()
	list := m.idle[w.key]
	if len(list) >= pwshPoolMaxIdlePerKey {
		m.mu.Unlock()
		w.close()
		return
	}
	m.idle[w.key] = append(list, w)
	if !m.reaping {
		m.reaping = true
		go m.reapLoop()
	}
	m.mu.Unlock()
}

func (m *pwshPoolManager) reapLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		var expired []*pwshWorker
		m.mu.Lock()
		for k, list := range m.idle {
			kept := list[:0]
			for _, w := range list {
				if !w.isAlive() || now.Sub(w.lastUsed) >= pwshPoolIdleTTL {
					expired = append(expired, w)
				} else {
					kept = append(kept, w)
				}
			}
			if len(kept) == 0 {
				delete(m.idle, k)
			} else {
				m.idle[k] = kept
			}
		}
		empty := len(m.idle) == 0
		if empty {
			m.reaping = false
		}
		m.mu.Unlock()
		for _, w := range expired {
			w.close()
		}
		if empty {
			return
		}
	}
}

type pwshRunSink struct {
	outCap      *captureWriter
	errCap      *captureWriter
	outSentinel []byte
	errSentinel []byte

	outDone chan int
	errDone chan struct{}
}

type pwshWorker struct {
	key            pwshPoolKey
	cmd            *exec.Cmd
	ctrl           net.Conn
	bootstrapFile  string
	killFn         func()
	waitCh         chan struct{}
	outReaderDone  chan struct{}
	errReaderDone  chan struct{}
	readersStarted bool
	dead           atomic.Bool
	lastUsed       time.Time

	sinkMu sync.Mutex
	sink   *pwshRunSink
}

func buildPwshWorkerBootstrap(port int, token string) string {
	return fmt.Sprintf(`%s
$ErrorActionPreference = 'Continue'
$ProgressPreference = 'SilentlyContinue'
$__agyOrigOut = [Console]::Out
$__agyOrigErr = [Console]::Error
$__agyInitDir = [System.Environment]::CurrentDirectory
$__agyEnvCmp = if ([System.Environment]::OSVersion.Platform -eq [System.PlatformID]::Win32NT) { [System.StringComparer]::OrdinalIgnoreCase } else { [System.StringComparer]::Ordinal }
$__agyBaseEnv = New-Object 'System.Collections.Generic.Dictionary[string,string]' ($__agyEnvCmp)
foreach ($__agyE in [System.Environment]::GetEnvironmentVariables().GetEnumerator()) {
	$__agyBaseEnv[[string]$__agyE.Key] = [string]$__agyE.Value
}
$__agyISS = [System.Management.Automation.Runspaces.InitialSessionState]::CreateDefault2()
$__agyWrapper = @'
param([string]$__p, [string]$__d)
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}
$OutputEncoding = [System.Text.Encoding]::UTF8
$ProgressPreference = 'SilentlyContinue'
if ($__d.Length -gt 0) { Set-Location -LiteralPath $__d }
$global:LASTEXITCODE = $null
$__rc = 0
try {
	& $__p *>&1 | ForEach-Object {
		if ($_ -is [System.Management.Automation.ErrorRecord]) {
			if ($_.FullyQualifiedErrorId -eq 'NativeCommandError' -or $_.FullyQualifiedErrorId -eq 'NativeCommandErrorMessage') {
				[Console]::Error.WriteLine($_.Exception.Message)
			} else {
				[Console]::Error.WriteLine(($_ | Out-String -Width 512).TrimEnd())
			}
			[Console]::Error.Flush()
		} elseif ($_ -is [System.Management.Automation.WarningRecord]) {
			[Console]::Error.WriteLine('WARNING: ' + $_.Message)
			[Console]::Error.Flush()
		} elseif ($_ -is [System.Management.Automation.VerboseRecord]) {
			[Console]::Out.WriteLine('VERBOSE: ' + $_.Message)
			[Console]::Out.Flush()
		} elseif ($_ -is [System.Management.Automation.InformationRecord]) {
			$__md = $_.MessageData
			if ($__md -is [System.Management.Automation.HostInformationMessage]) {
				if ($__md.NoNewline) { [Console]::Out.Write($__md.Message) } else { [Console]::Out.WriteLine($__md.Message) }
			} else {
				[Console]::Out.WriteLine($_.ToString())
			}
			[Console]::Out.Flush()
		} elseif ($_ -is [string]) {
			[Console]::Out.WriteLine($_)
		} elseif ($null -ne $_) {
			$_
		}
	} | Out-String -Stream -Width 512 | ForEach-Object {
		if ($null -ne $_) { [Console]::Out.WriteLine($_.TrimEnd()) }
	}
	$__ok = $?
	if ($null -ne $LASTEXITCODE -and $LASTEXITCODE -ne 0) {
		$__rc = [int]$LASTEXITCODE
	} elseif (-not $__ok) {
		$__rc = 1
	}
} catch {
	[Console]::Error.WriteLine(($_ | Out-String -Width 512).TrimEnd())
	[Console]::Error.Flush()
	$__rc = 1
}
$__rc
'@
$__agyClient = New-Object System.Net.Sockets.TcpClient('127.0.0.1', %d)
$__agyClient.NoDelay = $true
$__agyStream = $__agyClient.GetStream()
$__agyUTF8 = New-Object System.Text.UTF8Encoding($false)
$__agyReader = New-Object System.IO.StreamReader($__agyStream, $__agyUTF8)
$__agyWriter = New-Object System.IO.StreamWriter($__agyStream, $__agyUTF8)
$__agyWriter.AutoFlush = $true
$__agyWriter.WriteLine(%s)
while ($null -ne ($__agyLine = $__agyReader.ReadLine())) {
	if ($__agyLine.Length -eq 0) { continue }
	$__agyParts = $__agyLine.Split([char]9)
	if ($__agyParts.Length -lt 4) { continue }
	$__agyDir = if ($__agyParts[0].Length -gt 0) { $__agyUTF8.GetString([Convert]::FromBase64String($__agyParts[0])) } else { '' }
	$__agyScript = $__agyUTF8.GetString([Convert]::FromBase64String($__agyParts[1]))
	$__agyErrS = $__agyParts[2]
	$__agyOutS = $__agyParts[3]
	$__agyCode = 0
	$__agyRS = $null
	$__agyPS = $null
	try {
		$__agyRS = [System.Management.Automation.Runspaces.RunspaceFactory]::CreateRunspace($__agyISS)
		$__agyRS.Open()
		$__agyPS = [System.Management.Automation.PowerShell]::Create()
		$__agyPS.Runspace = $__agyRS
		[void]$__agyPS.AddScript($__agyWrapper).AddArgument($__agyScript).AddArgument($__agyDir)
		$__agyRes = $__agyPS.Invoke()
		if ($__agyRes.Count -gt 0) {
			$__agyCode = [int]$__agyRes[$__agyRes.Count - 1]
		}
		if ($__agyPS.InvocationStateInfo.State -eq 'Failed') {
			foreach ($__agyEr in $__agyPS.Streams.Error) {
				$__agyOrigErr.WriteLine(($__agyEr | Out-String -Width 512).TrimEnd())
			}
			if ($__agyCode -eq 0) { $__agyCode = 1 }
		}
	} catch {
		$__agyOrigErr.WriteLine($_.ToString())
		$__agyCode = 1
	} finally {
		if ($null -ne $__agyPS) { try { $__agyPS.Dispose() } catch {} }
		if ($null -ne $__agyRS) { try { $__agyRS.Close(); $__agyRS.Dispose() } catch {} }
		$__agyCurEnv = [System.Environment]::GetEnvironmentVariables()
		foreach ($__agyK in @($__agyCurEnv.Keys)) {
			$__agyVal = $null
			if (-not $__agyBaseEnv.TryGetValue([string]$__agyK, [ref]$__agyVal)) {
				[System.Environment]::SetEnvironmentVariable([string]$__agyK, $null)
			} elseif ([string]$__agyCurEnv[$__agyK] -cne $__agyVal) {
				[System.Environment]::SetEnvironmentVariable([string]$__agyK, $__agyVal)
			}
		}
		foreach ($__agyE in $__agyBaseEnv.GetEnumerator()) {
			if (-not $__agyCurEnv.Contains($__agyE.Key)) {
				[System.Environment]::SetEnvironmentVariable($__agyE.Key, $__agyE.Value)
			}
		}
		try { [System.Environment]::CurrentDirectory = $__agyInitDir } catch {}
		try { [Console]::SetOut($__agyOrigOut); [Console]::SetError($__agyOrigErr) } catch {}
		$__agyOrigOut.Flush()
		$__agyOrigErr.WriteLine($__agyErrS)
		$__agyOrigErr.Flush()
		$__agyOrigOut.WriteLine($__agyOutS + ':' + $__agyCode)
		$__agyOrigOut.Flush()
	}
}
$__agyClient.Close()
`, psUTF8Prelude, port, quotePSLiteral(token))
}

func stageBootstrapPs1(script string) (string, error) {
	f, err := os.CreateTemp("", "agy-dart-worker-*.ps1")
	if err != nil {
		return "", fmt.Errorf("proc: create worker bootstrap ps1: %w", err)
	}
	tmpPath := f.Name()
	if _, err := f.WriteString("\uFEFF" + script); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("proc: write worker bootstrap ps1: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("proc: chmod worker bootstrap ps1: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("proc: close worker bootstrap ps1: %w", err)
	}
	return tmpPath, nil
}

func spawnPwshWorker(ctx context.Context, key pwshPoolKey, env []string) (*pwshWorker, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("proc: pwsh control listen: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	token := newPoolNonce() + newPoolNonce()
	bootstrapPath, err := stageBootstrapPs1(buildPwshWorkerBootstrap(port, token))
	if err != nil {
		_ = ln.Close()
		return nil, err
	}

	// Use -File instead of -EncodedCommand: -EncodedCommand switches redirected stderr
	// to buffered CLIXML on both Windows PowerShell 5.1 and pwsh 7 and consumes cmdline budget.
	cmd := exec.Command(
		key.bin,
		"-NoLogo",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-File", bootstrapPath,
	)
	// Anchor the worker process in OS temp dir and leave Stdin nil (NUL / /dev/null)
	// so native commands and [Console]::In receive immediate EOF instead of blocking.
	cmd.Dir = os.TempDir()
	cmd.Stdin = nil
	if len(env) > 0 {
		cmd.Env = env
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = ln.Close()
		_ = os.Remove(bootstrapPath)
		return nil, fmt.Errorf("proc: pwsh stdout pipe: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		_ = ln.Close()
		_ = os.Remove(bootstrapPath)
		return nil, fmt.Errorf("proc: pwsh stderr pipe: %w", err)
	}
	cmd.Stdout = outW
	cmd.Stderr = errW

	killFn, err := startPersistentProcess(cmd)
	_ = outW.Close()
	_ = errW.Close()
	if err != nil {
		_ = outR.Close()
		_ = errR.Close()
		_ = ln.Close()
		_ = os.Remove(bootstrapPath)
		return nil, fmt.Errorf("proc: start persistent pwsh: %w", err)
	}

	w := &pwshWorker{
		key:           key,
		cmd:           cmd,
		bootstrapFile: bootstrapPath,
		killFn:        killFn,
		waitCh:        make(chan struct{}),
		outReaderDone: make(chan struct{}),
		errReaderDone: make(chan struct{}),
		lastUsed:      time.Now(),
	}

	go func() {
		_ = cmd.Wait()
		w.dead.Store(true)
		close(w.waitCh)
	}()

	w.readersStarted = true
	go w.readStdout(outR)
	go w.readStderr(errR)

	// Accept the single authenticated loopback control connection, verifying each peer
	// concurrently with a short deadline so an unrelated local connection cannot stall startup.
	ctrlCh := make(chan net.Conn, 1)
	handshakeDone := make(chan struct{})
	var verifyWG sync.WaitGroup
	go func() {
		defer func() {
			verifyWG.Wait()
			close(handshakeDone)
		}()
		if tcpLn, ok := ln.(*net.TCPListener); ok {
			_ = tcpLn.SetDeadline(time.Now().Add(15 * time.Second))
		}
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			verifyWG.Add(1)
			go func(conn net.Conn) {
				defer verifyWG.Done()
				_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				line, rErr := bufio.NewReader(conn).ReadString('\n')
				_ = conn.SetReadDeadline(time.Time{})
				if rErr == nil && strings.TrimSpace(line) == token {
					select {
					case ctrlCh <- conn:
						_ = ln.Close()
					default:
						_ = conn.Close()
					}
					return
				}
				_ = conn.Close()
			}(c)
		}
	}()

	var ctrl net.Conn
	select {
	case ctrl = <-ctrlCh:
	case <-handshakeDone:
		select {
		case ctrl = <-ctrlCh:
		default:
		}
	case <-w.waitCh:
		_ = ln.Close()
	case <-ctx.Done():
		_ = ln.Close()
		<-handshakeDone
		select {
		case leaked := <-ctrlCh:
			_ = leaked.Close()
		default:
		}
		w.close()
		return nil, ctx.Err()
	}
	_ = ln.Close()
	<-handshakeDone
	// Remove the bootstrap file once PowerShell has parsed it and connected.
	_ = os.Remove(w.bootstrapFile)
	w.bootstrapFile = ""

	if ctrl == nil {
		select {
		case leaked := <-ctrlCh:
			_ = leaked.Close()
		default:
		}
		w.close()
		return nil, fmt.Errorf("proc: persistent pwsh failed control handshake")
	}
	if tcpConn, ok := ctrl.(*net.TCPConn); ok {
		_ = tcpConn.SetNoDelay(true)
	}
	w.ctrl = ctrl
	return w, nil
}

func (w *pwshWorker) isAlive() bool {
	if w == nil || w.dead.Load() {
		return false
	}
	select {
	case <-w.waitCh:
		return false
	default:
		return true
	}
}

func (w *pwshWorker) close() {
	if w == nil {
		return
	}
	w.dead.Store(true)
	if w.ctrl != nil {
		_ = w.ctrl.Close()
	}
	if w.killFn != nil {
		w.killFn()
	}
	select {
	case <-w.waitCh:
	case <-time.After(500 * time.Millisecond):
	}
	if w.readersStarted {
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		if w.outReaderDone != nil {
			select {
			case <-w.outReaderDone:
			case <-drainCtx.Done():
			}
		}
		if w.errReaderDone != nil {
			select {
			case <-w.errReaderDone:
			case <-drainCtx.Done():
			}
		}
		drainCancel()
	}
	if w.bootstrapFile != "" {
		_ = os.Remove(w.bootstrapFile)
		w.bootstrapFile = ""
	}
}

func (w *pwshWorker) activeSink() *pwshRunSink {
	w.sinkMu.Lock()
	s := w.sink
	w.sinkMu.Unlock()
	return s
}

func (w *pwshWorker) readStdout(r *os.File) {
	defer close(w.outReaderDone)
	defer func() { _ = r.Close() }()
	tmp := make([]byte, pwshReadChunkBytes)
	var pending []byte
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			s := w.activeSink()
			if s != nil {
				pending = append(pending, tmp[:n]...)
				pending = w.drainStdoutBuffer(s, pending)
			}
		}
		if err != nil {
			w.dead.Store(true)
			if s := w.activeSink(); s != nil {
				if len(pending) > 0 {
					_, _ = s.outCap.Write(pending)
					pending = nil
				}
				select {
				case s.outDone <- -1:
				default:
				}
			}
			return
		}
	}
}

func (w *pwshWorker) drainStdoutBuffer(s *pwshRunSink, buf []byte) []byte {
	idx := bytes.Index(buf, s.outSentinel)
	if idx >= 0 {
		after := buf[idx+len(s.outSentinel):]
		nl := bytes.IndexByte(after, '\n')
		if nl < 0 {
			// Sentinel found, wait for the trailing ":<rc>\n".
			return buf
		}
		if idx > 0 {
			_, _ = s.outCap.Write(buf[:idx])
		}
		codePart := strings.TrimSpace(string(after[:nl]))
		codePart = strings.TrimPrefix(codePart, ":")
		rc := 0
		if parsed, pErr := strconv.Atoi(codePart); pErr == nil {
			rc = parsed
		}
		select {
		case s.outDone <- rc:
		default:
		}
		rem := after[nl+1:]
		if len(rem) == 0 {
			return buf[:0]
		}
		next := make([]byte, len(rem))
		copy(next, rem)
		return next
	}

	// Keep a tail window of len(outSentinel)-1 bytes in case the sentinel straddles reads.
	keep := len(s.outSentinel) - 1
	if len(buf) > keep {
		flushLen := len(buf) - keep
		_, _ = s.outCap.Write(buf[:flushLen])
		copy(buf, buf[flushLen:])
		return buf[:keep]
	}
	return buf
}

func (w *pwshWorker) readStderr(r *os.File) {
	defer close(w.errReaderDone)
	defer func() { _ = r.Close() }()
	tmp := make([]byte, pwshReadChunkBytes)
	var pending []byte
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			s := w.activeSink()
			if s != nil {
				pending = append(pending, tmp[:n]...)
				pending = w.drainStderrBuffer(s, pending)
			}
		}
		if err != nil {
			w.dead.Store(true)
			if s := w.activeSink(); s != nil {
				if len(pending) > 0 {
					_, _ = s.errCap.Write(pending)
					pending = nil
				}
				select {
				case s.errDone <- struct{}{}:
				default:
				}
			}
			return
		}
	}
}

func (w *pwshWorker) drainStderrBuffer(s *pwshRunSink, buf []byte) []byte {
	idx := bytes.Index(buf, s.errSentinel)
	if idx >= 0 {
		after := buf[idx+len(s.errSentinel):]
		nl := bytes.IndexByte(after, '\n')
		if nl < 0 {
			return buf
		}
		if idx > 0 {
			_, _ = s.errCap.Write(buf[:idx])
		}
		select {
		case s.errDone <- struct{}{}:
		default:
		}
		rem := after[nl+1:]
		if len(rem) == 0 {
			return buf[:0]
		}
		next := make([]byte, len(rem))
		copy(next, rem)
		return next
	}

	keep := len(s.errSentinel) - 1
	if len(buf) > keep {
		flushLen := len(buf) - keep
		_, _ = s.errCap.Write(buf[:flushLen])
		copy(buf, buf[flushLen:])
		return buf[:keep]
	}
	return buf
}

func quotePSLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func newPoolNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func stagePooledPs1(code string) (string, func(), error) {
	f, err := os.CreateTemp("", "agy-dart-pool-*.ps1")
	if err != nil {
		return "", nil, fmt.Errorf("proc: create pooled ps1: %w", err)
	}
	tmpPath := f.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	staged := code
	if strings.TrimSpace(code) != "" {
		staged = code + "\n" + psExitEpilogue
	}
	if _, err := f.WriteString("\uFEFF" + staged); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, fmt.Errorf("proc: write pooled ps1: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, fmt.Errorf("proc: chmod pooled ps1: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("proc: close pooled ps1: %w", err)
	}
	return tmpPath, cleanup, nil
}

// RunPowerShellPooled executes an inline PowerShell script on a resident
// PowerShell worker pool using Microsoft agent-framework-go / go-powershell
// style sentinel framing (stdout + stderr boundaries, cwd re-anchoring, and
// kill-on-timeout process-tree teardown).
func RunPowerShellPooled(ctx context.Context, opts PowerShellPoolOptions) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{ExitCode: -1, TimedOut: errors.Is(err, context.DeadlineExceeded)}, err
	}

	psBin, err := ResolvePowerShellBinary(opts.PreferPwsh, opts.Env)
	if err != nil {
		return Result{ExitCode: -1}, err
	}
	env := opts.Env
	if len(env) == 0 {
		env = os.Environ()
	}

	tmpPath, cleanup, err := stagePooledPs1(opts.Code)
	if err != nil {
		return Result{ExitCode: -1}, err
	}
	defer cleanup()

	start := time.Now()
	key := pwshPoolKey{bin: psBin, envHash: envFingerprint(env)}
	w, err := defaultPwshPool.acquire(ctx, key, env)
	if err != nil {
		return Result{ExitCode: -1, TimedOut: errors.Is(err, context.DeadlineExceeded), Elapsed: time.Since(start)}, err
	}

	// Start the per-script execution timeout AFTER worker acquisition so cold
	// pwsh startup does not consume the caller's script timeout budget (e.g. 1s).
	execCtx := ctx
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		execCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	nonce := newPoolNonce()
	outSentinel := "__AGY_OUT_" + nonce + "__"
	errSentinel := "__AGY_ERR_" + nonce + "__"

	outCap := newCaptureWriterWithHook(opts.Capture, opts.OnStdout)
	errCap := newCaptureWriterWithHook(opts.Capture, opts.OnStderr)
	sink := &pwshRunSink{
		outCap:      outCap,
		errCap:      errCap,
		outSentinel: []byte(outSentinel),
		errSentinel: []byte(errSentinel),
		outDone:     make(chan int, 1),
		errDone:     make(chan struct{}, 1),
	}

	w.sinkMu.Lock()
	w.sink = sink
	w.sinkMu.Unlock()

	clearSink := func() {
		w.sinkMu.Lock()
		if w.sink == sink {
			w.sink = nil
		}
		w.sinkMu.Unlock()
	}

	dirB64 := ""
	if trimmedDir := strings.TrimSpace(opts.Dir); trimmedDir != "" {
		dirB64 = base64.StdEncoding.EncodeToString([]byte(trimmedDir))
	}
	scriptB64 := base64.StdEncoding.EncodeToString([]byte(tmpPath))
	frame := dirB64 + "\t" + scriptB64 + "\t" + errSentinel + "\t" + outSentinel + "\n"

	if _, wErr := io.WriteString(w.ctrl, frame); wErr != nil {
		clearSink()
		w.close()
		return Result{
			ExitCode: -1,
			Stdout:   outCap.snapshot(),
			Stderr:   errCap.snapshot(),
			Elapsed:  time.Since(start),
		}, wErr
	}

	var (
		exitCode int
		gotOut   bool
		gotErr   bool
	)
	for !(gotOut && gotErr) {
		select {
		case rc := <-sink.outDone:
			exitCode = rc
			gotOut = true
		case <-sink.errDone:
			gotErr = true
		case <-execCtx.Done():
			// Kill the process tree FIRST while sink is still attached so readStdout/readStderr
			// flush any buffered tail bytes held back for sentinel framing on pipe EOF.
			w.close()
			clearSink()
			timedOut := errors.Is(execCtx.Err(), context.DeadlineExceeded)
			return Result{
				ExitCode: 1,
				TimedOut: timedOut,
				Stdout:   outCap.snapshot(),
				Stderr:   errCap.snapshot(),
				Elapsed:  time.Since(start),
			}, execCtx.Err()
		}
	}

	clearSink()
	var runErr error
	if !w.isAlive() || exitCode < 0 {
		w.close()
		if exitCode < 0 {
			runErr = fmt.Errorf("proc: persistent pwsh worker exited unexpectedly")
		}
	} else {
		defaultPwshPool.release(w)
	}

	if runErr == nil && exitCode != 0 {
		runErr = fmt.Errorf("exit status %d", exitCode)
	}
	return Result{
		ExitCode: exitCode,
		Stdout:   outCap.snapshot(),
		Stderr:   errCap.snapshot(),
		Elapsed:  time.Since(start),
	}, runErr
}
