#include <objbase.h>

#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <iostream>
#include <string>
#include <thread>
#include <vector>

#include "config.h"
#include "json.h"
#include "net_client.h"
#include "renderer.h"
#include "spring.h"
#include "state.h"
#include "themes.h"
#include "win32_host.cpp"

namespace {

int g_total = 0;
int g_failed = 0;

void Check(bool cond, const char* expr, const char* file, int line) {
  ++g_total;
  if (!cond) {
    ++g_failed;
    std::fprintf(stderr, "FAIL [%s:%d]: %s\n", file, line, expr);
  }
}

#define EXPECT(expr) Check((expr), #expr, __FILE__, __LINE__)

void TestLoopbackValidation() {
  std::wstring host;
  uint16_t port = 0;

  EXPECT(island::ParseSafeLoopbackBase("http://127.0.0.1:18765", host, port));
  EXPECT(host == L"127.0.0.1" && port == 18765);

  EXPECT(island::ParseSafeLoopbackBase("http://127.0.0.1:8080/", host, port));
  EXPECT(host == L"127.0.0.1" && port == 8080);

  EXPECT(island::ParseSafeLoopbackBase("http://LOCALHOST:3000", host, port));
  EXPECT(host == L"localhost" && port == 3000);

  EXPECT(island::ParseSafeLoopbackBase("http://[::1]:65535", host, port));
  EXPECT(host == L"::1" && port == 65535);

  // Must reject invalid schemes, non-loopback hosts, missing/out-of-range ports, paths, userinfo
  EXPECT(!island::ParseSafeLoopbackBase("", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("https://127.0.0.1:8080", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("https://evil.example:443", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.2:8080", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1.evil.com:8080", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1:0", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1:65536", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://user@127.0.0.1:8080", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1:8080/api", host, port));
  EXPECT(!island::ParseSafeLoopbackBase("http://127.0.0.1:8080?x=1", host, port));
}

void TestLogAndDirPathValidation() {
  std::wstring fbDir = L"C:\\TempFallback";
  std::wstring fbExpected = L"C:\\TempFallback\\agy-dart-island-crash.log";

  EXPECT(island::ResolveSafeCrashLogPath(L"", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"\\\\server\\share\\x.log", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"//server/share/x.log", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"C:\\safe\\..\\escape.log", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"relative\\crash.log", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"C:\\dir\\bad\n.log", fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(std::wstring(600, L'a'), fbDir) == fbExpected);
  EXPECT(island::ResolveSafeCrashLogPath(L"C:\\Users\\test\\island.log", fbDir) == L"C:\\Users\\test\\island.log");

  std::wstring dirOut;
  EXPECT(island::ValidateSafeLocalDirPath(L"C:\\Temp\\dump_dir\\", dirOut));
  EXPECT(dirOut == L"C:\\Temp\\dump_dir");
  EXPECT(!island::ValidateSafeLocalDirPath(L"\\\\unc\\share", dirOut));
  EXPECT(!island::ValidateSafeLocalDirPath(L"C:\\Temp\\..\\evil", dirOut));
  EXPECT(!island::ValidateSafeLocalDirPath(L"relative\\dir", dirOut));

  EXPECT(island::ParseSmokeExitMs(L"1200") == 1200);
  EXPECT(island::ParseSmokeExitMs(L"200") == 200);
  EXPECT(island::ParseSmokeExitMs(L"30000") == 30000);
  EXPECT(island::ParseSmokeExitMs(L"199") == 0);
  EXPECT(island::ParseSmokeExitMs(L"30001") == 0);
  EXPECT(island::ParseSmokeExitMs(L"abc") == 0);

  // Mutex suffix sanitization (^[A-Za-z0-9_-]{1,32}$)
  EXPECT(island::SanitizeMutexSuffix(L"bench_01") == L"bench_01");
  EXPECT(island::SanitizeMutexSuffix(L"  ci-Run_9  ") == L"ci-Run_9");
  EXPECT(island::SanitizeMutexSuffix(std::wstring(32, L'x')).size() == 32);
  EXPECT(island::SanitizeMutexSuffix(std::wstring(33, L'x')).empty());
  EXPECT(island::SanitizeMutexSuffix(L"").empty());
  EXPECT(island::SanitizeMutexSuffix(L"   ").empty());
  EXPECT(island::SanitizeMutexSuffix(L"..").empty());
  EXPECT(island::SanitizeMutexSuffix(L"a\\b").empty());
  EXPECT(island::SanitizeMutexSuffix(L"a/b").empty());
  EXPECT(island::SanitizeMutexSuffix(L"Global\\x").empty());
  EXPECT(island::SanitizeMutexSuffix(L"bad space").empty());
  EXPECT(island::SanitizeMutexSuffix(L"semi;col").empty());

  EXPECT(island::BuildSingleInstanceMutexName(false, L"") == L"Local\\AgyDartCompanionIsland");
  EXPECT(island::BuildSingleInstanceMutexName(true, L"") == L"Local\\AgyDartCompanionIslandDemo");
  EXPECT(island::BuildSingleInstanceMutexName(false, L"stress_1") == L"Local\\AgyDartCompanionIsland_stress_1");
  EXPECT(island::BuildSingleInstanceMutexName(true, L"stress-2") == L"Local\\AgyDartCompanionIslandDemo_stress-2");
  EXPECT(island::BuildSingleInstanceMutexName(false, L"..\\evil") == L"Local\\AgyDartCompanionIsland");
  EXPECT(island::BuildSingleInstanceMutexName(true, std::wstring(33, L'z')) == L"Local\\AgyDartCompanionIslandDemo");
}

void TestHostProcessImagePath() {
  EXPECT(island::IsHostProcessImagePath(L"C:\\Program Files\\Antigravity\\Antigravity.exe"));
  EXPECT(island::IsHostProcessImagePath(L"C:/Apps/Antigravity IDE.exe"));
  EXPECT(island::IsHostProcessImagePath(L"D:\\Bin\\antigravity-ide.exe"));
  EXPECT(island::IsHostProcessImagePath(L"D:\\Bin\\antigravity-desktop.exe"));
  EXPECT(island::IsHostProcessImagePath(L"C:\\Users\\x\\AppData\\Local\\Antigravity\\electron.exe"));
  EXPECT(island::IsHostProcessImagePath(L"C:\\Program Files\\Antigravity IDE\\Electron.exe"));

  EXPECT(!island::IsHostProcessImagePath(L""));
  EXPECT(!island::IsHostProcessImagePath(L"C:\\Program Files\\OtherApp\\electron.exe"));
  EXPECT(!island::IsHostProcessImagePath(L"C:\\Windows\\System32\\notepad.exe"));
  EXPECT(!island::IsHostProcessImagePath(L"C:\\Program Files\\Code\\Code.exe"));
}

void TestJsonParserAndSerializer() {
  island::JsonValue v;
  std::string err;

  // Surrogate pair U+1F680 (rocket) = \uD83D\uDE80 -> F0 9F 9A 80
  EXPECT(island::ParseJson("{\"ok\":true,\"n\":42,\"f\":3.5,\"s\":\"\\u4e2d\\u6587\\uD83D\\uDE80\",\"arr\":[1,null,false]}", v, &err));
  EXPECT(v.IsObject());
  EXPECT(v.Get("ok") && v.Get("ok")->AsBool() == true);
  EXPECT(v.Get("n") && v.Get("n")->AsInt64() == 42);
  EXPECT(v.Get("f") && std::abs(v.Get("f")->AsDouble() - 3.5) < 1e-9);
  EXPECT(v.Get("arr") && v.Get("arr")->IsArray() && v.Get("arr")->arrVal.size() == 3);
  std::string expectedUtf8 = "\xE4\xB8\xAD\xE6\x96\x87\xF0\x9F\x9A\x80";
  EXPECT(v.Get("s") && v.Get("s")->AsString() == expectedUtf8);

  // Round-trip serialization
  std::string serialized = island::SerializeJson(v);
  island::JsonValue v2;
  EXPECT(island::ParseJson(serialized, v2, &err));
  EXPECT(v2.Get("s") && v2.Get("s")->AsString() == expectedUtf8);

  // Reject lone surrogate
  EXPECT(!island::ParseJson("\"\\uD83D\"", v, &err));
  EXPECT(!island::ParseJson("\"\\uDE80\"", v, &err));

  // Reject depth > 32
  std::string deep(40, '[');
  deep.append(40, ']');
  EXPECT(!island::ParseJson(deep, v, &err));

  // Reject > 1 MiB
  std::string huge = "\"";
  huge.append(island::kMaxJsonBytes + 16, 'a');
  huge.push_back('"');
  EXPECT(!island::ParseJson(huge, v, &err));
}

void TestThemesAndFormatters() {
  const auto& all = island::GetAllThemes();
  EXPECT(all.size() == 16);
  EXPECT(island::GetPaletteMenuDefs().size() == 8);
  EXPECT(island::HasThemeKey("macaron:light"));
  EXPECT(island::HasThemeKey("candy:light"));
  EXPECT(island::HasThemeKey("candy:mocha"));
  EXPECT(island::HasThemeKey("kairos:mocha"));
  EXPECT(island::HasThemeKey("pandora:light"));
  EXPECT(island::HasThemeKey("echo3:mocha"));
  EXPECT(!island::HasThemeKey("unknown:light"));

  const auto& kairosMocha = island::FindThemeByKey("kairos:mocha");
  EXPECT(kairosMocha.isComic && kairosMocha.isMocha);
  EXPECT(kairosMocha.shellBg == 0xFF131720u);
  EXPECT(kairosMocha.ComicInkColor() == 0xFF050608u);
  EXPECT(kairosMocha.ComicShellInkBorder() == 0xFF07090Du);
  EXPECT(kairosMocha.ComicStripeColorA() == 0xFFFFB900u);
  EXPECT(kairosMocha.ComicStripeColorB() == 0xFF131720u);
  EXPECT(kairosMocha.HasComicSecondaryShadow());
  EXPECT(kairosMocha.ComicSecondaryShadowColor() == 0xFFFFB900u);
  EXPECT(std::abs(kairosMocha.borderThick - 2.5) < 1e-6);

  const auto& pandoraLight = island::FindThemeByKey("pandora:light");
  EXPECT(pandoraLight.isComic && !pandoraLight.isMocha);
  EXPECT(pandoraLight.shellBg == 0xFFF5ECDAu);
  EXPECT(pandoraLight.ComicInkColor() == 0xFF141414u);
  EXPECT(pandoraLight.ComicStripeColorA() == 0xFFFFCC00u);
  EXPECT(pandoraLight.ComicStripeColorB() == 0xFF141414u);
  EXPECT(!pandoraLight.HasComicSecondaryShadow());

  const auto& echo3Mocha = island::FindThemeByKey("echo3:mocha");
  EXPECT(echo3Mocha.isComic && echo3Mocha.isMocha);
  EXPECT(echo3Mocha.shellBg == 0xFF0E1028u);
  EXPECT(echo3Mocha.ComicShellInkBorder() == 0xFF060712u);
  EXPECT(echo3Mocha.ComicStripeColorA() == 0xFF11CCCFu);
  EXPECT(echo3Mocha.ComicStripeColorB() == 0xFF0E0B26u);

  const auto& candyLight = island::FindThemeByKey("candy:light");
  EXPECT(!candyLight.isComic && candyLight.accentBg == 0xFF98F5FFu);
  EXPECT(std::abs(candyLight.borderThick - 1.8) < 1e-6);

  EXPECT(island::FormatCompactTokens(0) == L"0");
  EXPECT(island::FormatCompactTokens(850) == L"850");
  EXPECT(island::FormatCompactTokens(86400) == L"86.4k");
  EXPECT(island::FormatCompactTokens(125400) == L"125k");

  EXPECT(island::FormatTtl(0) == L"00:00");
  EXPECT(island::FormatTtl(222) == L"03:42");

  int64_t now = 1700000000000LL;
  EXPECT(island::FormatQuotaCountdown(0, 100, now, true) == L"满额");
  EXPECT(island::FormatQuotaCountdown(0, 100, now, false) == L"Full");
  EXPECT(island::FormatQuotaCountdown(now - 5000, 50, now, false) == L"Soon");
  EXPECT(island::FormatQuotaCountdown(now + 45000, 50, now, false) == L"<1m");
  EXPECT(island::FormatQuotaCountdown(now + 90000, 50, now, false) == L"2m");
  EXPECT(island::FormatQuotaCountdown(now + (3 * 3600 + 6 * 60) * 1000LL, 50, now, false) == L"3h06m");
  EXPECT(island::FormatQuotaCountdown(now + (2 * 86400 + 19 * 3600) * 1000LL, 50, now, false) == L"2d19h");

  // BuildPromptFromHandoff + ResolvePromptFromHandoff
  island::JsonValue hSnap;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-123\",\"confirmedConversation\":true,"
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-123\",\"workspace\":\"e:/work\",\"branch\":\"main\",\"gitHead\":\"abc1234\",\"gitDirtyEntries\":2,\"nextTasks\":[\"T1\",\"T2\"],\"modifiedFiles\":[\"a.cpp\"]}}",
    hSnap));
  std::wstring promptEn = island::BuildPromptFromHandoff(hSnap, false);
  EXPECT(promptEn.find(L"conv-123") != std::wstring::npos);
  EXPECT(promptEn.find(L"`a.cpp`") != std::wstring::npos);
  EXPECT(promptEn.find(L"T1; T2") != std::wstring::npos);

  auto legacyRes = island::ResolvePromptFromHandoff(hSnap, "conv-123", false);
  EXPECT(legacyRes.status == island::PromptResolveStatus::LegacyCompatPrompt);
  EXPECT(legacyRes.text.find(L"`abc1234`") != std::wstring::npos);

  // Unknown git status & backtick escaping in legacy compat prompt
  island::JsonValue hUnknownGit;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-123\",\"confirmedConversation\":true,"
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-123\",\"gitHeadStatus\":\"unknown\",\"gitHead\":\"\",\"gitDirtyEntries\":null,"
    "\"nextTasks\":[\"check ```js\\nline2\"],\"modifiedFiles\":[\"src/a`b.cpp\"]}}",
    hUnknownGit));
  auto unkZh = island::ResolvePromptFromHandoff(hUnknownGit, "conv-123", true);
  EXPECT(unkZh.status == island::PromptResolveStatus::LegacyCompatPrompt);
  EXPECT(unkZh.text.find(L"Git HEAD：未知（脏条目：未知）") != std::wstring::npos);
  EXPECT(unkZh.text.find(L"``src/a`b.cpp``") != std::wstring::npos);
  EXPECT(unkZh.text.find(L"````check ```js line2````") != std::wstring::npos);

  // Server handoffPrompt priority & strict rejection when present-but-empty or wrong owner
  island::JsonValue hServer;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-123\",\"confirmedConversation\":true,"
    "\"markdown\":\"# Should Never Be Copied As Prompt\","
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-redacted\"},"
    "\"handoffPrompt\":{\"zh\":\"宝宝，四节交接单\",\"en\":\"Sweetie, 4-section prompt\"}}",
    hServer));
  auto srvZh = island::ResolvePromptFromHandoff(hServer, "conv-123", true);
  EXPECT(srvZh.status == island::PromptResolveStatus::ServerPrompt && srvZh.text == L"宝宝，四节交接单");
  auto srvEn = island::ResolvePromptFromHandoff(hServer, "conv-123", false);
  EXPECT(srvEn.status == island::PromptResolveStatus::ServerPrompt && srvEn.text == L"Sweetie, 4-section prompt");
  auto wrongOwner = island::ResolvePromptFromHandoff(hServer, "conv-other", true);
  EXPECT(wrongOwner.status == island::PromptResolveStatus::InvalidOrMissing && wrongOwner.text.empty());

