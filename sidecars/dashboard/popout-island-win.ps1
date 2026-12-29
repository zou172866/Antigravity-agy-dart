param(
  [string]$DockPosition = "top-center"
)

$ErrorActionPreference = "Stop"

# Read configuration strictly from process environment (never CLI args, preventing token leaks in process listings)
$apiBase = if ($env:AGY_DART_ISLAND_API_BASE) { $env:AGY_DART_ISLAND_API_BASE.Trim().TrimEnd('/') } else { "" }
$apiToken = if ($env:AGY_DART_ISLAND_TOKEN) { $env:AGY_DART_ISLAND_TOKEN.Trim() } else { "" }
$initTheme = if ($env:AGY_DART_ISLAND_THEME) { $env:AGY_DART_ISLAND_THEME.Trim().ToLowerInvariant() } else { "light" }
$initPalette = if ($env:AGY_DART_ISLAND_PALETTE) { $env:AGY_DART_ISLAND_PALETTE.Trim().ToLowerInvariant() } else { "macaron" }
$initLang = if ($env:AGY_DART_ISLAND_LANG) { $env:AGY_DART_ISLAND_LANG.Trim().ToLowerInvariant() } else { "zh" }
$initPin = if ($env:AGY_DART_ISLAND_PIN -eq "0") { $false } else { $true }
$initShowQuota = if ($env:AGY_DART_ISLAND_SHOW_QUOTA -eq "0") { $false } else { $true }
$initHostOnly = if ($env:AGY_DART_ISLAND_HOST_ONLY -eq "0") { $false } else { $true }
$initAutoLaunch = ($env:AGY_DART_ISLAND_AUTO_LAUNCH -eq "1")
$initConvId = if ($env:AGY_DART_ISLAND_CONV_ID) { $env:AGY_DART_ISLAND_CONV_ID.Trim() } else { "" }
$isDemoMode = ($env:AGY_DART_ISLAND_DEMO -eq "1")
$parentPid = 0
if ($env:AGY_DART_ISLAND_PARENT_PID) {
  $parsedParentPid = 0
  if ([int]::TryParse($env:AGY_DART_ISLAND_PARENT_PID.Trim(), [ref]$parsedParentPid) -and $parsedParentPid -gt 1) {
    $parentPid = $parsedParentPid
  }
}

function Resolve-SafeCrashLogPath([string]$raw) {
  $fallback = Join-Path ([System.IO.Path]::GetTempPath()) "agy-dart-island-crash.log"
  if ([string]::IsNullOrWhiteSpace($raw)) { return $fallback }
  $p = $raw.Trim()
  if ($p.Length -gt 512) { return $fallback }
  if ($p -match '[\x00-\x1f\x7f]') { return $fallback }
  if ($p.StartsWith("\\") -or $p.StartsWith("//")) { return $fallback }
  foreach ($seg in ($p -split '[\\/]')) {
    if ($seg -eq "..") { return $fallback }
  }
  try {
    if (-not [System.IO.Path]::IsPathRooted($p)) { return $fallback }
  } catch {
    return $fallback
  }
  return $p
}
$crashLogPath = Resolve-SafeCrashLogPath $env:AGY_DART_ISLAND_LOG_PATH

# Strict loopback-only guard
function Test-SafeLoopbackBase([string]$raw) {
  if ([string]::IsNullOrWhiteSpace($raw)) { return $false }
  try {
    $u = [System.Uri]$raw
    if ($u.Scheme -ne "http") { return $false }
    if (-not ($u.Host -eq "127.0.0.1" -or $u.Host -eq "localhost" -or $u.Host -eq "::1" -or $u.Host -eq "[::1]")) { return $false }
    if ($u.Port -le 0 -or $u.Port -gt 65535) { return $false }
    return $true
  } catch {
    return $false
  }
}

if (-not $isDemoMode -and -not (Test-SafeLoopbackBase $apiBase)) {
  exit 2
}

if ($initTheme -ne "mocha") { $initTheme = "light" }
if ($initPalette -notin @("macaron", "sakura", "unit00", "kairos", "pandora", "echo3", "candy", "classic")) { $initPalette = "macaron" }
if ($initLang -ne "en") { $initLang = "zh" }

Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Windows.Forms, System.Xaml

# Ensure only one Dynamic Island instance runs per API base (prevents accidental duplicate overlays)
$mutexCreated = $false
$script:ownsSingleMutex = $false
$mutexKey = if ($isDemoMode) { "Local\AgyDartCompanionIslandDemo" } else { "Local\AgyDartCompanionIsland" }
$singleMutex = New-Object System.Threading.Mutex($true, $mutexKey, [ref]$mutexCreated)
if ($mutexCreated) {
  $script:ownsSingleMutex = $true
} else {
  $acquired = $false
  try {
    $acquired = [bool]$singleMutex.WaitOne(4500)
  } catch {
    $ex = $_.Exception
    if (($ex -is [System.Threading.AbandonedMutexException]) -or ($ex -and $ex.InnerException -is [System.Threading.AbandonedMutexException])) {
      $acquired = $true
    } else {
      $acquired = $false
    }
  }
  if ($acquired) {
    $script:ownsSingleMutex = $true
  } else {
    try { $singleMutex.Dispose() } catch {}
    [System.Environment]::ExitCode = 11
    try { $host.SetShouldExit(11) } catch {}
    exit 11
  }
}

# Compiled C# 5.0 runtime: Win32 non-activating overlay + multi-monitor bounds, non-blocking HTTP/SSE client,
# and 60/120Hz velocity-preserving damped spring physics engine (zero idle CPU, zero per-frame PowerShell callbacks).
$islandCsCode = @'
using System;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Shapes;
using System.Windows.Threading;

namespace AgyDartIsland {
  public static class IslandCrashLog {
    private static readonly object _logLock = new object();
    private static volatile string _logPath = "";
    private const long MaxBytes = 131072L;

    public static void Configure(string path) {
      if (!string.IsNullOrWhiteSpace(path)) {
        _logPath = path.Trim();
      }
    }

    public static void Log(string source, string detail) {
      try {
        string target = _logPath;
        if (string.IsNullOrEmpty(target)) return;
        string safeSource = string.IsNullOrEmpty(source) ? "unknown" : source;
        string safeDetail = detail ?? "";
        string line = DateTime.UtcNow.ToString("yyyy-MM-ddTHH:mm:ss.fffZ")
          + " [" + safeSource + "] " + safeDetail + Environment.NewLine;
        lock (_logLock) {
          string dir = System.IO.Path.GetDirectoryName(target);
          if (!string.IsNullOrEmpty(dir) && !Directory.Exists(dir)) {
            Directory.CreateDirectory(dir);
          }
          bool truncate = false;
          try {
            FileInfo fi = new FileInfo(target);
            if (fi.Exists && fi.Length >= MaxBytes) {
              truncate = true;
            }
          } catch {}
          if (truncate) {
            File.WriteAllText(target, line, Encoding.UTF8);
          } else {
            File.AppendAllText(target, line, Encoding.UTF8);
          }
        }
      } catch {}
    }

    public static void LogException(string source, Exception ex) {
      try {
        if (ex == null) {
          Log(source, "(null exception)");
          return;
        }
        StringBuilder sb = new StringBuilder();
        sb.Append(ex.GetType().FullName);
        sb.Append(": ");
        sb.Append(ex.Message ?? "");
        if (!string.IsNullOrEmpty(ex.StackTrace)) {
          sb.Append(" | ");
          sb.Append(ex.StackTrace.Replace("\r", " ").Replace("\n", " "));
        }
        if (ex.InnerException != null) {
          sb.Append(" | Inner: ");
          sb.Append(ex.InnerException.GetType().FullName);
          sb.Append(": ");
          sb.Append(ex.InnerException.Message ?? "");
        }
        Log(source, sb.ToString());
      } catch {}
    }
  }

  [StructLayout(LayoutKind.Sequential)]
  public struct NativeRect {
    public int Left;
    public int Top;
    public int Right;
    public int Bottom;
  }

  [StructLayout(LayoutKind.Sequential)]
  public struct NativeMonitorInfo {
    public int cbSize;
    public NativeRect rcMonitor;
    public NativeRect rcWork;
    public uint dwFlags;
  }

  public static class IslandWin32 {
    private const int GWL_EXSTYLE = -20;
    private const int WS_EX_TOOLWINDOW = 0x00000080;
    private const int WS_EX_NOACTIVATE = 0x08000000;
    private const int WM_MOUSEACTIVATE = 0x0021;
    private const int WM_RBUTTONDOWN = 0x0204;
    private const int WM_RBUTTONUP = 0x0205;
    private const int MA_NOACTIVATE = 3;
    private const uint MONITOR_DEFAULTTONEAREST = 2;
    private const int SW_HIDE = 0;
    private const int SW_SHOWNA = 8;
    private const uint SWP_NOSIZE = 0x0001;
    private const uint SWP_NOMOVE = 0x0002;
    private const uint SWP_NOACTIVATE = 0x0010;
    private const uint EVENT_SYSTEM_FOREGROUND = 0x0003;
    private const uint EVENT_SYSTEM_MINIMIZESTART = 0x0016;
    private const uint EVENT_SYSTEM_MINIMIZEEND = 0x0017;
    private const uint WINEVENT_OUTOFCONTEXT = 0x0000;
    private const uint WINEVENT_SKIPOWNPROCESS = 0x0002;
    private const uint PROCESS_QUERY_LIMITED_INFORMATION = 0x1000;

    private delegate void WinEventDelegate(
      IntPtr hWinEventHook,
      uint eventType,
      IntPtr hwnd,
      int idObject,
      int idChild,
      uint dwEventThread,
      uint dwmsEventTime
    );

    private static readonly uint _ownPid = (uint)Process.GetCurrentProcess().Id;
    private static readonly HwndSourceHook _wndProcHook = new HwndSourceHook(WndProc);
    private static volatile bool _allowActivation = false;
    private static HwndSource _attachedSource = null;
    private static WinEventDelegate _winEventCb = null;
    private static IntPtr _fgHook = IntPtr.Zero;
    private static IntPtr _minHook = IntPtr.Zero;
    private static Dispatcher _fgDispatcher = null;
    private static Action _onForegroundChanged = null;
    private static int _fgNotifyQueued = 0;

    [DllImport("user32.dll", EntryPoint = "GetWindowLong")]
    private static extern int GetWindowLong32(IntPtr hWnd, int nIndex);

    [DllImport("user32.dll", EntryPoint = "GetWindowLongPtr")]
    private static extern IntPtr GetWindowLongPtr64(IntPtr hWnd, int nIndex);

    [DllImport("user32.dll", EntryPoint = "SetWindowLong")]
    private static extern int SetWindowLong32(IntPtr hWnd, int nIndex, int dwNewLong);

    [DllImport("user32.dll", EntryPoint = "SetWindowLongPtr")]
    private static extern IntPtr SetWindowLongPtr64(IntPtr hWnd, int nIndex, IntPtr dwNewLong);

    [DllImport("user32.dll")]
    private static extern IntPtr MonitorFromWindow(IntPtr hWnd, uint dwFlags);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern bool GetMonitorInfo(IntPtr hMonitor, ref NativeMonitorInfo lpmi);

    [DllImport("user32.dll")]
    private static extern IntPtr GetForegroundWindow();

    [DllImport("user32.dll")]
    private static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint lpdwProcessId);

    [DllImport("user32.dll")]
    private static extern bool IsWindowVisible(IntPtr hWnd);

    [DllImport("user32.dll")]
    private static extern bool IsIconic(IntPtr hWnd);

