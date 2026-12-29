#include "state.h"

#include <windows.h>

#include <algorithm>
#include <cmath>

namespace island {

namespace {

int WatermarkRank(std::string_view wm) {
  if (wm == "critical") return 2;
  if (wm == "warn") return 1;
  return 0;
}

std::string NormalizeWatermark(std::string_view raw) {
  std::string low = ToLowerAscii(TrimAscii(raw));
  if (low == "critical" || low == "warn") return low;
  return "ok";
}

std::wstring MakeGenericCompactCommand(bool isZh) {
  return isZh
    ? L"/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。"
    : L"/compact Preserve current task goal, user constraints, modified files, and failing checks; Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue.";
}

} // namespace

bool IsValidTargetConvId(std::string_view raw) {
  std::string s = TrimAscii(raw);
  if (s.empty() || s.size() > 160) return false;
  if (s.find("..") != std::string::npos) return false;
  std::string low = ToLowerAscii(s);
  if (low == "default" || low == "app" || low == "all" || low == "lifetime" ||
      low == "session" || low == "__unbound__" || low == "null" || low == "undefined") {
    return false;
  }
  for (unsigned char c : s) {
    bool ok = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
              (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-';
    if (!ok) return false;
  }
  return true;
}

int64_t NowUtcMs() {
  FILETIME ft{};
  GetSystemTimeAsFileTime(&ft);
  ULARGE_INTEGER uli{};
  uli.LowPart = ft.dwLowDateTime;
  uli.HighPart = ft.dwHighDateTime;
  // Windows FILETIME epoch is 1601-01-01; Unix epoch offset in 100ns ticks:
  constexpr uint64_t kEpochDiff100Ns = 116444736000000000ULL;
  if (uli.QuadPart < kEpochDiff100Ns) return 0;
  return static_cast<int64_t>((uli.QuadPart - kEpochDiff100Ns) / 10000ULL);
}

double NowMonotonicSec() {
  static const double kInvFreq = []() {
    LARGE_INTEGER freq{};
    QueryPerformanceFrequency(&freq);
    return freq.QuadPart > 0 ? (1.0 / static_cast<double>(freq.QuadPart)) : 0.0;
  }();
  LARGE_INTEGER counter{};
  QueryPerformanceCounter(&counter);
  return static_cast<double>(counter.QuadPart) * kInvFreq;
}

void IslandState::InitFromConfig(const IslandConfig& cfg, int64_t nowMs) {
  isDemoMode = cfg.isDemoMode;
  std::string key = cfg.initPalette + ":" + cfg.initTheme;
  themeKey = HasThemeKey(key) ? key : "macaron:light";
  lang = (cfg.initLang == "en") ? "en" : "zh";
  topmost = cfg.initPin;
  showQuota = cfg.initShowQuota;
  hostOnly = cfg.initHostOnly;
  autoLaunch = cfg.initAutoLaunch;
  activeConvId = IsValidTargetConvId(cfg.initConvId) ? TrimAscii(cfg.initConvId) : "";
  ttlSyncedAtMs = nowMs;
  if (isDemoMode) {
    ApplyDemoSeed(nowMs);
  }
}

void IslandState::ApplyDemoSeed(int64_t nowMs) {
  hasUsage = true;
  contextTokens = 86400;
  windowTokens = 200000;
  contextPct = 43;
  watermark = "ok";
  activePhase = "LLM_INFLIGHT";
  isBusy = true;
  ttlRem = 222;
  ttlMax = 300;
  ttlSyncedAtMs = nowMs;
  keepaliveOn = true;
  keepaliveUsed = 1;
  keepaliveMax = 3;
  quotaAvailable = true;
  quotaRefreshing = false;
  quotaStale = false;
  quotaFetchedAt = nowMs;
  quota5hPct = 94;
  quota5hResetAtMs = nowMs + static_cast<int64_t>((3 * 3600 + 6 * 60) * 1000LL);
  quota5hLevel = "ok";
  quotaWkPct = 52;
  quotaWkResetAtMs = nowMs + static_cast<int64_t>((2 * 86400 + 19 * 3600) * 1000LL);
  quotaWkLevel = "ok";
}

std::string IslandState::ResolveTargetConvId() const {
  if (!autoFollow && IsValidTargetConvId(lockedConvId)) return TrimAscii(lockedConvId);
  if (IsValidTargetConvId(activeConvId)) return TrimAscii(activeConvId);
  return "";
}

int IslandState::ComputeLiveTtl(int64_t nowMs) const {
  int live = ttlRem;
  if (live > 0 && !isDemoMode) {
    int64_t diffMs = nowMs - ttlSyncedAtMs;
    if (diffMs > 0) {
      int elapsed = static_cast<int>(diffMs / 1000LL);
      live = std::max(0, live - elapsed);
    }
  }
  return live;
}

bool IslandState::ShouldShowQuotaRow() const {
  return showQuota && quotaAvailable && (quota5hPct >= 0 || quotaWkPct >= 0);
}

std::wstring IslandState::SanitizedConvTitle() const {
  if (activeConvTitle.empty()) return L"";
  std::wstring w = Utf8ToWide(activeConvTitle);
  std::wstring out;
  out.reserve(w.size());
  bool prevSpace = false;
  for (wchar_t c : w) {
    if (c == L'\r' || c == L'\n') {
      if (!prevSpace) {
        out.push_back(L' ');
        prevSpace = true;
      }
    } else {
      out.push_back(c);
      prevSpace = false;
    }
  }
  return TrimWide(out);
}

bool IslandState::HasVisibleSubtitle() const {
  return !SanitizedConvTitle().empty();
}

std::wstring IslandState::FormatSubtitleText() const {
  std::wstring title = SanitizedConvTitle();
  if (title.empty()) return L"";
  std::wstring prefix = autoFollow ? GetUiText("followPrefix", IsZh()) : GetUiText("lockedPrefix", IsZh());
  return prefix + title;
}

std::wstring IslandState::FormatConvTipLabel() const {
  std::wstring title = SanitizedConvTitle();
  if (!title.empty()) return title;
  std::string cid = ResolveTargetConvId();
  if (cid.size() > 8) cid.resize(8);
  return Utf8ToWide(cid);
}

void IslandState::ApplyQuotaJson(const JsonValue* q) {
  if (q && q->IsObject() &&
      q->Get("available") && q->Get("available")->AsBool(false) &&
      q->Get("gemini") && q->Get("gemini")->IsObject()) {
    quotaAvailable = true;
    const JsonValue* ref = q->Get("refreshing");
    quotaRefreshing = ref ? ref->AsBool(false) : false;
    const JsonValue* st = q->Get("stale");
    quotaStale = st ? st->AsBool(false) : false;
    const JsonValue* fa = q->Get("fetchedAt");
    quotaFetchedAt = (fa && fa->IsNumber()) ? fa->AsInt64(0) : 0;

    const JsonValue* gem = q->Get("gemini");
    const JsonValue* b5h = gem->Get("fiveHour");
    if (b5h && b5h->IsObject() &&
        !(b5h->Get("disabled") && b5h->Get("disabled")->AsBool(false)) &&
        b5h->Get("remainingPct") && b5h->Get("remainingPct")->IsNumber()) {
      int pct = static_cast<int>(std::llround(b5h->Get("remainingPct")->AsDouble(0.0)));
      quota5hPct = std::clamp(pct, 0, 100);
      const JsonValue* r5 = b5h->Get("resetAtMs");
      quota5hResetAtMs = (r5 && r5->IsNumber()) ? r5->AsInt64(0) : 0;
      const JsonValue* l5 = b5h->Get("level");
      quota5hLevel = l5 ? NormalizeWatermark(l5->AsString()) : "ok";
    } else {
      quota5hPct = -1;
      quota5hResetAtMs = 0;
      quota5hLevel = "ok";
    }

    const JsonValue* bWk = gem->Get("weekly");
    if (bWk && bWk->IsObject() &&
        !(bWk->Get("disabled") && bWk->Get("disabled")->AsBool(false)) &&
        bWk->Get("remainingPct") && bWk->Get("remainingPct")->IsNumber()) {
      int pct = static_cast<int>(std::llround(bWk->Get("remainingPct")->AsDouble(0.0)));
      quotaWkPct = std::clamp(pct, 0, 100);
      const JsonValue* rW = bWk->Get("resetAtMs");
      quotaWkResetAtMs = (rW && rW->IsNumber()) ? rW->AsInt64(0) : 0;
      const JsonValue* lW = bWk->Get("level");
      quotaWkLevel = lW ? NormalizeWatermark(lW->AsString()) : "ok";
    } else {
      quotaWkPct = -1;
      quotaWkResetAtMs = 0;
      quotaWkLevel = "ok";
    }
  } else {
    quotaAvailable = false;
    const JsonValue* ref = (q && q->IsObject()) ? q->Get("refreshing") : nullptr;
    quotaRefreshing = ref ? ref->AsBool(false) : false;
    quotaStale = false;
    quotaFetchedAt = 0;
    quota5hPct = -1;
    quota5hResetAtMs = 0;
    quota5hLevel = "ok";
    quotaWkPct = -1;
    quotaWkResetAtMs = 0;
    quotaWkLevel = "ok";
  }
}

bool IslandState::CheckQuotaResetCrossed(int64_t nowMs) {
  if (isDemoMode || !ShouldShowQuotaRow() || quotaRefreshing) return false;
  bool crossed =
    (quota5hResetAtMs > 0 && nowMs >= quota5hResetAtMs && quotaFetchedAt > 0 && quotaFetchedAt < quota5hResetAtMs) ||
    (quotaWkResetAtMs > 0 && nowMs >= quotaWkResetAtMs && quotaFetchedAt > 0 && quotaFetchedAt < quotaWkResetAtMs);
  if (!crossed) return false;
  if (lastQuotaResetTriggerMs > 0 && (nowMs - lastQuotaResetTriggerMs) < 180000LL) {
    return false;
  }
  lastQuotaResetTriggerMs = nowMs;
  return true;
}

SnapshotApplyOutcome IslandState::ApplySnapshotJson(std::string_view rawJson, int64_t nowMs) {
  SnapshotApplyOutcome out{};
  if (TrimAscii(rawJson).empty()) return out;

  JsonValue snap;
  if (!ParseJson(rawJson, snap) || !snap.IsObject()) return out;
  const JsonValue* okVal = snap.Get("ok");
  if (!okVal || !okVal->AsBool(false)) return out;

  out.applied = true;
  consecutiveErrors = 0;

  if (const JsonValue* status = snap.Get("status"); status && status->IsObject()) {
    if (const JsonValue* aot = status->Get("alwaysOnTop"); aot && aot->IsBool()) {
      bool nextPin = aot->AsBool(topmost);
      if (topmost != nextPin) {
        topmost = nextPin;
        out.topmostChanged = true;
      }
    }

    if (const JsonValue* ps = status->Get("prefsSeq"); ps && ps->IsNumber()) {
      int64_t pSeq = ps->AsInt64(-1);

      bool canSyncShowQuota =
        !showQuotaPersist.HasPendingOrInFlight() &&
        ((lastPrefsSeq < 0 && !showQuotaPersist.localTouched) ||
         (lastPrefsSeq >= 0 && pSeq > lastPrefsSeq));
      if (canSyncShowQuota) {
        if (const JsonValue* sq = status->Get("showQuota"); sq && sq->IsBool()) {
          bool nextSq = sq->AsBool(showQuota);
          if (showQuota != nextSq) {
            showQuota = nextSq;
            out.showQuotaChanged = true;
          }
        }
      }

      bool canSyncHostOnly =
        !hostOnlyPersist.HasPendingOrInFlight() &&
        ((lastPrefsSeq < 0 && !hostOnlyPersist.localTouched) ||
         (lastPrefsSeq >= 0 && pSeq > lastPrefsSeq));
      if (canSyncHostOnly) {
        if (const JsonValue* ho = status->Get("hostOnly"); ho && ho->IsBool()) {
          bool nextHo = ho->AsBool(hostOnly);
          if (hostOnly != nextHo) {
            hostOnly = nextHo;
            out.hostOnlyChanged = true;
          }
        }
      }

      bool canSyncAutoLaunch =
        !autoLaunchPersist.HasPendingOrInFlight() &&
        ((lastPrefsSeq < 0 && !autoLaunchPersist.localTouched) ||
         (lastPrefsSeq >= 0 && pSeq > lastPrefsSeq));
      if (canSyncAutoLaunch) {
        if (const JsonValue* al = status->Get("autoLaunch"); al && al->IsBool()) {
          bool nextAl = al->AsBool(autoLaunch);
          if (autoLaunch != nextAl) {
            autoLaunch = nextAl;
            out.autoLaunchChanged = true;
          }
        }
      }

      if (lastPrefsSeq >= 0 && pSeq > lastPrefsSeq) {
        const ThemeDef& curTheme = CurrentTheme();
        std::string sPal = curTheme.palette;
        if (const JsonValue* pal = status->Get("palette"); pal && pal->IsString() && !pal->strVal.empty()) {
          sPal = ToLowerAscii(TrimAscii(pal->strVal));
        }
        std::string sThm = curTheme.theme;
        if (const JsonValue* thm = status->Get("theme"); thm && thm->IsString() && !thm->strVal.empty()) {
          sThm = ToLowerAscii(TrimAscii(thm->strVal));
        }
        std::string k = sPal + ":" + sThm;
        if (HasThemeKey(k) && themeKey != k) {
          themeKey = k;
          out.themeChanged = true;
        }
        if (const JsonValue* l = status->Get("lang"); l && l->IsString() && !l->strVal.empty()) {
          std::string sLang = ToLowerAscii(TrimAscii(l->strVal));
          if ((sLang == "zh" || sLang == "en") && lang != sLang) {
            lang = sLang;
            out.langChanged = true;
          }
        }
      }
      lastPrefsSeq = pSeq;
    }

    if (const JsonValue* fs = status->Get("focusSeq"); fs && fs->IsNumber()) {
      int64_t fSeq = fs->AsInt64(-1);
      if (lastFocusSeq >= 0 && fSeq > lastFocusSeq) {
        out.focusRequested = true;
      }
      lastFocusSeq = fSeq;
    }
  }

  std::string prevWatermark = watermark;
  int prevKeepUsed = keepaliveUsed;
  std::string prevTargetConv = ResolveTargetConvId();
  std::string prevTitle = activeConvTitle;

  std::string snapConvId;
  bool hasSnapConvField = snap.Has("activeConversationId");
  if (const JsonValue* cid = snap.Get("activeConversationId"); cid && cid->IsString()) {
    snapConvId = TrimAscii(cid->strVal);
  }
  if (hasSnapConvField && autoFollow) {
    activeConvId = IsValidTargetConvId(snapConvId) ? snapConvId : "";
  }
  if (const JsonValue* titleVal = snap.Get("activeConversationTitle")) {
    bool canApplyTitle = autoFollow || lockedConvId.empty() || (snapConvId == lockedConvId);
    if (canApplyTitle) {
      activeConvTitle = titleVal->IsString() ? TrimAscii(titleVal->strVal) : "";
    }
  } else if (hasSnapConvField && autoFollow && activeConvId.empty()) {
    activeConvTitle.clear();
  }
  out.targetConvChanged = (ResolveTargetConvId() != prevTargetConv);
  out.titleChanged = (activeConvTitle != prevTitle);
  if (const JsonValue* phase = snap.Get("activePhase"); phase && phase->IsString() && !phase->strVal.empty()) {
    activePhase = phase->strVal;
  }
  if (const JsonValue* busy = snap.Get("isBusy"); busy && busy->IsBool()) {
    isBusy = busy->AsBool(false);
  } else {
    isBusy = (activePhase == "LLM_INFLIGHT" || activePhase == "TOOL_RUNNING" || activePhase == "THINKING");
  }

  if (const JsonValue* ka = snap.Get("keepalive"); ka && ka->IsObject()) {
    const JsonValue* en = ka->Get("enabled");
    keepaliveOn = en ? en->AsBool(false) : false;
    const JsonValue* used = ka->Get("usedCount");
    keepaliveUsed = (used && used->IsNumber()) ? used->AsInt(0) : 0;
    const JsonValue* mx = ka->Get("maxCount");
    int m = (mx && mx->IsNumber()) ? mx->AsInt(1) : 1;
    keepaliveMax = std::clamp(m, 1, 20);
  }

  int winTok = 200000;
  if (const JsonValue* wt = snap.Get("windowTokens"); wt && wt->IsNumber() && wt->AsInt(0) > 0) {
    winTok = wt->AsInt(200000);
  }
  windowTokens = winTok;

  if (const JsonValue* hu = snap.Get("hasUsage"); hu && hu->AsBool(false)) {
    hasUsage = true;
    const JsonValue* ct = snap.Get("contextTokens");
    contextTokens = std::max(0, (ct && ct->IsNumber()) ? ct->AsInt(0) : 0);
    const JsonValue* cp = snap.Get("contextPct");
    contextPct = std::clamp((cp && cp->IsNumber()) ? cp->AsInt(0) : 0, 0, 100);
    const JsonValue* wm = snap.Get("watermark");
    watermark = (wm && wm->IsString()) ? NormalizeWatermark(wm->strVal) : "ok";
    const JsonValue* tm = snap.Get("ttlMaxSec");
    ttlMax = (tm && tm->IsNumber() && tm->AsInt(0) >= 30) ? tm->AsInt(300) : 300;
    const JsonValue* tr = snap.Get("ttlRemainingSec");
    if (tr && tr->IsNumber() && tr->AsInt(-1) >= 0) {
      ttlRem = tr->AsInt(-1);
      ttlSyncedAtMs = nowMs;
    } else {
      ttlRem = -1;
    }
  } else {
    hasUsage = false;
    contextTokens = 0;
    contextPct = 0;
    watermark = "ok";
    ttlRem = -1;
  }

  if (snap.Has("quota")) {
    ApplyQuotaJson(snap.Get("quota"));
  }

  if (hasGaugeRendered && !hostHidden) {
    if (WatermarkRank(watermark) > WatermarkRank(prevWatermark)) {
      out.nudgeImpulse = expanded ? 170.0 : 260.0;
    } else if (keepaliveUsed > prevKeepUsed) {
      out.nudgeImpulse = expanded ? 140.0 : 220.0;
    }
  }

  return out;
}

WatchdogPickResult IslandState::PickConversationFromWatchdog(const JsonValue* wd, const JsonValue* status) const {
  WatchdogPickResult res{};
  res.bestId = ResolveTargetConvId();
  res.bestTitle.clear();
  res.activePhase = "IDLE";

  if (wd && wd->IsObject() && autoFollow) {
    std::string candId;
    int64_t bestTs = 0;
    const JsonValue* hf = wd->Get("lastHostFocused");
    if ((!hf || !hf->IsObject()) && status && status->IsObject()) {
      hf = status->Get("lastHostFocused");
    }
    if (hf && hf->IsObject()) {
      const JsonValue* cid = hf->Get("conversationId");
      if (cid && cid->IsString() && !cid->strVal.empty()) {
        const JsonValue* ts = hf->Get("ts");
        int64_t hfTs = (ts && ts->IsNumber()) ? ts->AsInt64(0) : 0;
        if (hfTs >= bestTs) {
          bestTs = hfTs;
          candId = cid->strVal;
          if (const JsonValue* t = hf->Get("title"); t && t->IsString()) {
            res.bestTitle = t->strVal;
          }
        }
      }
    }

    if (const JsonValue* sessions = wd->Get("sessions"); sessions && sessions->IsArray()) {
      for (const JsonValue& s : sessions->arrVal) {
        if (!s.IsObject()) continue;
        if (const JsonValue* sub = s.Get("isSubagent"); sub && sub->AsBool(false)) continue;
        if (const JsonValue* cli = s.Get("isCliSession"); cli && cli->AsBool(false)) continue;
        const JsonValue* cid = s.Get("conversationId");
        if (!cid || !cid->IsString() || cid->strVal.empty()) continue;
        if (const JsonValue* sp = s.Get("subphase"); sp && sp->IsString()) {
          if (sp->strVal == "stale_cleanup" || sp->strVal == "disabled") continue;
        }
        int64_t turnTs = 0;
        if (const JsonValue* lut = s.Get("lastUserTurnTs"); lut && lut->IsNumber() && lut->AsInt64(0) > 0) {
          turnTs = lut->AsInt64(0);
        } else if (!(s.Get("lastTurnSynthetic") && s.Get("lastTurnSynthetic")->AsBool(false))) {
          if (const JsonValue* st = s.Get("startedTs"); st && st->IsNumber() && st->AsInt64(0) > 0) {
            turnTs = st->AsInt64(0);
          } else if (const JsonValue* la = s.Get("lastActivityTs"); la && la->IsNumber()) {
            turnTs = la->AsInt64(0);
          }
        }
        if (turnTs > bestTs) {
          bestTs = turnTs;
          candId = cid->strVal;
          res.bestTitle.clear();
          if (const JsonValue* ct = s.Get("convTitle"); ct && ct->IsString() && !ct->strVal.empty()) {
            res.bestTitle = ct->strVal;
          } else if (const JsonValue* wl = s.Get("workspaceLabel"); wl && wl->IsString() && !wl->strVal.empty()) {
            res.bestTitle = wl->strVal;
          }
        }
      }
    }
    if (!candId.empty()) res.bestId = candId;
  }

  if (wd && wd->IsObject() && !res.bestId.empty()) {
    if (const JsonValue* sessions = wd->Get("sessions"); sessions && sessions->IsArray()) {
      for (const JsonValue& s : sessions->arrVal) {
        if (!s.IsObject()) continue;
        if (const JsonValue* sub = s.Get("isSubagent"); sub && sub->AsBool(false)) continue;
        const JsonValue* cid = s.Get("conversationId");
        if (!cid || !cid->IsString() || cid->strVal != res.bestId) continue;
        if (const JsonValue* ph = s.Get("phase"); ph && ph->IsString() && !ph->strVal.empty()) {
          res.activePhase = ph->strVal;
        }
        if (res.bestTitle.empty()) {
          if (const JsonValue* ct = s.Get("convTitle"); ct && ct->IsString() && !ct->strVal.empty()) {
            res.bestTitle = ct->strVal;
          } else if (const JsonValue* wl = s.Get("workspaceLabel"); wl && wl->IsString() && !wl->strVal.empty()) {
            res.bestTitle = wl->strVal;
          }
        }
        break;
      }
    }
  }
  return res;
}

JsonValue IslandState::BuildLegacyMergedSnapshot(
    const JsonValue* status,
    const WatchdogPickResult& pick,
    const JsonValue* kv) const {
  int winTok = 200000;
  if (kv && kv->IsObject()) {
    if (const JsonValue* mp = kv->Get("modelProfile"); mp && mp->IsObject()) {
      if (const JsonValue* wt = mp->Get("windowTokens"); wt && wt->IsNumber() && wt->AsInt(0) > 0) {
        winTok = wt->AsInt(200000);
      }
    }
  }
  bool hasU = kv && kv->IsObject() &&
              kv->Get("transcriptFound") && kv->Get("transcriptFound")->AsBool(false) &&
              kv->Get("turnsWithUsage") &&
              ((kv->Get("turnsWithUsage")->IsNumber() && kv->Get("turnsWithUsage")->AsInt(0) > 0) ||
               (kv->Get("turnsWithUsage")->IsBool() && kv->Get("turnsWithUsage")->AsBool(false)));
  int curTok = 0;
  if (hasU && kv->Get("currentContextTokens") && kv->Get("currentContextTokens")->IsNumber()) {
    curTok = std::max(0, kv->Get("currentContextTokens")->AsInt(0));
  }
  int pctVal = hasU
    ? std::clamp(static_cast<int>(std::llround((static_cast<double>(curTok) * 100.0) / static_cast<double>(winTok))), 0, 100)
    : 0;
  std::string wmVal = (hasU && kv->Get("watermark") && kv->Get("watermark")->IsString())
    ? NormalizeWatermark(kv->Get("watermark")->strVal)
    : "ok";
  int ttlMaxVal = 300;
  if (kv && kv->IsObject()) {
    if (const JsonValue* ct = kv->Get("cacheTtlSec"); ct && ct->IsNumber() && ct->AsInt(0) > 0) {
      ttlMaxVal = ct->AsInt(300);
    } else if (const JsonValue* et = kv->Get("estimatedTtlSec"); et && et->IsNumber() && et->AsInt(0) > 0) {
      ttlMaxVal = et->AsInt(300);
    }
  }
  int ttlRemVal = -1;
  if (hasU && kv->Get("ttlRemainingSec") && kv->Get("ttlRemainingSec")->IsNumber()) {
    ttlRemVal = std::max(0, static_cast<int>(std::floor(kv->Get("ttlRemainingSec")->AsDouble(0.0))));
  }

  JsonValue kaObj = JsonValue::MakeObject();
  const JsonValue* tk = (kv && kv->IsObject()) ? kv->Get("ttlKeepalive") : nullptr;
  kaObj.Set("enabled", JsonValue::MakeBool(tk && tk->IsObject() && tk->Get("enabled") && tk->Get("enabled")->AsBool(false)));
  kaObj.Set("usedCount", JsonValue::MakeInt(tk && tk->IsObject() && tk->Get("usedCount") ? tk->Get("usedCount")->AsInt(0) : 0));
  kaObj.Set("maxCount", JsonValue::MakeInt(tk && tk->IsObject() && tk->Get("maxCount") ? tk->Get("maxCount")->AsInt(1) : 1));

  JsonValue merged = JsonValue::MakeObject();
  merged.Set("ok", JsonValue::MakeBool(true));
  if (status) merged.Set("status", *status);
  merged.Set("autoFollow", JsonValue::MakeBool(autoFollow));
  merged.Set("activeConversationId", JsonValue::MakeString(pick.bestId));
  merged.Set("activeConversationTitle", JsonValue::MakeString(pick.bestTitle));
  merged.Set("activePhase", JsonValue::MakeString(pick.activePhase));
  merged.Set("isBusy", JsonValue::MakeBool(
    pick.activePhase == "LLM_INFLIGHT" || pick.activePhase == "TOOL_RUNNING" || pick.activePhase == "THINKING"));
  merged.Set("hasUsage", JsonValue::MakeBool(hasU));
  merged.Set("contextTokens", JsonValue::MakeInt(curTok));
  merged.Set("windowTokens", JsonValue::MakeInt(winTok));
  merged.Set("contextPct", JsonValue::MakeInt(pctVal));
  merged.Set("watermark", JsonValue::MakeString(wmVal));
  merged.Set("ttlRemainingSec", JsonValue::MakeInt(ttlRemVal));
  merged.Set("ttlMaxSec", JsonValue::MakeInt(std::max(30, ttlMaxVal)));
  merged.Set("keepalive", std::move(kaObj));
  return merged;
}

CopyUiEffect CopyActionController::OnContextChanged(const IslandState& state) {
  CopyUiEffect eff{};
  ++targetEpoch_;
  if (pending_) {
    pending_ = false;
    activeOpSeq_ = 0;
    activeBtn_ = FlashButtonId::None;
    activeConvId_.clear();
    activeCompactFallback_.clear();
    eff.stopDeadlineTimer = true;
    eff.clearFlash = true;
    eff.scheduleCollapseCheck = true;
  } else if (state.flashedBtn != FlashButtonId::None) {
    eff.clearFlash = true;
  }
  return eff;
}

CopyUiEffect CopyActionController::CancelAll() {
  CopyUiEffect eff{};
  ++targetEpoch_;
  ++nextOpSeq_;
  if (pending_) {
    pending_ = false;
    activeOpSeq_ = 0;
    activeBtn_ = FlashButtonId::None;
    activeConvId_.clear();
    activeCompactFallback_.clear();
    eff.stopDeadlineTimer = true;
    eff.clearFlash = true;
  }
  return eff;
}

CopyUiEffect CopyActionController::Trigger(
    FlashButtonId btn,
    const IslandState& state,
    bool hasNetClient,
    const ClipboardWriteFn& writeClipboard) {
  CopyUiEffect eff{};
  if (btn == FlashButtonId::None) return eff;
  bool isZh = state.IsZh();

  auto writeAndFeedback = [&](std::wstring_view text, const char* okKey) {
    bool wrote = writeClipboard ? writeClipboard(text) : false;
    eff.hasFlash = true;
    eff.flashBtn = btn;
    eff.flashText = GetUiText(wrote ? okKey : "copyClipErr", isZh);
    eff.isBusyFlash = false;
    eff.focusHoldMs = kFeedbackHoldMs;
    eff.scheduleCollapseCheck = true;
  };

  if (state.isDemoMode) {
    if (pending_) {
      pending_ = false;
      activeOpSeq_ = 0;
      eff.stopDeadlineTimer = true;
    }
    ++nextOpSeq_;
    if (btn == FlashButtonId::CopyPrompt) {
      writeAndFeedback(L"[agy-dart] Handoff Prompt Demo", "copied");
    } else if (btn == FlashButtonId::CopyBrief) {
      writeAndFeedback(L"[agy-dart] Live Brief Demo", "copied");
    } else if (btn == FlashButtonId::CopyCompact) {
      writeAndFeedback(MakeGenericCompactCommand(isZh), "copied");
    }
    return eff;
  }

  std::string cid = state.ResolveTargetConvId();

  if (pending_ &&
      activeBtn_ == btn &&
      activeConvId_ == cid &&
      activeIsZh_ == isZh &&
      activeEpoch_ == targetEpoch_) {
    // Coalesce duplicate in-flight click for identical (button, target, lang, epoch)
    return eff;
  }

  if (cid.empty()) {
    if (pending_) {
      pending_ = false;
      activeOpSeq_ = 0;
      activeBtn_ = FlashButtonId::None;
      activeConvId_.clear();
      activeCompactFallback_.clear();
      eff.stopDeadlineTimer = true;
    }
    ++nextOpSeq_;
    if (btn == FlashButtonId::CopyCompact) {
      writeAndFeedback(MakeGenericCompactCommand(isZh), "copiedGeneric");
    } else {
      eff.hasFlash = true;
      eff.flashBtn = btn;
      eff.flashText = GetUiText("copyFail", isZh);
      eff.isBusyFlash = false;
      eff.focusHoldMs = kFeedbackHoldMs;
      eff.scheduleCollapseCheck = true;
    }
    return eff;
  }

  if (!hasNetClient) {
    if (pending_) {
      pending_ = false;
      activeOpSeq_ = 0;
      activeBtn_ = FlashButtonId::None;
      activeConvId_.clear();
      activeCompactFallback_.clear();
      eff.stopDeadlineTimer = true;
    }
    ++nextOpSeq_;
    if (btn == FlashButtonId::CopyCompact) {
      writeAndFeedback(MakeGenericCompactCommand(isZh), "copiedGeneric");
    } else {
      eff.hasFlash = true;
      eff.flashBtn = btn;
      eff.flashText = GetUiText("copyErr", isZh);
      eff.isBusyFlash = false;
      eff.focusHoldMs = kFeedbackHoldMs;
      eff.scheduleCollapseCheck = true;
    }
    return eff;
  }

  int opSeq = ++nextOpSeq_;
  pending_ = true;
  activeOpSeq_ = opSeq;
  activeBtn_ = btn;
  activeConvId_ = cid;
  activeIsZh_ = isZh;
  activeEpoch_ = targetEpoch_;
  activeCompactFallback_ = (btn == FlashButtonId::CopyCompact) ? MakeGenericCompactCommand(isZh) : L"";

  JsonValue body = JsonValue::MakeObject();
  body.Set("scope", JsonValue::MakeString("conversation"));
  body.Set("conversationId", JsonValue::MakeString(cid));
  body.Set("conversationConfirmed", JsonValue::MakeBool(true));
  body.Set("forCopy", JsonValue::MakeBool(true));
  if (btn == FlashButtonId::CopyPrompt) {
    body.Set("mode", JsonValue::MakeString("agent"));
    body.Set("includeHandoffPrompt", JsonValue::MakeBool(true));
  } else if (btn == FlashButtonId::CopyBrief) {
    body.Set("mode", JsonValue::MakeString("full"));
  } else if (btn == FlashButtonId::CopyCompact) {
    body.Set("mode", JsonValue::MakeString("agent"));
  }

  eff.hasFlash = true;
  eff.flashBtn = btn;
  eff.flashText = GetUiText("copyBusy", isZh);
  eff.isBusyFlash = true;
  eff.stopCollapseTimer = true;
  eff.startDeadlineTimer = true;
  eff.deadlineMs = kHandoffTimeoutMs;
  eff.startRequest = true;
  eff.request.opSeq = opSeq;
  eff.request.btn = btn;
  eff.request.route = "/api/handoff";
  eff.request.payload = std::move(body);
  eff.request.timeoutMs = kHandoffTimeoutMs;
  return eff;
}

CopyUiEffect CopyActionController::OnHttpResponse(
    int opSeq,
    const JsonValue* snap,
    const IslandState& state,
    const ClipboardWriteFn& writeClipboard) {
  CopyUiEffect eff{};
  if (!pending_ || opSeq != activeOpSeq_ || activeEpoch_ != targetEpoch_ ||
      state.IsZh() != activeIsZh_ || state.ResolveTargetConvId() != activeConvId_) {
    return eff;
  }

  FlashButtonId btn = activeBtn_;
  std::string expectedCid = activeConvId_;
  bool isZh = activeIsZh_;
  std::wstring compactFallback = activeCompactFallback_;

  pending_ = false;
  activeOpSeq_ = 0;
  activeBtn_ = FlashButtonId::None;
  activeConvId_.clear();
  activeCompactFallback_.clear();

  eff.stopDeadlineTimer = true;
  eff.focusHoldMs = kFeedbackHoldMs;
  eff.scheduleCollapseCheck = true;

  auto finishClip = [&](std::wstring_view text, const char* okKey) {
    bool wrote = writeClipboard ? writeClipboard(text) : false;
    eff.hasFlash = true;
    eff.flashBtn = btn;
    eff.flashText = GetUiText(wrote ? okKey : "copyClipErr", isZh);
    eff.isBusyFlash = false;
  };

  auto finishError = [&](const char* errKey) {
    eff.hasFlash = true;
    eff.flashBtn = btn;
    eff.flashText = GetUiText(errKey, isZh);
    eff.isBusyFlash = false;
  };

  if (btn == FlashButtonId::CopyPrompt) {
    if (!snap || !snap->IsObject()) {
      finishError("copyErr");
      return eff;
    }
    PromptResolveResult pr = ResolvePromptFromHandoff(*snap, expectedCid, isZh);
    if (pr.status == PromptResolveStatus::ServerPrompt && !pr.text.empty()) {
      finishClip(pr.text, "copied");
    } else if (pr.status == PromptResolveStatus::LegacyCompatPrompt && !pr.text.empty()) {
      finishClip(pr.text, "copiedCompat");
    } else if (pr.status == PromptResolveStatus::Unconfirmed) {
      finishError("copyFail");
    } else {
      finishError("copyErr");
    }
    return eff;
  }

  if (btn == FlashButtonId::CopyBrief) {
    if (!snap || !snap->IsObject()) {
      finishError("copyErr");
      return eff;
    }
    if (const JsonValue* okVal = snap->Get("ok"); okVal && !okVal->AsBool(false)) {
      finishError("copyErr");
      return eff;
    }
    const JsonValue* scopeVal = snap->Get("scope");
    const JsonValue* convVal = snap->Get("conversationId");
    if (!scopeVal || !scopeVal->IsString() || TrimAscii(scopeVal->strVal) != "conversation" ||
        !convVal || !convVal->IsString() || TrimAscii(convVal->strVal) != expectedCid) {
      finishError("copyErr");
      return eff;
    }
    const JsonValue* md = snap->Get("markdown");
    if (!md || !md->IsString() || TrimAscii(md->strVal).empty()) {
      finishError("copyErr");
      return eff;
    }
    finishClip(Utf8ToWide(md->strVal), "copied");
    return eff;
  }

  if (btn == FlashButtonId::CopyCompact) {
    if (!snap || !snap->IsObject() ||
        (snap->Has("ok") && !snap->Get("ok")->AsBool(false))) {
      finishClip(compactFallback, "copiedGeneric");
      return eff;
    }
    const JsonValue* scopeVal = snap->Get("scope");
    const JsonValue* convVal = snap->Get("conversationId");
    if (!scopeVal || !scopeVal->IsString() || TrimAscii(scopeVal->strVal) != "conversation" ||
        !convVal || !convVal->IsString() || TrimAscii(convVal->strVal) != expectedCid) {
      finishError("copyErr");
      return eff;
    }
    std::wstring cmd;
    if (const JsonValue* cc = snap->Get("compactCommand"); cc && cc->IsObject()) {
      const char* pref = isZh ? "zh" : "en";
      if (const JsonValue* v = cc->Get(pref); v && v->IsString() && !TrimAscii(v->strVal).empty()) {
        cmd = Utf8ToWide(v->strVal);
      } else if (const JsonValue* vZh = cc->Get("zh"); vZh && vZh->IsString() && !TrimAscii(vZh->strVal).empty()) {
        cmd = Utf8ToWide(vZh->strVal);
      } else if (const JsonValue* vEn = cc->Get("en"); vEn && vEn->IsString() && !TrimAscii(vEn->strVal).empty()) {
        cmd = Utf8ToWide(vEn->strVal);
      }
    }
    if (!cmd.empty()) {
      finishClip(cmd, "copied");
    } else {
      finishClip(compactFallback, "copiedGeneric");
    }
    return eff;
  }

  return eff;
}

CopyUiEffect CopyActionController::OnDeadlineTimeout(
    int opSeq,
    const IslandState& state,
    const ClipboardWriteFn& writeClipboard) {
  CopyUiEffect eff{};
  if (!pending_ || opSeq != activeOpSeq_ || activeEpoch_ != targetEpoch_ ||
      state.IsZh() != activeIsZh_ || state.ResolveTargetConvId() != activeConvId_) {
    return eff;
  }

  FlashButtonId btn = activeBtn_;
  bool isZh = activeIsZh_;
  std::wstring compactFallback = activeCompactFallback_;

  pending_ = false;
  activeOpSeq_ = 0;
  activeBtn_ = FlashButtonId::None;
  activeConvId_.clear();
  activeCompactFallback_.clear();
  ++nextOpSeq_;

  eff.stopDeadlineTimer = true;
  eff.focusHoldMs = kFeedbackHoldMs;
  eff.scheduleCollapseCheck = true;

  if (btn == FlashButtonId::CopyCompact) {
    bool wrote = writeClipboard ? writeClipboard(compactFallback) : false;
    eff.hasFlash = true;
    eff.flashBtn = btn;
    eff.flashText = GetUiText(wrote ? "copiedGeneric" : "copyClipErr", isZh);
    eff.isBusyFlash = false;
  } else {
    eff.hasFlash = true;
    eff.flashBtn = btn;
    eff.flashText = GetUiText("copyTimeout", isZh);
    eff.isBusyFlash = false;
  }
  return eff;
}

} // namespace island