  island::JsonValue hEmptyPrompt;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-123\",\"confirmedConversation\":true,"
    "\"markdown\":\"# Markdown Must Not Fallback\","
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-123\"},"
    "\"handoffPrompt\":{\"zh\":\"\",\"en\":\"\"}}",
    hEmptyPrompt));
  auto emptyRes = island::ResolvePromptFromHandoff(hEmptyPrompt, "conv-123", true);
  EXPECT(emptyRes.status == island::PromptResolveStatus::InvalidOrMissing && emptyRes.text.empty());

  island::JsonValue hUnconf;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-123\",\"confirmedConversation\":false,"
    "\"markdown\":\"# Overview\",\"anchors\":{\"confirmed\":false},\"handoffPrompt\":{\"zh\":\"\",\"en\":\"\"}}",
    hUnconf));
  auto unconfRes = island::ResolvePromptFromHandoff(hUnconf, "conv-123", true);
  EXPECT(unconfRes.status == island::PromptResolveStatus::Unconfirmed && unconfRes.text.empty());
  EXPECT(island::BuildPromptFromHandoff(hUnconf, true).empty());
}

void TestSpringPhysics() {
  island::SpringEngine sp;
  sp.ResetClock(0.0);
  EXPECT(!sp.NeedsAnimationLoop());
  EXPECT(std::abs(sp.Frame().shellW - 276.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().pillOpacity - 1.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().expOpacity - 0.0) < 1e-6);

  // Peek breath
  sp.SetPeek(true);
  EXPECT(sp.NeedsAnimationLoop());
  double t = 0.0;
  for (int i = 0; i < 120; ++i) {
    t += 0.016;
    sp.Step(t);
  }
  EXPECT(!sp.NeedsAnimationLoop());
  EXPECT(std::abs(sp.Frame().shellW - 284.0) < 1e-6); // pillW + 8

  // Expand to full card and settle with zero residual
  sp.SetExpanded(true);
  EXPECT(sp.NeedsAnimationLoop());
  for (int i = 0; i < 150; ++i) {
    t += 0.016;
    sp.Step(t);
  }
  EXPECT(!sp.NeedsAnimationLoop());
  EXPECT(std::abs(sp.Frame().shellW - 350.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().shellH - 196.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().shellR - 22.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().pillOpacity - 0.0) < 1e-6);
  EXPECT(std::abs(sp.Frame().expOpacity - 1.0) < 1e-6);

  // Busy pulse throttle check (0.055s cap: throttles <55ms, never drops frames at 60-65ms Win32 timer steps)
  sp.SnapShell(false);
  sp.SetBusyPulse(true);
  EXPECT(sp.IsPulseOnlyActive());
  t += 0.01;
  auto r1 = sp.Step(t); // first pulse emits immediately
  EXPECT(r1.visualChanged && r1.pulseOnlyMode);
  t += 0.01;
  auto r2 = sp.Step(t); // throttled (10ms < 55ms)
  EXPECT(!r2.visualChanged && r2.stillActive);
  t += 0.04;
  auto r2b = sp.Step(t); // still throttled (50ms < 55ms)
  EXPECT(!r2b.visualChanged && r2b.stillActive);
  t += 0.01;
  auto r3 = sp.Step(t); // 60ms >= 55ms fires without dropping
  EXPECT(r3.visualChanged && r3.stillActive);

  // Consecutive 60ms, 62.5ms (4x15.625ms), and 65ms ticks must all emit frames cleanly
  const double winSteps[] = {0.060, 0.0625, 0.0625, 0.065, 0.060, 0.0625};
  for (double stepSec : winSteps) {
    t += stepSec;
    auto rStep = sp.Step(t);
    EXPECT(rStep.visualChanged && rStep.stillActive && rStep.pulseOnlyMode);
  }

  sp.SetBusyPulse(false);
  EXPECT(!sp.NeedsAnimationLoop());
  EXPECT(std::abs(sp.Frame().haloOpacity) < 1e-6);
}