    [DllImport("user32.dll")]
    private static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);

    [DllImport("user32.dll")]
    private static extern bool SetWindowPos(IntPtr hWnd, IntPtr hWndInsertAfter, int X, int Y, int cx, int cy, uint uFlags);

    [DllImport("user32.dll")]
    private static extern IntPtr SetWinEventHook(
      uint eventMin,
      uint eventMax,
      IntPtr hmodWinEventProc,
      WinEventDelegate lpfnWinEventProc,
      uint idProcess,
      uint idThread,
      uint dwFlags
    );

    [DllImport("user32.dll")]
    private static extern bool UnhookWinEvent(IntPtr hWinEventHook);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint dwDesiredAccess, bool bInheritHandle, uint dwProcessId);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool QueryFullProcessImageName(IntPtr hProcess, uint dwFlags, StringBuilder lpExeName, ref uint lpdwSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr hObject);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GetExitCodeProcess(IntPtr hProcess, out uint lpExitCode);

    public static bool IsProcessAlive(int pid) {
      if (pid <= 1) return true;
      try {
        IntPtr hProc = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, (uint)pid);
        if (hProc != IntPtr.Zero) {
          try {
            uint code = 0;
            if (!GetExitCodeProcess(hProc, out code)) return true;
            return code == 259u;
          } finally {
            CloseHandle(hProc);
          }
        }
        int err = Marshal.GetLastWin32Error();
        if (err == 5) return true;
        if (err == 87) return false;
        try {
          using (Process p = Process.GetProcessById(pid)) {
            return !p.HasExited;
          }
        } catch (ArgumentException) {
          return false;
        } catch {
          return true;
        }
      } catch {
        return true;
      }
    }

    private static long GetWindowLongAuto(IntPtr hWnd, int nIndex) {
      if (IntPtr.Size == 8) return GetWindowLongPtr64(hWnd, nIndex).ToInt64();
      return (long)GetWindowLong32(hWnd, nIndex);
    }

    private static void SetWindowLongAuto(IntPtr hWnd, int nIndex, long value) {
      if (IntPtr.Size == 8) SetWindowLongPtr64(hWnd, nIndex, new IntPtr(value));
      else SetWindowLong32(hWnd, nIndex, (int)value);
    }

    public static void SetAllowActivation(bool allow) {
      _allowActivation = allow;
    }

    public static void AttachWindow(Window window) {
      if (window == null) return;
      WindowInteropHelper helper = new WindowInteropHelper(window);
      IntPtr hwnd = helper.Handle;
      if (hwnd == IntPtr.Zero) return;
      try {
        long ex = GetWindowLongAuto(hwnd, GWL_EXSTYLE);
        ex |= WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE;
        SetWindowLongAuto(hwnd, GWL_EXSTYLE, ex);
      } catch {}
      HwndSource src = HwndSource.FromHwnd(hwnd);
      if (src != null) {
        _attachedSource = src;
        src.AddHook(_wndProcHook);
      }
    }

    public static void AttachForegroundWatcher(Dispatcher dispatcher, Action onChanged) {
      DetachForegroundWatcher();
      if (dispatcher == null || onChanged == null) return;
      _fgDispatcher = dispatcher;
      _onForegroundChanged = onChanged;
      _winEventCb = new WinEventDelegate(OnWinEvent);
      uint flags = WINEVENT_OUTOFCONTEXT | WINEVENT_SKIPOWNPROCESS;
      try {
        _fgHook = SetWinEventHook(EVENT_SYSTEM_FOREGROUND, EVENT_SYSTEM_FOREGROUND, IntPtr.Zero, _winEventCb, 0, 0, flags);
        _minHook = SetWinEventHook(EVENT_SYSTEM_MINIMIZESTART, EVENT_SYSTEM_MINIMIZEEND, IntPtr.Zero, _winEventCb, 0, 0, flags);
      } catch {}
    }

    public static void DetachForegroundWatcher() {
      if (_fgHook != IntPtr.Zero) {
        try { UnhookWinEvent(_fgHook); } catch {}
        _fgHook = IntPtr.Zero;
      }
      if (_minHook != IntPtr.Zero) {
        try { UnhookWinEvent(_minHook); } catch {}
        _minHook = IntPtr.Zero;
      }
      _onForegroundChanged = null;
      _fgDispatcher = null;
      _winEventCb = null;
      Interlocked.Exchange(ref _fgNotifyQueued, 0);
    }

    public static void DetachWindow() {
      DetachForegroundWatcher();
      if (_attachedSource != null) {
        try { _attachedSource.RemoveHook(_wndProcHook); } catch {}
        _attachedSource = null;
      }
    }

    private static void OnWinEvent(
      IntPtr hWinEventHook,
      uint eventType,
      IntPtr hwnd,
      int idObject,
      int idChild,
      uint dwEventThread,
      uint dwmsEventTime
    ) {
      Dispatcher d = _fgDispatcher;
      if (d == null || _onForegroundChanged == null) return;
      if (Interlocked.CompareExchange(ref _fgNotifyQueued, 1, 0) != 0) return;
      try {
        d.BeginInvoke(DispatcherPriority.Normal, new Action(() => {
          Interlocked.Exchange(ref _fgNotifyQueued, 0);
          Action cb = _onForegroundChanged;
          if (cb != null) {
            try { cb(); } catch {}
          }
        }));
      } catch {
        Interlocked.Exchange(ref _fgNotifyQueued, 0);
      }
    }

    public static bool IsHostProcessImagePath(string fullPath) {
      if (string.IsNullOrEmpty(fullPath)) return false;
      string trimmed = fullPath.Trim();
      if (trimmed.Length == 0) return false;
      string norm = trimmed.Replace('/', '\\');
      int slash = norm.LastIndexOf('\\');
      string fileName = slash >= 0 ? norm.Substring(slash + 1) : norm;
      string lowerFile = fileName.ToLowerInvariant();
      if (lowerFile.EndsWith(".exe", StringComparison.Ordinal)) {
        lowerFile = lowerFile.Substring(0, lowerFile.Length - 4);
      }
      if (
        lowerFile == "antigravity" ||
        lowerFile == "antigravity ide" ||
        lowerFile == "antigravity-ide" ||
        lowerFile == "antigravity-desktop"
      ) {
        return true;
      }
      if (lowerFile == "electron") {
        string lowerPath = norm.ToLowerInvariant();
        if (
          lowerPath.IndexOf("\\antigravity\\", StringComparison.Ordinal) >= 0 ||
          lowerPath.IndexOf("\\antigravity ide\\", StringComparison.Ordinal) >= 0
        ) {
          return true;
        }
      }
      return false;
    }

    private static string GetProcessImagePath(uint pid) {
      if (pid == 0) return "";
      IntPtr hProc = IntPtr.Zero;
      try {
        hProc = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid);
        if (hProc != IntPtr.Zero) {
          uint cap = 1024;
          StringBuilder sb = new StringBuilder((int)cap);
          if (QueryFullProcessImageName(hProc, 0, sb, ref cap) && cap > 0) {
            return sb.ToString(0, (int)cap);
          }
        }
      } catch {
      } finally {
        if (hProc != IntPtr.Zero) {
          try { CloseHandle(hProc); } catch {}
        }
      }
      try {
        using (Process p = Process.GetProcessById((int)pid)) {
          return p.ProcessName ?? "";
        }
      } catch {
        return "";
      }
    }

    public static bool IsHostForegroundActive(Window window) {
      try {
        IntPtr fg = GetForegroundWindow();
        if (fg == IntPtr.Zero) return false;
        IntPtr ownHwnd = IntPtr.Zero;
        if (window != null) {
          ownHwnd = new WindowInteropHelper(window).Handle;
        }
        if (ownHwnd != IntPtr.Zero && fg == ownHwnd) return true;
        uint pid = 0;
        GetWindowThreadProcessId(fg, out pid);
        if (pid == 0) return false;
        if (pid == _ownPid) return true;
        if (IsIconic(fg)) return false;
        string imagePath = GetProcessImagePath(pid);
        return IsHostProcessImagePath(imagePath);
      } catch {
        return true;
      }
    }

    public static bool IsOverlayVisible(Window window) {
      if (window == null) return false;
      try {
        IntPtr hwnd = new WindowInteropHelper(window).Handle;
        if (hwnd == IntPtr.Zero) return false;
        return IsWindowVisible(hwnd);
      } catch {
        return false;
      }
    }

    public static bool SetOverlayVisible(Window window, bool visible, bool wantTopmost) {
      if (window == null) return false;
      try {
        IntPtr hwnd = new WindowInteropHelper(window).Handle;
        if (hwnd == IntPtr.Zero) return false;
        if (visible) {
          ShowWindow(hwnd, SW_SHOWNA);
          IntPtr insertAfter = wantTopmost ? new IntPtr(-1) : new IntPtr(-2);
          SetWindowPos(hwnd, insertAfter, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
        } else {
          ShowWindow(hwnd, SW_HIDE);
        }
        return IsWindowVisible(hwnd);
      } catch {
        return visible;
      }
    }

    private static IntPtr WndProc(IntPtr hwnd, int msg, IntPtr wParam, IntPtr lParam, ref bool handled) {
      if (msg == WM_MOUSEACTIVATE && !_allowActivation) {
        int mouseMsg = (int)((lParam.ToInt64() >> 16) & 0xFFFF);
        if (mouseMsg != WM_RBUTTONDOWN && mouseMsg != WM_RBUTTONUP) {
          handled = true;
          return new IntPtr(MA_NOACTIVATE);
        }
      }
      return IntPtr.Zero;
    }

    public static Rect GetWorkAreaDip(Window window) {
      try {
        if (window != null) {
          IntPtr hwnd = new WindowInteropHelper(window).Handle;
          if (hwnd != IntPtr.Zero) {
            IntPtr mon = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
            if (mon != IntPtr.Zero) {
              NativeMonitorInfo mi = new NativeMonitorInfo();
              mi.cbSize = Marshal.SizeOf(typeof(NativeMonitorInfo));
              if (GetMonitorInfo(mon, ref mi)) {
                PresentationSource ps = PresentationSource.FromVisual(window);
                if (ps != null && ps.CompositionTarget != null) {
                  Matrix m = ps.CompositionTarget.TransformFromDevice;
                  Point tl = m.Transform(new Point(mi.rcWork.Left, mi.rcWork.Top));
                  Point br = m.Transform(new Point(mi.rcWork.Right, mi.rcWork.Bottom));
                  double w = br.X - tl.X;
                  double h = br.Y - tl.Y;
                  if (w > 200.0 && h > 150.0) {
                    return new Rect(tl.X, tl.Y, w, h);
                  }
                }
              }
            }
          }
        }
      } catch {}
      return SystemParameters.WorkArea;
    }
  }

  public sealed class SpringChannel {
    public double Value;
    public double Target;
    public double Velocity;
    public double Stiffness;
    public double Damping;
    public double Precision;
    public bool Active;

    public SpringChannel(double initial, double stiffness, double damping, double precision) {
      Value = initial;
      Target = initial;
      Velocity = 0.0;
      Stiffness = stiffness;
      Damping = damping;
      Precision = precision;
      Active = false;
    }

    public void Snap(double val) {
      Value = val;
      Target = val;
      Velocity = 0.0;
      Active = false;
    }

    public void Retarget(double target, double stiffness, double damping) {
      Target = target;
      Stiffness = stiffness;
      Damping = damping;
      if (Math.Abs(Value - Target) >= Precision || Math.Abs(Velocity) >= Precision * 4.0) {
        Active = true;
      } else {
        Value = Target;
        Velocity = 0.0;
        Active = false;
      }
    }

    public void AddImpulse(double dv) {
      Velocity += dv;
      Active = true;
    }

    public bool Step(double dt) {
      if (!Active) return false;
      int steps = dt > 0.012 ? 2 : 1;
      double h = dt / (double)steps;
      for (int i = 0; i < steps; i++) {
        double disp = Value - Target;
        double acc = -Stiffness * disp - Damping * Velocity;
        Velocity += acc * h;
        Value += Velocity * h;
      }
      if (Math.Abs(Velocity) < Precision * 6.0 && Math.Abs(Value - Target) < Precision) {
        Value = Target;
        Velocity = 0.0;
        Active = false;
        return true; // emit final exact-target frame so UI settles with 0 sub-pixel residual
      }
      return true;
    }
  }

  public sealed class IslandShadowVisual : FrameworkElement {
    private Brush _sh1;
    private Brush _sh2;
    private Brush _sh3;
    private bool _isComic;
    private Brush _comicShadow;
    private Brush _comicKiss;
    private double _x;
    private double _y;
    private double _w;
    private double _h;
    private double _r;

    public IslandShadowVisual() {
      IsHitTestVisible = false;
      UseLayoutRounding = false;
      SnapsToDevicePixels = false;
    }

    public Brush ShadowLayer1 { get { return _sh1; } set { _sh1 = value; InvalidateVisual(); } }
    public Brush ShadowLayer2 { get { return _sh2; } set { _sh2 = value; InvalidateVisual(); } }
    public Brush ShadowLayer3 { get { return _sh3; } set { _sh3 = value; InvalidateVisual(); } }

    public void SetComicShadow(bool isComic, Brush shadowBrush, Brush rimKissBrush) {
      _isComic = isComic;
      _comicShadow = shadowBrush;
      _comicKiss = rimKissBrush;
      InvalidateVisual();
    }

    public void UpdateBounds(double x, double y, double w, double h, double r) {
      _x = x; _y = y; _w = w; _h = h; _r = r;
      InvalidateVisual();
    }

    internal static StreamGeometry BuildChamferGeometry(Rect rect, double chamfer) {
      StreamGeometry geo = new StreamGeometry();
      double c = Math.Max(0.0, Math.Min(chamfer, Math.Min(rect.Width, rect.Height) * 0.46));
      using (StreamGeometryContext ctx = geo.Open()) {
        ctx.BeginFigure(new Point(rect.Left, rect.Top), true, true);
        ctx.LineTo(new Point(rect.Right - c, rect.Top), true, false);
        if (c > 0.05) ctx.LineTo(new Point(rect.Right, rect.Top + c), true, false);
        ctx.LineTo(new Point(rect.Right, rect.Bottom), true, false);
        ctx.LineTo(new Point(rect.Left + c, rect.Bottom), true, false);
        if (c > 0.05) ctx.LineTo(new Point(rect.Left, rect.Bottom - c), true, false);
      }
      geo.Freeze();
      return geo;
    }

    protected override void OnRender(DrawingContext dc) {
      if (_w <= 2.0 || _h <= 2.0) return;
      if (_isComic) {
        double morphT = Math.Max(0.0, Math.Min(1.0, (_r - 18.0) / 4.0));
        double chamfer = 9.0 + 4.0 * morphT;
        double shOff = 3.5 + 1.0 * morphT;
        if (_comicKiss != null) {
          dc.DrawGeometry(_comicKiss, null, BuildChamferGeometry(new Rect(_x + shOff + 1.0, _y + shOff + 1.0, _w, _h), chamfer));
        }
        if (_comicShadow != null) {
          dc.DrawGeometry(_comicShadow, null, BuildChamferGeometry(new Rect(_x + shOff, _y + shOff, _w, _h), chamfer));
        }
        return;
      }
      if (_sh3 != null) {
        dc.DrawRoundedRectangle(_sh3, null, new Rect(_x - 7.0, _y - 2.0, _w + 14.0, _h + 14.0), _r + 7.0, _r + 7.0);
      }
      if (_sh2 != null) {
        dc.DrawRoundedRectangle(_sh2, null, new Rect(_x - 4.0, _y - 0.5, _w + 8.0, _h + 8.0), _r + 4.0, _r + 4.0);
      }
      if (_sh1 != null) {
        dc.DrawRoundedRectangle(_sh1, null, new Rect(_x - 1.5, _y + 0.5, _w + 3.0, _h + 3.0), _r + 1.5, _r + 1.5);
      }
    }
  }

  public sealed class IslandShellVisual : FrameworkElement {
    private Brush _fill;
    private Pen _borderPen;
    private double _borderThick = 1.5;
    private bool _isComic;
    private Pen _innerBorderPen;
    private Brush _stripeABrush;
    private Brush _stripeBBrush;
    private Pen _inkRulePen;
    private double _x;
    private double _y;
    private double _w = 276.0;
    private double _h = 36.0;
    private double _r = 18.0;

    public IslandShellVisual() {
      IsHitTestVisible = true;
      UseLayoutRounding = false;
      SnapsToDevicePixels = false;
      Cursor = System.Windows.Input.Cursors.SizeAll;
    }

    public double BorderWidth { get { return _borderThick; } }

    public void SetAppearance(Brush fill, Brush borderBrush, double borderThick) {
      _fill = fill;
      _borderThick = Math.Max(0.5, borderThick);
      Pen p = new Pen(borderBrush, _borderThick);
      p.Freeze();
      _borderPen = p;
      InvalidateVisual();
    }

    public void SetComicAppearance(bool isComic, Brush innerBorderBrush, Brush stripeA, Brush stripeB, Brush inkRuleBrush) {
      _isComic = isComic;
      if (isComic && innerBorderBrush != null && inkRuleBrush != null) {
        Pen ip = new Pen(innerBorderBrush, 1.0);
        ip.Freeze();
        _innerBorderPen = ip;
        Pen rp = new Pen(inkRuleBrush, 1.2);
        rp.Freeze();
        _inkRulePen = rp;
        _stripeABrush = stripeA;
        _stripeBBrush = stripeB;
      } else {
        _innerBorderPen = null;
        _inkRulePen = null;
        _stripeABrush = null;
        _stripeBBrush = null;
      }
      InvalidateVisual();
    }

    public void UpdateBounds(double x, double y, double w, double h, double r) {
      _x = x; _y = y; _w = w; _h = h; _r = r;
      InvalidateVisual();
    }

    protected override void OnRender(DrawingContext dc) {
      if (_w <= 2.0 || _h <= 2.0 || _fill == null) return;
      double half = _borderThick * 0.5;
      Rect rect = new Rect(_x + half, _y + half, Math.Max(1.0, _w - _borderThick), Math.Max(1.0, _h - _borderThick));
      if (_isComic) {
        double morphT = Math.Max(0.0, Math.Min(1.0, (_r - 18.0) / 4.0));
        double chamfer = 9.0 + 4.0 * morphT;
        StreamGeometry outerGeo = IslandShadowVisual.BuildChamferGeometry(rect, Math.Max(1.0, chamfer - half));
        dc.DrawGeometry(_fill, null, outerGeo);

        double inL = _x + _borderThick;
        double inT = _y + _borderThick;
        double inR = _x + _w - _borderThick;
        double inB = _y + _h - _borderThick;
        if (inR > inL + 4.0 && inB > inT + 4.0 && _stripeABrush != null && _stripeBBrush != null) {
          double inC = Math.Max(1.0, chamfer - _borderThick);
          double hzH = Math.Min(3.2 + 1.4 * morphT, inB - inT);
          double topRightX = inR - inC;
          double botY = inT + hzH;
          double botRightX = Math.Min(inR, topRightX + hzH);

          StreamGeometry hzBase = new StreamGeometry();
          using (StreamGeometryContext hc = hzBase.Open()) {
            hc.BeginFigure(new Point(inL, inT), true, true);
            hc.LineTo(new Point(topRightX, inT), true, false);
            hc.LineTo(new Point(botRightX, botY), true, false);
            hc.LineTo(new Point(inL, botY), true, false);
          }
          hzBase.Freeze();
          dc.DrawGeometry(_stripeBBrush, null, hzBase);

          for (double xs = inL - hzH; xs < botRightX + 8.0; xs += 16.0) {
            double t0 = Math.Max(inL, Math.Min(topRightX, xs));
            double t1 = Math.Max(inL, Math.Min(topRightX, xs + 8.0));
            double b0 = Math.Max(inL, Math.Min(botRightX, xs + hzH));
            double b1 = Math.Max(inL, Math.Min(botRightX, xs + 8.0 + hzH));
            if (t1 <= t0 + 0.05 && b1 <= b0 + 0.05) continue;
            StreamGeometry seg = new StreamGeometry();
            using (StreamGeometryContext sc = seg.Open()) {
              sc.BeginFigure(new Point(t0, inT), true, true);
              sc.LineTo(new Point(t1, inT), true, false);
              sc.LineTo(new Point(b1, botY), true, false);
              sc.LineTo(new Point(b0, botY), true, false);
            }
            seg.Freeze();
            dc.DrawGeometry(_stripeABrush, null, seg);
          }

          if (_inkRulePen != null) {
            dc.DrawLine(_inkRulePen, new Point(inL, botY + 0.5), new Point(Math.Min(inR, topRightX + hzH + 0.5), botY + 0.5));
          }
        }

        if (_innerBorderPen != null && (_w - _borderThick * 2.0) > 2.0 && (_h - _borderThick * 2.0) > 2.0) {
          Rect structRect = new Rect(_x + _borderThick + 0.5, _y + _borderThick + 0.5,
                                     Math.Max(1.0, _w - _borderThick * 2.0 - 1.0), Math.Max(1.0, _h - _borderThick * 2.0 - 1.0));
          dc.DrawGeometry(null, _innerBorderPen, IslandShadowVisual.BuildChamferGeometry(structRect, Math.Max(1.0, chamfer - _borderThick - 0.5)));
        }
        dc.DrawGeometry(null, _borderPen, outerGeo);
        return;
      }
      double rr = Math.Max(0.0, _r - half);
      dc.DrawRoundedRectangle(_fill, _borderPen, rect, rr, rr);
    }

    protected override HitTestResult HitTestCore(PointHitTestParameters hitTestParameters) {
      Point pt = hitTestParameters.HitPoint;
      if (pt.X >= _x && pt.X <= (_x + _w) && pt.Y >= _y && pt.Y <= (_y + _h)) {
        return new PointHitTestResult(this, pt);
      }
      return null;
    }
  }

  public sealed class ComicTextVisual : FrameworkElement {
    private static void OnGeoCacheInvalidated(DependencyObject d, DependencyPropertyChangedEventArgs e) {
      ComicTextVisual v = d as ComicTextVisual;
      if (v != null) v.InvalidateGeometryCache();
    }

    private static void OnPenCacheInvalidated(DependencyObject d, DependencyPropertyChangedEventArgs e) {
      ComicTextVisual v = d as ComicTextVisual;
      if (v != null) v.InvalidatePenCache();
    }

    private static void OnStrokeThicknessInvalidated(DependencyObject d, DependencyPropertyChangedEventArgs e) {
      ComicTextVisual v = d as ComicTextVisual;
      if (v != null) {
        v.InvalidateGeometryCache();
        v.InvalidatePenCache();
      }
    }

    private static void OnShadowCacheInvalidated(DependencyObject d, DependencyPropertyChangedEventArgs e) {
      ComicTextVisual v = d as ComicTextVisual;
      if (v != null) v.InvalidateTransformCache();
    }

    private static void OnSecondaryShadowInvalidated(DependencyObject d, DependencyPropertyChangedEventArgs e) {
      ComicTextVisual v = d as ComicTextVisual;
      if (v != null) {
        v.InvalidatePenCache();
        v.InvalidateTransformCache();
      }
    }

    public static readonly DependencyProperty TextProperty = DependencyProperty.Register(
      "Text", typeof(string), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(string.Empty, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnGeoCacheInvalidated));

    public static readonly DependencyProperty FontSizeProperty = DependencyProperty.Register(
      "FontSize", typeof(double), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(11.0, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnGeoCacheInvalidated));

    public static readonly DependencyProperty FillProperty = DependencyProperty.Register(
      "Fill", typeof(Brush), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(Brushes.White, FrameworkPropertyMetadataOptions.AffectsRender));

    public static readonly DependencyProperty StrokeProperty = DependencyProperty.Register(
      "Stroke", typeof(Brush), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(Brushes.Black, FrameworkPropertyMetadataOptions.AffectsRender, OnPenCacheInvalidated));

    public static readonly DependencyProperty StrokeThicknessProperty = DependencyProperty.Register(
      "StrokeThickness", typeof(double), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(2.2, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnStrokeThicknessInvalidated));

    public static readonly DependencyProperty ShadowOffsetProperty = DependencyProperty.Register(
      "ShadowOffset", typeof(double), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(1.1, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnShadowCacheInvalidated));

    public static readonly DependencyProperty UseHeavyWeightProperty = DependencyProperty.Register(
      "UseHeavyWeight", typeof(bool), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(true, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnGeoCacheInvalidated));

    public static readonly DependencyProperty SecondaryShadowBrushProperty = DependencyProperty.Register(
      "SecondaryShadowBrush", typeof(Brush), typeof(ComicTextVisual),
      new FrameworkPropertyMetadata(null, FrameworkPropertyMetadataOptions.AffectsMeasure | FrameworkPropertyMetadataOptions.AffectsRender, OnSecondaryShadowInvalidated));

    private static readonly Typeface s_comicTypeface = new Typeface(
      new FontFamily("Source Han Sans CN"),
      FontStyles.Normal,
      FontWeights.Black,
      FontStretches.Normal);

    private static readonly Typeface s_comicBoldTypeface = new Typeface(
      new FontFamily("Source Han Sans CN"),
      FontStyles.Normal,
      FontWeights.Bold,
      FontStretches.Normal);

    private Geometry _cachedGeo;
    private double _cachedTextW;
    private double _cachedTextH;
    private bool _geoDirty = true;
    private Pen _cachedStrokePen;
    private Pen _cachedSecondaryPen;
    private bool _pensDirty = true;
    private TranslateTransform _cachedPrimaryShadowTx;
    private TranslateTransform _cachedSecondaryShadowTx;
    private bool _transformsDirty = true;

    public ComicTextVisual() {
      IsHitTestVisible = false;
    }

    public string Text { get { return (string)GetValue(TextProperty); } set { SetValue(TextProperty, value); } }
    public double FontSize { get { return (double)GetValue(FontSizeProperty); } set { SetValue(FontSizeProperty, value); } }
    public Brush Fill { get { return (Brush)GetValue(FillProperty); } set { SetValue(FillProperty, value); } }
    public Brush Stroke { get { return (Brush)GetValue(StrokeProperty); } set { SetValue(StrokeProperty, value); } }
    public double StrokeThickness { get { return (double)GetValue(StrokeThicknessProperty); } set { SetValue(StrokeThicknessProperty, value); } }
    public double ShadowOffset { get { return (double)GetValue(ShadowOffsetProperty); } set { SetValue(ShadowOffsetProperty, value); } }
    public bool UseHeavyWeight { get { return (bool)GetValue(UseHeavyWeightProperty); } set { SetValue(UseHeavyWeightProperty, value); } }
    public Brush SecondaryShadowBrush { get { return (Brush)GetValue(SecondaryShadowBrushProperty); } set { SetValue(SecondaryShadowBrushProperty, value); } }

    private void InvalidateGeometryCache() {
      _geoDirty = true;
      _cachedGeo = null;
    }

    private void InvalidatePenCache() {
      _pensDirty = true;
      _cachedStrokePen = null;
      _cachedSecondaryPen = null;
    }

    private void InvalidateTransformCache() {
      _transformsDirty = true;
      _cachedPrimaryShadowTx = null;
      _cachedSecondaryShadowTx = null;
    }

    private FormattedText CreateFormattedText() {
      string txt = Text ?? string.Empty;
      double sz = Math.Max(6.0, FontSize);
      Typeface tf = UseHeavyWeight ? s_comicTypeface : s_comicBoldTypeface;
      #pragma warning disable 0618
      return new FormattedText(
        txt,
        System.Globalization.CultureInfo.CurrentUICulture,
        FlowDirection.LeftToRight,
        tf,
        sz,
        Brushes.Black);
      #pragma warning restore 0618
    }

    private void EnsureGeometryCache() {
      if (!_geoDirty) return;
      _geoDirty = false;
      string txt = Text;
      if (string.IsNullOrEmpty(txt)) {
        _cachedGeo = null;
        _cachedTextW = 0.0;
        _cachedTextH = 0.0;
        return;
      }
      FormattedText ft = CreateFormattedText();
      double pad = Math.Max(0.0, StrokeThickness * 0.5);
      _cachedTextW = ft.WidthIncludingTrailingWhitespace;
      _cachedTextH = ft.Height;
      Geometry geo = ft.BuildGeometry(new Point(pad, pad));
      if (geo != null && !geo.IsEmpty()) {
        if (geo.CanFreeze) geo.Freeze();
        _cachedGeo = geo;
      } else {
        _cachedGeo = null;
      }
    }

    private void EnsurePenCache() {
      if (!_pensDirty) return;
      _pensDirty = false;
      Brush strokeBrush = Stroke ?? Brushes.Black;
      double st = Math.Max(0.5, StrokeThickness);
      Pen pen = new Pen(strokeBrush, st);
      pen.LineJoin = PenLineJoin.Round;
      if (pen.CanFreeze) pen.Freeze();
      _cachedStrokePen = pen;

      Brush secShadow = SecondaryShadowBrush;
      if (secShadow != null) {
        Pen secPen = new Pen(secShadow, st);
        secPen.LineJoin = PenLineJoin.Round;
        if (secPen.CanFreeze) secPen.Freeze();
        _cachedSecondaryPen = secPen;
      } else {
        _cachedSecondaryPen = null;
      }
    }

    private void EnsureTransformCache() {
      if (!_transformsDirty) return;
      _transformsDirty = false;
      double sh = Math.Max(0.0, ShadowOffset);
      if (sh > 0.0) {
        TranslateTransform ptx = new TranslateTransform(sh, sh);
        if (ptx.CanFreeze) ptx.Freeze();
        _cachedPrimaryShadowTx = ptx;
        if (SecondaryShadowBrush != null) {
          double secSh = sh + 1.1;
          TranslateTransform stx = new TranslateTransform(secSh, secSh);
          if (stx.CanFreeze) stx.Freeze();
          _cachedSecondaryShadowTx = stx;
        } else {
          _cachedSecondaryShadowTx = null;
        }
      } else {
        _cachedPrimaryShadowTx = null;
        _cachedSecondaryShadowTx = null;
      }
    }

    protected override Size MeasureOverride(Size availableSize) {
      if (string.IsNullOrEmpty(Text)) return new Size(0.0, 0.0);
      EnsureGeometryCache();
      double pad = Math.Max(0.0, StrokeThickness * 0.5);
      double sh = Math.Max(0.0, ShadowOffset);
      double extraSh = (SecondaryShadowBrush != null && sh > 0.0) ? 1.1 : 0.0;
      double totalSh = sh + extraSh;
      return new Size(Math.Ceiling(_cachedTextW + pad * 2.0 + totalSh), Math.Ceiling(_cachedTextH + pad * 2.0 + totalSh));
    }

    protected override void OnRender(DrawingContext dc) {
      if (string.IsNullOrEmpty(Text)) return;
      EnsureGeometryCache();
      Geometry geo = _cachedGeo;
      if (geo == null) return;
      EnsurePenCache();
      EnsureTransformCache();
      Brush strokeBrush = Stroke ?? Brushes.Black;
      Brush fillBrush = Fill ?? Brushes.White;
      Pen pen = _cachedStrokePen;
      Brush secShadow = SecondaryShadowBrush;
      if (secShadow != null && _cachedSecondaryPen != null && _cachedSecondaryShadowTx != null) {
        dc.PushTransform(_cachedSecondaryShadowTx);
        dc.DrawGeometry(secShadow, _cachedSecondaryPen, geo);
        dc.Pop();
      }
      if (_cachedPrimaryShadowTx != null) {
        dc.PushTransform(_cachedPrimaryShadowTx);
        dc.DrawGeometry(strokeBrush, pen, geo);
        dc.Pop();
      }
      dc.DrawGeometry(null, pen, geo);
      dc.DrawGeometry(fillBrush, null, geo);
    }

    public static DataTemplate CreateButtonTemplate(double fontSize, Brush fill, Brush stroke, double strokeThickness, double shadowOffset) {
      return CreateButtonTemplate(fontSize, fill, stroke, strokeThickness, shadowOffset, true);
    }

    public static DataTemplate CreateButtonTemplate(double fontSize, Brush fill, Brush stroke, double strokeThickness, double shadowOffset, bool useHeavyWeight) {
      DataTemplate tpl = new DataTemplate();
      FrameworkElementFactory fef = new FrameworkElementFactory(typeof(ComicTextVisual));
      fef.SetBinding(ComicTextVisual.TextProperty, new System.Windows.Data.Binding());
      fef.SetValue(ComicTextVisual.FontSizeProperty, fontSize);
      fef.SetValue(ComicTextVisual.FillProperty, fill);
      fef.SetValue(ComicTextVisual.StrokeProperty, stroke);
      fef.SetValue(ComicTextVisual.StrokeThicknessProperty, strokeThickness);
      fef.SetValue(ComicTextVisual.ShadowOffsetProperty, shadowOffset);
      fef.SetValue(ComicTextVisual.UseHeavyWeightProperty, useHeavyWeight);
      fef.SetValue(FrameworkElement.HorizontalAlignmentProperty, HorizontalAlignment.Center);
      fef.SetValue(FrameworkElement.VerticalAlignmentProperty, VerticalAlignment.Center);
      tpl.VisualTree = fef;
      tpl.Seal();
      return tpl;
    }

    public static ComicTextVisual MountMirror(TextBlock source, Brush fill, Brush stroke, double strokeThickness, double shadowOffset) {
      return MountMirror(source, fill, stroke, strokeThickness, shadowOffset, true, null);
    }

    public static ComicTextVisual MountMirror(TextBlock source, Brush fill, Brush stroke, double strokeThickness, double shadowOffset, bool useHeavyWeight, Brush secondaryShadowBrush) {
      ComicTextVisual vis = new ComicTextVisual();
      vis.FontSize = source.FontSize;
      vis.Fill = fill;
      vis.Stroke = stroke;
      vis.StrokeThickness = strokeThickness;
      vis.ShadowOffset = shadowOffset;
      vis.UseHeavyWeight = useHeavyWeight;
      vis.SecondaryShadowBrush = secondaryShadowBrush;
      vis.VerticalAlignment = source.VerticalAlignment;
      vis.HorizontalAlignment = source.HorizontalAlignment;
      vis.Margin = source.Margin;
      vis.Visibility = Visibility.Collapsed;
      System.Windows.Data.Binding b = new System.Windows.Data.Binding("Text");
      b.Source = source;
      vis.SetBinding(ComicTextVisual.TextProperty, b);

      DependencyObject parent = VisualTreeHelper.GetParent(source);
      if (parent == null) parent = LogicalTreeHelper.GetParent(source);
      Panel panel = parent as Panel;
      if (panel != null) {
        int idx = panel.Children.IndexOf(source);
        panel.Children.Insert(idx >= 0 ? idx + 1 : panel.Children.Count, vis);
      } else {
        Border border = parent as Border;
        if (border != null && object.ReferenceEquals(border.Child, source)) {
          border.Child = null;
          Grid host = new Grid();
          host.Children.Add(source);
          host.Children.Add(vis);
          border.Child = host;
        }
      }
      return vis;
    }
  }

  public sealed class IslandSpringEngine {
    private readonly Window _window;
    private readonly IslandShadowVisual _shadowVisual;
    private readonly IslandShellVisual _shellVisual;
    private readonly Canvas _contentHost;
    private readonly FrameworkElement _pillView;
    private readonly FrameworkElement _expandedView;
    private readonly ScaleTransform _pillScale;
    private readonly ScaleTransform _expScale;
    private readonly TranslateTransform _expTranslate;
    private readonly FrameworkElement _pillFill;
    private readonly FrameworkElement _heroFill;
    private readonly FrameworkElement _ttlFill;
    private readonly Ellipse _statusHalo;
    private readonly ScaleTransform _haloScale;
    private readonly RectangleGeometry _clipGeo;
    private readonly BitmapCache _morphCache;
    private readonly Stopwatch _clock;

    private readonly SpringChannel _w;
    private readonly SpringChannel _h;
    private readonly SpringChannel _r;
    private readonly SpringChannel _pillFillW;
    private readonly SpringChannel _heroFillW;
    private readonly SpringChannel _ttlFillW;
    private readonly SpringChannel _winLeft;
    private readonly SpringChannel _winTop;

    private double _stageW;
    private double _pillW;
    private double _pillH;
    private double _cardW;
    private double _cardH;
    private double _baseTopMargin;
    private bool _targetExpanded;
    private bool _busyPulse;
    private bool _cachingMorph;
    private double _pulsePhase;
    private double _lastPulseSec = -1.0;
    private const double PulseMinIntervalSec = 0.05; // 15-20 Hz cap when only busy halo pulse is active
    private double _lastTimeSec;
    private TimeSpan _lastRenderTime = TimeSpan.MinValue;
    private bool _subscribed;
    private bool _disposed;

    public IslandSpringEngine(
      Window window,
      IslandShadowVisual shadowVisual,
      IslandShellVisual shellVisual,
      Canvas contentHost,
      FrameworkElement pillView,
      FrameworkElement expandedView,
      ScaleTransform pillScale,
      ScaleTransform expScale,
      TranslateTransform expTranslate,
      FrameworkElement pillFill,
      FrameworkElement heroFill,
      FrameworkElement ttlFill,
      Ellipse statusHalo,
      ScaleTransform haloScale,
      double stageW,
      double pillW,
      double pillH,
      double cardW,
      double cardH,
      double baseTopMargin
    ) {
      _window = window;
      _shadowVisual = shadowVisual;
      _shellVisual = shellVisual;
      _contentHost = contentHost;
      _pillView = pillView;
      _expandedView = expandedView;
      _pillScale = pillScale;
      _expScale = expScale;
      _expTranslate = expTranslate;
      _pillFill = pillFill;
      _heroFill = heroFill;
      _ttlFill = ttlFill;
      _statusHalo = statusHalo;
      _haloScale = haloScale;

      _stageW = stageW;
      _pillW = pillW;
      _pillH = pillH;
      _cardW = cardW;
      _cardH = cardH;
      _baseTopMargin = baseTopMargin;

      _w = new SpringChannel(pillW, 290.0, 32.5, 0.08);
      _h = new SpringChannel(pillH, 290.0, 32.5, 0.08);
      _r = new SpringChannel(18.0, 290.0, 32.5, 0.04);
      _pillFillW = new SpringChannel(4.0, 190.0, 26.0, 0.15);
      _heroFillW = new SpringChannel(8.0, 190.0, 26.0, 0.15);
      _ttlFillW = new SpringChannel(4.0, 190.0, 26.0, 0.15);
      _winLeft = new SpringChannel(0.0, 290.0, 32.0, 0.20);
      _winTop = new SpringChannel(0.0, 290.0, 32.0, 0.20);

      _morphCache = new BitmapCache(1.5);
      _morphCache.EnableClearType = true;
      _morphCache.Freeze();

      _clipGeo = new RectangleGeometry(new Rect(0, 0, pillW - 3.0, pillH - 3.0), 16.5, 16.5);
      _contentHost.Clip = _clipGeo;
      _clock = Stopwatch.StartNew();
      _lastTimeSec = _clock.Elapsed.TotalSeconds;
      ApplyShellFrame();
      ApplyContentMorph();
    }

    public bool IsLocalPointInside(double x, double y, double pad) {
      double cw = Math.Max(140.0, _w.Value);
      double ch = Math.Max(28.0, _h.Value);
      double left = (_stageW - cw) * 0.5;
      double top = _baseTopMargin;
      return x >= (left - pad) && x <= (left + cw + pad) && y >= (top - pad) && y <= (top + ch + pad);
    }

    public void SetDimensions(double pillW, double pillH, double cardW, double cardH) {
      _pillW = pillW;
      _pillH = pillH;
      _cardW = cardW;
      _cardH = cardH;
    }

    public void SnapShell(bool expanded) {
      _targetExpanded = expanded;
      double tw = expanded ? _cardW : _pillW;
      double th = expanded ? _cardH : _pillH;
      double tr = expanded ? 22.0 : 18.0;
      _w.Snap(tw);
      _h.Snap(th);
      _r.Snap(tr);
      SetMorphCaching(false);
      ApplyShellFrame();
      ApplyContentMorph();
    }

    public void SetExpanded(bool expanded) {
      _targetExpanded = expanded;
      if (expanded) {
        // Velvet near-critically damped spring (zeta ~ 0.954): silky fluid glide, zero shaking
        _w.Retarget(_cardW, 290.0, 32.5);
        _h.Retarget(_cardH, 290.0, 32.5);
        _r.Retarget(22.0, 290.0, 32.5);
      } else {
        // Crisp critically damped tuck-in (zeta ~ 0.975): fast, clean settle, zero wobble
        _w.Retarget(_pillW, 360.0, 37.0);
        _h.Retarget(_pillH, 360.0, 37.0);
        _r.Retarget(18.0, 360.0, 37.0);
      }
      SetMorphCaching(true);
      EnsureLoop();
    }

    public void SetPeek(bool peek) {
      if (_targetExpanded) return;
      if (peek) {
        // Calm horizontal-only micro-breath (no vertical jolt before expanding)
        _w.Retarget(_pillW + 8.0, 400.0, 39.0);
        _h.Retarget(_pillH, 400.0, 39.0);
        _r.Retarget(18.0, 400.0, 39.0);
      } else {
        _w.Retarget(_pillW, 400.0, 39.0);
        _h.Retarget(_pillH, 400.0, 39.0);
        _r.Retarget(18.0, 400.0, 39.0);
      }
      EnsureLoop();
    }

    public void PulseNudge(double impulseVel) {
      _w.AddImpulse(impulseVel);
      EnsureLoop();
    }

    public void SetGaugeTargets(double pillW, double heroW, double ttlW, bool snap) {
      SetGaugeTargets(pillW, heroW, ttlW, snap, true);
    }

    public void SetGaugeTargets(double pillW, double heroW, double ttlW, bool snap, bool includeExpanded) {
      if (snap) {
        _pillFillW.Snap(pillW);
        _pillFill.Width = pillW;
        if (includeExpanded) {
          _heroFillW.Snap(heroW);
          _ttlFillW.Snap(ttlW);
          _heroFill.Width = heroW;
          _ttlFill.Width = ttlW;
        }
        return;
      }
      _pillFillW.Retarget(pillW, 190.0, 26.0);
      if (includeExpanded) {
        _heroFillW.Retarget(heroW, 190.0, 26.0);
        _ttlFillW.Retarget(ttlW, 190.0, 26.0);
      }
      if (_pillFillW.Active || (includeExpanded && (_heroFillW.Active || _ttlFillW.Active))) {
        EnsureLoop();
      }
    }

    public void PauseGaugeSprings() {
      _pillFillW.Active = false;
      _pillFillW.Velocity = 0.0;
      _heroFillW.Active = false;
      _heroFillW.Velocity = 0.0;
      _ttlFillW.Active = false;
      _ttlFillW.Velocity = 0.0;
      if (!_busyPulse && !_w.Active && !_h.Active && !_r.Active && !_winLeft.Active && !_winTop.Active) {
        SetMorphCaching(false);
        UnhookLoop();
      }
    }

    public void SnapWindowTo(double left, double top, bool animate) {
      if (!animate) {
        _winLeft.Snap(left);
        _winTop.Snap(top);
        _window.Left = left;
        _window.Top = top;
        return;
      }
      _winLeft.Value = _window.Left;
      _winTop.Value = _window.Top;
      _winLeft.Retarget(left, 290.0, 32.0);
      _winTop.Retarget(top, 290.0, 32.0);
      if (_winLeft.Active || _winTop.Active) {
        EnsureLoop();
      }
    }

    public void CancelWindowSnap() {
      _winLeft.Active = false;
      _winTop.Active = false;
      _winLeft.Velocity = 0.0;
      _winTop.Velocity = 0.0;
    }

    public void SetBusyPulse(bool busy) {
      if (_busyPulse == busy) return;
      _busyPulse = busy;
      _lastPulseSec = -1.0;
      if (!busy) {
        _pulsePhase = 0.0;
        if (_statusHalo != null) {
          _statusHalo.Opacity = 0.0;
        }
        if (_haloScale != null) {
          _haloScale.ScaleX = 1.0;
          _haloScale.ScaleY = 1.0;
        }
      } else {
        EnsureLoop();
      }
    }

    public void RefreshClipNow() {
      ApplyShellFrame();
    }

    public void Dispose() {
      _disposed = true;
      SetMorphCaching(false);
      UnhookLoop();
    }

    private void SetMorphCaching(bool enable) {
      if (_cachingMorph == enable) return;
      _cachingMorph = enable;
      CacheMode mode = enable ? (CacheMode)_morphCache : null;
      _pillView.CacheMode = mode;
      _expandedView.CacheMode = mode;
    }

    private void EnsureLoop() {
      if (_disposed || _subscribed) return;
      _lastTimeSec = _clock.Elapsed.TotalSeconds;
      _lastRenderTime = TimeSpan.MinValue;
      CompositionTarget.Rendering += OnRendering;
      _subscribed = true;
    }

    private void UnhookLoop() {
      if (!_subscribed) return;
      CompositionTarget.Rendering -= OnRendering;
      _subscribed = false;
    }

    private void OnRendering(object sender, EventArgs e) {
      try {
        if (_disposed) {
          UnhookLoop();
          return;
        }
        RenderingEventArgs re = e as RenderingEventArgs;
        if (re != null) {
          if (re.RenderingTime == _lastRenderTime) return; // dedupe same-frame WPF VSync callbacks
          _lastRenderTime = re.RenderingTime;
        }
        double now = _clock.Elapsed.TotalSeconds;
        double dt = now - _lastTimeSec;
        _lastTimeSec = now;
        if (dt <= 0.0005) return;
        if (dt > 0.033) dt = 0.033;

        bool anySpringActive = _w.Active || _h.Active || _r.Active ||
          _pillFillW.Active || _heroFillW.Active || _ttlFillW.Active ||
          _winLeft.Active || _winTop.Active;

        // When ONLY _busyPulse keeps CompositionTarget.Rendering alive (no active springs),
        // throttle halo property writes to 15-20 Hz (dt >= 0.05s) instead of native 300 Hz DWM repaints.
        if (!anySpringActive && _busyPulse && _pillView.Opacity > 0.25 && _statusHalo != null && _haloScale != null) {
          if (_lastPulseSec >= 0.0 && (now - _lastPulseSec) < PulseMinIntervalSec) {
            return;
          }
        }

        bool shellMoved = false;
        if (_w.Step(dt)) shellMoved = true;
        if (_h.Step(dt)) shellMoved = true;
        if (_r.Step(dt)) shellMoved = true;
        if (shellMoved || _w.Active || _h.Active || _r.Active) {
          ApplyShellFrame();
          ApplyContentMorph();
        }
        if (!_w.Active && !_h.Active && !_r.Active) {
          SetMorphCaching(false);
        }

        bool gaugesMoved = false;
        if (_pillFillW.Step(dt)) {
          _pillFill.Width = Math.Max(0.0, _pillFillW.Value);
          gaugesMoved = true;
        }
        if (_heroFillW.Step(dt)) {
          _heroFill.Width = Math.Max(0.0, _heroFillW.Value);
          gaugesMoved = true;
        }
        if (_ttlFillW.Step(dt)) {
          _ttlFill.Width = Math.Max(0.0, _ttlFillW.Value);
          gaugesMoved = true;
        }

        bool winMoved = false;
        if (_winLeft.Step(dt)) {
          _window.Left = _winLeft.Value;
          winMoved = true;
        }
        if (_winTop.Step(dt)) {
          _window.Top = _winTop.Value;
          winMoved = true;
        }

        bool pulseActive = false;
        if (_busyPulse && _pillView.Opacity > 0.25 && _statusHalo != null && _haloScale != null) {
          double pulseDt = (_lastPulseSec < 0.0) ? dt : (now - _lastPulseSec);
          if (pulseDt < 0.0) pulseDt = dt;
          if (pulseDt > 0.15) pulseDt = 0.15;
          _lastPulseSec = now;
          _pulsePhase += pulseDt * 3.8;
          if (_pulsePhase > Math.PI * 2.0) _pulsePhase -= Math.PI * 2.0;
          double wave = 0.5 - 0.5 * Math.Cos(_pulsePhase);
          double sc = 0.90 + wave * 0.72;
          _haloScale.ScaleX = sc;
          _haloScale.ScaleY = sc;
          _statusHalo.Opacity = 0.44 * (1.0 - wave * 0.80);
          pulseActive = true;
        } else {
          _lastPulseSec = -1.0;
          if (_statusHalo != null && _statusHalo.Opacity > 0.0) {
            _statusHalo.Opacity = 0.0;
          }
        }

        bool anyActive = shellMoved || gaugesMoved || winMoved || pulseActive ||
          _w.Active || _h.Active || _r.Active ||
          _pillFillW.Active || _heroFillW.Active || _ttlFillW.Active ||
          _winLeft.Active || _winTop.Active;

        if (!anyActive) {
          SetMorphCaching(false);
          ApplyShellFrame();
          ApplyContentMorph();
          UnhookLoop();
        }
      } catch (Exception ex) {
        IslandCrashLog.LogException("Spring.OnRendering", ex);
        try { SetMorphCaching(false); } catch {}
        try { UnhookLoop(); } catch {}
      }
    }

    private void ApplyShellFrame() {
      double cw = Math.Max(140.0, _w.Value);
      double ch = Math.Max(28.0, _h.Value);
      double cr = Math.Max(8.0, Math.Min(_r.Value, ch * 0.5));
      double left = (_stageW - cw) * 0.5;
      double top = _baseTopMargin;

      _shadowVisual.UpdateBounds(left, top, cw, ch, cr);
      _shellVisual.UpdateBounds(left, top, cw, ch, cr);

      double bw = _shellVisual.BorderWidth;
      double innerW = Math.Max(1.0, cw - bw * 2.0);
      double innerH = Math.Max(1.0, ch - bw * 2.0);
      double innerR = Math.Max(0.0, cr - bw);
      _clipGeo.Rect = new Rect(left + bw, top + bw, innerW, innerH);
      _clipGeo.RadiusX = innerR;
      _clipGeo.RadiusY = innerR;
    }

    private void ApplyContentMorph() {
      double span = Math.Max(1.0, _cardH - _pillH);
      double t = (_h.Value - _pillH) / span;
      if (t < 0.0) t = 0.0;
      if (t > 1.0) t = 1.0;

      // Two-stage asymmetric opacity + gentle vertical glide (zero Visibility toggling -> zero layout freeze)
      double pillOp;
      double expOp;
      if (_targetExpanded) {
        pillOp = t >= 0.26 ? 0.0 : (1.0 - t / 0.26);
        expOp = t <= 0.20 ? 0.0 : Math.Min(1.0, (t - 0.20) / 0.68);
      } else {
        expOp = t <= 0.58 ? 0.0 : Math.Min(1.0, (t - 0.58) / 0.42);
        pillOp = t >= 0.64 ? 0.0 : Math.Min(1.0, (0.64 - t) / 0.54);
      }

      _pillView.Opacity = pillOp;
      bool pillHit = pillOp > 0.35;
      if (_pillView.IsHitTestVisible != pillHit) _pillView.IsHitTestVisible = pillHit;
      double ps = 0.98 + 0.02 * pillOp;
      _pillScale.ScaleX = ps;
      _pillScale.ScaleY = ps;

      _expandedView.Opacity = expOp;
      bool expHit = expOp > 0.35;
      if (_expandedView.IsHitTestVisible != expHit) _expandedView.IsHitTestVisible = expHit;
      double es = 0.985 + 0.015 * expOp;
      _expScale.ScaleX = es;
      _expScale.ScaleY = es;
      _expTranslate.X = 0.0;
      _expTranslate.Y = -4.0 * (1.0 - expOp);
    }
  }

  public sealed class IslandNetClient {
    private readonly string _apiBase;
    private readonly string _token;
    private readonly Dispatcher _dispatcher;
    private readonly Action<string> _onSnapshot;
    private readonly Action _onLegacyFallback;
    private readonly Action _onError;
    private readonly Action<int, string> _onPostResult;
    private readonly object _sync = new object();

    private volatile bool _stopped;
    private volatile bool _autoFollow = true;
    private volatile string _lockedConvId = "";
    private int _streamGen = 0;
    private HttpWebRequest _activeStreamReq;
    private string _lastDispatchedSnapshotJson;

    public bool ShouldDispatchSnapshot(string rawJson, bool force) {
      if (string.IsNullOrEmpty(rawJson)) return false;
      lock (_sync) {
        if (!force && string.Equals(_lastDispatchedSnapshotJson, rawJson, StringComparison.Ordinal)) {
          return false;
        }
        _lastDispatchedSnapshotJson = rawJson;
        return true;
      }
    }

    public void ResetSnapshotDedupe() {
      lock (_sync) {
        _lastDispatchedSnapshotJson = null;
      }
    }

    private int ReadStreamGen() {
      return Interlocked.CompareExchange(ref _streamGen, 0, 0);
    }

    static IslandNetClient() {
      try {
        ServicePointManager.Expect100Continue = false;
        ServicePointManager.UseNagleAlgorithm = false;
        if (ServicePointManager.DefaultConnectionLimit < 12) {
          ServicePointManager.DefaultConnectionLimit = 12;
        }
      } catch {}
    }

    public IslandNetClient(
      string apiBase,
      string token,
      Dispatcher dispatcher,
      Action<string> onSnapshot,
      Action onLegacyFallback,
      Action onError,
      Action<int, string> onPostResult
    ) {
      _apiBase = apiBase ?? "";
      _token = token ?? "";
      _dispatcher = dispatcher;
      _onSnapshot = onSnapshot;
      _onLegacyFallback = onLegacyFallback;
      _onError = onError;
      _onPostResult = onPostResult;
    }

    private static int CloseWebExceptionResponseAndGetStatus(WebException wex) {
      if (wex == null || wex.Response == null) return 0;
      try {
        HttpWebResponse httpResp = wex.Response as HttpWebResponse;
        if (httpResp != null) {
          using (httpResp) {
            return (int)httpResp.StatusCode;
          }
        }
        wex.Response.Close();
      } catch {}
      return 0;
    }

    private HttpWebRequest CreateRequest(string url, string method, int timeoutMs) {
      HttpWebRequest req = (HttpWebRequest)WebRequest.Create(url);
      req.Method = method;
      req.Proxy = null; // Skip WPAD/WinINET proxy lookup for sub-millisecond loopback I/O
      req.KeepAlive = true;
      req.Timeout = timeoutMs;
      req.ReadWriteTimeout = timeoutMs;
      if (!string.IsNullOrEmpty(_token)) {
        req.Headers["X-Agy-Dart-Token"] = _token;
      }
      return req;
    }

    private void InvokeOnUi(string tag, Action action) {
      if (_stopped || action == null || _dispatcher == null) return;
      try {
        if (_dispatcher.HasShutdownStarted || _dispatcher.HasShutdownFinished) return;
        _dispatcher.BeginInvoke(new Action(delegate {
          if (_stopped) return;
          try {
            action();
          } catch (Exception ex) {
            IslandCrashLog.LogException(tag, ex);
          }
        }));
      } catch (Exception ex) {
        IslandCrashLog.LogException(tag + ".BeginInvoke", ex);
      }
    }

    public void PostJsonTaggedAsync(int reqId, string route, string jsonBody) {
      PostJsonTaggedAsync(reqId, route, jsonBody, 2500);
    }

    public void PostJsonTaggedAsync(int reqId, string route, string jsonBody, int timeoutMs) {
      if (_stopped || string.IsNullOrEmpty(_apiBase)) {
        if (reqId > 0 && _onPostResult != null && !_stopped) {
          InvokeOnUi("Net.PostEmpty", delegate {
            if (!_stopped && _onPostResult != null) _onPostResult(reqId, null);
          });
        }
        return;
      }
      string url = _apiBase + route;
      string body = string.IsNullOrEmpty(jsonBody) ? "{}" : jsonBody;
      int effTimeout = timeoutMs >= 500 ? timeoutMs : 2500;
      ThreadPool.QueueUserWorkItem(delegate {
        try {
          string result = null;
          try {
            HttpWebRequest req = CreateRequest(url, "POST", effTimeout);
            req.ContentType = "application/json; charset=utf-8";
            byte[] bytes = Encoding.UTF8.GetBytes(body);
            req.ContentLength = bytes.Length;
            using (Stream reqStream = req.GetRequestStream()) {
              reqStream.Write(bytes, 0, bytes.Length);
            }
            using (HttpWebResponse resp = (HttpWebResponse)req.GetResponse())
            using (Stream respStream = resp.GetResponseStream())
            using (StreamReader sr = new StreamReader(respStream, Encoding.UTF8)) {
              result = sr.ReadToEnd();
            }
          } catch (WebException wex) {
            CloseWebExceptionResponseAndGetStatus(wex);
            result = null;
          } catch {
            result = null;
          }
          if (reqId > 0 && !_stopped && _onPostResult != null) {
            string capturedResult = result;
            InvokeOnUi("Net.PostResult", delegate {
              if (!_stopped && _onPostResult != null) _onPostResult(reqId, capturedResult);
            });
          }
        } catch (Exception ex) {
          IslandCrashLog.LogException("NetThread.Post", ex);
        }
      });
    }

    public void FetchSnapshotNowAsync() {
      FetchSnapshotNowAsync(false);
    }

    public void FetchSnapshotNowAsync(bool dedupe) {
      if (_stopped || string.IsNullOrEmpty(_apiBase)) return;
      string url = BuildStateUrl("/api/island-state");
      ThreadPool.QueueUserWorkItem(delegate {
        try {
          string payload = null;
          bool stateUnsupported = false;
          try {
            HttpWebRequest req = CreateRequest(url, "GET", 2500);
            using (HttpWebResponse resp = (HttpWebResponse)req.GetResponse())
            using (Stream rs = resp.GetResponseStream())
            using (StreamReader sr = new StreamReader(rs, Encoding.UTF8)) {
              payload = sr.ReadToEnd();
            }
          } catch (WebException wex) {
            int statusCode = CloseWebExceptionResponseAndGetStatus(wex);
            if (statusCode == 404 || statusCode == 405) {
              stateUnsupported = true;
            }
            payload = null;
          } catch {
            payload = null;
          }
          if (_stopped) return;
          if (!string.IsNullOrEmpty(payload)) {
            if (ShouldDispatchSnapshot(payload, !dedupe)) {
              string capturedPayload = payload;
              InvokeOnUi("Net.Snapshot", delegate {
                if (!_stopped && _onSnapshot != null) _onSnapshot(capturedPayload);
              });
            }
          } else if (stateUnsupported) {
            InvokeOnUi("Net.LegacyFallback", delegate {
              if (!_stopped && _onLegacyFallback != null) _onLegacyFallback();
            });
          } else {
            ResetSnapshotDedupe();
            InvokeOnUi("Net.FetchError", delegate {
              if (!_stopped && _onError != null) _onError();
            });
          }
        } catch (Exception ex) {
          IslandCrashLog.LogException("NetThread.Fetch", ex);
        }
      });
    }

    public void UpdateStreamTarget(bool autoFollow, string lockedConvId) {
      string nextConv = lockedConvId ?? "";
      bool changed = (_autoFollow != autoFollow) || !string.Equals(_lockedConvId, nextConv, StringComparison.Ordinal);
      _autoFollow = autoFollow;
      _lockedConvId = nextConv;
      if (changed) {
        RestartStream();
      }
    }

    public void StartStream(bool autoFollow, string lockedConvId) {
      _autoFollow = autoFollow;
      _lockedConvId = lockedConvId ?? "";
      RestartStream();
    }

    private string BuildStateUrl(string route) {
      StringBuilder sb = new StringBuilder();
      sb.Append(_apiBase);
      sb.Append(route);
      sb.Append("?autoFollow=");
      sb.Append(_autoFollow ? "1" : "0");
      if (!_autoFollow && !string.IsNullOrEmpty(_lockedConvId)) {
        sb.Append("&conversationId=");
        sb.Append(Uri.EscapeDataString(_lockedConvId));
      }
      return sb.ToString();
    }

    private void RestartStream() {
      if (_stopped || string.IsNullOrEmpty(_apiBase)) return;
      int myGen = Interlocked.Increment(ref _streamGen);
      ResetSnapshotDedupe();
      AbortActiveStream();
      Thread t = new Thread(new ThreadStart(delegate {
        try {
          StreamLoop(myGen);
        } catch (Exception ex) {
          IslandCrashLog.LogException("NetThread.Stream", ex);
        }
      }));
      t.IsBackground = true;
      t.Start();
    }

    private void AbortActiveStream() {
      HttpWebRequest req = null;
      lock (_sync) {
        req = _activeStreamReq;
        _activeStreamReq = null;
      }
      if (req != null) {
        try { req.Abort(); } catch {}
      }
    }

    private void StreamLoop(int myGen) {
      int backoffMs = 350;
      while (!_stopped && ReadStreamGen() == myGen) {
        bool streamSupported = true;
        HttpWebRequest req = null;
        try {
          string url = BuildStateUrl("/api/island-stream");
          req = CreateRequest(url, "GET", 5000);
          req.Accept = "text/event-stream";
          req.ReadWriteTimeout = 35000;
          lock (_sync) {
            if (_stopped || ReadStreamGen() != myGen) return;
            _activeStreamReq = req;
          }
          using (HttpWebResponse resp = (HttpWebResponse)req.GetResponse())
          using (Stream rs = resp.GetResponseStream())
          using (StreamReader sr = new StreamReader(rs, Encoding.UTF8)) {
            backoffMs = 350;
            StringBuilder dataBuf = new StringBuilder();
            while (!_stopped && ReadStreamGen() == myGen) {
              string line = sr.ReadLine();
              if (line == null) break;
              if (line.Length == 0) {
                if (dataBuf.Length > 0) {
                  string json = dataBuf.ToString();
                  dataBuf.Length = 0;
                  if (ShouldDispatchSnapshot(json, false)) {
                    string capturedJson = json;
                    InvokeOnUi("Net.StreamSnapshot", delegate {
                      if (!_stopped && _onSnapshot != null) _onSnapshot(capturedJson);
                    });
                  }
                }
                continue;
              }
              if (line.StartsWith("data:", StringComparison.Ordinal)) {
                string part = line.Substring(5);
                if (part.Length > 0 && part[0] == ' ') part = part.Substring(1);
                if (dataBuf.Length > 0) dataBuf.Append('\n');
                dataBuf.Append(part);
              }
            }
          }
        } catch (WebException wex) {
          ResetSnapshotDedupe();
          int statusCode = CloseWebExceptionResponseAndGetStatus(wex);
          if (statusCode == 404 || statusCode == 405) {
            streamSupported = false;
          }
          if (streamSupported && !_stopped && ReadStreamGen() == myGen) {
            InvokeOnUi("Net.StreamWebError", delegate {
              if (!_stopped && _onError != null) _onError();
            });
          }
        } catch (Exception ex) {
          ResetSnapshotDedupe();
          IslandCrashLog.LogException("Net.StreamLoop", ex);
          if (!_stopped && ReadStreamGen() == myGen) {
            InvokeOnUi("Net.StreamError", delegate {
              if (!_stopped && _onError != null) _onError();
            });
          }
        } finally {
          lock (_sync) {
            if (_activeStreamReq == req) {
              _activeStreamReq = null;
            }
          }
        }

        if (_stopped || ReadStreamGen() != myGen) return;
        if (!streamSupported) {
          // Graceful async polling loop for older server versions without /api/island-stream
          while (!_stopped && ReadStreamGen() == myGen) {
            FetchSnapshotNowAsync(true);
            Thread.Sleep(1500);
          }
          return;
        } else {
          Thread.Sleep(backoffMs);
          backoffMs = Math.Min(5000, backoffMs + 400);
        }
      }
    }

    public void Stop() {
      _stopped = true;
      Interlocked.Increment(ref _streamGen);
      AbortActiveStream();
    }
  }
}
'@

