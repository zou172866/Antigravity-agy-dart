package notify

import (
	"agy-dart/internal/lazyre"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	NotifyClickExitCode    = 42
	NotifyClickStdoutToken = "AGY_CLICKED"
	defaultDesktopTitle    = "agy-dart Stall Watchdog"
	defaultDesktopBody     = "Session appears stalled. Open agy-dart Sidecar for Rescue Brief."
	desktopTimeout         = 15 * time.Second
)

type EventKind string

const (
	EventStall              EventKind = "stall"
	EventSafetyMonitor      EventKind = "safety_monitor"
	EventWatermarkCritical  EventKind = "watermark_critical"
	EventKeepaliveExhausted EventKind = "keepalive_exhausted"
	EventTest               EventKind = "test"
)

type Message struct {
	Event          EventKind
	Severity       string
	Conv           identity.ConvID
	ConvTitle      string
	WorkspaceLabel string
	Cwd            string
	Title          string
	Body           string
	Metrics        map[string]any
	Lang           string
}

type Desktop interface {
	Show(ctx context.Context, m Message) (clicked bool, err error)
}

type osDesktop struct {
	run func(ctx context.Context, spec proc.Spec) (proc.Result, error)
}

func NewDesktop() Desktop {
	return &osDesktop{run: proc.Run}
}

func (d *osDesktop) Show(ctx context.Context, m Message) (bool, error) {
	spec, err := buildDesktopCommand(runtime.GOOS, m, os.Environ())
	if err != nil {
		return false, err
	}
	res, runErr := d.run(ctx, spec)
	if res.ExitCode == NotifyClickExitCode || strings.Contains(res.Stdout.String(), NotifyClickStdoutToken) {
		return true, nil
	}
	return false, runErr
}

var controlCharsRE = lazyre.New(`[\r\n\t\x00-\x1f\x7f]+`)

func sanitizeDesktopText(raw string, maxBytes int) string {
	cleaned := controlCharsRE.ReplaceAllString(raw, " ")
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return ""
	}
	redacted, _ := security.Redact(cleaned)
	return strings.TrimSpace(utf8cap.Truncate(redacted, maxBytes))
}

func formatWorkspaceLabel(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	base := filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return ""
	}
	return base
}

func buildDesktopCommand(goos string, m Message, baseEnv []string) (proc.Spec, error) {
	safeTitle := sanitizeDesktopText(m.Title, 60)
	if safeTitle == "" {
		safeTitle = defaultDesktopTitle
	}
	safeBody := sanitizeDesktopText(m.Body, 220)
	if safeBody == "" {
		safeBody = defaultDesktopBody
	}

	safeConvID := string(identity.SanitizeConvID(string(m.Conv)))
	safeCwd := sanitizeDesktopText(m.Cwd, 260)
	wsRaw := strings.TrimSpace(m.WorkspaceLabel)
	if wsRaw == "" && safeCwd != "" {
		wsRaw = formatWorkspaceLabel(safeCwd)
	}
	safeWsLabel := sanitizeDesktopText(wsRaw, 64)
	safeConvTitle := sanitizeDesktopText(m.ConvTitle, 64)

	switch goos {
	case "windows":
		psBin, err := resolveWindowsPowerShell()
		if err != nil {
			return proc.Spec{}, err
		}
		env := withExtraEnv(baseEnv, map[string]string{
			"AGY_DART_NOTIFY_TITLE":      safeTitle,
			"AGY_DART_NOTIFY_BODY":       safeBody,
			"AGY_DART_NOTIFY_CONV_ID":    safeConvID,
			"AGY_DART_NOTIFY_CWD":        safeCwd,
			"AGY_DART_NOTIFY_WS_LABEL":   safeWsLabel,
			"AGY_DART_NOTIFY_CONV_TITLE": safeConvTitle,
		})
		psScript := strings.Join([]string{
			"$t = [Environment]::GetEnvironmentVariable('AGY_DART_NOTIFY_TITLE');",
			"$b = [Environment]::GetEnvironmentVariable('AGY_DART_NOTIFY_BODY');",
			"$script:clicked = $false;",
			"$script:closed = $false;",
			"try {",
			"  Add-Type -AssemblyName System.Windows.Forms -ErrorAction Stop;",
			"  Add-Type -AssemblyName System.Drawing -ErrorAction Stop;",
			"  $ni = New-Object System.Windows.Forms.NotifyIcon;",
			"  $ni.Icon = [System.Drawing.SystemIcons]::Warning;",
			"  $ni.BalloonTipIcon = [System.Windows.Forms.ToolTipIcon]::Warning;",
			"  $ni.BalloonTipTitle = $t;",
			"  $ni.BalloonTipText = $b;",
			"  $ni.add_BalloonTipClicked({ $script:clicked = $true });",
			"  $ni.add_BalloonTipClosed({ $script:closed = $true });",
			"  $ni.Visible = $true;",
			"  $ni.ShowBalloonTip(5000);",
			"  $sw = [System.Diagnostics.Stopwatch]::StartNew();",
			"  while (-not $script:clicked -and -not $script:closed -and $sw.ElapsedMilliseconds -lt 6500) {",
			"    [System.Windows.Forms.Application]::DoEvents();",
			"    Start-Sleep -Milliseconds 60;",
			"  }",
			"  [System.Windows.Forms.Application]::DoEvents();",
			"  $ni.Visible = $false;",
			"  $ni.Dispose();",
			"} catch {}",
			"if ($script:clicked) {",
			fmt.Sprintf("  try { [Console]::Out.WriteLine('%s'); [Console]::Out.Flush(); Start-Sleep -Milliseconds 25; } catch {}", NotifyClickStdoutToken),
			fmt.Sprintf("  [Environment]::Exit(%d);", NotifyClickExitCode),
			"}",
		}, " ")
		return proc.Spec{
			Path:    psBin,
			Args:    []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", psScript},
			Dir:     os.TempDir(),
			Env:     env,
			Capture: proc.Capture{HeadMax: 1024, TailMax: 256},
			Timeout: desktopTimeout,
		}, nil

	case "darwin":
		bin, err := exec.LookPath("osascript")
		if err != nil {
			bin = "osascript"
		}
		return proc.Spec{
			Path: bin,
			Args: []string{
				"-e",
				"on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run",
				"--",
				safeTitle,
				safeBody,
			},
			Dir:     os.TempDir(),
			Env:     baseEnv,
			Capture: proc.Capture{HeadMax: 512, TailMax: 128},
			Timeout: desktopTimeout,
		}, nil

	default:
		bin, err := exec.LookPath("notify-send")
		if err != nil {
			bin = "notify-send"
		}
		return proc.Spec{
			Path:    bin,
			Args:    []string{"--app-name=agy-dart", "--urgency=normal", "--", safeTitle, safeBody},
			Dir:     os.TempDir(),
			Env:     baseEnv,
			Capture: proc.Capture{HeadMax: 512, TailMax: 128},
			Timeout: desktopTimeout,
		}, nil
	}
}

func resolveWindowsPowerShell() (string, error) {
	if runtime.GOOS == "windows" {
		if p, err := proc.SystemBinary(`WindowsPowerShell\v1.0\powershell.exe`); err == nil {
			return p, nil
		}
		return exec.LookPath("powershell.exe")
	}
	return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, nil
}

func withExtraEnv(base []string, extra map[string]string) []string {
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		if _, override := extra[kv[:eq]]; !override {
			out = append(out, kv)
		}
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}