void TestStateMachineAndSse() {
  island::IslandState st;
  island::IslandConfig cfg;
  cfg.initTheme = "light";
  cfg.initPalette = "macaron";
  cfg.initLang = "zh";
  cfg.initShowQuota = true;
  cfg.initHostOnly = true;
  int64_t now = 1700000000000LL;
  st.InitFromConfig(cfg, now);
  st.hasGaugeRendered = true;

  // Snapshot 1: initial prefsSeq=5, focusSeq=1, warn watermark -> triggers nudge
  std::string snap1 =
    "{\"ok\":true,\"status\":{\"alwaysOnTop\":false,\"prefsSeq\":5,\"focusSeq\":1,\"showQuota\":false,\"hostOnly\":true,\"palette\":\"kairos\",\"theme\":\"mocha\",\"lang\":\"en\"},"
    "\"activeConversationId\":\"c1\",\"activeConversationTitle\":\"Fix\\r\\nBug\",\"activePhase\":\"LLM_INFLIGHT\",\"isBusy\":true,"
    "\"hasUsage\":true,\"contextTokens\":120000,\"windowTokens\":200000,\"contextPct\":60,\"watermark\":\"warn\",\"ttlRemainingSec\":180,\"ttlMaxSec\":300,"
    "\"keepalive\":{\"enabled\":true,\"usedCount\":1,\"maxCount\":5},"
    "\"quota\":{\"available\":true,\"fetchedAt\":1699999900000,\"gemini\":{\"fiveHour\":{\"remainingPct\":80,\"resetAtMs\":1700000000000,\"level\":\"ok\"},\"weekly\":{\"remainingPct\":40,\"resetAtMs\":1700090000000,\"level\":\"warn\"}}}}";
  auto oc1 = st.ApplySnapshotJson(snap1, now);
  EXPECT(oc1.applied);
  EXPECT(oc1.topmostChanged && !st.topmost);
  EXPECT(oc1.showQuotaChanged && !st.showQuota);
  EXPECT(!oc1.themeChanged && st.themeKey == "macaron:light"); // first prefsSeq sync does not overwrite initial palette/lang
  EXPECT(!oc1.focusRequested); // first focusSeq does not trigger focus pop
  EXPECT(oc1.nudgeImpulse > 200.0); // ok -> warn escalated while collapsed
  EXPECT(st.SanitizedConvTitle() == L"Fix Bug");
  EXPECT(st.quotaAvailable && st.quota5hPct == 80 && st.quotaWkPct == 40);

  // Stale prefsSeq=4 must be ignored; prefsSeq=6 applies theme + lang; focusSeq=2 triggers focus
  std::string snap2 =
    "{\"ok\":true,\"status\":{\"prefsSeq\":6,\"focusSeq\":2,\"palette\":\"kairos\",\"theme\":\"mocha\",\"lang\":\"en\"},"
    "\"hasUsage\":true,\"contextTokens\":160000,\"windowTokens\":200000,\"contextPct\":80,\"watermark\":\"critical\",\"ttlRemainingSec\":100,\"ttlMaxSec\":300}";
  auto oc2 = st.ApplySnapshotJson(snap2, now + 1000);
  EXPECT(oc2.applied && oc2.themeChanged && oc2.langChanged && oc2.focusRequested);
  EXPECT(st.themeKey == "kairos:mocha");
  EXPECT(st.lang == "en");

  // Single-flight bool persist queue
  island::SingleFlightBoolPersist pq;
  auto p1 = pq.RequestPersist(false);
  EXPECT(p1.has_value() && *p1 == false);
  auto p2 = pq.RequestPersist(true);
  EXPECT(!p2.has_value()); // queued while in-flight
  auto p3 = pq.RequestPersist(false);
  EXPECT(!p3.has_value()); // coalesced latest
  auto next = pq.CompleteAndNext();
  EXPECT(next.has_value() && *next == false);
  auto done = pq.CompleteAndNext();
  EXPECT(!done.has_value() && !pq.HasPendingOrInFlight());

  // SSE parser & dedupe
  island::SseParser sse;
  std::vector<std::string> events;
  sse.FeedBytes(": keepalive\r\ndata: {\"ok\":true", events);
  EXPECT(events.empty());
  sse.FeedBytes("}\r\n\r\ndata: line1\ndata: line2\n\n", events);
  EXPECT(events.size() == 2);
  EXPECT(events[0] == "{\"ok\":true}");
  EXPECT(events[1] == "line1\nline2");

  island::SnapshotDeduplicator dedupe;
  EXPECT(dedupe.ShouldDispatch("{\"a\":1}", false));
  EXPECT(!dedupe.ShouldDispatch("{\"a\":1}", false));
  EXPECT(dedupe.ShouldDispatch("{\"a\":1}", true)); // force bypasses dedupe
  EXPECT(dedupe.ShouldDispatch("{\"a\":2}", false));
  dedupe.Reset();
  EXPECT(dedupe.ShouldDispatch("{\"a\":2}", false));
}