$refAssemblies = @(
  "PresentationFramework",
  "PresentationCore",
  "WindowsBase",
  "System.Xaml"
)
Add-Type -TypeDefinition $islandCsCode -ReferencedAssemblies $refAssemblies
[AgyDartIsland.IslandCrashLog]::Configure($crashLogPath)

$xamlString = @'
<Window
  xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation"
  xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml"
  Title="agy-dart Companion"
  Width="410"
  Height="256"
  WindowStyle="None"
  AllowsTransparency="True"
  Background="Transparent"
  Topmost="True"
  ShowInTaskbar="False"
  ShowActivated="False"
  ResizeMode="NoResize"
  UseLayoutRounding="False"
  SnapsToDevicePixels="False"
  TextOptions.TextFormattingMode="Ideal"
  TextOptions.TextRenderingMode="ClearType"
  FontFamily="Source Han Sans CN">

  <Window.Resources>
    <Style x:Key="FlatMicroBtn" TargetType="Button">
      <Setter Property="FontFamily" Value="Source Han Sans CN"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Border
              x:Name="Bd"
              Background="{TemplateBinding Background}"
              BorderBrush="{TemplateBinding BorderBrush}"
              BorderThickness="{TemplateBinding BorderThickness}"
              CornerRadius="10"
              Padding="{TemplateBinding Padding}">
              <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.88"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.72"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="FlatIconBtn" TargetType="Button">
      <Setter Property="Width" Value="20"/>
      <Setter Property="Height" Value="20"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Border
              x:Name="Bd"
              Background="{TemplateBinding Background}"
              BorderBrush="{TemplateBinding BorderBrush}"
              BorderThickness="{TemplateBinding BorderThickness}"
              CornerRadius="10">
              <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.85"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.68"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="ActionBtn" TargetType="Button">
      <Setter Property="FontFamily" Value="Source Han Sans CN"/>
      <Setter Property="Height" Value="28"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Border
              x:Name="Bd"
              Background="{TemplateBinding Background}"
              BorderBrush="{TemplateBinding BorderBrush}"
              BorderThickness="{TemplateBinding BorderThickness}"
              CornerRadius="12"
              Padding="8,0">
              <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.90"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.76"/>
              </Trigger>
              <Trigger Property="IsEnabled" Value="False">
                <Setter TargetName="Bd" Property="Opacity" Value="0.52"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="ComicMicroBtn" TargetType="Button">
      <Setter Property="FontFamily" Value="Source Han Sans CN"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Grid>
              <Border Background="#CC050608" CornerRadius="3" Margin="1.8,1.8,-1.8,-1.8" IsHitTestVisible="False"/>
              <Border
                x:Name="Bd"
                Background="{TemplateBinding Background}"
                BorderBrush="{TemplateBinding BorderBrush}"
                BorderThickness="{TemplateBinding BorderThickness}"
                CornerRadius="3"
                Padding="{TemplateBinding Padding}">
                <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
              </Border>
            </Grid>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.92"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.80"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="ComicIconBtn" TargetType="Button">
      <Setter Property="Width" Value="20"/>
      <Setter Property="Height" Value="20"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Grid>
              <Border Background="#CC050608" CornerRadius="3" Margin="1.8,1.8,-1.8,-1.8" IsHitTestVisible="False"/>
              <Border
                x:Name="Bd"
                Background="{TemplateBinding Background}"
                BorderBrush="{TemplateBinding BorderBrush}"
                BorderThickness="{TemplateBinding BorderThickness}"
                CornerRadius="3">
                <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
              </Border>
            </Grid>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.90"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.74"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="ComicActionBtn" TargetType="Button">
      <Setter Property="FontFamily" Value="Source Han Sans CN"/>
      <Setter Property="Height" Value="28"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Grid>
              <Border Background="#DD050608" CornerRadius="3" Margin="2.2,2.2,-2.2,-2.2" IsHitTestVisible="False"/>
              <Border
                x:Name="Bd"
                Background="{TemplateBinding Background}"
                BorderBrush="{TemplateBinding BorderBrush}"
                BorderThickness="{TemplateBinding BorderThickness}"
                CornerRadius="3"
                Padding="8,0">
                <Grid>
                  <Border Height="2" VerticalAlignment="Top" Background="#38FFFFFF" IsHitTestVisible="False"/>
                  <Border Height="2.5" VerticalAlignment="Bottom" Background="#38000000" IsHitTestVisible="False"/>
                  <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
                </Grid>
              </Border>
            </Grid>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.92"/>
              </Trigger>
              <Trigger Property="IsPressed" Value="True">
                <Setter TargetName="Bd" Property="Opacity" Value="0.80"/>
              </Trigger>
              <Trigger Property="IsEnabled" Value="False">
                <Setter TargetName="Bd" Property="Opacity" Value="0.52"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>

    <Style x:Key="TinySpinBtn" TargetType="Button">
      <Setter Property="FontFamily" Value="Source Han Sans CN"/>
      <Setter Property="Width" Value="14"/>
      <Setter Property="Height" Value="18"/>
      <Setter Property="Background" Value="Transparent"/>
      <Setter Property="BorderThickness" Value="0"/>
      <Setter Property="Cursor" Value="Hand"/>
      <Setter Property="FocusVisualStyle" Value="{x:Null}"/>
      <Setter Property="Template">
        <Setter.Value>
          <ControlTemplate TargetType="Button">
            <Border x:Name="Bd" Background="{TemplateBinding Background}" CornerRadius="7">
              <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property="IsMouseOver" Value="True">
                <Setter TargetName="Bd" Property="Background" Value="#24808080"/>
              </Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>
  </Window.Resources>

  <!-- Zero-layout sub-pixel vector backdrop stage; transparent perimeter passes mouse clicks through -->
  <Grid x:Name="IslandShell" Width="410" Height="256" Background="{x:Null}" UseLayoutRounding="False" SnapsToDevicePixels="False">
    <Canvas x:Name="ContentClipHost" Width="410" Height="256" Background="{x:Null}">
      <!-- ================= PILL (COLLAPSED DYNAMIC ISLAND, FIXED PIXEL ANCHOR) ================= -->
      <Grid x:Name="PillView" Width="248" Height="36" Canvas.Left="81" Canvas.Top="12" UseLayoutRounding="True" SnapsToDevicePixels="True" Visibility="Visible" Opacity="1" RenderTransformOrigin="0.5,0.5">
          <Grid.RenderTransform>
            <ScaleTransform x:Name="PillScale" ScaleX="1" ScaleY="1"/>
          </Grid.RenderTransform>
          <Grid.ColumnDefinitions>
            <ColumnDefinition Width="Auto"/>
            <ColumnDefinition Width="Auto"/>
            <ColumnDefinition Width="*"/>
            <ColumnDefinition Width="Auto"/>
            <ColumnDefinition Width="Auto"/>
            <ColumnDefinition Width="Auto"/>
          </Grid.ColumnDefinitions>

          <Grid Grid.Column="0" Width="13" Height="13" VerticalAlignment="Center" Margin="-2,0,4,0">
            <Ellipse x:Name="PillStatusHalo" Width="11" Height="11" HorizontalAlignment="Center" VerticalAlignment="Center" Opacity="0" IsHitTestVisible="False" RenderTransformOrigin="0.5,0.5">
              <Ellipse.RenderTransform>
                <ScaleTransform x:Name="PillStatusHaloScale" ScaleX="1" ScaleY="1"/>
              </Ellipse.RenderTransform>
            </Ellipse>
            <Ellipse x:Name="PillStatusDot" Width="7.5" Height="7.5" HorizontalAlignment="Center" VerticalAlignment="Center"/>
            <Rectangle x:Name="PillComicDiamond" Width="6.6" Height="6.6" StrokeThickness="1.5" HorizontalAlignment="Center" VerticalAlignment="Center" RenderTransformOrigin="0.5,0.5" Visibility="Collapsed">
              <Rectangle.RenderTransform>
                <RotateTransform Angle="45"/>
              </Rectangle.RenderTransform>
            </Rectangle>
          </Grid>

          <StackPanel Grid.Column="1" Orientation="Horizontal" VerticalAlignment="Center">
            <TextBlock
              x:Name="PillTokensText"
              Text="--"
              FontSize="12.5"
              FontWeight="Bold"
              Typography.NumeralAlignment="Tabular"
              VerticalAlignment="Center"/>
            <TextBlock
              x:Name="PillPctText"
              Text="0%"
              FontSize="10.5"
              FontWeight="Medium"
              Typography.NumeralAlignment="Tabular"
              Margin="4,0,0,0"
              VerticalAlignment="Center"/>
          </StackPanel>

          <!-- Mini horizontal thermometer inside collapsed pill -->
          <Grid Grid.Column="2" Height="11" Margin="8,0,8,0" VerticalAlignment="Center">
            <Border
              x:Name="PillTrack"
              Height="6"
              Margin="7,0,0,0"
              VerticalAlignment="Center"
              CornerRadius="0,3,3,0"
              BorderThickness="0,1,1,1"/>
            <Ellipse
              x:Name="PillThermBulbOuter"
              Width="10.5"
              Height="10.5"
              HorizontalAlignment="Left"
              VerticalAlignment="Center"
              StrokeThickness="1"/>
            <Border
              x:Name="PillTrackInner"
              Height="4"
              Margin="8,0,1,0"
              VerticalAlignment="Center"
              CornerRadius="0,2,2,0"
              ClipToBounds="True">
              <Border x:Name="PillFill" HorizontalAlignment="Left" Width="4" Height="4" CornerRadius="0,2,2,0"/>
            </Border>
            <Rectangle x:Name="PillThermNeck" Width="5" Height="4" HorizontalAlignment="Left" VerticalAlignment="Center" Margin="6,0,0,0"/>
            <Ellipse x:Name="PillThermBulbFill" Width="8.5" Height="8.5" HorizontalAlignment="Left" VerticalAlignment="Center" Margin="1,0,0,0"/>
            <Ellipse x:Name="PillBulbSpec" Width="2.5" Height="2.5" Fill="#AAFFFFFF" HorizontalAlignment="Left" VerticalAlignment="Top" Margin="2.5,2.2,0,0" IsHitTestVisible="False"/>
            <Grid x:Name="PillTicksGrid" Margin="8,0,1,0" Height="6" VerticalAlignment="Center" IsHitTestVisible="False">
              <Grid.ColumnDefinitions>
                <ColumnDefinition Width="*"/>
                <ColumnDefinition Width="*"/>
                <ColumnDefinition Width="*"/>
                <ColumnDefinition Width="*"/>
              </Grid.ColumnDefinitions>
              <Border x:Name="PillTick1" Grid.Column="0" Width="1" Height="2.5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
              <Border x:Name="PillTick2" Grid.Column="1" Width="1" Height="3.5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
              <Border x:Name="PillTick3" Grid.Column="2" Width="1" Height="3.5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
            </Grid>
          </Grid>

          <Border x:Name="PillDivider" Grid.Column="3" Width="1" Height="11" Margin="0,0,8,0" VerticalAlignment="Center"/>

          <StackPanel Grid.Column="4" Orientation="Horizontal" VerticalAlignment="Center">
            <TextBlock
              x:Name="PillTtlPrefix"
              Text="TTL"
              FontSize="9.5"
              FontWeight="Medium"
              Margin="0,1,4,0"
              VerticalAlignment="Center"/>
            <TextBlock
              x:Name="PillTtlText"
              Text="--:--"
              FontSize="11.5"
              FontWeight="Bold"
              Typography.NumeralAlignment="Tabular"
              VerticalAlignment="Center"/>
          </StackPanel>

          <Viewbox Grid.Column="5" Width="11" Height="11" Margin="6,0,0,0" VerticalAlignment="Center">
            <Canvas Width="24" Height="24">
              <Path x:Name="PillKeepaliveIcon" Data="M13 2L4 14h7l-1 8 9-12h-7l1-8z"/>
            </Canvas>
          </Viewbox>
        </Grid>

      <!-- ================= EXPANDED FRAMELESS ROUNDED CARD (FIXED PIXEL ANCHOR, PRE-MEASURED) ================= -->
      <Grid x:Name="ExpandedView" Width="322" Canvas.Left="44" Canvas.Top="22" UseLayoutRounding="True" SnapsToDevicePixels="True" Visibility="Visible" Opacity="0" IsHitTestVisible="False" RenderTransformOrigin="0.5,0.0">
          <Grid.RenderTransform>
            <TransformGroup>
              <ScaleTransform x:Name="ExpandedScale" ScaleX="1" ScaleY="1"/>
              <TranslateTransform x:Name="ExpandedTranslate" X="0" Y="0"/>
            </TransformGroup>
          </Grid.RenderTransform>
          <Grid.RowDefinitions>
            <RowDefinition Height="Auto"/>
            <RowDefinition Height="Auto"/>
            <RowDefinition Height="Auto"/>
            <RowDefinition Height="Auto"/>
            <RowDefinition Height="Auto"/>
          </Grid.RowDefinitions>

          <!-- Row 0: Custom frameless top micro control strip -->
          <Grid Grid.Row="0" Margin="0,0,0,8">
            <Grid.ColumnDefinitions>
              <ColumnDefinition Width="*"/>
              <ColumnDefinition Width="Auto"/>
            </Grid.ColumnDefinitions>

            <StackPanel Grid.Column="0" Orientation="Horizontal" VerticalAlignment="Center">
              <Button
                x:Name="AutoFollowBtn"
                Style="{StaticResource FlatMicroBtn}"
                Padding="5.5,2"
                BorderThickness="1.2"
                FontSize="10.5"
                FontWeight="Bold"
                Content="自动跟随"
                Margin="0,0,4,0"/>

              <Border x:Name="KeepaliveGroup" CornerRadius="10" BorderThickness="1.2" VerticalAlignment="Center">
                <StackPanel Orientation="Horizontal" VerticalAlignment="Center">
                  <Button
                    x:Name="KeepaliveToggleBtn"
                    Style="{StaticResource FlatMicroBtn}"
                    BorderThickness="0"
                    Background="Transparent"
                    Padding="6,2,4,2"
                    FontSize="10.5"
                    FontWeight="Bold"
                    Content="保活: 关"/>
                  <Border x:Name="KeepaliveSep" Width="1" Height="12" VerticalAlignment="Center"/>
                  <Button x:Name="KeepaliveMinusBtn" Style="{StaticResource TinySpinBtn}" Content="-" FontSize="11" FontWeight="Bold"/>
                  <TextBlock
                    x:Name="KeepaliveMaxText"
                    Text="×1"
                    FontSize="10.5"
                    FontWeight="Bold"
                    Typography.NumeralAlignment="Tabular"
                    VerticalAlignment="Center"
                    Margin="1,0,1,0"/>
                  <Button x:Name="KeepalivePlusBtn" Style="{StaticResource TinySpinBtn}" Content="+" FontSize="10.5" FontWeight="Bold"/>
                </StackPanel>
              </Border>
            </StackPanel>

            <StackPanel Grid.Column="1" Orientation="Horizontal" VerticalAlignment="Center">
              <Button x:Name="QuotaToggleBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2" Margin="0,0,2,0" Visibility="Collapsed">
                <Viewbox Width="10.5" Height="10.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="QuotaToggleArc" Data="M4.5 17a8.5 8.5 0 1115 0" StrokeThickness="2.2" StrokeStartLineCap="Round" StrokeEndLineCap="Round"/>
                    <Path x:Name="QuotaToggleNeedle" Data="M12 16l4-5.5" StrokeThickness="2.2" StrokeStartLineCap="Round" StrokeEndLineCap="Round"/>
                    <Ellipse x:Name="QuotaTogglePivot" Width="3.2" Height="3.2" Canvas.Left="10.4" Canvas.Top="14.4"/>
                  </Canvas>
                </Viewbox>
              </Button>

              <Button x:Name="HostOnlyBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2" Margin="0,0,2,0">
                <Viewbox Width="10.5" Height="10.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="HostOnlyFrame" Data="M3.5 5.5A2 2 0 015.5 3.5h13a2 2 0 012 2v13a2 2 0 01-2 2h-13a2 2 0 01-2-2v-13zM3.5 9h17" StrokeThickness="2.1" StrokeStartLineCap="Round" StrokeEndLineCap="Round" StrokeLineJoin="Round"/>
                    <Path x:Name="HostOnlyPill" Data="M8.5 14.5h7" StrokeThickness="2.8" StrokeStartLineCap="Round"/>
                  </Canvas>
                </Viewbox>
              </Button>

              <Button x:Name="LockExpandBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2" Margin="0,0,2,0">
                <Viewbox Width="10.5" Height="10.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="LockExpandIcon" Data="M12 17v5m-5-5h10l-1.5-4.5V6a1 1 0 00-1-1h-5a1 1 0 00-1 1v6.5L7 17z" StrokeThickness="2.2" StrokeStartLineCap="Round" StrokeEndLineCap="Round" StrokeLineJoin="Round"/>
                  </Canvas>
                </Viewbox>
              </Button>

              <Button x:Name="ThemeBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2" Margin="0,0,2,0">
                <Viewbox Width="10.5" Height="10.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="ThemeIconRing" Data="M12 3a9 9 0 100 18 9 9 0 000-18z" StrokeThickness="2.2"/>
                    <Path x:Name="ThemeIconHalf" Data="M12 3a9 9 0 010 18z"/>
                  </Canvas>
                </Viewbox>
              </Button>

              <Button x:Name="RefreshBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2" Margin="0,0,2,0">
                <Viewbox Width="10.5" Height="10.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="RefreshIcon" Data="M4 4v5h5M20 20v-5h-5M20 9A8 8 0 005.6 5.6L4 9m16 6l-1.6 3.4A8 8 0 014 15" StrokeThickness="2.2" StrokeStartLineCap="Round" StrokeEndLineCap="Round" StrokeLineJoin="Round"/>
                  </Canvas>
                </Viewbox>
              </Button>

              <Button x:Name="CloseBtn" Style="{StaticResource FlatIconBtn}" BorderThickness="1.2">
                <Viewbox Width="9.5" Height="9.5">
                  <Canvas Width="24" Height="24">
                    <Path x:Name="CloseIcon" Data="M6 6l12 12M18 6L6 18" StrokeThickness="2.5" StrokeStartLineCap="Round"/>
                  </Canvas>
                </Viewbox>
              </Button>
            </StackPanel>
          </Grid>

          <!-- Row 1: Context Spotlight Box with Horizontal Thermometer Gauge -->
          <Border x:Name="HeroBox" Grid.Row="1" CornerRadius="14" BorderThickness="1.3" Padding="10,7,10,8" Margin="0,0,0,8">
            <StackPanel>
              <Grid>
                <Grid.ColumnDefinitions>
                  <ColumnDefinition Width="*"/>
                  <ColumnDefinition Width="Auto"/>
                </Grid.ColumnDefinitions>

                <StackPanel Grid.Column="0" Orientation="Horizontal" VerticalAlignment="Center">
                  <TextBlock x:Name="HeroLabel" Text="CONTEXT" FontSize="10" FontWeight="Bold" VerticalAlignment="Center" Margin="0,1,6,0"/>
                  <TextBlock x:Name="HeroTokens" Text="0 tok" FontSize="15.5" FontWeight="Bold" Typography.NumeralAlignment="Tabular" VerticalAlignment="Center"/>
                </StackPanel>

                <StackPanel Grid.Column="1" Orientation="Horizontal" VerticalAlignment="Center">
                  <Border x:Name="PctPill" CornerRadius="7" Padding="6,1" BorderThickness="1" Margin="0,0,4,0">
                    <TextBlock x:Name="HeroPct" Text="0%" FontSize="10.5" FontWeight="Bold" Typography.NumeralAlignment="Tabular"/>
                  </Border>
                  <Border x:Name="WatermarkPill" CornerRadius="7" Padding="6,1" BorderThickness="1">
                    <TextBlock x:Name="HeroWatermark" Text="OK" FontSize="10" FontWeight="Bold"/>
                  </Border>
                </StackPanel>
              </Grid>

              <!-- Horizontal Thermometer Gauge -->
              <Grid Height="17" Margin="0,6,0,0">
                <Border
                  x:Name="HeroTrack"
                  Height="10"
                  Margin="11,0,0,0"
                  VerticalAlignment="Center"
                  CornerRadius="0,5,5,0"
                  BorderThickness="0,1.3,1.3,1.3"/>
                <Ellipse
                  x:Name="ThermBulbOuter"
                  Width="16"
                  Height="16"
                  HorizontalAlignment="Left"
                  VerticalAlignment="Center"
                  StrokeThickness="1.3"/>
                <Border
                  x:Name="HeroTrackInner"
                  Height="7.4"
                  Margin="12,0,1.3,0"
                  VerticalAlignment="Center"
                  CornerRadius="0,3.7,3.7,0"
                  ClipToBounds="True">
                  <Border x:Name="HeroFill" HorizontalAlignment="Left" Width="8" Height="7.4" CornerRadius="0,3.7,3.7,0"/>
                </Border>
                <Rectangle
                  x:Name="ThermNeckBridge"
                  Width="7"
                  Height="7.4"
                  HorizontalAlignment="Left"
                  VerticalAlignment="Center"
                  Margin="9,0,0,0"/>
                <Ellipse
                  x:Name="ThermBulbFill"
                  Width="13.2"
                  Height="13.2"
                  HorizontalAlignment="Left"
                  VerticalAlignment="Center"
                  Margin="1.4,0,0,0"/>
                <Ellipse
                  x:Name="HeroBulbSpec"
                  Width="4"
                  Height="4"
                  Fill="#B8FFFFFF"
                  HorizontalAlignment="Left"
                  VerticalAlignment="Top"
                  Margin="4,3.2,0,0"
                  IsHitTestVisible="False"/>
                <Border
                  x:Name="HeroTubeSpec"
                  Height="1.6"
                  Margin="14,5.4,5,0"
                  VerticalAlignment="Top"
                  CornerRadius="0.8"
                  Background="#48FFFFFF"
                  IsHitTestVisible="False"/>
                <Grid x:Name="HeroTicksGrid" Margin="12,0,2,0" Height="10" VerticalAlignment="Center" IsHitTestVisible="False">
                  <Grid.ColumnDefinitions>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="*"/>
                  </Grid.ColumnDefinitions>
                  <Border x:Name="Tick1" Grid.Column="0" Width="1" Height="3.2" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick2" Grid.Column="1" Width="1.2" Height="5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick3" Grid.Column="2" Width="1" Height="3.2" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick4" Grid.Column="3" Width="1.2" Height="5.5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick5" Grid.Column="4" Width="1" Height="3.2" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick6" Grid.Column="5" Width="1.4" Height="6" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                  <Border x:Name="Tick7" Grid.Column="6" Width="1.4" Height="5.5" HorizontalAlignment="Right" VerticalAlignment="Top"/>
                </Grid>
              </Grid>
              <TextBlock
                x:Name="ActiveConvSubtitle"
                Text=""
                FontSize="9.5"
                FontWeight="Medium"
                TextTrimming="CharacterEllipsis"
                Margin="0,5,0,0"
                Visibility="Collapsed"/>
            </StackPanel>
          </Border>

          <!-- Row 2: Prompt Cache TTL Row -->
          <StackPanel Grid.Row="2" Margin="2,0,2,9">
            <Grid>
              <Grid.ColumnDefinitions>
                <ColumnDefinition Width="Auto"/>
                <ColumnDefinition Width="*"/>
              </Grid.ColumnDefinitions>
              <TextBlock x:Name="TtlLabel" Grid.Column="0" Text="提示词缓存 TTL" FontSize="10.5" FontWeight="Bold" VerticalAlignment="Center"/>
              <TextBlock
                x:Name="TtlValueText"
                Grid.Column="1"
                Text="--"
                FontSize="10.5"
                FontWeight="Bold"
                Typography.NumeralAlignment="Tabular"
                HorizontalAlignment="Right"
                VerticalAlignment="Center"/>
            </Grid>
            <Border x:Name="TtlTrack" Height="5.5" CornerRadius="2.75" BorderThickness="1" Margin="0,4,0,0" ClipToBounds="True">
              <Border x:Name="TtlFill" HorizontalAlignment="Left" Width="4" Height="3.5" CornerRadius="2"/>
            </Border>
          </StackPanel>

          <!-- Row 3: Gemini Quota Row (side-by-side 5h & Weekly compact bars; hidden when unavailable) -->
          <Border
            x:Name="QuotaRow"
            Grid.Row="3"
            Margin="0,0,0,8"
            Padding="7,5,7,6"
            CornerRadius="10"
            BorderThickness="1"
            Cursor="Hand"
            Visibility="Collapsed">
            <Grid>
              <Grid.ColumnDefinitions>
                <ColumnDefinition Width="*"/>
                <ColumnDefinition Width="10"/>
                <ColumnDefinition Width="*"/>
              </Grid.ColumnDefinitions>

              <StackPanel x:Name="Quota5hCol" Grid.Column="0">
                <Grid>
                  <Grid.ColumnDefinitions>
                    <ColumnDefinition Width="Auto"/>
                    <ColumnDefinition Width="*"/>
                  </Grid.ColumnDefinitions>
                  <TextBlock x:Name="Quota5hLabel" Grid.Column="0" Text="5h" FontSize="9.5" FontWeight="Bold" VerticalAlignment="Center"/>
                  <TextBlock
                    x:Name="Quota5hValue"
                    Grid.Column="1"
                    Text="--%"
                    FontSize="9.5"
                    FontWeight="Bold"
                    Typography.NumeralAlignment="Tabular"
                    HorizontalAlignment="Right"
                    VerticalAlignment="Center"/>
                </Grid>
                <Border x:Name="Quota5hTrack" Height="4.5" CornerRadius="2.25" BorderThickness="0.8" Margin="0,3.5,0,0" ClipToBounds="True">
                  <Border x:Name="Quota5hFill" HorizontalAlignment="Left" Width="4" Height="2.9" CornerRadius="1.5"/>
                </Border>
              </StackPanel>

              <StackPanel x:Name="QuotaWkCol" Grid.Column="2">
                <Grid>
                  <Grid.ColumnDefinitions>
                    <ColumnDefinition Width="Auto"/>
                    <ColumnDefinition Width="*"/>
                  </Grid.ColumnDefinitions>
                  <TextBlock x:Name="QuotaWkLabel" Grid.Column="0" Text="周" FontSize="9.5" FontWeight="Bold" VerticalAlignment="Center"/>
                  <TextBlock
                    x:Name="QuotaWkValue"
                    Grid.Column="1"
                    Text="--%"
                    FontSize="9.5"
                    FontWeight="Bold"
                    Typography.NumeralAlignment="Tabular"
                    HorizontalAlignment="Right"
                    VerticalAlignment="Center"/>
                </Grid>
                <Border x:Name="QuotaWkTrack" Height="4.5" CornerRadius="2.25" BorderThickness="0.8" Margin="0,3.5,0,0" ClipToBounds="True">
                  <Border x:Name="QuotaWkFill" HorizontalAlignment="Left" Width="4" Height="2.9" CornerRadius="1.5"/>
                </Border>
              </StackPanel>
            </Grid>
          </Border>

          <!-- Row 4: Quick Handoff Action Buttons -->
          <Grid Grid.Row="4">
            <Grid.ColumnDefinitions>
              <ColumnDefinition Width="*"/>
              <ColumnDefinition Width="6"/>
              <ColumnDefinition Width="*"/>
              <ColumnDefinition Width="6"/>
              <ColumnDefinition Width="*"/>
            </Grid.ColumnDefinitions>
            <Button x:Name="CopyPromptBtn" Grid.Column="0" Style="{StaticResource ActionBtn}" BorderThickness="1.3" FontSize="11" FontWeight="Bold" Content="交接提示"/>
            <Button x:Name="CopyBriefBtn" Grid.Column="2" Style="{StaticResource ActionBtn}" BorderThickness="1.3" FontSize="11" FontWeight="Bold" Content="实时简报"/>
            <Button x:Name="CopyCompactBtn" Grid.Column="4" Style="{StaticResource ActionBtn}" BorderThickness="1.3" FontSize="11" FontWeight="Bold" Content="/compact"/>
          </Grid>
        </Grid>
    </Canvas>
  </Grid>
</Window>
'@

$reader = New-Object System.Xml.XmlNodeReader ([xml]$xamlString)
$window = [Windows.Markup.XamlReader]::Load($reader)
$window.Topmost = if ($initHostOnly) { $true } else { $initPin }

$el = @{}
@(
  "IslandShell", "ContentClipHost",
  "PillView", "PillScale", "PillStatusHalo", "PillStatusHaloScale", "PillStatusDot", "PillComicDiamond",
  "PillTokensText", "PillPctText", "PillTrack", "PillTrackInner", "PillFill",
  "PillThermBulbOuter", "PillThermBulbFill", "PillThermNeck", "PillBulbSpec", "PillTicksGrid", "PillTick1", "PillTick2", "PillTick3",
  "PillDivider", "PillTtlPrefix", "PillTtlText", "PillKeepaliveIcon",
  "ExpandedView", "ExpandedScale", "ExpandedTranslate",
  "AutoFollowBtn", "KeepaliveGroup", "KeepaliveToggleBtn", "KeepaliveSep", "KeepaliveMinusBtn", "KeepaliveMaxText", "KeepalivePlusBtn",
  "QuotaToggleBtn", "QuotaToggleArc", "QuotaToggleNeedle", "QuotaTogglePivot",
  "HostOnlyBtn", "HostOnlyFrame", "HostOnlyPill",
  "LockExpandBtn", "LockExpandIcon", "ThemeBtn", "ThemeIconRing", "ThemeIconHalf", "RefreshBtn", "RefreshIcon", "CloseBtn", "CloseIcon",
  "HeroBox", "HeroLabel", "HeroTokens", "PctPill", "HeroPct", "WatermarkPill", "HeroWatermark", "ActiveConvSubtitle",
  "HeroTrack", "HeroTrackInner", "HeroFill", "ThermBulbOuter", "ThermBulbFill", "ThermNeckBridge", "HeroBulbSpec", "HeroTubeSpec", "HeroTicksGrid",
  "Tick1", "Tick2", "Tick3", "Tick4", "Tick5", "Tick6", "Tick7",
  "TtlLabel", "TtlValueText", "TtlTrack", "TtlFill",
  "QuotaRow", "Quota5hCol", "Quota5hLabel", "Quota5hValue", "Quota5hTrack", "Quota5hFill",
  "QuotaWkCol", "QuotaWkLabel", "QuotaWkValue", "QuotaWkTrack", "QuotaWkFill",
  "CopyPromptBtn", "CopyBriefBtn", "CopyCompactBtn"
) | ForEach-Object { $el[$_] = $window.FindName($_) }

$shadowVisual = New-Object AgyDartIsland.IslandShadowVisual
$shellVisual = New-Object AgyDartIsland.IslandShellVisual
$el["IslandShell"].Children.Insert(0, $shadowVisual)
$el["IslandShell"].Children.Insert(1, $shellVisual)

$brushConverter = New-Object System.Windows.Media.BrushConverter
$brushMemo = @{}
function Get-CachedBrush([string]$hex) {
  if ($brushMemo.ContainsKey($hex)) { return $brushMemo[$hex] }
  $b = $brushConverter.ConvertFromString($hex)
  $b.Freeze()
  $brushMemo[$hex] = $b
  return $b
}

# Borderlands comic-ink outlined text mirrors & button templates (activated only for kairos / pandora / echo3)
$comicInkStrokeBrush = Get-CachedBrush "#050608"
$comicPrimaryFillBrush = Get-CachedBrush "#FFFDF2"
$comicBtnFillBrush = Get-CachedBrush "#F6FAFF"
$comicHeroSkewTransform = New-Object System.Windows.Media.SkewTransform(-6.0, 0.0)
$comicHeroSkewTransform.Freeze()
$comicBtnTplMemo = @{}
function Get-ComicButtonTemplates([string]$inkHex) {
  if ($comicBtnTplMemo.ContainsKey($inkHex)) { return $comicBtnTplMemo[$inkHex] }
  $inkBrush = Get-CachedBrush $inkHex
  $bundle = @{
    Primary   = [AgyDartIsland.ComicTextVisual]::CreateButtonTemplate(11.0, $comicPrimaryFillBrush, $inkBrush, 2.2, 1.1, $false)
    Secondary = [AgyDartIsland.ComicTextVisual]::CreateButtonTemplate(11.0, $comicBtnFillBrush, $inkBrush, 2.0, 1.0, $false)
    Micro     = [AgyDartIsland.ComicTextVisual]::CreateButtonTemplate(10.5, $comicBtnFillBrush, $inkBrush, 1.8, 0.9, $false)
  }
  $comicBtnTplMemo[$inkHex] = $bundle
  return $bundle
}
$comicDefaultBtnTpls = Get-ComicButtonTemplates "#050608"
$comicBtnTplPrimary = $comicDefaultBtnTpls.Primary
$comicBtnTplSecondary = $comicDefaultBtnTpls.Secondary
$comicBtnTplMicro = $comicDefaultBtnTpls.Micro
$comicMirrors = @{
  PillTokensText = [AgyDartIsland.ComicTextVisual]::MountMirror($el["PillTokensText"], $comicBtnFillBrush, $comicInkStrokeBrush, 2.2, 1.0, $true, $null)
  HeroTokens     = [AgyDartIsland.ComicTextVisual]::MountMirror($el["HeroTokens"], $comicBtnFillBrush, $comicInkStrokeBrush, 2.8, 1.4, $true, $null)
  HeroPct        = [AgyDartIsland.ComicTextVisual]::MountMirror($el["HeroPct"], $comicPrimaryFillBrush, $comicInkStrokeBrush, 2.1, 1.0, $false, $null)
  HeroWatermark  = [AgyDartIsland.ComicTextVisual]::MountMirror($el["HeroWatermark"], $comicPrimaryFillBrush, $comicInkStrokeBrush, 2.0, 0.9, $false, $null)
}

$gradMemo = @{}
function Get-CachedHGrad([string]$hex1, [string]$hex2) {
  $key = "$hex1|$hex2"
  if ($gradMemo.ContainsKey($key)) { return $gradMemo[$key] }
  $g = New-Object System.Windows.Media.LinearGradientBrush
  $g.StartPoint = New-Object System.Windows.Point(0, 0.5)
  $g.EndPoint = New-Object System.Windows.Point(1, 0.5)
  $c1 = [System.Windows.Media.ColorConverter]::ConvertFromString($hex1)
  $c2 = [System.Windows.Media.ColorConverter]::ConvertFromString($hex2)
  $g.GradientStops.Add((New-Object System.Windows.Media.GradientStop($c1, 0.0)))
  $g.GradientStops.Add((New-Object System.Windows.Media.GradientStop($c2, 1.0)))
  $g.Freeze()
  $gradMemo[$key] = $g
  return $g
}

