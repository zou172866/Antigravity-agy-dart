#include <windows.h>
#include <objbase.h>

#include <algorithm>
#include <atomic>
#include <cmath>
#include <cstdint>
#include <string>
#include <vector>

#include "config.h"
#include "renderer.h"
#include "spring.h"
#include "state.h"
#include "themes.h"
#include "win32_host.h"

namespace {

wchar_t g_sehLogPath[MAX_PATH]{};
std::atomic<bool> g_sehLogPathReady{false};

void AppendAscii(char* dst, size_t cap, size_t& pos, const char* s) {
  while (*s && pos + 1 < cap) {
    dst[pos++] = *s++;
  }
}

void AppendDec(char* dst, size_t cap, size_t& pos, unsigned val, int width) {
  char tmp[16]{};
  int n = 0;
  do {
    tmp[n++] = static_cast<char>('0' + (val % 10u));
    val /= 10u;
  } while (val > 0 && n < 16);
  while (n < width && n < 16) {
    tmp[n++] = '0';
  }
  while (n > 0 && pos + 1 < cap) {
    dst[pos++] = tmp[--n];
  }
}

void AppendHex(char* dst, size_t cap, size_t& pos, uint64_t val, int width) {
  static constexpr char kHex[] = "0123456789ABCDEF";
  for (int i = width - 1; i >= 0; --i) {
    if (pos + 1 >= cap) break;
    dst[pos++] = kHex[(val >> (static_cast<unsigned>(i) * 4u)) & 0xFu];
  }
}

LONG WINAPI IslandUnhandledExceptionFilter(EXCEPTION_POINTERS* info) {
  if (!g_sehLogPathReady.load(std::memory_order_acquire) || g_sehLogPath[0] == L'\0') {
    return EXCEPTION_EXECUTE_HANDLER;
  }

  SYSTEMTIME st{};
  GetSystemTime(&st);
  DWORD code = (info && info->ExceptionRecord) ? info->ExceptionRecord->ExceptionCode : 0;
  uintptr_t addr = (info && info->ExceptionRecord)
    ? reinterpret_cast<uintptr_t>(info->ExceptionRecord->ExceptionAddress)
    : 0;

  char buf[256]{};
  size_t pos = 0;
  AppendDec(buf, sizeof(buf), pos, st.wYear, 4);
  AppendAscii(buf, sizeof(buf), pos, "-");
  AppendDec(buf, sizeof(buf), pos, st.wMonth, 2);
  AppendAscii(buf, sizeof(buf), pos, "-");
  AppendDec(buf, sizeof(buf), pos, st.wDay, 2);
  AppendAscii(buf, sizeof(buf), pos, "T");
  AppendDec(buf, sizeof(buf), pos, st.wHour, 2);
  AppendAscii(buf, sizeof(buf), pos, ":");
  AppendDec(buf, sizeof(buf), pos, st.wMinute, 2);
  AppendAscii(buf, sizeof(buf), pos, ":");
  AppendDec(buf, sizeof(buf), pos, st.wSecond, 2);
  AppendAscii(buf, sizeof(buf), pos, ".");
  AppendDec(buf, sizeof(buf), pos, st.wMilliseconds, 3);
  AppendAscii(buf, sizeof(buf), pos, "Z [UnhandledException] SEH exception code=0x");
  AppendHex(buf, sizeof(buf), pos, static_cast<uint64_t>(code), 8);
  AppendAscii(buf, sizeof(buf), pos, " addr=0x");
  AppendHex(buf, sizeof(buf), pos, static_cast<uint64_t>(addr), static_cast<int>(sizeof(uintptr_t) * 2));
  AppendAscii(buf, sizeof(buf), pos, "\r\n");

  HANDLE hFile = CreateFileW(
    g_sehLogPath,
    FILE_APPEND_DATA,
    FILE_SHARE_READ | FILE_SHARE_WRITE,
    nullptr,
    OPEN_ALWAYS,
    FILE_ATTRIBUTE_NORMAL,
    nullptr);
  if (hFile != INVALID_HANDLE_VALUE) {
    DWORD written = 0;
    WriteFile(hFile, buf, static_cast<DWORD>(pos), &written, nullptr);
    CloseHandle(hFile);
  }
  return EXCEPTION_EXECUTE_HANDLER;
}

void EnsureDirRecursive(const std::wstring& dir) {
  if (dir.size() < 3) return;
  for (size_t i = 3; i <= dir.size(); ++i) {
    if (i == dir.size() || dir[i] == L'\\' || dir[i] == L'/') {
      std::wstring sub = dir.substr(0, i);
      if (!sub.empty()) {
        CreateDirectoryW(sub.c_str(), nullptr);
      }
    }
  }
}

int RunDemoDumpMode(const island::IslandConfig& cfg) {
  island::IslandRenderer renderer;
  if (!renderer.Initialize()) {
    island::CrashLog::Log("DemoDump", "Failed to initialize Direct2D/WIC renderer");
    return 1;
  }

  EnsureDirRecursive(cfg.demoDumpDir);

  const UINT dumpDpi = 192; // 2x crisp retina export
  int64_t nowMs = island::NowUtcMs();
  island::IslandState state;
  state.InitFromConfig(cfg, nowMs);
  island::SpringEngine spring;

  for (const auto& theme : island::GetAllThemes()) {
    state.themeKey = theme.key;
    island::LayoutMetrics metrics = renderer.ComputeLayoutMetrics(state);
    int winH = static_cast<int>(std::ceil(metrics.minWinH));
    if (!renderer.EnsureSurface(410, winH, dumpDpi)) {
      island::CrashLog::Log("DemoDump", std::string("EnsureSurface failed for ") + theme.key);
      return 1;
    }
    spring.SetDimensions(island::SpringEngine::kPillW, island::SpringEngine::kPillH,
                         island::SpringEngine::kCardW, metrics.cardH);

    int pct = std::clamp(state.contextPct, 0, 100);
    double ttlRatio = (state.ttlRem > 0 && state.ttlMax > 0)
      ? std::clamp(static_cast<double>(state.ttlRem) / static_cast<double>(state.ttlMax), 0.0, 1.0)
      : 0.0;
    double heroW = std::max(8.0, std::round(metrics.heroTubeInnerW * static_cast<double>(pct) / 100.0));
    double ttlW = std::max(4.0, std::round(metrics.ttlTrackInnerW * ttlRatio));

    std::wstring baseName = island::Utf8ToWide(std::string(theme.palette) + "_" + theme.theme);

    // 1. Pill state (render once to measure exact pillTubeInnerW, then snap & export)
    state.expanded = false;
    spring.SnapShell(false);
    spring.SetGaugeTargets(22.0, heroW, ttlW, true, true);
    renderer.RenderFrame(state, spring.Frame(), nowMs, island::HitId::None, island::HitId::None);
    island::LayoutMetrics m2 = renderer.ComputeLayoutMetrics(state);
    double pillW = std::max(4.0, std::round(m2.pillTubeInnerW * static_cast<double>(pct) / 100.0));
    spring.SetGaugeTargets(pillW, heroW, ttlW, true, true);
    if (!renderer.RenderFrame(state, spring.Frame(), nowMs, island::HitId::None, island::HitId::None)) {
      return 1;
    }
    std::wstring pillPath = cfg.demoDumpDir + L"\\" + baseName + L"_pill.png";
    if (!renderer.SaveSurfaceToPng(pillPath)) {
      island::CrashLog::Log("DemoDump", std::string("SaveSurfaceToPng failed for pill: ") + theme.key);
      return 1;
    }

    // 2. Expanded state
    state.expanded = true;
    spring.SnapShell(true);
    spring.SetGaugeTargets(pillW, heroW, ttlW, true, true);
    if (!renderer.RenderFrame(state, spring.Frame(), nowMs, island::HitId::None, island::HitId::None)) {
      return 1;
    }
    std::wstring expPath = cfg.demoDumpDir + L"\\" + baseName + L"_expanded.png";
    if (!renderer.SaveSurfaceToPng(expPath)) {
      island::CrashLog::Log("DemoDump", std::string("SaveSurfaceToPng failed for expanded: ") + theme.key);
      return 1;
    }
  }

  return 0;
}

std::vector<std::wstring> SplitMinimalCmdArgs(const wchar_t* cmdLine) {
  std::vector<std::wstring> args;
  if (!cmdLine) return args;
  const wchar_t* p = cmdLine;
  while (*p) {
    while (*p == L' ' || *p == L'\t') ++p;
    if (!*p) break;
    std::wstring tok;
    bool inQuote = false;
    while (*p) {
      if (*p == L'"') {
        inQuote = !inQuote;
        ++p;
      } else if (!inQuote && (*p == L' ' || *p == L'\t')) {
        break;
      } else {
        tok.push_back(*p++);
      }
    }
    args.push_back(std::move(tok));
  }
  return args;
}

} // namespace