void TestRendererBusyHaloAndHibernate() {
  HRESULT comHr = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  island::IslandRenderer renderer;
  EXPECT(renderer.Initialize());

  island::IslandConfig cfg;
  cfg.isDemoMode = true;
  int64_t nowMs = 1700000000000LL;
  island::IslandState st;
  st.InitFromConfig(cfg, nowMs);
  st.isBusy = true;

  island::SpringEngine sp;
  sp.SnapShell(false);
  sp.SetBusyPulse(true);
  sp.ResetClock(0.0);
  sp.Step(0.062);

  // Verify RenderBusyHaloOnly interior background matches RenderFrame within <= 1/255 across light & mocha themes
  const char* testThemes[] = {"macaron:light", "macaron:mocha", "kairos:mocha", "sakura:light"};
  for (const char* tk : testThemes) {
    st.themeKey = tk;
    EXPECT(renderer.EnsureSurface(410, island::IslandRenderer::kCompactPillStageH, 192));
    EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));
    EXPECT(renderer.CanRenderBusyHaloOnly(410, island::IslandRenderer::kCompactPillStageH, 192));

    // Sample pixel inside pill interior right near dot edge (dip x=76, y=30 -> px x=152, y=60 at 192 DPI)
    const uint8_t* px = renderer.DibPixels();
    EXPECT(px != nullptr);
    size_t idx = (static_cast<size_t>(60) * static_cast<size_t>(renderer.PixelWidth()) + 152u) * 4u;
    uint8_t d2dB = px[idx + 0];
    uint8_t d2dG = px[idx + 1];
    uint8_t d2dR = px[idx + 2];
    uint8_t d2dA = px[idx + 3];

    island::PremulRgba calc = island::ComputePillInteriorBg(island::FindThemeByKey(tk));
    int calcB = static_cast<int>(std::llround(calc.b * 255.0f));
    int calcG = static_cast<int>(std::llround(calc.g * 255.0f));
    int calcR = static_cast<int>(std::llround(calc.r * 255.0f));
    int calcA = static_cast<int>(std::llround(calc.a * 255.0f));

    EXPECT(std::abs(static_cast<int>(d2dB) - calcB) <= 1);
    EXPECT(std::abs(static_cast<int>(d2dG) - calcG) <= 1);
    EXPECT(std::abs(static_cast<int>(d2dR) - calcR) <= 1);
    EXPECT(std::abs(static_cast<int>(d2dA) - calcA) <= 1);

    // Run fast halo patch right over existing DIB
    EXPECT(renderer.RenderBusyHaloOnly(st, sp.Frame()));
    // Corner pixel of patch (x=154, y=42 -> distance ~25px > haloR) must match D2D bg within <= 1/255
    size_t edgeIdx = (static_cast<size_t>(42) * static_cast<size_t>(renderer.PixelWidth()) + 154u) * 4u;
    EXPECT(std::abs(static_cast<int>(px[edgeIdx + 0]) - static_cast<int>(d2dB)) <= 1);
    EXPECT(std::abs(static_cast<int>(px[edgeIdx + 1]) - static_cast<int>(d2dG)) <= 1);
    EXPECT(std::abs(static_cast<int>(px[edgeIdx + 2]) - static_cast<int>(d2dR)) <= 1);
    EXPECT(std::abs(static_cast<int>(px[edgeIdx + 3]) - static_cast<int>(d2dA)) <= 1);
  }

  // Verify HibernateD2D (releasing D2D + WIC + DirectWrite) keeps fast halo working AND cleanly recovers on next RenderFrame
  renderer.HibernateD2D();
  EXPECT(renderer.CanRenderBusyHaloOnly(410, island::IslandRenderer::kCompactPillStageH, 192));
  EXPECT(renderer.RenderBusyHaloOnly(st, sp.Frame()));

  // Recover full D2D + DWrite rendering (including comic outline theme) after hibernation
  st.themeKey = "kairos:mocha";
  st.expanded = true;
  sp.SnapShell(true);
  EXPECT(renderer.EnsureSurface(410, 281, 192));
  EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));
  // And shrink back to compact pill triggers automatic HibernateD2D + clean pill render
  st.expanded = false;
  sp.SnapShell(false);
  EXPECT(renderer.EnsureSurface(410, island::IslandRenderer::kCompactPillStageH, 192));
  EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));
  EXPECT(renderer.CanRenderBusyHaloOnly(410, island::IslandRenderer::kCompactPillStageH, 192));

  renderer.Shutdown();
  if (SUCCEEDED(comHr)) CoUninitialize();
}