function Get-AlphaShadowBrush([string]$hexRgb, [byte]$alpha) {
  $key = "sh:$hexRgb`:$alpha"
  if ($brushMemo.ContainsKey($key)) { return $brushMemo[$key] }
  $c = [System.Windows.Media.ColorConverter]::ConvertFromString($hexRgb)
  $sc = [System.Windows.Media.Color]::FromArgb($alpha, $c.R, $c.G, $c.B)
  $b = New-Object System.Windows.Media.SolidColorBrush($sc)
  $b.Freeze()
  $brushMemo[$key] = $b
  return $b
}

# 6 authentic agy-dart theme palettes: macaron | sakura (S19 zero-green pink-berry) | classic x light | mocha
$themes = [ordered]@{
  "macaron:light" = @{
    Palette = "macaron"; Theme = "light"
    ShellBg = "#FAF4F4F0"; ShellBorder = "#141414"; ShadowColor = "#141414"; ShadowOpacity = 0.20
    HeroBg = "#FFFFFF"; HeroBorderOk = "#141414"; HeroBorderWarn = "#C46A00"; HeroBorderCrit = "#B42318"
    TextPrimary = "#141414"; TextMuted = "#57595E"; Divider = "#C8C8C0"
    TrackBg = "#24262D"; TrackBorder = "#141414"
    TickNormal = "#66FFFFFF"; TickWarn = "#CCFFC900"; TickCrit = "#CCFF6B4A"
    FillOk1 = "#B1FF6B"; FillOk2 = "#98F5FF"
    FillWarn1 = "#FFC900"; FillWarn2 = "#FF8C1A"
    FillCrit1 = "#FF6B4A"; FillCrit2 = "#FF4D8D"
    OkColor = "#1E5600"; OkBg = "#EEFFDE"; OkBorder = "#246300"
    WarnColor = "#8A4600"; WarnBg = "#FFF1DC"; WarnBorder = "#C46A00"
    CritColor = "#B42318"; CritBg = "#FFEDE8"; CritBorder = "#B42318"
    AccentBg = "#FFC900"; AccentFg = "#141414"; AccentBorder = "#141414"
    ChipOnBg = "#B1FF6B"; ChipOnFg = "#141414"; ChipOnBorder = "#141414"
    ChipLockBg = "#FFC900"; ChipLockFg = "#141414"; ChipLockBorder = "#141414"
    KeepOnBg = "#D8FAFF"; KeepOnFg = "#055E73"; KeepOnBorder = "#141414"
    KeepOffBg = "#FFFFFF"; KeepOffFg = "#57595E"; KeepOffBorder = "#141414"
    IconBg = "#FFFFFF"; IconFg = "#141414"; IconBorder = "#141414"
    SecBtnBg = "#FFFFFF"; SecBtnFg = "#141414"; SecBtnBorder = "#141414"
    TtlOk = "#055E73"; TtlWarn = "#8A4600"; TtlCrit = "#B42318"
    TtlBarOk = "#98F5FF"; TtlBarWarn = "#FFC900"; TtlBarCrit = "#FF6B4A"
    BorderThick = 1.6
  }
  "macaron:mocha" = @{
    Palette = "macaron"; Theme = "mocha"
    ShellBg = "#F211141B"; ShellBorder = "#3A4258"; ShadowColor = "#000000"; ShadowOpacity = 0.44
    HeroBg = "#181C26"; HeroBorderOk = "#343B4E"; HeroBorderWarn = "#FFD25A"; HeroBorderCrit = "#FF6B4A"
    TextPrimary = "#F4F5F7"; TextMuted = "#9AA2B4"; Divider = "#2C3242"
    TrackBg = "#0A0C10"; TrackBorder = "#343B4E"
    TickNormal = "#55FFFFFF"; TickWarn = "#CCFFC900"; TickCrit = "#CCFF6B4A"
    FillOk1 = "#B1FF6B"; FillOk2 = "#98F5FF"
    FillWarn1 = "#FFC900"; FillWarn2 = "#FF9E2C"
    FillCrit1 = "#FF6B4A"; FillCrit2 = "#FF90E8"
    OkColor = "#B1FF6B"; OkBg = "#24B1FF6B"; OkBorder = "#66B1FF6B"
    WarnColor = "#FFD25A"; WarnBg = "#24FFD25A"; WarnBorder = "#66FFD25A"
    CritColor = "#FF6B4A"; CritBg = "#24FF6B4A"; CritBorder = "#66FF6B4A"
    AccentBg = "#FFC900"; AccentFg = "#141414"; AccentBorder = "#141414"
    ChipOnBg = "#26B1FF6B"; ChipOnFg = "#B1FF6B"; ChipOnBorder = "#B1FF6B"
    ChipLockBg = "#28FFC900"; ChipLockFg = "#FFC900"; ChipLockBorder = "#FFC900"
    KeepOnBg = "#2298F5FF"; KeepOnFg = "#98F5FF"; KeepOnBorder = "#6698F5FF"
    KeepOffBg = "#1C202B"; KeepOffFg = "#9AA2B4"; KeepOffBorder = "#343B4E"
    IconBg = "#1C202B"; IconFg = "#C6CDDC"; IconBorder = "#343B4E"
    SecBtnBg = "#1E222D"; SecBtnFg = "#F4F5F7"; SecBtnBorder = "#3B4256"
    TtlOk = "#98F5FF"; TtlWarn = "#FFD25A"; TtlCrit = "#FF6B4A"
    TtlBarOk = "#98F5FF"; TtlBarWarn = "#FFD25A"; TtlBarCrit = "#FF6B4A"
    BorderThick = 1.5
  }
  "sakura:light" = @{
    Palette = "sakura"; Theme = "light"
    ShellBg = "#FAFFF5F8"; ShellBorder = "#F4A5BA"; ShadowColor = "#8F2447"; ShadowOpacity = 0.16
    HeroBg = "#FFF9FB"; HeroBorderOk = "#FFC2D1"; HeroBorderWarn = "#D4846A"; HeroBorderCrit = "#B83254"
    TextPrimary = "#733146"; TextMuted = "#85455A"; Divider = "#FFC2D1"
    TrackBg = "#FFE5EC"; TrackBorder = "#F4A5BA"
    TickNormal = "#888F2447"; TickWarn = "#CCD4846A"; TickCrit = "#CCB83254"
    FillOk1 = "#FFB8CA"; FillOk2 = "#FF8FAB"
    FillWarn1 = "#F5B89E"; FillWarn2 = "#D4846A"
    FillCrit1 = "#E0527B"; FillCrit2 = "#B83254"
    OkColor = "#8C2B4B"; OkBg = "#FFEAF0"; OkBorder = "#F4A5BA"
    WarnColor = "#8A3E2D"; WarnBg = "#FFF0EB"; WarnBorder = "#E5A58E"
    CritColor = "#8E1B3A"; CritBg = "#FFE0E9"; CritBorder = "#B83254"
    AccentBg = "#FF8FAB"; AccentFg = "#4E182A"; AccentBorder = "#E87498"
    ChipOnBg = "#FFD6E2"; ChipOnFg = "#733146"; ChipOnBorder = "#F4A5BA"
    ChipLockBg = "#FFF0EB"; ChipLockFg = "#8A3E2D"; ChipLockBorder = "#D4846A"
    KeepOnBg = "#FFE5EC"; KeepOnFg = "#8F2447"; KeepOnBorder = "#F4A5BA"
    KeepOffBg = "#FFF9FB"; KeepOffFg = "#85455A"; KeepOffBorder = "#FFC2D1"
    IconBg = "#FFF9FB"; IconFg = "#733146"; IconBorder = "#FFC2D1"
    SecBtnBg = "#FFF9FB"; SecBtnFg = "#733146"; SecBtnBorder = "#F4A5BA"
    TtlOk = "#8C2B4B"; TtlWarn = "#8A3E2D"; TtlCrit = "#8E1B3A"
    TtlBarOk = "#FF8FAB"; TtlBarWarn = "#D4846A"; TtlBarCrit = "#B83254"
    BorderThick = 1.4
  }
  "sakura:mocha" = @{
    Palette = "sakura"; Theme = "mocha"
    ShellBg = "#F21A0E14"; ShellBorder = "#7C3F59"; ShadowColor = "#000000"; ShadowOpacity = 0.48
    HeroBg = "#25141C"; HeroBorderOk = "#5C2E42"; HeroBorderWarn = "#E89D84"; HeroBorderCrit = "#E0527B"
    TextPrimary = "#FCEAF0"; TextMuted = "#C48EA2"; Divider = "#5C2E42"
    TrackBg = "#140A0F"; TrackBorder = "#5C2E42"
    TickNormal = "#66FCEAF0"; TickWarn = "#CCF7BCA4"; TickCrit = "#CCE0527B"
    FillOk1 = "#FFC2D1"; FillOk2 = "#FF8FAB"
    FillWarn1 = "#F7BCA4"; FillWarn2 = "#E89D84"
    FillCrit1 = "#FF7F9F"; FillCrit2 = "#E0527B"
    OkColor = "#FF9BB4"; OkBg = "#29FF8FAB"; OkBorder = "#66FF8FAB"
    WarnColor = "#F7BCA4"; WarnBg = "#26F7BCA4"; WarnBorder = "#66F7BCA4"
    CritColor = "#FF7F9F"; CritBg = "#2EE0527B"; CritBorder = "#88E0527B"
    AccentBg = "#FF8FAB"; AccentFg = "#2B0D18"; AccentBorder = "#FFA6BE"
    ChipOnBg = "#29FF8FAB"; ChipOnFg = "#FF9BB4"; ChipOnBorder = "#7C3F59"
    ChipLockBg = "#26F7BCA4"; ChipLockFg = "#F7BCA4"; ChipLockBorder = "#E89D84"
    KeepOnBg = "#29FF8FAB"; KeepOnFg = "#FFA6BE"; KeepOnBorder = "#7C3F59"
    KeepOffBg = "#301A24"; KeepOffFg = "#C48EA2"; KeepOffBorder = "#5C2E42"
    IconBg = "#301A24"; IconFg = "#FCEAF0"; IconBorder = "#5C2E42"
    SecBtnBg = "#301A24"; SecBtnFg = "#FCEAF0"; SecBtnBorder = "#7C3F59"
    TtlOk = "#FFA6BE"; TtlWarn = "#F7BCA4"; TtlCrit = "#FF7F9F"
    TtlBarOk = "#FF8FAB"; TtlBarWarn = "#F7BCA4"; TtlBarCrit = "#E0527B"
    BorderThick = 1.4
  }
  "unit00:light" = @{
    Palette = "unit00"; Theme = "light"
    ShellBg = "#FAF8FCFF"; ShellBorder = "#68A5D4"; ShadowColor = "#1B5A8C"; ShadowOpacity = 0.16
    HeroBg = "#FFFFFF"; HeroBorderOk = "#87B9DF"; HeroBorderWarn = "#C96A1B"; HeroBorderCrit = "#C43B59"
    TextPrimary = "#173A54"; TextMuted = "#3C6888"; Divider = "#BAD9EE"
    TrackBg = "#DFEFFB"; TrackBorder = "#87B9DF"
    TickNormal = "#88246EA8"; TickWarn = "#CCC96A1B"; TickCrit = "#CCC43B59"
    FillOk1 = "#5CA4DF"; FillOk2 = "#246EA8"
    FillWarn1 = "#F0A45C"; FillWarn2 = "#C96A1B"
    FillCrit1 = "#E05574"; FillCrit2 = "#C43B59"
    OkColor = "#135D4F"; OkBg = "#E6F7F3"; OkBorder = "#8CD4C5"
    WarnColor = "#8C4508"; WarnBg = "#FFF4E8"; WarnBorder = "#F0B982"
    CritColor = "#99213E"; CritBg = "#FDECEF"; CritBorder = "#ECA3B4"
    AccentBg = "#246EA8"; AccentFg = "#FFFFFF"; AccentBorder = "#1B5A8C"
    ChipOnBg = "#D6EBFC"; ChipOnFg = "#173A54"; ChipOnBorder = "#68A5D4"
    ChipLockBg = "#FFF4E8"; ChipLockFg = "#8C4508"; ChipLockBorder = "#C96A1B"
    KeepOnBg = "#E3F2FD"; KeepOnFg = "#1B5A8C"; KeepOnBorder = "#68A5D4"
    KeepOffBg = "#F1F8FE"; KeepOffFg = "#3C6888"; KeepOffBorder = "#BAD9EE"
    IconBg = "#F1F8FE"; IconFg = "#173A54"; IconBorder = "#BAD9EE"
    SecBtnBg = "#FFFFFF"; SecBtnFg = "#173A54"; SecBtnBorder = "#87B9DF"
    TtlOk = "#1B5A8C"; TtlWarn = "#8C4508"; TtlCrit = "#99213E"
    TtlBarOk = "#246EA8"; TtlBarWarn = "#C96A1B"; TtlBarCrit = "#C43B59"
    BorderThick = 1.4
  }
  "unit00:mocha" = @{
    Palette = "unit00"; Theme = "mocha"
    ShellBg = "#F20A141E"; ShellBorder = "#3F76A3"; ShadowColor = "#000000"; ShadowOpacity = 0.50
    HeroBg = "#112030"; HeroBorderOk = "#264866"; HeroBorderWarn = "#F0A45C"; HeroBorderCrit = "#F06482"
    TextPrimary = "#E4F2FC"; TextMuted = "#82B0D2"; Divider = "#264866"
    TrackBg = "#071018"; TrackBorder = "#264866"
    TickNormal = "#66E4F2FC"; TickWarn = "#CCF7BE84"; TickCrit = "#CCF06482"
    FillOk1 = "#87CEF7"; FillOk2 = "#4BA3DF"
    FillWarn1 = "#F7BE84"; FillWarn2 = "#F0A45C"
    FillCrit1 = "#FF8BA4"; FillCrit2 = "#F06482"
    OkColor = "#6EE3CB"; OkBg = "#264CD4B8"; OkBorder = "#664CD4B8"
    WarnColor = "#F7BE84"; WarnBg = "#26F0A45C"; WarnBorder = "#66F0A45C"
    CritColor = "#FF8BA4"; CritBg = "#2CF06482"; CritBorder = "#88F06482"
    AccentBg = "#66BDF2"; AccentFg = "#07131D"; AccentBorder = "#87CEF7"
    ChipOnBg = "#2666BDF2"; ChipOnFg = "#8CD0F8"; ChipOnBorder = "#3F76A3"
    ChipLockBg = "#26F0A45C"; ChipLockFg = "#F7BE84"; ChipLockBorder = "#F0A45C"
    KeepOnBg = "#2666BDF2"; KeepOnFg = "#8CD0F8"; KeepOnBorder = "#3F76A3"
    KeepOffBg = "#162A3E"; KeepOffFg = "#82B0D2"; KeepOffBorder = "#264866"
    IconBg = "#162A3E"; IconFg = "#E4F2FC"; IconBorder = "#264866"
    SecBtnBg = "#162A3E"; SecBtnFg = "#E4F2FC"; SecBtnBorder = "#3F76A3"
    TtlOk = "#8CD0F8"; TtlWarn = "#F7BE84"; TtlCrit = "#FF8BA4"
    TtlBarOk = "#66BDF2"; TtlBarWarn = "#F0A45C"; TtlBarCrit = "#F06482"
    BorderThick = 1.4
  }
  "kairos:light" = @{
    Palette = "kairos"; Theme = "light"
    ShellBg = "#FFF2F5F9"; ShellBorder = "#12161E"; ShadowColor = "#12161E"; ShadowOpacity = 0.28
    HeroBg = "#FFFFFF"; HeroBorderOk = "#007DA8"; HeroBorderWarn = "#C97A00"; HeroBorderCrit = "#D42626"
    TextPrimary = "#12161E"; TextMuted = "#475569"; Divider = "#5E708C"
    TrackBg = "#23262E"; TrackBorder = "#12161E"
    TickNormal = "#88007DA8"; TickWarn = "#CCC97A00"; TickCrit = "#CCD42626"
    FillOk1 = "#0099CC"; FillOk2 = "#007DA8"
    FillWarn1 = "#F4D03F"; FillWarn2 = "#C97A00"
    FillCrit1 = "#FF4D4D"; FillCrit2 = "#D42626"
    OkColor = "#13661E"; OkBg = "#E7F8E8"; OkBorder = "#239618"
    WarnColor = "#7C4A00"; WarnBg = "#FFF6DB"; WarnBorder = "#C97A00"
    CritColor = "#9E1414"; CritBg = "#FDEAEA"; CritBorder = "#D42626"
    AccentBg = "#FFB900"; AccentFg = "#12161E"; AccentBorder = "#12161E"
    ChipOnBg = "#E0F4FA"; ChipOnFg = "#005C7D"; ChipOnBorder = "#12161E"
    ChipLockBg = "#FFF6DB"; ChipLockFg = "#7C4A00"; ChipLockBorder = "#12161E"
    KeepOnBg = "#E0F4FA"; KeepOnFg = "#005C7D"; KeepOnBorder = "#12161E"
    KeepOffBg = "#E4EAF2"; KeepOffFg = "#475569"; KeepOffBorder = "#12161E"
    IconBg = "#E4EAF2"; IconFg = "#12161E"; IconBorder = "#12161E"
    SecBtnBg = "#E4EAF2"; SecBtnFg = "#12161E"; SecBtnBorder = "#12161E"
    TtlOk = "#005C7D"; TtlWarn = "#7C4A00"; TtlCrit = "#9E1414"
    TtlBarOk = "#007DA8"; TtlBarWarn = "#C97A00"; TtlBarCrit = "#D42626"
    BorderThick = 2.5
  }
  "kairos:mocha" = @{
    Palette = "kairos"; Theme = "mocha"
    ShellBg = "#FF131720"; ShellBorder = "#FFB900"; ShadowColor = "#050609"; ShadowOpacity = 0.56
    HeroBg = "#191F2B"; HeroBorderOk = "#00D2FF"; HeroBorderWarn = "#F4D03F"; HeroBorderCrit = "#FF4D4D"
    TextPrimary = "#E8EEF5"; TextMuted = "#8D9DB5"; Divider = "#3B4C69"
    TrackBg = "#07090D"; TrackBorder = "#3B4C69"
    TickNormal = "#8800D2FF"; TickWarn = "#CCF4D03F"; TickCrit = "#CCFF4D4D"
    FillOk1 = "#4CE8FF"; FillOk2 = "#00D2FF"
    FillWarn1 = "#F7DC6F"; FillWarn2 = "#F4D03F"
    FillCrit1 = "#FF8585"; FillCrit2 = "#FF4D4D"
    OkColor = "#6BE858"; OkBg = "#263EC427"; OkBorder = "#883EC427"
    WarnColor = "#F7DC6F"; WarnBg = "#26F4D03F"; WarnBorder = "#88F4D03F"
    CritColor = "#FF8585"; CritBg = "#2CFF4D4D"; CritBorder = "#88FF4D4D"
    AccentBg = "#FFB900"; AccentFg = "#121214"; AccentBorder = "#07090D"
    ChipOnBg = "#2600D2FF"; ChipOnFg = "#7BE8FF"; ChipOnBorder = "#00D2FF"
    ChipLockBg = "#26F4D03F"; ChipLockFg = "#F7DC6F"; ChipLockBorder = "#F4D03F"
    KeepOnBg = "#2600D2FF"; KeepOnFg = "#7BE8FF"; KeepOnBorder = "#00D2FF"
    KeepOffBg = "#232C3D"; KeepOffFg = "#8D9DB5"; KeepOffBorder = "#3B4C69"
    IconBg = "#232C3D"; IconFg = "#E8EEF5"; IconBorder = "#3B4C69"
    SecBtnBg = "#232C3D"; SecBtnFg = "#E8EEF5"; SecBtnBorder = "#3B4C69"
    TtlOk = "#7BE8FF"; TtlWarn = "#F7DC6F"; TtlCrit = "#FF8585"
    TtlBarOk = "#00D2FF"; TtlBarWarn = "#F4D03F"; TtlBarCrit = "#FF4D4D"
    BorderThick = 2.5
  }
  "pandora:light" = @{
    Palette = "pandora"; Theme = "light"
    ShellBg = "#FFF5ECDA"; ShellBorder = "#141414"; ShadowColor = "#141414"; ShadowOpacity = 0.28
    HeroBg = "#FCF7EC"; HeroBorderOk = "#E7820B"; HeroBorderWarn = "#C97A00"; HeroBorderCrit = "#D42626"
    TextPrimary = "#161412"; TextMuted = "#594B3B"; Divider = "#87674A"
    TrackBg = "#23262E"; TrackBorder = "#141414"
    TickNormal = "#880E7E8A"; TickWarn = "#CCC97A00"; TickCrit = "#CCD42626"
    FillOk1 = "#14A3B2"; FillOk2 = "#0E7E8A"
    FillWarn1 = "#F4D03F"; FillWarn2 = "#C97A00"
    FillCrit1 = "#FF4D4D"; FillCrit2 = "#D42626"
    OkColor = "#166B10"; OkBg = "#E7F6E3"; OkBorder = "#239618"
    WarnColor = "#7E4700"; WarnBg = "#FFF1CC"; WarnBorder = "#C97A00"
    CritColor = "#9B1515"; CritBg = "#FCE6E2"; CritBorder = "#D42626"
    AccentBg = "#FFCC00"; AccentFg = "#141414"; AccentBorder = "#141414"
    ChipOnBg = "#DDF4F5"; ChipOnFg = "#0A5B64"; ChipOnBorder = "#141414"
    ChipLockBg = "#FFF1CC"; ChipLockFg = "#7E4700"; ChipLockBorder = "#141414"
    KeepOnBg = "#DDF4F5"; KeepOnFg = "#0A5B64"; KeepOnBorder = "#141414"
    KeepOffBg = "#E7D6B1"; KeepOffFg = "#594B3B"; KeepOffBorder = "#141414"
    IconBg = "#E7D6B1"; IconFg = "#161412"; IconBorder = "#141414"
    SecBtnBg = "#E7D6B1"; SecBtnFg = "#161412"; SecBtnBorder = "#141414"
    TtlOk = "#0A5B64"; TtlWarn = "#7E4700"; TtlCrit = "#9B1515"
    TtlBarOk = "#0E7E8A"; TtlBarWarn = "#C97A00"; TtlBarCrit = "#D42626"
    BorderThick = 2.5
  }
  "pandora:mocha" = @{
    Palette = "pandora"; Theme = "mocha"
    ShellBg = "#FF1A1F27"; ShellBorder = "#FFCC00"; ShadowColor = "#08090C"; ShadowOpacity = 0.56
    HeroBg = "#222933"; HeroBorderOk = "#FCB100"; HeroBorderWarn = "#F4D03F"; HeroBorderCrit = "#FF4D4D"
    TextPrimary = "#E1E8ED"; TextMuted = "#94A6B5"; Divider = "#3B4C66"
    TrackBg = "#0A0B0E"; TrackBorder = "#3B4C66"
    TickNormal = "#8811CCCF"; TickWarn = "#CCF4D03F"; TickCrit = "#CCFF4D4D"
    FillOk1 = "#42E8EB"; FillOk2 = "#11CCCF"
    FillWarn1 = "#F7DC6F"; FillWarn2 = "#F4D03F"
    FillCrit1 = "#FF8F8F"; FillCrit2 = "#FF4D4D"
    OkColor = "#6BE858"; OkBg = "#263EC427"; OkBorder = "#883EC427"
    WarnColor = "#F7DC6F"; WarnBg = "#26F4D03F"; WarnBorder = "#88F4D03F"
    CritColor = "#FF8F8F"; CritBg = "#2CFF4D4D"; CritBorder = "#88FF4D4D"
    AccentBg = "#FFCC00"; AccentFg = "#141414"; AccentBorder = "#0A0B0E"
    ChipOnBg = "#2611CCCF"; ChipOnFg = "#74ECF0"; ChipOnBorder = "#11CCCF"
    ChipLockBg = "#26F4D03F"; ChipLockFg = "#F7DC6F"; ChipLockBorder = "#F4D03F"
    KeepOnBg = "#2611CCCF"; KeepOnFg = "#74ECF0"; KeepOnBorder = "#11CCCF"
    KeepOffBg = "#2B3442"; KeepOffFg = "#94A6B5"; KeepOffBorder = "#3B4C66"
    IconBg = "#2B3442"; IconFg = "#E1E8ED"; IconBorder = "#3B4C66"
    SecBtnBg = "#2B3442"; SecBtnFg = "#E1E8ED"; SecBtnBorder = "#3B4C66"
    TtlOk = "#74ECF0"; TtlWarn = "#F7DC6F"; TtlCrit = "#FF8F8F"
    TtlBarOk = "#11CCCF"; TtlBarWarn = "#F4D03F"; TtlBarCrit = "#FF4D4D"
    BorderThick = 2.5
  }
  "echo3:light" = @{
    Palette = "echo3"; Theme = "light"
    ShellBg = "#FFEDF4FA"; ShellBorder = "#101929"; ShadowColor = "#101929"; ShadowOpacity = 0.28
    HeroBg = "#FFFFFF"; HeroBorderOk = "#0FB6BD"; HeroBorderWarn = "#C97A00"; HeroBorderCrit = "#D42626"
    TextPrimary = "#101929"; TextMuted = "#47607E"; Divider = "#235789"
    TrackBg = "#1B2433"; TrackBorder = "#101929"
    TickNormal = "#880FB6BD"; TickWarn = "#CCC97A00"; TickCrit = "#CCD42626"
    FillOk1 = "#1AD0D8"; FillOk2 = "#0FB6BD"
    FillWarn1 = "#F4D03F"; FillWarn2 = "#C97A00"
    FillCrit1 = "#FF4D4D"; FillCrit2 = "#D42626"
    OkColor = "#13661E"; OkBg = "#E6F7E8"; OkBorder = "#239618"
    WarnColor = "#824900"; WarnBg = "#FFF4D6"; WarnBorder = "#C97A00"
    CritColor = "#9E1414"; CritBg = "#FDEAEA"; CritBorder = "#D42626"
    AccentBg = "#0FB6BD"; AccentFg = "#07191C"; AccentBorder = "#101929"
    ChipOnBg = "#DCF7F8"; ChipOnFg = "#00737A"; ChipOnBorder = "#101929"
    ChipLockBg = "#FFF4D6"; ChipLockFg = "#824900"; ChipLockBorder = "#101929"
    KeepOnBg = "#DCF7F8"; KeepOnFg = "#00737A"; KeepOnBorder = "#101929"
    KeepOffBg = "#DCEAF5"; KeepOffFg = "#47607E"; KeepOffBorder = "#101929"
    IconBg = "#DCEAF5"; IconFg = "#101929"; IconBorder = "#101929"
    SecBtnBg = "#DCEAF5"; SecBtnFg = "#101929"; SecBtnBorder = "#101929"
    TtlOk = "#00737A"; TtlWarn = "#824900"; TtlCrit = "#9E1414"
    TtlBarOk = "#0FB6BD"; TtlBarWarn = "#C97A00"; TtlBarCrit = "#D42626"
    BorderThick = 2.5
  }
  "echo3:mocha" = @{
    Palette = "echo3"; Theme = "mocha"
    ShellBg = "#FF0E1028"; ShellBorder = "#11CCCF"; ShadowColor = "#04050F"; ShadowOpacity = 0.58
    HeroBg = "#151C36"; HeroBorderOk = "#11CCCF"; HeroBorderWarn = "#FCB100"; HeroBorderCrit = "#FF4D4D"
    TextPrimary = "#E6F2FA"; TextMuted = "#8CA9C4"; Divider = "#36716B"
    TrackBg = "#060712"; TrackBorder = "#36716B"
    TickNormal = "#8811CCCF"; TickWarn = "#CCFCB100"; TickCrit = "#CCFF4D4D"
    FillOk1 = "#42E8EB"; FillOk2 = "#11CCCF"
    FillWarn1 = "#FFD04D"; FillWarn2 = "#FCB100"
    FillCrit1 = "#FF8585"; FillCrit2 = "#FF4D4D"
    OkColor = "#6BE858"; OkBg = "#263EC427"; OkBorder = "#883EC427"
    WarnColor = "#FFD04D"; WarnBg = "#26FCB100"; WarnBorder = "#88FCB100"
    CritColor = "#FF8585"; CritBg = "#2CFF4D4D"; CritBorder = "#88FF4D4D"
    AccentBg = "#11CCCF"; AccentFg = "#07161B"; AccentBorder = "#060712"
    ChipOnBg = "#2611CCCF"; ChipOnFg = "#7CF4F6"; ChipOnBorder = "#11CCCF"
    ChipLockBg = "#26FCB100"; ChipLockFg = "#FFD04D"; ChipLockBorder = "#FCB100"
    KeepOnBg = "#2611CCCF"; KeepOnFg = "#7CF4F6"; KeepOnBorder = "#11CCCF"
    KeepOffBg = "#1E2A4D"; KeepOffFg = "#8CA9C4"; KeepOffBorder = "#36716B"
    IconBg = "#1E2A4D"; IconFg = "#E6F2FA"; IconBorder = "#3B7380"
    SecBtnBg = "#1E2A4D"; SecBtnFg = "#E6F2FA"; SecBtnBorder = "#36716B"
    TtlOk = "#7CF4F6"; TtlWarn = "#FFD04D"; TtlCrit = "#FF8585"
    TtlBarOk = "#11CCCF"; TtlBarWarn = "#FCB100"; TtlBarCrit = "#FF4D4D"
    BorderThick = 2.5
  }
  "candy:light" = @{
    Palette = "candy"; Theme = "light"
    ShellBg = "#FAF4F4F0"; ShellBorder = "#141414"; ShadowColor = "#141414"; ShadowOpacity = 0.24
    HeroBg = "#FFFFFF"; HeroBorderOk = "#141414"; HeroBorderWarn = "#B56E00"; HeroBorderCrit = "#B82318"
    TextPrimary = "#141414"; TextMuted = "#545760"; Divider = "#C8C8C0"
    TrackBg = "#1E2028"; TrackBorder = "#141414"
    TickNormal = "#66FFFFFF"; TickWarn = "#CCFFC900"; TickCrit = "#CCFF6B4A"
    FillOk1 = "#B1FF6B"; FillOk2 = "#98F5FF"
    FillWarn1 = "#FFC900"; FillWarn2 = "#FFAE33"
    FillCrit1 = "#FF6B4A"; FillCrit2 = "#FF90E8"
    OkColor = "#1C5700"; OkBg = "#B1FF6B"; OkBorder = "#141414"
    WarnColor = "#7A4700"; WarnBg = "#FFC900"; WarnBorder = "#141414"
    CritColor = "#A61E14"; CritBg = "#FFEDE8"; CritBorder = "#B82318"
    AccentBg = "#98F5FF"; AccentFg = "#141414"; AccentBorder = "#141414"
    ChipOnBg = "#B1FF6B"; ChipOnFg = "#141414"; ChipOnBorder = "#141414"
    ChipLockBg = "#FFC900"; ChipLockFg = "#141414"; ChipLockBorder = "#141414"
    KeepOnBg = "#E3FDFF"; KeepOnFg = "#03576B"; KeepOnBorder = "#141414"
    KeepOffBg = "#FFFFFF"; KeepOffFg = "#545760"; KeepOffBorder = "#141414"
    IconBg = "#FFFFFF"; IconFg = "#141414"; IconBorder = "#141414"
    SecBtnBg = "#FFFFFF"; SecBtnFg = "#141414"; SecBtnBorder = "#141414"
    TtlOk = "#03576B"; TtlWarn = "#7A4700"; TtlCrit = "#A61E14"
    TtlBarOk = "#98F5FF"; TtlBarWarn = "#FFC900"; TtlBarCrit = "#FF6B4A"
    BorderThick = 1.8
  }
  "candy:mocha" = @{
    Palette = "candy"; Theme = "mocha"
    ShellBg = "#F2111520"; ShellBorder = "#98F5FF"; ShadowColor = "#040409"; ShadowOpacity = 0.50
    HeroBg = "#191F2E"; HeroBorderOk = "#98F5FF"; HeroBorderWarn = "#FFC900"; HeroBorderCrit = "#FF6B4A"
    TextPrimary = "#F5F9FF"; TextMuted = "#9BA8C7"; Divider = "#384361"
    TrackBg = "#242D45"; TrackBorder = "#56658F"
    TickNormal = "#6698F5FF"; TickWarn = "#CCFFC900"; TickCrit = "#CCFF6B4A"
    FillOk1 = "#B1FF6B"; FillOk2 = "#98F5FF"
    FillWarn1 = "#FFC900"; FillWarn2 = "#FFAE33"
    FillCrit1 = "#FF6B4A"; FillCrit2 = "#FF90E8"
    OkColor = "#B1FF6B"; OkBg = "#28B1FF6B"; OkBorder = "#B1FF6B"
    WarnColor = "#FFD54F"; WarnBg = "#28FFC900"; WarnBorder = "#FFC900"
    CritColor = "#FF9780"; CritBg = "#2EFF6B4A"; CritBorder = "#FF6B4A"
    AccentBg = "#98F5FF"; AccentFg = "#141414"; AccentBorder = "#98F5FF"
    ChipOnBg = "#28B1FF6B"; ChipOnFg = "#B1FF6B"; ChipOnBorder = "#B1FF6B"
    ChipLockBg = "#28FFC900"; ChipLockFg = "#FFD54F"; ChipLockBorder = "#FFC900"
    KeepOnBg = "#2898F5FF"; KeepOnFg = "#98F5FF"; KeepOnBorder = "#98F5FF"
    KeepOffBg = "#232B40"; KeepOffFg = "#9BA8C7"; KeepOffBorder = "#384361"
    IconBg = "#232B40"; IconFg = "#F5F9FF"; IconBorder = "#56658F"
    SecBtnBg = "#232B40"; SecBtnFg = "#F5F9FF"; SecBtnBorder = "#56658F"
    TtlOk = "#98F5FF"; TtlWarn = "#FFD54F"; TtlCrit = "#FF9780"
    TtlBarOk = "#98F5FF"; TtlBarWarn = "#FFC900"; TtlBarCrit = "#FF6B4A"
    BorderThick = 1.6
  }
  "classic:light" = @{
    Palette = "classic"; Theme = "light"
    ShellBg = "#FAFFFFFF"; ShellBorder = "#CBD2DC"; ShadowColor = "#0F172A"; ShadowOpacity = 0.16
    HeroBg = "#F2F7FF"; HeroBorderOk = "#BFDBFE"; HeroBorderWarn = "#F59E0B"; HeroBorderCrit = "#F87171"
    TextPrimary = "#0F172A"; TextMuted = "#5B6472"; Divider = "#DDE3EC"
    TrackBg = "#E2E8F0"; TrackBorder = "#94A3B8"
    TickNormal = "#66475569"; TickWarn = "#CCCA8A04"; TickCrit = "#CCDC2626"
    FillOk1 = "#2563EB"; FillOk2 = "#0EA5E9"
    FillWarn1 = "#F59E0B"; FillWarn2 = "#EA580C"
    FillCrit1 = "#EF4444"; FillCrit2 = "#DC2626"
    OkColor = "#166534"; OkBg = "#ECFDF5"; OkBorder = "#BBF7D0"
    WarnColor = "#92400E"; WarnBg = "#FFFBEB"; WarnBorder = "#FDE68A"
    CritColor = "#991B1B"; CritBg = "#FEF2F2"; CritBorder = "#FECACA"
    AccentBg = "#2563EB"; AccentFg = "#FFFFFF"; AccentBorder = "#1D4ED8"
    ChipOnBg = "#ECFDF5"; ChipOnFg = "#166534"; ChipOnBorder = "#86EFAC"
    ChipLockBg = "#FFFBEB"; ChipLockFg = "#92400E"; ChipLockBorder = "#FCD34D"
    KeepOnBg = "#EFF6FF"; KeepOnFg = "#1E40AF"; KeepOnBorder = "#93C5FD"
    KeepOffBg = "#F8FAFC"; KeepOffFg = "#64748B"; KeepOffBorder = "#CBD5E1"
    IconBg = "#F8FAFC"; IconFg = "#334155"; IconBorder = "#CBD5E1"
    SecBtnBg = "#FFFFFF"; SecBtnFg = "#111827"; SecBtnBorder = "#CBD5E1"
    TtlOk = "#1D4ED8"; TtlWarn = "#B45309"; TtlCrit = "#B91C1C"
    TtlBarOk = "#2563EB"; TtlBarWarn = "#F59E0B"; TtlBarCrit = "#EF4444"
    BorderThick = 1.2
  }
  "classic:mocha" = @{
    Palette = "classic"; Theme = "mocha"
    ShellBg = "#F20E0E17"; ShellBorder = "#313244"; ShadowColor = "#000000"; ShadowOpacity = 0.46
    HeroBg = "#161623"; HeroBorderOk = "#313244"; HeroBorderWarn = "#F9E2AF"; HeroBorderCrit = "#F38BA8"
    TextPrimary = "#CDD6F4"; TextMuted = "#9399B2"; Divider = "#313244"
    TrackBg = "#1E1E2E"; TrackBorder = "#45475A"
    TickNormal = "#55CDD6F4"; TickWarn = "#CCF9E2AF"; TickCrit = "#CCF38BA8"
    FillOk1 = "#89B4FA"; FillOk2 = "#94E2D5"
    FillWarn1 = "#FAB387"; FillWarn2 = "#F9E2AF"
    FillCrit1 = "#F38BA8"; FillCrit2 = "#EBA0AC"
    OkColor = "#A6E3A1"; OkBg = "#1FA6E3A1"; OkBorder = "#55A6E3A1"
    WarnColor = "#F9E2AF"; WarnBg = "#1FF9E2AF"; WarnBorder = "#55F9E2AF"
    CritColor = "#F38BA8"; CritBg = "#1FF38BA8"; CritBorder = "#55F38BA8"
    AccentBg = "#CBA6F7"; AccentFg = "#11111B"; AccentBorder = "#CBA6F7"
    ChipOnBg = "#22A6E3A1"; ChipOnFg = "#A6E3A1"; ChipOnBorder = "#55A6E3A1"
    ChipLockBg = "#22F9E2AF"; ChipLockFg = "#F9E2AF"; ChipLockBorder = "#55F9E2AF"
    KeepOnBg = "#2289B4FA"; KeepOnFg = "#89B4FA"; KeepOnBorder = "#5589B4FA"
    KeepOffBg = "#181825"; KeepOffFg = "#9399B2"; KeepOffBorder = "#313244"
    IconBg = "#181825"; IconFg = "#BAC2DE"; IconBorder = "#313244"
    SecBtnBg = "#181825"; SecBtnFg = "#CDD6F4"; SecBtnBorder = "#313244"
    TtlOk = "#89B4FA"; TtlWarn = "#F9E2AF"; TtlCrit = "#F38BA8"
    TtlBarOk = "#89B4FA"; TtlBarWarn = "#F9E2AF"; TtlBarCrit = "#F38BA8"
    BorderThick = 1.2
  }
}