int WINAPI wWinMain(HINSTANCE hInstance, HINSTANCE, PWSTR, int) {
  SetUnhandledExceptionFilter(IslandUnhandledExceptionFilter);

  // Disable IME and Text Services Framework before creating any window (non-text overlay, avoids Win11 IME/Shell DLL injection)
  if (HMODULE hImm = GetModuleHandleW(L"imm32.dll"); hImm || (hImm = LoadLibraryW(L"imm32.dll")) != nullptr) {
    using ImmDisableFn = BOOL(WINAPI*)(DWORD);
    if (auto disableIme = reinterpret_cast<ImmDisableFn>(GetProcAddress(hImm, "ImmDisableIME"))) {
      disableIme(static_cast<DWORD>(-1));
    }
    if (auto disableTsf = reinterpret_cast<ImmDisableFn>(GetProcAddress(hImm, "ImmDisableTextFrameService"))) {
      disableTsf(static_cast<DWORD>(-1));
    }
  }

  // Per-Monitor V2 DPI awareness fallback (also declared in app.manifest)
  using SetDpiCtxFn = BOOL(WINAPI*)(DPI_AWARENESS_CONTEXT);
  if (auto fn = reinterpret_cast<SetDpiCtxFn>(
        GetProcAddress(GetModuleHandleW(L"user32.dll"), "SetProcessDpiAwarenessContext"))) {
    fn(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
  }

  std::vector<std::wstring> argStorage = SplitMinimalCmdArgs(GetCommandLineW());
  std::vector<const wchar_t*> argvPtrs;
  argvPtrs.reserve(argStorage.size());
  for (const auto& s : argStorage) argvPtrs.push_back(s.c_str());
  island::IslandConfig cfg = island::LoadConfigFromEnv(
    static_cast<int>(argvPtrs.size()),
    argvPtrs.empty() ? nullptr : argvPtrs.data());

  island::CrashLog::Configure(cfg.crashLogPath);
  if (!cfg.crashLogPath.empty() && cfg.crashLogPath.size() < MAX_PATH) {
    std::copy(cfg.crashLogPath.begin(), cfg.crashLogPath.end(), g_sehLogPath);
    g_sehLogPath[cfg.crashLogPath.size()] = L'\0';
    g_sehLogPathReady.store(true, std::memory_order_release);
  }

  // Strict loopback-only guard (non-demo invalid URL -> exit 2)
  if (!cfg.isDemoMode && cfg.apiPort == 0) {
    return 2;
  }

  // Offline Demo 16x2 PNG dump mode (requires AGY_DART_ISLAND_DEMO=1)
  if (cfg.isDemoMode && !cfg.demoDumpDir.empty()) {
    HRESULT comHr = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
    int dumpRc = RunDemoDumpMode(cfg);
    if (SUCCEEDED(comHr)) CoUninitialize();
    return dumpRc;
  }

  // Single-instance Mutex to prevent duplicate Dynamic Island overlays
  std::wstring mutexName = island::BuildSingleInstanceMutexName(cfg.isDemoMode, cfg.mutexSuffix);
  HANDLE hMutex = CreateMutexW(nullptr, TRUE, mutexName.c_str());
  if (!hMutex) {
    island::CrashLog::Log("Main.Mutex", "CreateMutexW failed");
    return 11;
  }
  bool ownsMutex = false;
  if (GetLastError() == ERROR_ALREADY_EXISTS) {
    DWORD wr = WaitForSingleObject(hMutex, 4500);
    if (wr == WAIT_OBJECT_0 || wr == WAIT_ABANDONED) {
      ownsMutex = true;
    } else {
      CloseHandle(hMutex);
      return 11;
    }
  } else {
    ownsMutex = true;
  }

  HRESULT comHr = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  int exitCode = 1;
  try {
    island::IslandHost host(cfg);
    exitCode = host.Run(hInstance);
  } catch (const std::exception& ex) {
    island::CrashLog::Log("Main.Exception", ex.what());
    exitCode = 1;
  } catch (...) {
    island::CrashLog::Log("Main.Exception", "Unknown C++ exception");
    exitCode = 1;
  }

  if (SUCCEEDED(comHr)) {
    CoUninitialize();
  }
  if (ownsMutex) {
    ReleaseMutex(hMutex);
  }
  CloseHandle(hMutex);
  return exitCode;
}