void TestCopyControllerAndTooltips() {
  // 1. Target conversation ID validation & authoritative empty snapshot clear
  EXPECT(island::IsValidTargetConvId("conv-alpha-1"));
  EXPECT(island::IsValidTargetConvId("a.b_c-1"));
  EXPECT(!island::IsValidTargetConvId(""));
  EXPECT(!island::IsValidTargetConvId("default"));
  EXPECT(!island::IsValidTargetConvId("DEFAULT"));
  EXPECT(!island::IsValidTargetConvId("app"));
  EXPECT(!island::IsValidTargetConvId("all"));
  EXPECT(!island::IsValidTargetConvId("lifetime"));
  EXPECT(!island::IsValidTargetConvId("session"));
  EXPECT(!island::IsValidTargetConvId("__unbound__"));
  EXPECT(!island::IsValidTargetConvId("null"));
  EXPECT(!island::IsValidTargetConvId("undefined"));
  EXPECT(!island::IsValidTargetConvId("bad..id"));
  EXPECT(!island::IsValidTargetConvId("bad/id"));
  EXPECT(!island::IsValidTargetConvId("bad space"));

  island::IslandState st;
  island::IslandConfig cfg;
  cfg.initLang = "zh";
  int64_t nowMs = 1700000000000LL;
  st.InitFromConfig(cfg, nowMs);

  auto ocA = st.ApplySnapshotJson(
    "{\"ok\":true,\"activeConversationId\":\"conv-A\",\"activeConversationTitle\":\"Alpha Long Conversation Title\"}",
    nowMs);
  EXPECT(ocA.applied && ocA.targetConvChanged && st.ResolveTargetConvId() == "conv-A");

  // Legacy snapshot omitting activeConversationId keeps conv-A
  auto ocLegacy = st.ApplySnapshotJson("{\"ok\":true,\"hasUsage\":true,\"contextTokens\":5000,\"windowTokens\":200000,\"contextPct\":3}", nowMs + 100);
  EXPECT(ocLegacy.applied && !ocLegacy.targetConvChanged && st.ResolveTargetConvId() == "conv-A");

  // Authoritative empty activeConversationId clears target immediately
  auto ocClear = st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"\",\"activeConversationTitle\":\"\"}", nowMs + 200);
  EXPECT(ocClear.applied && ocClear.targetConvChanged && st.ResolveTargetConvId().empty());
  EXPECT(st.activeConvTitle.empty());

  // Restore conv-A for copy controller tests
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"conv-A\",\"activeConversationTitle\":\"Alpha\"}", nowMs + 300);

  island::CopyActionController ctrl;
  std::wstring clipBuf = L"PRESERVED_INIT";
  bool clipBusy = false;
  auto writeClip = [&](std::wstring_view text) -> bool {
    if (clipBusy) return false;
    clipBuf.assign(text);
    return true;
  };

  // 2. CopyPrompt: sends agent + includeHandoffPrompt:true + 12s timeout + immediate busy + blocks collapse
  auto e1 = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  EXPECT(e1.startRequest && e1.isBusyFlash && e1.stopCollapseTimer && e1.startDeadlineTimer);
  EXPECT(e1.deadlineMs == 12000 && e1.request.timeoutMs == 12000);
  EXPECT(e1.flashText == island::GetUiText("copyBusy", true));
  EXPECT(e1.request.payload.Get("mode")->AsString() == "agent");
  EXPECT(e1.request.payload.Has("forCopy") && e1.request.payload.Get("forCopy")->AsBool(false));
  EXPECT(e1.request.payload.Get("includeHandoffPrompt")->AsBool(false) == true);
  EXPECT(e1.request.payload.Get("conversationId")->AsString() == "conv-A");
  EXPECT(e1.request.payload.Get("conversationConfirmed")->AsBool(false) == true);
  EXPECT(ctrl.IsPending());

  // Duplicate in-flight click coalesced
  auto eDup = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  EXPECT(!eDup.startRequest && !eDup.hasFlash && ctrl.ActiveOpSeq() == e1.request.opSeq);

  // Valid server response copies prompt and flashes copied
  island::JsonValue srvResp;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"mode\":\"agent\",\"confirmedConversation\":true,\"conversationId\":\"conv-A\","
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-A\"},\"handoffPrompt\":{\"zh\":\"宝宝，交接单A\",\"en\":\"Sweetie, brief A\"}}",
    srvResp));
  auto e1Done = ctrl.OnHttpResponse(e1.request.opSeq, &srvResp, st, writeClip);
  EXPECT(!ctrl.IsPending() && e1Done.stopDeadlineTimer && !e1Done.isBusyFlash && e1Done.scheduleCollapseCheck);
  EXPECT(e1Done.flashText == island::GetUiText("copied", true));
  EXPECT(clipBuf == L"宝宝，交接单A");

  // 3. CopyBrief: keeps full mode & copies markdown; empty markdown preserves clipboard
  auto eBrief = ctrl.Trigger(island::FlashButtonId::CopyBrief, st, true, writeClip);
  EXPECT(eBrief.startRequest && eBrief.request.payload.Get("mode")->AsString() == "full");
  EXPECT(eBrief.request.payload.Has("forCopy") && eBrief.request.payload.Get("forCopy")->AsBool(false));
  EXPECT(!eBrief.request.payload.Has("includeHandoffPrompt"));
  island::JsonValue briefResp;
  EXPECT(island::ParseJson("{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-A\",\"markdown\":\"# Full Brief A\"}", briefResp));
  auto eBriefDone = ctrl.OnHttpResponse(eBrief.request.opSeq, &briefResp, st, writeClip);
  EXPECT(eBriefDone.flashText == island::GetUiText("copied", true) && clipBuf == L"# Full Brief A");

  clipBuf = L"KEEP_EMPTY_BRIEF";
  auto eBriefEmpty = ctrl.Trigger(island::FlashButtonId::CopyBrief, st, true, writeClip);
  island::JsonValue briefEmptyResp;
  EXPECT(island::ParseJson("{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-A\",\"markdown\":\"\"}", briefEmptyResp));
  auto eBriefEmptyDone = ctrl.OnHttpResponse(eBriefEmpty.request.opSeq, &briefEmptyResp, st, writeClip);
  EXPECT(eBriefEmptyDone.flashText == island::GetUiText("copyErr", true) && clipBuf == L"KEEP_EMPTY_BRIEF");

  // 4. Legacy server (no handoffPrompt) -> copiedCompat; empty handoffPrompt -> copyErr & preserves clipboard
  auto eLeg = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  island::JsonValue legResp;
  EXPECT(island::ParseJson(
    "{\"ok\":true,\"scope\":\"conversation\",\"mode\":\"agent\",\"confirmedConversation\":true,\"conversationId\":\"conv-A\","
    "\"anchors\":{\"confirmed\":true,\"conversationId\":\"conv-A\",\"gitHeadStatus\":\"unknown\",\"gitDirtyEntries\":null}}",
    legResp));
  auto eLegDone = ctrl.OnHttpResponse(eLeg.request.opSeq, &legResp, st, writeClip);
  EXPECT(eLegDone.flashText == island::GetUiText("copiedCompat", true));
  EXPECT(clipBuf.find(L"Git HEAD：未知（脏条目：未知）") != std::wstring::npos);

  // 5. Cross-button out-of-order: Prompt started -> Brief clicked -> Brief wins, late Prompt dropped
  clipBuf = L"BEFORE_RACE";
  auto eRacePrompt = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  auto eRaceBrief = ctrl.Trigger(island::FlashButtonId::CopyBrief, st, true, writeClip);
  auto eRaceBriefDone = ctrl.OnHttpResponse(eRaceBrief.request.opSeq, &briefResp, st, writeClip);
  EXPECT(eRaceBriefDone.flashText == island::GetUiText("copied", true) && clipBuf == L"# Full Brief A");
  auto eRacePromptLate = ctrl.OnHttpResponse(eRacePrompt.request.opSeq, &srvResp, st, writeClip);
  EXPECT(!eRacePromptLate.hasFlash && clipBuf == L"# Full Brief A");

  // 6. A -> B -> A target epoch guard: late A response dropped, pre-existing clipboard preserved
  clipBuf = L"KEEP_ABA";
  auto eAba = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"conv-B\"}", nowMs + 400);
  auto eCtxB = ctrl.OnContextChanged(st);
  EXPECT(eCtxB.stopDeadlineTimer && eCtxB.clearFlash && !ctrl.IsPending());
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"conv-A\"}", nowMs + 500);
  ctrl.OnContextChanged(st);
  auto eAbaLate = ctrl.OnHttpResponse(eAba.request.opSeq, &srvResp, st, writeClip);
  EXPECT(!eAbaLate.hasFlash && clipBuf == L"KEEP_ABA");

  // 7. Timeout at deadline + late arrival dropped + retryable (Prompt & Compact)
  clipBuf = L"KEEP_TIMEOUT";
  auto eTo = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  auto eToFire = ctrl.OnDeadlineTimeout(eTo.request.opSeq, st, writeClip);
  EXPECT(!ctrl.IsPending() && eToFire.flashText == island::GetUiText("copyTimeout", true) && clipBuf == L"KEEP_TIMEOUT");
  auto eToLate = ctrl.OnHttpResponse(eTo.request.opSeq, &srvResp, st, writeClip);
  EXPECT(!eToLate.hasFlash && clipBuf == L"KEEP_TIMEOUT");
  auto eRetry = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  auto eRetryDone = ctrl.OnHttpResponse(eRetry.request.opSeq, &srvResp, st, writeClip);
  EXPECT(eRetryDone.flashText == island::GetUiText("copied", true) && clipBuf == L"宝宝，交接单A");

  // Compact timeout triggers generic fallback, late response dropped; stale op NEVER triggers fallback
  clipBuf = L"KEEP_COMPACT";
  auto eCmpTo = ctrl.Trigger(island::FlashButtonId::CopyCompact, st, true, writeClip);
  EXPECT(eCmpTo.request.payload.Has("forCopy") && eCmpTo.request.payload.Get("forCopy")->AsBool(false));
  auto eCmpToFire = ctrl.OnDeadlineTimeout(eCmpTo.request.opSeq, st, writeClip);
  EXPECT(eCmpToFire.flashText == island::GetUiText("copiedGeneric", true));
  EXPECT(clipBuf.find(L"/compact 保留当前任务目标") == 0);
  island::JsonValue lateCmp;
  EXPECT(island::ParseJson("{\"ok\":true,\"scope\":\"conversation\",\"conversationId\":\"conv-A\",\"compactCommand\":{\"zh\":\"/compact LATE\"}}", lateCmp));
  auto eCmpLate = ctrl.OnHttpResponse(eCmpTo.request.opSeq, &lateCmp, st, writeClip);
  EXPECT(!eCmpLate.hasFlash && clipBuf.find(L"LATE") == std::wstring::npos);

  // Stale Compact response (after target switch) must NOT trigger generic fallback!
  clipBuf = L"KEEP_STALE_COMPACT";
  auto eCmpStale = ctrl.Trigger(island::FlashButtonId::CopyCompact, st, true, writeClip);
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"conv-B\"}", nowMs + 600);
  ctrl.OnContextChanged(st);
  auto eCmpStaleErr = ctrl.OnHttpResponse(eCmpStale.request.opSeq, nullptr, st, writeClip);
  EXPECT(!eCmpStaleErr.hasFlash && clipBuf == L"KEEP_STALE_COMPACT");

  // 8. A -> unbound clears target: Prompt says No Session, Compact copies local generic
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"\"}", nowMs + 700);
  ctrl.OnContextChanged(st);
  clipBuf = L"KEEP_UNBOUND";
  auto eNoSess = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  EXPECT(!eNoSess.startRequest && eNoSess.flashText == island::GetUiText("copyFail", true) && clipBuf == L"KEEP_UNBOUND");
  auto eCmpUnbound = ctrl.Trigger(island::FlashButtonId::CopyCompact, st, true, writeClip);
  EXPECT(!eCmpUnbound.startRequest && eCmpUnbound.flashText == island::GetUiText("copiedGeneric", true));
  EXPECT(clipBuf.find(L"/compact 保留当前任务目标") == 0);

  // 9. Clipboard busy -> copyClipErr, preserves clipboard, retryable
  st.ApplySnapshotJson("{\"ok\":true,\"activeConversationId\":\"conv-A\"}", nowMs + 800);
  ctrl.OnContextChanged(st);
  clipBuf = L"KEEP_BUSY";
  clipBusy = true;
  auto eBusy = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  auto eBusyDone = ctrl.OnHttpResponse(eBusy.request.opSeq, &srvResp, st, writeClip);
  EXPECT(eBusyDone.flashText == island::GetUiText("copyClipErr", true) && clipBuf == L"KEEP_BUSY");
  clipBusy = false;
  auto eBusyRetry = ctrl.Trigger(island::FlashButtonId::CopyPrompt, st, true, writeClip);
  auto eBusyRetryDone = ctrl.OnHttpResponse(eBusyRetry.request.opSeq, &srvResp, st, writeClip);
  EXPECT(eBusyRetryDone.flashText == island::GetUiText("copied", true) && clipBuf == L"宝宝，交接单A");

  // 10. Tooltips & Subtitle hit-test (hover-only, non-hand cursor, alongside QuotaRow)
  HRESULT comHr = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  island::IslandRenderer renderer;
  EXPECT(renderer.Initialize());
  st.activeConvTitle = "Very Long Active Conversation Title That Truncates With Ellipsis In Card";
  st.quotaAvailable = true;
  st.showQuota = true;
  st.quota5hPct = 88;
  st.quotaWkPct = 42;
  st.expanded = true;
  island::SpringEngine sp;
  island::LayoutMetrics lm = renderer.ComputeLayoutMetrics(st);
  sp.SetDimensions(island::SpringEngine::kPillW, island::SpringEngine::kPillH, island::SpringEngine::kCardW, lm.cardH);
  sp.SnapShell(true);
  EXPECT(renderer.EnsureSurface(410, static_cast<int>(std::ceil(lm.minWinH)), 96));
  EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));

  D2D1_RECT_F subRect{};
  EXPECT(renderer.GetControlRect(island::HitId::Subtitle, subRect));
  EXPECT(renderer.HitTest((subRect.left + subRect.right) * 0.5f, (subRect.top + subRect.bottom) * 0.5f, sp.Frame()) == island::HitId::Subtitle);
  EXPECT(!renderer.IsHandCursorHit(island::HitId::Subtitle));
  EXPECT(renderer.GetTooltipText(island::HitId::Subtitle, st) == st.FormatSubtitleText());
  EXPECT(renderer.GetTooltipText(island::HitId::CopyPromptBtn, st).find(L"交接指令") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::CopyBriefBtn, st).find(L"实时事实简报") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::KeepaliveMinusBtn, st).find(L"减少") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::KeepalivePlusBtn, st).find(L"增加") != std::wstring::npos);

  st.lang = "en";
  EXPECT(renderer.GetTooltipText(island::HitId::CopyPromptBtn, st).find(L"4-section") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::CopyBriefBtn, st).find(L"Markdown") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::KeepaliveMinusBtn, st).find(L"Decrease") != std::wstring::npos);
  EXPECT(renderer.GetTooltipText(island::HitId::KeepalivePlusBtn, st).find(L"Increase") != std::wstring::npos);

  D2D1_RECT_F qRect{};
  EXPECT(renderer.GetControlRect(island::HitId::QuotaRow, qRect));
  EXPECT(renderer.HitTest((qRect.left + qRect.right) * 0.5f, (qRect.top + qRect.bottom) * 0.5f, sp.Frame()) == island::HitId::QuotaRow);

  renderer.Shutdown();
  if (SUCCEEDED(comHr)) CoUninitialize();
}