$themeOrder = @("macaron:light", "macaron:mocha", "sakura:light", "sakura:mocha", "unit00:light", "unit00:mocha", "kairos:light", "kairos:mocha", "pandora:light", "pandora:mocha", "echo3:light", "echo3:mocha", "candy:light", "candy:mocha", "classic:light", "classic:mocha")
$initThemeKey = "$initPalette`:$initTheme"
if (-not $themes.Contains($initThemeKey)) { $initThemeKey = "macaron:light" }

$script:UnixEpochUtc = New-Object System.DateTime(1970, 1, 1, 0, 0, 0, [System.DateTimeKind]::Utc)

$state = @{
  ThemeKey                 = $initThemeKey
  Lang                     = $initLang
  Expanded                 = $false
  Peeking                  = $false
  LockedOpen               = $false
  PillOnly                 = $false
  Topmost                  = $initPin
  AutoFollow               = $true
  ActiveConvId             = $initConvId
  ActiveConvTitle          = ""
  AppliedConvSig           = ""
  AppliedConvSubVisible    = $false
  LockedConvId             = ""
  ActivePhase              = "IDLE"
  IsBusy                   = $false
  LastPrefsSeq             = [int64]-1
  LastFocusSeq             = [int64]-1
  KeepaliveOn              = $false
  KeepaliveUsed            = 0
  KeepaliveMax             = 1
  HasUsage                 = $false
  ContextTokens            = 0
  WindowTokens             = 200000
  ContextPct               = 0
  Watermark                = "ok"
  TtlRem                   = -1
  TtlMax                   = 300
  TtlSyncedAt              = [DateTime]::UtcNow
  QuotaAvailable           = $false
  QuotaRefreshing          = $false
  QuotaStale               = $false
  QuotaFetchedAt           = [int64]0
  Quota5hPct               = -1
  Quota5hResetAtMs         = [int64]0
  Quota5hLevel             = "ok"
  QuotaWkPct               = -1
  QuotaWkResetAtMs         = [int64]0
  QuotaWkLevel             = "ok"
  ShowQuota                = $initShowQuota
  LocalShowQuotaTouched    = $false
  ShowQuotaPersistInFlight = $false
  ShowQuotaPendingValue    = $null
  AppliedShowQuota         = $null
  AppliedQuotaBtnVisible   = $null
  AppliedQuotaVisible      = $false
  HostOnly                 = $initHostOnly
  HostHidden               = $false
  IsDragging               = $false
  LocalHostOnlyTouched     = $false
  HostOnlyPersistInFlight  = $false
  HostOnlyPendingValue     = $null
  AppliedHostOnly          = $null
  AutoLaunch               = $initAutoLaunch
  LocalAutoLaunchTouched   = $false
  AutoLaunchPersistInFlight = $false
  AutoLaunchPendingValue   = $null
  AppliedAutoLaunch        = $null
  LastQuotaResetTriggerUtc = [DateTime]::MinValue
  ContextOpen              = $false
  FocusHoldUntil           = [DateTime]::MinValue
  CopyPending              = $false
  CopyOpSeq                = 0
  CopyTargetEpoch          = [int64]1
  CopyPendingBtn           = ""
  CopyPendingConvId        = ""
  CopyPendingLang          = ""
  CopyPendingEpoch         = [int64]0
  CopyCompactFallback      = ""
  Closed                   = $false
  ConsecutiveErrors        = 0
  CloseReason              = "user"
  ParentDeadStreak         = 0
  UnhandledCrashTimes      = (New-Object System.Collections.Generic.List[DateTime])
  AppliedThemeKey          = ""
  AppliedLang              = ""
  AppliedWatermark         = ""
  AppliedAutoFollow        = $null
  AppliedKeepaliveOn       = $null
  AppliedLockedOpen        = $null
  ExpandedDirty            = $true
  HasGaugeRendered         = $false
}

$window.Dispatcher.Add_UnhandledException({
  param($sender, $e)
  try {
    [AgyDartIsland.IslandCrashLog]::LogException("Dispatcher", $e.Exception)
  } catch {}
  $nowUtc = [DateTime]::UtcNow
  $cutoff = $nowUtc.AddSeconds(-10)
  try {
    while ($state.UnhandledCrashTimes.Count -gt 0 -and $state.UnhandledCrashTimes[0] -lt $cutoff) {
      $state.UnhandledCrashTimes.RemoveAt(0)
    }
    [void]$state.UnhandledCrashTimes.Add($nowUtc)
  } catch {}
  if ($state.UnhandledCrashTimes.Count -le 5) {
    $e.Handled = $true
  } else {
    $state.CloseReason = "fatal"
    $e.Handled = $true
    try {
      $window.Close()
    } catch {
      try {
        [System.Environment]::ExitCode = 1
        $host.SetShouldExit(1)
      } catch {}
    }
  }
})

if ($isDemoMode) {
  $demoNowMs = [int64][Math]::Floor(([DateTime]::UtcNow - $script:UnixEpochUtc).TotalMilliseconds)
  $state.HasUsage = $true
  $state.ContextTokens = 86400
  $state.WindowTokens = 200000
  $state.ContextPct = 43
  $state.Watermark = "ok"
  $state.ActivePhase = "LLM_INFLIGHT"
  $state.IsBusy = $true
  $state.TtlRem = 222
  $state.TtlMax = 300
  $state.KeepaliveOn = $true
  $state.KeepaliveUsed = 1
  $state.KeepaliveMax = 3
  $state.QuotaAvailable = $true
  $state.QuotaFetchedAt = $demoNowMs
  $state.Quota5hPct = 94
  $state.Quota5hResetAtMs = $demoNowMs + [int64]((3 * 3600 + 6 * 60) * 1000)
  $state.Quota5hLevel = "ok"
  $state.QuotaWkPct = 52
  $state.QuotaWkResetAtMs = $demoNowMs + [int64]((2 * 86400 + 19 * 3600) * 1000)
  $state.QuotaWkLevel = "ok"
}

$STAGE_W = 410.0
$PILL_W = 276.0
$PILL_H = 36.0
$CARD_W = 350.0
$CARD_H = 196.0

$spring = New-Object AgyDartIsland.IslandSpringEngine(
  $window,
  $shadowVisual,
  $shellVisual,
  $el["ContentClipHost"],
  $el["PillView"],
  $el["ExpandedView"],
  $el["PillScale"],
  $el["ExpandedScale"],
  $el["ExpandedTranslate"],
  $el["PillFill"],
  $el["HeroFill"],
  $el["TtlFill"],
  $el["PillStatusHalo"],
  $el["PillStatusHaloScale"],
  $STAGE_W,
  $PILL_W,
  $PILL_H,
  $CARD_W,
  $CARD_H,
  12.0
)

function Get-Text([string]$key) {
  $isZh = ($state.Lang -eq "zh")
  switch ($key) {
    "autoFollow"   { return $(if ($isZh) { "自动跟随" } else { "Auto" }) }
    "locked"       { return $(if ($isZh) { "已锁定" } else { "Locked" }) }
    "keepOn"       { return $(if ($isZh) { "保活: 开" } else { "Warm: ON" }) }
    "keepOff"      { return $(if ($isZh) { "保活: 关" } else { "Warm: OFF" }) }
    "ttlTitle"     { return $(if ($isZh) { "提示词缓存 TTL" } else { "Prompt Cache TTL" }) }
    "ttlExpired"   { return $(if ($isZh) { "已过期" } else { "Expired" }) }
    "ttlCold"      { return $(if ($isZh) { "等待会话" } else { "Waiting" }) }
    "copyPrompt"   { return $(if ($isZh) { "交接提示" } else { "Prompt" }) }
    "copyBrief"    { return $(if ($isZh) { "实时简报" } else { "Live Brief" }) }
    "copyCompact"  { return "/compact" }
    "tipCopyPrompt" { return $(if ($isZh) { "复制四节交接指令（含事实锚点、Git 现场与恢复命令，贴给当前窗口生成交接单）" } else { "Copy 4-section handoff prompt (anchors, Git snapshot & resume commands)" }) }
    "tipCopyBrief"  { return $(if ($isZh) { "复制当前会话实时事实简报 Markdown（含检查点、已改文件与缓存诊断）" } else { "Copy live session brief Markdown (checkpoint, modified files & cache diagnostics)" }) }
    "tipCopyCompact" { return $(if ($isZh) { "复制单行 /compact 焦点压缩指令（保留约束、已改文件、失败报错与待办）" } else { "Copy single-line /compact command with key session anchors" }) }
    "tipKeepMinus"  { return $(if ($isZh) { "减少当前会话最大自动保活次数（最少 1 次）" } else { "Decrease max auto-keepalive rounds for this session (min 1)" }) }
    "tipKeepPlus"   { return $(if ($isZh) { "增加当前会话最大自动保活次数（最多 20 次）" } else { "Increase max auto-keepalive rounds for this session (max 20)" }) }
    "copyBusy"      { return $(if ($isZh) { "生成中…" } else { "Working…" }) }
    "copied"        { return $(if ($isZh) { "✓ 已复制" } else { "✓ Copied" }) }
    "copiedCompat"  { return $(if ($isZh) { "✓ 已复制简版" } else { "✓ Copied Brief" }) }
    "copiedGeneric" { return $(if ($isZh) { "✓ 已复制通用" } else { "✓ Generic" }) }
    "copyFail"      { return $(if ($isZh) { "暂无会话" } else { "No Session" }) }
    "copyErr"       { return $(if ($isZh) { "请求失败" } else { "Req Failed" }) }
    "copyTimeout"   { return $(if ($isZh) { "请求超时" } else { "Timed Out" }) }
    "copyClipErr"   { return $(if ($isZh) { "剪贴板忙" } else { "Clip Busy" }) }
    "wmOk"         { return "OK" }
    "wmWarn"       { return $(if ($isZh) { "偏高" } else { "HIGH" }) }
    "wmCrit"       { return $(if ($isZh) { "危急" } else { "HOT" }) }
    "tipAuto"      { return $(if ($isZh) { "点击切换：自动跟随最新会话 / 锁定当前会话" } else { "Toggle Auto-Follow / Lock current conversation" }) }
    "tipKeep"      { return $(if ($isZh) { "开关当前会话提示词缓存自动保活" } else { "Toggle automatic cache keepalive for current session" }) }
    "tipLock"      { return $(if ($isZh) { "切换：悬停自动收起 / 锁定展开卡片" } else { "Toggle hover auto-collapse / pin expanded card" }) }
    "tipTheme"     { return $(if ($isZh) { "选择配色与明暗模式（点击展开菜单）" } else { "Choose palette & light/dark mode" }) }
    "tipRefresh"   { return $(if ($isZh) { "立即刷新上下文与缓存数据" } else { "Refresh telemetry now" }) }
    "tipClose"     { return $(if ($isZh) { "关闭灵动岛小窗" } else { "Close companion island" }) }
    "quota5h"      { return "5h" }
    "quotaWk"      { return $(if ($isZh) { "周" } else { "Wk" }) }
    "quotaFull"    { return $(if ($isZh) { "满额" } else { "Full" }) }
    "quotaSoon"    { return $(if ($isZh) { "即将重置" } else { "Soon" }) }
    "tipQuota"          { return $(if ($isZh) { "Gemini 剩余额度 — 点击立即刷新" } else { "Gemini quota — click to refresh" }) }
    "tipQuotaBusy"      { return $(if ($isZh) { "正在刷新 Gemini 额度..." } else { "Refreshing Gemini quota..." }) }
    "tipQuotaToggleOn"  { return $(if ($isZh) { "灵动岛额度条：已开启（点击隐藏）" } else { "Island quota bar: ON (click to hide)" }) }
    "tipQuotaToggleOff" { return $(if ($isZh) { "灵动岛额度条：已隐藏（点击显示）" } else { "Island quota bar: OFF (click to show)" }) }
    "menuShowQuota"     { return $(if ($isZh) { "显示额度条 (Gemini 5h / 周)" } else { "Show Quota Bar (Gemini 5h / Wk)" }) }
    "tipHostOnlyOn"     { return $(if ($isZh) { "仅在 Antigravity 内显示：已开启（切去其他程序自动隐藏，点击改为全局悬浮）" } else { "Antigravity-only: ON (hides in other apps; click for global float)" }) }
    "tipHostOnlyOff"    { return $(if ($isZh) { "全局悬浮显示（切去其他程序仍置顶，点击改为仅在 Antigravity 内显示）" } else { "Global float: ON (stays over other apps; click for Antigravity-only)" }) }
    "menuHostOnly"      { return $(if ($isZh) { "仅在 Antigravity 内显示（切程序自动隐藏）" } else { "Only Show in Antigravity (Auto-Hide)" }) }
    "menuAutoLaunch"    { return $(if ($isZh) { "随 Antigravity 启动自动打开悬浮小窗" } else { "Auto-Open on Antigravity Startup" }) }
    "followPrefix"      { return $(if ($isZh) { "跟随：" } else { "Following: " }) }
    "lockedPrefix"      { return $(if ($isZh) { "锁定：" } else { "Locked: " }) }
    default             { return $key }
  }
}

function Format-CompactTokens([int]$tok) {
  if ($tok -le 0) { return "0" }
  if ($tok -ge 100000) { return ("{0}k" -f [Math]::Round($tok / 1000.0)) }
  if ($tok -ge 1000) { return ("{0:0.0}k" -f ($tok / 1000.0)) }
  return "$tok"
}

function Format-Ttl([int]$sec) {
  if ($sec -le 0) { return "00:00" }
  $m = [int][Math]::Floor($sec / 60)
  $s = $sec % 60
  return ("{0:00}:{1:00}" -f $m, $s)
}

function Format-QuotaCountdown([int64]$resetAtMs, [int]$pct, [int64]$nowMs) {
  if ($resetAtMs -le 0) {
    if ($pct -ge 100) { return (Get-Text "quotaFull") }
    return ""
  }
  $diffSec = [int64][Math]::Floor(($resetAtMs - $nowMs) / 1000.0)
  if ($diffSec -le 0) { return (Get-Text "quotaSoon") }
  if ($diffSec -ge 86400) {
    $d = [int][Math]::Floor($diffSec / 86400.0)
    $h = [int][Math]::Floor(($diffSec % 86400) / 3600.0)
    return ("{0}d{1:00}h" -f $d, $h)
  }
  if ($diffSec -ge 3600) {
    $h = [int][Math]::Floor($diffSec / 3600.0)
    $m = [int][Math]::Floor(($diffSec % 3600) / 60.0)
    return ("{0}h{1:00}m" -f $h, $m)
  }
  if ($diffSec -ge 60) {
    $m = [int][Math]::Ceiling($diffSec / 60.0)
    return ("{0}m" -f $m)
  }
  return "<1m"
}

function Request-QuotaRefreshAsync([string]$reason = "manual") {
  if ($isDemoMode -or -not $apiBase -or $state.QuotaRefreshing) { return }
  $reqReason = if ($reason -eq "reset_crossed") { "reset_crossed" } else { "manual" }
  $state.QuotaRefreshing = $true
  Update-QuotaVisuals $false
  Invoke-ApiPostAsync "/api/quota" @{ refresh = $true; reason = $reqReason } {
    param($res, $cbCtx)
    $state.QuotaRefreshing = $false
    if ($res -and $res.ok -and $res.PSObject.Properties["quota"] -and $res.quota) {
      Apply-QuotaObject $res.quota
    }
    Update-QuotaVisuals $false
  } $null 18000
}

function Apply-QuotaObject($q) {
  if ($q -and $q.PSObject.Properties["available"] -and [bool]$q.available -and $q.PSObject.Properties["gemini"] -and $q.gemini) {
    $state.QuotaAvailable = $true
    $state.QuotaRefreshing = [bool]($q.PSObject.Properties["refreshing"] -and $q.refreshing)
    $state.QuotaStale = [bool]($q.PSObject.Properties["stale"] -and $q.stale)
    $state.QuotaFetchedAt = if ($q.PSObject.Properties["fetchedAt"] -and $null -ne $q.fetchedAt) { [int64]$q.fetchedAt } else { [int64]0 }

    $b5h = if ($q.gemini.PSObject.Properties["fiveHour"]) { $q.gemini.fiveHour } else { $null }
    if ($b5h -and -not ($b5h.PSObject.Properties["disabled"] -and [bool]$b5h.disabled) -and $null -ne $b5h.remainingPct) {
      $state.Quota5hPct = [Math]::Max(0, [Math]::Min(100, [int][Math]::Round([double]$b5h.remainingPct)))
      $state.Quota5hResetAtMs = if ($b5h.PSObject.Properties["resetAtMs"] -and $null -ne $b5h.resetAtMs) { [int64]$b5h.resetAtMs } else { [int64]0 }
      $lvl5 = if ($b5h.PSObject.Properties["level"] -and $b5h.level) { ([string]$b5h.level).ToLowerInvariant() } else { "ok" }
      $state.Quota5hLevel = if ($lvl5 -eq "critical" -or $lvl5 -eq "warn") { $lvl5 } else { "ok" }
    } else {
      $state.Quota5hPct = -1
      $state.Quota5hResetAtMs = [int64]0
      $state.Quota5hLevel = "ok"
    }

    $bWk = if ($q.gemini.PSObject.Properties["weekly"]) { $q.gemini.weekly } else { $null }
    if ($bWk -and -not ($bWk.PSObject.Properties["disabled"] -and [bool]$bWk.disabled) -and $null -ne $bWk.remainingPct) {
      $state.QuotaWkPct = [Math]::Max(0, [Math]::Min(100, [int][Math]::Round([double]$bWk.remainingPct)))
      $state.QuotaWkResetAtMs = if ($bWk.PSObject.Properties["resetAtMs"] -and $null -ne $bWk.resetAtMs) { [int64]$bWk.resetAtMs } else { [int64]0 }
      $lvlW = if ($bWk.PSObject.Properties["level"] -and $bWk.level) { ([string]$bWk.level).ToLowerInvariant() } else { "ok" }
      $state.QuotaWkLevel = if ($lvlW -eq "critical" -or $lvlW -eq "warn") { $lvlW } else { "ok" }
    } else {
      $state.QuotaWkPct = -1
      $state.QuotaWkResetAtMs = [int64]0
      $state.QuotaWkLevel = "ok"
    }
  } else {
    $state.QuotaAvailable = $false
    $state.QuotaRefreshing = [bool]($q -and $q.PSObject.Properties["refreshing"] -and $q.refreshing)
    $state.QuotaStale = $false
    $state.QuotaFetchedAt = [int64]0
    $state.Quota5hPct = -1
    $state.Quota5hResetAtMs = [int64]0
    $state.Quota5hLevel = "ok"
    $state.QuotaWkPct = -1
    $state.QuotaWkResetAtMs = [int64]0
    $state.QuotaWkLevel = "ok"
  }
}

function Update-QuotaToggleBtn([bool]$force = $false) {
  $t = $themes[$state.ThemeKey]
  $btnVis = [bool]$state.QuotaAvailable
  if ($force -or ($state.AppliedQuotaBtnVisible -ne $btnVis)) {
    $el["QuotaToggleBtn"].Visibility = if ($btnVis) { [System.Windows.Visibility]::Visible } else { [System.Windows.Visibility]::Collapsed }
    $state.AppliedQuotaBtnVisible = $btnVis
  }
  if ($force -or ($state.AppliedShowQuota -ne $state.ShowQuota)) {
    if ($state.ShowQuota) {
      $el["QuotaToggleBtn"].Background = Get-CachedBrush $t.AccentBg
      $el["QuotaToggleBtn"].BorderBrush = Get-CachedBrush $t.AccentBorder
      $fg = Get-CachedBrush $t.AccentFg
      $el["QuotaToggleArc"].Stroke = $fg
      $el["QuotaToggleNeedle"].Stroke = $fg
      $el["QuotaTogglePivot"].Fill = $fg
      $el["QuotaToggleBtn"].ToolTip = Get-Text "tipQuotaToggleOn"
    } else {
      $el["QuotaToggleBtn"].Background = Get-CachedBrush $t.IconBg
      $el["QuotaToggleBtn"].BorderBrush = Get-CachedBrush $t.IconBorder
      $fg = Get-CachedBrush $t.IconFg
      $el["QuotaToggleArc"].Stroke = $fg
      $el["QuotaToggleNeedle"].Stroke = $fg
      $el["QuotaTogglePivot"].Fill = $fg
      $el["QuotaToggleBtn"].ToolTip = Get-Text "tipQuotaToggleOff"
    }
    if ($script:miShowQuota) {
      $script:miShowQuota.IsChecked = [bool]$state.ShowQuota
    }
    $state.AppliedShowQuota = $state.ShowQuota
  }
}

function Flush-ShowQuotaPersist {
  if ($isDemoMode -or $state.ShowQuotaPersistInFlight -or ($null -eq $state.ShowQuotaPendingValue)) { return }
  $target = [bool]$state.ShowQuotaPendingValue
  $state.ShowQuotaPendingValue = $null
  $state.ShowQuotaPersistInFlight = $true
  Invoke-ApiPostAsync "/api/popout" @{ action = "setShowQuota"; enabled = $target } {
    param($snap, $cbCtx)
    $state.ShowQuotaPersistInFlight = $false
    if ($null -ne $state.ShowQuotaPendingValue) {
      Flush-ShowQuotaPersist
    }
  }
}

function Set-IslandShowQuota([bool]$enabled, [bool]$persist = $true) {
  $changed = ($state.ShowQuota -ne $enabled)
  $state.ShowQuota = $enabled
  if ($persist) {
    $state.LocalShowQuotaTouched = $true
  }
  Update-QuotaToggleBtn $true
  Update-QuotaVisuals $true
  if ($persist -and -not $isDemoMode) {
    $state.ShowQuotaPendingValue = $enabled
    Flush-ShowQuotaPersist
  }
  if ($changed) {
    $spring.PulseNudge(70.0)
  }
}

$hostHideTimer = New-Object System.Windows.Threading.DispatcherTimer
$hostHideTimer.Interval = [TimeSpan]::FromMilliseconds(90)
$hostHideTimer.Add_Tick({
  try {
    $hostHideTimer.Stop()
    Hide-IslandForBackground
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.HostHideTimer", [string]$_)
  }
})

function Test-ParentProcessLiveness {
  if (-not $isDemoMode -and $parentPid -gt 1) {
    if (-not [AgyDartIsland.IslandWin32]::IsProcessAlive($parentPid)) {
      $state.ParentDeadStreak++
      if ($state.ParentDeadStreak -ge 2) {
        $state.CloseReason = "parent_gone"
        $window.Close()
        return $false
      }
    } else {
      $state.ParentDeadStreak = 0
    }
  }
  return $true
}

function Sync-UiTickTimerState {
  if ($state.HostHidden) {
    if ($uiTickTimer -and $uiTickTimer.IsEnabled) { $uiTickTimer.Stop() }
    if ($hiddenLivenessTimer -and (-not $hiddenLivenessTimer.IsEnabled)) { $hiddenLivenessTimer.Start() }
  } else {
    if ($hiddenLivenessTimer -and $hiddenLivenessTimer.IsEnabled) { $hiddenLivenessTimer.Stop() }
    if ($uiTickTimer -and (-not $uiTickTimer.IsEnabled)) { $uiTickTimer.Start() }
  }
}

function Hide-IslandForBackground {
  if ($isDemoMode -or (-not $state.HostOnly) -or $state.ContextOpen -or $state.IsDragging) { return }
  if ([AgyDartIsland.IslandWin32]::IsHostForegroundActive($window)) { return }
  if ($expandTimer) { $expandTimer.Stop() }
  if ($collapseTimer) { $collapseTimer.Stop() }
  if ($state.Peeking) {
    $state.Peeking = $false
    $spring.SetPeek($false)
  }
  if ($state.Expanded -and (-not $state.LockedOpen)) {
    Set-IslandExpanded $false
    $spring.SnapShell($false)
  }
  $spring.SetBusyPulse($false)
  $spring.PauseGaugeSprings()
  $state.HostHidden = $true
  Sync-UiTickTimerState
  [void][AgyDartIsland.IslandWin32]::SetOverlayVisible($window, $false, $false)
}

function Sync-HostVisibility([bool]$immediate = $false) {
  if ($isDemoMode) {
    $hostHideTimer.Stop()
    $state.HostHidden = $false
    Sync-UiTickTimerState
    return
  }
  if (-not $state.HostOnly) {
    $hostHideTimer.Stop()
    $wantTop = [bool]$state.Topmost
    if ($state.HostHidden) {
      $state.HostHidden = $false
      [void][AgyDartIsland.IslandWin32]::SetOverlayVisible($window, $true, $wantTop)
      $window.Topmost = $wantTop
      Sync-UiTickTimerState
      if ($state.ExpandedDirty) { Apply-VisualState $true } else { Update-TtlVisuals $true }
      $spring.SetBusyPulse([bool]$state.IsBusy)
    } else {
      if ($window.Topmost -ne $wantTop) { $window.Topmost = $wantTop }
    }
    return
  }
  $hostActive = $state.ContextOpen -or $state.IsDragging -or [AgyDartIsland.IslandWin32]::IsHostForegroundActive($window)
  if ($hostActive) {
    $hostHideTimer.Stop()
    if ($state.HostHidden) {
      $state.HostHidden = $false
      [void][AgyDartIsland.IslandWin32]::SetOverlayVisible($window, $true, $true)
      $window.Topmost = $true
      Sync-UiTickTimerState
      if ($state.ExpandedDirty) { Apply-VisualState $true } else { Update-TtlVisuals $true }
      $spring.SetBusyPulse([bool]$state.IsBusy)
    } else {
      if (-not $window.Topmost) { $window.Topmost = $true }
    }
  } else {
    if ($state.HostHidden) { return }
    if ($immediate) {
      $hostHideTimer.Stop()
      Hide-IslandForBackground
    } elseif (-not $hostHideTimer.IsEnabled) {
      $hostHideTimer.Start()
    }
  }
}

function Update-HostOnlyBtn([bool]$force = $false) {
  $t = $themes[$state.ThemeKey]
  if ($force -or ($state.AppliedHostOnly -ne $state.HostOnly)) {
    if ($state.HostOnly) {
      $el["HostOnlyBtn"].Background = Get-CachedBrush $t.AccentBg
      $el["HostOnlyBtn"].BorderBrush = Get-CachedBrush $t.AccentBorder
      $fg = Get-CachedBrush $t.AccentFg
      $el["HostOnlyFrame"].Stroke = $fg
      $el["HostOnlyPill"].Stroke = $fg
      $el["HostOnlyBtn"].ToolTip = Get-Text "tipHostOnlyOn"
    } else {
      $el["HostOnlyBtn"].Background = Get-CachedBrush $t.IconBg
      $el["HostOnlyBtn"].BorderBrush = Get-CachedBrush $t.IconBorder
      $fg = Get-CachedBrush $t.IconFg
      $el["HostOnlyFrame"].Stroke = $fg
      $el["HostOnlyPill"].Stroke = $fg
      $el["HostOnlyBtn"].ToolTip = Get-Text "tipHostOnlyOff"
    }
    if ($script:miHostOnly) {
      $script:miHostOnly.IsChecked = [bool]$state.HostOnly
    }
    $state.AppliedHostOnly = $state.HostOnly
  }
}

function Flush-HostOnlyPersist {
  if ($isDemoMode -or $state.HostOnlyPersistInFlight -or ($null -eq $state.HostOnlyPendingValue)) { return }
  $target = [bool]$state.HostOnlyPendingValue
  $state.HostOnlyPendingValue = $null
  $state.HostOnlyPersistInFlight = $true
  Invoke-ApiPostAsync "/api/popout" @{ action = "setHostOnly"; enabled = $target } {
    param($snap, $cbCtx)
    $state.HostOnlyPersistInFlight = $false
    if ($null -ne $state.HostOnlyPendingValue) {
      Flush-HostOnlyPersist
    }
  }
}

function Set-IslandHostOnly([bool]$enabled, [bool]$persist = $true) {
  $changed = ($state.HostOnly -ne $enabled)
  $state.HostOnly = $enabled
  if ($persist) {
    $state.LocalHostOnlyTouched = $true
  }
  Update-HostOnlyBtn $true
  Sync-HostVisibility $true
  if ($persist -and -not $isDemoMode) {
    $state.HostOnlyPendingValue = $enabled
    Flush-HostOnlyPersist
  }
  if ($changed -and (-not $state.HostHidden)) {
    $spring.PulseNudge(70.0)
  }
}

function Update-AutoLaunchMenu([bool]$force = $false) {
  if ($force -or ($state.AppliedAutoLaunch -ne $state.AutoLaunch)) {
    if ($script:miAutoLaunch) {
      $script:miAutoLaunch.IsChecked = [bool]$state.AutoLaunch
    }
    $state.AppliedAutoLaunch = $state.AutoLaunch
  }
}

function Flush-AutoLaunchPersist {
  if ($isDemoMode -or $state.AutoLaunchPersistInFlight -or ($null -eq $state.AutoLaunchPendingValue)) { return }
  $target = [bool]$state.AutoLaunchPendingValue
  $state.AutoLaunchPendingValue = $null
  $state.AutoLaunchPersistInFlight = $true
  Invoke-ApiPostAsync "/api/popout" @{ action = "setAutoLaunch"; enabled = $target } {
    param($snap, $cbCtx)
    $state.AutoLaunchPersistInFlight = $false
    if ($null -ne $state.AutoLaunchPendingValue) {
      Flush-AutoLaunchPersist
    } elseif ($snap -and $snap.ok -and $snap.PSObject.Properties["autoLaunch"] -and ($null -ne $snap.autoLaunch)) {
      $srvAl = [bool]$snap.autoLaunch
      if ($state.AutoLaunch -ne $srvAl) {
        $state.AutoLaunch = $srvAl
        Update-AutoLaunchMenu $true
      }
    }
  }
}

function Set-IslandAutoLaunch([bool]$enabled, [bool]$persist = $true) {
  $changed = ($state.AutoLaunch -ne $enabled)
  $state.AutoLaunch = $enabled
  if ($persist) {
    $state.LocalAutoLaunchTouched = $true
  }
  Update-AutoLaunchMenu $true
  if ($persist -and -not $isDemoMode) {
    $state.AutoLaunchPendingValue = $enabled
    Flush-AutoLaunchPersist
  }
  if ($changed -and (-not $state.HostHidden)) {
    $spring.PulseNudge(60.0)
  }
}

function Update-ActiveConvVisuals([bool]$force = $false) {
  $cid = Resolve-TargetConvId
  $title = if ($state.ActiveConvTitle) { (([string]$state.ActiveConvTitle) -replace '[\r\n]+', ' ').Trim() } else { "" }
  $sig = "$($state.Lang)|$($state.AutoFollow)|$cid|$title"
  if (-not $force -and $state.AppliedConvSig -eq $sig) { return }
  $state.AppliedConvSig = $sig

  $prefix = if ($state.AutoFollow) { Get-Text "followPrefix" } else { Get-Text "lockedPrefix" }
  $shortId = if ($cid -and $cid.Length -gt 8) { $cid.Substring(0, 8) } else { $cid }
  $tipLabel = if ($title) { $title } elseif ($shortId) { $shortId } else { "" }
  $baseTip = Get-Text "tipAuto"
  $el["AutoFollowBtn"].ToolTip = if ($tipLabel) { "$prefix$tipLabel`n$baseTip" } else { $baseTip }
  $el["PillView"].ToolTip = if ($tipLabel) { "$prefix$tipLabel" } else { $null }

  $showSub = [bool](-not [string]::IsNullOrWhiteSpace($title))
  if ($showSub) {
    $el["ActiveConvSubtitle"].Text = "$prefix$title"
    $el["ActiveConvSubtitle"].ToolTip = "$prefix$title"
  } else {
    $el["ActiveConvSubtitle"].Text = ""
    $el["ActiveConvSubtitle"].ToolTip = $null
  }
  $visChanged = ($showSub -ne $state.AppliedConvSubVisible)
  if ($visChanged -or $force) {
    $el["ActiveConvSubtitle"].Visibility = if ($showSub) { [System.Windows.Visibility]::Visible } else { [System.Windows.Visibility]::Collapsed }
    $state.AppliedConvSubVisible = $showSub
    if ($visChanged) {
      Recalibrate-CardHeight
    }
  }
}