void TestMultiDpiTypographyAndLayout() {
  HRESULT comHr = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  island::IslandRenderer renderer;
  EXPECT(renderer.Initialize());

  island::IslandConfig cfg;
  cfg.isDemoMode = true;
  int64_t nowMs = 1700000000000LL;
  island::IslandState st;
  st.InitFromConfig(cfg, nowMs);
  st.activeConvTitle = "Repair gyp_123_long_conversation_title_that_truncates_with_ellipsis_cleanly";

  island::SpringEngine sp;
  const char* themesToCheck[] = {"macaron:light", "sakura:mocha", "candy:light", "kairos:mocha", "pandora:light", "echo3:mocha"};
  const UINT dpis[] = {96, 144, 192};

  for (const char* tk : themesToCheck) {
    st.themeKey = tk;
    for (const char* lang : {"zh", "en"}) {
      st.lang = lang;
      island::LayoutMetrics lm = renderer.ComputeLayoutMetrics(st);
      sp.SetDimensions(island::SpringEngine::kPillW, island::SpringEngine::kPillH, island::SpringEngine::kCardW, lm.cardH);
      sp.SnapShell(true);
      st.expanded = true;

      for (UINT dpi : dpis) {
        int surfH = static_cast<int>(std::ceil(lm.minWinH));
        EXPECT(renderer.EnsureSurface(410, surfH, dpi));
        EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));

        D2D1_RECT_F afRect{}, closeRect{}, subRect{}, promptRect{}, minusRect{}, plusRect{};
        EXPECT(renderer.GetControlRect(island::HitId::AutoFollowBtn, afRect));
        EXPECT(renderer.GetControlRect(island::HitId::CloseBtn, closeRect));
        EXPECT(renderer.GetControlRect(island::HitId::Subtitle, subRect));
        EXPECT(renderer.GetControlRect(island::HitId::CopyPromptBtn, promptRect));
        EXPECT(renderer.GetControlRect(island::HitId::KeepaliveMinusBtn, minusRect));
        EXPECT(renderer.GetControlRect(island::HitId::KeepalivePlusBtn, plusRect));

        // Row 0 left pill matches right 20x20 icon height & vertical center exactly
        EXPECT(std::abs((afRect.bottom - afRect.top) - 20.0f) < 0.01f);
        EXPECT(std::abs((closeRect.bottom - closeRect.top) - 20.0f) < 0.01f);
        EXPECT(std::abs(((afRect.top + afRect.bottom) * 0.5f) - ((closeRect.top + closeRect.bottom) * 0.5f)) < 0.01f);
        EXPECT(std::abs((minusRect.top + minusRect.bottom) - (plusRect.top + plusRect.bottom)) < 0.01f);
        EXPECT((subRect.bottom - subRect.top) >= 13.0f);
        EXPECT((promptRect.bottom - promptRect.top) >= 27.9f);
      }
    }
  }

  // Verify whitespace-only flash text in comic mode never crashes or produces NaN bounds
  st.themeKey = "kairos:mocha";
  st.lang = "en";
  st.flashedBtn = island::FlashButtonId::CopyPrompt;
  st.flashText = L"   ";
  island::LayoutMetrics lmW = renderer.ComputeLayoutMetrics(st);
  sp.SetDimensions(island::SpringEngine::kPillW, island::SpringEngine::kPillH, island::SpringEngine::kCardW, lmW.cardH);
  sp.SnapShell(true);
  EXPECT(renderer.EnsureSurface(410, static_cast<int>(std::ceil(lmW.minWinH)), 144));
  EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));

  // Verify HibernateD2D resets & cleanly reloads cached font metrics on next render
  renderer.HibernateD2D();
  st.flashedBtn = island::FlashButtonId::None;
  st.flashText.clear();
  EXPECT(renderer.EnsureSurface(410, static_cast<int>(std::ceil(lmW.minWinH)), 144));
  EXPECT(renderer.RenderFrame(st, sp.Frame(), nowMs, island::HitId::None, island::HitId::None));

  renderer.Shutdown();
  if (SUCCEEDED(comHr)) CoUninitialize();
}