function Update-QuotaVisuals([bool]$forceLayout = $false) {
  Update-QuotaToggleBtn $forceLayout
  $shouldShow = [bool]($state.ShowQuota -and $state.QuotaAvailable -and ($state.Quota5hPct -ge 0 -or $state.QuotaWkPct -ge 0))
  $visChanged = ($shouldShow -ne $state.AppliedQuotaVisible)
  if ($visChanged -or $forceLayout) {
    $el["QuotaRow"].Visibility = if ($shouldShow) { [System.Windows.Visibility]::Visible } else { [System.Windows.Visibility]::Collapsed }
    $state.AppliedQuotaVisible = $shouldShow
    if ($visChanged) {
      Recalibrate-CardHeight
    }
  }
  if (-not $shouldShow) { return }

  $t = $themes[$state.ThemeKey]
  $nowMs = [int64][Math]::Floor(([DateTime]::UtcNow - $script:UnixEpochUtc).TotalMilliseconds)
  $el["QuotaRow"].Opacity = if ($state.QuotaRefreshing) { 0.72 } else { 1.0 }
  $el["QuotaRow"].ToolTip = if ($state.QuotaRefreshing) { Get-Text "tipQuotaBusy" } else { Get-Text "tipQuota" }

  if ($state.Quota5hPct -ge 0) {
    $el["Quota5hCol"].Visibility = [System.Windows.Visibility]::Visible
    $cd5 = Format-QuotaCountdown $state.Quota5hResetAtMs $state.Quota5hPct $nowMs
    $val5 = if ($cd5) { "$($state.Quota5hPct)% · $cd5" } else { "$($state.Quota5hPct)%" }
    if ($el["Quota5hValue"].Text -ne $val5) { $el["Quota5hValue"].Text = $val5 }
    $fg5 = if ($state.Quota5hLevel -eq "critical") { $t.CritColor } elseif ($state.Quota5hLevel -eq "warn") { $t.WarnColor } else { $t.TextPrimary }
    $bar5 = if ($state.Quota5hLevel -eq "critical") { $t.TtlBarCrit } elseif ($state.Quota5hLevel -eq "warn") { $t.TtlBarWarn } else { $t.TtlBarOk }
    $el["Quota5hValue"].Foreground = Get-CachedBrush $fg5
    $el["Quota5hFill"].Background = Get-CachedBrush $bar5
    $tw5 = if ($el["Quota5hTrack"].ActualWidth -gt 40) { $el["Quota5hTrack"].ActualWidth - 1.6 } else { 147.0 }
    $el["Quota5hFill"].Width = [Math]::Max(2.0, [Math]::Round($tw5 * $state.Quota5hPct / 100.0))
  } else {
    $el["Quota5hCol"].Visibility = [System.Windows.Visibility]::Collapsed
  }

  if ($state.QuotaWkPct -ge 0) {
    $el["QuotaWkCol"].Visibility = [System.Windows.Visibility]::Visible
    $cdW = Format-QuotaCountdown $state.QuotaWkResetAtMs $state.QuotaWkPct $nowMs
    $valW = if ($cdW) { "$($state.QuotaWkPct)% · $cdW" } else { "$($state.QuotaWkPct)%" }
    if ($el["QuotaWkValue"].Text -ne $valW) { $el["QuotaWkValue"].Text = $valW }
    $fgW = if ($state.QuotaWkLevel -eq "critical") { $t.CritColor } elseif ($state.QuotaWkLevel -eq "warn") { $t.WarnColor } else { $t.TextPrimary }
    $barW = if ($state.QuotaWkLevel -eq "critical") { $t.TtlBarCrit } elseif ($state.QuotaWkLevel -eq "warn") { $t.TtlBarWarn } else { $t.TtlBarOk }
    $el["QuotaWkValue"].Foreground = Get-CachedBrush $fgW
    $el["QuotaWkFill"].Background = Get-CachedBrush $barW
    $twW = if ($el["QuotaWkTrack"].ActualWidth -gt 40) { $el["QuotaWkTrack"].ActualWidth - 1.6 } else { 147.0 }
    $el["QuotaWkFill"].Width = [Math]::Max(2.0, [Math]::Round($twW * $state.QuotaWkPct / 100.0))
  } else {
    $el["QuotaWkCol"].Visibility = [System.Windows.Visibility]::Collapsed
  }

  $crossed = (
    ($state.Quota5hResetAtMs -gt 0 -and $nowMs -ge $state.Quota5hResetAtMs -and $state.QuotaFetchedAt -gt 0 -and $state.QuotaFetchedAt -lt $state.Quota5hResetAtMs) -or
    ($state.QuotaWkResetAtMs -gt 0 -and $nowMs -ge $state.QuotaWkResetAtMs -and $state.QuotaFetchedAt -gt 0 -and $state.QuotaFetchedAt -lt $state.QuotaWkResetAtMs)
  )
  if ($crossed -and -not $state.QuotaRefreshing -and (([DateTime]::UtcNow - $state.LastQuotaResetTriggerUtc).TotalSeconds -ge 180.0)) {
    $state.LastQuotaResetTriggerUtc = [DateTime]::UtcNow
    Request-QuotaRefreshAsync "reset_crossed"
  }
}

$script:reservedTargetConvIds = @("default", "app", "all", "lifetime", "session", "__unbound__", "null", "undefined")

function Test-ValidTargetConvId([string]$raw) {
  if ([string]::IsNullOrWhiteSpace($raw)) { return $false }
  $s = $raw.Trim()
  if ($s.Length -eq 0 -or $s.Length -gt 160) { return $false }
  if ($s.Contains("..")) { return $false }
  if ($script:reservedTargetConvIds -contains $s.ToLowerInvariant()) { return $false }
  return ($s -match '^[A-Za-z0-9._-]+$')
}

function Resolve-TargetConvId {
  if (-not $state.AutoFollow -and (Test-ValidTargetConvId $state.LockedConvId)) { return $state.LockedConvId.Trim() }
  if (Test-ValidTargetConvId $state.ActiveConvId) { return $state.ActiveConvId.Trim() }
  return ""
}

function Recalibrate-CardHeight([bool]$skipRetarget = $false) {
  $bt = $shellVisual.BorderWidth * 2.0
  $exp = $el["ExpandedView"]
  # Flush pending WPF ContextLayoutManager measure/arrange queue first so visibility or template
  # mutations on deeply nested descendants (e.g. ActiveConvSubtitle inside HeroBox -> StackPanel,
  # or comic palette Button ContentTemplates) propagate to ExpandedView before measuring.
  $exp.UpdateLayout()
  $exp.Measure((New-Object System.Windows.Size(322.0, [double]::PositiveInfinity)))
  $expH = if ($window.IsLoaded -and $exp.ActualHeight -gt $exp.DesiredSize.Height) {
    $exp.ActualHeight
  } else {
    $exp.DesiredSize.Height
  }
  $needed = [Math]::Ceiling($expH + 22.0 + $bt + 2.0)
  if ($needed -gt 160.0) {
    $prevCardH = $script:CARD_H
    $script:CARD_H = $needed
    $minWinH = [Math]::Ceiling($needed + 44.0)
    if ($window.Height -lt $minWinH) {
      $window.Height = $minWinH
      $el["IslandShell"].Height = $minWinH
      $el["ContentClipHost"].Height = $minWinH
    }
    $spring.SetDimensions($PILL_W, $PILL_H, $CARD_W, $script:CARD_H)
    if (-not $skipRetarget -and $state.Expanded -and ([Math]::Abs($needed - $prevCardH) -ge 0.5)) {
      $spring.SetExpanded($true)
    }
  }
}

function Position-Window([string]$pos, [bool]$animate = $false) {
  $wa = [AgyDartIsland.IslandWin32]::GetWorkAreaDip($window)
  if ($pos -eq "top-right") {
    $tx = [Math]::Max($wa.Left, $wa.Right - $window.Width - 6.0)
    $ty = $wa.Top + 4.0
  } else {
    $tx = $wa.Left + (($wa.Width - $window.Width) / 2.0)
    $ty = $wa.Top + 2.0
  }
  $spring.SnapWindowTo($tx, $ty, $animate)
}

function Try-MagneticEdgeSnap {
  $wa = [AgyDartIsland.IslandWin32]::GetWorkAreaDip($window)
  $topDist = [Math]::Abs($window.Top - ($wa.Top + 2.0))
  if ($topDist -gt 54.0) { return }
  $centerLeft = $wa.Left + (($wa.Width - $window.Width) / 2.0)
  $rightLeft = [Math]::Max($wa.Left, $wa.Right - $window.Width - 6.0)
  if ([Math]::Abs($window.Left - $centerLeft) -le 76.0) {
    $spring.SnapWindowTo($centerLeft, ($wa.Top + 2.0), $true)
  } elseif ([Math]::Abs($window.Left - $rightLeft) -le 76.0) {
    $spring.SnapWindowTo($rightLeft, ($wa.Top + 4.0), $true)
  }
}

$btnFeedbackTimer = New-Object System.Windows.Threading.DispatcherTimer
$btnFeedbackTimer.Interval = [TimeSpan]::FromMilliseconds(1600)
$btnFeedbackTimer.Add_Tick({
  try {
    $btnFeedbackTimer.Stop()
    if (-not $state.CopyPending) {
      $el["CopyPromptBtn"].Content = Get-Text "copyPrompt"
      $el["CopyBriefBtn"].Content = Get-Text "copyBrief"
      $el["CopyCompactBtn"].Content = Get-Text "copyCompact"
      Schedule-CollapseIfPointerOutside
    }
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.BtnFeedbackTimer", [string]$_)
  }
})

function Restore-CopyButtonLabels {
  $el["CopyPromptBtn"].Content = Get-Text "copyPrompt"
  $el["CopyBriefBtn"].Content = Get-Text "copyBrief"
  $el["CopyCompactBtn"].Content = Get-Text "copyCompact"
}

function Flash-ButtonText([string]$btnKey, [string]$tempText, [bool]$keepUntilDone = $false) {
  Restore-CopyButtonLabels
  $el[$btnKey].Content = $tempText
  $btnFeedbackTimer.Stop()
  if (-not $keepUntilDone) {
    $state.FocusHoldUntil = [DateTime]::UtcNow.AddMilliseconds(1700)
    $btnFeedbackTimer.Start()
  }
}

function Apply-StaticThemeAndLang([bool]$force = $false) {
  $themeChanged = $force -or ($state.AppliedThemeKey -ne $state.ThemeKey)
  $langChanged = $force -or ($state.AppliedLang -ne $state.Lang)
  if (-not $themeChanged -and -not $langChanged) { return }

  $t = $themes[$state.ThemeKey]

  if ($langChanged) {
    $el["AutoFollowBtn"].ToolTip = Get-Text "tipAuto"
    $el["KeepaliveToggleBtn"].ToolTip = Get-Text "tipKeep"
    $el["LockExpandBtn"].ToolTip = Get-Text "tipLock"
    $el["ThemeBtn"].ToolTip = Get-Text "tipTheme"
    $el["RefreshBtn"].ToolTip = Get-Text "tipRefresh"
    $el["CloseBtn"].ToolTip = Get-Text "tipClose"
    $el["TtlLabel"].Text = Get-Text "ttlTitle"
    $el["Quota5hLabel"].Text = Get-Text "quota5h"
    $el["QuotaWkLabel"].Text = Get-Text "quotaWk"
    $el["QuotaRow"].ToolTip = Get-Text "tipQuota"
    if ($script:miShowQuota) { $script:miShowQuota.Header = Get-Text "menuShowQuota" }
    if ($script:miHostOnly) { $script:miHostOnly.Header = Get-Text "menuHostOnly" }
    if ($script:miAutoLaunch) { $script:miAutoLaunch.Header = Get-Text "menuAutoLaunch" }
    $el["CopyPromptBtn"].ToolTip = Get-Text "tipCopyPrompt"
    $el["CopyBriefBtn"].ToolTip = Get-Text "tipCopyBrief"
    $el["CopyCompactBtn"].ToolTip = Get-Text "tipCopyCompact"
    $el["KeepaliveMinusBtn"].ToolTip = Get-Text "tipKeepMinus"
    $el["KeepalivePlusBtn"].ToolTip = Get-Text "tipKeepPlus"
    if (-not $btnFeedbackTimer.IsEnabled -and -not $state.CopyPending) {
      Restore-CopyButtonLabels
    }
    $state.AppliedLang = $state.Lang
    # Force chip text/watermark re-sync on language switch
    $state.AppliedAutoFollow = $null
    $state.AppliedKeepaliveOn = $null
    $state.AppliedShowQuota = $null
    $state.AppliedHostOnly = $null
    $state.AppliedAutoLaunch = $null
    $state.AppliedConvSig = ""
    $state.AppliedWatermark = ""
  }

  if ($themeChanged) {
    $shellVisual.SetAppearance((Get-CachedBrush $t.ShellBg), (Get-CachedBrush $t.ShellBorder), ([double]$t.BorderThick))

    # 3-layer pure vector shadow tints adapted to light/mocha opacity
    $baseOp = [double]$t.ShadowOpacity
    $a1 = [byte][Math]::Min(120, [Math]::Max(14, [Math]::Round($baseOp * 155.0)))
    $a2 = [byte][Math]::Min(80,  [Math]::Max(9,  [Math]::Round($baseOp * 92.0)))
    $a3 = [byte][Math]::Min(46,  [Math]::Max(5,  [Math]::Round($baseOp * 48.0)))
    $shadowVisual.ShadowLayer1 = Get-AlphaShadowBrush $t.ShadowColor $a1
    $shadowVisual.ShadowLayer2 = Get-AlphaShadowBrush $t.ShadowColor $a2
    $shadowVisual.ShadowLayer3 = Get-AlphaShadowBrush $t.ShadowColor $a3

    $trackBgBrush = Get-CachedBrush $t.TrackBg
    $trackBorderBrush = Get-CachedBrush $t.TrackBorder
    $tickNorm = Get-CachedBrush $t.TickNormal
    $tickWarn = Get-CachedBrush $t.TickWarn
    $tickCrit = Get-CachedBrush $t.TickCrit

    $el["PillTokensText"].Foreground = Get-CachedBrush $t.TextPrimary
    $el["PillPctText"].Foreground = Get-CachedBrush $t.TextMuted
    $el["PillTrack"].Background = $trackBgBrush
    $el["PillTrack"].BorderBrush = $trackBorderBrush
    $el["PillThermBulbOuter"].Fill = $trackBgBrush
    $el["PillThermBulbOuter"].Stroke = $trackBorderBrush
    $el["PillTick1"].Background = $tickNorm
    $el["PillTick2"].Background = $tickNorm
    $el["PillTick3"].Background = $tickWarn
    $el["PillDivider"].Background = Get-CachedBrush $t.Divider
    $el["PillTtlPrefix"].Foreground = Get-CachedBrush $t.TextMuted

    $iconBg = Get-CachedBrush $t.IconBg
    $iconFg = Get-CachedBrush $t.IconFg
    $iconBorder = Get-CachedBrush $t.IconBorder
    foreach ($bName in @("ThemeBtn", "RefreshBtn", "CloseBtn")) {
      $el[$bName].Background = $iconBg
      $el[$bName].BorderBrush = $iconBorder
    }
    $el["ThemeIconRing"].Stroke = $iconFg
    $el["ThemeIconHalf"].Fill = $iconFg
    $el["RefreshIcon"].Stroke = $iconFg
    $el["CloseIcon"].Stroke = $iconFg

    $el["HeroBox"].Background = Get-CachedBrush $t.HeroBg
    $el["HeroLabel"].Foreground = Get-CachedBrush $t.TextMuted
    $el["ActiveConvSubtitle"].Foreground = Get-CachedBrush $t.TextMuted
    $el["HeroTokens"].Foreground = Get-CachedBrush $t.TextPrimary
    $el["PctPill"].Background = $iconBg
    $el["PctPill"].BorderBrush = Get-CachedBrush $t.Divider
    $el["HeroPct"].Foreground = Get-CachedBrush $t.TextPrimary
    $el["HeroTrack"].Background = $trackBgBrush
    $el["HeroTrack"].BorderBrush = $trackBorderBrush
    $el["ThermBulbOuter"].Fill = $trackBgBrush
    $el["ThermBulbOuter"].Stroke = $trackBorderBrush
    foreach ($tk in @("Tick1", "Tick2", "Tick3", "Tick4", "Tick5")) { $el[$tk].Background = $tickNorm }
    $el["Tick6"].Background = $tickWarn
    $el["Tick7"].Background = $tickCrit

    $el["TtlLabel"].Foreground = Get-CachedBrush $t.TextMuted
    $el["TtlTrack"].Background = $trackBgBrush
    $el["TtlTrack"].BorderBrush = $trackBorderBrush

    $el["QuotaRow"].Background = Get-CachedBrush $t.HeroBg
    $el["QuotaRow"].BorderBrush = Get-CachedBrush $t.Divider
    $el["Quota5hLabel"].Foreground = Get-CachedBrush $t.TextMuted
    $el["QuotaWkLabel"].Foreground = Get-CachedBrush $t.TextMuted
    $el["Quota5hTrack"].Background = $trackBgBrush
    $el["Quota5hTrack"].BorderBrush = $trackBorderBrush
    $el["QuotaWkTrack"].Background = $trackBgBrush
    $el["QuotaWkTrack"].BorderBrush = $trackBorderBrush

    $el["CopyPromptBtn"].Background = Get-CachedBrush $t.AccentBg
    $el["CopyPromptBtn"].Foreground = Get-CachedBrush $t.AccentFg
    $el["CopyPromptBtn"].BorderBrush = Get-CachedBrush $t.AccentBorder
    $el["CopyBriefBtn"].Background = Get-CachedBrush $t.SecBtnBg
    $el["CopyBriefBtn"].Foreground = Get-CachedBrush $t.SecBtnFg
    $el["CopyBriefBtn"].BorderBrush = Get-CachedBrush $t.SecBtnBorder
    $el["CopyCompactBtn"].Background = Get-CachedBrush $t.SecBtnBg
    $el["CopyCompactBtn"].Foreground = Get-CachedBrush $t.SecBtnFg
    $el["CopyCompactBtn"].BorderBrush = Get-CachedBrush $t.SecBtnBorder

    $isComicPalette = $t.Palette -in @("kairos", "pandora", "echo3")
    if ($isComicPalette) {
      $comicInkHex = if ($t.Theme -eq "mocha") {
        "#050608"
      } elseif ($t.Palette -eq "pandora") {
        "#141414"
      } elseif ($t.Palette -eq "echo3") {
        "#101929"
      } else {
        "#12161E"
      }
      $comicShellBorderHex = if ($t.Theme -eq "mocha") {
        if ($t.Palette -eq "pandora") { "#0A0B0E" } elseif ($t.Palette -eq "echo3") { "#060712" } else { "#07090D" }
      } else {
        $comicInkHex
      }
      $comicStripeBHex = if ($t.Palette -eq "pandora") {
        "#141414"
      } elseif ($t.Palette -eq "echo3") {
        if ($t.Theme -eq "mocha") { "#0E0B26" } else { "#101929" }
      } else {
        if ($t.Theme -eq "mocha") { "#131720" } else { "#12161E" }
      }
      $comicInkBrush = Get-CachedBrush $comicInkHex
      $shellVisual.SetAppearance((Get-CachedBrush $t.ShellBg), (Get-CachedBrush $comicShellBorderHex), ([double]$t.BorderThick))
      $shellVisual.SetComicAppearance($true, (Get-CachedBrush $t.Divider), (Get-CachedBrush $t.AccentBg), (Get-CachedBrush $comicStripeBHex), $comicInkBrush)
      $comicKissBrush = if ($t.Theme -eq "mocha") { Get-AlphaShadowBrush $t.AccentBg 204 } else { $null }
      $shadowVisual.SetComicShadow($true, (Get-AlphaShadowBrush $t.ShadowColor 240), $comicKissBrush)

      $comicBtnTpls = Get-ComicButtonTemplates $comicInkHex
      $heroComicFill = if ($t.Theme -eq "light") { Get-CachedBrush $t.AccentBg } else { $comicBtnFillBrush }
      $heroSecShadow = if ($t.Theme -eq "mocha") { Get-CachedBrush $t.AccentBg } else { $null }
      $comicMirrors["PillTokensText"].Fill = $heroComicFill
      $comicMirrors["HeroTokens"].Fill = $heroComicFill
      $comicMirrors["PillTokensText"].SecondaryShadowBrush = $heroSecShadow
      $comicMirrors["HeroTokens"].SecondaryShadowBrush = $heroSecShadow
      $comicMirrors["HeroTokens"].RenderTransformOrigin = New-Object System.Windows.Point(0.5, 0.5)
      $comicMirrors["HeroTokens"].RenderTransform = $comicHeroSkewTransform
      foreach ($k in $comicMirrors.Keys) {
        $comicMirrors[$k].Stroke = $comicInkBrush
        $el[$k].Visibility = [System.Windows.Visibility]::Collapsed
        $comicMirrors[$k].Visibility = [System.Windows.Visibility]::Visible
      }

      [System.Windows.Controls.Canvas]::SetTop($el["ExpandedView"], 24.0)
      $el["PillStatusDot"].Visibility = [System.Windows.Visibility]::Collapsed
      $el["PillComicDiamond"].Stroke = $comicInkBrush
      $el["PillComicDiamond"].Visibility = [System.Windows.Visibility]::Visible

      foreach ($hideEl in @("PillThermBulbOuter", "PillThermBulbFill", "PillThermNeck", "PillBulbSpec", "ThermBulbOuter", "ThermBulbFill", "ThermNeckBridge", "HeroBulbSpec", "HeroTubeSpec")) {
        $el[$hideEl].Visibility = [System.Windows.Visibility]::Collapsed
      }
      $el["PillTrack"].Margin = New-Object System.Windows.Thickness(0)
      $el["PillTrack"].Height = 9.0
      $el["PillTrack"].CornerRadius = New-Object System.Windows.CornerRadius(2)
      $el["PillTrack"].BorderThickness = New-Object System.Windows.Thickness(2)
      $el["PillTrack"].BorderBrush = $comicInkBrush
      $el["PillTrackInner"].Margin = New-Object System.Windows.Thickness(2, 0, 2, 0)
      $el["PillTrackInner"].Height = 5.0
      $el["PillTrackInner"].CornerRadius = New-Object System.Windows.CornerRadius(0)
      $el["PillFill"].Height = 5.0
      $el["PillFill"].CornerRadius = New-Object System.Windows.CornerRadius(0)
      $el["PillTicksGrid"].Margin = New-Object System.Windows.Thickness(2, 0, 2, 0)
      $el["PillTicksGrid"].Height = 5.0

      $el["HeroTrack"].Margin = New-Object System.Windows.Thickness(0)
      $el["HeroTrack"].Height = 12.0
      $el["HeroTrack"].CornerRadius = New-Object System.Windows.CornerRadius(2.5)
      $el["HeroTrack"].BorderThickness = New-Object System.Windows.Thickness(2.2)
      $el["HeroTrack"].BorderBrush = $comicInkBrush
      $el["HeroTrackInner"].Margin = New-Object System.Windows.Thickness(2.2, 0, 2.2, 0)
      $el["HeroTrackInner"].Height = 7.6
      $el["HeroTrackInner"].CornerRadius = New-Object System.Windows.CornerRadius(0)
      $el["HeroFill"].Height = 7.6
      $el["HeroFill"].CornerRadius = New-Object System.Windows.CornerRadius(0)
      $el["HeroTicksGrid"].Margin = New-Object System.Windows.Thickness(2.2, 0, 2.2, 0)
      $el["HeroTicksGrid"].Height = 7.6

      $el["PctPill"].Background = [System.Windows.Media.Brushes]::Transparent
      $el["PctPill"].BorderThickness = New-Object System.Windows.Thickness(0)
      $el["WatermarkPill"].CornerRadius = New-Object System.Windows.CornerRadius(2.5)
      $el["WatermarkPill"].BorderThickness = New-Object System.Windows.Thickness(1.6)
      $el["TtlTrack"].Height = 7.0
      $el["TtlTrack"].CornerRadius = New-Object System.Windows.CornerRadius(2)
      $el["TtlTrack"].BorderThickness = New-Object System.Windows.Thickness(1.6)
      $el["TtlTrack"].BorderBrush = $comicInkBrush
      $el["TtlFill"].Height = 3.8
      $el["TtlFill"].CornerRadius = New-Object System.Windows.CornerRadius(0)
      $el["QuotaRow"].CornerRadius = New-Object System.Windows.CornerRadius(3)
      $el["QuotaRow"].BorderThickness = New-Object System.Windows.Thickness(2)
      $el["QuotaRow"].BorderBrush = $comicInkBrush

      $comicMicroStyle = $window.FindResource("ComicMicroBtn")
      $comicIconStyle = $window.FindResource("ComicIconBtn")
      $comicActionStyle = $window.FindResource("ComicActionBtn")
      $el["AutoFollowBtn"].Style = $comicMicroStyle
      foreach ($ib in @("QuotaToggleBtn", "HostOnlyBtn", "LockExpandBtn", "ThemeBtn", "RefreshBtn", "CloseBtn")) {
        $el[$ib].Style = $comicIconStyle
        $el[$ib].BorderThickness = New-Object System.Windows.Thickness(1.9)
      }
      foreach ($ab in @("CopyPromptBtn", "CopyBriefBtn", "CopyCompactBtn")) {
        $el[$ab].Style = $comicActionStyle
      }

      $el["CopyPromptBtn"].ContentTemplate = $comicBtnTpls.Primary
      $el["CopyBriefBtn"].ContentTemplate = $comicBtnTpls.Secondary
      $el["CopyCompactBtn"].ContentTemplate = $comicBtnTpls.Secondary
      $el["AutoFollowBtn"].ContentTemplate = $comicBtnTpls.Micro
      $el["KeepaliveToggleBtn"].ContentTemplate = $comicBtnTpls.Micro
      $el["HeroBox"].BorderThickness = New-Object System.Windows.Thickness(5.0, 2.2, 2.2, 2.2)
      $el["HeroBox"].CornerRadius = New-Object System.Windows.CornerRadius(3)
      $el["CopyPromptBtn"].BorderThickness = New-Object System.Windows.Thickness(2.2)
      $el["CopyBriefBtn"].BorderThickness = New-Object System.Windows.Thickness(2.2)
      $el["CopyCompactBtn"].BorderThickness = New-Object System.Windows.Thickness(2.2)
      $el["AutoFollowBtn"].BorderThickness = New-Object System.Windows.Thickness(1.9)
      $el["KeepaliveGroup"].CornerRadius = New-Object System.Windows.CornerRadius(3)
      $el["KeepaliveGroup"].BorderThickness = New-Object System.Windows.Thickness(1.9)
      $el["HeroLabel"].FontWeight = [System.Windows.FontWeights]::Black
      $el["TtlLabel"].FontWeight = [System.Windows.FontWeights]::Black
      $el["PillPctText"].FontWeight = [System.Windows.FontWeights]::Black
      $el["PillTtlText"].FontWeight = [System.Windows.FontWeights]::Black
      $el["TtlValueText"].FontWeight = [System.Windows.FontWeights]::Black
      $el["Quota5hValue"].FontWeight = [System.Windows.FontWeights]::Black
      $el["QuotaWkValue"].FontWeight = [System.Windows.FontWeights]::Black
    } else {
      $shellVisual.SetComicAppearance($false, $null, $null, $null, $null)
      $shadowVisual.SetComicShadow($false, $null, $null)

      $comicMirrors["PillTokensText"].SecondaryShadowBrush = $null
      $comicMirrors["HeroTokens"].SecondaryShadowBrush = $null
      $comicMirrors["HeroTokens"].RenderTransform = $null
      foreach ($k in $comicMirrors.Keys) {
        $comicMirrors[$k].Visibility = [System.Windows.Visibility]::Collapsed
        $el[$k].Visibility = [System.Windows.Visibility]::Visible
      }

      [System.Windows.Controls.Canvas]::SetTop($el["ExpandedView"], 22.0)
      $el["PillComicDiamond"].Visibility = [System.Windows.Visibility]::Collapsed
      $el["PillStatusDot"].Visibility = [System.Windows.Visibility]::Visible

      foreach ($showEl in @("PillThermBulbOuter", "PillThermBulbFill", "PillThermNeck", "PillBulbSpec", "ThermBulbOuter", "ThermBulbFill", "ThermNeckBridge", "HeroBulbSpec", "HeroTubeSpec")) {
        $el[$showEl].Visibility = [System.Windows.Visibility]::Visible
      }
      $el["PillTrack"].Margin = New-Object System.Windows.Thickness(7, 0, 0, 0)
      $el["PillTrack"].Height = 6.0
      $el["PillTrack"].CornerRadius = New-Object System.Windows.CornerRadius(0, 3, 3, 0)
      $el["PillTrack"].BorderThickness = New-Object System.Windows.Thickness(0, 1, 1, 1)
      $el["PillTrack"].BorderBrush = $trackBorderBrush
      $el["PillTrackInner"].Margin = New-Object System.Windows.Thickness(8, 0, 1, 0)
      $el["PillTrackInner"].Height = 4.0
      $el["PillTrackInner"].CornerRadius = New-Object System.Windows.CornerRadius(0, 2, 2, 0)
      $el["PillFill"].Height = 4.0
      $el["PillFill"].CornerRadius = New-Object System.Windows.CornerRadius(0, 2, 2, 0)
      $el["PillTicksGrid"].Margin = New-Object System.Windows.Thickness(8, 0, 1, 0)
      $el["PillTicksGrid"].Height = 6.0

      $el["HeroTrack"].Margin = New-Object System.Windows.Thickness(11, 0, 0, 0)
      $el["HeroTrack"].Height = 10.0
      $el["HeroTrack"].CornerRadius = New-Object System.Windows.CornerRadius(0, 5, 5, 0)
      $el["HeroTrack"].BorderThickness = New-Object System.Windows.Thickness(0, 1.3, 1.3, 1.3)
      $el["HeroTrack"].BorderBrush = $trackBorderBrush
      $el["HeroTrackInner"].Margin = New-Object System.Windows.Thickness(12, 0, 1.3, 0)
      $el["HeroTrackInner"].Height = 7.4
      $el["HeroTrackInner"].CornerRadius = New-Object System.Windows.CornerRadius(0, 3.7, 3.7, 0)
      $el["HeroFill"].Height = 7.4
      $el["HeroFill"].CornerRadius = New-Object System.Windows.CornerRadius(0, 3.7, 3.7, 0)
      $el["HeroTicksGrid"].Margin = New-Object System.Windows.Thickness(12, 0, 2, 0)
      $el["HeroTicksGrid"].Height = 10.0

      $el["PctPill"].Background = $iconBg
      $el["PctPill"].BorderThickness = New-Object System.Windows.Thickness(1)
      $el["WatermarkPill"].CornerRadius = New-Object System.Windows.CornerRadius(7)
      $el["WatermarkPill"].BorderThickness = New-Object System.Windows.Thickness(1)
      $el["TtlTrack"].Height = 5.5
      $el["TtlTrack"].CornerRadius = New-Object System.Windows.CornerRadius(2.75)
      $el["TtlTrack"].BorderThickness = New-Object System.Windows.Thickness(1)
      $el["TtlTrack"].BorderBrush = $trackBorderBrush
      $el["TtlFill"].Height = 3.5
      $el["TtlFill"].CornerRadius = New-Object System.Windows.CornerRadius(2)
      $el["QuotaRow"].CornerRadius = New-Object System.Windows.CornerRadius(10)
      $el["QuotaRow"].BorderThickness = New-Object System.Windows.Thickness(1)
      $el["QuotaRow"].BorderBrush = Get-CachedBrush $t.Divider

      $flatMicroStyle = $window.FindResource("FlatMicroBtn")
      $flatIconStyle = $window.FindResource("FlatIconBtn")
      $flatActionStyle = $window.FindResource("ActionBtn")
      $el["AutoFollowBtn"].Style = $flatMicroStyle
      foreach ($ib in @("QuotaToggleBtn", "HostOnlyBtn", "LockExpandBtn", "ThemeBtn", "RefreshBtn", "CloseBtn")) {
        $el[$ib].Style = $flatIconStyle
        $el[$ib].BorderThickness = New-Object System.Windows.Thickness(1.2)
      }
      foreach ($ab in @("CopyPromptBtn", "CopyBriefBtn", "CopyCompactBtn")) {
        $el[$ab].Style = $flatActionStyle
      }

      $el["CopyPromptBtn"].ContentTemplate = $null
      $el["CopyBriefBtn"].ContentTemplate = $null
      $el["CopyCompactBtn"].ContentTemplate = $null
      $el["AutoFollowBtn"].ContentTemplate = $null
      $el["KeepaliveToggleBtn"].ContentTemplate = $null
      $el["HeroBox"].BorderThickness = New-Object System.Windows.Thickness(1.3)
      $el["HeroBox"].CornerRadius = New-Object System.Windows.CornerRadius(14)
      $el["CopyPromptBtn"].BorderThickness = New-Object System.Windows.Thickness(1.3)
      $el["CopyBriefBtn"].BorderThickness = New-Object System.Windows.Thickness(1.3)
      $el["CopyCompactBtn"].BorderThickness = New-Object System.Windows.Thickness(1.3)
      $el["AutoFollowBtn"].BorderThickness = New-Object System.Windows.Thickness(1.2)
      $el["KeepaliveGroup"].CornerRadius = New-Object System.Windows.CornerRadius(10)
      $el["KeepaliveGroup"].BorderThickness = New-Object System.Windows.Thickness(1.2)
      $el["HeroLabel"].FontWeight = [System.Windows.FontWeights]::Bold
      $el["TtlLabel"].FontWeight = [System.Windows.FontWeights]::Bold
      $el["PillPctText"].FontWeight = [System.Windows.FontWeights]::Medium
      $el["PillTtlText"].FontWeight = [System.Windows.FontWeights]::Bold
      $el["TtlValueText"].FontWeight = [System.Windows.FontWeights]::Bold
      $el["Quota5hValue"].FontWeight = [System.Windows.FontWeights]::Bold
      $el["QuotaWkValue"].FontWeight = [System.Windows.FontWeights]::Bold
    }

    $state.AppliedThemeKey = $state.ThemeKey
    # Invalidate dependent dynamic brush caches
    $state.AppliedWatermark = ""
    $state.AppliedAutoFollow = $null
    $state.AppliedKeepaliveOn = $null
    $state.AppliedLockedOpen = $null
    $state.AppliedShowQuota = $null
    $state.AppliedHostOnly = $null
    $spring.RefreshClipNow()
    Recalibrate-CardHeight
  }
}

function Update-TtlVisuals([bool]$snapGauge = $false) {
  if ($state.HostHidden -and (-not $snapGauge)) {
    $state.ExpandedDirty = $true
    return
  }
  $t = $themes[$state.ThemeKey]
  $liveTtl = $state.TtlRem
  if ($liveTtl -gt 0 -and -not $isDemoMode) {
    $elapsed = [int][Math]::Floor(([DateTime]::UtcNow - $state.TtlSyncedAt).TotalSeconds)
    $liveTtl = [Math]::Max(0, $liveTtl - $elapsed)
  }

  $ttlRatio = if ($liveTtl -gt 0 -and $state.TtlMax -gt 0) { [Math]::Max(0.0, [Math]::Min(1.0, $liveTtl / [double]$state.TtlMax)) } else { 0.0 }
  $ttlHex = if ($liveTtl -lt 0) { $t.TextMuted } elseif ($liveTtl -le 45) { $t.TtlCrit } elseif ($liveTtl -le 90) { $t.TtlWarn } else { $t.TtlOk }
  $ttlBarHex = if ($liveTtl -le 45) { $t.TtlBarCrit } elseif ($liveTtl -le 90) { $t.TtlBarWarn } else { $t.TtlBarOk }

  $pillTtlStr = if ($liveTtl -lt 0) { "--:--" } elseif ($liveTtl -eq 0) { "00:00" } else { Format-Ttl $liveTtl }
  if ($el["PillTtlText"].Text -ne $pillTtlStr) { $el["PillTtlText"].Text = $pillTtlStr }
  $pillTtlBrush = Get-CachedBrush $ttlHex
  if (-not [object]::ReferenceEquals($el["PillTtlText"].Foreground, $pillTtlBrush)) {
    $el["PillTtlText"].Foreground = $pillTtlBrush
  }

  $pct = [Math]::Max(0, [Math]::Min(100, [int]$state.ContextPct))
  $pillTubeW = if ($el["PillTrackInner"].ActualWidth -gt 10) { $el["PillTrackInner"].ActualWidth } else { 52.0 }
  $pillTargetW = if ($state.HasUsage) { [Math]::Max(4.0, [Math]::Round($pillTubeW * $pct / 100.0)) } else { 4.0 }

  $doSnap = $snapGauge -or (-not $state.HasGaugeRendered)
  $includeExpanded = ($state.Expanded -and (-not $state.HostHidden)) -or $doSnap

  if ($includeExpanded) {
    $heroTubeW = if ($el["HeroTrackInner"].ActualWidth -gt 240) { $el["HeroTrackInner"].ActualWidth } else { 286.1 }
    $heroTargetW = if ($state.HasUsage) { [Math]::Max(8.0, [Math]::Round($heroTubeW * $pct / 100.0)) } else { 6.0 }
    $ttlTrackW = if ($el["TtlTrack"].ActualWidth -gt 280) { $el["TtlTrack"].ActualWidth - 2.0 } else { 316.0 }
    $ttlTargetW = if ($liveTtl -gt 0) { [Math]::Max(4.0, [Math]::Round($ttlTrackW * $ttlRatio)) } else { 0.0 }

    $isZh = ($state.Lang -eq "zh")
    $kaDesc = if ($state.KeepaliveOn) {
      if ($isZh) { "保活 $($state.KeepaliveUsed)/$($state.KeepaliveMax)" } else { "Warm $($state.KeepaliveUsed)/$($state.KeepaliveMax)" }
    } else {
      if ($isZh) { "保活关" } else { "Warm OFF" }
    }
    $ttlFullStr = if ($liveTtl -lt 0) {
      "$(Get-Text 'ttlCold') · $kaDesc"
    } elseif ($liveTtl -eq 0) {
      "$(Get-Text 'ttlExpired') · $kaDesc"
    } else {
      $remLabel = if ($isZh) { "剩 $(Format-Ttl $liveTtl)" } else { "$(Format-Ttl $liveTtl) left" }
      "$remLabel · $kaDesc"
    }
    if ($el["TtlValueText"].Text -ne $ttlFullStr) { $el["TtlValueText"].Text = $ttlFullStr }
    $el["TtlValueText"].Foreground = $pillTtlBrush
    $el["TtlFill"].Background = Get-CachedBrush $ttlBarHex
    $spring.SetGaugeTargets($pillTargetW, $heroTargetW, $ttlTargetW, $doSnap, $true)
  } else {
    $state.ExpandedDirty = $true
    $spring.SetGaugeTargets($pillTargetW, 0.0, 0.0, $false, $false)
  }
  $state.HasGaugeRendered = $true
}

function Apply-VisualState([bool]$snapGauge = $false) {
  try {
  Apply-StaticThemeAndLang $false
  $t = $themes[$state.ThemeKey]
  $pct = [Math]::Max(0, [Math]::Min(100, [int]$state.ContextPct))

  # Level-dependent thermometer liquid & badge colors (dirty-checked)
  if ($state.AppliedWatermark -ne $state.Watermark) {
    if ($state.Watermark -eq "critical") {
      $dotColor = $t.CritColor; $badgeBg = $t.CritBg; $badgeBorder = $t.CritBorder; $heroBorder = $t.HeroBorderCrit
      $liquidStart = $t.FillCrit1
      $fillGrad = Get-CachedHGrad $t.FillCrit1 $t.FillCrit2
      $wmLabel = Get-Text "wmCrit"
    } elseif ($state.Watermark -eq "warn") {
      $dotColor = $t.WarnColor; $badgeBg = $t.WarnBg; $badgeBorder = $t.WarnBorder; $heroBorder = $t.HeroBorderWarn
      $liquidStart = $t.FillWarn1
      $fillGrad = Get-CachedHGrad $t.FillWarn1 $t.FillWarn2
      $wmLabel = Get-Text "wmWarn"
    } else {
      $dotColor = $t.OkColor; $badgeBg = $t.OkBg; $badgeBorder = $t.OkBorder; $heroBorder = $t.HeroBorderOk
      $liquidStart = $t.FillOk1
      $fillGrad = Get-CachedHGrad $t.FillOk1 $t.FillOk2
      $wmLabel = Get-Text "wmOk"
    }

    $dotBrush = Get-CachedBrush $dotColor
    $bulbBrush = Get-CachedBrush $liquidStart
    $el["PillStatusDot"].Fill = $dotBrush
    $el["PillComicDiamond"].Fill = $dotBrush
    $el["PillStatusHalo"].Fill = $dotBrush
    $el["PillThermBulbFill"].Fill = $bulbBrush
    $el["PillThermNeck"].Fill = $bulbBrush
    $el["PillFill"].Background = $fillGrad
    $el["HeroBox"].BorderBrush = Get-CachedBrush $heroBorder
    $el["WatermarkPill"].Background = Get-CachedBrush $badgeBg
    $el["WatermarkPill"].BorderBrush = Get-CachedBrush $badgeBorder
    $el["HeroWatermark"].Text = $wmLabel
    $el["HeroWatermark"].Foreground = $dotBrush
    $el["ThermBulbFill"].Fill = $bulbBrush
    $el["ThermNeckBridge"].Fill = $bulbBrush
    $el["HeroFill"].Background = $fillGrad
    $state.AppliedWatermark = $state.Watermark
  }

  # Pill numeric texts (always visible when collapsed)
  $pillTokStr = if ($state.HasUsage) { Format-CompactTokens $state.ContextTokens } else { "--" }
  if ($el["PillTokensText"].Text -ne $pillTokStr) { $el["PillTokensText"].Text = $pillTokStr }
  $pillPctStr = if ($state.HasUsage) { "$pct%" } else { "" }
  if ($el["PillPctText"].Text -ne $pillPctStr) { $el["PillPctText"].Text = $pillPctStr }
  $el["PillKeepaliveIcon"].Fill = if ($state.KeepaliveOn) { Get-CachedBrush $t.KeepOnFg } else { Get-CachedBrush $t.TextMuted }

  # Defer hidden ExpandedView control updates while collapsed or host-hidden to minimize layout/GC overhead
  if (($state.Expanded -and (-not $state.HostHidden)) -or $snapGauge) {
    $winK = [Math]::Max(1, [Math]::Round($state.WindowTokens / 1000.0))
    $heroTokStr = if ($state.HasUsage) { "$(Format-CompactTokens $state.ContextTokens) / ${winK}k" } else { "0 / ${winK}k" }
    if ($el["HeroTokens"].Text -ne $heroTokStr) { $el["HeroTokens"].Text = $heroTokStr }
    $heroPctStr = "$pct%"
    if ($el["HeroPct"].Text -ne $heroPctStr) { $el["HeroPct"].Text = $heroPctStr }

    if ($state.AppliedAutoFollow -ne $state.AutoFollow) {
      if ($state.AutoFollow) {
        $el["AutoFollowBtn"].Content = Get-Text "autoFollow"
        $el["AutoFollowBtn"].Background = Get-CachedBrush $t.ChipOnBg
        $el["AutoFollowBtn"].Foreground = Get-CachedBrush $t.ChipOnFg
        $el["AutoFollowBtn"].BorderBrush = Get-CachedBrush $t.ChipOnBorder
      } else {
        $el["AutoFollowBtn"].Content = Get-Text "locked"
        $el["AutoFollowBtn"].Background = Get-CachedBrush $t.ChipLockBg
        $el["AutoFollowBtn"].Foreground = Get-CachedBrush $t.ChipLockFg
        $el["AutoFollowBtn"].BorderBrush = Get-CachedBrush $t.ChipLockBorder
      }
      $state.AppliedAutoFollow = $state.AutoFollow
    }

    if ($state.AppliedKeepaliveOn -ne $state.KeepaliveOn) {
      if ($state.KeepaliveOn) {
        $el["KeepaliveGroup"].Background = Get-CachedBrush $t.KeepOnBg
        $el["KeepaliveGroup"].BorderBrush = Get-CachedBrush $t.KeepOnBorder
        $el["KeepaliveToggleBtn"].Content = Get-Text "keepOn"
        $fg = Get-CachedBrush $t.KeepOnFg
        $el["KeepaliveToggleBtn"].Foreground = $fg
        $el["KeepaliveMaxText"].Foreground = $fg
        $el["KeepaliveMinusBtn"].Foreground = $fg
        $el["KeepalivePlusBtn"].Foreground = $fg
        $el["KeepaliveSep"].Background = Get-CachedBrush $t.KeepOnBorder
      } else {
        $el["KeepaliveGroup"].Background = Get-CachedBrush $t.KeepOffBg
        $el["KeepaliveGroup"].BorderBrush = Get-CachedBrush $t.KeepOffBorder
        $el["KeepaliveToggleBtn"].Content = Get-Text "keepOff"
        $fg = Get-CachedBrush $t.KeepOffFg
        $el["KeepaliveToggleBtn"].Foreground = $fg
        $el["KeepaliveMaxText"].Foreground = $fg
        $el["KeepaliveMinusBtn"].Foreground = $fg
        $el["KeepalivePlusBtn"].Foreground = $fg
        $el["KeepaliveSep"].Background = Get-CachedBrush $t.KeepOffBorder
      }
      $state.AppliedKeepaliveOn = $state.KeepaliveOn
    }
    $kaMaxStr = "×$($state.KeepaliveMax)"
    if ($el["KeepaliveMaxText"].Text -ne $kaMaxStr) { $el["KeepaliveMaxText"].Text = $kaMaxStr }

    if ($state.AppliedLockedOpen -ne $state.LockedOpen) {
      if ($state.LockedOpen) {
        $el["LockExpandBtn"].Background = Get-CachedBrush $t.AccentBg
        $el["LockExpandBtn"].BorderBrush = Get-CachedBrush $t.AccentBorder
        $el["LockExpandIcon"].Stroke = Get-CachedBrush $t.AccentFg
      } else {
        $el["LockExpandBtn"].Background = Get-CachedBrush $t.IconBg
        $el["LockExpandBtn"].BorderBrush = Get-CachedBrush $t.IconBorder
        $el["LockExpandIcon"].Stroke = Get-CachedBrush $t.IconFg
      }
      $state.AppliedLockedOpen = $state.LockedOpen
    }
    $state.ExpandedDirty = $false
  } else {
    $state.ExpandedDirty = $true
  }

  $spring.SetBusyPulse([bool]($state.IsBusy -and (-not $state.HostHidden)))
  Update-ActiveConvVisuals $snapGauge
  Update-TtlVisuals $snapGauge
  Update-QuotaVisuals $snapGauge
  Update-HostOnlyBtn $snapGauge
  Update-AutoLaunchMenu $snapGauge
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.ApplyVisualState", [string]$_)
  }
}

function Apply-IslandSnapshotJson([string]$rawJson) {
  try {
  if ([string]::IsNullOrWhiteSpace($rawJson)) { return }
  try {
    $snap = $rawJson | ConvertFrom-Json
  } catch {
    return
  }
  if (-not $snap -or -not $snap.ok) { return }
  $state.ConsecutiveErrors = 0

  $status = if ($snap.PSObject.Properties["status"]) { $snap.status } else { $null }
  if ($status) {
    if ($status.PSObject.Properties["alwaysOnTop"] -and ($null -ne $status.alwaysOnTop)) {
      $nextPin = [bool]$status.alwaysOnTop
      if ($state.Topmost -ne $nextPin) {
        $state.Topmost = $nextPin
        if (-not $state.HostOnly) {
          $window.Topmost = $nextPin
        }
      }
    }
    if ($status.PSObject.Properties["prefsSeq"] -and ($null -ne $status.prefsSeq)) {
      $pSeq = [int64]$status.prefsSeq
      $canSyncShowQuota = (($state.LastPrefsSeq -lt 0 -and -not $state.LocalShowQuotaTouched) -or ($state.LastPrefsSeq -ge 0 -and $pSeq -gt $state.LastPrefsSeq))
      if ($canSyncShowQuota -and $status.PSObject.Properties["showQuota"] -and ($null -ne $status.showQuota)) {
        $nextSq = [bool]$status.showQuota
        if ($state.ShowQuota -ne $nextSq) {
          Set-IslandShowQuota $nextSq $false
        }
      }
      $canSyncHostOnly = (-not $state.HostOnlyPersistInFlight) -and ($null -eq $state.HostOnlyPendingValue) -and (($state.LastPrefsSeq -lt 0 -and -not $state.LocalHostOnlyTouched) -or ($state.LastPrefsSeq -ge 0 -and $pSeq -gt $state.LastPrefsSeq))
      if ($canSyncHostOnly -and $status.PSObject.Properties["hostOnly"] -and ($null -ne $status.hostOnly)) {
        $nextHo = [bool]$status.hostOnly
        if ($state.HostOnly -ne $nextHo) {
          Set-IslandHostOnly $nextHo $false
        }
      }
      $canSyncAutoLaunch = (-not $state.AutoLaunchPersistInFlight) -and ($null -eq $state.AutoLaunchPendingValue) -and (($state.LastPrefsSeq -lt 0 -and -not $state.LocalAutoLaunchTouched) -or ($state.LastPrefsSeq -ge 0 -and $pSeq -gt $state.LastPrefsSeq))
      if ($canSyncAutoLaunch -and $status.PSObject.Properties["autoLaunch"] -and ($null -ne $status.autoLaunch)) {
        $nextAl = [bool]$status.autoLaunch
        if ($state.AutoLaunch -ne $nextAl) {
          Set-IslandAutoLaunch $nextAl $false
        }
      }
      if ($state.LastPrefsSeq -ge 0 -and $pSeq -gt $state.LastPrefsSeq) {
        $sPal = if ($status.palette) { [string]$status.palette } else { $themes[$state.ThemeKey].Palette }
        $sThm = if ($status.theme) { [string]$status.theme } else { $themes[$state.ThemeKey].Theme }
        $k = "$($sPal.ToLowerInvariant()):$($sThm.ToLowerInvariant())"
        if ($themes.Contains($k)) { $state.ThemeKey = $k }
        if ($status.PSObject.Properties["lang"] -and $status.lang) {
          $sLang = ([string]$status.lang).Trim().ToLowerInvariant()
          if (($sLang -eq "zh" -or $sLang -eq "en") -and $state.Lang -ne $sLang) {
            $state.Lang = $sLang
            Reset-CopyStateOnContextChange
            Apply-VisualState $true
            Recalibrate-CardHeight
          }
        }
      }
      $state.LastPrefsSeq = $pSeq
    }
    if ($status.PSObject.Properties["focusSeq"] -and ($null -ne $status.focusSeq)) {
      $fSeq = [int64]$status.focusSeq
      if ($state.LastFocusSeq -ge 0 -and $fSeq -gt $state.LastFocusSeq) {
        $hostHideTimer.Stop()
        if ($state.HostHidden) {
          $state.HostHidden = $false
          [void][AgyDartIsland.IslandWin32]::SetOverlayVisible($window, $true, $true)
          Sync-UiTickTimerState
          Update-TtlVisuals $true
        }
        [AgyDartIsland.IslandWin32]::SetAllowActivation($true)
        $window.Topmost = $true
        $window.Activate() | Out-Null
        $window.Topmost = if ($state.HostOnly) { $true } else { $state.Topmost }
        [AgyDartIsland.IslandWin32]::SetAllowActivation($false)
        $state.FocusHoldUntil = [DateTime]::UtcNow.AddSeconds(2.5)
        Set-IslandExpanded $true
      }
      $state.LastFocusSeq = $fSeq
    }
  }

  $prevWatermark = $state.Watermark
  $prevKeepUsed = $state.KeepaliveUsed
  $prevTargetConv = Resolve-TargetConvId

  $hasSnapConvField = [bool]($snap.PSObject.Properties["activeConversationId"])
  $snapConvId = if ($hasSnapConvField -and ($null -ne $snap.activeConversationId)) { ([string]$snap.activeConversationId).Trim() } else { "" }
  if ($hasSnapConvField -and $state.AutoFollow) {
    $state.ActiveConvId = if (Test-ValidTargetConvId $snapConvId) { $snapConvId } else { "" }
  }
  if ($snap.PSObject.Properties["activeConversationTitle"]) {
    $canApplyTitle = $state.AutoFollow -or (-not $state.LockedConvId) -or ($snapConvId -eq $state.LockedConvId)
    if ($canApplyTitle) {
      $state.ActiveConvTitle = if ($null -ne $snap.activeConversationTitle) { ([string]$snap.activeConversationTitle).Trim() } else { "" }
    }
  } elseif ($hasSnapConvField -and $state.AutoFollow -and -not $state.ActiveConvId) {
    $state.ActiveConvTitle = ""
  }
  if ((Resolve-TargetConvId) -ne $prevTargetConv) {
    Reset-CopyStateOnContextChange
  }
  if ($snap.PSObject.Properties["activePhase"] -and $snap.activePhase) {
    $state.ActivePhase = [string]$snap.activePhase
  }
  if ($snap.PSObject.Properties["isBusy"] -and ($null -ne $snap.isBusy)) {
    $state.IsBusy = [bool]$snap.isBusy
  } else {
    $state.IsBusy = ($state.ActivePhase -eq "LLM_INFLIGHT" -or $state.ActivePhase -eq "TOOL_RUNNING" -or $state.ActivePhase -eq "THINKING")
  }

  if ($snap.PSObject.Properties["keepalive"] -and $snap.keepalive) {
    $state.KeepaliveOn = [bool]$snap.keepalive.enabled
    $state.KeepaliveUsed = if ($null -ne $snap.keepalive.usedCount) { [int]$snap.keepalive.usedCount } else { 0 }
    $m = if ($null -ne $snap.keepalive.maxCount) { [int]$snap.keepalive.maxCount } else { 1 }
    $state.KeepaliveMax = [Math]::Max(1, [Math]::Min(20, $m))
  }

  $winTok = if ($snap.PSObject.Properties["windowTokens"] -and [int]$snap.windowTokens -gt 0) { [int]$snap.windowTokens } else { 200000 }
  $state.WindowTokens = $winTok

  if ($snap.PSObject.Properties["hasUsage"] -and [bool]$snap.hasUsage) {
    $state.HasUsage = $true
    $state.ContextTokens = [Math]::Max(0, [int]$snap.contextTokens)
    $state.ContextPct = [Math]::Max(0, [Math]::Min(100, [int]$snap.contextPct))
    $wm = if ($snap.watermark) { ([string]$snap.watermark).ToLowerInvariant() } else { "ok" }
    $state.Watermark = if ($wm -eq "critical" -or $wm -eq "warn") { $wm } else { "ok" }
    $ttlMax = if ($snap.PSObject.Properties["ttlMaxSec"] -and [int]$snap.ttlMaxSec -ge 30) { [int]$snap.ttlMaxSec } else { 300 }
    $state.TtlMax = $ttlMax
    if ($snap.PSObject.Properties["ttlRemainingSec"] -and $null -ne $snap.ttlRemainingSec -and [int]$snap.ttlRemainingSec -ge 0) {
      $state.TtlRem = [int]$snap.ttlRemainingSec
      $state.TtlSyncedAt = [DateTime]::UtcNow
    } else {
      $state.TtlRem = -1
    }
  } else {
    $state.HasUsage = $false
    $state.ContextTokens = 0
    $state.ContextPct = 0
    $state.Watermark = "ok"
    $state.TtlRem = -1
  }

  if ($snap.PSObject.Properties["quota"]) {
    Apply-QuotaObject $snap.quota
  }

  # Tactile peripheral nudge when watermark escalates or keepalive fires
  $wmRank = @{ "ok" = 0; "warn" = 1; "critical" = 2 }
  if ($state.HasGaugeRendered -and (-not $state.HostHidden)) {
    if ($wmRank[$state.Watermark] -gt $wmRank[$prevWatermark]) {
      $spring.PulseNudge($(if ($state.Expanded) { 170.0 } else { 260.0 }))
    } elseif ($state.KeepaliveUsed -gt $prevKeepUsed) {
      $spring.PulseNudge($(if ($state.Expanded) { 140.0 } else { 220.0 }))
    }
  }

  Apply-VisualState $false
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.ApplyIslandSnapshotJson", [string]$_)
  }
}

function Handle-NetError {
  try {
    $state.ConsecutiveErrors++
    if ($parentPid -gt 1) {
      if (-not [AgyDartIsland.IslandWin32]::IsProcessAlive($parentPid)) {
        $state.ParentDeadStreak++
        if ($state.ParentDeadStreak -ge 2) {
          $state.CloseReason = "parent_gone"
          $window.Close()
        }
      } else {
        $state.ParentDeadStreak = 0
      }
    } elseif ($state.ConsecutiveErrors -ge 12) {
      # Companion server shut down (standalone/test mode without parent PID); exit cleanly so no orphan overlay remains
      $state.CloseReason = "net_gone"
      $window.Close()
    }
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.HandleNetError", [string]$_)
  }
}

$script:pendingPostCallbacks = @{}
$script:nextPostId = 0
$script:legacyPollGen = 0

function Handle-PostResult([int]$reqId, [string]$respText) {
  if ($reqId -le 0 -or -not $script:pendingPostCallbacks.ContainsKey($reqId)) { return }
  $entry = $script:pendingPostCallbacks[$reqId]
  $script:pendingPostCallbacks.Remove($reqId)
  $parsed = $null
  if (-not [string]::IsNullOrWhiteSpace($respText)) {
    try { $parsed = $respText | ConvertFrom-Json } catch {}
  }
  if ($entry -and $entry.Callback) {
    try {
      & $entry.Callback $parsed $entry.Context
    } catch {}
  }
}

$script:legacyStep3Cb = {
  param($kv, $ctx)
  if (-not $ctx -or $ctx.Gen -ne $script:legacyPollGen) { return }
  $winTok = if ($kv -and $kv.modelProfile -and $kv.modelProfile.windowTokens -gt 0) { [int]$kv.modelProfile.windowTokens } else { 200000 }
  $hasU = [bool]($kv -and $kv.transcriptFound -and $kv.turnsWithUsage)
  $curTok = if ($hasU -and $null -ne $kv.currentContextTokens) { [Math]::Max(0, [int]$kv.currentContextTokens) } else { 0 }
  $pctVal = if ($hasU) { [Math]::Max(0, [Math]::Min(100, [int][Math]::Round(($curTok * 100.0) / $winTok))) } else { 0 }
  $wmVal = if ($hasU -and $kv.watermark) { ([string]$kv.watermark).ToLowerInvariant() } else { "ok" }
  $ttlMaxVal = if ($kv -and $kv.cacheTtlSec) { [int]$kv.cacheTtlSec } elseif ($kv -and $kv.estimatedTtlSec) { [int]$kv.estimatedTtlSec } else { 300 }
  $ttlRemVal = if ($hasU -and $null -ne $kv.ttlRemainingSec) { [Math]::Max(0, [int][Math]::Floor([double]$kv.ttlRemainingSec)) } else { -1 }
  $kaObj = @{
    enabled   = [bool]($kv -and $kv.ttlKeepalive -and $kv.ttlKeepalive.enabled)
    usedCount = if ($kv -and $kv.ttlKeepalive -and $null -ne $kv.ttlKeepalive.usedCount) { [int]$kv.ttlKeepalive.usedCount } else { 0 }
    maxCount  = if ($kv -and $kv.ttlKeepalive -and $null -ne $kv.ttlKeepalive.maxCount) { [int]$kv.ttlKeepalive.maxCount } else { 1 }
  }
  $merged = @{
    ok                      = $true
    status                  = $ctx.Status
    autoFollow              = $state.AutoFollow
    activeConversationId    = $ctx.BestId
    activeConversationTitle = if ($ctx.BestTitle) { [string]$ctx.BestTitle } else { "" }
    activePhase             = $ctx.ActivePhase
    isBusy               = ($ctx.ActivePhase -eq "LLM_INFLIGHT" -or $ctx.ActivePhase -eq "TOOL_RUNNING" -or $ctx.ActivePhase -eq "THINKING")
    hasUsage             = $hasU
    contextTokens        = $curTok
    windowTokens         = $winTok
    contextPct           = $pctVal
    watermark            = $wmVal
    ttlRemainingSec      = $ttlRemVal
    ttlMaxSec            = [Math]::Max(30, $ttlMaxVal)
    keepalive            = $kaObj
  }
  Apply-IslandSnapshotJson ($merged | ConvertTo-Json -Compress -Depth 6)
}

$script:legacyStep2Cb = {
  param($wd, $ctx)
  if (-not $ctx -or $ctx.Gen -ne $script:legacyPollGen) { return }
  $bestId = Resolve-TargetConvId
  $bestTitle = ""
  $activePhase = "IDLE"
  if ($wd -and $state.AutoFollow) {
    $candId = ""
    $bestTs = [int64]0
    $hf = if ($wd.lastHostFocused) { $wd.lastHostFocused } elseif ($ctx.Status -and $ctx.Status.lastHostFocused) { $ctx.Status.lastHostFocused } else { $null }
    if ($hf -and $hf.conversationId) {
      $hfTs = if ($hf.ts) { [int64]$hf.ts } else { 0 }
      if ($hfTs -ge $bestTs) {
        $bestTs = $hfTs
        $candId = [string]$hf.conversationId
        if ($hf.PSObject.Properties["title"] -and $hf.title) { $bestTitle = [string]$hf.title }
      }
    }
    if ($wd.sessions) {
      foreach ($s in @($wd.sessions)) {
        if (-not $s -or $s.isSubagent -eq $true -or $s.isCliSession -eq $true -or -not $s.conversationId) { continue }
        if ($s.subphase -eq "stale_cleanup" -or $s.subphase -eq "disabled") { continue }
        $turnTs = [int64]0
        if ($s.PSObject.Properties["lastUserTurnTs"] -and $s.lastUserTurnTs -and [int64]$s.lastUserTurnTs -gt 0) {
          $turnTs = [int64]$s.lastUserTurnTs
        } elseif ($s.lastTurnSynthetic -ne $true) {
          if ($s.PSObject.Properties["startedTs"] -and $s.startedTs -and [int64]$s.startedTs -gt 0) {
            $turnTs = [int64]$s.startedTs
          } elseif ($s.PSObject.Properties["lastActivityTs"] -and $s.lastActivityTs) {
            $turnTs = [int64]$s.lastActivityTs
          }
        }
        if ($turnTs -gt $bestTs) {
          $bestTs = $turnTs
          $candId = [string]$s.conversationId
          $bestTitle = ""
          if ($s.PSObject.Properties["convTitle"] -and $s.convTitle) { $bestTitle = [string]$s.convTitle }
          elseif ($s.PSObject.Properties["workspaceLabel"] -and $s.workspaceLabel) { $bestTitle = [string]$s.workspaceLabel }
        }
      }
    }
    if ($candId) { $bestId = $candId }
  }
  if ($wd -and $wd.sessions -and $bestId) {
    foreach ($s in @($wd.sessions)) {
      if ($s -and $s.isSubagent -ne $true -and $s.conversationId -eq $bestId) {
        if ($s.phase) { $activePhase = [string]$s.phase }
        if (-not $bestTitle) {
          if ($s.PSObject.Properties["convTitle"] -and $s.convTitle) { $bestTitle = [string]$s.convTitle }
          elseif ($s.PSObject.Properties["workspaceLabel"] -and $s.workspaceLabel) { $bestTitle = [string]$s.workspaceLabel }
        }
        break
      }
    }
  }
  $ctx.BestId = $bestId
  $ctx.BestTitle = $bestTitle
  $ctx.ActivePhase = $activePhase
  $diagBody = @{ scope = "conversation" }
  if ($bestId) { $diagBody["conversationId"] = $bestId }
  Invoke-ApiPostAsync "/api/cache-diag" $diagBody $script:legacyStep3Cb $ctx
}

$script:legacyStep1Cb = {
  param($status, $ctx)
  if (-not $ctx -or $ctx.Gen -ne $script:legacyPollGen) { return }
  if (-not $status -or -not $status.ok) {
    Handle-NetError
    return
  }
  $ctx.Status = $status
  $wdBody = @{ scope = "conversation" }
  $curTarget = Resolve-TargetConvId
  if ($curTarget) { $wdBody["conversationId"] = $curTarget }
  Invoke-ApiPostAsync "/api/watchdog" $wdBody $script:legacyStep2Cb $ctx
}

function Poll-LegacyTelemetryAsync {
  if ($isDemoMode -or -not $apiBase) { return }
  $script:legacyPollGen++
  $ctx = @{
    Gen         = $script:legacyPollGen
    Status      = $null
    BestId      = ""
    BestTitle   = ""
    ActivePhase = "IDLE"
  }
  Invoke-ApiPostAsync "/api/popout" @{ action = "status" } $script:legacyStep1Cb $ctx
}

$netClient = New-Object AgyDartIsland.IslandNetClient(
  $apiBase,
  $apiToken,
  $window.Dispatcher,
  [System.Action[string]]{ param($json) Apply-IslandSnapshotJson $json },
  [System.Action]{ Poll-LegacyTelemetryAsync },
  [System.Action]{ Handle-NetError },
  [System.Action[int, string]]{ param($reqId, $respText) Handle-PostResult $reqId $respText }
)

function Invoke-ApiPostAsync([string]$route, [hashtable]$payload = @{}, [scriptblock]$onDone = $null, $cbContext = $null, [int]$timeoutMs = 2500) {
  if ($isDemoMode -or -not $apiBase -or $null -eq $netClient) {
    if ($null -ne $onDone) {
      try { & $onDone $null $cbContext } catch {}
    }
    return
  }
  $json = $payload | ConvertTo-Json -Compress -Depth 6
  if ($null -ne $onDone) {
    $script:nextPostId++
    $reqId = $script:nextPostId
    $script:pendingPostCallbacks[$reqId] = @{ Callback = $onDone; Context = $cbContext }
    $netClient.PostJsonTaggedAsync($reqId, $route, $json, $timeoutMs)
  } else {
    $netClient.PostJsonTaggedAsync(0, $route, $json, $timeoutMs)
  }
}

$script:copyTimeoutMs = 12000
$script:copyDeadlineMs = 12000
$script:clipboardWriter = $null

function Set-ClipboardTextSafe([string]$text) {
  if ([string]::IsNullOrEmpty($text)) { return $false }
  if ($null -ne $script:clipboardWriter) {
    try { return [bool](& $script:clipboardWriter $text) } catch { return $false }
  }
  for ($attempt = 0; $attempt -lt 5; $attempt++) {
    try {
      [System.Windows.Clipboard]::SetText($text)
      return $true
    } catch {
      if ($attempt -lt 4) { [System.Threading.Thread]::Sleep(10) }
    }
  }
  return $false
}

function Get-GenericCompactCommand([string]$lang) {
  if ($lang -eq "en") {
    return "/compact Preserve current task goal, user constraints, modified files, and failing checks; Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue."
  }
  return "/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。"
}

function Wrap-InlineCodePs([string]$text) {
  $s = (([string]$text) -replace '[\r\n]+', ' ').Trim()
  $maxRun = 0
  foreach ($m in [regex]::Matches($s, '`+')) {
    if ($m.Length -gt $maxRun) { $maxRun = $m.Length }
  }
  $delim = New-Object string ([char]'`'), ($maxRun + 1)
  $needsPad = $s.StartsWith('`') -or $s.EndsWith('`')
  if ($needsPad) { return "$delim $s $delim" }
  return "$delim$s$delim"
}

function Sanitize-PromptPlainTextPs([string]$text) {
  $clean = (([string]$text) -replace '[\r\n]+', ' ').Trim()
  if (-not $clean) { return "" }
  if ($clean -match '`{3,}') { return (Wrap-InlineCodePs $clean) }
  return $clean
}

function Build-CompatPromptFromAnchors($a, [bool]$isZh) {
  $lines = New-Object System.Collections.Generic.List[string]
  if ($isZh) {
    $lines.Add("请基于以下最新事实锚点，用简洁精炼的中文交接当前会话现场与下一步计划：")
  } else {
    $lines.Add("Please hand off this session concisely using the verified anchors below:")
  }
  if ($a.PSObject.Properties["conversationId"] -and -not [string]::IsNullOrWhiteSpace([string]$a.conversationId)) {
    $v = Wrap-InlineCodePs ([string]$a.conversationId)
    $lines.Add($(if ($isZh) { "- 会话 ID：$v" } else { "- Conversation: $v" }))
  }
  if ($a.PSObject.Properties["workspace"] -and -not [string]::IsNullOrWhiteSpace([string]$a.workspace)) {
    $v = Wrap-InlineCodePs ([string]$a.workspace)
    $lines.Add($(if ($isZh) { "- 工作区：$v" } else { "- Workspace: $v" }))
  }
  if ($a.PSObject.Properties["branch"] -and -not [string]::IsNullOrWhiteSpace([string]$a.branch)) {
    $v = Wrap-InlineCodePs ([string]$a.branch)
    $lines.Add($(if ($isZh) { "- Git 分支：$v" } else { "- Git Branch: $v" }))
  }
  $hasGit = (
    ($a.PSObject.Properties["sampledAt"] -and -not [string]::IsNullOrWhiteSpace([string]$a.sampledAt)) -or
    ($a.PSObject.Properties["gitHeadStatus"] -and -not [string]::IsNullOrWhiteSpace([string]$a.gitHeadStatus)) -or
    ($a.PSObject.Properties["gitHead"] -and -not [string]::IsNullOrWhiteSpace([string]$a.gitHead)) -or
    ($a.PSObject.Properties["gitDirtyEntries"] -and ($null -ne $a.gitDirtyEntries))
  )
  if ($hasGit) {
    $statusStr = if ($a.PSObject.Properties["gitHeadStatus"] -and $null -ne $a.gitHeadStatus) { ([string]$a.gitHeadStatus).Trim() } else { "" }
    $headStr = if ($a.PSObject.Properties["gitHead"] -and $null -ne $a.gitHead) { ([string]$a.gitHead).Trim() } else { "" }
    $headDisp = if ($statusStr -eq "commit" -and $headStr) {
      Wrap-InlineCodePs $headStr
    } elseif ($statusStr -eq "unborn") {
      if ($isZh) { "尚无提交" } else { "No commits yet" }
    } elseif (-not $statusStr -and $headStr) {
      Wrap-InlineCodePs $headStr
    } else {
      if ($isZh) { "未知" } else { "Unknown" }
    }
    $dirtyDisp = if ($isZh) { "未知" } else { "Unknown" }
    if ($a.PSObject.Properties["gitDirtyEntries"] -and ($null -ne $a.gitDirtyEntries) -and ($a.gitDirtyEntries -is [ValueType]) -and (-not ($a.gitDirtyEntries -is [bool]))) {
      try {
        $dv = [double]$a.gitDirtyEntries
        if (-not [double]::IsNaN($dv) -and -not [double]::IsInfinity($dv) -and $dv -ge 0) {
          $dirtyDisp = Wrap-InlineCodePs ([string][int64][Math]::Floor($dv))
        }
      } catch {}
    }
    if ($isZh) {
      $lines.Add("- Git HEAD：$headDisp（脏条目：$dirtyDisp）")
    } else {
      $lines.Add("- Git HEAD: $headDisp (dirty: $dirtyDisp)")
    }
  }
  if ($a.PSObject.Properties["nextTasks"] -and $a.nextTasks -and @($a.nextTasks).Count -gt 0) {
    $cleanTasks = @($a.nextTasks | ForEach-Object { Sanitize-PromptPlainTextPs ([string]$_) } | Where-Object { $_ })
    if ($cleanTasks.Count -gt 0) {
      $joined = $cleanTasks -join $(if ($isZh) { "；" } else { "; " })
      $lines.Add($(if ($isZh) { "- 待办任务：$joined" } else { "- Next Tasks: $joined" }))
    }
  }
  if ($a.PSObject.Properties["modifiedFiles"] -and $a.modifiedFiles -and @($a.modifiedFiles).Count -gt 0) {
    $cleanFiles = @($a.modifiedFiles | ForEach-Object { ([string]$_).Trim() } | Where-Object { $_ } | ForEach-Object { Wrap-InlineCodePs $_ })
    if ($cleanFiles.Count -gt 0) {
      $fList = $cleanFiles -join ", "
      $lines.Add($(if ($isZh) { "- 涉及文件：$fList" } else { "- Modified Files: $fList" }))
    }
  }
  return ($lines -join "`n")
}

function Resolve-PromptFromHandoff($snap, [string]$expectedCid, [string]$lang) {
  if (-not $snap) { return @{ Status = "invalid"; Text = "" } }
  if ($snap.PSObject.Properties["ok"] -and $snap.ok -eq $false) { return @{ Status = "invalid"; Text = "" } }
  $scopeStr = if ($snap.PSObject.Properties["scope"] -and $null -ne $snap.scope) { ([string]$snap.scope).Trim() } else { "" }
  $topCid = if ($snap.PSObject.Properties["conversationId"] -and $null -ne $snap.conversationId) { ([string]$snap.conversationId).Trim() } else { "" }
  if ($scopeStr -ne "conversation" -or [string]::IsNullOrEmpty($expectedCid) -or $topCid -ne $expectedCid) {
    return @{ Status = "invalid"; Text = "" }
  }
  $topConf = [bool]($snap.PSObject.Properties["confirmedConversation"] -and $snap.confirmedConversation -eq $true)
  $anchors = if ($snap.PSObject.Properties["anchors"]) { $snap.anchors } else { $null }
  $anchorConf = [bool]($anchors -and $anchors.PSObject.Properties["confirmed"] -and $anchors.confirmed -eq $true)
  if (-not $topConf -or -not $anchorConf) {
    return @{ Status = "unconfirmed"; Text = "" }
  }
  $langKey = if ($lang -eq "en") { "en" } else { "zh" }
  if ($snap.PSObject.Properties["handoffPrompt"]) {
    $hp = $snap.handoffPrompt
    if ($null -eq $hp -or -not $hp.PSObject.Properties[$langKey]) {
      return @{ Status = "invalid"; Text = "" }
    }
    $rawVal = $hp.$langKey
    if ($null -eq $rawVal -or -not ($rawVal -is [string]) -or [string]::IsNullOrWhiteSpace($rawVal)) {
      return @{ Status = "invalid"; Text = "" }
    }
    return @{ Status = "server"; Text = [string]$rawVal }
  }
  $compat = Build-CompatPromptFromAnchors $anchors ($langKey -eq "zh")
  return @{ Status = "compat"; Text = $compat }
}