void TestWinHttpSlotStateAndSseCap() {
  // 1. Normal call lifecycle closes once at Finish()
  {
    island::WinHttpSlotState s;
    EXPECT(s.BeginCall());
    EXPECT(!s.EndCall());
    EXPECT(s.BeginCall());
    EXPECT(!s.EndCall());
    EXPECT(s.Finish());
    EXPECT(!s.Finish());
    EXPECT(!s.BeginCall());
  }

  // 2. Abort while in-flight (inCall==true) signals abort WITHOUT closing handles cross-thread;
  //    owning thread closes handles once in EndCall() and never double-closes or allows next call
  {
    island::WinHttpSlotState s;
    EXPECT(s.BeginCall());
    EXPECT(s.RequestAbort());
    EXPECT(!s.closed);
    EXPECT(!s.RequestAbort());
    EXPECT(s.EndCall());
    EXPECT(s.closed);
    EXPECT(!s.BeginCall());
    EXPECT(!s.Finish());
  }

  // 3. Abort between WinHTTP calls (inCall==false) defers close to Finish() while rejecting the next BeginCall()
  {
    island::WinHttpSlotState s;
    EXPECT(s.BeginCall());
    EXPECT(!s.EndCall());
    EXPECT(s.RequestAbort());
    EXPECT(!s.closed);
    EXPECT(!s.BeginCall());
    EXPECT(s.Finish());
    EXPECT(s.closed);
    EXPECT(!s.Finish());
    EXPECT(!s.RequestAbort());
  }

  // 4. SseParser enforces strict 2 MiB cap including '\n' separator across multi-line data events
  {
    constexpr size_t kCap = 2u * 1024u * 1024u;
    island::SseParser parser;
    std::vector<std::string> evs;
    std::string halfA(kCap / 2u, 'a');
    std::string halfB((kCap / 2u) - 1u, 'b');
    std::string frame = "data: " + halfA + "\ndata: " + halfB + "\ndata:\n\n";
    parser.FeedBytes(frame, evs);
    EXPECT(evs.size() == 1);
    EXPECT(evs[0].size() == kCap);
  }
}

void CALLBACK TestClosingOnlyCallback(
    HINTERNET,
    DWORD_PTR dwContext,
    DWORD dwInternetStatus,
    LPVOID,
    DWORD) {
  if (dwInternetStatus == WINHTTP_CALLBACK_STATUS_HANDLE_CLOSING && dwContext != 0) {
    HANDLE evt = reinterpret_cast<HANDLE>(dwContext);
    SetEvent(evt);
  }
}