function Build-PromptFromHandoff($snap) {
  if (-not $snap) { return "" }
  $langKey = if ($state.Lang -eq "en") { "en" } else { "zh" }
  if ($snap.PSObject.Properties["handoffPrompt"]) {
    $topConf = [bool]($snap.PSObject.Properties["confirmedConversation"] -and $snap.confirmedConversation -eq $true)
    $a = if ($snap.PSObject.Properties["anchors"]) { $snap.anchors } else { $null }
    $aConf = [bool]($a -and $a.PSObject.Properties["confirmed"] -and $a.confirmed -eq $true)
    if (-not $topConf -or -not $aConf) { return "" }
    $hp = $snap.handoffPrompt
    if ($hp -and $hp.PSObject.Properties[$langKey] -and ($hp.$langKey -is [string]) -and -not [string]::IsNullOrWhiteSpace($hp.$langKey)) {
      return [string]$hp.$langKey
    }
    return ""
  }
  $a = if ($snap.PSObject.Properties["anchors"]) { $snap.anchors } else { $null }
  if (-not $a -or $a.confirmed -ne $true) { return "" }
  return (Build-CompatPromptFromAnchors $a ($langKey -eq "zh"))
}

$script:copyDeadlineTimer = New-Object System.Windows.Threading.DispatcherTimer
$script:copyDeadlineTimer.Interval = [TimeSpan]::FromMilliseconds($script:copyDeadlineMs)
$script:copyDeadlineTimer.Add_Tick({
  try {
    $script:copyDeadlineTimer.Stop()
    if ($state.Closed -or -not $state.CopyPending) { return }
    $btnKey = $state.CopyPendingBtn
    $fallback = $state.CopyCompactFallback
    $state.CopyPending = $false
    $state.CopyOpSeq++
    $state.CopyPendingBtn = ""
    $state.CopyPendingConvId = ""
    $state.CopyPendingLang = ""
    $state.CopyPendingEpoch = [int64]0
    $state.CopyCompactFallback = ""
    if ($btnKey -eq "CopyCompactBtn") {
      $wrote = Set-ClipboardTextSafe $fallback
      Flash-ButtonText $btnKey (Get-Text $(if ($wrote) { "copiedGeneric" } else { "copyClipErr" }))
    } elseif ($btnKey) {
      Flash-ButtonText $btnKey (Get-Text "copyTimeout")
    }
    Schedule-CollapseIfPointerOutside
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.CopyDeadlineTimer", [string]$_)
  }
})

function Reset-CopyStateOnContextChange([bool]$isClose = $false) {
  $state.CopyTargetEpoch++
  $state.CopyOpSeq++
  $wasPending = [bool]$state.CopyPending
  $state.CopyPending = $false
  $state.CopyPendingBtn = ""
  $state.CopyPendingConvId = ""
  $state.CopyPendingLang = ""
  $state.CopyPendingEpoch = [int64]0
  $state.CopyCompactFallback = ""
  if ($script:copyDeadlineTimer) { $script:copyDeadlineTimer.Stop() }
  if ($btnFeedbackTimer) { $btnFeedbackTimer.Stop() }
  if (-not $isClose) {
    Restore-CopyButtonLabels
    if ($wasPending) {
      Schedule-CollapseIfPointerOutside
    }
  }
}

function Test-PointerInsideShell {
  try {
    if ($state.HostHidden -or (-not $window.IsVisible)) { return $false }
    $pt = [System.Windows.Forms.Cursor]::Position
    $local = $el["IslandShell"].PointFromScreen((New-Object System.Windows.Point($pt.X, $pt.Y)))
    return $spring.IsLocalPointInside($local.X, $local.Y, 8.0)
  } catch {
    return [bool]$el["IslandShell"].IsMouseOver
  }
}

# Fast outside-pointer guard: runs ONLY while expanded & unlocked (0% idle CPU when collapsed)
$expandedGuardTimer = New-Object System.Windows.Threading.DispatcherTimer
$expandedGuardTimer.Interval = [TimeSpan]::FromMilliseconds(120)
$expandedGuardTimer.Add_Tick({
  try {
    if (-not $state.Expanded -or $state.LockedOpen) {
      $expandedGuardTimer.Stop()
      return
    }
    Schedule-CollapseIfPointerOutside
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.ExpandedGuardTimer", [string]$_)
  }
})

function Schedule-CollapseIfPointerOutside {
  if (-not $state.Expanded -or $state.LockedOpen -or $state.ContextOpen -or $state.CopyPending) { return }
  if ([DateTime]::UtcNow -lt $state.FocusHoldUntil) { return }
  if (-not (Test-PointerInsideShell)) {
    if (-not $collapseTimer.IsEnabled) {
      $collapseTimer.Start()
    }
  }
}

function Set-IslandExpanded([bool]$expand) {
  if ($expand -and $state.PillOnly -and -not $state.LockedOpen) { return }
  if ($state.Expanded -eq $expand) { return }
  $state.Expanded = $expand
  $state.Peeking = $false
  if (-not $expand) {
    $state.FocusHoldUntil = [DateTime]::MinValue
    $collapseTimer.Stop()
    $expandedGuardTimer.Stop()
  } else {
    if (-not $state.LockedOpen) {
      $expandedGuardTimer.Start()
    }
  }
  if ($expand) {
    if ($state.ExpandedDirty) {
      Apply-VisualState $true
    } else {
      Update-TtlVisuals $true
    }
    Recalibrate-CardHeight $true
  }
  $spring.SetExpanded($expand)
}

# Two-stage hover: 0ms instant Peek anticipation -> 115ms intent confirmation -> full spring expand
$expandTimer = New-Object System.Windows.Threading.DispatcherTimer
$expandTimer.Interval = [TimeSpan]::FromMilliseconds(115)
$expandTimer.Add_Tick({
  try {
    $expandTimer.Stop()
    if ((Test-PointerInsideShell) -and -not $state.PillOnly) {
      Set-IslandExpanded $true
    } elseif ($state.Peeking -and -not $state.Expanded) {
      $state.Peeking = $false
      $spring.SetPeek($false)
    }
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.ExpandTimer", [string]$_)
  }
})

$collapseTimer = New-Object System.Windows.Threading.DispatcherTimer
$collapseTimer.Interval = [TimeSpan]::FromMilliseconds(260)
$collapseTimer.Add_Tick({
  try {
    $collapseTimer.Stop()
    if (-not $state.LockedOpen -and -not $state.ContextOpen -and -not $state.CopyPending -and -not (Test-PointerInsideShell)) {
      Set-IslandExpanded $false
    }
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.CollapseTimer", [string]$_)
  }
})

$el["IslandShell"].Add_MouseEnter({
  $collapseTimer.Stop()
  $state.FocusHoldUntil = [DateTime]::MinValue
  if (-not $state.Expanded -and -not $state.PillOnly) {
    $state.Peeking = $true
    $spring.SetPeek($true)
    $expandTimer.Stop()
    $expandTimer.Start()
  }
})

$el["IslandShell"].Add_MouseLeave({
  $expandTimer.Stop()
  if (-not $state.Expanded -and $state.Peeking) {
    $state.Peeking = $false
    $spring.SetPeek($false)
  }
  if ($state.Expanded -and -not $state.LockedOpen -and -not $state.ContextOpen -and -not $state.CopyPending) {
    $collapseTimer.Stop()
    $collapseTimer.Start()
  }
})

$window.Add_Deactivated({
  $expandTimer.Stop()
  if (-not $state.Expanded -and $state.Peeking) {
    $state.Peeking = $false
    $spring.SetPeek($false)
  }
  Schedule-CollapseIfPointerOutside
})

$window.Add_SourceInitialized({
  [AgyDartIsland.IslandWin32]::AttachWindow($window)
})

$el["IslandShell"].Add_MouseLeftButtonDown({
  param($sender, $e)
  if ($e.Handled) { return }
  if ($e.ClickCount -eq 2) {
    $e.Handled = $true
    $expandTimer.Stop()
    $collapseTimer.Stop()
    $state.LockedOpen = -not $state.LockedOpen
    if ($state.LockedOpen) {
      $state.PillOnly = $false
      $expandedGuardTimer.Stop()
      Set-IslandExpanded $true
    } else {
      $expandedGuardTimer.Start()
      Schedule-CollapseIfPointerOutside
    }
    Apply-VisualState $false
    return
  }
  $startL = $window.Left
  $startT = $window.Top
  if ($expandTimer) { $expandTimer.Stop() }
  if ($collapseTimer) { $collapseTimer.Stop() }
  if (-not $state.Expanded -and $state.Peeking) {
    $state.Peeking = $false
    $spring.SetPeek($false)
  }
  $spring.CancelWindowSnap()
  $state.IsDragging = $true
  try { $window.DragMove() } catch {} finally { $state.IsDragging = $false }
  Sync-HostVisibility $false
  $moved = ([Math]::Abs($window.Left - $startL) -gt 3) -or ([Math]::Abs($window.Top - $startT) -gt 3)
  if ($moved) {
    Try-MagneticEdgeSnap
  }
  if (-not $moved -and -not $state.Expanded) {
    $state.PillOnly = $false
    Set-IslandExpanded $true
  } elseif ($state.Expanded) {
    Schedule-CollapseIfPointerOutside
  }
})

$el["AutoFollowBtn"].Add_Click({
  $prevTarget = Resolve-TargetConvId
  if ($state.AutoFollow) {
    $state.AutoFollow = $false
    $state.LockedConvId = if (Test-ValidTargetConvId $state.ActiveConvId) { $state.ActiveConvId.Trim() } else { "" }
  } else {
    $state.AutoFollow = $true
    $state.LockedConvId = ""
  }
  if ((Resolve-TargetConvId) -ne $prevTarget) {
    Reset-CopyStateOnContextChange
  }
  Apply-VisualState $false
  if (-not $isDemoMode) {
    $netClient.UpdateStreamTarget($state.AutoFollow, $state.LockedConvId)
  }
})

$el["KeepaliveToggleBtn"].Add_Click({
  $nextEnabled = -not $state.KeepaliveOn
  $state.KeepaliveOn = $nextEnabled
  Apply-VisualState $false
  $body = @{ action = "setTtlKeepalive"; enabled = $nextEnabled }
  $cid = Resolve-TargetConvId
  if ($cid) { $body["conversationId"] = $cid }
  Invoke-ApiPostAsync "/api/watchdog/action" $body
})

$el["KeepaliveMinusBtn"].Add_Click({
  if ($state.KeepaliveMax -gt 1) {
    $state.KeepaliveMax--
    $state.KeepaliveOn = $true
    Apply-VisualState $false
    $body = @{ action = "setTtlKeepalive"; maxCount = $state.KeepaliveMax }
    $cid = Resolve-TargetConvId
    if ($cid) { $body["conversationId"] = $cid }
    Invoke-ApiPostAsync "/api/watchdog/action" $body
  }
})

$el["KeepalivePlusBtn"].Add_Click({
  if ($state.KeepaliveMax -lt 20) {
    $state.KeepaliveMax++
    $state.KeepaliveOn = $true
    Apply-VisualState $false
    $body = @{ action = "setTtlKeepalive"; maxCount = $state.KeepaliveMax }
    $cid = Resolve-TargetConvId
    if ($cid) { $body["conversationId"] = $cid }
    Invoke-ApiPostAsync "/api/watchdog/action" $body
  }
})

$el["QuotaToggleBtn"].Add_Click({
  Set-IslandShowQuota (-not $state.ShowQuota) $true
})

$el["HostOnlyBtn"].Add_Click({
  Set-IslandHostOnly (-not $state.HostOnly) $true
})

$el["LockExpandBtn"].Add_Click({
  $state.LockedOpen = -not $state.LockedOpen
  if ($state.LockedOpen) {
    $state.PillOnly = $false
    $expandedGuardTimer.Stop()
  } else {
    if ($state.Expanded) { $expandedGuardTimer.Start() }
    Schedule-CollapseIfPointerOutside
  }
  Apply-VisualState $false
})

$paletteMenuDefs = @(
  @{ Id = "macaron"; Zh = "马卡龙";      En = "Macaron";       Fill = "#FFC900"; Stroke = "#141414" }
  @{ Id = "sakura";  Zh = "樱花粉雪";    En = "Sakura Snow";   Fill = "#FF8FAB"; Stroke = "#733146" }
  @{ Id = "unit00";  Zh = "零号机";      En = "Unit-00";       Fill = "#66BDF2"; Stroke = "#246EA8" }
  @{ Id = "kairos";  Zh = "凯罗斯 BL4";  En = "Kairos (BL4)";  Fill = "#FFB900"; Stroke = "#07090D" }
  @{ Id = "pandora"; Zh = "潘多拉 BL2";  En = "Pandora (BL2)"; Fill = "#FFCC00"; Stroke = "#141414" }
  @{ Id = "echo3";   Zh = "ECHO-3 全息"; En = "ECHO-3 (BL3)";  Fill = "#11CCCF"; Stroke = "#0E0B26" }
  @{ Id = "candy";   Zh = "糖果弹窗";    En = "Candy Window";  Fill = "#98F5FF"; Stroke = "#141414" }
  @{ Id = "classic"; Zh = "经典";        En = "Classic";       Fill = "#2563EB"; Stroke = "#64748B" }
)
$modeMenuDefs = @(
  @{ Id = "light"; Zh = "浅色 (Light)"; En = "Light" }
  @{ Id = "mocha"; Zh = "深色 (Mocha)"; En = "Dark (Mocha)" }
)

function Select-IslandPalette([string]$paletteId) {
  $cur = $themes[$state.ThemeKey]
  $mode = if ($cur -and $cur.Theme -eq "mocha") { "mocha" } else { "light" }
  $nextKey = "$paletteId`:$mode"
  if (-not $themes.Contains($nextKey)) { return }
  $state.ThemeKey = $nextKey
  Apply-VisualState $false
  Invoke-ApiPostAsync "/api/popout" @{ action = "setTheme"; theme = $mode; palette = $paletteId }
}

function Select-IslandMode([string]$modeId) {
  $safeMode = if ($modeId -eq "mocha") { "mocha" } else { "light" }
  $cur = $themes[$state.ThemeKey]
  $pal = if ($cur -and $cur.Palette) { [string]$cur.Palette } else { "macaron" }
  $nextKey = "$pal`:$safeMode"
  if (-not $themes.Contains($nextKey)) { return }
  $state.ThemeKey = $nextKey
  Apply-VisualState $false
  Invoke-ApiPostAsync "/api/popout" @{ action = "setTheme"; theme = $safeMode; palette = $pal }
}

$script:themePaletteItems = @()
$script:themeModeItems = @()

function Populate-ThemeMenuContainer($container) {
  foreach ($p in $paletteMenuDefs) {
    $mi = New-Object System.Windows.Controls.MenuItem
    $mi.IsCheckable = $true
    $mi.Tag = [string]$p.Id
    $sp = New-Object System.Windows.Controls.StackPanel
    $sp.Orientation = [System.Windows.Controls.Orientation]::Horizontal
    $dot = New-Object System.Windows.Shapes.Ellipse
    $dot.Width = 9
    $dot.Height = 9
    $dot.Fill = Get-CachedBrush $p.Fill
    $dot.Stroke = Get-CachedBrush $p.Stroke
    $dot.StrokeThickness = 1.4
    $dot.Margin = New-Object System.Windows.Thickness(0, 0, 7, 0)
    $dot.VerticalAlignment = [System.Windows.VerticalAlignment]::Center
    $tb = New-Object System.Windows.Controls.TextBlock
    $tb.Text = $p.Zh
    $tb.VerticalAlignment = [System.Windows.VerticalAlignment]::Center
    [void]$sp.Children.Add($dot)
    [void]$sp.Children.Add($tb)
    $mi.Header = $sp
    $mi.Add_Click({
      param($sender, $e)
      Select-IslandPalette ([string]$sender.Tag)
    })
    [void]$container.Items.Add($mi)
    $script:themePaletteItems += @{ MenuItem = $mi; Label = $tb; Def = $p }
  }
  [void]$container.Items.Add((New-Object System.Windows.Controls.Separator))
  foreach ($m in $modeMenuDefs) {
    $mi = New-Object System.Windows.Controls.MenuItem
    $mi.IsCheckable = $true
    $mi.Tag = [string]$m.Id
    $mi.Header = $m.Zh
    $mi.Add_Click({
      param($sender, $e)
      Select-IslandMode ([string]$sender.Tag)
    })
    [void]$container.Items.Add($mi)
    $script:themeModeItems += @{ MenuItem = $mi; Def = $m }
  }
}

function Sync-ThemeMenus {
  $cur = $themes[$state.ThemeKey]
  $curPal = if ($cur) { [string]$cur.Palette } else { "macaron" }
  $curMode = if ($cur) { [string]$cur.Theme } else { "light" }
  $isZh = ($state.Lang -ne "en")
  foreach ($entry in $script:themePaletteItems) {
    $entry.MenuItem.IsChecked = ($entry.Def.Id -eq $curPal)
    $entry.Label.Text = if ($isZh) { $entry.Def.Zh } else { $entry.Def.En }
  }
  foreach ($entry in $script:themeModeItems) {
    $entry.MenuItem.IsChecked = ($entry.Def.Id -eq $curMode)
    $entry.MenuItem.Header = if ($isZh) { $entry.Def.Zh } else { $entry.Def.En }
  }
  if ($script:miThemeSub) {
    $script:miThemeSub.Header = if ($isZh) { "切换配色与明暗" } else { "Palette & Theme" }
  }
}

# Dropdown menu anchored to ThemeBtn (7 palettes + Light/Mocha mode, 1-click pick)
$themeMenu = New-Object System.Windows.Controls.ContextMenu
$themeMenu.FontFamily = New-Object System.Windows.Media.FontFamily("Source Han Sans CN")
$themeMenu.PlacementTarget = $el["ThemeBtn"]
$themeMenu.Placement = [System.Windows.Controls.Primitives.PlacementMode]::Bottom
$themeMenu.VerticalOffset = 4
Populate-ThemeMenuContainer $themeMenu
$themeMenu.Add_Opened({
  Sync-ThemeMenus
  $state.ContextOpen = $true
  $collapseTimer.Stop()
  $hostHideTimer.Stop()
  [AgyDartIsland.IslandWin32]::SetAllowActivation($true)
})
$themeMenu.Add_Closed({
  $state.ContextOpen = $false
  [AgyDartIsland.IslandWin32]::SetAllowActivation($false)
  Schedule-CollapseIfPointerOutside
  Sync-HostVisibility $false
})

$el["ThemeBtn"].Add_Click({
  if ($themeMenu.IsOpen) {
    $themeMenu.IsOpen = $false
    return
  }
  Sync-ThemeMenus
  $themeMenu.PlacementTarget = $el["ThemeBtn"]
  $themeMenu.IsOpen = $true
})

$el["RefreshBtn"].Add_Click({
  if (-not $isDemoMode) {
    $netClient.FetchSnapshotNowAsync()
    if ($state.ShowQuota -and $state.QuotaAvailable) {
      Request-QuotaRefreshAsync
    }
  }
  $spring.PulseNudge(120.0)
})

$el["QuotaRow"].Add_MouseLeftButtonDown({
  param($s, $e)
  $e.Handled = $true
  if (-not $isDemoMode) {
    Request-QuotaRefreshAsync
  }
  $spring.PulseNudge(90.0)
})

function Invoke-CopyAction([string]$btnKey) {
  if ($state.Closed) { return }
  $lang = if ($state.Lang -eq "en") { "en" } else { "zh" }
  $fallbackCmd = Get-GenericCompactCommand $lang

  if ($isDemoMode) {
    if ($state.CopyPending) { Reset-CopyStateOnContextChange }
    $demoText = if ($btnKey -eq "CopyPromptBtn") {
      "[agy-dart] Handoff Prompt Demo"
    } elseif ($btnKey -eq "CopyBriefBtn") {
      "[agy-dart] Live Brief Demo"
    } else {
      $fallbackCmd
    }
    $wrote = Set-ClipboardTextSafe $demoText
    Flash-ButtonText $btnKey (Get-Text $(if ($wrote) { "copied" } else { "copyClipErr" }))
    return
  }

  $cid = Resolve-TargetConvId
  if ($state.CopyPending -and
      $state.CopyPendingBtn -eq $btnKey -and
      $state.CopyPendingConvId -eq $cid -and
      $state.CopyPendingLang -eq $lang -and
      $state.CopyPendingEpoch -eq $state.CopyTargetEpoch) {
    return
  }

  if (-not $cid) {
    if ($state.CopyPending) {
      $state.CopyPending = $false
      $state.CopyPendingBtn = ""
      $state.CopyPendingConvId = ""
      $state.CopyPendingLang = ""
      $state.CopyPendingEpoch = [int64]0
      $state.CopyCompactFallback = ""
      if ($script:copyDeadlineTimer) { $script:copyDeadlineTimer.Stop() }
    }
    $state.CopyOpSeq++
    if ($btnKey -eq "CopyCompactBtn") {
      $wrote = Set-ClipboardTextSafe $fallbackCmd
      Flash-ButtonText $btnKey (Get-Text $(if ($wrote) { "copiedGeneric" } else { "copyClipErr" }))
    } else {
      Flash-ButtonText $btnKey (Get-Text "copyFail")
    }
    Schedule-CollapseIfPointerOutside
    return
  }

  if (-not $apiBase -or $null -eq $netClient) {
    if ($state.CopyPending) {
      $state.CopyPending = $false
      if ($script:copyDeadlineTimer) { $script:copyDeadlineTimer.Stop() }
    }
    $state.CopyOpSeq++
    if ($btnKey -eq "CopyCompactBtn") {
      $wrote = Set-ClipboardTextSafe $fallbackCmd
      Flash-ButtonText $btnKey (Get-Text $(if ($wrote) { "copiedGeneric" } else { "copyClipErr" }))
    } else {
      Flash-ButtonText $btnKey (Get-Text "copyErr")
    }
    Schedule-CollapseIfPointerOutside
    return
  }

  $state.CopyOpSeq++
  $opSeq = $state.CopyOpSeq
  $opEpoch = $state.CopyTargetEpoch
  $state.CopyPending = $true
  $state.CopyPendingBtn = $btnKey
  $state.CopyPendingConvId = $cid
  $state.CopyPendingLang = $lang
  $state.CopyPendingEpoch = $opEpoch
  $state.CopyCompactFallback = if ($btnKey -eq "CopyCompactBtn") { $fallbackCmd } else { "" }

  if ($collapseTimer) { $collapseTimer.Stop() }
  Flash-ButtonText $btnKey (Get-Text "copyBusy") $true
  $script:copyDeadlineTimer.Stop()
  $script:copyDeadlineTimer.Interval = [TimeSpan]::FromMilliseconds([Math]::Max(250, [int]$script:copyDeadlineMs))
  $script:copyDeadlineTimer.Start()

  if ($btnKey -eq "CopyPromptBtn") {
    $body = @{ scope = "conversation"; mode = "agent"; includeHandoffPrompt = $true; conversationId = $cid; conversationConfirmed = $true; forCopy = $true }
  } elseif ($btnKey -eq "CopyBriefBtn") {
    $body = @{ scope = "conversation"; mode = "full"; conversationId = $cid; conversationConfirmed = $true; forCopy = $true }
  } else {
    $body = @{ scope = "conversation"; mode = "agent"; conversationId = $cid; conversationConfirmed = $true; forCopy = $true }
  }

  $ctxObj = @{
    BtnKey   = $btnKey
    OpSeq    = $opSeq
    Epoch    = $opEpoch
    ConvId   = $cid
    Lang     = $lang
    Fallback = $fallbackCmd
  }

  Invoke-ApiPostAsync "/api/handoff" $body {
    param($snap, $cbCtx)
    if ($state.Closed -or -not $state.CopyPending -or -not $cbCtx) { return }
    $curLang = if ($state.Lang -eq "en") { "en" } else { "zh" }
    if ($cbCtx.OpSeq -ne $state.CopyOpSeq -or
        $cbCtx.Epoch -ne $state.CopyTargetEpoch -or
        $curLang -ne $cbCtx.Lang -or
        (Resolve-TargetConvId) -ne $cbCtx.ConvId) {
      return
    }
    $state.CopyPending = $false
    $state.CopyPendingBtn = ""
    $state.CopyPendingConvId = ""
    $state.CopyPendingLang = ""
    $state.CopyPendingEpoch = [int64]0
    $state.CopyCompactFallback = ""
    if ($script:copyDeadlineTimer) { $script:copyDeadlineTimer.Stop() }

    $bKey = [string]$cbCtx.BtnKey
    if ($bKey -eq "CopyPromptBtn") {
      if (-not $snap) {
        Flash-ButtonText $bKey (Get-Text "copyErr")
        Schedule-CollapseIfPointerOutside
        return
      }
      $pr = Resolve-PromptFromHandoff $snap ([string]$cbCtx.ConvId) ([string]$cbCtx.Lang)
      if ($pr.Status -eq "server" -and $pr.Text) {
        $wrote = Set-ClipboardTextSafe ([string]$pr.Text)
        Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copied" } else { "copyClipErr" }))
      } elseif ($pr.Status -eq "compat" -and $pr.Text) {
        $wrote = Set-ClipboardTextSafe ([string]$pr.Text)
        Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copiedCompat" } else { "copyClipErr" }))
      } elseif ($pr.Status -eq "unconfirmed") {
        Flash-ButtonText $bKey (Get-Text "copyFail")
      } else {
        Flash-ButtonText $bKey (Get-Text "copyErr")
      }
      Schedule-CollapseIfPointerOutside
      return
    }

    if ($bKey -eq "CopyBriefBtn") {
      if (-not $snap -or ($snap.PSObject.Properties["ok"] -and $snap.ok -eq $false)) {
        Flash-ButtonText $bKey (Get-Text "copyErr")
        Schedule-CollapseIfPointerOutside
        return
      }
      $scopeStr = if ($snap.PSObject.Properties["scope"] -and $null -ne $snap.scope) { ([string]$snap.scope).Trim() } else { "" }
      $topCid = if ($snap.PSObject.Properties["conversationId"] -and $null -ne $snap.conversationId) { ([string]$snap.conversationId).Trim() } else { "" }
      $md = if ($snap.PSObject.Properties["markdown"] -and ($snap.markdown -is [string])) { [string]$snap.markdown } else { "" }
      if ($scopeStr -ne "conversation" -or $topCid -ne [string]$cbCtx.ConvId -or [string]::IsNullOrWhiteSpace($md)) {
        Flash-ButtonText $bKey (Get-Text "copyErr")
        Schedule-CollapseIfPointerOutside
        return
      }
      $wrote = Set-ClipboardTextSafe $md
      Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copied" } else { "copyClipErr" }))
      Schedule-CollapseIfPointerOutside
      return
    }

    if ($bKey -eq "CopyCompactBtn") {
      if (-not $snap -or ($snap.PSObject.Properties["ok"] -and $snap.ok -eq $false)) {
        $wrote = Set-ClipboardTextSafe ([string]$cbCtx.Fallback)
        Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copiedGeneric" } else { "copyClipErr" }))
        Schedule-CollapseIfPointerOutside
        return
      }
      $scopeStr = if ($snap.PSObject.Properties["scope"] -and $null -ne $snap.scope) { ([string]$snap.scope).Trim() } else { "" }
      $topCid = if ($snap.PSObject.Properties["conversationId"] -and $null -ne $snap.conversationId) { ([string]$snap.conversationId).Trim() } else { "" }
      if ($scopeStr -ne "conversation" -or $topCid -ne [string]$cbCtx.ConvId) {
        Flash-ButtonText $bKey (Get-Text "copyErr")
        Schedule-CollapseIfPointerOutside
        return
      }
      $langKey = [string]$cbCtx.Lang
      $cmd = ""
      if ($snap.PSObject.Properties["compactCommand"] -and $snap.compactCommand) {
        if ($snap.compactCommand.PSObject.Properties[$langKey] -and ($snap.compactCommand.$langKey -is [string]) -and -not [string]::IsNullOrWhiteSpace($snap.compactCommand.$langKey)) {
          $cmd = [string]$snap.compactCommand.$langKey
        } elseif ($snap.compactCommand.PSObject.Properties["zh"] -and ($snap.compactCommand.zh -is [string]) -and -not [string]::IsNullOrWhiteSpace($snap.compactCommand.zh)) {
          $cmd = [string]$snap.compactCommand.zh
        } elseif ($snap.compactCommand.PSObject.Properties["en"] -and ($snap.compactCommand.en -is [string]) -and -not [string]::IsNullOrWhiteSpace($snap.compactCommand.en)) {
          $cmd = [string]$snap.compactCommand.en
        }
      }
      if ($cmd) {
        $wrote = Set-ClipboardTextSafe $cmd
        Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copied" } else { "copyClipErr" }))
      } else {
        $wrote = Set-ClipboardTextSafe ([string]$cbCtx.Fallback)
        Flash-ButtonText $bKey (Get-Text $(if ($wrote) { "copiedGeneric" } else { "copyClipErr" }))
      }
      Schedule-CollapseIfPointerOutside
      return
    }
  } $ctxObj ([int]$script:copyTimeoutMs)
}

$el["CopyPromptBtn"].Add_Click({ Invoke-CopyAction "CopyPromptBtn" })
$el["CopyBriefBtn"].Add_Click({ Invoke-CopyAction "CopyBriefBtn" })
$el["CopyCompactBtn"].Add_Click({ Invoke-CopyAction "CopyCompactBtn" })

$el["CloseBtn"].Add_Click({ $window.Close() })

# Right-click context menu
$ctx = New-Object System.Windows.Controls.ContextMenu
$ctx.FontFamily = New-Object System.Windows.Media.FontFamily("Source Han Sans CN")
$ctx.Add_Opened({
  Sync-ThemeMenus
  $state.ContextOpen = $true
  $collapseTimer.Stop()
  $hostHideTimer.Stop()
  [AgyDartIsland.IslandWin32]::SetAllowActivation($true)
})
$ctx.Add_Closed({
  $state.ContextOpen = $false
  [AgyDartIsland.IslandWin32]::SetAllowActivation($false)
  Schedule-CollapseIfPointerOutside
  Sync-HostVisibility $false
})

function Add-MenuItem([string]$header, [scriptblock]$action) {
  $mi = New-Object System.Windows.Controls.MenuItem
  $mi.Header = $header
  $mi.Add_Click($action)
  [void]$ctx.Items.Add($mi)
}

Add-MenuItem "灵动岛模式（悬停展开 / 移开收起）" { $state.LockedOpen = $false; $state.PillOnly = $false; Set-IslandExpanded $false; Apply-VisualState $false }
Add-MenuItem "固定展开卡片（不自动收起）" { $state.LockedOpen = $true; $state.PillOnly = $false; Set-IslandExpanded $true; Apply-VisualState $false }
Add-MenuItem "仅显示极简胶囊（悬停不展开）" { $state.LockedOpen = $false; $state.PillOnly = $true; Set-IslandExpanded $false; Apply-VisualState $false }
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
$script:miHostOnly = New-Object System.Windows.Controls.MenuItem
$script:miHostOnly.Header = Get-Text "menuHostOnly"
$script:miHostOnly.IsCheckable = $true
$script:miHostOnly.IsChecked = [bool]$state.HostOnly
$script:miHostOnly.Add_Click({
  Set-IslandHostOnly ([bool]$script:miHostOnly.IsChecked) $true
})
[void]$ctx.Items.Add($script:miHostOnly)
$script:miAutoLaunch = New-Object System.Windows.Controls.MenuItem
$script:miAutoLaunch.Header = Get-Text "menuAutoLaunch"
$script:miAutoLaunch.IsCheckable = $true
$script:miAutoLaunch.IsChecked = [bool]$state.AutoLaunch
$script:miAutoLaunch.Add_Click({
  Set-IslandAutoLaunch ([bool]$script:miAutoLaunch.IsChecked) $true
})
[void]$ctx.Items.Add($script:miAutoLaunch)
Add-MenuItem "切换置顶显示 (Always on Top)" {
  $state.Topmost = -not $state.Topmost
  if (-not $state.HostOnly) {
    $window.Topmost = $state.Topmost
  }
  Invoke-ApiPostAsync "/api/popout" @{ action = "setAlwaysOnTop"; enabled = $state.Topmost }
}
$script:miShowQuota = New-Object System.Windows.Controls.MenuItem
$script:miShowQuota.Header = Get-Text "menuShowQuota"
$script:miShowQuota.IsCheckable = $true
$script:miShowQuota.IsChecked = [bool]$state.ShowQuota
$script:miShowQuota.Add_Click({
  Set-IslandShowQuota ([bool]$script:miShowQuota.IsChecked) $true
})
[void]$ctx.Items.Add($script:miShowQuota)
Add-MenuItem "切换语言：中文 / EN" {
  $state.Lang = if ($state.Lang -eq "zh") { "en" } else { "zh" }
  Reset-CopyStateOnContextChange
  Apply-VisualState $true
  Recalibrate-CardHeight
  Invoke-ApiPostAsync "/api/watchdog/action" @{ action = "setUiLang"; lang = $state.Lang }
}
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
$script:miThemeSub = New-Object System.Windows.Controls.MenuItem
$script:miThemeSub.Header = "切换配色与明暗"
Populate-ThemeMenuContainer $script:miThemeSub
[void]$ctx.Items.Add($script:miThemeSub)
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
Add-MenuItem "归位：屏幕顶部居中" { Position-Window "top-center" $true }
Add-MenuItem "归位：屏幕右上角" { Position-Window "top-right" $true }
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
Add-MenuItem "关闭灵动岛小窗" { $window.Close() }

$el["IslandShell"].ContextMenu = $ctx

# Lightweight 1-second TTL countdown tick while visible (paused when HostHidden)
$uiTickTimer = New-Object System.Windows.Threading.DispatcherTimer
$uiTickTimer.Interval = [TimeSpan]::FromSeconds(1)
$uiTickTimer.Add_Tick({
  try {
    if (-not (Test-ParentProcessLiveness)) { return }
    if ($state.HostHidden) {
      Sync-UiTickTimerState
      return
    }
    if ($isDemoMode -and $state.TtlRem -gt 0) {
      $state.TtlRem--
      if ($state.TtlRem -le 0) { $state.TtlRem = $state.TtlMax }
    }
    Update-TtlVisuals $false
    if ($state.Expanded -and $state.ShowQuota -and $state.QuotaAvailable) {
      Update-QuotaVisuals $false
    }
    Schedule-CollapseIfPointerOutside
    Sync-HostVisibility $false
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.UiTickTimer", [string]$_)
  }
})

# Slow 5-second parent-liveness & visibility safety-net timer active ONLY while HostHidden
$hiddenLivenessTimer = New-Object System.Windows.Threading.DispatcherTimer
$hiddenLivenessTimer.Interval = [TimeSpan]::FromSeconds(5)
$hiddenLivenessTimer.Add_Tick({
  try {
    if (-not (Test-ParentProcessLiveness)) { return }
    Sync-HostVisibility $false
    if (-not $state.HostHidden) {
      Sync-UiTickTimerState
    }
  } catch {
    [AgyDartIsland.IslandCrashLog]::Log("PS.HiddenLivenessTimer", [string]$_)
  }
})

$window.Add_Loaded({
  Position-Window $DockPosition $false
  Apply-StaticThemeAndLang $true
  Apply-VisualState $true
  Recalibrate-CardHeight
  $spring.SnapShell($false)
  if (-not $isDemoMode) {
    [AgyDartIsland.IslandWin32]::AttachForegroundWatcher($window.Dispatcher, [System.Action]{ Sync-HostVisibility $false })
    Sync-HostVisibility $true
    $netClient.StartStream($state.AutoFollow, $state.LockedConvId)
  }
  Sync-UiTickTimerState
})

$window.Add_Closed({
  $state.Closed = $true
  Reset-CopyStateOnContextChange $true
  $uiTickTimer.Stop()
  $hiddenLivenessTimer.Stop()
  $hostHideTimer.Stop()
  $expandedGuardTimer.Stop()
  if ($expandTimer) { $expandTimer.Stop() }
  if ($collapseTimer) { $collapseTimer.Stop() }
  if ($script:copyDeadlineTimer) { $script:copyDeadlineTimer.Stop() }
  $btnFeedbackTimer.Stop()
  try { [AgyDartIsland.IslandWin32]::DetachWindow() } catch {}
  try { $netClient.Stop() } catch {}
  try { $spring.Dispose() } catch {}
  if ($script:ownsSingleMutex) {
    try { $singleMutex.ReleaseMutex() } catch {}
    $script:ownsSingleMutex = $false
  }
  try { $singleMutex.Dispose() } catch {}
  if ($state.CloseReason -eq "parent_gone") {
    [System.Environment]::ExitCode = 10
    try { $host.SetShouldExit(10) } catch {}
  } elseif ($state.CloseReason -eq "fatal") {
    [System.Environment]::ExitCode = 1
    try { $host.SetShouldExit(1) } catch {}
  }
})

[void]$window.ShowDialog()