void TestWinHttpAsyncPreSendCloseAndNetClientAbort() {
  // 1. Verify WINHTTP_CALLBACK_STATUS_HANDLE_CLOSING fires promptly even when closing before WinHttpSendRequest
  HINTERNET hSess = WinHttpOpen(
    L"agy-dart-test/1.0",
    WINHTTP_ACCESS_TYPE_NO_PROXY,
    WINHTTP_NO_PROXY_NAME,
    WINHTTP_NO_PROXY_BYPASS,
    WINHTTP_FLAG_ASYNC);
  EXPECT(hSess != nullptr);
  if (hSess) {
    HINTERNET hConn = WinHttpConnect(hSess, L"127.0.0.1", 1, 0);
    EXPECT(hConn != nullptr);
    if (hConn) {
      HINTERNET hReq = WinHttpOpenRequest(
        hConn, L"GET", L"/api/island-stream", nullptr, WINHTTP_NO_REFERER, WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
      EXPECT(hReq != nullptr);
      if (hReq) {
        HANDLE closingEvt = CreateEventW(nullptr, TRUE, FALSE, nullptr);
        EXPECT(closingEvt != nullptr);
        if (closingEvt) {
          DWORD_PTR ctx = reinterpret_cast<DWORD_PTR>(closingEvt);
          EXPECT(WinHttpSetOption(hReq, WINHTTP_OPTION_CONTEXT_VALUE, &ctx, sizeof(ctx)) != FALSE);
          WINHTTP_STATUS_CALLBACK prev = WinHttpSetStatusCallback(
            hReq,
            &TestClosingOnlyCallback,
            WINHTTP_CALLBACK_FLAG_ALL_COMPLETIONS | WINHTTP_CALLBACK_STATUS_HANDLE_CLOSING,
            0);
          EXPECT(prev != WINHTTP_INVALID_STATUS_CALLBACK);
          EXPECT(WinHttpCloseHandle(hReq) != FALSE);
          EXPECT(WaitForSingleObject(closingEvt, 2000) == WAIT_OBJECT_0);
          CloseHandle(closingEvt);
        } else {
          WinHttpCloseHandle(hReq);
        }
      }
      WinHttpCloseHandle(hConn);
    }
    WinHttpCloseHandle(hSess);
  }

  // 2. Rapid stream retarget + concurrent worker requests + Stop() completes promptly without race or hang
  {
    auto t0 = std::chrono::steady_clock::now();
    island::NetClient client(L"127.0.0.1", 1, "test-token", nullptr);
    client.StartStream(true, "");
    for (int i = 0; i < 8; ++i) {
      client.UpdateStreamTarget((i % 2) == 0, "conv-" + std::to_string(i));
      client.FetchSnapshotNowAsync(false);
      client.PostJsonTaggedAsync(i + 1, "/api/handoff", "{\"mode\":\"agent\"}", 1000);
      std::this_thread::sleep_for(std::chrono::milliseconds(5));
    }
    client.Stop();
    auto elapsedMs = std::chrono::duration_cast<std::chrono::milliseconds>(
      std::chrono::steady_clock::now() - t0).count();
    EXPECT(elapsedMs < 4000);
  }
}

void TestMixedDpiDragContinuity() {
  // 1. Active drag across 96 -> 144 -> 96 DPI monitor seam must track physical pixels 1:1 with zero teleportation
  {
    island::MixedDpiDragState s;
    s.dpi = 96;
    RECT startRect{1700, 20, 2110, 88};
    island::BeginMixedDpiDrag(s, POINT{1850, 50}, &startRect);
    EXPECT(s.dragPending && !s.dragMoved);
    EXPECT(s.DipToPx(s.winLeftDip) == 1700 && s.DipToPx(s.winTopDip) == 20);

    // Sub-threshold jitter (<= 3 DIP) must not start dragging
    POINT target{};
    EXPECT(!island::StepMixedDpiDragMove(s, POINT{1852, 51}, target));
    EXPECT(!s.dragMoved);

    // Drag right +200 px onto 144 DPI monitor boundary
    EXPECT(island::StepMixedDpiDragMove(s, POINT{2050, 50}, target));
    EXPECT(s.dragMoved);
    EXPECT(target.x == 1900 && target.y == 20);

    // WM_DPICHANGED fires (96 -> 144 DPI); even if OS passes a shifted suggested rect, active drag stays anchored
    RECT suggested144{1840, 20, 2455, 122};
    EXPECT(island::ApplyMixedDpiChange(s, 144, &suggested144));
    EXPECT(s.dpi == 144);
    EXPECT(s.DipToPx(s.winLeftDip) == 1900 && s.DipToPx(s.winTopDip) == 20);
    EXPECT(s.DipToPx(s.dragStartWinLeftDip) == 1700 && s.DipToPx(s.dragStartWinTopDip) == 20);

    // Immediate +1 px move after DPI transition must move by exactly +1 px (previously teleported +850 px)
    EXPECT(island::StepMixedDpiDragMove(s, POINT{2051, 50}, target));
    EXPECT(target.x == 1901 && target.y == 20);
    EXPECT(s.DipToPx(s.winLeftDip) == 1901 && s.DipToPx(s.winTopDip) == 20);

    // Continue dragging deeper into 144 DPI monitor (+650 px, +30 px)
    EXPECT(island::StepMixedDpiDragMove(s, POINT{2500, 80}, target));
    EXPECT(target.x == 2350 && target.y == 50);

    // Drag back left across seam toward 96 DPI monitor (+100 px, +10 px from original press)
    EXPECT(island::StepMixedDpiDragMove(s, POINT{1950, 60}, target));
    EXPECT(target.x == 1800 && target.y == 30);

    // WM_DPICHANGED fires (144 -> 96 DPI)
    RECT suggested96{1800, 30, 2210, 98};
    EXPECT(island::ApplyMixedDpiChange(s, 96, &suggested96));
    EXPECT(s.dpi == 96);
    EXPECT(s.DipToPx(s.winLeftDip) == 1800 && s.DipToPx(s.winTopDip) == 30);
    EXPECT(s.DipToPx(s.dragStartWinLeftDip) == 1700 && s.DipToPx(s.dragStartWinTopDip) == 20);

    // Return to exact starting cursor position -> exact original physical coordinates (0 px round-trip drift)
    EXPECT(island::StepMixedDpiDragMove(s, POINT{1850, 50}, target));
    EXPECT(target.x == 1700 && target.y == 20);
  }

  // 2. Multi-hop DPI transitions (96 -> 120 -> 144 -> 192 -> 96) on negative left-monitor coordinates
  {
    island::MixedDpiDragState s;
    s.dpi = 96;
    RECT negStart{-1501, -45, -1091, 23};
    island::BeginMixedDpiDrag(s, POINT{-1350, -15}, &negStart);

    POINT target{};
    EXPECT(island::StepMixedDpiDragMove(s, POINT{-1250, -5}, target));
    EXPECT(target.x == -1401 && target.y == -35);

    const UINT hops[] = {120, 144, 192, 96};
    int curX = -1250;
    int curY = -5;
    for (UINT nextDpi : hops) {
      EXPECT(island::ApplyMixedDpiChange(s, nextDpi, nullptr));
      EXPECT(s.dpi == nextDpi);
      curX += 17;
      curY -= 3;
      EXPECT(island::StepMixedDpiDragMove(s, POINT{curX, curY}, target));
      EXPECT(target.x == -1501 + (curX - (-1350)));
      EXPECT(target.y == -45 + (curY - (-15)));
    }
  }

  // 3. Pre-threshold DPI change (dragPending && !dragMoved) rebases start origin cleanly
  {
    island::MixedDpiDragState s;
    s.dpi = 96;
    RECT startRect{500, 100, 910, 168};
    island::BeginMixedDpiDrag(s, POINT{650, 120}, &startRect);
    RECT suggested144{510, 105, 1125, 207};
    EXPECT(island::ApplyMixedDpiChange(s, 144, &suggested144));
    EXPECT(s.DipToPx(s.winLeftDip) == 510 && s.DipToPx(s.winTopDip) == 105);
    EXPECT(s.DipToPx(s.dragStartWinLeftDip) == 510 && s.DipToPx(s.dragStartWinTopDip) == 105);

    POINT target{};
    EXPECT(island::StepMixedDpiDragMove(s, POINT{670, 130}, target));
    EXPECT(target.x == 530 && target.y == 115);
  }

  // 4. Non-drag WM_DPICHANGED honors suggested rect, falls back to physical preservation when null, rejects out-of-range DPI
  {
    island::MixedDpiDragState s;
    s.dpi = 96;
    s.winLeftDip = 400.0;
    s.winTopDip = 50.0;
    RECT suggested{420, 60, 1035, 162};
    EXPECT(island::ApplyMixedDpiChange(s, 144, &suggested));
    EXPECT(s.DipToPx(s.winLeftDip) == 420 && s.DipToPx(s.winTopDip) == 60);
    EXPECT(island::ApplyMixedDpiChange(s, 96, nullptr));
    EXPECT(s.DipToPx(s.winLeftDip) == 420 && s.DipToPx(s.winTopDip) == 60);
    EXPECT(!island::ApplyMixedDpiChange(s, 96, &suggested));
    EXPECT(!island::ApplyMixedDpiChange(s, 48, &suggested));
    EXPECT(!island::ApplyMixedDpiChange(s, 600, &suggested));
  }
}

} // namespace

int main() {
  TestLoopbackValidation();
  TestLogAndDirPathValidation();
  TestHostProcessImagePath();
  TestJsonParserAndSerializer();
  TestThemesAndFormatters();
  TestSpringPhysics();
  TestStateMachineAndSse();
  TestRendererBusyHaloAndHibernate();
  TestCopyControllerAndTooltips();
  TestMultiDpiTypographyAndLayout();
  TestWinHttpSlotStateAndSseCap();
  TestWinHttpAsyncPreSendCloseAndNetClientAbort();
  TestMixedDpiDragContinuity();

  std::printf("[island_unit_tests] total=%d passed=%d failed=%d\n", g_total, g_total - g_failed, g_failed);
  return g_failed == 0 ? 0 : 1;
}
