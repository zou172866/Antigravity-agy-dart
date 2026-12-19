
    const CAT_I18N_KEYS = {
      images: 'catImages',
      documents: 'catDocuments',
      code: 'catCode',
      models3d: 'catModels3d',
      music: 'catMusic',
      video: 'catVideo',
      archives: 'catArchives'
    };

    const SEG_I18N_KEYS = {
      thinking: 'segThinking',
      fileReads: 'segFileReads',
      toolResults: 'segToolResults',
      assistant: 'segAssistant',
      user: 'segUser',
      toolCalls: 'segToolCalls',
      media: 'segMedia'
    };

    const SOURCE_I18N_KEYS = {
      empirical: 'srcEmpirical',
      explicit: 'srcExplicit',
      profile: 'srcProfile',
      transcript: 'srcTranscript',
      history: 'srcHistory',
      session: 'srcSession'
    };

    const BUST_CAUSE_I18N_KEYS = {
      ttl_idle_expiry: 'bustTtl',
      compaction_or_truncation: 'bustCompact',
      model_switch: 'bustModel',
      system_injection: 'bustSysMsg',
      multimodal_media: 'bustMedia',
      prefix_drift: 'bustDrift'
    };

    const BUST_READ_STATE_I18N_KEYS = {
      zero: 'bustReadZero',
      partial: 'bustReadPartial',
      unreported: 'bustReadUnreported'
    };

    let currentLang = detectInitialLang();
    let currentScope = 'conversation';
    let cachedStats = null;
    let cachedCutoffMeta = null;
    let cachedGhost = null;
    let cachedKv = null;
    let cachedResume = null;
    let cachedDoctor = null;
    let cachedSafetyAudit = null;
    let safetyUserExpanded = null;
    let safetyHandoffGuided = false;
    let safetyHandoffAutoCopied = false;
    let safetyAuditTimer = null;
    let safetyAuditInitDone = false;
    let lastSafetyAuditFetchMs = 0;
    let cachedCompactAdvice = 'none';
    let cachedLastUpdatedDate = null;
    let cachedDisconnectedErr = null;
    let cachedConvId = '';
    let selectedConvOverride = '';
    let inferredFallbackConvId = '';
    let workspaceMismatchNativeId = '';
    let workspaceMismatchNativeCwd = '';
    let workspaceMismatchNativeWsLabel = '';
    let lastNotifiedWorkspaceKey = '';
    let pendingWorkspaceReconcile = false;
    let wsChangeSeq = 0;
    let cachedHostWorkspacePaths = null;
    let hostWorkspaceInitStarted = false;
    const HOST_WORKSPACE_TIMEOUT_MS = 200;
    const CONSUMED_JUMPS_STORAGE_KEY = 'agy-dart-consumed-jumps';
    const consumedJumpIds = new Set();
    try {
      if (typeof sessionStorage !== 'undefined' && sessionStorage && typeof sessionStorage.getItem === 'function') {
        const rawStored = sessionStorage.getItem(CONSUMED_JUMPS_STORAGE_KEY);
        if (rawStored) {
          const parsedStored = JSON.parse(rawStored);
          if (Array.isArray(parsedStored)) {
            parsedStored.slice(-32).forEach((id) => {
              if (typeof id === 'string' && id) consumedJumpIds.add(id);
            });
          }
        }
      }
    } catch {}
    const claimingJumpIds = new Set();
    const localOriginatedJumpIds = new Set();
    function rememberBoundedId(setObj, id, maxSize = 64) {
      if (!id) return;
      setObj.add(id);
      if (setObj.size > maxSize) {
        const oldest = setObj.values().next().value;
        if (oldest !== undefined) setObj.delete(oldest);
      }
      if (setObj === consumedJumpIds) {
        try {
          if (typeof sessionStorage !== 'undefined' && sessionStorage && typeof sessionStorage.setItem === 'function') {
            sessionStorage.setItem(CONSUMED_JUMPS_STORAGE_KEY, JSON.stringify(Array.from(consumedJumpIds).slice(-32)));
          }
        } catch {}
      }
    }
    let pendingJumpFallbackTimer = null;
    let pendingJumpFallbackId = '';
    let focusFollowupTimer = null;
    let jumpPillFlashTimer = null;
    let lastFlashedPillEl = null;
    let jumpActionSeq = 0;
    let cachedHandoffData = null;
    let cachedHandoffSnapshot = null;
    let handoffLoading = false;
    let cachedWatchdog = null;
    let cachedQuotaState = null;
    let quotaManualRefreshing = false;
    let lastQuotaResetAutoTriggerMs = 0;
    let wdLiveState = null;
    let wdLiveTimer = null;
    let wdCopyResetTimer = null;
    let isProtectionPaused = false;
    let kvTtlState = null;
    let kvTtlTimer = null;
    let pollTimer = null;
    let popoutTickerWorker = null;
    let lastAutoPollTriggerMs = 0;
    let consecutiveRefreshFailures = 0;
    let statsLastSuccessAt = 0;
    let statsConsecutiveFailures = 0;
    let statsLastError = null;
    let kvLastSuccessAt = 0;
    let kvConsecutiveFailures = 0;
    let kvLastError = null;
    let hostSwitchWatchTimer = null;
    let containerRevealObserver = null;
    let lastContainerWasHidden = false;
    let hostSwitchListenersBound = false;
    let lastDoctorFetchMs = 0;
    const DOCTOR_AUTO_POLL_INTERVAL_MS = 15000;
    const HOST_SWITCH_WATCH_MS = 200;
    let handoffDrawerOpen = false;
    let lastHandoffMarkdown = '';
    let handoffCopyResetTimer = null;
    let handoffPromptCopyResetTimer = null;
    let handoffCompactCopyResetTimer = null;
    let guidanceHandoffCopyResetTimer = null;
    const HANDOFF_PROMPT_SHARED = globalThis.__AGY_DART_HANDOFF_PROMPT__;
    const HANDOFF_GREETING_MODES = HANDOFF_PROMPT_SHARED.HANDOFF_GREETING_MODES;
    const HANDOFF_GREETING_CUSTOM_MAX_CHARS = HANDOFF_PROMPT_SHARED.HANDOFF_GREETING_CUSTOM_MAX_CHARS;
    const HANDOFF_GREETING_PRESETS = HANDOFF_PROMPT_SHARED.HANDOFF_GREETING_PRESETS;

    function sanitizeHandoffGreetingCustomClient(raw) {
      return HANDOFF_PROMPT_SHARED.sanitizeHandoffGreetingCustom(raw);
    }

    function normalizeHandoffGreetingPrefClient(raw) {
      return HANDOFF_PROMPT_SHARED.normalizeHandoffGreetingPref(raw);
    }

    function readStoredHandoffGreetingPref() {
      try {
        if (typeof localStorage !== 'undefined' && localStorage) {
          const raw = localStorage.getItem(HANDOFF_GREETING_STORAGE_KEY);
          if (raw) return normalizeHandoffGreetingPrefClient(raw);
        }
      } catch {}
      return { mode: 'baby', custom: '' };
    }

    function persistHandoffGreetingPrefLocal(pref) {
      const norm = normalizeHandoffGreetingPrefClient(pref);
      try {
        if (typeof localStorage !== 'undefined' && localStorage) {
          localStorage.setItem(HANDOFF_GREETING_STORAGE_KEY, JSON.stringify(norm));
        }
      } catch {}
      return norm;
    }

    let cachedHandoffGreeting = readStoredHandoffGreetingPref();
    let lastSyncedHandoffGreeting = null;
    let handoffGreetingActionSeq = 0;
    let inFlightHandoffGreetingCount = 0;
    let handoffGreetingCustomDirty = false;
    let handoffGreetingCustomDebounceTimer = null;
    let uiAppearanceActionSeq = 0;
    let inFlightUiAppearanceCount = 0;
    let autoSyncedInitialAppearance = false;
    let lastSyncedUiAppearanceKey = '';
    let errorViewerOpen = false;
    let currentGuidanceErrorDetail = null;
    let currentGuidanceErrorIsPrevious = false;
    let handoffFetchSeq = 0;
    let rescueCopySeq = 0;
    let lastObservedWatchdogIncidentKey = '';
    let refreshSeq = 0;
    let watchdogRenderSeq = 0;
    let watchdogActionSeq = 0;
    let inFlightWatchdogActionCount = 0;
    let latestStartedWatchdogActionSeq = 0;
    let latestAppliedWatchdogActionSeq = 0;
    let sawOutOfOrderWatchdogAction = false;
    let pendingCustomOverrideConvId = '';
    const GITHUB_REPO_URL = 'https://github.com/zou172866/Antigravity-agy-dart';
    const GITHUB_RELEASES_URL = GITHUB_REPO_URL + '/releases';
    const GH_STAR_CLI_CMD = 'gh api -X PUT /user/starred/zou172866/Antigravity-agy-dart';
    let cachedStarPrompt = null;
    let starPromptResolvedLocally = false;
    let starCopyHideTimer = null;
    let versionReloadTimer = null;
    const versionCheckState = {
      checking: false,
      updating: false,
      updated: false,
      manual: false,
      available: null,
      lastCheck: null,
      lastUpdate: null,
      refreshedNoticeVersion: '',
      dismissedVersion: '',
      dismissedAutoNoticeVersion: '',
      autoUpdatedNotice: null,
      autoUpdateInstall: { enabled: false, source: 'default' },
      autoUpdateToggling: false,
      reloadPending: false
    };

    const POPOUT_WINDOW_TITLE = 'agy-dart Companion';
    const POPOUT_POLL_INTERVAL_MS = 1200;
    const POPOUT_HANDOFF_FRESH_MS = 5000;
    const AUTO_REFRESH_TIMEOUT_MS = 6500;
    const WAKEUP_PREEMPT_STALE_MS = 1500;
    const POPOUT_NEW_SEEN_STORAGE_KEY = 'agy-dart-popout-new-seen';
    const HOST_FOCUS_INTERACT_DEBOUNCE_MS = 800;
    function readPopoutNewSeen() {
      try {
        if (typeof localStorage !== 'undefined' && localStorage) {
          return localStorage.getItem(POPOUT_NEW_SEEN_STORAGE_KEY) === '1';
        }
      } catch {}
      return false;
    }
    function markPopoutNewSeen() {
      popoutNewSeen = true;
      try {
        if (typeof localStorage !== 'undefined' && localStorage) {
          localStorage.setItem(POPOUT_NEW_SEEN_STORAGE_KEY, '1');
        }
      } catch {}
    }
    let popoutNewSeen = readPopoutNewSeen();
    let popoutOpening = false;
    let popoutAlwaysOnTop = false;
    let popoutAlwaysOnTopSupported = false;
    let popoutShowQuota = true;
    let popoutPinBusy = false;
    let framelessIslandExpanded = false;
    let framelessIslandLocked = false;
    let framelessHostOnly = true;
    let framelessAutoLaunch = false;
    let framelessLastPrefsSeq = -1;
    let framelessLastFocusSeq = -1;
    let framelessHoverExpandTimer = null;
    let framelessHoverCollapseTimer = null;
    let framelessResizeTimer = null;
    let framelessSseAbortController = null;
    let framelessSseReconnectTimer = null;
    let framelessSseBackoffMs = 1000;
    let framelessSseRunning = false;
    let framelessListenersBound = false;
    let framelessResizeObserver = null;
    let framelessLastBoundsKey = '';
    let framelessActiveTitle = '';
    let framelessDragSuppressClickUntil = 0;
    let framelessSuppressHoverExpandUntil = 0;
    let framelessSuppressDblClickUntil = 0;
    let framelessMouseEnterHandler = null;
    let framelessMouseLeaveHandler = null;
    let framelessExternalClickHandler = null;
    let framelessAppearanceToggleHandler = null;
    let framelessKeydownHandler = null;
    let framelessWindowBlurHandler = null;
    let popoutFeedbackTimer = null;
    let popoutFeedbackTipKey = '';
    let popoutFeedbackLabelKey = '';
    let lastHandoffLoadedMs = 0;
    let popoutQuickHandoffBusyKind = '';
    let popoutQuickPromptResetTimer = null;
    let popoutQuickBriefResetTimer = null;
    let popoutQuickCompactResetTimer = null;
    let popoutQuickActionSeq = 0;
    let lastAppliedHostFocusTs = 0;
    let lastAutoFollowAnchorTs = 0;
    let pendingHostFocusEvent = false;
    let lastHostFocusInteractMs = 0;
    let lastHostFocusInteractConvId = '';
    let lastDocHiddenForFocus = typeof document !== 'undefined' ? Boolean(document.hidden) : false;
    const knownHostFocusTitles = new Map();

    function rememberHostFocusTitle(convId, title) {
      const cid = typeof convId === 'string' ? convId.trim() : '';
      const clean = typeof title === 'string' ? title.trim() : '';
      if (!cid || !clean) return;
      if (knownHostFocusTitles.has(cid)) {
        knownHostFocusTitles.delete(cid);
      } else if (knownHostFocusTitles.size >= 32) {
        const oldest = knownHostFocusTitles.keys().next().value;
        if (oldest !== undefined) knownHostFocusTitles.delete(oldest);
      }
      knownHostFocusTitles.set(cid, clean);
    }

    function isPopoutCompanionMode() {
      try {
        const params = new URLSearchParams(window.location?.search || '');
        return params.get('popout') === '1';
      } catch {
        return false;
      }
    }

    function isFramelessIslandMode() {
      if (!isPopoutCompanionMode()) return false;
      try {
        const params = new URLSearchParams(window.location?.search || '');
        if (params.get('frameless') === '1') return true;
      } catch {}
      try {
        const rootEl = typeof document !== 'undefined' ? document.documentElement : null;
        if (rootEl && typeof rootEl.getAttribute === 'function' && rootEl.getAttribute('data-frameless') === '1') {
          return true;
        }
      } catch {}
      return false;
    }

    function getFramelessNativeBridge() {
      try {
        const handler =
          typeof window !== 'undefined' &&
          window.webkit &&
          window.webkit.messageHandlers &&
          window.webkit.messageHandlers.agyIsland;
        if (handler && typeof handler.postMessage === 'function') {
          return handler;
        }
      } catch {}
      return null;
    }

    function postFramelessIslandMessage(payload) {
      const bridge = getFramelessNativeBridge();
      if (!bridge || !payload || typeof payload !== 'object') return false;
      try {
        bridge.postMessage(payload);
        return true;
      } catch {
        return false;
      }
    }

    function isFramelessComicPalette() {
      return currentPaletteMode === 'kairos' || currentPaletteMode === 'pandora' || currentPaletteMode === 'echo3';
    }

    function measureFramelessExpandedHeight() {
      const fallback = popoutShowQuota ? 258 : 216;
      try {
        const shell = typeof document !== 'undefined' && typeof document.querySelector === 'function'
          ? document.querySelector('.shell')
          : null;
        if (shell) {
          const rectH = typeof shell.getBoundingClientRect === 'function' ? Number(shell.getBoundingClientRect()?.height || 0) : 0;
          const scrollH = Number(shell.scrollHeight || 0);
          let raw = Math.ceil(Math.max(rectH, scrollH));
          const fold = document.getElementById('appearance-menu-fold');
          const popover = fold && fold.open ? document.getElementById('appearance-menu-popover') : null;
          if (popover && typeof popover.getBoundingClientRect === 'function') {
            const popRect = popover.getBoundingClientRect();
            const popBottom = Number(popRect?.bottom || 0);
            if (Number.isFinite(popBottom) && popBottom > raw) {
              raw = Math.ceil(popBottom + 6);
            }
          }
          if (Number.isFinite(raw) && raw >= 120) {
            return Math.max(172, Math.min(460, raw + 2));
          }
        }
      } catch {}
      return fallback;
    }

    function syncFramelessIslandBounds({ animate = true, force = false } = {}) {
      if (!isFramelessIslandMode()) return false;
      const comic = isFramelessComicPalette();
      const width = framelessIslandExpanded ? 348 : 276;
      const height = framelessIslandExpanded ? measureFramelessExpandedHeight() : 36;
      const radius = comic ? 0 : (framelessIslandExpanded ? 16 : 18);
      const key = `${framelessIslandExpanded ? 1 : 0}:${framelessIslandLocked ? 1 : 0}:${width}:${height}:${radius}`;
      if (!force && key === framelessLastBoundsKey) return false;
      framelessLastBoundsKey = key;
      return postFramelessIslandMessage({
        type: 'resize',
        width,
        height,
        radius,
        expanded: framelessIslandExpanded,
        locked: framelessIslandLocked,
        animate: Boolean(animate)
      });
    }

    function scheduleFramelessBoundsRecheck(delayMs = 36) {
      if (!isFramelessIslandMode()) return;
      if (framelessResizeTimer !== null) {
        clearTimeout(framelessResizeTimer);
        framelessResizeTimer = null;
      }
      framelessResizeTimer = setTimeout(() => {
        framelessResizeTimer = null;
        if (isFramelessIslandMode() && framelessIslandExpanded) {
          syncFramelessIslandBounds({ animate: false });
        }
      }, delayMs);
    }

    function renderFramelessControls() {
      if (!isFramelessIslandMode()) return;
      const rootEl = typeof document !== 'undefined' ? document.documentElement : null;
      if (rootEl && typeof rootEl.setAttribute === 'function') {
        rootEl.setAttribute('data-frameless', '1');
        rootEl.setAttribute('data-island-state', framelessIslandExpanded ? 'expanded' : 'collapsed');
      }
      const capsuleBar = document.getElementById('island-capsule-bar');
      const stripEl = document.getElementById('island-frameless-strip');
      if (capsuleBar) setElClass(capsuleBar, 'hidden', framelessIslandExpanded);
      if (stripEl) setElClass(stripEl, 'hidden', !framelessIslandExpanded);

      const syncMicroBtn = (id, active, onKey, offKey) => {
        const el = document.getElementById(id);
        if (!el) return;
        const tip = t(active ? onKey : offKey);
        el.title = tip;
        if (el.dataset) el.dataset.active = active ? '1' : '0';
        if (typeof el.setAttribute === 'function') {
          el.setAttribute('data-active', active ? '1' : '0');
          el.setAttribute('aria-label', tip);
          el.setAttribute('aria-pressed', active ? 'true' : 'false');
        }
      };

      syncMicroBtn('island-lock-btn', framelessIslandLocked, 'islandLockOnTip', 'islandLockOffTip');
      syncMicroBtn('island-pin-btn', popoutAlwaysOnTop, 'popoutPinOnTip', 'popoutPinOffTip');
      syncMicroBtn('island-hostonly-btn', framelessHostOnly, 'islandHostOnlyOnTip', 'islandHostOnlyOffTip');
      syncMicroBtn('island-quota-btn', popoutShowQuota, 'islandQuotaOnTip', 'islandQuotaOffTip');
      syncMicroBtn('island-autolaunch-btn', framelessAutoLaunch, 'islandAutoLaunchOnTip', 'islandAutoLaunchOffTip');

      const collapseBtn = document.getElementById('island-collapse-btn');
      if (collapseBtn) {
        const collapseTip = t('islandCollapseTip');
        collapseBtn.title = collapseTip;
        if (typeof collapseBtn.setAttribute === 'function') collapseBtn.setAttribute('aria-label', collapseTip);
      }
      const closeBtn = document.getElementById('island-close-btn');
      if (closeBtn) {
        const closeTip = t('islandCloseTip');
        closeBtn.title = closeTip;
        if (typeof closeBtn.setAttribute === 'function') closeBtn.setAttribute('aria-label', closeTip);
      }
      const dragEl = document.getElementById('island-frameless-drag');
      if (dragEl) dragEl.title = t('islandDragTip');
      if (capsuleBar) capsuleBar.title = t('islandCapsuleTip');
    }

    function renderFramelessCapsule() {
      if (!isFramelessIslandMode()) return;
      const pctEl = document.getElementById('island-capsule-pct');
      const fillEl = document.getElementById('island-capsule-fill');
      const ttlEl = document.getElementById('island-capsule-ttl');
      const dotEl = document.getElementById('island-capsule-dot');
      const stripDotEl = document.getElementById('island-strip-dot');
      const titleEl = document.getElementById('island-frameless-title');

      const parseStrictNum = (v) => {
        if (v === null || v === undefined || typeof v === 'boolean') return NaN;
        if (typeof v === 'string' && v.trim() === '') return NaN;
        const n = Number(v);
        return Number.isFinite(n) ? n : NaN;
      };
      const hasUsage = Boolean(cachedKv?.transcriptFound && cachedKv?.turnsWithUsage);
      const explicitContextPercent = parseStrictNum(cachedKv?.contextPercent);
      const explicitPct = Number.isFinite(explicitContextPercent)
        ? explicitContextPercent
        : parseStrictNum(cachedKv?.contextPct);
      const curTok = parseStrictNum(cachedKv?.currentContextTokens);
      const rawWinTok = parseStrictNum(cachedKv?.modelProfile?.windowTokens);
      const winTok = Number.isFinite(rawWinTok) && rawWinTok > 0 ? rawWinTok : 200000;
      const derivedPct =
        Number.isFinite(curTok) && curTok >= 0 && winTok > 0 ? (curTok / winTok) * 100 : NaN;
      const rawPct = Number.isFinite(explicitPct) ? explicitPct : derivedPct;
      const hasPct = Boolean(hasUsage && Number.isFinite(rawPct));
      const clampedPct = hasPct ? Math.max(0, Math.min(100, rawPct)) : 0;
      let level = 'ok';
      const wm = String(cachedKv?.watermark || '').toLowerCase();
      if (wm === 'critical' || clampedPct >= 85) level = 'critical';
      else if (wm === 'warn' || wm === 'high' || clampedPct >= 65) level = 'warn';

      const busy = isCurrentConversationTurnActive();
      if (pctEl) pctEl.textContent = hasPct ? `${Math.round(clampedPct)}%` : '--%';
      if (fillEl) {
        fillEl.style.width = `${clampedPct.toFixed(1)}%`;
        if (typeof fillEl.setAttribute === 'function') fillEl.setAttribute('data-level', level);
      }
      for (const d of [dotEl, stripDotEl]) {
        if (!d) continue;
        if (typeof d.setAttribute === 'function') d.setAttribute('data-level', level);
        setElClass(d, 'is-busy', busy);
      }

      if (ttlEl) {
        const snap = kvTtlState ? computeLocalTtlSnapshot(kvTtlState) : null;
        if (busy) {
          ttlEl.textContent = t('islandCapsuleBusy');
        } else if (snap && snap.ttlStatus === 'expired') {
          ttlEl.textContent = t('islandCapsuleExpired');
        } else if (snap && Number.isFinite(snap.remainingSec)) {
          ttlEl.textContent = fmtSec(snap.remainingSec);
        } else {
          ttlEl.textContent = t('islandCapsuleReady');
        }
      }

      if (titleEl) {
        const resolvedTitle =
          (typeof framelessActiveTitle === 'string' && framelessActiveTitle.trim()) ||
          (() => {
            try {
              const activeId = getActiveConversationId();
              if (activeId && typeof resolveConversationTargetLabel === 'function') {
                return resolveConversationTargetLabel(activeId, cachedWatchdog) || '';
              }
            } catch {}
            return '';
          })() ||
          'agy-dart';
        titleEl.textContent = resolvedTitle;
        titleEl.title = resolvedTitle;
      }
    }

    function expandFramelessIsland({ lock = false, animate = true } = {}) {
      if (!isFramelessIslandMode()) return;
      if (framelessHoverCollapseTimer !== null) {
        clearTimeout(framelessHoverCollapseTimer);
        framelessHoverCollapseTimer = null;
      }
      if (framelessHoverExpandTimer !== null) {
        clearTimeout(framelessHoverExpandTimer);
        framelessHoverExpandTimer = null;
      }
      framelessSuppressHoverExpandUntil = 0;
      framelessIslandExpanded = true;
      if (lock) {
        framelessIslandLocked = true;
        postFramelessIslandMessage({ type: 'setLocked', locked: true });
      }
      renderFramelessControls();
      renderFramelessCapsule();
      syncFramelessIslandBounds({ animate, force: true });
      scheduleFramelessBoundsRecheck(40);
    }

    function collapseFramelessIsland({ force = false, animate = true, suppressHoverUntilExit = false } = {}) {
      if (!isFramelessIslandMode()) return;
      if (framelessHoverExpandTimer !== null) {
        clearTimeout(framelessHoverExpandTimer);
        framelessHoverExpandTimer = null;
      }
      if (framelessHoverCollapseTimer !== null) {
        clearTimeout(framelessHoverCollapseTimer);
        framelessHoverCollapseTimer = null;
      }
      const appearanceFold = document.getElementById('appearance-menu-fold');
      if (!force) {
        if (framelessIslandLocked || popoutQuickHandoffBusyKind || (appearanceFold && appearanceFold.open)) {
          return;
        }
      } else {
        if (appearanceFold && appearanceFold.open) {
          if (typeof appearanceMenu !== 'undefined' && typeof appearanceMenu.close === 'function') {
            appearanceMenu.close(false);
          } else {
            appearanceFold.open = false;
          }
        }
        if (suppressHoverUntilExit) {
          framelessSuppressHoverExpandUntil = Date.now() + 900;
        }
      }
      framelessIslandExpanded = false;
      if (force && framelessIslandLocked) {
        framelessIslandLocked = false;
        postFramelessIslandMessage({ type: 'setLocked', locked: false });
      }
      renderFramelessControls();
      renderFramelessCapsule();
      syncFramelessIslandBounds({ animate, force: true });
    }

    function handleFramelessCapsuleClick(ev) {
      if (!isFramelessIslandMode()) return;
      if (Date.now() < framelessDragSuppressClickUntil) {
        if (ev && typeof ev.preventDefault === 'function') ev.preventDefault();
        return;
      }
      framelessSuppressHoverExpandUntil = 0;
      expandFramelessIsland({ lock: false });
    }

    function handleFramelessDragMouseDown(ev) {
      if (!isFramelessIslandMode() || !ev || ev.button !== 0) return;
      const isStripDrag = Boolean(ev.currentTarget && ev.currentTarget.id === 'island-frameless-drag');
      if (isStripDrag && Number(ev.detail) >= 2) {
        if (typeof ev.preventDefault === 'function') ev.preventDefault();
        framelessSuppressDblClickUntil = Date.now() + 400;
        toggleFramelessIslandLock();
        return;
      }
      if (!getFramelessNativeBridge()) return;
      const isCapsuleDotDrag = Boolean(ev.target && ev.target.id === 'island-capsule-dot');
      if (isStripDrag || isCapsuleDotDrag) {
        framelessDragSuppressClickUntil = Date.now() + 350;
        postFramelessIslandMessage({ type: 'startDrag' });
      }
    }

    function handleFramelessDragDoubleClick(ev) {
      if (!isFramelessIslandMode()) return;
      if (Date.now() < framelessSuppressDblClickUntil) {
        if (ev && typeof ev.preventDefault === 'function') ev.preventDefault();
        return;
      }
      toggleFramelessIslandLock();
    }

    function toggleFramelessIslandLock() {
      if (!isFramelessIslandMode()) return;
      framelessIslandLocked = !framelessIslandLocked;
      postFramelessIslandMessage({ type: 'setLocked', locked: framelessIslandLocked });
      if (framelessIslandLocked && !framelessIslandExpanded) {
        expandFramelessIsland({ lock: true });
      } else {
        renderFramelessControls();
      }
    }

    async function toggleFramelessHostOnly() {
      if (!isFramelessIslandMode()) return;
      const next = !framelessHostOnly;
      try {
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify({ action: 'setHostOnly', enabled: next })
        });
        const data = res && res.ok ? await res.json().catch(() => null) : null;
        if (data && data.ok) {
          framelessHostOnly = Boolean(data.hostOnly);
          postFramelessIslandMessage({ type: 'setHostOnly', enabled: framelessHostOnly });
          renderFramelessControls();
        }
      } catch {}
    }

    async function toggleFramelessShowQuota() {
      if (!isFramelessIslandMode()) return;
      const next = !popoutShowQuota;
      try {
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify({ action: 'setShowQuota', enabled: next })
        });
        const data = res && res.ok ? await res.json().catch(() => null) : null;
        if (data && data.ok) {
          popoutShowQuota = Boolean(data.showQuota);
          if (typeof renderQuotaUi === 'function') renderQuotaUi();
          renderFramelessControls();
          scheduleFramelessBoundsRecheck(24);
        }
      } catch {}
    }

    async function toggleFramelessAutoLaunch() {
      if (!isFramelessIslandMode()) return;
      const next = !framelessAutoLaunch;
      try {
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify({ action: 'setAutoLaunch', enabled: next })
        });
        const data = res && res.ok ? await res.json().catch(() => null) : null;
        if (data && data.ok) {
          framelessAutoLaunch = Boolean(data.autoLaunch);
          renderFramelessControls();
        }
      } catch {}
    }

    function closeFramelessIsland() {
      if (!postFramelessIslandMessage({ type: 'close' })) {
        try {
          window.close?.();
        } catch {}
      }
    }

    function applyIslandStreamPayload(payload) {
      if (!isFramelessIslandMode() || !payload || typeof payload !== 'object') return false;
      if (typeof payload.activeConversationTitle === 'string') {
        framelessActiveTitle = payload.activeConversationTitle.trim();
      }
      const st = payload.status && typeof payload.status === 'object' ? payload.status : null;
      if (st) {
        const nextPrefsSeq = Number.isFinite(Number(st.prefsSeq)) ? Number(st.prefsSeq) : -1;
        const firstSync = framelessLastPrefsSeq < 0;
        if (firstSync || nextPrefsSeq !== framelessLastPrefsSeq) {
          framelessLastPrefsSeq = nextPrefsSeq;
          if (typeof st.alwaysOnTopSupported === 'boolean') {
            popoutAlwaysOnTopSupported = st.alwaysOnTopSupported;
          }
          if (typeof st.alwaysOnTop === 'boolean' && (firstSync || st.alwaysOnTop !== popoutAlwaysOnTop)) {
            popoutAlwaysOnTop = st.alwaysOnTop;
            postFramelessIslandMessage({ type: 'setPin', enabled: popoutAlwaysOnTop });
          }
          if (typeof st.hostOnly === 'boolean' && (firstSync || st.hostOnly !== framelessHostOnly)) {
            framelessHostOnly = st.hostOnly;
            postFramelessIslandMessage({ type: 'setHostOnly', enabled: framelessHostOnly });
          }
          if (typeof st.showQuota === 'boolean' && st.showQuota !== popoutShowQuota) {
            popoutShowQuota = st.showQuota;
            if (typeof renderQuotaUi === 'function') renderQuotaUi();
            scheduleFramelessBoundsRecheck(24);
          }
          if (typeof st.autoLaunch === 'boolean') {
            framelessAutoLaunch = st.autoLaunch;
          }
          const targetTheme = st.theme === 'mocha' ? 'mocha' : st.theme === 'light' ? 'light' : '';
          const rawPalette = typeof st.palette === 'string' ? st.palette.trim().toLowerCase() : '';
          const targetPalette =
            rawPalette && typeof PALETTE_ORDER !== 'undefined' && Array.isArray(PALETTE_ORDER) && PALETTE_ORDER.includes(rawPalette)
              ? rawPalette
              : '';
          if (targetTheme && typeof applyThemeMode === 'function' && resolveEffectiveTheme(currentThemeMode) !== targetTheme) {
            applyThemeMode(targetTheme, false, { skipPopoutSync: true });
          }
          if (targetPalette && typeof applyPaletteMode === 'function' && currentPaletteMode !== targetPalette) {
            applyPaletteMode(targetPalette, false, { skipPopoutSync: true });
          }
          const syncedTheme = targetTheme || (typeof resolveEffectiveTheme === 'function' ? resolveEffectiveTheme(currentThemeMode) : '');
          const syncedPalette = targetPalette || currentPaletteMode;
          if (syncedTheme && syncedPalette) {
            lastSyncedPopoutChromeKey = `${syncedPalette}:${syncedTheme}`;
          }
          if ((st.lang === 'zh' || st.lang === 'en') && st.lang !== currentLang && typeof setLanguage === 'function') {
            setLanguage(st.lang, false);
            scheduleFramelessBoundsRecheck(30);
          }
        }
        const nextFocusSeq = Number.isFinite(Number(st.focusSeq)) ? Number(st.focusSeq) : 0;
        if (framelessLastFocusSeq >= 0 && nextFocusSeq > framelessLastFocusSeq) {
          postFramelessIslandMessage({ type: 'focus' });
          expandFramelessIsland({ lock: false });
        }
        framelessLastFocusSeq = nextFocusSeq;
      }
      renderFramelessControls();
      renderFramelessCapsule();
      return true;
    }

    function stopFramelessIslandStream() {
      framelessSseRunning = false;
      if (framelessSseReconnectTimer !== null) {
        clearTimeout(framelessSseReconnectTimer);
        framelessSseReconnectTimer = null;
      }
      if (framelessSseAbortController) {
        try {
          framelessSseAbortController.abort();
        } catch {}
        framelessSseAbortController = null;
      }
    }

    async function startFramelessIslandStream() {
      if (!isFramelessIslandMode() || window.sidecar || framelessSseRunning) return;
      if (typeof AbortController !== 'function' || typeof TextDecoder !== 'function') return;
      framelessSseRunning = true;

      const scheduleReconnect = () => {
        if (!framelessSseRunning) return;
        const delay = framelessSseBackoffMs;
        framelessSseBackoffMs = Math.min(10000, Math.round(framelessSseBackoffMs * 1.8));
        framelessSseReconnectTimer = setTimeout(() => {
          framelessSseReconnectTimer = null;
          if (framelessSseRunning) void connectLoop();
        }, delay);
      };

      const openIslandEventStream = (signal) => {
        const csrfToken = getCsrfToken();
        const headers = new Headers({ Accept: 'text/event-stream' });
        if (csrfToken) headers.set('X-Agy-Dart-Token', csrfToken);
        return fetch('/api/island-stream', { headers, signal });
      };

      const connectLoop = async () => {
        if (!framelessSseRunning) return;
        const controller = new AbortController();
        framelessSseAbortController = controller;
        try {
          const res = await openIslandEventStream(controller.signal);
          if (!res || !res.ok || !res.body || typeof res.body.getReader !== 'function') {
            scheduleReconnect();
            return;
          }
          framelessSseBackoffMs = 1000;
          const reader = res.body.getReader();
          const decoder = new TextDecoder();
          let buffer = '';
          while (framelessSseRunning) {
            const { done, value } = await reader.read();
            if (done) break;
            if (value) {
              buffer += decoder.decode(value, { stream: true });
              const lines = buffer.split(/\r?\n/);
              buffer = lines.pop() || '';
              for (const line of lines) {
                if (!line.startsWith('data:')) continue;
                const rawJson = line.slice(5).trim();
                if (!rawJson) continue;
                let parsed = null;
                try {
                  parsed = JSON.parse(rawJson);
                } catch {}
                if (parsed) {
                  try {
                    applyIslandStreamPayload(parsed);
                  } catch (applyErr) {
                    console.error('Failed to apply island stream payload', applyErr);
                  }
                }
              }
            }
          }
          scheduleReconnect();
        } catch {
          if (framelessSseRunning) scheduleReconnect();
        } finally {
          if (framelessSseAbortController === controller) {
            framelessSseAbortController = null;
          }
        }
      };

      void connectLoop();
    }

    function handleFramelessPointerEnter() {
      if (!isFramelessIslandMode()) return;
      if (framelessHoverCollapseTimer !== null) {
        clearTimeout(framelessHoverCollapseTimer);
        framelessHoverCollapseTimer = null;
      }
      if (Date.now() < framelessSuppressHoverExpandUntil) {
        return;
      }
      if (!framelessIslandExpanded && framelessHoverExpandTimer === null) {
        framelessHoverExpandTimer = setTimeout(() => {
          framelessHoverExpandTimer = null;
          if (Date.now() < framelessSuppressHoverExpandUntil) return;
          expandFramelessIsland({ lock: false });
        }, 110);
      }
    }

    function handleFramelessPointerLeave(immediate = false) {
      if (!isFramelessIslandMode()) return;
      framelessSuppressHoverExpandUntil = 0;
      if (framelessHoverExpandTimer !== null) {
        clearTimeout(framelessHoverExpandTimer);
        framelessHoverExpandTimer = null;
      }
      if (!framelessIslandExpanded || framelessIslandLocked) return;
      if (immediate) {
        if (framelessHoverCollapseTimer !== null) {
          clearTimeout(framelessHoverCollapseTimer);
          framelessHoverCollapseTimer = null;
        }
        collapseFramelessIsland({ force: false });
        return;
      }
      if (framelessHoverCollapseTimer === null) {
        framelessHoverCollapseTimer = setTimeout(() => {
          framelessHoverCollapseTimer = null;
          collapseFramelessIsland({ force: false });
        }, 260);
      }
    }

    function bindFramelessIslandListeners() {
      if (!isFramelessIslandMode() || framelessListenersBound || typeof document === 'undefined') return;
      framelessListenersBound = true;
      const rootEl = document.documentElement;
      if (rootEl && typeof rootEl.addEventListener === 'function') {
        framelessMouseEnterHandler = () => {
          handleFramelessPointerEnter();
        };
        framelessMouseLeaveHandler = () => {
          handleFramelessPointerLeave(false);
        };
        rootEl.addEventListener('mouseenter', framelessMouseEnterHandler);
        rootEl.addEventListener('mouseleave', framelessMouseLeaveHandler);
      }
      if (typeof window !== 'undefined') {
        window.__agyIslandNativePointerEnter = () => {
          handleFramelessPointerEnter();
        };
        window.__agyIslandNativePointerLeave = (immediate = false) => {
          handleFramelessPointerLeave(Boolean(immediate));
        };
        window.__agyIslandNativeHostHide = () => {
          if (isFramelessIslandMode() && framelessIslandExpanded && !framelessIslandLocked) {
            collapseFramelessIsland({ force: false, animate: false });
          }
        };
        if (typeof window.addEventListener === 'function') {
          framelessWindowBlurHandler = () => {
            if (isFramelessIslandMode() && framelessIslandExpanded && !framelessIslandLocked) {
              handleFramelessPointerLeave(false);
            }
          };
          window.addEventListener('blur', framelessWindowBlurHandler);
        }
      }
      if (typeof document.addEventListener === 'function') {
        framelessExternalClickHandler = (ev) => {
          if (!ev || !getFramelessNativeBridge()) return;
          let node = ev.target || null;
          while (node && node.tagName && String(node.tagName).toUpperCase() !== 'A') {
            node = node.parentElement || null;
          }
          if (!node) return;
          const href = typeof node.getAttribute === 'function' ? String(node.getAttribute('href') || '').trim() : String(node.href || '').trim();
          if (!href || !/^https?:\/\//i.test(href)) return;
          try {
            const targetOrigin = new URL(href).origin;
            const curOrigin = window?.location?.href ? new URL(window.location.href).origin : '';
            if (!curOrigin || targetOrigin !== curOrigin) {
              if (typeof ev.preventDefault === 'function') ev.preventDefault();
              postFramelessIslandMessage({ type: 'openExternal', url: href });
            }
          } catch {}
        };
        document.addEventListener('click', framelessExternalClickHandler, true);
        framelessKeydownHandler = (ev) => {
          if (!ev || ev.key !== 'Escape' || ev.defaultPrevented || !isFramelessIslandMode() || !framelessIslandExpanded) return;
          const appearanceFold = document.getElementById('appearance-menu-fold');
          if (appearanceFold && appearanceFold.open) {
            if (typeof appearanceMenu !== 'undefined' && typeof appearanceMenu.close === 'function') {
              appearanceMenu.close(true);
            } else {
              appearanceFold.open = false;
            }
            if (typeof ev.preventDefault === 'function') ev.preventDefault();
            scheduleFramelessBoundsRecheck(24);
            return;
          }
          if (typeof ev.preventDefault === 'function') ev.preventDefault();
          collapseFramelessIsland({ force: true, suppressHoverUntilExit: true });
        };
        document.addEventListener('keydown', framelessKeydownHandler);
      }
      const fold = document.getElementById('appearance-menu-fold');
      if (fold && typeof fold.addEventListener === 'function') {
        framelessAppearanceToggleHandler = () => {
          if (isFramelessIslandMode() && framelessIslandExpanded) {
            scheduleFramelessBoundsRecheck(24);
          }
        };
        fold.addEventListener('toggle', framelessAppearanceToggleHandler);
      }
      const shell = typeof document.querySelector === 'function' ? document.querySelector('.shell') : null;
      if (shell && typeof ResizeObserver === 'function') {
        try {
          framelessResizeObserver = new ResizeObserver(() => {
            if (isFramelessIslandMode() && framelessIslandExpanded) {
              syncFramelessIslandBounds({ animate: false });
            }
          });
          framelessResizeObserver.observe(shell);
        } catch {
          framelessResizeObserver = null;
        }
      }
    }

    function unbindFramelessIslandListeners() {
      const rootEl = typeof document !== 'undefined' ? document.documentElement : null;
      if (rootEl && typeof rootEl.removeEventListener === 'function') {
        if (framelessMouseEnterHandler) rootEl.removeEventListener('mouseenter', framelessMouseEnterHandler);
        if (framelessMouseLeaveHandler) rootEl.removeEventListener('mouseleave', framelessMouseLeaveHandler);
      }
      if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
        if (framelessExternalClickHandler) document.removeEventListener('click', framelessExternalClickHandler, true);
        if (framelessKeydownHandler) document.removeEventListener('keydown', framelessKeydownHandler);
      }
      if (typeof window !== 'undefined') {
        if (typeof window.removeEventListener === 'function' && framelessWindowBlurHandler) {
          window.removeEventListener('blur', framelessWindowBlurHandler);
        }
        try {
          delete window.__agyIslandNativePointerEnter;
          delete window.__agyIslandNativePointerLeave;
          delete window.__agyIslandNativeHostHide;
        } catch {}
      }
      if (framelessResizeObserver && typeof framelessResizeObserver.disconnect === 'function') {
        try {
          framelessResizeObserver.disconnect();
        } catch {}
      }
      const fold = typeof document !== 'undefined' && typeof document.getElementById === 'function'
        ? document.getElementById('appearance-menu-fold')
        : null;
      if (fold && typeof fold.removeEventListener === 'function' && framelessAppearanceToggleHandler) {
        fold.removeEventListener('toggle', framelessAppearanceToggleHandler);
      }
      framelessMouseEnterHandler = null;
      framelessMouseLeaveHandler = null;
      framelessExternalClickHandler = null;
      framelessAppearanceToggleHandler = null;
      framelessKeydownHandler = null;
      framelessWindowBlurHandler = null;
      framelessResizeObserver = null;
      framelessListenersBound = false;
    }

    let bridgedHostConvId = '';
    let lastObservedLocationSearch = typeof window !== 'undefined' ? String(window.location?.search || '') : '';

    function getNativeHostConversationId() {
      const curSearch = typeof window !== 'undefined' ? String(window.location?.search || '') : '';
      if (curSearch !== lastObservedLocationSearch) {
        lastObservedLocationSearch = curSearch;
        bridgedHostConvId = '';
      }
      if (bridgedHostConvId) {
        return bridgedHostConvId;
      }
      try {
        const params = new URLSearchParams(curSearch);
        const raw = params.get('conversationId') || window.sidecar?.conversationId || '';
        return typeof raw === 'string' ? raw.trim() : '';
      } catch {
        const raw = window.sidecar?.conversationId || '';
        return typeof raw === 'string' ? raw.trim() : '';
      }
    }

    function getEffectiveNativeConversationId() {
      const nativeId = getNativeHostConversationId();
      if (!nativeId) return '';
      if (workspaceMismatchNativeId && nativeId === workspaceMismatchNativeId) {
        return '';
      }
      return nativeId;
    }

    let lastSeenNativeConvId = getNativeHostConversationId();
    let hostSwitchEpoch = 0;
    let handoffInFlightRequest = null;
    let pendingServerAheadSync = null;
    let handoffDrawerTargetedAlert = false;
    let handoffDrawerTargetedConvId = '';
    let handoffDrawerTargetedEnded = false;
    let handoffDrawerSelectionSeq = 0;

    function resetHandoffDrawerTargetMode({ bumpSelection = true } = {}) {
      handoffDrawerTargetedAlert = false;
      handoffDrawerTargetedConvId = '';
      handoffDrawerTargetedEnded = false;
      if (bumpSelection) {
        ++handoffDrawerSelectionSeq;
      }
    }
    const RESERVED_SWITCHER_CONV_IDS = new Set([
      '',
      'default',
      'all',
      'lifetime',
      'app',
      '__unbound__',
      'unknown',
      'none',
      'null',
      'undefined'
    ]);

    function isSpecificConversationId(id) {
      if (typeof id !== 'string') return false;
      const trimmed = id.trim();
      if (!trimmed || trimmed.length > 128) return false;
      if (trimmed === '.' || trimmed === '..' || trimmed.includes('..')) return false;
      if (RESERVED_SWITCHER_CONV_IDS.has(trimmed.toLowerCase())) return false;
      return /^[A-Za-z0-9._-]+$/.test(trimmed);
    }

    function isValidSwitcherConvId(id) {
      return isSpecificConversationId(id);
    }

    function isDisqualifiedSession(convId, wd = cachedWatchdog) {
      const cid = typeof convId === 'string' ? convId.trim() : '';
      if (!cid || !wd || typeof wd !== 'object') return false;
      const popoutMode = isPopoutCompanionMode();
      const matchesDisqualified = (s) =>
        Boolean(s && s.conversationId === cid && (s.isSubagent || (popoutMode && s.isCliSession)));
      if (Array.isArray(wd.sessions) && wd.sessions.some(matchesDisqualified)) return true;
      if (wd.current && matchesDisqualified(wd.current)) return true;
      return false;
    }

    function getConfirmedConversationId(wd = cachedWatchdog) {
      if (isSpecificConversationId(selectedConvOverride)) {
        const id = selectedConvOverride.trim();
        if (!isDisqualifiedSession(id, wd)) {
          return id;
        }
      }
      const nativeId = getEffectiveNativeConversationId();
      if (isSpecificConversationId(nativeId)) {
        if (!isDisqualifiedSession(nativeId, wd)) {
          return nativeId;
        }
      }
      if (isPopoutCompanionMode() && isSpecificConversationId(inferredFallbackConvId)) {
        const id = inferredFallbackConvId.trim();
        if (!isDisqualifiedSession(id, wd)) {
          return id;
        }
      }
      return '';
    }

    function isCurrentConversationConfirmed() {
      return currentScope === 'conversation' && Boolean(getConfirmedConversationId());
    }

    function syncNativeHostConversation({ reloadIfOpen = handoffDrawerOpen } = {}) {
      const nativeId = getNativeHostConversationId();
      if (nativeId !== lastSeenNativeConvId) {
        const prevNative = lastSeenNativeConvId;
        lastSeenNativeConvId = nativeId;
        ++hostSwitchEpoch;
        selectedConvOverride = '';
        inferredFallbackConvId = '';
        if (window.sidecar && isSpecificConversationId(nativeId)) {
          pendingHostFocusEvent = true;
          lastHostFocusInteractMs = Date.now();
          lastHostFocusInteractConvId = nativeId;
        }
        workspaceMismatchNativeId = '';
        workspaceMismatchNativeCwd = '';
        workspaceMismatchNativeWsLabel = '';
        pendingWorkspaceReconcile = false;
        pendingCustomOverrideConvId = '';
        windowCustomIntervalOpen = false;
        sawOutOfOrderWatchdogAction = false;
        lastObservedWatchdogIncidentKey = '';
        resetManualWarmState();
        resetHandoffDrawerTargetMode();
        ++watchdogActionSeq;
        ++searchRequestSeq;
        clearHandoffSnapshot({ resetPreview: true, reloadIfOpen });
        resetPanelGuidanceState();
        updateWatchdogIncidentButtons();
        renderSessionSwitcher(cachedWatchdog);
        if (!prevNative && nativeId) {
          const gm = cachedGlobalKeepalive.globalMaxCount;
          const fm = cachedGlobalKeepalive.fallbackMaxCount;
          const gi = cachedGlobalKeepalive.globalIntervalSec;
          unboundKeepaliveState = {
            enabled: gm >= 1,
            maxCount: gm >= 1 ? gm : fm,
            globalMaxCount: gm,
            fallbackMaxCount: fm,
            intervalSec: gi,
            globalIntervalSec: gi,
            isCustomOverride: false,
            usedCount: 0,
            lastError: ''
          };
        }
      }
      return nativeId;
    }

    function getActiveConversationId() {
      const nativeId = syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      const effectiveNativeId =
        workspaceMismatchNativeId && nativeId === workspaceMismatchNativeId ? '' : nativeId;
      return selectedConvOverride || effectiveNativeId || (!window.sidecar ? inferredFallbackConvId : '');
    }

    function decodeWorkspaceUriClient(raw) {
      if (typeof raw !== 'string') return '';
      let s = raw.trim();
      if (!s) return '';
      if (/^file:\/\//i.test(s)) {
        s = s.replace(/^file:\/\/\/?/i, '');
        s = s.replace(/^([a-zA-Z])%3[aA](?=\/|$)/, '$1:');
        try {
          s = decodeURIComponent(s);
        } catch {}
        if (!/^[a-zA-Z]:/.test(s) && !s.startsWith('/')) {
          s = '/' + s;
        }
      }
      s = s.replace(/\\/g, '/').replace(/\/+$/, '');
      if (/^[a-zA-Z]:/.test(s)) {
        return s.toLowerCase();
      }
      return s;
    }

    function resolveRefinedCwdWithWorkspaceLabel(normCwd, workspaceLabel) {
      if (!normCwd || typeof workspaceLabel !== 'string' || !workspaceLabel.trim()) return '';
      const wsNorm = workspaceLabel.trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
      const slashIdx = wsNorm.indexOf('/');
      if (slashIdx <= 0) return '';
      const wsParent = wsNorm.slice(0, slashIdx).trim();
      const wsSub = wsNorm.slice(slashIdx + 1).trim();
      if (!wsParent || !wsSub) return '';
      const cwdParts = normCwd.split('/').filter(Boolean);
      const cwdLeaf = cwdParts.length > 0 ? cwdParts[cwdParts.length - 1] : '';
      const cmpA = /^[a-z]:/.test(normCwd) ? cwdLeaf.toLowerCase() : cwdLeaf;
      const cmpB = /^[a-z]:/.test(normCwd) ? wsParent.toLowerCase() : wsParent;
      if (cmpA && cmpA === cmpB) {
        const subNorm = /^[a-z]:/.test(normCwd) ? wsSub.toLowerCase() : wsSub;
        return `${normCwd}/${subNorm}`;
      }
      return '';
    }

    function classifyWorkspaceCwdMatch(wsList, cwd, workspaceLabel = '') {
      const normCwd = decodeWorkspaceUriClient(cwd);
      if (!normCwd || !Array.isArray(wsList) || wsList.length === 0) return 'none';
      const refinedCwd = resolveRefinedCwdWithWorkspaceLabel(normCwd, workspaceLabel);
      let sawAncestor = false;
      for (const rawWs of wsList) {
        const normWs = decodeWorkspaceUriClient(rawWs);
        if (!normWs) continue;
        if (normCwd === normWs || (refinedCwd && refinedCwd === normWs)) {
          return 'exact';
        }
        if (normCwd.startsWith(normWs + '/') || (refinedCwd && refinedCwd.startsWith(normWs + '/'))) {
          sawAncestor = true;
        }
      }
      return sawAncestor ? 'ancestor' : 'none';
    }

    function doesWorkspaceMatchCwd(wsList, cwd, workspaceLabel = '') {
      return classifyWorkspaceCwdMatch(wsList, cwd, workspaceLabel) !== 'none';
    }

    function findWatchdogSessionById(convId, wd = cachedWatchdog) {
      if (!convId || !wd || typeof wd !== 'object') return null;
      if (Array.isArray(wd.sessions)) {
        const found = wd.sessions.find((s) => s && s.conversationId === convId);
        if (found) return found;
      }
      if (wd.current && wd.current.conversationId === convId) {
        return wd.current;
      }
      return null;
    }

    function pickUniqueWorkspacePrimarySession(wsList, wd = cachedWatchdog) {
      if (!Array.isArray(wsList) || wsList.length === 0 || !wd || !Array.isArray(wd.sessions)) return null;
      const matching = wd.sessions.filter(
        (s) =>
          s &&
          !s.isSubagent &&
          isValidSwitcherConvId(s.conversationId) &&
          s.cwd &&
          doesWorkspaceMatchCwd(wsList, s.cwd, s.workspaceLabel || '')
      );
      if (matching.length === 0) return null;
      const activeMatching = matching.filter((s) => s.phase && s.phase !== 'IDLE');
      if (activeMatching.length === 1) return activeMatching[0];
      if (activeMatching.length === 0 && matching.length === 1) return matching[0];
      return null;
    }

    function reconcileActiveConversationWithWorkspace(
      wsList,
      { triggerRefresh = false, wd = cachedWatchdog, workspaceChanged = false, fromFreshWatchdog = false } = {}
    ) {
      if (!Array.isArray(wsList) || wsList.length === 0 || !wd || typeof wd !== 'object') {
        return false;
      }
      const rawNativeId = getNativeHostConversationId();
      const pj = wd.pendingJump && typeof wd.pendingJump === 'object' ? wd.pendingJump : null;
      if (
        pj &&
        selectedConvOverride &&
        pj.conversationId === selectedConvOverride &&
        pj.cwd &&
        doesWorkspaceMatchCwd(wsList, pj.cwd, pj.workspaceLabel || '')
      ) {
        pendingWorkspaceReconcile = false;
        return false;
      }

      const prevOverride = selectedConvOverride;
      const prevMismatch = workspaceMismatchNativeId;

      if (workspaceMismatchNativeId && rawNativeId && workspaceMismatchNativeId === rawNativeId) {
        const nativeSess = findWatchdogSessionById(rawNativeId, wd);
        const checkCwd = nativeSess?.cwd || workspaceMismatchNativeCwd;
        const checkLabel = nativeSess?.workspaceLabel || workspaceMismatchNativeWsLabel || '';
        if (checkCwd && doesWorkspaceMatchCwd(wsList, checkCwd, checkLabel)) {
          workspaceMismatchNativeId = '';
          workspaceMismatchNativeCwd = '';
          workspaceMismatchNativeWsLabel = '';
        }
      }

      if (selectedConvOverride && workspaceChanged) {
        const selSess = findWatchdogSessionById(selectedConvOverride, wd);
        if (selSess && selSess.cwd && !doesWorkspaceMatchCwd(wsList, selSess.cwd, selSess.workspaceLabel || '')) {
          selectedConvOverride = '';
        }
      }

      if (rawNativeId && (!workspaceMismatchNativeId || workspaceMismatchNativeId !== rawNativeId)) {
        const nativeSess = findWatchdogSessionById(rawNativeId, wd);
        if (nativeSess && nativeSess.cwd && !doesWorkspaceMatchCwd(wsList, nativeSess.cwd, nativeSess.workspaceLabel || '')) {
          workspaceMismatchNativeId = rawNativeId;
          workspaceMismatchNativeCwd = nativeSess.cwd;
          workspaceMismatchNativeWsLabel = nativeSess.workspaceLabel || '';
        }
      }

      if (
        workspaceMismatchNativeId &&
        rawNativeId === workspaceMismatchNativeId &&
        !selectedConvOverride
      ) {
        const uniqueMatch = pickUniqueWorkspacePrimarySession(wsList, wd);
        if (uniqueMatch && uniqueMatch.conversationId !== rawNativeId) {
          selectedConvOverride = uniqueMatch.conversationId;
        }
      }

      const changed = selectedConvOverride !== prevOverride || workspaceMismatchNativeId !== prevMismatch;
      if (fromFreshWatchdog) {
        pendingWorkspaceReconcile = false;
      } else if (changed && !workspaceChanged && Array.isArray(wd.sessions) && wd.sessions.length > 0) {
        pendingWorkspaceReconcile = false;
      }
      if (!changed) return false;

      ++hostSwitchEpoch;
      pendingCustomOverrideConvId = '';
      windowCustomIntervalOpen = false;
      sawOutOfOrderWatchdogAction = false;
      lastObservedWatchdogIncidentKey = '';
      resetManualWarmState();
      resetHandoffDrawerTargetMode();
      ++watchdogActionSeq;
      ++searchRequestSeq;
      clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
      resetPanelGuidanceState();
      updateWatchdogIncidentButtons();
      renderSessionSwitcher(wd);
      if (triggerRefresh) {
        refreshData(false, { queueIfInFlight: true, forceRestart: true });
      }
      return true;
    }

    function markNativeHostFocusEvent({ triggerRefresh = false, force = false } = {}) {
      if (!window.sidecar) return false;
      const convId = getActiveConversationId();
      if (!isSpecificConversationId(convId)) return false;
      const nowMs = Date.now();
      if (
        !force &&
        convId === lastHostFocusInteractConvId &&
        nowMs - lastHostFocusInteractMs < HOST_FOCUS_INTERACT_DEBOUNCE_MS
      ) {
        return false;
      }
      lastHostFocusInteractMs = nowMs;
      lastHostFocusInteractConvId = convId;
      pendingHostFocusEvent = true;
      if (triggerRefresh) {
        refreshData(false, { queueIfInFlight: true });
      }
      return true;
    }

    function isStaleRetiredWatchdogSession(sess) {
      if (!sess || typeof sess !== 'object') return false;
      return sess.subphase === 'stale_cleanup' || sess.subphase === 'disabled';
    }

    function getSessionUserTurnTs(sess) {
      if (!sess || typeof sess !== 'object') return 0;
      const explicitUserTurn = Number(sess.lastUserTurnTs || 0);
      if (sess.lastTurnSynthetic === true) {
        return Number.isFinite(explicitUserTurn) && explicitUserTurn > 0 ? explicitUserTurn : 0;
      }
      if (Number.isFinite(explicitUserTurn) && explicitUserTurn > 0) return explicitUserTurn;
      const started = Number(sess.startedTs || 0);
      if (Number.isFinite(started) && started > 0) return started;
      const act = Number(sess.lastActivityTs || 0);
      return Number.isFinite(act) && act > 0 ? act : 0;
    }

    function getSessionDisplayLabel(sess, fallbackId = '') {
      if (sess && typeof sess === 'object') {
        const title = typeof sess.convTitle === 'string' ? sess.convTitle.trim() : '';
        const ws = typeof sess.workspaceLabel === 'string' ? sess.workspaceLabel.trim() : '';
        if (title) return title;
        if (ws) return ws;
      }
      const cleanId = typeof fallbackId === 'string' ? fallbackId.trim() : '';
      if (cleanId && knownHostFocusTitles.has(cleanId)) {
        return knownHostFocusTitles.get(cleanId);
      }
      return cleanId ? cleanId.slice(0, 8) : '';
    }

    function maybeAdvanceStandaloneFallbackConversation(wd) {
      if (
        window.sidecar ||
        getNativeHostConversationId() ||
        !wd ||
        typeof wd !== 'object'
      ) {
        return false;
      }
      const allSessions = wd.enabled !== false && Array.isArray(wd.sessions) ? wd.sessions : [];
      const popoutMode = isPopoutCompanionMode();
      let clearedDisqualifiedOverride = false;
      if (selectedConvOverride) {
        const overrideIsDisqualified = allSessions.some(
          (s) =>
            s &&
            s.conversationId === selectedConvOverride &&
            (s.isSubagent || (popoutMode && s.isCliSession))
        );
        if (!overrideIsDisqualified) {
          return false;
        }
        selectedConvOverride = '';
        clearedDisqualifiedOverride = true;
      }
      const nonSubagent = allSessions.filter((s) => s && !s.isSubagent && isValidSwitcherConvId(s.conversationId));
      const nonCliPrimary = nonSubagent.filter((s) => !s.isCliSession);
      const primary = popoutMode
        ? nonCliPrimary
        : (nonCliPrimary.length > 0 ? nonCliPrimary : nonSubagent);
      const eligible = primary.filter((s) => !isStaleRetiredWatchdogSession(s));
      const pool = eligible.length > 0 ? eligible : primary;

      const sortedPool = [...pool].sort((a, b) => {
        const turnDiff = getSessionUserTurnTs(b) - getSessionUserTurnTs(a);
        if (turnDiff !== 0) return turnDiff;
        const aActive = a.phase && a.phase !== 'IDLE' && a.lastTurnSynthetic !== true ? 1 : 0;
        const bActive = b.phase && b.phase !== 'IDLE' && b.lastTurnSynthetic !== true ? 1 : 0;
        if (bActive !== aActive) return bActive - aActive;
        return Number(b.lastActivityTs || 0) - Number(a.lastActivityTs || 0);
      });

      const topTurnSess = sortedPool.find((s) => getSessionUserTurnTs(s) > 0) || sortedPool[0] || null;
      const topTurnTs = topTurnSess ? getSessionUserTurnTs(topTurnSess) : 0;

      const rawHostFocus = wd.lastHostFocused && typeof wd.lastHostFocused === 'object' ? wd.lastHostFocused : null;
      const hostFocusId = rawHostFocus && isValidSwitcherConvId(rawHostFocus.conversationId)
        ? rawHostFocus.conversationId.trim()
        : '';
      const hostFocusTs = hostFocusId ? Number(rawHostFocus.ts || 0) : 0;
      const hostFocusTitle = rawHostFocus && typeof rawHostFocus.title === 'string' ? rawHostFocus.title.trim() : '';
      if (hostFocusId && hostFocusTitle) {
        rememberHostFocusTitle(hostFocusId, hostFocusTitle);
      }
      const hostFocusIsDisqualified = hostFocusId
        ? allSessions.some(
            (s) =>
              s &&
              s.conversationId === hostFocusId &&
              (s.isSubagent || (popoutMode && s.isCliSession))
          )
        : false;
      const validHostFocus = Boolean(
        hostFocusId && Number.isFinite(hostFocusTs) && hostFocusTs > 0 && !hostFocusIsDisqualified
      );
      const currentIsDisqualified = Boolean(
        inferredFallbackConvId &&
          allSessions.some(
            (s) =>
              s &&
              s.conversationId === inferredFallbackConvId &&
              (s.isSubagent || (popoutMode && s.isCliSession))
          )
      );
      if (currentIsDisqualified || clearedDisqualifiedOverride) {
        lastAutoFollowAnchorTs = 0;
      }

      let targetConvId = '';
      let nextAnchorTs = lastAutoFollowAnchorTs;
      let switchedViaHostFocus = false;

      const hostFocusBeatsTopTurn = inferredFallbackConvId && !currentIsDisqualified
        ? hostFocusTs >= topTurnTs - 500 || topTurnTs <= lastAutoFollowAnchorTs
        : hostFocusTs >= topTurnTs;
      if (
        validHostFocus &&
        (currentIsDisqualified || clearedDisqualifiedOverride || (hostFocusTs > lastAppliedHostFocusTs && hostFocusBeatsTopTurn))
      ) {
        lastAppliedHostFocusTs = Math.max(lastAppliedHostFocusTs, hostFocusTs);
        if (hostFocusTs > nextAnchorTs) nextAnchorTs = hostFocusTs;
        if (hostFocusId !== inferredFallbackConvId || clearedDisqualifiedOverride) {
          targetConvId = hostFocusId;
          switchedViaHostFocus = true;
        }
      }

      if (!targetConvId && topTurnSess) {
        const curSess = inferredFallbackConvId && !currentIsDisqualified
          ? primary.find((s) => s.conversationId === inferredFallbackConvId) || null
          : null;
        const curTurnTs = curSess ? getSessionUserTurnTs(curSess) : 0;
        const effectiveAnchorTs = Math.max(lastAutoFollowAnchorTs, curTurnTs, lastAppliedHostFocusTs);

        if (!inferredFallbackConvId || currentIsDisqualified || clearedDisqualifiedOverride) {
          targetConvId = topTurnSess.conversationId;
          nextAnchorTs = Math.max(nextAnchorTs, topTurnTs);
        } else if (
          topTurnSess.conversationId !== inferredFallbackConvId &&
          !isStaleRetiredWatchdogSession(topTurnSess) &&
          topTurnTs > effectiveAnchorTs
        ) {
          targetConvId = topTurnSess.conversationId;
          nextAnchorTs = Math.max(nextAnchorTs, topTurnTs);
        } else if (curTurnTs > lastAutoFollowAnchorTs) {
          lastAutoFollowAnchorTs = curTurnTs;
        }
      }

      if (!targetConvId) {
        if (!currentIsDisqualified && !clearedDisqualifiedOverride) {
          return false;
        }
        inferredFallbackConvId = '';
        lastAutoFollowAnchorTs = 0;
        ++hostSwitchEpoch;
        ++watchdogActionSeq;
        ++searchRequestSeq;
        lastObservedWatchdogIncidentKey = '';
        resetManualWarmState();
        resetHandoffDrawerTargetMode();
        clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: false });
        resetPanelGuidanceState();
        updateWatchdogIncidentButtons();
        renderSessionSwitcher(wd);
        renderAutoFollowChip(wd);
        updatePopoutHandoffControls();
        return true;
      }

      if (targetConvId === inferredFallbackConvId && !clearedDisqualifiedOverride) {
        return false;
      }

      inferredFallbackConvId = targetConvId;
      lastAutoFollowAnchorTs = Math.max(lastAutoFollowAnchorTs, nextAnchorTs);
      if (switchedViaHostFocus) {
        lastAppliedHostFocusTs = Math.max(lastAppliedHostFocusTs, hostFocusTs);
      }
      ++hostSwitchEpoch;
      ++watchdogActionSeq;
      ++searchRequestSeq;
      lastObservedWatchdogIncidentKey = '';
      resetManualWarmState();
      resetHandoffDrawerTargetMode();
      clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
      resetPanelGuidanceState();
      updateWatchdogIncidentButtons();
      renderSessionSwitcher(wd);
      renderAutoFollowChip(wd);
      updatePopoutHandoffControls();
      scheduleMicrotaskSafe(() => refreshData(false, { queueIfInFlight: true }));
      return true;
    }

    function renderAutoFollowChip(wd = cachedWatchdog) {
      const chip = document.getElementById('auto-follow-chip');
      if (!chip) return;
      const inStandaloneAutoFollow = !window.sidecar && !getNativeHostConversationId();
      if (!inStandaloneAutoFollow) {
        chip.classList?.add?.('hidden');
        return;
      }
      chip.classList?.remove?.('hidden');
      const isLocked = Boolean(selectedConvOverride);
      const activeConvId = isLocked ? selectedConvOverride : inferredFallbackConvId;
      const sessions = wd && Array.isArray(wd.sessions) ? wd.sessions : [];
      if (wd && wd.lastHostFocused && typeof wd.lastHostFocused === 'object') {
        rememberHostFocusTitle(wd.lastHostFocused.conversationId, wd.lastHostFocused.title);
      }
      const activeSess = activeConvId ? sessions.find((s) => s && s.conversationId === activeConvId) || null : null;
      const targetLabel = activeConvId ? getSessionDisplayLabel(activeSess, activeConvId) : '';
      if (chip.dataset) {
        chip.dataset.mode = isLocked ? 'locked' : 'auto';
        chip.dataset.target = activeConvId || '';
      }
      const popoutCompact = isPopoutCompanionMode();
      if (isLocked) {
        chip.classList?.remove?.('is-on');
        chip.classList?.add?.('is-locked');
        chip.textContent = popoutCompact
          ? t('popoutAutoFollowLockedShort')
          : targetLabel
            ? t('autoFollowLockedWithTargetLabel', { target: targetLabel })
            : t('autoFollowLockedLabel');
        const tip = targetLabel
          ? t('autoFollowLockedWithTargetTip', { target: targetLabel })
          : t('autoFollowLockedTip');
        chip.title = tip;
        if (typeof chip.setAttribute === 'function') {
          chip.setAttribute('aria-label', tip);
          chip.setAttribute('aria-pressed', 'true');
        }
      } else {
        chip.classList?.add?.('is-on');
        chip.classList?.remove?.('is-locked');
        chip.textContent = popoutCompact
          ? t('popoutAutoFollowOnShort')
          : targetLabel
            ? t('autoFollowOnWithTargetLabel', { target: targetLabel })
            : t('autoFollowOnLabel');
        const tip = targetLabel
          ? t('autoFollowOnWithTargetTip', { target: targetLabel })
          : t('autoFollowOnTip');
        chip.title = tip;
        if (typeof chip.setAttribute === 'function') {
          chip.setAttribute('aria-label', tip);
          chip.setAttribute('aria-pressed', 'false');
        }
      }
      updatePopoutHandoffControls();
      renderFramelessCapsule();
    }

    function setElClass(el, cls, active) {
      if (!el || !el.classList) return;
      if (active) {
        el.classList.add?.(cls);
      } else {
        el.classList.remove?.(cls);
      }
    }

    function renderPopoutControls() {
      const popoutMode = isPopoutCompanionMode();
      const rootEl = typeof document !== 'undefined' ? document.documentElement : null;
      if (rootEl) {
        if (popoutMode) {
          if (typeof rootEl.setAttribute === 'function') rootEl.setAttribute('data-popout', '1');
        } else if (typeof rootEl.removeAttribute === 'function') {
          rootEl.removeAttribute('data-popout');
        }
      }
      if (popoutMode) {
        try {
          document.title = POPOUT_WINDOW_TITLE;
        } catch {}
      }
      const openBtn = document.getElementById('popout-window-btn');
      const openLabel = document.getElementById('popout-window-label');
      const newBadge = document.getElementById('popout-window-new-badge');
      if (openBtn) {
        if (popoutMode) {
          setElClass(openBtn, 'hidden', true);
        } else {
          setElClass(openBtn, 'hidden', false);
          setElClass(openBtn, 'is-busy', popoutOpening);
          const tipKey = popoutOpening
            ? 'popoutOpeningTip'
            : (popoutFeedbackTipKey || 'popoutOpenTip');
          const tip = t(tipKey);
          openBtn.title = tip;
          if (typeof openBtn.setAttribute === 'function') openBtn.setAttribute('aria-label', tip);
          if (openLabel) {
            const labelKey = popoutOpening
              ? 'popoutOpeningLabel'
              : (popoutFeedbackLabelKey || 'popoutOpenLabel');
            openLabel.textContent = t(labelKey);
          }
          if (newBadge) {
            newBadge.textContent = t('popoutNewBadge');
            setElClass(newBadge, 'hidden', Boolean(popoutNewSeen || popoutOpening || popoutFeedbackLabelKey));
          }
        }
      }
      const pinBtn = document.getElementById('popout-pin-btn');
      if (pinBtn) {
        const showPin = popoutMode && popoutAlwaysOnTopSupported;
        setElClass(pinBtn, 'hidden', !showPin);
        setElClass(pinBtn, 'is-pinned', popoutAlwaysOnTop);
        setElClass(pinBtn, 'is-busy', popoutPinBusy);
        if (pinBtn.dataset) {
          pinBtn.dataset.pinned = popoutAlwaysOnTop ? '1' : '0';
        }
        const tip = t(popoutAlwaysOnTop ? 'popoutPinOnTip' : 'popoutPinOffTip');
        pinBtn.title = tip;
        if (typeof pinBtn.setAttribute === 'function') {
          pinBtn.setAttribute('aria-label', tip);
          pinBtn.setAttribute('aria-pressed', popoutAlwaysOnTop ? 'true' : 'false');
        }
      }
      updatePopoutHandoffControls();
      renderFramelessControls();
    }

    function resolveCompactCommandText(snap, lang) {
      const safeLang = lang === 'en' ? 'en' : 'zh';
      const cmdObj = snap && snap.compactCommand && typeof snap.compactCommand === 'object' ? snap.compactCommand : null;
      const direct = cmdObj && typeof cmdObj[safeLang] === 'string' && cmdObj[safeLang].trim()
        ? cmdObj[safeLang].trim()
        : cmdObj && typeof cmdObj.zh === 'string' && cmdObj.zh.trim()
          ? cmdObj.zh.trim()
          : cmdObj && typeof cmdObj.en === 'string' && cmdObj.en.trim()
            ? cmdObj.en.trim()
            : '';
      if (direct) return direct.replace(/[\r\n]+/g, ' ');
      return safeLang === 'en'
        ? '/compact Preserve current task goal, user constraints, modified files, and failing checks; Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue.'
        : '/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。';
    }

    function updatePopoutHandoffControls() {
      const promptBtn = document.getElementById('popout-copy-prompt-btn');
      const briefBtn = document.getElementById('popout-copy-brief-btn');
      const compactBtn = document.getElementById('popout-copy-compact-btn');
      const toggleBtn = document.getElementById('popout-preview-toggle-btn');
      const toggleLabel = document.getElementById('popout-preview-toggle-label');
      const statusEl = document.getElementById('popout-handoff-status');
      const confirmedConv = getConfirmedConversationId();
      const isBusy = Boolean(popoutQuickHandoffBusyKind);

      if (promptBtn) {
        promptBtn.disabled = isBusy || !confirmedConv;
        promptBtn.title = confirmedConv ? t('popoutCopyPromptTip') : t('popoutHandoffPromptUnavailable');
        if (popoutQuickHandoffBusyKind === 'prompt') {
          promptBtn.textContent = t('popoutHandoffBusy');
        } else if (popoutQuickPromptResetTimer === null) {
          promptBtn.textContent = t('popoutCopyPromptBtn');
        }
      }

      if (briefBtn) {
        briefBtn.disabled = isBusy || !confirmedConv;
        briefBtn.title = confirmedConv ? t('popoutCopyBriefTip') : t('popoutHandoffNoTarget');
        if (popoutQuickHandoffBusyKind === 'brief') {
          briefBtn.textContent = t('popoutHandoffBusy');
        } else if (popoutQuickBriefResetTimer === null) {
          briefBtn.textContent = t('popoutCopyBriefBtn');
        }
      }

      if (compactBtn) {
        compactBtn.disabled = isBusy || !confirmedConv;
        compactBtn.title = confirmedConv ? t('popoutCopyCompactTip') : t('popoutHandoffNoTarget');
        if (popoutQuickHandoffBusyKind === 'compact') {
          compactBtn.textContent = t('popoutHandoffBusy');
        } else if (popoutQuickCompactResetTimer === null) {
          compactBtn.textContent = t('popoutCopyCompactBtn');
        }
      }

      if (toggleBtn) {
        if (typeof toggleBtn.setAttribute === 'function') {
          toggleBtn.setAttribute('aria-expanded', handoffDrawerOpen ? 'true' : 'false');
        }
      }
      if (toggleLabel) {
        toggleLabel.textContent = handoffDrawerOpen ? t('popoutPreviewHide') : t('popoutPreviewShow');
      }

      if (statusEl) {
        if (!confirmedConv) {
          statusEl.className = 'popout-handoff-status';
          statusEl.textContent = t('popoutHandoffNoTarget');
        } else if (cachedCompactAdvice === 'handoff_fresh_window') {
          statusEl.className = 'popout-handoff-status is-danger';
          statusEl.textContent = t('handoffCueFreshWindow');
        } else if (cachedCompactAdvice === 'critical_compact') {
          statusEl.className = 'popout-handoff-status is-danger';
          statusEl.textContent = t('handoffCueCompact');
        } else if (cachedCompactAdvice === 'high_reasoning_purify') {
          statusEl.className = 'popout-handoff-status is-warn';
          statusEl.textContent = t('handoffCuePurify');
        } else if (cachedCompactAdvice === 'opportunistic_cold_compact') {
          statusEl.className = 'popout-handoff-status is-warn';
          statusEl.textContent = t('handoffCueCold');
        } else {
          statusEl.className = 'popout-handoff-status hidden';
          statusEl.textContent = '';
        }
      }
    }

    async function quickCopyPopoutHandoff(kind) {
      const normKind = kind === 'prompt' ? 'prompt' : kind === 'compact' ? 'compact' : 'brief';
      if (popoutQuickHandoffBusyKind) {
        return { ok: false, reason: 'busy' };
      }
      syncNativeHostConversation({ reloadIfOpen: false });
      const reqSeq = ++popoutQuickActionSeq;
      const reqHostEpoch = hostSwitchEpoch;
      const reqScope = currentScope;
      const reqConfirmedConv = getConfirmedConversationId();
      if (!reqConfirmedConv) {
        updatePopoutHandoffControls();
        return { ok: false, reason: 'no_target' };
      }

      const snapFresh =
        isHandoffSnapshotCurrent(cachedHandoffSnapshot) &&
        lastHandoffLoadedMs > 0 &&
        Date.now() - lastHandoffLoadedMs < POPOUT_HANDOFF_FRESH_MS;

      const flashQuickCopyBtn = (labelKey) => {
        const btn = document.getElementById(
          normKind === 'prompt'
            ? 'popout-copy-prompt-btn'
            : normKind === 'compact'
              ? 'popout-copy-compact-btn'
              : 'popout-copy-brief-btn'
        );
        if (!btn) return;
        btn.textContent = t(labelKey);
        if (normKind === 'prompt') {
          if (popoutQuickPromptResetTimer !== null) clearTimeout(popoutQuickPromptResetTimer);
          popoutQuickPromptResetTimer = setTimeout(() => {
            popoutQuickPromptResetTimer = null;
            updatePopoutHandoffControls();
          }, 2000);
        } else if (normKind === 'compact') {
          if (popoutQuickCompactResetTimer !== null) clearTimeout(popoutQuickCompactResetTimer);
          popoutQuickCompactResetTimer = setTimeout(() => {
            popoutQuickCompactResetTimer = null;
            updatePopoutHandoffControls();
          }, 2000);
        } else {
          if (popoutQuickBriefResetTimer !== null) clearTimeout(popoutQuickBriefResetTimer);
          popoutQuickBriefResetTimer = setTimeout(() => {
            popoutQuickBriefResetTimer = null;
            updatePopoutHandoffControls();
          }, 2000);
        }
      };

      popoutQuickHandoffBusyKind = normKind;
      updatePopoutHandoffControls();

      try {
        if (!snapFresh) {
          await loadHandoffBrief({ forceRefresh: true });
        }
        syncNativeHostConversation({ reloadIfOpen: false });
        if (
          popoutQuickActionSeq !== reqSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          currentScope !== reqScope ||
          getConfirmedConversationId() !== reqConfirmedConv
        ) {
          return { ok: false, reason: 'stale_target' };
        }
        if (!isHandoffSnapshotCurrent(cachedHandoffSnapshot)) {
          flashQuickCopyBtn('copyFailedBtn');
          return { ok: false, reason: 'load_failed' };
        }
        const snap = cachedHandoffSnapshot;
        let text = '';
        if (normKind === 'prompt') {
          const hasPrompt =
            snap.confirmedConversation === true &&
            Boolean(snap.anchors && snap.anchors.confirmed === true);
          if (!hasPrompt) {
            flashQuickCopyBtn('copyFailedBtn');
            return { ok: false, reason: 'prompt_unavailable' };
          }
          if (cachedHandoffGreeting.mode === 'custom' && handoffGreetingCustomDirty) {
            void commitHandoffGreetingCustom(cachedHandoffGreeting.custom, { fromDebounce: true });
          }
          text = buildSemanticHandoffPrompt(snap, currentLang);
        } else if (normKind === 'compact') {
          text = resolveCompactCommandText(snap, currentLang);
        } else {
          text = snap?.markdown || '';
        }
        if (!text) {
          flashQuickCopyBtn('copyFailedBtn');
          return { ok: false, reason: 'empty' };
        }
        const copied = await copyTextToClipboard(text);
        if (
          popoutQuickActionSeq !== reqSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          getConfirmedConversationId() !== reqConfirmedConv
        ) {
          return { ok: false, reason: 'stale_target' };
        }
        flashQuickCopyBtn(
          copied
            ? (normKind === 'prompt'
                ? 'handoffPromptCopiedBtn'
                : normKind === 'compact'
                  ? 'handoffCompactCopiedBtn'
                  : 'copiedBtn')
            : 'copyFailedBtn'
        );
        return {
          ok: copied,
          kind: normKind,
          text,
          conversationId: snap?.conversationId || reqConfirmedConv
        };
      } finally {
        if (popoutQuickActionSeq === reqSeq) {
          popoutQuickHandoffBusyKind = '';
        }
        updatePopoutHandoffControls();
      }
    }

    function flashPopoutOpenTip(msgKey, durationMs = 2500, labelKey = '') {
      const openBtn = document.getElementById('popout-window-btn');
      if (!openBtn) return;
      if (popoutFeedbackTimer !== null) {
        clearTimeout(popoutFeedbackTimer);
        popoutFeedbackTimer = null;
      }
      popoutFeedbackTipKey = msgKey || '';
      popoutFeedbackLabelKey = labelKey || '';
      renderPopoutControls();
      popoutFeedbackTimer = setTimeout(() => {
        popoutFeedbackTimer = null;
        popoutFeedbackTipKey = '';
        popoutFeedbackLabelKey = '';
        renderPopoutControls();
      }, durationMs);
    }

    async function initPopoutUi() {
      renderPopoutControls();
      renderAutoFollowChip(cachedWatchdog);
      if (!isPopoutCompanionMode()) return;
      if (isFramelessIslandMode()) {
        bindFramelessIslandListeners();
        renderFramelessControls();
        renderFramelessCapsule();
        syncFramelessIslandBounds({ animate: false, force: true });
      }
      try {
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify({ action: 'status' })
        });
        if (!res.ok) return;
        const data = await res.json();
        if (data && data.ok) {
          if (typeof data.alwaysOnTop === 'boolean') popoutAlwaysOnTop = data.alwaysOnTop;
          if (typeof data.alwaysOnTopSupported === 'boolean') popoutAlwaysOnTopSupported = data.alwaysOnTopSupported;
          if (typeof data.showQuota === 'boolean') {
            popoutShowQuota = data.showQuota;
            if (typeof renderQuotaUi === 'function') renderQuotaUi();
          }
          if (typeof data.hostOnly === 'boolean') framelessHostOnly = data.hostOnly;
          if (typeof data.autoLaunch === 'boolean') framelessAutoLaunch = data.autoLaunch;
          if (Number.isFinite(Number(data.prefsSeq))) framelessLastPrefsSeq = Number(data.prefsSeq);
          if (Number.isFinite(Number(data.focusSeq))) framelessLastFocusSeq = Number(data.focusSeq);
          if (isFramelessIslandMode()) {
            const initTheme = data.theme === 'mocha' ? 'mocha' : data.theme === 'light' ? 'light' : '';
            const rawInitPal = typeof data.palette === 'string' ? data.palette.trim().toLowerCase() : '';
            const initPalette =
              rawInitPal && typeof PALETTE_ORDER !== 'undefined' && Array.isArray(PALETTE_ORDER) && PALETTE_ORDER.includes(rawInitPal)
                ? rawInitPal
                : '';
            if (initTheme && typeof applyThemeMode === 'function' && resolveEffectiveTheme(currentThemeMode) !== initTheme) {
              applyThemeMode(initTheme, false, { skipPopoutSync: true });
            }
            if (initPalette && typeof applyPaletteMode === 'function' && currentPaletteMode !== initPalette) {
              applyPaletteMode(initPalette, false, { skipPopoutSync: true });
            }
            if ((data.lang === 'zh' || data.lang === 'en') && data.lang !== currentLang && typeof setLanguage === 'function') {
              setLanguage(data.lang, false);
            }
            postFramelessIslandMessage({ type: 'setPin', enabled: popoutAlwaysOnTop });
            postFramelessIslandMessage({ type: 'setHostOnly', enabled: framelessHostOnly });
          }
          const seededFocus = data.lastHostFocused && typeof data.lastHostFocused === 'object' ? data.lastHostFocused : null;
          const seededId = seededFocus && isValidSwitcherConvId(seededFocus.conversationId)
            ? seededFocus.conversationId.trim()
            : '';
          const seededTs = seededId ? Number(seededFocus.ts || 0) : 0;
          if (seededId && typeof seededFocus.title === 'string' && seededFocus.title.trim()) {
            rememberHostFocusTitle(seededId, seededFocus.title);
          }
          if (
            seededId &&
            Number.isFinite(seededTs) &&
            seededTs > 0 &&
            !window.sidecar &&
            !selectedConvOverride &&
            !getNativeHostConversationId() &&
            !inferredFallbackConvId
          ) {
            inferredFallbackConvId = seededId;
            lastAppliedHostFocusTs = Math.max(lastAppliedHostFocusTs, seededTs);
            lastAutoFollowAnchorTs = Math.max(lastAutoFollowAnchorTs, seededTs);
            ++hostSwitchEpoch;
            renderAutoFollowChip(cachedWatchdog);
            if (cachedConvId !== seededId) {
              scheduleMicrotaskSafe(() => refreshData(false, { queueIfInFlight: true }));
            }
          }
          renderPopoutControls();
          if (isFramelessIslandMode()) {
            if (typeof syncThemeColorMeta === 'function') {
              const chromeState = syncThemeColorMeta();
              if (chromeState && chromeState.palette && chromeState.theme) {
                lastSyncedPopoutChromeKey = `${chromeState.palette}:${chromeState.theme}`;
              }
            }
          } else if (popoutAlwaysOnTopSupported && typeof syncPopoutWindowChromeTheme === 'function') {
            syncPopoutWindowChromeTheme(true);
          }
        }
      } catch {} finally {
        if (isFramelessIslandMode()) {
          void startFramelessIslandStream();
        }
      }
    }

    async function openPopoutCompanion() {
      if (popoutOpening) return;
      markPopoutNewSeen();
      popoutOpening = true;
      popoutFeedbackTipKey = '';
      popoutFeedbackLabelKey = '';
      if (popoutFeedbackTimer !== null) {
        clearTimeout(popoutFeedbackTimer);
        popoutFeedbackTimer = null;
      }
      renderPopoutControls();
      let feedbackKey = '';
      let feedbackLabelKey = '';
      let feedbackMs = 2500;
      try {
        const activeConv = getActiveConversationId();
        const effectiveTheme = typeof resolveEffectiveTheme === 'function' ? resolveEffectiveTheme(currentThemeMode) : 'light';
        const effectivePalette = typeof normalizePaletteMode === 'function' ? normalizePaletteMode(currentPaletteMode) : 'macaron';
        const effectiveLang = currentLang === 'zh' ? 'zh' : 'en';
        const openBody = {
          action: 'open',
          theme: effectiveTheme,
          palette: effectivePalette,
          lang: effectiveLang,
          ...(isValidSwitcherConvId(activeConv) ? { conversationId: activeConv.trim() } : {})
        };
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify(openBody)
        });
        let data = null;
        try {
          data = await res.json();
        } catch {}
        if (res.ok && data && data.ok) {
          if (typeof data.alwaysOnTop === 'boolean') popoutAlwaysOnTop = data.alwaysOnTop;
          if (typeof data.alwaysOnTopSupported === 'boolean') popoutAlwaysOnTopSupported = data.alwaysOnTopSupported;
          if (typeof data.showQuota === 'boolean') {
            popoutShowQuota = data.showQuota;
            if (typeof renderQuotaUi === 'function') renderQuotaUi();
          }
          if (data.focusedExisting) {
            feedbackKey = 'popoutFocusedTip';
            feedbackLabelKey = 'popoutFocusedLabel';
          } else {
            feedbackKey = 'popoutOpenTip';
            feedbackLabelKey = 'popoutOpenedLabel';
            feedbackMs = 2000;
          }
        } else {
          const firefoxProfileTips = {
            firefox_profile_in_use: 'popoutFirefoxProfileBusy',
            firefox_profile_unavailable: 'popoutFirefoxProfileUnavailable',
            firefox_profile_prepare_failed: 'popoutFirefoxProfileUnavailable'
          };
          feedbackKey = firefoxProfileTips[data?.error] || 'popoutOpenFailed';
          feedbackLabelKey = 'popoutFailedLabel';
          feedbackMs = 3000;
        }
      } catch (e) {
        console.error('Failed to open popout companion window', e);
        feedbackKey = 'popoutOpenFailed';
        feedbackLabelKey = 'popoutFailedLabel';
        feedbackMs = 3000;
      } finally {
        popoutOpening = false;
        if (feedbackKey || feedbackLabelKey) {
          flashPopoutOpenTip(feedbackKey, feedbackMs, feedbackLabelKey);
        } else {
          renderPopoutControls();
        }
      }
    }

    async function togglePopoutAlwaysOnTop() {
      if (popoutPinBusy || !isPopoutCompanionMode()) return;
      popoutPinBusy = true;
      const nextEnabled = !popoutAlwaysOnTop;
      renderPopoutControls();
      try {
        const res = await apiFetch('/api/popout', {
          method: 'POST',
          body: JSON.stringify({ action: 'setAlwaysOnTop', enabled: nextEnabled })
        });
        let data = null;
        try {
          data = await res.json();
        } catch {}
        if (res.ok && data) {
          if (typeof data.alwaysOnTopSupported === 'boolean') {
            popoutAlwaysOnTopSupported = data.alwaysOnTopSupported;
          }
          if (data.ok) {
            popoutAlwaysOnTop = typeof data.alwaysOnTop === 'boolean' ? data.alwaysOnTop : Boolean(data.pinned);
            if (isFramelessIslandMode()) {
              postFramelessIslandMessage({ type: 'setPin', enabled: popoutAlwaysOnTop });
            }
          }
        }
      } catch (e) {
        console.error('Failed to toggle popout always-on-top', e);
      } finally {
        popoutPinBusy = false;
        renderPopoutControls();
      }
    }

    function toggleStandaloneAutoFollow() {
      if (window.sidecar || getNativeHostConversationId()) return;
      if (selectedConvOverride) {
        resumeStandaloneAutoFollow();
        return;
      }
      const curTarget = getActiveConversationId();
      if (isValidSwitcherConvId(curTarget)) {
        selectedConvOverride = curTarget.trim();
        ++hostSwitchEpoch;
        renderSessionSwitcher(cachedWatchdog);
        renderAutoFollowChip(cachedWatchdog);
        refreshData(false, { queueIfInFlight: true });
        return;
      }
      resumeStandaloneAutoFollow();
    }

    function resumeStandaloneAutoFollow() {
      if (window.sidecar || getNativeHostConversationId()) return;
      if (!selectedConvOverride) {
        const switched = maybeAdvanceStandaloneFallbackConversation(cachedWatchdog);
        if (!switched) {
          refreshData(false, { queueIfInFlight: true });
        }
        return;
      }
      selectedConvOverride = '';
      inferredFallbackConvId = '';
      lastAppliedHostFocusTs = 0;
      lastAutoFollowAnchorTs = 0;
      ++hostSwitchEpoch;
      ++refreshSeq;
      ++watchdogActionSeq;
      ++searchRequestSeq;
      pendingCustomOverrideConvId = '';
      windowCustomIntervalOpen = false;
      sawOutOfOrderWatchdogAction = false;
      lastObservedWatchdogIncidentKey = '';
      resetManualWarmState();
      resetHandoffDrawerTargetMode();
      clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
      resetPanelGuidanceState();
      updateWatchdogIncidentButtons();
      renderSessionSwitcher(cachedWatchdog);
      renderAutoFollowChip(cachedWatchdog);
      const switched = maybeAdvanceStandaloneFallbackConversation(cachedWatchdog);
      if (!switched) {
        refreshData(false, { queueIfInFlight: true, forceRestart: true });
      }
    }

    async function resolveHostWorkspacePaths() {
      if (!window.sidecar || typeof window.sidecar.getWorkspaceUris !== 'function') {
        return [];
      }
      if (!hostWorkspaceInitStarted) {
        hostWorkspaceInitStarted = true;
        if (typeof window.sidecar.onWorkspaceChange === 'function') {
          try {
            window.sidecar.onWorkspaceChange((uris) => {
              if (Array.isArray(uris)) {
                const myWsSeq = ++wsChangeSeq;
                const nextPaths = uris.map(decodeWorkspaceUriClient).filter(Boolean);
                const prevKey = lastNotifiedWorkspaceKey;
                const nextKey = Array.from(new Set(nextPaths)).sort().join('|');
                cachedHostWorkspacePaths = nextPaths;
                if (nextKey) lastNotifiedWorkspaceKey = nextKey;
                const workspaceChanged = Boolean(nextKey && prevKey && prevKey !== nextKey);
                if (workspaceChanged) {
                  pendingWorkspaceReconcile = true;
                }
                const runReconcile = () => {
                  if (myWsSeq !== wsChangeSeq) return;
                  const livePaths = Array.isArray(cachedHostWorkspacePaths) ? cachedHostWorkspacePaths : [];
                  let reconciled = false;
                  if (livePaths.length > 0 && (workspaceChanged || pendingWorkspaceReconcile || !selectedConvOverride)) {
                    reconciled = reconcileActiveConversationWithWorkspace(livePaths, {
                      triggerRefresh: true,
                      workspaceChanged,
                      fromFreshWatchdog: false
                    });
                  }
                  if (workspaceChanged && !reconciled) {
                    refreshData(false, { queueIfInFlight: true, forceRestart: true });
                  }
                };
                if (cachedWatchdog && cachedWatchdog.pendingJump) {
                  Promise.resolve(consumePendingJumpIfEligible(cachedWatchdog)).then(runReconcile, runReconcile);
                } else {
                  runReconcile();
                }
              }
            });
          } catch {}
        }
      }
      if (Array.isArray(cachedHostWorkspacePaths)) {
        return cachedHostWorkspacePaths;
      }
      try {
        let guardTimer = null;
        const urisPromise = Promise.resolve(window.sidecar.getWorkspaceUris()).then(
          (uris) => {
            const decoded = Array.isArray(uris) ? uris.map(decodeWorkspaceUriClient).filter(Boolean) : [];
            if (!Array.isArray(cachedHostWorkspacePaths)) {
              cachedHostWorkspacePaths = decoded;
            }
            const decodedKey = Array.from(new Set(decoded)).sort().join('|');
            if (decodedKey && !lastNotifiedWorkspaceKey) {
              lastNotifiedWorkspaceKey = decodedKey;
            }
            const livePaths = Array.isArray(cachedHostWorkspacePaths) ? cachedHostWorkspacePaths : decoded;
            if (cachedWatchdog && livePaths.length > 0 && (pendingWorkspaceReconcile || !selectedConvOverride)) {
              reconcileActiveConversationWithWorkspace(livePaths, {
                triggerRefresh: true,
                wd: cachedWatchdog,
                workspaceChanged: pendingWorkspaceReconcile
              });
            }
            return { timedOut: false, decoded: livePaths };
          },
          () => ({ timedOut: true, decoded: [] })
        );
        const timeoutPromise = new Promise((resolve) => {
          guardTimer = setTimeout(() => {
            guardTimer = null;
            resolve({ timedOut: true, decoded: [] });
          }, HOST_WORKSPACE_TIMEOUT_MS);
        });
        const winner = await Promise.race([urisPromise, timeoutPromise]);
        if (guardTimer !== null) clearTimeout(guardTimer);
        return winner.decoded;
      } catch {
        return [];
      }
    }

    function t(key, vars) {
      const dict = I18N[currentLang] || I18N.en;
      let str = Object.prototype.hasOwnProperty.call(dict, key)
        ? dict[key]
        : (Object.prototype.hasOwnProperty.call(I18N.en, key) ? I18N.en[key] : key);
      if (vars && typeof vars === 'object') {
        for (const [k, v] of Object.entries(vars)) {
          str = str.replaceAll(`{${k}}`, String(v ?? ''));
        }
      }
      return str;
    }

    function tCat(catId, fallback) {
      const k = CAT_I18N_KEYS[catId];
      return k ? t(k) : (fallback || catId);
    }

    function tSeg(segKey, fallback) {
      const k = SEG_I18N_KEYS[segKey];
      return k ? t(k) : (fallback || segKey);
    }

    function fmtSourceLabel(src) {
      const raw = String(src || '').trim();
      if (!raw) return '';
      const k = SOURCE_I18N_KEYS[raw];
      return k ? t(k) : raw;
    }

    function fmtBustCause(cause) {
      const raw = String(cause || '').trim();
      if (!raw) return '';
      const k = Object.prototype.hasOwnProperty.call(BUST_CAUSE_I18N_KEYS, raw) ? BUST_CAUSE_I18N_KEYS[raw] : null;
      return k ? t(k) : raw;
    }

    function fmtBustReadState(state) {
      const raw = String(state || '').trim();
      if (!raw) return '';
      const k = Object.prototype.hasOwnProperty.call(BUST_READ_STATE_I18N_KEYS, raw) ? BUST_READ_STATE_I18N_KEYS[raw] : null;
      return k ? t(k) : '';
    }

    function isNonNegFiniteCount(val) {
      return typeof val === 'number' && Number.isFinite(val) && val >= 0;
    }

    function hasValidDriftBreakdown(db, expectedTotal = null) {
      if (
        !db ||
        typeof db !== 'object' ||
        !isNonNegFiniteCount(db.zeroRead) ||
        !isNonNegFiniteCount(db.partialRead) ||
        !isNonNegFiniteCount(db.unreportedRead)
      ) {
        return false;
      }
      if (expectedTotal !== null) {
        return db.zeroRead + db.partialRead + db.unreportedRead === expectedTotal;
      }
      return true;
    }

    function hasValidPriorContextMatch(pm) {
      return Boolean(
        pm &&
        typeof pm === 'object' &&
        isNonNegFiniteCount(pm.referenceStepIndex) &&
        isNonNegFiniteCount(pm.recoveryStepIndex)
      );
    }

    function fmtTurnBustDetail(turnItem, turns, turnIdx, isMultiSession = false) {
      if (!turnItem || !turnItem.isBust) return '';
      const causeLabel = fmtBustCause(turnItem.bustCause);
      const parts = [];
      if (turnItem.bustCause === 'prefix_drift') {
        const rsLabel = fmtBustReadState(turnItem.bustReadState);
        if (rsLabel) parts.push(rsLabel);
      }
      const pm = turnItem.priorContextMatch;
      if (hasValidPriorContextMatch(pm)) {
        const refStep = pm.referenceStepIndex;
        const prevTurn = !isMultiSession && turnIdx > 0 ? turns[turnIdx - 1] : null;
        const refLabel =
          prevTurn && isNonNegFiniteCount(prevTurn.stepIndex) && prevTurn.stepIndex === refStep && isNonNegFiniteCount(prevTurn.turn)
            ? t('turnRefNum', { turn: prevTurn.turn })
            : t('stepRefNum', { step: refStep });
        parts.push(t('priorContextMatchNote', { ref: refLabel }));
      }
      const causeWithDetail =
        parts.length > 0
          ? t('turnBustCauseWithDetail', { cause: causeLabel, detail: parts.join(t('turnBustDetailSep')) })
          : causeLabel;
      return t('turnBustTag', { cause: causeWithDetail });
    }

    function updateLangButtons() {
      const zhBtn = document.getElementById('lang-zh-btn');
      const enBtn = document.getElementById('lang-en-btn');
      if (zhBtn) zhBtn.className = currentLang === 'zh' ? 'seg-btn is-active' : 'seg-btn';
      if (enBtn) enBtn.className = currentLang === 'en' ? 'seg-btn is-active' : 'seg-btn';
    }

    function applyStaticTranslations() {
      try {
        if (document.documentElement) {
          document.documentElement.lang = currentLang === 'zh' ? 'zh-CN' : 'en';
        }
        document.title = isPopoutCompanionMode() ? POPOUT_WINDOW_TITLE : t('pageTitle');
      } catch {}
      if (typeof document.querySelectorAll !== 'function') return;
      document.querySelectorAll('[data-i18n]').forEach((el) => {
        const key = el.getAttribute('data-i18n');
        if (key) el.textContent = t(key);
      });
      document.querySelectorAll('[data-i18n-html]').forEach((el) => {
        const key = el.getAttribute('data-i18n-html');
        if (key) el.innerHTML = t(key);
      });
      document.querySelectorAll('[data-i18n-title]').forEach((el) => {
        const key = el.getAttribute('data-i18n-title');
        if (key) el.title = t(key);
      });
      document.querySelectorAll('[data-i18n-placeholder]').forEach((el) => {
        const key = el.getAttribute('data-i18n-placeholder');
        if (key) el.placeholder = t(key);
      });
      document.querySelectorAll('[data-i18n-aria-label]').forEach((el) => {
        const key = el.getAttribute('data-i18n-aria-label');
        if (key && typeof el.setAttribute === 'function') el.setAttribute('aria-label', t(key));
      });
    }

    function updateScopeUiTexts() {
      const purgeBtn = document.getElementById('purge-btn');
      const cutoffLabel = document.getElementById('cutoff-scope-label');
      if (currentScope === 'conversation') {
        if (purgeBtn) {
          purgeBtn.innerText = t('purgeConvBtn');
          purgeBtn.title = t('purgeConvTip');
        }
        if (cutoffLabel) cutoffLabel.innerText = t('cutoffConvLabel');
      } else if (currentScope === 'app') {
        if (purgeBtn) {
          purgeBtn.innerText = t('purgeAppBtn');
          purgeBtn.title = t('purgeAppTip');
        }
        if (cutoffLabel) cutoffLabel.innerText = t('cutoffAppLabel');
      } else {
        if (purgeBtn) {
          purgeBtn.innerText = t('purgeLifetimeBtn');
          purgeBtn.title = t('purgeLifetimeTip');
        }
        if (cutoffLabel) cutoffLabel.innerText = t('cutoffLifetimeLabel');
      }

      const scopeName =
        currentScope === 'conversation'
          ? t('scopeConv')
          : currentScope === 'app'
            ? t('scopeApp')
            : t('scopeLifetime');
      const explainEl = document.getElementById('exempt-scope-explain');
      if (explainEl) {
        explainEl.innerHTML = t('scopeExplainHtml', { scope: escapeHtml(scopeName) });
      } else {
        const scopeNote = document.getElementById('exempt-scope-note');
        if (scopeNote) scopeNote.innerText = scopeName;
      }
    }

    function isKvCacheStale() {
      return kvConsecutiveFailures >= 2;
    }

    function formatKvStaleNotice() {
      const errText = kvLastError ? String(kvLastError) : 'cache-diag failed';
      const lastOkStr = kvLastSuccessAt ? new Date(kvLastSuccessAt).toLocaleTimeString() : '';
      if (currentLang === 'zh') {
        return lastOkStr
          ? `缓存数据已过期（连续 ${kvConsecutiveFailures} 次刷新失败：${errText}；上次成功 ${lastOkStr}）`
          : `缓存数据已过期（连续 ${kvConsecutiveFailures} 次刷新失败：${errText}）`;
      }
      return lastOkStr
        ? `Cache data stale (${kvConsecutiveFailures} consecutive failures: ${errText}; last ok ${lastOkStr})`
        : `Cache data stale (${kvConsecutiveFailures} consecutive failures: ${errText})`;
    }

    function renderPopoutRefreshHealth() {
      const statsStale = Boolean(isPopoutCompanionMode() && consecutiveRefreshFailures >= 2 && cachedDisconnectedErr);
      const kvStale = Boolean(kvConsecutiveFailures >= 2 && kvLastError);
      const isStale = statsStale || kvStale;
      const refreshBtn = document.getElementById('refresh-btn');
      if (refreshBtn) {
        setElClass(refreshBtn, 'is-stale', isStale);
        if (statsStale) {
          refreshBtn.title = t('errorPrefix', { msg: cachedDisconnectedErr });
        } else if (kvStale) {
          refreshBtn.title = formatKvStaleNotice();
        } else {
          refreshBtn.title = t('refreshTip');
        }
      }
      if (isPopoutCompanionMode()) {
        const boxEl = document.getElementById('ctx-overview-box');
        if (boxEl && !kvStale) {
          setElClass(boxEl, 'is-stale', statsStale);
          if (statsStale) {
            boxEl.title = t('errorPrefix', { msg: cachedDisconnectedErr });
            if (boxEl.dataset) boxEl.dataset.statsStaleTitle = '1';
          } else if (boxEl.dataset?.statsStaleTitle === '1') {
            boxEl.title = '';
            boxEl.dataset.statsStaleTitle = '0';
          }
        }
      }
    }

    function renderKvCacheHealth() {
      const stale = isKvCacheStale();
      const notice = stale ? formatKvStaleNotice() : '';
      const cardEl = document.getElementById('kv-cache-card');
      const boxEl = document.getElementById('ctx-overview-box');
      const synthEl = document.getElementById('kv-ctx-synth-note');
      const wmEl = document.getElementById('kv-watermark-badge');
      if (cardEl) {
        setElClass(cardEl, 'is-stale', stale);
        if (cardEl.dataset) {
          cardEl.dataset.kvStale = stale ? '1' : '0';
          cardEl.dataset.kvFailures = String(kvConsecutiveFailures);
        }
        if (stale) {
          cardEl.title = notice;
          if (cardEl.dataset) cardEl.dataset.kvStaleTitle = '1';
        } else if (cardEl.dataset?.kvStaleTitle === '1') {
          cardEl.title = '';
          cardEl.dataset.kvStaleTitle = '0';
        }
      }
      if (boxEl) {
        setElClass(boxEl, 'is-stale', stale);
        if (boxEl.dataset) {
          boxEl.dataset.kvStale = stale ? '1' : '0';
        }
      }
      if (wmEl) {
        setElClass(wmEl, 'is-stale', stale);
        if (stale) {
          if (wmEl.dataset && wmEl.dataset.kvSavedTitle === undefined) {
            wmEl.dataset.kvSavedTitle = wmEl.title || '';
          }
          wmEl.title = notice;
        } else if (wmEl.dataset && wmEl.dataset.kvSavedTitle !== undefined) {
          wmEl.title = wmEl.dataset.kvSavedTitle;
          delete wmEl.dataset.kvSavedTitle;
        }
      }
      if (synthEl) {
        setElClass(synthEl, 'is-stale', stale);
        if (stale) {
          const baseText =
            synthEl.dataset && synthEl.dataset.kvBaseText !== undefined
              ? synthEl.dataset.kvBaseText
              : String(synthEl.textContent || '');
          if (synthEl.dataset && synthEl.dataset.kvBaseText === undefined) {
            synthEl.dataset.kvBaseText = baseText;
          }
          synthEl.textContent = baseText && baseText !== '--' ? `${baseText} · ${notice}` : notice;
          synthEl.title = notice;
        } else if (synthEl.dataset && synthEl.dataset.kvBaseText !== undefined) {
          synthEl.textContent = synthEl.dataset.kvBaseText;
          delete synthEl.dataset.kvBaseText;
          synthEl.title = '';
        }
      }
      renderPopoutRefreshHealth();
    }

    function renderTelemetryBanner() {
      renderPopoutRefreshHealth();
      const bannerEl = document.getElementById('telemetry-banner');
      const srcEl = document.getElementById('telemetry-source');
      const updEl = document.getElementById('last-updated-text');
      if (cachedDisconnectedErr) {
        if (bannerEl) {
          setElVisible(bannerEl, true);
          if (typeof bannerEl.removeAttribute === 'function') bannerEl.removeAttribute('hidden');
          if (bannerEl.dataset) bannerEl.dataset.disconnected = '1';
        }
        if (updEl) updEl.innerText = t('errorPrefix', { msg: cachedDisconnectedErr });
        if (srcEl) {
          srcEl.innerHTML = `${escapeHtml(t('showingStatsFor'))} <span class="text-err">${escapeHtml(t('disconnected'))}</span>`;
        }
        return;
      }
      if (bannerEl) {
        setElVisible(bannerEl, false);
        if (typeof bannerEl.setAttribute === 'function') bannerEl.setAttribute('hidden', '');
        if (bannerEl.dataset) bannerEl.dataset.disconnected = '0';
      }
      if (updEl) {
        updEl.innerText = cachedLastUpdatedDate
          ? t('updatedAt', { t: cachedLastUpdatedDate.toLocaleTimeString() })
          : t('updating');
      }
      let scopeLabel = t('scopeBannerConv');
      if (currentScope === 'app') {
        const bootStr = cachedStats?.appStartTime
          ? new Date(cachedStats.appStartTime).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
          : '';
        scopeLabel = bootStr
          ? `${t('scopeBannerApp')} (${t('scopeBannerSince', { t: bootStr })})`
          : t('scopeBannerApp');
      } else if (currentScope === 'lifetime') {
        scopeLabel = t('scopeBannerLifetime');
      } else if (cachedConvId) {
        scopeLabel = `${t('scopeBannerConv')} (${cachedConvId.slice(0, 8)}...)`;
      }
      if (srcEl) {
        srcEl.innerHTML = `
          ${escapeHtml(t('showingStatsFor'))} <span class="telemetry-source-val">${escapeHtml(scopeLabel)}</span>
        `;
      }
    }

    function renderHandoffMeta() {
      const metaEl = document.getElementById('kv-handoff-meta');
      if (!metaEl || !cachedHandoffData) return;
      const sizeLabel = formatBytes(Number(cachedHandoffData.bytes || 0));
      const truncTag = cachedHandoffData.truncated ? ` · ${t('handoffTruncated')}` : '';
      const sumPart = cachedHandoffData.summary ? ` · ${cachedHandoffData.summary}` : '';
      metaEl.textContent = `${sizeLabel}${truncTag}${sumPart}`;
    }

    let userSwitchedLang = false;
    let autoSyncedInitialZh = false;

    async function syncUiLangToServer(lang) {
      try {
        await sendWatchdogAction({ action: 'setUiLang', lang });
      } catch {}
    }

    function setLanguage(lang, syncServer = false) {
      const next = lang === 'zh' ? 'zh' : 'en';
      currentLang = next;
      if (syncServer) {
        userSwitchedLang = true;
      }
      try {
        if (typeof localStorage !== 'undefined' && localStorage) {
          localStorage.setItem(LANG_STORAGE_KEY, next);
        }
      } catch {}
      applyLanguageUi();
      if (syncServer) {
        syncUiLangToServer(next);
      }
    }


    function applyLanguageUi() {
      updateLangButtons();
      applyStaticTranslations();
      updateThemeButton();
      renderPopoutControls();
      renderAutoFollowChip(cachedWatchdog);
      updateSectionJumpTooltips();
      updateActiveBadge(isProtectionPaused);
      updateScopeUiTexts();
      updateHandoffButtonStyle(cachedCompactAdvice);
      renderHandoffGreetingControls();
      renderTelemetryBanner();
      renderKvCacheHealth();
      if (cachedRemoteNotify) {
        renderRemoteNotifyPanel(cachedRemoteNotify, { forceLabelsOnly: true });
      } else {
        updateFeaturePill('rn-enable-btn', t('rnEnableLabel'), remoteNotifyDraftEnabled);
      }
      if (cachedQuotaState) {
        renderQuotaUi(cachedQuotaState);
      }
      if (cachedStats) {
        updateCutoffDropdown(cachedStats);
        updateExemptionsList(cachedStats);
        updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), (cachedStats.cliFilter ?? cachedStats.cliFilterEnabled) !== false);
        updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), (cachedStats.readDedup ?? cachedStats.readDedupEnabled) !== false);
        renderCoreSettingsOverrides(cachedStats);
        renderStorageHealth(cachedDoctor?.storageHealth || cachedStats.storageHealth);
        renderGhostEfficiency(cachedStats.ghost);
        if (cachedStats.sandboxCapBytes) {
          const capEl = document.getElementById('sandbox-cap');
          if (capEl) capEl.innerText = t('capFormat', { size: formatBytes(cachedStats.sandboxCapBytes) });
        }
        const totalRaw = Number(cachedStats.totalRawBytes || 0);
        const totalRet = Number(cachedStats.totalReturnedBytes || 0);
        const keptOut = Number(cachedStats.keptOutBytes !== undefined ? cachedStats.keptOutBytes : Math.max(0, totalRaw - totalRet));
        const rawRate = totalRaw > 0 ? ((keptOut / totalRaw) * 100) : Number(cachedStats.savingsPercent || 0);
        const rateStr = rawRate.toFixed(1) + '%';
        const sources = Number(cachedStats.sourcesCount || 0);
        const srcCntEl = document.getElementById('sources-count');
        if (srcCntEl) srcCntEl.innerText = sources === 1 ? t('inSourcesOne') : t('inSourcesMany', { n: sources });
        const badgeEl = document.getElementById('comparison-badge');
        if (badgeEl) badgeEl.innerText = t('pctSaved', { rate: totalRaw > 0 || rawRate > 0 ? rateStr : '0.0%' });
      } else {
        const cutoffSelect = document.getElementById('cutoff-select');
        if (cutoffSelect && Array.isArray(cutoffSelect.options)) {
          for (const opt of cutoffSelect.options) {
            if (opt.value === '46080') opt.textContent = t('cutoffHostCap');
            else if (opt.value === '0') opt.textContent = t('cutoffNone');
            else if (opt.dataset && opt.dataset.customCutoff === '1') {
              opt.textContent = t('cutoffCustomFmt', { size: formatBytes(Number(opt.value)) });
            }
          }
        }
        const rawCutoffVal = cutoffSelect && cutoffSelect.value !== undefined && cutoffSelect.value !== ''
          ? Number(cutoffSelect.value)
          : 46080;
        renderGateReadCutoff(Number.isFinite(rawCutoffVal) ? rawCutoffVal : 46080, cachedCutoffMeta);
        if (cachedGhost) {
          renderGhostEfficiency(cachedGhost);
        }
        const cliBtn = document.getElementById('toggle-cli-filter-btn');
        const dedupBtn = document.getElementById('toggle-read-dedup-btn');
        updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), cliBtn?.dataset?.enabled !== '0');
        updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), dedupBtn?.dataset?.enabled !== '0');
      }
      if (cachedDoctor) {
        const docEl = document.getElementById('doctor-status');
        if (docEl && cachedDoctor.status) {
          docEl.innerText = cachedDoctor.status === 'HEALTHY' ? t('statusHealthy') : cachedDoctor.status;
        }
      } else {
        const docEl = document.getElementById('doctor-status');
        if (docEl && (docEl.innerText === 'HEALTHY' || docEl.innerText === '健康')) {
          docEl.innerText = t('statusHealthy');
        }
      }
      if (cachedResume) {
        renderRecentSourcesAndEvents(cachedResume);
      }
      if (cachedSafetyAudit) {
        renderSafetyAuditCard(cachedSafetyAudit);
      }
      if (cachedKv) {
        renderKvCacheCard(cachedKv);
      } else {
        renderSynthesizedContextSummary();
        renderPanelGuidance();
        if (kvTtlState) {
          renderLocalTtlCountdown();
        }
      }
      if (cachedWatchdog) {
        renderWatchdogCard(cachedWatchdog, { preserveEpoch: true });
        if (
          !shouldAcceptKeepalivePayload(cachedWatchdog.ttlKeepalive) &&
          !shouldAcceptKeepalivePayload(cachedKv?.ttlKeepalive)
        ) {
          renderKeepaliveControls(window.sidecar && !getActiveConversationId() ? unboundKeepaliveState : null);
        }
      } else {
        const wdEnableBtn = document.getElementById('wd-enable-btn');
        const wdNotifyBtn = document.getElementById('wd-notify-btn');
        const kvTtlNotifyBtn = document.getElementById('kv-ttl-notify-btn');
        updateFeaturePill('wd-enable-btn', t('wdEnableLabel'), wdEnableBtn?.dataset?.enabled !== '0');
        updateFeaturePill('wd-notify-btn', t('wdNotifyLabel'), wdNotifyBtn?.dataset?.enabled === '1');
        updateFeaturePill('kv-ttl-notify-btn', t('kvTtlNotifyLabel'), kvTtlNotifyBtn?.dataset?.enabled === '1');
        renderGlobalKeepaliveControls(
          cachedGlobalKeepalive.globalMaxCount,
          cachedGlobalKeepalive.fallbackMaxCount,
          cachedGlobalKeepalive.globalIntervalSec
        );
        renderKeepaliveMinContextControls(cachedGlobalKeepalive.minContextPct);
        renderKeepaliveControls(null);
        const sevBadge = document.getElementById('wd-severity-badge');
        const phaseBadge = document.getElementById('wd-phase-badge');
        const statusHint = document.getElementById('wd-status-hint');
        if (sevBadge) {
          sevBadge.className = 'meta-tag is-ok';
          sevBadge.textContent = t('wdSevIdle');
        }
        if (phaseBadge) phaseBadge.classList.add('hidden');
        if (statusHint) {
          statusHint.textContent = t('wdHintIdle');
          statusHint.classList.remove('hidden');
        }
        renderSessionSwitcher(null);
      }
      if (handoffDrawerOpen && handoffDrawerTargetedAlert && handoffDrawerTargetedEnded && !cachedHandoffData) {
        renderTargetedHandoffAlertEndedUi();
      } else {
        if (cachedHandoffData) {
          renderHandoffMeta();
        }
        renderHandoffWarmthHint();
        updateHandoffActionButtons();
        const previewEl = document.getElementById('kv-handoff-preview');
        if (previewEl && lastHandoffMarkdown) {
          previewEl.textContent = lastHandoffMarkdown;
        }
      }
      if (cachedStats && cachedStats.starPrompt) {
        renderStarMilestoneBanner(cachedStats.starPrompt);
      }
      updateAutoUpdateInstallBtn();
      renderVersionUpdateUi();
      renderUpdateSourceUi();
    }

    function renderStarMilestoneBanner(sp) {
      const banner = document.getElementById('star-milestone-banner');
      if (!banner) return;
      if (!sp || typeof sp !== 'object') {
        if (starCopyHideTimer === null) banner.classList.add('hidden');
        return;
      }
      cachedStarPrompt = sp;
      if (sp.state && sp.state !== 'pending') {
        starPromptResolvedLocally = true;
      }
      if (starPromptResolvedLocally || !sp.shouldShow || sp.state !== 'pending') {
        if (starCopyHideTimer === null) banner.classList.add('hidden');
        return;
      }
      const msgEl = document.getElementById('star-banner-msg');
      if (msgEl) {
        const savedBytes = Number(sp.lifetimeSavedBytes || sp.milestoneSavedBytes || 0);
        msgEl.textContent =
          savedBytes > 0
            ? t('starBannerMsgSavings', { savedText: formatBytes(savedBytes) })
            : t('starBannerMsgAudit');
      }
      banner.classList.remove('hidden');
    }

    async function persistStarPromptState(state) {
      try {
        const res = await apiFetch('/api/star-prompt', {
          method: 'POST',
          body: JSON.stringify({ state })
        });
        if (res && res.ok) {
          const data = await res.json();
          if (data && data.starPrompt) {
            cachedStarPrompt = data.starPrompt;
            if (cachedStats) cachedStats.starPrompt = data.starPrompt;
          }
        }
      } catch {}
    }

    function hideStarBannerNow() {
      const banner = document.getElementById('star-milestone-banner');
      if (banner) banner.classList.add('hidden');
    }

    function handleHeaderStarClick() {
      if (cachedStarPrompt && cachedStarPrompt.state === 'pending' && !starPromptResolvedLocally) {
        starPromptResolvedLocally = true;
        if (starCopyHideTimer !== null) {
          clearTimeout(starCopyHideTimer);
          starCopyHideTimer = null;
        }
        hideStarBannerNow();
        persistStarPromptState('clicked');
      }
    }

    function handleStarBannerOpen() {
      starPromptResolvedLocally = true;
      if (starCopyHideTimer !== null) {
        clearTimeout(starCopyHideTimer);
        starCopyHideTimer = null;
      }
      hideStarBannerNow();
      persistStarPromptState('clicked');
    }

    function handleStarBannerDismiss() {
      starPromptResolvedLocally = true;
      if (starCopyHideTimer !== null) {
        clearTimeout(starCopyHideTimer);
        starCopyHideTimer = null;
      }
      hideStarBannerNow();
      persistStarPromptState('dismissed');
    }

    async function handleStarBannerCopyCli() {
      starPromptResolvedLocally = true;
      let copied = false;
      if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        try {
          await navigator.clipboard.writeText(GH_STAR_CLI_CMD);
          copied = true;
        } catch {}
      }
      if (!copied && typeof document.createElement === 'function' && document.body) {
        const ta = document.createElement('textarea');
        ta.value = GH_STAR_CLI_CMD;
        ta.setAttribute('readonly', '');
        ta.style.position = 'fixed';
        ta.style.top = '-9999px';
        ta.style.left = '-9999px';
        document.body.appendChild(ta);
        ta.focus();
        ta.select();
        try {
          copied = Boolean(document.execCommand('copy'));
        } catch {
          copied = false;
        } finally {
          document.body.removeChild(ta);
        }
      }
      persistStarPromptState('copied_cli');
      const fb = document.getElementById('star-banner-feedback');
      if (fb) {
        fb.textContent = copied
          ? t('starBannerCopiedNotice')
          : t('starBannerCopyFailedNotice', { cmd: GH_STAR_CLI_CMD });
        fb.classList.remove('hidden');
      }
      if (starCopyHideTimer !== null) clearTimeout(starCopyHideTimer);
      starCopyHideTimer = setTimeout(() => {
        starCopyHideTimer = null;
        if (fb) fb.classList.add('hidden');
        hideStarBannerNow();
      }, 2500);
    }

    function updateActiveBadge(isPaused) {
      isProtectionPaused = Boolean(isPaused);
      const btn = document.getElementById('toggle-active-btn');
      const dot = document.getElementById('active-dot');
      const text = document.getElementById('active-text');
      if (!btn || !dot || !text) return;

      if (isProtectionPaused) {
        btn.className = 'status-btn is-paused';
        btn.title = t('pausedTip');
        dot.className = 'status-dot is-paused';
        text.innerText = t('pausedText');
      } else {
        btn.className = 'status-btn is-active';
        btn.title = t('activeTip');
        dot.className = 'status-dot is-active';
        text.innerText = t('activeText');
      }
    }

    let activeToggleSeq = 0;

    async function toggleActiveState() {
      const mySeq = ++activeToggleSeq;
      const reqHostEpoch = hostSwitchEpoch;
      ++refreshSeq;
      const mutScope = currentScope;
      const prevPaused = isProtectionPaused;
      const nextPaused = !prevPaused;
      updateActiveBadge(nextPaused);
      try {
        const convId = getActiveConversationId();

        const res = await apiFetch('/api/toggle-active', {
          method: 'POST',
          body: JSON.stringify({ scope: mutScope, conversationId: convId, paused: nextPaused })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        if (mySeq !== activeToggleSeq || hostSwitchEpoch !== reqHostEpoch) return;
        const nextPausedVal = data?.paused ?? data?.isPaused;
        if (currentScope === mutScope && nextPausedVal !== undefined) {
          updateActiveBadge(nextPausedVal);
        }
      } catch (e) {
        console.error('Failed to toggle active state', e);
        if (mySeq === activeToggleSeq && hostSwitchEpoch === reqHostEpoch && currentScope === mutScope) {
          updateActiveBadge(prevPaused);
        }
      }
    }

    function applyScopeSelection(scope) {
      currentScope = scope;
      const convBtn = document.getElementById('scope-conv-btn');
      const appBtn = document.getElementById('scope-app-btn');
      const lifetimeBtn = document.getElementById('scope-lifetime-btn');

      if (convBtn) convBtn.className = scope === 'conversation' ? 'seg-btn is-active' : 'seg-btn';
      if (appBtn) appBtn.className = scope === 'app' ? 'seg-btn is-active' : 'seg-btn';
      if (lifetimeBtn) lifetimeBtn.className = scope === 'lifetime' ? 'seg-btn is-active' : 'seg-btn';

      updateScopeUiTexts();

      if (cachedQuotaState) {
        renderQuotaUi(cachedQuotaState);
      }
      if (cachedStats) {
        updateCutoffDropdown(cachedStats);
        updateExemptionsList(cachedStats);
      }
    }

    function setScope(scope) {
      applyScopeSelection(scope);

      ++watchdogActionSeq;
      ++searchRequestSeq;
      lastObservedWatchdogIncidentKey = '';
      resetManualWarmState();
      resetHandoffDrawerTargetMode();
      clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
      resetPanelGuidanceState();
      updateWatchdogIncidentButtons();
      renderSessionSwitcher(cachedWatchdog);
      renderManualWarmControls();

      refreshData(true);
    }

    function calculateMaxLineRange(bytes) {
      const b = Number(bytes || 0);
      if (b <= 0) return 0;
      return Math.min(800, Math.max(50, Math.round(b / 40)));
    }

    function formatBytes(bytes) {
      const b = Number(bytes || 0);
      if (b <= 0) return "0 B";
      if (b < 1024) return b + " B";
      if (b < 1024 * 1024) return (b / 1024).toFixed(1) + " KB";
      return (b / (1024 * 1024)).toFixed(2) + " MB";
    }

    function escapeHtml(val) {
      return String(val ?? "")
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
    }

    function getCsrfToken() {
      return document.querySelector('meta[name="agy-dart-token"]')?.getAttribute('content') || '';
    }

    async function apiFetch(path, options = {}) {
      const params = new URLSearchParams(window.location.search);
      const token = params.get('token');
      const csrfToken = getCsrfToken();

      const finalUrl = path;

      const headers = new Headers(options.headers || {});
      if (token && !headers.has('X-Sidecar-Token')) {
        headers.set('X-Sidecar-Token', token);
      }
      if (csrfToken && !headers.has('X-Agy-Dart-Token')) {
        headers.set('X-Agy-Dart-Token', csrfToken);
      }
      const method = (options.method || 'GET').toUpperCase();
      let body = options.body;
      if (method === 'POST') {
        if (!headers.has('Content-Type')) {
          headers.set('Content-Type', 'application/json');
        }
        if (body === undefined) {
          body = '{}';
        }
      }

      const fetchOpts = { ...options, method, headers };
      if (body !== undefined) fetchOpts.body = body;

      if (window.sidecar && typeof window.sidecar.fetch === 'function') {
        return window.sidecar.fetch(finalUrl, fetchOpts);
      }
      return fetch(finalUrl, fetchOpts);
    }

    function renderGateReadCutoff(activeCutoff, s) {
      const gateReadCutoff = document.getElementById('gate-read-cutoff');
      if (!gateReadCutoff) return;
      const guardMode = (s && s.readGuardMode) || 'soft';
      if (activeCutoff === 0 || guardMode === 'off') {
        gateReadCutoff.innerText = t('gateReadDisabled');
      } else {
        const fmtTier = (b) => {
          const n = Number(b || 0);
          if (n <= 0) return t('tierOff');
          return n % 1024 === 0 ? `${n / 1024} KB` : formatBytes(n);
        };
        const maxLines = calculateMaxLineRange(activeCutoff);
        const noiseStr = fmtTier(s && s.noiseMaxReadBytes !== undefined ? s.noiseMaxReadBytes : 16384);
        const reviewStr = fmtTier(s && s.reviewMaxReadBytes !== undefined ? s.reviewMaxReadBytes : 131072);
        const key = guardMode === 'strict' ? 'gateReadStrict' : 'gateReadEnabled';
        gateReadCutoff.innerText = t(key, { size: formatBytes(activeCutoff), lines: maxLines, noise: noiseStr, review: reviewStr });
      }
    }

    function updateCutoffDropdown(s) {
      if (s && typeof s === 'object') cachedCutoffMeta = s;
      const cutoffSelect = document.getElementById('cutoff-select');
      const DEFAULT_CUTOFF_VAL = 46080;
      let activeCutoff = DEFAULT_CUTOFF_VAL;
      if (currentScope === 'lifetime') {
        activeCutoff = s.globalCutoffBytes !== undefined && s.globalCutoffBytes !== null ? s.globalCutoffBytes : DEFAULT_CUTOFF_VAL;
      } else if (currentScope === 'app') {
        activeCutoff = s.appCutoffBytes !== undefined && s.appCutoffBytes !== null ? s.appCutoffBytes : (s.globalCutoffBytes ?? DEFAULT_CUTOFF_VAL);
      } else {
        activeCutoff = s.conversationCutoffBytes !== undefined && s.conversationCutoffBytes !== null ? s.conversationCutoffBytes : (s.cutoffBytes ?? DEFAULT_CUTOFF_VAL);
      }

      if (!cutoffSelect) {
        renderGateReadCutoff(activeCutoff, s);
        renderCutoffOverrideBadge(activeCutoff, s);
        return;
      }

      const targetVal = String(activeCutoff);
      let matched = false;
      const existingCustom = typeof cutoffSelect.querySelector === 'function'
        ? cutoffSelect.querySelector('option[data-custom-cutoff="1"]')
        : null;
      const cutoffOptions = cutoffSelect.options ? Array.from(cutoffSelect.options) : [];
      for (const opt of cutoffOptions) {
        if (opt.value === '46080') opt.textContent = t('cutoffHostCap');
        else if (opt.value === '0') opt.textContent = t('cutoffNone');
      }
      for (const opt of cutoffOptions) {
        if (opt.value === targetVal && !(opt.dataset && opt.dataset.customCutoff === '1')) {
          cutoffSelect.value = targetVal;
          matched = true;
          break;
        }
      }
      if (matched) {
        if (existingCustom && typeof cutoffSelect.removeChild === 'function') {
          try { cutoffSelect.removeChild(existingCustom); } catch {}
        }
      } else if (targetVal === '0') {
        cutoffSelect.value = '0';
      } else if (typeof document.createElement === 'function' && typeof cutoffSelect.appendChild === 'function') {
        const customOpt = existingCustom || document.createElement('option');
        customOpt.value = targetVal;
        customOpt.textContent = t('cutoffCustomFmt', { size: formatBytes(activeCutoff) });
        if (typeof customOpt.setAttribute === 'function') customOpt.setAttribute('data-custom-cutoff', '1');
        if (customOpt.dataset) customOpt.dataset.customCutoff = '1';
        if (!existingCustom) {
          cutoffSelect.appendChild(customOpt);
          if (Array.isArray(cutoffSelect.options) && !cutoffSelect.options.includes(customOpt)) {
            cutoffSelect.options.push(customOpt);
          }
        }
        cutoffSelect.value = targetVal;
      } else {
        cutoffSelect.value = targetVal;
      }
      if (cutoffSelect.dataset) cutoffSelect.dataset.lastConfirmedCutoff = cutoffSelect.value;

      renderGateReadCutoff(activeCutoff, s);
      renderCutoffOverrideBadge(activeCutoff, s);
    }

    function renderCutoffOverrideBadge(activeCutoff, s) {
      const badge = document.getElementById('cutoff-override-badge');
      if (!badge) return;
      const meta = s && typeof s === 'object' ? s : {};
      const scopeSource =
        currentScope === 'lifetime'
          ? (meta.globalCutoffSource || meta.cutoffSource || '')
          : currentScope === 'app'
            ? (meta.appCutoffSource || meta.cutoffSource || '')
            : (meta.conversationCutoffSource || meta.cutoffSource || '');
      const overrideSource =
        scopeSource === 'env' || scopeSource === 'config'
          ? scopeSource
          : currentScope === 'lifetime' && (meta.cutoffOverriddenBy === 'env' || meta.cutoffOverriddenBy === 'config')
            ? meta.cutoffOverriddenBy
            : null;
      if (!overrideSource) {
        badge.textContent = '';
        badge.title = '';
        if (badge.dataset) delete badge.dataset.overrideSource;
        badge.classList?.add('hidden');
        return;
      }
      const srcLabel = overrideSource === 'env' ? t('cutoffSourceEnv') : t('cutoffSourceConfig');
      const fmtCutoff = (b) => (Number(b) === 0 ? t('cutoffNone') : formatBytes(Number(b)));
      const effText = fmtCutoff(activeCutoff);
      badge.textContent = t('cutoffOverrideBadge', { source: srcLabel });
      if (
        currentScope === 'lifetime' &&
        meta.savedGlobalCutoffBytes !== null &&
        meta.savedGlobalCutoffBytes !== undefined
      ) {
        badge.title = t('cutoffOverrideTip', {
          source: srcLabel,
          effective: effText,
          saved: fmtCutoff(meta.savedGlobalCutoffBytes)
        });
      } else {
        badge.title = t('cutoffOverrideTipNoSaved', {
          source: srcLabel,
          effective: effText
        });
      }
      if (badge.dataset) badge.dataset.overrideSource = overrideSource;
      badge.classList?.remove('hidden');
    }

    function renderCoreSettingsOverrides(s) {
      const info = s && s.settingsInfo && typeof s.settingsInfo === 'object' ? s.settingsInfo : null;
      const applyBadge = (elId, item, fmtVal) => {
        const badge = document.getElementById(elId);
        if (!badge) return;
        const overrideSource = item && (item.overriddenBy === 'env' || item.overriddenBy === 'config')
          ? item.overriddenBy
          : null;
        if (!overrideSource) {
          badge.textContent = '';
          badge.title = '';
          if (badge.dataset) delete badge.dataset.overrideSource;
          badge.classList?.add('hidden');
          return;
        }
        const srcLabel = overrideSource === 'env' ? t('cutoffSourceEnv') : t('cutoffSourceConfig');
        const effVal = fmtVal(item.effective, item);
        const savedRaw = item.saved !== undefined ? item.saved : item.savedMaxCount;
        const savedVal = savedRaw === null || savedRaw === undefined ? '--' : fmtVal(savedRaw, item);
        badge.textContent = t('settingOverrideBadge', { source: srcLabel });
        badge.title = t('settingOverrideTip', {
          source: srcLabel,
          effective: effVal,
          saved: savedVal
        });
        if (badge.dataset) badge.dataset.overrideSource = overrideSource;
        badge.classList?.remove('hidden');
      };
      const fmtBool = (v) => (v ? t('stateOn') : t('stateOff'));
      const fmtKa = (v, item) => {
        const count = typeof v === 'number' ? v : Number(item?.effectiveMaxCount || 0);
        return count > 0 ? `×${count}` : t('stateOff');
      };
      applyBadge('cli-filter-override-badge', info?.cliFilter, fmtBool);
      applyBadge('read-dedup-override-badge', info?.readDedup, fmtBool);
      applyBadge('wd-override-badge', info?.watchdog, fmtBool);
      applyBadge('ka-override-badge', info?.ttlKeepalive, fmtKa);
    }

    function renderStorageHealth(storageHealth) {
      const subEl = document.getElementById('db-reclaimable-sub');
      const compactBtn = document.getElementById('vacuum-only-btn');
      const reclaimBytes = Number(storageHealth?.reclaimableBytes || 0);
      const reclaimPct = Number(storageHealth?.reclaimablePct || 0);
      const showFragmentation = reclaimBytes > 0 && (reclaimBytes >= 65536 || reclaimPct >= 10);
      if (subEl) {
        if (showFragmentation) {
          subEl.textContent = t('storageReclaimableFmt', {
            size: formatBytes(reclaimBytes),
            pct: Math.round(reclaimPct)
          });
          subEl.classList?.remove('hidden');
        } else {
          subEl.textContent = '';
          subEl.classList?.add('hidden');
        }
      }
      if (compactBtn) {
        if (showFragmentation) compactBtn.classList?.remove('hidden');
        else compactBtn.classList?.add('hidden');
      }
    }

    let cutoffMutationSeq = 0;
    const CUTOFF_STATS_FIELDS = [
      'cutoffBytes',
      'globalCutoffBytes',
      'appCutoffBytes',
      'conversationCutoffBytes',
      'hasAppCutoffOverride',
      'hasConversationCutoffOverride',
      'cutoffSource',
      'globalCutoffSource',
      'appCutoffSource',
      'conversationCutoffSource',
      'savedGlobalCutoffBytes',
      'cutoffOverriddenBy'
    ];

    async function changeCutoff(newVal) {
      const myCutoffSeq = ++cutoffMutationSeq;
      const reqHostEpoch = hostSwitchEpoch;
      ++refreshSeq;
      const mutScope = currentScope;
      const cutoffSelect = document.getElementById('cutoff-select');
      const prevSelectVal = cutoffSelect ? (cutoffSelect.dataset?.lastConfirmedCutoff ?? '46080') : null;
      const prevCutoffFields = cachedStats
        ? CUTOFF_STATS_FIELDS.map((k) => [k, Object.prototype.hasOwnProperty.call(cachedStats, k), cachedStats[k]])
        : null;
      try {
        const convId = getActiveConversationId();
        const cutoffBytes = newVal === '0' || newVal === 0 ? 0 : parseInt(newVal, 10);

        if (cutoffSelect) cutoffSelect.value = String(cutoffBytes);
        renderGateReadCutoff(cutoffBytes, cachedStats);
        if (cachedStats) {
          if (mutScope === 'lifetime') {
            cachedStats.globalCutoffBytes = cutoffBytes;
            cachedStats.appCutoffBytes = cutoffBytes;
            if (!cachedStats.hasConversationCutoffOverride) {
              cachedStats.conversationCutoffBytes = cutoffBytes;
              cachedStats.cutoffBytes = cutoffBytes;
            }
          } else if (mutScope === 'app') {
            cachedStats.appCutoffBytes = cutoffBytes;
            cachedStats.hasAppCutoffOverride = true;
          } else {
            cachedStats.conversationCutoffBytes = cutoffBytes;
            cachedStats.cutoffBytes = cutoffBytes;
            cachedStats.hasConversationCutoffOverride = true;
          }
        }

        const res = await apiFetch('/api/cutoff', {
          method: 'POST',
          body: JSON.stringify({ cutoff: cutoffBytes, scope: mutScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const respData = await res.json().catch(() => null);
        if (myCutoffSeq !== cutoffMutationSeq || hostSwitchEpoch !== reqHostEpoch) return;
        if (respData && cachedStats) {
          if (respData.globalCutoffBytes !== undefined) cachedStats.globalCutoffBytes = respData.globalCutoffBytes;
          if (respData.appCutoffBytes !== undefined) cachedStats.appCutoffBytes = respData.appCutoffBytes;
          if (respData.conversationCutoffBytes !== undefined) cachedStats.conversationCutoffBytes = respData.conversationCutoffBytes;
          if (respData.globalCutoffSource !== undefined) cachedStats.globalCutoffSource = respData.globalCutoffSource;
          if (respData.appCutoffSource !== undefined) cachedStats.appCutoffSource = respData.appCutoffSource;
          if (respData.conversationCutoffSource !== undefined) cachedStats.conversationCutoffSource = respData.conversationCutoffSource;
          if (respData.savedGlobalCutoffBytes !== undefined) cachedStats.savedGlobalCutoffBytes = respData.savedGlobalCutoffBytes;
          if (respData.effectiveSource !== undefined) cachedStats.cutoffSource = respData.effectiveSource;
          cachedStats.cutoffOverriddenBy = respData.overriddenBy ?? null;
          if (respData.effectiveCutoffBytes !== undefined && mutScope === currentScope) {
            cachedStats.cutoffBytes = respData.effectiveCutoffBytes;
          }
        }
        if (currentScope === mutScope && respData && (respData.overriddenBy || cachedStats)) {
          if (cachedStats) {
            updateCutoffDropdown(cachedStats);
          } else if (respData.effectiveCutoffBytes !== undefined) {
            updateCutoffDropdown({
              cutoffBytes: respData.effectiveCutoffBytes,
              globalCutoffBytes: respData.globalCutoffBytes ?? respData.effectiveCutoffBytes,
              appCutoffBytes: respData.appCutoffBytes ?? respData.effectiveCutoffBytes,
              conversationCutoffBytes: respData.conversationCutoffBytes ?? respData.effectiveCutoffBytes,
              cutoffSource: respData.effectiveSource,
              globalCutoffSource: respData.globalCutoffSource ?? respData.effectiveSource,
              appCutoffSource: respData.appCutoffSource,
              conversationCutoffSource: respData.conversationCutoffSource,
              savedGlobalCutoffBytes: respData.savedGlobalCutoffBytes ?? respData.savedCutoffBytes,
              cutoffOverriddenBy: respData.overriddenBy ?? null
            });
          }
        }
        if (currentScope === mutScope && cutoffSelect && cutoffSelect.dataset) cutoffSelect.dataset.lastConfirmedCutoff = cutoffSelect.value;
        refreshData(true);
      } catch (err) {
        console.error("Failed to update cutoff:", err);
        if (myCutoffSeq !== cutoffMutationSeq || hostSwitchEpoch !== reqHostEpoch) return;
        if (cachedStats && prevCutoffFields) {
          for (const [k, existed, val] of prevCutoffFields) {
            if (existed) cachedStats[k] = val;
            else delete cachedStats[k];
          }
        }
        if (currentScope === mutScope) {
          if (cachedStats) {
            updateCutoffDropdown(cachedStats);
          } else if (cutoffSelect && prevSelectVal !== null) {
            cutoffSelect.value = prevSelectVal;
            const restoredBytes = prevSelectVal === '0' ? 0 : (parseInt(prevSelectVal, 10) || 46080);
            updateCutoffDropdown({ cutoffBytes: restoredBytes, appCutoffBytes: restoredBytes, globalCutoffBytes: restoredBytes, conversationCutoffBytes: restoredBytes });
          }
        }
      }
    }

    const DEFAULT_CATEGORIES_META = [
      { id: 'images', name: 'Images', extensions: ['.png', '.jpg', '.jpeg', '.gif', '.webp', '.svg', '.bmp', '.ico', '.tiff', '.psd'] },
      { id: 'documents', name: 'Documents', extensions: ['.pdf', '.docx', '.doc', '.xlsx', '.xls', '.pptx', '.ppt', '.odt', '.rtf'] },
      { id: 'code', name: 'Source Code', extensions: ['.js', '.mjs', '.cjs', '.ts', '.tsx', '.jsx', '.py', '.rs', '.go', '.java', '.c', '.cpp', '.h', '.cs', '.html', '.css', '.yaml', '.yml', '.sh', '.ps1'] },
      { id: 'models3d', name: '3D Models', extensions: ['.blend', '.fbx', '.obj', '.gltf', '.glb', '.stl', '.dae', '.3ds', '.step', '.iges'] },
      { id: 'music', name: 'Music', extensions: ['.mp3', '.wav', '.ogg', '.flac', '.aac', '.m4a', '.wma', '.midi'] },
      { id: 'video', name: 'Video', extensions: ['.mp4', '.mov', '.avi', '.mkv', '.webm', '.flv', '.wmv', '.m4v'] },
      { id: 'archives', name: 'Archives', extensions: ['.zip', '.tar', '.gz', '.7z', '.rar', '.wasm'] }
    ];

    const DEFAULT_ACTIVE_CATEGORIES = ['images', 'documents', 'models3d', 'music', 'video', 'archives'];

    function getActiveCategories(s) {
      if (!s) return [...DEFAULT_ACTIVE_CATEGORIES];
      let list = null;
      if (currentScope === 'lifetime') {
        list = s.globalExemptCategories;
      } else if (currentScope === 'app') {
        list = s.appExemptCategories || s.globalExemptCategories;
      } else {
        list = s.conversationExemptCategories || s.exemptCategories;
      }
      return Array.isArray(list) ? list : [...DEFAULT_ACTIVE_CATEGORIES];
    }

    function setActiveCategories(s, cats, scope = currentScope) {
      if (!s) return;
      if (scope === currentScope) s.exemptCategories = cats;
      if (scope === 'lifetime') {
        s.globalExemptCategories = cats;
      } else if (scope === 'app') {
        s.appExemptCategories = cats;
      } else {
        s.conversationExemptCategories = cats;
      }
    }

    function updateExemptionsList(s) {
      const categoriesContainer = document.getElementById('category-toggles');
      const catSummary = document.getElementById('category-summary');
      const categoriesList = s && s.fileCategories && s.fileCategories.length ? s.fileCategories : DEFAULT_CATEGORIES_META;
      const activeCats = getActiveCategories(s);

      if (categoriesContainer) {
        categoriesContainer.innerHTML = categoriesList.map(cat => {
          const isActive = activeCats.includes(cat.id);
          const extCount = cat.extensions ? cat.extensions.length : 0;
          const extSample = cat.extensions ? cat.extensions.slice(0, 6).join(', ') + (cat.extensions.length > 6 ? ', ...' : '') : '';
          const localizedName = tCat(cat.id, cat.name);
          const tooltip = escapeHtml(t('catTip', {
            name: localizedName,
            count: extCount,
            sample: extSample,
            action: isActive ? t('actionDisable') : t('actionEnable')
          }));
          const safeId = escapeHtml(cat.id);
          const safeName = escapeHtml(localizedName);

          return `
            <button data-cat="${safeId}" onclick="toggleCategory(this.dataset.cat)"
                    class="toggle-chip ${isActive ? 'is-on' : ''}"
                    title="${tooltip}">
              <span class="toggle-chip-dot"></span>
              <span>${safeName}</span>
            </button>
          `;
        }).join('');
      }

      if (catSummary) {
        catSummary.innerText = t('catSummary', { active: activeCats.length, total: categoriesList.length });
      }

      const tagsContainer = document.getElementById('exempt-tags');
      const customCount = document.getElementById('custom-count');
      let customList = [];
      if (s) {
        if (currentScope === 'lifetime') {
          customList = s.globalCustomExtensions || [];
        } else if (currentScope === 'app') {
          customList = s.appCustomExtensions || s.globalCustomExtensions || [];
        } else {
          customList = s.conversationCustomExtensions || s.customExtensions || [];
        }
      }

      if (tagsContainer) {
        if (customList && customList.length > 0) {
          tagsContainer.innerHTML = customList.map(ext => {
            const safeExt = escapeHtml(ext);
            return `
            <span class="ext-chip">
              <span>${safeExt}</span>
              <button data-ext="${safeExt}" onclick="removeExemption(this.dataset.ext)" class="ext-remove" title="${escapeHtml(t('removeCustomTip'))}">×</button>
            </span>
          `;
          }).join('');
        } else {
          tagsContainer.innerHTML = `<span class="muted-note">${escapeHtml(t('noCustomExt'))}</span>`;
        }
      }

      if (customCount) {
        customCount.innerText = t('customCount', { n: customList.length });
      }
    }

    let exemptMutationSeq = 0;

    async function toggleCategory(categoryId) {
      const mySeq = ++exemptMutationSeq;
      const reqHostEpoch = hostSwitchEpoch;
      ++refreshSeq;
      const mutScope = currentScope;
      if (!cachedStats) cachedStats = {};
      const activeCats = getActiveCategories(cachedStats);
      const isCurrentlyActive = activeCats.includes(categoryId);
      const nextEnabled = !isCurrentlyActive;
      const nextActive = isCurrentlyActive
        ? activeCats.filter(c => c !== categoryId)
        : [...activeCats, categoryId];

      setActiveCategories(cachedStats, nextActive, mutScope);
      updateExemptionsList(cachedStats);

      const convId = getActiveConversationId();
      try {
        const res = await apiFetch('/api/exemptions', {
          method: 'POST',
          body: JSON.stringify({ action: 'toggleCategory', category: categoryId, enabled: nextEnabled, scope: mutScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        if (mySeq !== exemptMutationSeq || hostSwitchEpoch !== reqHostEpoch) return;
        if (data && data.exemptCategories) {
          setActiveCategories(cachedStats, data.exemptCategories, mutScope);
          if (currentScope === mutScope) updateExemptionsList(cachedStats);
        }
      } catch (err) {
        console.error("Failed to toggle category:", err);
        if (mySeq !== exemptMutationSeq || hostSwitchEpoch !== reqHostEpoch) return;
        setActiveCategories(cachedStats, activeCats, mutScope);
        if (currentScope === mutScope) {
          updateExemptionsList(cachedStats);
        }
      }
    }

    async function addExemption() {
      const input = document.getElementById('new-exempt-input');
      const val = input.value.trim();
      if (!val) return;
      const cleanExt = val.startsWith('*.') ? val.slice(1) : val;
      if (!/^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$/.test(cleanExt)) {
        alert(t('alertAddExemptFail', { msg: t('invalidExtFmt') }));
        return;
      }

      ++refreshSeq;
      const convId = getActiveConversationId();

      try {
        const res = await apiFetch('/api/exemptions', {
          method: 'POST',
          body: JSON.stringify({ action: 'add', ext: cleanExt, scope: currentScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        input.value = '';
        refreshData(true);
      } catch (err) {
        alert(t('alertAddExemptFail', { msg: err.message }));
      }
    }

    async function removeExemption(ext) {
      ++refreshSeq;
      const convId = getActiveConversationId();

      try {
        const res = await apiFetch('/api/exemptions', {
          method: 'POST',
          body: JSON.stringify({ action: 'remove', ext, scope: currentScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        refreshData(true);
      } catch (err) {
        alert(t('alertRemoveExemptFail', { msg: err.message }));
      }
    }

    async function resetExemptions() {
      if (!confirm(t('confirmResetExempt'))) return;
      ++refreshSeq;
      const convId = getActiveConversationId();

      try {
        const res = await apiFetch('/api/exemptions', {
          method: 'POST',
          body: JSON.stringify({ action: 'reset', scope: currentScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        refreshData(true);
      } catch (err) {
        alert(t('alertResetExemptFail', { msg: err.message }));
      }
    }

    function renderRecentSourcesAndEvents(r) {
      if (!r) return;
      const recentSec = document.getElementById('recent-sources-section');
      if (recentSec && recentSec.classList && recentSec.classList.contains('hidden')) return;
      const sourcesDiv = document.getElementById('sources-list');
      if (!sourcesDiv) return;

      function formatItemPath(p) {
        if (!p) return "";
        const normalized = p.replace(/\\/g, "/");
        const parts = normalized.split("/").filter(Boolean);
        if (parts.length <= 3) return parts.join("/");
        return parts.slice(-3).join("/");
      }

      const items = [];
      if (r.recentEvents && r.recentEvents.length > 0) {
        const guardEvents = r.recentEvents.filter(ev => ev.kind === 'interception' || ev.kind === 'cli_filter' || ev.kind === 'dedup');
        for (const ev of guardEvents) {
          const displayPath = escapeHtml(formatItemPath(ev.path || ev.tool));
          const rawTitle = escapeHtml(`${ev.path || ev.tool}`);
          const saved = Math.max(0, Number(ev.sandbox_bytes || 0) - Number(ev.returned_bytes || 0));
          const safeAgent = escapeHtml(ev.agent || '');
          const agentBadge = (ev.agent && ev.agent !== 'antigravity' && ev.agent !== 'primary')
            ? `<span class="agent-tag" title="${escapeHtml(t('triggeredBySubagent', { agent: ev.agent }))}">${safeAgent}</span>`
            : '';
          const isFilter = ev.kind === 'cli_filter';
          const isDedup = ev.kind === 'dedup';
          const dotCls = isFilter ? 'is-filter' : isDedup ? 'is-dedup' : 'is-block';
          const labelCls = isFilter ? 'source-action-filter' : isDedup ? 'source-action-dedup' : 'source-action-block';
          const actionText = escapeHtml(
            isFilter
              ? t('filteredPrefix', { key: ev.key || 'cli' })
              : isDedup
                ? t('dedupPrefix', { tool: ev.tool })
                : t('blockedPrefix', { tool: ev.tool })
          );
          items.push(`
            <div class="source-row" title="${actionText} ${rawTitle}">
              <div class="source-left">
                <span class="source-dot ${dotCls}"></span>
                ${agentBadge}
                <span class="truncate">
                  <span class="${labelCls}">${actionText}</span>
                  <span>${displayPath}</span>
                </span>
              </div>
              <div class="source-right">
                <span class="${labelCls}">${formatBytes(saved)}</span>
                <span class="muted-note">${escapeHtml(t('savedWord'))}</span>
              </div>
            </div>
          `);
        }
      }

      if (r.recentSources && r.recentSources.length > 0) {
        for (const src of r.recentSources) {
          const safeId = escapeHtml(src.id);
          const safeLabel = escapeHtml(src.label);
          const chunkCount = Number(src.chunk_count) || 0;
          const bytesTotal = Number(src.bytes_total) || 0;
          const chunkWord = chunkCount === 1 ? t('chunkOne') : t('chunkMany');
          items.push(`
            <div data-source-id="${safeId}" data-source-label="${safeLabel}" onclick="inspectSourceEl(this)"
                 class="source-row is-clickable"
                 title="${escapeHtml(t('clickToInspectSource', { label: src.label }))}">
              <div class="source-left">
                <span class="source-dot is-index"></span>
                <span class="truncate">${safeLabel}</span>
              </div>
              <div class="source-right">
                <span>${formatBytes(bytesTotal)}</span>
                <span class="muted-note">(${chunkCount} ${escapeHtml(chunkWord)})</span>
                <svg class="btn-icon muted-note" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
                </svg>
              </div>
            </div>
          `);
        }
      }

      if (items.length > 0) {
        sourcesDiv.innerHTML = items.join('');
      } else {
        sourcesDiv.innerHTML = `<div class="muted-note">${escapeHtml(t('noSourcesView'))}</div>`;
      }
    }

    let autoRefreshInFlight = false;
    let autoRefreshPromise = null;
    let autoRefreshTargetKey = '';
    let autoRefreshStartedMs = 0;
    let activeRefreshPromise = null;
    let activeRefreshStartedMs = 0;
    let autoRefreshTimeoutTimer = null;
    let activeRefreshTargetKey = '';
    let activeAutoRefreshAbortController = null;
    let pendingFollowUpAutoRefresh = false;
    let lastWakeupStartedMs = 0;
    let lastWakeupTargetKey = '';

    function getCurrentRefreshTargetKey() {
      const convId = getActiveConversationId();
      const confirmed = isCurrentConversationConfirmed() ? '1' : '0';
      return `${currentScope}|${convId}|${confirmed}|${hostSwitchEpoch}`;
    }

    function clearAutoRefreshTimeout() {
      if (autoRefreshTimeoutTimer !== null) {
        clearTimeout(autoRefreshTimeoutTimer);
        autoRefreshTimeoutTimer = null;
      }
    }

    function abortInFlightAutoRefresh() {
      clearAutoRefreshTimeout();
      if (activeAutoRefreshAbortController) {
        try { activeAutoRefreshAbortController.abort(); } catch {}
        activeAutoRefreshAbortController = null;
      }
      activeRefreshTargetKey = '';
      activeRefreshPromise = null;
      activeRefreshStartedMs = 0;
    }

    function scheduleMicrotaskSafe(fn) {
      if (typeof queueMicrotask === 'function') {
        queueMicrotask(fn);
      } else {
        Promise.resolve().then(fn);
      }
    }

    function refreshData(manual = false, { queueIfInFlight = false, forceRestart = false, includeDoctor = false, fromStartup = false } = {}) {
      if (manual && !fromStartup && (pollTimer === null || (isPopoutCompanionMode() && !popoutTickerWorker))) {
        startDashboardPolling();
      }
      if (manual && !fromStartup && kvTtlState && kvTtlTimer === null) {
        ensureKvTtlTimerAlive();
      }
      if (
        manual &&
        !fromStartup &&
        cachedQuotaState &&
        cachedQuotaState.available
      ) {
        void refreshQuotaData(true);
      }
      const nowMs = Date.now();
      const nextTargetKey = getCurrentRefreshTargetKey();
      const hasAnyInFlight = Boolean(autoRefreshInFlight || activeRefreshPromise || activeAutoRefreshAbortController);
      const currentInFlightTarget = activeRefreshTargetKey || autoRefreshTargetKey;
      const targetChanged = Boolean(
        hasAnyInFlight &&
        currentInFlightTarget &&
        currentInFlightTarget !== nextTargetKey
      );
      const inFlightStartedMs = autoRefreshInFlight ? autoRefreshStartedMs : activeRefreshStartedMs;
      const isStaleInFlight = Boolean(
        !manual &&
        hasAnyInFlight &&
        inFlightStartedMs > 0 &&
        nowMs - inFlightStartedMs >= AUTO_REFRESH_TIMEOUT_MS
      );
      const shouldPreempt = Boolean(hasAnyInFlight && (manual || forceRestart || targetChanged || isStaleInFlight));
      if (shouldPreempt) {
        abortInFlightAutoRefresh();
        pendingFollowUpAutoRefresh = false;
        if (autoRefreshInFlight) {
          autoRefreshInFlight = false;
          autoRefreshPromise = null;
          autoRefreshTargetKey = '';
          autoRefreshStartedMs = 0;
        }
      } else if (!manual && autoRefreshInFlight && autoRefreshPromise) {
        if (queueIfInFlight) {
          pendingFollowUpAutoRefresh = true;
        }
        return autoRefreshPromise;
      } else if (!manual && activeRefreshPromise) {
        if (queueIfInFlight) {
          pendingFollowUpAutoRefresh = true;
        }
        return activeRefreshPromise;
      } else if (activeAutoRefreshAbortController) {
        abortInFlightAutoRefresh();
      }
      const controller = typeof AbortController === 'function' ? new AbortController() : null;
      activeRefreshTargetKey = nextTargetKey;
      activeRefreshStartedMs = nowMs;
      lastAutoPollTriggerMs = nowMs;
      if (!manual) {
        autoRefreshInFlight = true;
        autoRefreshTargetKey = nextTargetKey;
        autoRefreshStartedMs = nowMs;
      }
      if (controller) {
        activeAutoRefreshAbortController = controller;
      }
      let followUpAutoRefresh = false;
      let timeoutRef = null;
      const run = executeRefreshData(
        manual,
        () => {
          followUpAutoRefresh = true;
        },
        controller ? controller.signal : null,
        { includeDoctor, fromStartup }
      ).finally(() => {
        const wasActiveRun = activeRefreshPromise === run || (!manual && autoRefreshPromise === run);
        if (timeoutRef !== null && autoRefreshTimeoutTimer === timeoutRef) {
          clearTimeout(timeoutRef);
          autoRefreshTimeoutTimer = null;
        }
        if (activeRefreshPromise === run) {
          activeRefreshPromise = null;
          activeRefreshStartedMs = 0;
        }
        if (!manual && autoRefreshPromise === run) {
          autoRefreshInFlight = false;
          autoRefreshPromise = null;
          autoRefreshTargetKey = '';
          autoRefreshStartedMs = 0;
        }
        if (controller && activeAutoRefreshAbortController === controller) {
          activeAutoRefreshAbortController = null;
          activeRefreshTargetKey = '';
        } else if (!controller && activeRefreshTargetKey === nextTargetKey && !autoRefreshInFlight && !activeRefreshPromise) {
          activeRefreshTargetKey = '';
        }
        if (wasActiveRun && (followUpAutoRefresh || pendingFollowUpAutoRefresh)) {
          pendingFollowUpAutoRefresh = false;
          scheduleMicrotaskSafe(() => refreshData(false));
        }
      });
      activeRefreshPromise = run;
      if (!manual) autoRefreshPromise = run;
      if (typeof setTimeout === 'function') {
        clearAutoRefreshTimeout();
        timeoutRef = setTimeout(() => {
          if (autoRefreshTimeoutTimer === timeoutRef) {
            autoRefreshTimeoutTimer = null;
          }
          const stillSameAuto = !manual && autoRefreshPromise === run;
          const stillSameActive = activeRefreshPromise === run;
          const stillSameCtrl = Boolean(controller && activeAutoRefreshAbortController === controller);
          if (!stillSameAuto && !stillSameActive && !stillSameCtrl) return;
          if (stillSameActive) {
            activeRefreshPromise = null;
            activeRefreshStartedMs = 0;
          }
          if (stillSameAuto) {
            autoRefreshInFlight = false;
            autoRefreshPromise = null;
            autoRefreshTargetKey = '';
            autoRefreshStartedMs = 0;
          }
          if (stillSameCtrl) {
            try { controller.abort(); } catch {}
            activeAutoRefreshAbortController = null;
            activeRefreshTargetKey = '';
          }
          consecutiveRefreshFailures += 1;
          cachedDisconnectedErr = 'Request timed out';
          renderTelemetryBanner();
        }, AUTO_REFRESH_TIMEOUT_MS);
        autoRefreshTimeoutTimer = timeoutRef;
      }
      return run;
    }

    async function executeRefreshData(manual = false, scheduleFollowUpAutoRefresh = null, abortSignal = null, { includeDoctor = false, fromStartup = false } = {}) {
      const reqSeq = ++refreshSeq;
      const reqWdRenderSeq = watchdogRenderSeq;
      const reqAppliedWdActionSeq = latestAppliedWatchdogActionSeq;
      const reqScope = currentScope;
      let reqNativeId = getNativeHostConversationId();
      let reqConfirmedConv = getConfirmedConversationId();
      let reqHostEpoch = hostSwitchEpoch;
      const isStale = () => {
        if (abortSignal && abortSignal.aborted) {
          return true;
        }
        if (getNativeHostConversationId() !== reqNativeId) {
          syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
          if (typeof scheduleFollowUpAutoRefresh === 'function') {
            scheduleFollowUpAutoRefresh();
          }
          return true;
        }
        return (
          reqSeq !== refreshSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          currentScope !== reqScope ||
          getConfirmedConversationId() !== reqConfirmedConv
        );
      };
      const refreshIcon = document.getElementById('refresh-icon');
      if (manual && refreshIcon) refreshIcon.classList.add('spinning');

      try {
        const convId = getActiveConversationId();
        reqNativeId = getNativeHostConversationId();
        reqConfirmedConv = getConfirmedConversationId();
        reqHostEpoch = hostSwitchEpoch;
        const confirmedConv = isCurrentConversationConfirmed();
        cachedConvId = convId;
        let shouldSendHostFocus = false;
        if (window.sidecar && isSpecificConversationId(convId)) {
          if (pendingHostFocusEvent) {
            pendingHostFocusEvent = false;
            shouldSendHostFocus = true;
          } else if (manual && !fromStartup) {
            shouldSendHostFocus = true;
          } else if (
            fromStartup &&
            typeof document !== 'undefined' &&
            document.hidden !== true &&
            typeof document.hasFocus === 'function' &&
            document.hasFocus()
          ) {
            shouldSendHostFocus = true;
          }
        }
        const scopeBody = JSON.stringify({ scope: reqScope, conversationId: convId, conversationConfirmed: confirmedConv });
        const kaScopeBody = window.sidecar
          ? JSON.stringify({
              scope: reqScope,
              conversationId: convId,
              conversationConfirmed: confirmedConv,
              fromSidecarHost: true,
              ...(shouldSendHostFocus ? { hostFocusEvent: true } : {})
            })
          : scopeBody;

        const makePostOpts = (body) =>
          abortSignal ? { method: 'POST', body, signal: abortSignal } : { method: 'POST', body };

        const popoutSlim = isPopoutCompanionMode();
        const shouldFetchDoctor =
          !popoutSlim &&
          (manual ||
            includeDoctor ||
            !cachedDoctor ||
            Date.now() - lastDoctorFetchMs >= DOCTOR_AUTO_POLL_INTERVAL_MS);

        let wdAppliedInRefresh = false;
        let kvAppliedInRefresh = false;
        let statsFailed = false;

        const statsP = (async () => {
          try {
            const statsRes = await apiFetch('/api/stats', makePostOpts(kaScopeBody));
            if (!statsRes.ok) throw new Error(`Stats HTTP ${statsRes.status}`);
            const s = await statsRes.json();
            if (isStale()) return;
            cachedStats = s;
            if (Object.prototype.hasOwnProperty.call(s, 'quota')) {
              const incomingQ = s.quota;
              const prevQ = cachedQuotaState;
              const isNewerOrStateChange =
                !prevQ ||
                !incomingQ ||
                Boolean(incomingQ.available) !== Boolean(prevQ.available) ||
                Number(incomingQ.fetchedAt || 0) >= Number(prevQ.fetchedAt || 0);
              if (isNewerOrStateChange) {
                cachedQuotaState = incomingQ;
                renderQuotaUi(cachedQuotaState);
              }
            }
            renderStarMilestoneBanner(s.starPrompt);
            if (s.autoUpdateInstall && typeof s.autoUpdateInstall === 'object') {
              versionCheckState.autoUpdateInstall = s.autoUpdateInstall;
              updateAutoUpdateInstallBtn();
            }
            if (s.autoUpdateNotice && s.autoUpdateNotice.version) {
              if (versionCheckState.dismissedAutoNoticeVersion !== s.autoUpdateNotice.version) {
                versionCheckState.autoUpdatedNotice = s.autoUpdateNotice;
                renderVersionUpdateUi();
              }
            } else if (versionCheckState.autoUpdatedNotice) {
              versionCheckState.autoUpdatedNotice = null;
              renderVersionUpdateUi();
            }

            updateCutoffDropdown(s);
            updateExemptionsList(s);
            const srvPaused = s.paused ?? s.isPaused;
            if (srvPaused !== undefined) {
              updateActiveBadge(srvPaused);
            }
            updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), (s.cliFilter ?? s.cliFilterEnabled) !== false);
            updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), (s.readDedup ?? s.readDedupEnabled) !== false);
            renderCoreSettingsOverrides(s);
            if (s.storageHealth) {
              renderStorageHealth(s.storageHealth);
            }
            if (s.breakdown) {
              const cdEl = document.getElementById('cli-dedup-counts');
              if (cdEl) cdEl.innerText = `${Number(s.breakdown.cliFilters) || 0} / ${Number(s.breakdown.dedups) || 0}`;
            }
            renderGhostEfficiency(s.ghost);
            if (s.version) {
              const verEl = document.getElementById('dashboard-version');
              if (verEl) verEl.innerText = s.version.startsWith('v') ? s.version : `v${s.version}`;
            }

            if (s.sandboxCapBytes) {
              document.getElementById('sandbox-cap').innerText = t('capFormat', { size: formatBytes(s.sandboxCapBytes) });
            }

            const totalRaw = Number(s.totalRawBytes || 0);
            const totalRet = Number(s.totalReturnedBytes || 0);
            const keptOut = Number(s.keptOutBytes !== undefined ? s.keptOutBytes : Math.max(0, totalRaw - totalRet));
            const rawRate = totalRaw > 0 ? ((keptOut / totalRaw) * 100) : Number(s.savingsPercent || 0);
            const rateStr = rawRate.toFixed(1) + "%";
            const tokensPreserved = Number(s.tokensKeptOut !== undefined ? s.tokensKeptOut : Math.round(keptOut / 4));
            const chunks = Number(s.chunksCount || 0);
            const sources = Number(s.sourcesCount || 0);

            document.getElementById('reduction-rate').innerText = rateStr;
            document.getElementById('tokens-preserved').innerText = "~" + tokensPreserved.toLocaleString();
            document.getElementById('kept-out-kb').innerText = formatBytes(keptOut);
            document.getElementById('total-raw').innerText = formatBytes(totalRaw);
            document.getElementById('total-returned').innerText = formatBytes(totalRet);
            document.getElementById('chunks-count').innerText = chunks;
            document.getElementById('sources-count').innerText = sources === 1 ? t('inSourcesOne') : t('inSourcesMany', { n: sources });

            const badgeEl = document.getElementById('comparison-badge');
            const savedFillEl = document.getElementById('bar-saved-fill');
            const usedFillEl = document.getElementById('bar-used-fill');

            if (totalRaw > 0) {
              const savedPct = Math.max(0, Math.min(100, rawRate));
              const usedPct = Math.max(0, 100 - savedPct);

              if (badgeEl) badgeEl.innerText = t('pctSaved', { rate: rateStr });
              if (savedFillEl) savedFillEl.style.width = `${savedPct}%`;
              if (usedFillEl) usedFillEl.style.width = `${usedPct}%`;
            } else {
              const savedPct = Math.max(0, Math.min(100, rawRate));
              if (badgeEl) badgeEl.innerText = t('pctSaved', { rate: rawRate > 0 ? rateStr : '0.0%' });
              if (savedFillEl) savedFillEl.style.width = `${savedPct}%`;
              if (usedFillEl) usedFillEl.style.width = '0%';
            }
            renderSynthesizedContextSummary({ preserveCtxWhenMissing: !kvAppliedInRefresh });
            statsConsecutiveFailures = 0;
            statsLastError = null;
            statsLastSuccessAt = Date.now();
            cachedLastUpdatedDate = new Date();
            if (consecutiveRefreshFailures === 0) {
              cachedDisconnectedErr = null;
              renderTelemetryBanner();
            }
          } catch (err) {
            statsFailed = true;
            if (isStale()) return;
            console.error("Telemetry refresh failed:", err);
            statsConsecutiveFailures += 1;
            statsLastError = String(err?.message || err || 'Stats refresh failed');
            consecutiveRefreshFailures += 1;
            cachedDisconnectedErr = statsLastError;
            renderTelemetryBanner();
          }
        })();

        const docP = shouldFetchDoctor
          ? (async () => {
              try {
                const docRes = await apiFetch('/api/doctor', makePostOpts('{}'));
                if (docRes && docRes.ok) {
                  const d = await docRes.json();
                  if (isStale() || statsFailed) return;
                  cachedDoctor = d;
                  lastDoctorFetchMs = Date.now();
                  if (d.status) {
                    document.getElementById('doctor-status').innerText = d.status === 'HEALTHY' ? t('statusHealthy') : d.status;
                  }
                  const dbSizeEl = document.getElementById('db-size-label');
                  if (dbSizeEl && d.dbSizeBytes !== undefined) {
                    const totalDb = Number(d.dbSizeBytes || 0) + Number(d.walSizeBytes || 0);
                    dbSizeEl.innerText = `SQLite (${formatBytes(totalDb)})`;
                  }
                  if (d.storageHealth || d.reclaimableBytes !== undefined) {
                    renderStorageHealth(d.storageHealth || d);
                  }
                }
              } catch {}
            })()
          : Promise.resolve();

        const kvP = (async () => {
          try {
            const kvRes = await apiFetch('/api/cache-diag', makePostOpts(kaScopeBody));
            if (isStale()) return;
            if (!kvRes || !kvRes.ok) {
              kvConsecutiveFailures += 1;
              kvLastError = kvRes ? `Cache diag HTTP ${kvRes.status}` : 'Cache diag request failed';
              renderKvCacheHealth();
              return;
            }
            const kv = await kvRes.json();
            if (isStale()) return;
            if (!kv || kv.ok === false) {
              kvConsecutiveFailures += 1;
              kvLastError = String(kv?.error || 'Cache diagnostics unavailable');
              renderKvCacheHealth();
              return;
            }
            if (statsFailed) return;
            kvConsecutiveFailures = 0;
            kvLastError = null;
            kvLastSuccessAt = Date.now();
            if (wdAppliedInRefresh && cachedWatchdog && cachedWatchdog.enabled === false) {
              kv.conversationActive = false;
            }
            cachedKv = kv;
            kvAppliedInRefresh = true;
            if (
              wdAppliedInRefresh &&
              kv.ttlKeepalive?.coldMissTripped === true &&
              cachedWatchdog?.ttlKeepalive &&
              cachedWatchdog.ttlKeepalive.coldMissTripped === false &&
              cachedWatchdog.ttlKeepalive.conversationId &&
              cachedWatchdog.ttlKeepalive.conversationId === kv.ttlKeepalive.conversationId &&
              cachedWatchdog.ttlKeepalive.lastSentTs === kv.ttlKeepalive.lastSentTs
            ) {
              cachedWatchdog.ttlKeepalive = { ...cachedWatchdog.ttlKeepalive, coldMissTripped: true };
            }
            const preferredFallbackConvId =
              !kv.ttlKeepalive?.isSubagent &&
              typeof kv.ttlKeepalive?.conversationId === 'string' &&
              kv.ttlKeepalive.conversationId &&
              kv.ttlKeepalive.conversationId !== '__unbound__'
                ? kv.ttlKeepalive.conversationId
                : !kv.ttlKeepalive?.isSubagent && typeof kv.resolvedConversationId === 'string'
                  ? kv.resolvedConversationId
                  : '';
            if (
              !window.sidecar &&
              !convId &&
              (!isPopoutCompanionMode() || wdAppliedInRefresh) &&
              preferredFallbackConvId &&
              preferredFallbackConvId !== 'default' &&
              !isDisqualifiedSession(preferredFallbackConvId, cachedWatchdog) &&
              inferredFallbackConvId !== preferredFallbackConvId
            ) {
              inferredFallbackConvId = preferredFallbackConvId;
              renderSessionSwitcher(cachedWatchdog);
              if (typeof scheduleFollowUpAutoRefresh === 'function') {
                scheduleFollowUpAutoRefresh();
              } else {
                scheduleMicrotaskSafe(() => refreshData(false));
              }
            }
            const kvStaleForKeepalive = latestAppliedWatchdogActionSeq !== reqAppliedWdActionSeq;
            if (kvStaleForKeepalive) {
              if (cachedWatchdog?.ttlKeepalive) {
                kv.ttlKeepalive = cachedWatchdog.ttlKeepalive;
              }
              kv.globalTtlKeepaliveMaxCount = cachedGlobalKeepalive.globalMaxCount;
              kv.fallbackTtlKeepaliveMaxCount = cachedGlobalKeepalive.fallbackMaxCount;
              kv.globalTtlKeepaliveMinContextPct = cachedGlobalKeepalive.minContextPct;
              kv.globalTtlKeepaliveIntervalSec = cachedGlobalKeepalive.globalIntervalSec;
            }
            renderKvCacheCard(kv, { skipKeepaliveControls: kvStaleForKeepalive });
            renderKvCacheHealth();
          } catch (err) {
            if (isStale()) return;
            kvConsecutiveFailures += 1;
            kvLastError = String(err?.message || err || 'Cache diag failed');
            renderKvCacheHealth();
          }
        })();

        const wdP = (async () => {
          try {
            const wdRes = await apiFetch('/api/watchdog', makePostOpts(kaScopeBody));
            if (wdRes && wdRes.ok) {
              const wd = await wdRes.json();
              if (isStale() || statsFailed || watchdogRenderSeq !== reqWdRenderSeq) return;
              wdAppliedInRefresh = true;
              if (wd.enabled === false) {
                if (cachedKv) cachedKv.conversationActive = false;
                if (kvTtlState) kvTtlState.conversationActive = false;
              }
              if (
                kvAppliedInRefresh &&
                cachedKv?.ttlKeepalive?.coldMissTripped === true &&
                wd.ttlKeepalive &&
                wd.ttlKeepalive.coldMissTripped === false &&
                wd.ttlKeepalive.conversationId &&
                wd.ttlKeepalive.conversationId === cachedKv.ttlKeepalive.conversationId &&
                wd.ttlKeepalive.lastSentTs === cachedKv.ttlKeepalive.lastSentTs
              ) {
                wd.ttlKeepalive = { ...wd.ttlKeepalive, coldMissTripped: true };
              }
              wd._hostEpoch = reqHostEpoch;
              renderWatchdogCard(wd, { expectedEpoch: reqHostEpoch });
            }
          } catch {}
        })();

        const resumeP = popoutSlim
          ? Promise.resolve()
          : (async () => {
              try {
                const resumeRes = await apiFetch('/api/resume', makePostOpts(kaScopeBody));
                if (resumeRes && resumeRes.ok) {
                  const r = await resumeRes.json();
                  if (isStale() || statsFailed) return;
                  cachedResume = r;
                  renderRecentSourcesAndEvents(r);
                  renderPanelGuidance();
                }
              } catch {}
            })();

        await Promise.all([statsP, docP, kvP, wdP, resumeP]);
        if (!isStale() && !statsFailed) {
          consecutiveRefreshFailures = 0;
          cachedDisconnectedErr = null;
          renderTelemetryBanner();
        }

      } catch (err) {
        if (isStale()) return;
        console.error("Telemetry refresh failed:", err);
        consecutiveRefreshFailures += 1;
        cachedDisconnectedErr = String(err?.message || err || 'Telemetry refresh failed');
        renderTelemetryBanner();
      } finally {
        if (refreshIcon && reqSeq === refreshSeq) {
          setTimeout(() => refreshIcon.classList.remove('spinning'), 400);
        }
      }
    }

    function formatCompactK(n) {
      const v = Number(n) || 0;
      if (v >= 1000000) return `${(v / 1000000).toFixed(1)}M`;
      if (v >= 1000) return `${Math.round(v / 1000)}K`;
      return String(v);
    }

    function formatHumanSafetyDuration(sec, lang) {
      const s = Math.max(0, Math.round(Number(sec) || 0));
      if (lang === 'zh') {
        if (s < 60) return `${s} 秒`;
        if (s < 3600) {
          const m = Math.floor(s / 60);
          const r = s % 60;
          return r > 0 ? `${m} 分 ${r} 秒` : `${m} 分钟`;
        }
        const h = Math.floor(s / 3600);
        const m = Math.floor((s % 3600) / 60);
        return m > 0 ? `${h} 小时 ${m} 分` : `${h} 小时`;
      }
      if (s < 60) return `${s}s`;
      if (s < 3600) {
        const m = Math.floor(s / 60);
        const r = s % 60;
        return r > 0 ? `${m}m ${r}s` : `${m}m`;
      }
      const h = Math.floor(s / 3600);
      const m = Math.floor((s % 3600) / 60);
      return m > 0 ? `${h}h ${m}m` : `${h}h`;
    }

    function formatSafetyTokensByLang(n, lang) {
      const v = Number(n) || 0;
      if (lang === 'zh' && v >= 10000) {
        if (v >= 1000000) return `${Math.round(v / 10000)}万`;
        return `${(v / 10000).toFixed(1).replace(/\.0$/, '')}万`;
      }
      return formatCompactK(v);
    }

    function formatSafetyAvgCharsByLang(chars, lang) {
      const v = Number(chars) || 0;
      if (lang === 'zh') {
        if (v <= 0) return '约 0 字';
        if (v >= 10000) return `均长约 ${Math.round(v / 10000)} 万字`;
        if (v >= 1000) return `均长约 ${(v / 10000).toFixed(1)} 万字`;
        return `均长 ${v} 字`;
      }
      return `avg ${Math.round(v / 1000)}K chars`;
    }

    function formatSafetyReasonLabel(reason, lang) {
      const key = String(reason || '').trim();
      const mapZh = {
        unknown_command: '复杂终端命令',
        edit_file: '编辑文件',
        write_file: '新建/写文件',
        call_mcp_tool: '调用插件工具',
        absolute_path: '跨路径访问',
        run_command: '执行命令',
        unsupported_tool: '未列白名单工具',
        read_file: '读取文件'
      };
      const mapEn = {
        unknown_command: 'complex shell cmd',
        edit_file: 'edit_file',
        write_file: 'write_file',
        call_mcp_tool: 'MCP tool',
        absolute_path: 'outside path',
        run_command: 'run_command',
        unsupported_tool: 'non-allowlisted tool',
        read_file: 'read_file'
      };
      if (lang === 'zh' && mapZh[key]) return mapZh[key];
      if (lang !== 'zh' && mapEn[key]) return mapEn[key];
      return key;
    }

    function renderSafetyAuditCard(data) {
      const card = document.getElementById('safety-audit-card');
      if (!card || !data || typeof data !== 'object') return;
      const badgeEl = document.getElementById('safety-status-badge');
      const inlineEl = document.getElementById('safety-inline-summary');
      const detailsEl = document.getElementById('safety-details-body');
      const toggleBtn = document.getElementById('safety-toggle-btn');
      const adviceEl = document.getElementById('safety-advice-box');
      const diagEl = document.getElementById('safety-diagnosis-text');
      const preEl = document.getElementById('safety-kpi-prechecks');
      const preSubEl = document.getElementById('safety-kpi-prechecks-sub');
      const heavyEl = document.getElementById('safety-kpi-heavy');
      const heavySubEl = document.getElementById('safety-kpi-heavy-sub');
      const hiddenEl = document.getElementById('safety-kpi-hidden');
      const hiddenSubEl = document.getElementById('safety-kpi-hidden-sub');
      const kpi429El = document.getElementById('safety-kpi-429');
      const kpi429SubEl = document.getElementById('safety-kpi-429-sub');
      const reasonsEl = document.getElementById('safety-reasons-row');
      const restartEl = document.getElementById('safety-restart-note');
      const handoffBtn = document.getElementById('safety-handoff-btn');

      const status = String(data.status || 'not_detected');
      const severity = String(data.severity || 'none');
      const w = data.window || {};
      const sr = data.streamRequests || {};
      const src = data.sources || {};
      const winH = Number(data.windowHours || 5);
      const recent5m = Number(w.recentHeavyBurst5m || 0);
      const heavyCount = Number(w.heavyReviewCount || 0);
      const preCount = Number(w.precheckCount || 0);
      const preLimit = Number(w.precheckLimit || 4400);
      const prePct = Number(w.precheckUtilizationPct || 0);
      const c429 = Number(w.rateLimit429Count || 0) + Number(w.fallbackEscalationCount || 0);
      const isCalmRecently = status === 'heavy_burst_or_sticky' && recent5m === 0;
      const isAlerting =
        severity === 'warn' ||
        severity === 'critical' ||
        status === '429_avalanche' ||
        status === 'heavy_burst_or_sticky' ||
        status === 'approaching_quota';
      const isActiveCritical =
        status === '429_avalanche' ||
        (status === 'heavy_burst_or_sticky' && !isCalmRecently && severity === 'critical');

      card.classList.remove('is-warn', 'is-critical');
      if (isActiveCritical) {
        card.classList.add('is-critical');
      } else if (isAlerting) {
        card.classList.add('is-warn');
      }

      if (badgeEl) {
        badgeEl.classList.remove('is-ok', 'is-warn', 'is-danger', 'is-info');
        if (status === '429_avalanche') {
          badgeEl.textContent = t('safetyBadgeAvalanche');
          badgeEl.classList.add('is-danger');
        } else if (status === 'heavy_burst_or_sticky') {
          if (isCalmRecently) {
            badgeEl.textContent = t('safetyBadgeCalm');
            badgeEl.classList.add('is-warn');
          } else {
            badgeEl.textContent = t('safetyBadgeBurst');
            badgeEl.classList.add(isActiveCritical ? 'is-danger' : 'is-warn');
          }
        } else if (status === 'approaching_quota') {
          badgeEl.textContent = t('safetyBadgeWarn');
          badgeEl.classList.add('is-warn');
        } else if (status === 'ok') {
          badgeEl.textContent = t('safetyBadgeOk');
          badgeEl.classList.add('is-ok');
        } else if (status === 'disabled') {
          badgeEl.textContent = t('safetyBadgeDisabled');
        } else if (status === 'no_safety_events') {
          badgeEl.textContent = t('safetyBadgeNoEvents');
        } else {
          badgeEl.textContent = t('safetyBadgeNotDetected');
        }
      }

      const hiddenPctStr = sr.hiddenSharePct !== null && sr.hiddenSharePct !== undefined ? `${sr.hiddenSharePct}%` : '--%';
      const avgCharsLabel = formatSafetyAvgCharsByLang(w.heavyAvgChars || 0, currentLang);
      const hasFalseAlarmPct =
        Number(w.heavyTriggeredFalse || 0) > 0 &&
        w.heavyFalseAlarmRatePct !== null &&
        w.heavyFalseAlarmRatePct !== undefined;
      const falsePart = hasFalseAlarmPct ? t('safetyFalsePart', { pct: w.heavyFalseAlarmRatePct }) : '';

      let inlineText = '';
      let adviceText = '';
      let diagMsg = '';
      if (status === '429_avalanche') {
        inlineText = t('safetyInlineAvalanche', { h: winH, heavy: heavyCount });
        adviceText = t('safetyAdviceAvalanche');
        diagMsg = t('safetyDiagAvalanche', { h: winH, c429, heavy: heavyCount, avgChars: avgCharsLabel });
      } else if (status === 'heavy_burst_or_sticky' && isCalmRecently) {
        inlineText = t('safetyInlineCalm', { h: winH, heavy: heavyCount, hidden: hiddenPctStr });
        adviceText = t('safetyAdviceCalm');
        diagMsg = t('safetyDiagCalm', { h: winH, heavy: heavyCount, falsePart, avgChars: avgCharsLabel });
      } else if (status === 'heavy_burst_or_sticky') {
        inlineText = t('safetyInlineBurst', { h: winH, recent: recent5m, heavy: heavyCount });
        adviceText = t('safetyAdviceBurst');
        diagMsg = t('safetyDiagBurst', { h: winH, recent: recent5m, heavy: heavyCount, falsePart, avgChars: avgCharsLabel });
      } else if (status === 'approaching_quota') {
        inlineText = t('safetyInlineWarn', {
          h: winH,
          pre: preCount.toLocaleString(),
          lim: preLimit.toLocaleString(),
          pct: prePct
        });
        adviceText = t('safetyAdviceWarn');
        diagMsg = t('safetyDiagWarn', {
          h: winH,
          pre: preCount.toLocaleString(),
          lim: preLimit.toLocaleString(),
          pct: prePct
        });
      } else if (status === 'ok') {
        inlineText = t('safetyInlineOk', {
          pre: preCount.toLocaleString(),
          lim: preLimit.toLocaleString(),
          h: winH,
          hidden: hiddenPctStr
        });
        adviceText = t('safetyAdviceOk');
        diagMsg = t('safetyDiagOk', {
          h: winH,
          pre: preCount.toLocaleString(),
          lim: preLimit.toLocaleString(),
          heavy: heavyCount
        });
      } else if (status === 'no_safety_events') {
        inlineText = t('safetyInlineNoEvents', {
          files: Number(src.filesScanned || 0),
          h: winH
        });
        adviceText = t('safetyAdviceQuiet');
        diagMsg = inlineText;
      } else if (status === 'disabled') {
        inlineText = t('safetyInlineDisabled');
        adviceText = '';
        diagMsg = inlineText;
      } else {
        inlineText = t('safetyInlineNotDetected');
        adviceText = t('safetyAdviceQuiet');
        diagMsg = inlineText;
      }

      const shouldExpand = safetyUserExpanded !== null ? safetyUserExpanded : isAlerting;
      if (inlineEl) {
        inlineEl.textContent = inlineText;
        if (inlineEl.classList) {
          if (shouldExpand) inlineEl.classList.add('hidden');
          else inlineEl.classList.remove('hidden');
        }
      }
      if (detailsEl && detailsEl.classList) {
        if (shouldExpand) detailsEl.classList.remove('hidden');
        else detailsEl.classList.add('hidden');
      }
      if (toggleBtn) {
        toggleBtn.textContent = shouldExpand ? t('safetyHideBtn') : t('safetyDetailsBtn');
      }

      if (adviceEl) {
        adviceEl.textContent = adviceText;
        if (adviceEl.classList) {
          if (adviceText) adviceEl.classList.remove('hidden');
          else adviceEl.classList.add('hidden');
        }
      }
      if (diagEl) diagEl.textContent = diagMsg;

      if (preEl) {
        preEl.textContent = `${preCount.toLocaleString()} / ${preLimit.toLocaleString()}`;
      }
      if (preSubEl) {
        preSubEl.textContent = t(prePct >= 80 ? 'safetyPreSubWarn' : 'safetyPreSubOk', { pct: prePct });
      }
      if (heavyEl) {
        heavyEl.textContent = t('safetyHeavyCountFmt', { count: heavyCount });
      }
      if (heavySubEl) {
        if (hasFalseAlarmPct) {
          heavySubEl.textContent = t('safetyFalseAlarmFmt', {
            pct: w.heavyFalseAlarmRatePct,
            avgChars: avgCharsLabel
          });
        } else {
          heavySubEl.textContent = t('safetyAvgCharsFmt', { avgChars: avgCharsLabel });
        }
      }
      if (hiddenEl) {
        hiddenEl.textContent = hiddenPctStr;
      }
      if (hiddenSubEl) {
        hiddenSubEl.textContent = t('safetyReqsFmt', {
          hidden: Number(sr.hiddenTotal || 0).toLocaleString(),
          total: Number(sr.total || 0).toLocaleString()
        });
      }
      if (kpi429El) {
        const durLabel = formatHumanSafetyDuration(w.totalLatencySec || 0, currentLang);
        kpi429El.textContent = c429 > 0 ? t('safetyWaitWith429Fmt', { dur: durLabel, c429 }) : durLabel;
      }
      if (kpi429SubEl) {
        kpi429SubEl.textContent = t('safetyEstTokFmt', {
          low: formatSafetyTokensByLang(w.estimatedHiddenInputTokensLow || 0, currentLang),
          high: formatSafetyTokensByLang(w.estimatedHiddenInputTokensHigh || 0, currentLang)
        });
      }

      if (reasonsEl) {
        const reasons = Array.isArray(data.triggerReasons) ? data.triggerReasons.slice(0, 6) : [];
        if (reasons.length > 0) {
          reasonsEl.innerHTML = reasons
            .map((r) => {
              const label = formatSafetyReasonLabel(r.reason, currentLang);
              return `<span class="safety-reason-chip" title="${escapeHtml(r.reason)}">${escapeHtml(label)} · ${Number(r.count)} (${Number(r.pct)}%)</span>`;
            })
            .join('');
          reasonsEl.classList.remove('hidden');
        } else {
          reasonsEl.innerHTML = '';
          reasonsEl.classList.add('hidden');
        }
      }

      if (restartEl) {
        const truncs = Number(src.restartTruncationsDetected || 0);
        if (truncs > 0) {
          restartEl.textContent = t('safetyRestartNote', {
            count: truncs,
            h: winH
          });
          restartEl.classList.remove('hidden');
        } else {
          restartEl.textContent = '';
          restartEl.classList.add('hidden');
        }
      }

      if (handoffBtn && handoffBtn.classList) {
        if (isAlerting) handoffBtn.classList.remove('hidden');
        else handoffBtn.classList.add('hidden');
      }

      renderSafetyDesktopNotifyChip(data.desktopNotify);
      renderSafetyContextSynergyTip();
    }

    function renderSafetyDesktopNotifyChip(info) {
      const btn = document.getElementById('safety-notify-btn');
      if (!btn) return;
      const enabled = Boolean(info && info.enabled === true);
      btn.dataset.enabled = enabled ? '1' : '0';
      btn.textContent = enabled ? t('safetyNotifyOn') : t('safetyNotifyOff');
      btn.classList.remove('is-on');
      if (enabled) btn.classList.add('is-on');
      const isEnvLocked = info && info.source === 'env';
      btn.disabled = Boolean(isEnvLocked);
    }

    let safetyAuditRequestSeq = 0;

    async function toggleSafetyDesktopNotify() {
      const myReqSeq = ++safetyAuditRequestSeq;
      const reqHostEpoch = hostSwitchEpoch;
      const btn = document.getElementById('safety-notify-btn');
      const curEnabled = btn ? btn.dataset.enabled === '1' : Boolean(cachedSafetyAudit?.desktopNotify?.enabled);
      try {
        const res = await apiFetch('/api/safety-audit', {
          method: 'POST',
          body: JSON.stringify({ setDesktopNotify: !curEnabled })
        });
        if (!res.ok) return;
        const sa = await res.json();
        if (myReqSeq !== safetyAuditRequestSeq || hostSwitchEpoch !== reqHostEpoch) return;
        cachedSafetyAudit = sa;
        renderSafetyAuditCard(sa);
      } catch {}
    }

    function renderSafetyContextSynergyTip() {
      const tipEl = document.getElementById('kv-safety-synergy-tip');
      if (!tipEl || !tipEl.classList) return;
      const curTokens = Number(cachedKv?.currentContextTokens || 0);
      const winTokens = Number(cachedKv?.modelProfile?.windowTokens || 200000);
      const pct = winTokens > 0 ? (curTokens / winTokens) * 100 : 0;
      const isLongChat = Boolean(cachedKv && cachedKv.transcriptFound && (curTokens >= 120000 || pct >= 60));

      const sa = cachedSafetyAudit;
      const heavyCnt = Number(sa?.window?.heavyReviewCount || 0);
      const hiddenPct = Number(sa?.streamRequests?.hiddenSharePct || 0);
      const isSafetyHeavy = Boolean(
        sa &&
          (sa.status === '429_avalanche' ||
            sa.status === 'heavy_burst_or_sticky' ||
            heavyCnt >= 3 ||
            hiddenPct >= 40)
      );

      if (isLongChat && isSafetyHeavy) {
        tipEl.textContent = t('safetySynergyTip', { curK: Math.round(curTokens / 1000) });
        tipEl.classList.remove('hidden');
      } else {
        tipEl.textContent = '';
        tipEl.classList.add('hidden');
      }
    }

    function toggleSafetyAuditDetails() {
      const detailsEl = document.getElementById('safety-details-body');
      const isHidden = detailsEl && detailsEl.classList && typeof detailsEl.classList.contains === 'function'
        ? detailsEl.classList.contains('hidden')
        : true;
      safetyUserExpanded = isHidden;
      if (cachedSafetyAudit) {
        renderSafetyAuditCard(cachedSafetyAudit);
      } else if (detailsEl && detailsEl.classList) {
        if (isHidden) detailsEl.classList.remove('hidden');
        else detailsEl.classList.add('hidden');
      }
    }

    function scheduleInitialSafetyAudit() {
      if (safetyAuditInitDone || isPopoutCompanionMode()) return;
      safetyAuditInitDone = true;
      safetyAuditTimer = setTimeout(() => {
        safetyAuditTimer = null;
        if (typeof document === 'undefined' || document.hidden !== true) {
          return refreshSafetyAudit(false);
        }
      }, 400);
    }

    async function refreshSafetyAudit(force = true) {
      const myReqSeq = ++safetyAuditRequestSeq;
      const reqHostEpoch = hostSwitchEpoch;
      lastSafetyAuditFetchMs = Date.now();
      try {
        const res = await apiFetch('/api/safety-audit', {
          method: 'POST',
          body: JSON.stringify({ forceRefresh: Boolean(force) })
        });
        if (!res.ok) return;
        const sa = await res.json();
        if (myReqSeq !== safetyAuditRequestSeq || hostSwitchEpoch !== reqHostEpoch) return;
        cachedSafetyAudit = sa;
        renderSafetyAuditCard(sa);
      } catch {}
    }

    async function openSafetyHandoffBrief() {
      safetyHandoffGuided = true;
      safetyHandoffAutoCopied = false;
      toggleHandoffDrawer(true);
      await loadHandoffBrief({ forceRefresh: true });
      const md = cachedHandoffSnapshot?.markdown || '';
      if (md) {
        try {
          safetyHandoffAutoCopied = Boolean(await copyTextToClipboard(md));
        } catch {
          safetyHandoffAutoCopied = false;
        }
      }
      renderHandoffWarmthHint();
    }

    async function copySafetyAuditReport() {
      const fb = document.getElementById('safety-action-feedback');
      try {
        const res = await apiFetch('/api/safety-audit', {
          method: 'POST',
          body: JSON.stringify({ includeMarkdown: true })
        });
        if (!res.ok) throw new Error('HTTP ' + res.status);
        const sa = await res.json();
        const md = typeof sa.markdown === 'string' && sa.markdown ? sa.markdown : JSON.stringify(sa, null, 2);
        const ok = await copyTextToClipboard(md);
        if (fb) {
          fb.textContent = ok ? t('safetyCopied') : t('safetyCopyFailed');
          fb.classList.remove('hidden');
          setTimeout(() => fb.classList.add('hidden'), 2600);
        }
      } catch {
        if (fb) {
          fb.textContent = t('safetyCopyFailed');
          fb.classList.remove('hidden');
          setTimeout(() => fb.classList.add('hidden'), 2600);
        }
      }
    }

    function updateFeaturePill(elId, label, enabled) {
      const btn = document.getElementById(elId);
      if (!btn) return;
      btn.dataset.enabled = enabled ? '1' : '0';
      const sep = currentLang === 'zh' ? '：' : ': ';
      btn.className = enabled ? 'toggle-chip is-on' : 'toggle-chip';
      btn.innerText = `${label}${sep}${enabled ? t('stateOn') : t('stateOff')}`;
    }

    let cliFilterToggleSeq = 0;
    let readDedupToggleSeq = 0;

    async function toggleCliFilter() {
      const mySeq = ++cliFilterToggleSeq;
      const reqHostEpoch = hostSwitchEpoch;
      ++refreshSeq;
      const mutScope = currentScope;
      const btn = document.getElementById('toggle-cli-filter-btn');
      const prev = btn?.dataset.enabled === '1';
      const next = !prev;
      updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), next);
      const convId = getActiveConversationId();
      try {
        const res = await apiFetch('/api/cli-filter', {
          method: 'POST',
          body: JSON.stringify({ enabled: next, scope: mutScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json().catch(() => null);
        if (mySeq !== cliFilterToggleSeq || hostSwitchEpoch !== reqHostEpoch) return;
        const cliEnabled = typeof data?.enabled === 'boolean' ? data.enabled : data?.cliFilterEnabled;
        if (currentScope === mutScope && typeof cliEnabled === 'boolean') {
          updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), cliEnabled);
          if (cachedStats) {
            cachedStats.cliFilter = cliEnabled;
            cachedStats.cliFilterEnabled = cliEnabled;
          }
        }
        refreshData(false);
      } catch (e) {
        console.error(e);
        if (mySeq === cliFilterToggleSeq && hostSwitchEpoch === reqHostEpoch && currentScope === mutScope) {
          updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), prev);
        }
      }
    }

    async function toggleReadDedup() {
      const mySeq = ++readDedupToggleSeq;
      const reqHostEpoch = hostSwitchEpoch;
      ++refreshSeq;
      const mutScope = currentScope;
      const btn = document.getElementById('toggle-read-dedup-btn');
      const prev = btn?.dataset.enabled === '1';
      const next = !prev;
      updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), next);
      const convId = getActiveConversationId();
      try {
        const res = await apiFetch('/api/read-dedup', {
          method: 'POST',
          body: JSON.stringify({ enabled: next, scope: mutScope, conversationId: convId })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json().catch(() => null);
        if (mySeq !== readDedupToggleSeq || hostSwitchEpoch !== reqHostEpoch) return;
        const dedupEnabled = typeof data?.enabled === 'boolean' ? data.enabled : data?.readDedupEnabled;
        if (currentScope === mutScope && typeof dedupEnabled === 'boolean') {
          updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), dedupEnabled);
          if (cachedStats) {
            cachedStats.readDedup = dedupEnabled;
            cachedStats.readDedupEnabled = dedupEnabled;
          }
        }
        refreshData(false);
      } catch (e) {
        console.error(e);
        if (mySeq === readDedupToggleSeq && hostSwitchEpoch === reqHostEpoch && currentScope === mutScope) {
          updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), prev);
        }
      }
    }

    function fmtSec(sec) {
      if (sec === null || sec === undefined) return '--';
      const s = Math.max(0, Math.round(sec));
      if (s >= 3600) {
        const h = Math.floor(s / 3600);
        const m = Math.floor((s % 3600) / 60);
        return m > 0 ? `${h}h ${m}m` : `${h}h`;
      }
      const m = Math.floor(s / 60);
      const r = s % 60;
      return m > 0 ? `${m}m ${r}s` : `${r}s`;
    }

    function fmtUsd(val) {
      const n = Number(val);
      if (!Number.isFinite(n) || n === 0) return '$0.00';
      const abs = Math.abs(n);
      const sign = n < 0 ? '-' : '';
      if (abs < 0.01) return `${sign}$${abs.toFixed(4)}`;
      return `${sign}$${abs.toFixed(2)}`;
    }

    function resolveGhostRecommendationText(ghost) {
      if (!ghost) return '';
      if (ghost.recommendationCode === 'raise_to_host_45k') return t('ghostRecRaise45k');
      if (ghost.recommendationCode === 'use_outlines_or_exempt') return t('ghostRecAtHostCap');
      if (typeof ghost.recommendation === 'string' && ghost.recommendation) {
        if (ghost.recommendation.includes('switching to 45 KB')) return t('ghostRecRaise45k');
        if (ghost.recommendation.includes('45 KB host cap') || ghost.recommendation.includes('switching to 64 KB')) {
          return t('ghostRecAtHostCap');
        }
        return ghost.recommendation;
      }
      return '';
    }

    function renderGhostEfficiency(ghost) {
      cachedGhost = ghost || null;
      const rowEl = document.getElementById('kv-ghost-row');
      const effEl = document.getElementById('kv-ghost-efficiency');
      const recEl = document.getElementById('kv-ghost-recalls');
      const tipEl = document.getElementById('kv-ghost-recommendation');
      if (!rowEl) return;
      if (!ghost || !ghost.totalBlocked) {
        rowEl.classList.add('hidden');
        return;
      }
      rowEl.classList.remove('hidden');
      const effPct = Math.round(Number(ghost.evictionEfficiency ?? 1) * 100);
      const isHostCapNote = ghost.recommendationCode === 'use_outlines_or_exempt';
      if (effEl) {
        effEl.innerText = t('guardEfficiency', { pct: effPct });
        effEl.className = effPct < 65 && !isHostCapNote ? 'val-warn' : 'val-ok';
      }
      if (recEl) {
        recEl.innerText = t('guardRecalls', { rec: ghost.ghostRecalls || 0, tot: ghost.totalBlocked });
      }
      if (tipEl) {
        const recText = resolveGhostRecommendationText(ghost);
        if (recText) {
          tipEl.innerText = recText;
          tipEl.className = isHostCapNote ? 'muted-note' : 'muted-note val-warn';
          if (tipEl.classList) {
            tipEl.classList.remove('hidden');
            if (isHostCapNote && typeof tipEl.classList.remove === 'function') tipEl.classList.remove('val-warn');
            else if (!isHostCapNote && typeof tipEl.classList.add === 'function') tipEl.classList.add('val-warn');
          }
        } else {
          tipEl.innerText = '';
          tipEl.className = 'hidden muted-note val-warn';
          if (tipEl.classList && typeof tipEl.classList.add === 'function') tipEl.classList.add('hidden');
        }
      }
    }

    function updateHandoffButtonStyle(compactAdvice) {
      cachedCompactAdvice = String(compactAdvice || 'none');
      const btn = document.getElementById('kv-handoff-btn');
      const cue = document.getElementById('kv-handoff-cue');
      if (!btn) return;
      const advice = cachedCompactAdvice;
      if (advice === 'handoff_fresh_window') {
        btn.className = 'btn btn-secondary btn-sm is-danger';
        btn.title = t('handoffTipFreshWindow');
        if (cue) {
          cue.textContent = t('handoffCueFreshWindow');
          cue.className = 'cue-tag';
        }
      } else if (advice === 'critical_compact') {
        btn.className = 'btn btn-secondary btn-sm is-warn';
        btn.title = t('handoffTipCritical');
        if (cue) {
          cue.textContent = t('handoffCueCompact');
          cue.className = 'cue-tag';
        }
      } else if (advice === 'high_reasoning_purify') {
        btn.className = 'btn btn-secondary btn-sm is-warn';
        btn.title = t('handoffTipPurify');
        if (cue) {
          cue.textContent = t('handoffCuePurify');
          cue.className = 'cue-tag';
        }
      } else if (advice === 'opportunistic_cold_compact') {
        btn.className = 'btn btn-secondary btn-sm is-warn';
        btn.title = t('handoffTipCold');
        if (cue) {
          cue.textContent = t('handoffCueCold');
          cue.className = 'cue-tag';
        }
      } else {
        btn.className = 'btn btn-secondary btn-sm';
        btn.title = t('handoffTipDefault');
        if (cue) {
          cue.textContent = '';
          cue.className = 'hidden';
        }
      }
      updatePopoutHandoffControls();
    }

    function stopKvTtlTimer() {
      if (kvTtlTimer !== null) {
        clearInterval(kvTtlTimer);
        kvTtlTimer = null;
      }
    }

    function computeLocalTtlSnapshot(state, nowMs = Date.now()) {
      if (!state || !Number.isFinite(state.lastPlannerMs) || !(state.cacheTtlSec > 0)) {
        return null;
      }
      const safeNow = Number.isFinite(nowMs) ? nowMs : Date.now();
      const offset = Number.isFinite(state.clockOffsetMs) ? state.clockOffsetMs : 0;
      const estServerNow = safeNow + offset;
      const elapsedExact = Math.max(0, (estServerNow - state.lastPlannerMs) / 1000);
      const idleSeconds = Math.max(0, Math.round(elapsedExact));
      const remainingExact = Math.max(0, state.cacheTtlSec - elapsedExact);
      const remainingSec = Math.max(0, state.cacheTtlSec - idleSeconds);
      const pct = Math.max(0, Math.min(100, (remainingExact / state.cacheTtlSec) * 100));
      let ttlStatus = 'warm';
      if (idleSeconds >= state.cacheTtlSec || remainingSec <= 0) ttlStatus = 'expired';
      else if (remainingSec <= 60) ttlStatus = 'expiring';
      let cacheTemperature = 'cold';
      if (idleSeconds < Math.min(60, state.cacheTtlSec)) cacheTemperature = 'hot';
      else if (idleSeconds < state.cacheTtlSec) cacheTemperature = 'warm';
      return {
        idleSeconds,
        remainingSec,
        cacheTtlSec: state.cacheTtlSec,
        pct: Number(pct.toFixed(2)),
        ttlStatus,
        cacheTemperature
      };
    }

    function isCurrentConversationTurnActive(kvOverride = null) {
      if (cachedWatchdog && cachedWatchdog.enabled === false) {
        return false;
      }
      if (kvOverride && kvOverride.conversationActive === true) {
        return true;
      }
      const wdActive = cachedWatchdog?.enabled !== false;
      const curWd = wdActive ? (cachedWatchdog?.current || null) : null;
      const activeId = getActiveConversationId();
      const targetId = activeId || kvOverride?.resolvedConversationId || cachedKv?.resolvedConversationId || '';
      const sessions = wdActive && Array.isArray(cachedWatchdog?.sessions) ? cachedWatchdog.sessions : [];
      if (targetId) {
        const activeChild = sessions.some(
          (s) =>
            s &&
            s.isSubagent &&
            (s.parentConversationId === targetId || s.rootSessionId === targetId) &&
            (s.phase !== 'IDLE' || s.subphase === 'stopped_bg_pending')
        );
        if (activeChild) return true;
      }
      const hasActiveChildInWd = Boolean(
        targetId &&
          sessions.some(
            (s) =>
              s &&
              s.conversationId !== targetId &&
              ((s.phase && s.phase !== 'IDLE') || s.subphase === 'stopped_bg_pending') &&
              (s.parentConversationId === targetId || s.rootSessionId === targetId)
          )
      );
      if (hasActiveChildInWd) return true;
      if (curWd && (!targetId || curWd.conversationId === targetId)) {
        if (curWd.phase && curWd.phase !== 'IDLE') return true;
        if (curWd.subphase === 'stopped_bg_pending') return true;
        if (curWd.phase === 'IDLE') return Boolean(cachedKv?.conversationActive === true);
      }
      if (targetId) {
        const matchedSess = sessions.find((s) => s && s.conversationId === targetId);
        if (matchedSess) {
          if (matchedSess.phase && matchedSess.phase !== 'IDLE') return true;
          if (matchedSess.subphase === 'stopped_bg_pending') return true;
          if (matchedSess.phase === 'IDLE') return Boolean(cachedKv?.conversationActive === true);
        }
      }
      return Boolean(wdActive && (cachedKv?.conversationActive === true || kvTtlState?.conversationActive === true));
    }

    function renderLocalTtlCountdown() {
      const rowEl = document.getElementById('kv-ttl-bar-row');
      const labelEl = document.getElementById('kv-ttl-bar-label');
      const textEl = document.getElementById('kv-ttl-bar-text');
      const trackEl = document.getElementById('kv-ttl-bar-track');
      const fillEl = document.getElementById('kv-ttl-bar-fill');
      const ttlEl = document.getElementById('kv-ttl-badge');
      const tempEl = document.getElementById('kv-temp-badge');

      const snap = computeLocalTtlSnapshot(kvTtlState);
      if (!snap || !kvTtlState) {
        if (rowEl) rowEl.classList.add('hidden');
        if (fillEl) fillEl.style.width = '0%';
        renderManualWarmControls(null, false);
        stopKvTtlTimer();
        return;
      }

      if (rowEl) rowEl.classList.remove('hidden');
      const popoutCompact = isPopoutCompanionMode();
      const hasCustomTtlSrc = Boolean(kvTtlState.ttlSource && kvTtlState.ttlSource !== 'profile');
      const ttlSrcLabel = hasCustomTtlSrc ? fmtSourceLabel(kvTtlState.ttlSource) : '';
      const ttlSrcTag = ttlSrcLabel ? (currentLang === 'zh' ? `（${ttlSrcLabel}）` : ` (${ttlSrcLabel})`) : '';
      if (labelEl) {
        const fullTtlLabel = `${t('ttlBarLabel')}${ttlSrcTag}`;
        labelEl.textContent = popoutCompact ? t('popoutTtlBarLabel') : fullTtlLabel;
        labelEl.title = fullTtlLabel;
      }

      const turnActive = isCurrentConversationTurnActive();
      if (turnActive) {
        if (fillEl) {
          fillEl.style.width = '100%';
          fillEl.className = 'ttl-fill is-active';
        }
        if (trackEl) trackEl.className = 'ttl-track is-active';
        if (textEl) {
          const fullActiveText = t('ttlActiveBar');
          textEl.className = 'ttl-text-info';
          textEl.textContent = popoutCompact ? t('popoutTtlActiveBar') : fullActiveText;
          textEl.title = popoutCompact ? fullActiveText : '';
        }
        if (ttlEl) {
          ttlEl.className = 'meta-tag is-info';
          ttlEl.textContent = t('ttlActiveBadge');
        }
        if (tempEl && snap.cacheTemperature === 'cold') {
          tempEl.className = 'meta-tag is-info';
          tempEl.textContent = t('tempWarm');
        }
        if (cachedCompactAdvice === 'opportunistic_cold_compact' || cachedCompactAdvice === 'high_reasoning_purify') {
          updateHandoffButtonStyle('none');
        }
        renderManualWarmControls(snap, true);
        return;
      }

      if (snap.ttlStatus === 'expired') {
        if (fillEl) {
          fillEl.style.width = '0%';
          fillEl.className = 'ttl-fill is-expired';
        }
        if (trackEl) trackEl.className = 'ttl-track is-expired';
        if (textEl) {
          const fullExpiredText = t('ttlExpiredBar', { total: fmtSec(snap.cacheTtlSec), idle: fmtSec(snap.idleSeconds) });
          textEl.className = 'ttl-text-danger';
          textEl.textContent = popoutCompact
            ? t('popoutTtlExpiredBar', { idle: fmtSec(snap.idleSeconds) })
            : fullExpiredText;
          textEl.title = popoutCompact ? fullExpiredText : '';
        }
        if (ttlEl) {
          ttlEl.className = 'meta-tag is-danger';
          ttlEl.textContent = t('ttlExpiredBadge', { idle: fmtSec(snap.idleSeconds) });
        }
      } else if (snap.ttlStatus === 'expiring') {
        if (fillEl) {
          fillEl.style.width = `${snap.pct}%`;
          fillEl.className = 'ttl-fill is-expiring bg-amber-400';
        }
        if (trackEl) trackEl.className = 'ttl-track is-expiring';
        if (textEl) {
          const fullExpiringText = t('ttlExpiringBar', { rem: fmtSec(snap.remainingSec), total: fmtSec(snap.cacheTtlSec) });
          textEl.className = 'ttl-text-warn';
          textEl.textContent = popoutCompact
            ? t('popoutTtlExpiringBar', { rem: fmtSec(snap.remainingSec) })
            : fullExpiringText;
          textEl.title = popoutCompact ? fullExpiringText : '';
        }
        if (ttlEl) {
          ttlEl.className = 'meta-tag is-warn';
          ttlEl.textContent = t('ttlLeftBadge', { rem: fmtSec(snap.remainingSec) });
        }
      } else {
        if (fillEl) {
          fillEl.style.width = `${snap.pct}%`;
          fillEl.className = 'ttl-fill';
        }
        if (trackEl) trackEl.className = 'ttl-track';
        if (textEl) {
          const fullWarmText = t('ttlWarmBar', { rem: fmtSec(snap.remainingSec), total: fmtSec(snap.cacheTtlSec) });
          textEl.className = 'ttl-text-ok';
          textEl.textContent = popoutCompact
            ? t('popoutTtlWarmBar', { rem: fmtSec(snap.remainingSec), total: fmtSec(snap.cacheTtlSec) })
            : fullWarmText;
          textEl.title = popoutCompact ? fullWarmText : '';
        }
        if (ttlEl) {
          ttlEl.className = 'meta-tag is-info';
          ttlEl.textContent = t('ttlLeftBadge', { rem: fmtSec(snap.remainingSec) });
        }
      }

      if (tempEl) {
        if (snap.cacheTemperature === 'hot') {
          tempEl.className = 'meta-tag is-ok';
          tempEl.textContent = t('tempHot');
        } else if (snap.cacheTemperature === 'warm') {
          tempEl.className = 'meta-tag is-info';
          tempEl.textContent = t('tempWarm');
        } else {
          tempEl.className = 'meta-tag';
          tempEl.textContent = t('tempCold');
        }
      }

      if (snap.ttlStatus === 'expired') {
        if (
          kvTtlState.compactAdvice === 'handoff_fresh_window' ||
          kvTtlState.compactAdvice === 'high_reasoning_purify'
        ) {
          if (cachedCompactAdvice !== kvTtlState.compactAdvice) {
            updateHandoffButtonStyle(kvTtlState.compactAdvice);
          }
        } else if (
          kvTtlState.compactAdvice !== 'critical_compact' &&
          kvTtlState.currentContextTokens >= kvTtlState.coldCompactTokens
        ) {
          updateHandoffButtonStyle('opportunistic_cold_compact');
        }
      }
      renderManualWarmControls(snap, false);
      renderFramelessCapsule();
    }

    function syncKvTtlState(kv) {
      const alignedKa =
        kv?.ttlKeepalive && shouldAcceptKeepalivePayload(kv.ttlKeepalive) ? kv.ttlKeepalive : null;
      const useAlignedLeaseTiming = Boolean(
        alignedKa &&
          alignedKa.hasLease === true &&
          alignedKa.leasePhase === 'IDLE' &&
          alignedKa.leaseSubphase === 'stopped' &&
          Number.isFinite(Number(alignedKa.cacheOriginTs)) &&
          Number(alignedKa.cacheOriginTs) > 0 &&
          Number.isFinite(Number(alignedKa.effectiveTtlSec)) &&
          Number(alignedKa.effectiveTtlSec) > 0
      );
      const lastMs = useAlignedLeaseTiming
        ? Math.floor(Number(alignedKa.cacheOriginTs))
        : (kv && kv.lastPlannerAt ? Date.parse(kv.lastPlannerAt) : NaN);
      const ttlSec = useAlignedLeaseTiming
        ? Math.floor(Number(alignedKa.effectiveTtlSec))
        : Number(kv?.cacheTtlSec);
      const ctxTokens = Number(kv?.currentContextTokens || 0);
      if (!kv || !kv.transcriptFound || !kv.turnsWithUsage || !Number.isFinite(lastMs) || !(ttlSec > 0) || ctxTokens < 4000) {
        kvTtlState = null;
        stopKvTtlTimer();
        const rowEl = document.getElementById('kv-ttl-bar-row');
        const fillEl = document.getElementById('kv-ttl-bar-fill');
        if (rowEl) rowEl.classList.add('hidden');
        if (fillEl) fillEl.style.width = '0%';
        renderManualWarmControls(null, false);
        renderFramelessCapsule();
        return;
      }
      const serverNow = Number(kv.serverNowMs);
      let clockOffsetMs;
      if (Number.isFinite(kv._clockOffsetMs)) {
        clockOffsetMs = kv._clockOffsetMs;
      } else {
        clockOffsetMs = Number.isFinite(serverNow) && serverNow > 0 ? serverNow - Date.now() : 0;
        kv._clockOffsetMs = clockOffsetMs;
      }
      kvTtlState = {
        lastPlannerMs: lastMs,
        cacheTtlSec: ttlSec,
        clockOffsetMs,
        currentContextTokens: ctxTokens,
        coldCompactTokens: Number(kv.coldCompactTokens) > 0 ? Number(kv.coldCompactTokens) : 60000,
        compactAdvice: kv.compactAdvice || 'none',
        conversationActive: kv.conversationActive === true,
        ttlSource: kv.ttlSource || 'profile',
        maxWarmHitGapSec: kv.maxWarmHitGapSec ?? null
      };
      renderLocalTtlCountdown();
      if (kvTtlTimer === null) {
        kvTtlTimer = setInterval(renderLocalTtlCountdown, 1000);
      }
    }

    async function copyTextToClipboard(text) {
      if (!text) return false;
      if (isFramelessIslandMode() && postFramelessIslandMessage({ type: 'copyText', text: String(text) })) {
        return true;
      }
      let copied = false;
      if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        try {
          await navigator.clipboard.writeText(text);
          copied = true;
        } catch {}
      }
      if (!copied) {
        const ta = document.createElement('textarea');
        ta.value = text;
        if (typeof ta.setAttribute === 'function') {
          ta.setAttribute('readonly', '');
        }
        ta.style.position = 'fixed';
        ta.style.top = '-9999px';
        ta.style.left = '-9999px';
        document.body.appendChild(ta);
        if (typeof ta.focus === 'function') ta.focus();
        if (typeof ta.select === 'function') ta.select();
        try {
          copied = Boolean(document.execCommand('copy'));
        } catch {
          copied = false;
        } finally {
          document.body.removeChild(ta);
        }
      }
      return copied;
    }

    function hasHandoffConfirmMeta(data) {
      return Boolean(
        data &&
          typeof data === 'object' &&
          (data.confirmedConversation !== undefined ||
            data.anchors !== undefined ||
            data.mode === 'agent')
      );
    }

    const CLIENT_CONV_ID_SECRET_RULES = HANDOFF_PROMPT_SHARED.CLIENT_CONV_ID_SECRET_RULES;

    function redactConvIdForDisplayAnchor(id) {
      return HANDOFF_PROMPT_SHARED.redactConvIdForDisplayAnchor(id);
    }

    function flattenDisplayAnchorClient(val, maxBytes = 96) {
      return HANDOFF_PROMPT_SHARED.flattenDisplayAnchor(val, maxBytes);
    }

    function isConversationDisplayAnchorValid(anchorConvId, targetConv, redactionEnabled = true) {
      if (typeof anchorConvId !== 'string' || !anchorConvId) return false;
      if (!isSpecificConversationId(targetConv)) return false;
      const expectedRedacted = flattenDisplayAnchorClient(redactConvIdForDisplayAnchor(targetConv), 96);
      const expectedRaw = flattenDisplayAnchorClient(targetConv, 96);
      if (redactionEnabled === false) {
        return anchorConvId === expectedRaw;
      }
      return anchorConvId === expectedRedacted;
    }

    function isHandoffPayloadAttributionValid(
      rawData,
      {
        expectedScope = currentScope,
        expectedConfirmed = isCurrentConversationConfirmed(),
        expectedConfirmedConv = getConfirmedConversationId(),
        requireScope = false,
        requireDisplayAnchor = false
      } = {}
    ) {
      if (!rawData || typeof rawData !== 'object' || rawData.ok === false) {
        return false;
      }
      const targetScope = typeof expectedScope === 'string' && expectedScope ? expectedScope : currentScope;
      if (rawData.scope === undefined) {
        if (requireScope) {
          return false;
        }
      } else if (typeof rawData.scope !== 'string' || !rawData.scope || rawData.scope !== targetScope) {
        return false;
      }
      const expectConfirmed = Boolean(expectedConfirmed);
      const targetConv = expectConfirmed && typeof expectedConfirmedConv === 'string' ? expectedConfirmedConv : '';
      if (expectConfirmed && (targetScope !== 'conversation' || !isSpecificConversationId(targetConv))) {
        return false;
      }
      const anchorsObj = rawData.anchors && typeof rawData.anchors === 'object' ? rawData.anchors : null;
      const bothConfirmed =
        rawData.confirmedConversation === true &&
        Boolean(anchorsObj && anchorsObj.confirmed === true);
      if (expectConfirmed) {
        if (!bothConfirmed) {
          return false;
        }
        // 1. Full attribution ID check: exact match on payload's own conversationId required;
        //    display anchors and outer context can never substitute for a missing full ID.
        if (typeof rawData.conversationId !== 'string' || rawData.conversationId !== targetConv) {
          return false;
        }
        // 2. Display anchor check: validate against generator's active redaction setting + 96-byte truncation rules.
        const redactionEnabled = rawData.secretRedactionEnabled !== false;
        if (anchorsObj && anchorsObj.conversationId !== undefined) {
          if (!isConversationDisplayAnchorValid(anchorsObj.conversationId, targetConv, redactionEnabled)) {
            return false;
          }
        } else if (requireDisplayAnchor) {
          return false;
        }
        return true;
      }
      // Unconfirmed / aggregate / overview expectation: reject any confirmation claim or conversation anchor,
      // while preserving legacy anchorless (pre-agent) brief compatibility.
      if (
        Boolean(rawData.confirmedConversation) ||
        Boolean(anchorsObj?.confirmed) ||
        Boolean(anchorsObj?.conversationId)
      ) {
        return false;
      }
      return true;
    }

    function getMatchingRescueBrief() {
      if (currentScope !== 'conversation') return null;
      if (!cachedWatchdog || cachedWatchdog.enabled === false || cachedWatchdog._hostEpoch !== hostSwitchEpoch) {
        return null;
      }
      if (
        cachedWatchdog.scope !== undefined &&
        (typeof cachedWatchdog.scope !== 'string' || cachedWatchdog.scope !== 'conversation')
      ) {
        return null;
      }
      const cur = cachedWatchdog.current || null;
      const brief = cur?.rescueBrief || null;
      if (!brief || typeof brief !== 'object' || typeof brief.markdown !== 'string' || !brief.markdown) return null;
      const confirmedId = getConfirmedConversationId();
      if (confirmedId) {
        if (!cur.conversationId || cur.conversationId !== confirmedId) {
          return null;
        }
        if (
          !isHandoffPayloadAttributionValid(brief, {
            expectedScope: 'conversation',
            expectedConfirmed: true,
            expectedConfirmedConv: confirmedId,
            requireScope: false,
            requireDisplayAnchor: true
          })
        ) {
          return null;
        }
        return {
          ...brief,
          conversationId: brief.conversationId,
          hasStallContext: true,
          confirmedConversation: true
        };
      }
      // Without a confirmed conversation, never expose rich v1.7.3 rescue briefs,
      // unbound host-tab briefs, explicit reserved/unsafe native IDs, or inferred-only fallback briefs.
      const nativeId = getNativeHostConversationId();
      const isRichBrief = hasHandoffConfirmMeta(brief);
      if (window.sidecar || (nativeId && !isSpecificConversationId(nativeId)) || inferredFallbackConvId || isRichBrief) {
        return null;
      }
      if (
        !isHandoffPayloadAttributionValid(brief, {
          expectedScope: 'conversation',
          expectedConfirmed: false,
          expectedConfirmedConv: '',
          requireScope: false,
          requireDisplayAnchor: false
        })
      ) {
        return null;
      }
      // Legacy v1.4 standalone fallback (pre-agent brief without anchors)
      return {
        ...brief,
        conversationId: brief.conversationId || cur.conversationId || '',
        hasStallContext: true,
        confirmedConversation: false
      };
    }

    function renderHandoffWarmthHint() {
      const hintEl = document.getElementById('kv-handoff-warmth-hint');
      if (!hintEl) return;
      if (handoffDrawerTargetedAlert && handoffDrawerTargetedEnded) {
        hintEl.className = 'handoff-warmth-hint is-warn';
        hintEl.textContent = t('handoffWarmthAlertEnded');
        return;
      }
      const curWd = cachedWatchdog?.current || null;
      const alignedStall = Boolean(
        isWatchdogIncidentAlignedWithTarget({ requireActive: true }) &&
          curWd &&
          (curWd.severity === 'stalled' || curWd.severity === 'suspect')
      );
      const snapCurrent = isHandoffSnapshotCurrent(cachedHandoffSnapshot);
      const isStalled = Boolean(
        alignedStall ||
          (snapCurrent &&
            (cachedHandoffSnapshot?.hasStallContext || cachedHandoffSnapshot?.anchors?.stallSummary))
      );
      const isConfirmed = Boolean(
        cachedHandoffSnapshot
          ? cachedHandoffSnapshot.confirmedConversation === true
          : isCurrentConversationConfirmed()
      );
      let temp = cachedKv?.cacheTemperature || '';
      if (kvTtlState) {
        const snap = computeLocalTtlSnapshot(kvTtlState, Date.now());
        if (snap && snap.cacheTemperature) temp = snap.cacheTemperature;
      }
      if (isStalled) {
        hintEl.className = 'handoff-warmth-hint is-danger';
        hintEl.textContent = t('handoffWarmthStall');
      } else if (safetyHandoffGuided) {
        hintEl.className = 'handoff-warmth-hint is-warn';
        hintEl.textContent = safetyHandoffAutoCopied ? t('safetyHandoffStepCopied') : t('safetyHandoffStepManual');
      } else if (!isConfirmed) {
        hintEl.className = 'handoff-warmth-hint is-warn';
        hintEl.textContent = t('handoffWarmthOverview');
      } else if (temp === 'cold') {
        hintEl.className = 'handoff-warmth-hint';
        hintEl.textContent = t('handoffWarmthCold');
      } else if (temp === 'hot' || temp === 'warm') {
        hintEl.className = 'handoff-warmth-hint';
        hintEl.textContent = t('handoffWarmthWarm');
      } else {
        hintEl.className = 'handoff-warmth-hint';
        hintEl.textContent = t('handoffWarmthDefault');
      }
    }

    function computeWatchdogIncidentKey(cur) {
      if (!cur || typeof cur !== 'object' || cur.phase === 'IDLE') return '';
      const sev = cur.rawSeverity || cur.severity || '';
      if (sev !== 'suspect' && sev !== 'stalled') return '';
      if (typeof cur.incidentKey === 'string' && cur.incidentKey) {
        return cur.incidentKey;
      }
      if (typeof cur.rescueBrief?.incidentKey === 'string' && cur.rescueBrief.incidentKey) {
        return cur.rescueBrief.incidentKey;
      }
      const cid = typeof cur.conversationId === 'string' ? cur.conversationId : '';
      const ts = cur.phaseChangedTs || cur.startedTs || '';
      const phase = cur.phase || '';
      const cause = cur.diagnosis?.causeId || 'unknown';
      return cid ? `${cid}:${ts}:${phase}:${sev}:${cause}` : '';
    }

    function getCurrentWatchdogIncidentKey() {
      if (!cachedWatchdog || cachedWatchdog.enabled === false) return '';
      if (!isWatchdogIncidentAlignedWithTarget({ requireActive: false })) return '';
      return computeWatchdogIncidentKey(cachedWatchdog.current || null);
    }

    function getCurrentWatchdogCardConversationId() {
      if (!cachedWatchdog || cachedWatchdog.enabled === false) return '';
      if (!isWatchdogIncidentAlignedWithTarget({ requireActive: false })) return '';
      const cid = cachedWatchdog.current?.conversationId;
      return typeof cid === 'string' ? cid : '';
    }

    function isWatchdogIncidentAlignedWithTarget({ requireActive = false } = {}) {
      if (!cachedWatchdog || cachedWatchdog.enabled === false || cachedWatchdog._hostEpoch !== hostSwitchEpoch) {
        return false;
      }
      const cur = cachedWatchdog.current || null;
      if (!cur || !cur.conversationId) return false;
      if (requireActive && cur.phase === 'IDLE') return false;
      if (currentScope !== 'conversation') {
        const wdScope = typeof cachedWatchdog.scope === 'string' && cachedWatchdog.scope ? cachedWatchdog.scope : 'conversation';
        return wdScope === currentScope;
      }
      if (
        cachedWatchdog.scope !== undefined &&
        (typeof cachedWatchdog.scope !== 'string' || cachedWatchdog.scope !== 'conversation')
      ) {
        return false;
      }
      const confirmedId = getConfirmedConversationId();
      if (confirmedId) {
        return cur.conversationId === confirmedId;
      }
      if (window.sidecar) {
        return false;
      }
      const nativeId = getNativeHostConversationId();
      if (nativeId && !isSpecificConversationId(nativeId)) {
        return false;
      }
      const activeId = selectedConvOverride || inferredFallbackConvId || '';
      return !activeId || cur.conversationId === activeId;
    }

    function getActiveWatchdogCardTarget() {
      if (!isWatchdogIncidentAlignedWithTarget({ requireActive: true })) {
        return { stallConversationId: '', incidentKey: '' };
      }
      const stallConversationId = getCurrentWatchdogCardConversationId();
      const incidentKey = getCurrentWatchdogIncidentKey();
      if (!stallConversationId || !incidentKey) {
        return { stallConversationId: '', incidentKey: '' };
      }
      return { stallConversationId, incidentKey };
    }

    function updateWatchdogIncidentButtons() {
      const aligned = isWatchdogIncidentAlignedWithTarget({ requireActive: true });
      for (const id of ['wd-copy-rescue-btn', 'wd-open-rescue-btn', 'wd-snooze-btn', 'wd-clear-btn']) {
        const el = document.getElementById(id);
        if (el) el.disabled = !aligned;
      }
    }

    function isHandoffSnapshotCurrent(snap) {
      if (handoffLoading || !snap || typeof snap !== 'object') return false;
      if (typeof snap.markdown !== 'string' || !snap.markdown) return false;
      if (snap._hostEpoch !== undefined && snap._hostEpoch !== hostSwitchEpoch) return false;
      const expectedConfirmed = isCurrentConversationConfirmed();
      const expectedConv = getConfirmedConversationId();
      if (
        !isHandoffPayloadAttributionValid(snap, {
          expectedScope: currentScope,
          expectedConfirmed,
          expectedConfirmedConv: expectedConv,
          requireScope: true,
          requireDisplayAnchor: true
        })
      ) {
        return false;
      }
      const snapScope = typeof snap.scope === 'string' && snap.scope ? snap.scope : 'conversation';
      if (snapScope !== currentScope) return false;
      if (snap.confirmedConversation !== expectedConfirmed) return false;
      const curIncident = getCurrentWatchdogIncidentKey();
      if (snapScope !== 'conversation') {
        if (snap.stallConversationId) {
          if (!isWatchdogIncidentAlignedWithTarget({ requireActive: true })) return false;
          if (!curIncident) return false;
          if (getCurrentWatchdogCardConversationId() !== snap.stallConversationId) return false;
          if ((snap.incidentKey || '') !== curIncident) return false;
          return true;
        }
        if (snap._cardIncidentKey !== undefined && (snap._cardIncidentKey || '') !== curIncident) {
          return false;
        }
        return true;
      }
      if ((snap.incidentKey || '') !== curIncident) {
        return false;
      }
      return true;
    }

    function updateHandoffActionButtons() {
      const copyBtn = document.getElementById('kv-handoff-copy-btn');
      const promptBtn = document.getElementById('kv-handoff-prompt-btn');
      const compactBtn = document.getElementById('kv-handoff-compact-btn');
      const snap = cachedHandoffSnapshot;
      const hasFact = isHandoffSnapshotCurrent(snap);
      const hasPrompt =
        hasFact &&
        snap.confirmedConversation === true &&
        Boolean(snap.anchors && snap.anchors.confirmed === true);
      if (copyBtn) {
        copyBtn.disabled = !hasFact;
        copyBtn.title = t('handoffCopyTip');
        if (handoffCopyResetTimer === null) {
          copyBtn.textContent = t('copyBriefBtn');
        }
      }
      if (promptBtn) {
        promptBtn.disabled = !hasPrompt;
        promptBtn.title = hasPrompt ? t('handoffPromptTip') : t('handoffPromptDisabledOverview');
        if (handoffPromptCopyResetTimer === null) {
          promptBtn.textContent = t('copyPromptBtn');
        }
      }
      if (compactBtn) {
        compactBtn.disabled = !hasFact;
        compactBtn.title = t('handoffCompactTip');
        if (handoffCompactCopyResetTimer === null) {
          compactBtn.textContent = t('copyCompactBtn');
        }
      }
      updatePopoutHandoffControls();
    }

    function isPendingServerAheadSyncMatch(nextIncidentKey, nextStallConvId = '') {
      const pending = pendingServerAheadSync;
      if (!pending || pending.seq !== handoffFetchSeq) return false;
      return (
        currentScope === pending.scope &&
        hostSwitchEpoch === pending.hostEpoch &&
        isCurrentConversationConfirmed() === pending.confirmed &&
        getConfirmedConversationId() === pending.confirmedConv &&
        (!pending.stallConversationId || nextStallConvId === pending.stallConversationId) &&
        nextIncidentKey === pending.incidentKey
      );
    }

    function renderTargetedHandoffAlertEndedUi() {
      const previewEl = document.getElementById('kv-handoff-preview');
      const metaEl = document.getElementById('kv-handoff-meta');
      if (previewEl) {
        previewEl.textContent = t('handoffAlertEndedBody');
      }
      if (metaEl) {
        metaEl.textContent = t('handoffAlertEndedMeta');
      }
      renderHandoffWarmthHint();
      updateHandoffActionButtons();
    }

    function markTargetedHandoffAlertEnded() {
      ++handoffFetchSeq;
      ++rescueCopySeq;
      handoffLoading = false;
      handoffInFlightRequest = null;
      pendingServerAheadSync = null;
      cachedHandoffSnapshot = null;
      cachedHandoffData = null;
      lastHandoffMarkdown = '';
      if (handoffCopyResetTimer !== null) {
        clearTimeout(handoffCopyResetTimer);
        handoffCopyResetTimer = null;
      }
      if (handoffPromptCopyResetTimer !== null) {
        clearTimeout(handoffPromptCopyResetTimer);
        handoffPromptCopyResetTimer = null;
      }
      if (handoffCompactCopyResetTimer !== null) {
        clearTimeout(handoffCompactCopyResetTimer);
        handoffCompactCopyResetTimer = null;
      }
      handoffDrawerTargetedAlert = true;
      handoffDrawerTargetedEnded = true;
      renderTargetedHandoffAlertEndedUi();
    }

    function clearHandoffSnapshot({ resetPreview = true, reloadIfOpen = false } = {}) {
      ++handoffFetchSeq;
      ++rescueCopySeq;
      ++popoutQuickActionSeq;
      popoutQuickHandoffBusyKind = '';
      lastHandoffLoadedMs = 0;
      handoffLoading = false;
      handoffInFlightRequest = null;
      pendingServerAheadSync = null;
      cachedHandoffSnapshot = null;
      cachedHandoffData = null;
      lastHandoffMarkdown = '';
      if (handoffCopyResetTimer !== null) {
        clearTimeout(handoffCopyResetTimer);
        handoffCopyResetTimer = null;
      }
      if (handoffPromptCopyResetTimer !== null) {
        clearTimeout(handoffPromptCopyResetTimer);
        handoffPromptCopyResetTimer = null;
      }
      if (handoffCompactCopyResetTimer !== null) {
        clearTimeout(handoffCompactCopyResetTimer);
        handoffCompactCopyResetTimer = null;
      }
      if (popoutQuickPromptResetTimer !== null) {
        clearTimeout(popoutQuickPromptResetTimer);
        popoutQuickPromptResetTimer = null;
      }
      if (popoutQuickBriefResetTimer !== null) {
        clearTimeout(popoutQuickBriefResetTimer);
        popoutQuickBriefResetTimer = null;
      }
      if (popoutQuickCompactResetTimer !== null) {
        clearTimeout(popoutQuickCompactResetTimer);
        popoutQuickCompactResetTimer = null;
      }
      const isTargetedAggregateDrawer = Boolean(
        handoffDrawerOpen && handoffDrawerTargetedAlert && currentScope !== 'conversation'
      );
      const nextTarget = isTargetedAggregateDrawer
        ? getActiveWatchdogCardTarget()
        : { stallConversationId: '', incidentKey: '' };
      if (isTargetedAggregateDrawer && !nextTarget.stallConversationId) {
        handoffDrawerTargetedEnded = true;
        if (resetPreview) {
          renderTargetedHandoffAlertEndedUi();
        } else {
          renderHandoffWarmthHint();
          updateHandoffActionButtons();
        }
        return;
      }
      if (isTargetedAggregateDrawer && nextTarget.stallConversationId) {
        handoffDrawerTargetedConvId = nextTarget.stallConversationId;
        handoffDrawerTargetedEnded = false;
      } else {
        handoffDrawerTargetedEnded = false;
      }
      if (resetPreview) {
        const previewEl = document.getElementById('kv-handoff-preview');
        const metaEl = document.getElementById('kv-handoff-meta');
        if (previewEl) {
          previewEl.textContent = reloadIfOpen ? t('handoffGeneratingBody') : t('handoffPlaceholder');
        }
        if (metaEl) {
          metaEl.textContent = reloadIfOpen ? t('handoffGenerating') : '--';
        }
      }
      renderHandoffWarmthHint();
      updateHandoffActionButtons();
      if (reloadIfOpen && handoffDrawerOpen) {
        if (isTargetedAggregateDrawer) {
          loadHandoffBrief({
            forceRefresh: true,
            stallConversationId: nextTarget.stallConversationId,
            expectedIncidentKey: nextTarget.incidentKey
          });
          return;
        }
        loadHandoffBrief({ forceRefresh: true });
      }
    }

    function resetInvalidHandoffDrawerUi() {
      handoffLoading = false;
      pendingServerAheadSync = null;
      cachedHandoffSnapshot = null;
      cachedHandoffData = null;
      lastHandoffMarkdown = '';
      const previewEl = document.getElementById('kv-handoff-preview');
      const metaEl = document.getElementById('kv-handoff-meta');
      if (previewEl) {
        previewEl.textContent = t('handoffPlaceholder');
      }
      if (metaEl) {
        metaEl.textContent = '--';
      }
      renderHandoffWarmthHint();
      updateHandoffActionButtons();
    }

    function applyHandoffSnapshot(
      data,
      {
        source = 'api',
        scope = currentScope,
        expectedConfirmed = isCurrentConversationConfirmed(),
        expectedConfirmedConv = getConfirmedConversationId(),
        requireScope,
        requireDisplayAnchor = true,
        incidentKey,
        stallConversationId,
        _cardIncidentKey
      } = {}
    ) {
      const isHttpSource = source === 'api' || source === 'rescue_api';
      const enforceScope = requireScope !== undefined ? Boolean(requireScope) : isHttpSource;
      if (
        !isHandoffPayloadAttributionValid(data, {
          expectedScope: scope,
          expectedConfirmed,
          expectedConfirmedConv,
          requireScope: enforceScope,
          requireDisplayAnchor: Boolean(requireDisplayAnchor)
        })
      ) {
        resetInvalidHandoffDrawerUi();
        return null;
      }
      const md = typeof data?.markdown === 'string' ? data.markdown : '';
      const anchors = data && data.anchors && typeof data.anchors === 'object' ? data.anchors : null;
      const confirmed = data?.confirmedConversation === true && Boolean(anchors && anchors.confirmed === true);
      const snapScope = typeof data?.scope === 'string' && data.scope ? data.scope : scope;
      const snapConvId = typeof data?.conversationId === 'string' && data.conversationId ? data.conversationId : '';
      const resolvedIncidentKey =
        incidentKey !== undefined
          ? (typeof incidentKey === 'string' ? incidentKey : '')
          : (typeof data?.incidentKey === 'string' ? data.incidentKey : '');
      const resolvedStallConvId =
        stallConversationId !== undefined
          ? (typeof stallConversationId === 'string' ? stallConversationId : '')
          : (typeof data?.stallConversationId === 'string' ? data.stallConversationId : '');
      const resolvedCardIncidentKey =
        _cardIncidentKey !== undefined
          ? (typeof _cardIncidentKey === 'string' ? _cardIncidentKey : '')
          : (typeof data?._cardIncidentKey === 'string'
              ? data._cardIncidentKey
              : getCurrentWatchdogIncidentKey());
      const snap = {
        ...data,
        scope: snapScope,
        markdown: md,
        summary: typeof data?.summary === 'string' ? data.summary : '',
        bytes: Number(data?.bytes || 0),
        truncated: Boolean(data?.truncated),
        anchors,
        confirmedConversation: confirmed,
        conversationId: snapConvId,
        stallConversationId: resolvedStallConvId,
        incidentKey: resolvedIncidentKey,
        _cardIncidentKey: resolvedCardIncidentKey,
        _hostEpoch: hostSwitchEpoch,
        source
      };
      handoffLoading = false;
      lastHandoffLoadedMs = Date.now();
      cachedHandoffSnapshot = snap;
      cachedHandoffData = snap;
      lastHandoffMarkdown = md;
      const previewEl = document.getElementById('kv-handoff-preview');
      if (previewEl) {
        previewEl.textContent = lastHandoffMarkdown || t('handoffEmpty');
      }
      renderHandoffMeta();
      renderHandoffWarmthHint();
      updateHandoffActionButtons();
      return snap;
    }

    function wrapInlineCodeClient(text) {
      return HANDOFF_PROMPT_SHARED.wrapInlineCode(text);
    }

    function sanitizePromptPlainText(text) {
      return HANDOFF_PROMPT_SHARED.sanitizePromptPlainText(text);
    }

    function resolveHandoffGreetingText(pref = cachedHandoffGreeting, lang = currentLang) {
      return HANDOFF_PROMPT_SHARED.resolveHandoffGreetingText(pref, lang);
    }

    function renderHandoffGreetingControls(pref = cachedHandoffGreeting) {
      const norm = normalizeHandoffGreetingPrefClient(pref);
      const selectEl = document.getElementById('kv-handoff-greeting-select');
      const customInput = document.getElementById('kv-handoff-greeting-custom');
      const optKeyMap = {
        baby: 'handoffGreetingBaby',
        partner: 'handoffGreetingPartner',
        wingman: 'handoffGreetingWingman',
        none: 'handoffGreetingNone',
        custom: 'handoffGreetingCustom'
      };
      if (selectEl) {
        selectEl.value = norm.mode;
        selectEl.title = t('handoffGreetingTip');
        if (selectEl.options && typeof selectEl.options.length === 'number') {
          for (let i = 0; i < selectEl.options.length; i += 1) {
            const opt = selectEl.options[i];
            const key = opt && optKeyMap[opt.value];
            if (key) opt.textContent = t(key);
          }
        }
      }
      if (customInput) {
        setElClass(customInput, 'hidden', norm.mode !== 'custom');
        customInput.placeholder = t('handoffGreetingCustomPlaceholder');
        customInput.title = t('handoffGreetingCustomTip');
        const isFocused = typeof document !== 'undefined' && document.activeElement === customInput;
        if (!isFocused && !handoffGreetingCustomDirty) {
          customInput.value = norm.custom;
        }
      }
    }

    function syncHandoffGreetingFromPayload(rawPref) {
      if (!rawPref || typeof rawPref !== 'object') return;
      if (inFlightHandoffGreetingCount > 0 || handoffGreetingCustomDirty) return;
      const customInput = document.getElementById('kv-handoff-greeting-custom');
      if (customInput && typeof document !== 'undefined' && document.activeElement === customInput) {
        return;
      }
      if (rawPref.source !== 'sqlite') return;
      const next = normalizeHandoffGreetingPrefClient(rawPref);
      lastSyncedHandoffGreeting = { mode: next.mode, custom: next.custom };
      const changed =
        next.mode !== cachedHandoffGreeting.mode || next.custom !== cachedHandoffGreeting.custom;
      if (!changed) return;
      cachedHandoffGreeting = persistHandoffGreetingPrefLocal(next);
      renderHandoffGreetingControls(cachedHandoffGreeting);
    }

    async function syncHandoffGreetingToServer(nextPref, { includeCustom = true } = {}) {
      const mySeq = ++handoffGreetingActionSeq;
      inFlightHandoffGreetingCount += 1;
      lastSyncedHandoffGreeting = {
        mode: nextPref.mode,
        custom: includeCustom ? nextPref.custom : (lastSyncedHandoffGreeting?.custom ?? nextPref.custom)
      };
      try {
        const res = await sendWatchdogAction({
          action: 'setHandoffGreeting',
          mode: nextPref.mode,
          ...(includeCustom ? { custom: nextPref.custom } : {})
        });
        if (mySeq !== handoffGreetingActionSeq || handoffGreetingCustomDirty) return res;
        const serverPref = res?.handoffGreeting || res?.status?.handoffGreeting;
        if (res && res.ok === true && serverPref) {
          const synced = normalizeHandoffGreetingPrefClient(serverPref);
          cachedHandoffGreeting = persistHandoffGreetingPrefLocal(synced);
          lastSyncedHandoffGreeting = { mode: synced.mode, custom: synced.custom };
          renderHandoffGreetingControls(cachedHandoffGreeting);
        } else if (!res || res.ok !== true) {
          lastSyncedHandoffGreeting = null;
        }
        return res;
      } catch {
        if (mySeq === handoffGreetingActionSeq) {
          lastSyncedHandoffGreeting = null;
        }
        return { ok: false };
      } finally {
        inFlightHandoffGreetingCount = Math.max(0, inFlightHandoffGreetingCount - 1);
      }
    }

    async function changeHandoffGreetingMode(rawMode) {
      const mode = typeof rawMode === 'string' ? rawMode.trim().toLowerCase() : '';
      if (!HANDOFF_GREETING_MODES.includes(mode)) return;
      if (handoffGreetingCustomDebounceTimer !== null) {
        clearTimeout(handoffGreetingCustomDebounceTimer);
        handoffGreetingCustomDebounceTimer = null;
      }
      const prev = { ...cachedHandoffGreeting };
      const wasDirty = handoffGreetingCustomDirty;
      const customInput = document.getElementById('kv-handoff-greeting-custom');
      const nextCustom =
        mode === 'custom' && customInput && typeof customInput.value === 'string' && wasDirty
          ? sanitizeHandoffGreetingCustomClient(customInput.value)
          : prev.custom;
      const next = persistHandoffGreetingPrefLocal({ mode, custom: nextCustom });
      cachedHandoffGreeting = next;
      handoffGreetingCustomDirty = false;
      renderHandoffGreetingControls(next);
      if (mode === 'custom' && customInput && typeof customInput.focus === 'function') {
        try {
          customInput.focus();
        } catch {}
      }
      return syncHandoffGreetingToServer(next, { includeCustom: wasDirty });
    }

    function handleHandoffGreetingCustomInput(rawValue) {
      ++handoffGreetingActionSeq;
      const cleaned = sanitizeHandoffGreetingCustomClient(String(rawValue ?? ''));
      handoffGreetingCustomDirty = true;
      cachedHandoffGreeting = persistHandoffGreetingPrefLocal({
        mode: 'custom',
        custom: cleaned
      });
      if (handoffGreetingCustomDebounceTimer !== null) {
        clearTimeout(handoffGreetingCustomDebounceTimer);
      }
      handoffGreetingCustomDebounceTimer = setTimeout(() => {
        handoffGreetingCustomDebounceTimer = null;
        if (cachedHandoffGreeting.mode === 'custom' && handoffGreetingCustomDirty) {
          void commitHandoffGreetingCustom(cachedHandoffGreeting.custom, { fromDebounce: true });
        }
      }, 450);
    }

    async function commitHandoffGreetingCustom(rawValue, { fromDebounce = false } = {}) {
      if (handoffGreetingCustomDebounceTimer !== null) {
        clearTimeout(handoffGreetingCustomDebounceTimer);
        handoffGreetingCustomDebounceTimer = null;
      }
      const wasDirty = handoffGreetingCustomDirty;
      const cleaned = sanitizeHandoffGreetingCustomClient(String(rawValue ?? ''));
      const customInput = document.getElementById('kv-handoff-greeting-custom');
      if (customInput && !fromDebounce) {
        customInput.value = cleaned;
      }
      const next = persistHandoffGreetingPrefLocal({
        mode: 'custom',
        custom: cleaned
      });
      cachedHandoffGreeting = next;
      handoffGreetingCustomDirty = false;
      renderHandoffGreetingControls(next);
      if (
        !wasDirty &&
        lastSyncedHandoffGreeting &&
        lastSyncedHandoffGreeting.mode === 'custom' &&
        lastSyncedHandoffGreeting.custom === cleaned
      ) {
        return { ok: true, skipped: true };
      }
      return syncHandoffGreetingToServer(next, { includeCustom: true });
    }

    async function syncUiAppearanceToServer(pref = null) {
      if (typeof apiFetch !== 'function') return { ok: false, skipped: true };
      const themeMode =
        typeof normalizeThemeMode === 'function'
          ? normalizeThemeMode(pref && pref.themeMode !== undefined ? pref.themeMode : currentThemeMode)
          : 'auto';
      const palette =
        typeof normalizePaletteMode === 'function'
          ? normalizePaletteMode(pref && pref.palette !== undefined ? pref.palette : currentPaletteMode)
          : 'macaron';
      const effectiveTheme =
        pref && (pref.effectiveTheme === 'mocha' || pref.effectiveTheme === 'light')
          ? pref.effectiveTheme
          : typeof resolveEffectiveTheme === 'function'
            ? resolveEffectiveTheme(themeMode)
            : 'light';
      const key = `${themeMode}:${palette}:${effectiveTheme}`;
      if (key === lastSyncedUiAppearanceKey) return { ok: true, skipped: true };
      const mySeq = ++uiAppearanceActionSeq;
      inFlightUiAppearanceCount += 1;
      lastSyncedUiAppearanceKey = key;
      try {
        const res = await apiFetch('/api/watchdog/action', {
          method: 'POST',
          body: JSON.stringify({
            action: 'setUiAppearance',
            themeMode,
            palette,
            effectiveTheme
          })
        });
        if (!res || !res.ok) {
          if (mySeq === uiAppearanceActionSeq) lastSyncedUiAppearanceKey = '';
          return { ok: false };
        }
        let data = null;
        try {
          data = await res.json();
        } catch {}
        if (mySeq !== uiAppearanceActionSeq) return data || { ok: true };
        const saved = data && (data.uiAppearance || data.status?.uiAppearance);
        if (saved && typeof saved === 'object') {
          const syncedMode = typeof normalizeThemeMode === 'function' ? normalizeThemeMode(saved.themeMode) : themeMode;
          const syncedPalette = typeof normalizePaletteMode === 'function' ? normalizePaletteMode(saved.palette) : palette;
          const syncedEffective = syncedMode === 'light' || syncedMode === 'mocha' ? syncedMode : effectiveTheme;
          lastSyncedUiAppearanceKey = `${syncedMode}:${syncedPalette}:${syncedEffective}`;
        }
        return data || { ok: true };
      } catch {
        if (mySeq === uiAppearanceActionSeq) lastSyncedUiAppearanceKey = '';
        return { ok: false };
      } finally {
        inFlightUiAppearanceCount = Math.max(0, inFlightUiAppearanceCount - 1);
      }
    }

    function syncUiAppearanceFromPayload(rawPref) {
      if (!rawPref || typeof rawPref !== 'object') return;
      if (inFlightUiAppearanceCount > 0) return;
      if (typeof isFramelessIslandMode === 'function' && isFramelessIslandMode()) return;
      if (rawPref.source !== 'sqlite') {
        if (
          rawPref.source === 'default' &&
          !autoSyncedInitialAppearance &&
          typeof hasLocalSavedAppearance === 'function' &&
          hasLocalSavedAppearance()
        ) {
          autoSyncedInitialAppearance = true;
          void syncUiAppearanceToServer({
            themeMode: currentThemeMode,
            palette: currentPaletteMode
          });
        }
        return;
      }
      const nextMode =
        typeof normalizeThemeMode === 'function' ? normalizeThemeMode(rawPref.themeMode) : 'auto';
      const nextPalette =
        typeof normalizePaletteMode === 'function' ? normalizePaletteMode(rawPref.palette) : 'macaron';
      if (nextMode === 'light' || nextMode === 'mocha') {
        lastSyncedUiAppearanceKey = `${nextMode}:${nextPalette}:${nextMode}`;
      } else {
        const expectedAutoEffective = typeof resolveEffectiveTheme === 'function' ? resolveEffectiveTheme('auto') : 'light';
        const expectedChromeKey = `${nextPalette}:${expectedAutoEffective}`;
        lastSyncedUiAppearanceKey =
          lastSyncedPopoutChromeKey === expectedChromeKey ? `${nextMode}:${nextPalette}:${expectedAutoEffective}` : '';
      }
      const themeChanged = typeof applyThemeMode === 'function' && currentThemeMode !== nextMode;
      const paletteChanged = typeof applyPaletteMode === 'function' && currentPaletteMode !== nextPalette;
      if (themeChanged) {
        applyThemeMode(nextMode, false, { skipPopoutSync: true, mirrorLocal: true });
      }
      if (paletteChanged) {
        applyPaletteMode(nextPalette, false, { skipPopoutSync: true, mirrorLocal: true });
      }
      if ((themeChanged || paletteChanged) && typeof syncThemeColorMeta === 'function') {
        const chromeState = syncThemeColorMeta();
        if (chromeState && chromeState.palette && chromeState.theme) {
          lastSyncedPopoutChromeKey = `${chromeState.palette}:${chromeState.theme}`;
        }
      }
    }

    function buildSemanticHandoffPrompt(snapshot, lang = currentLang, greetingPref = cachedHandoffGreeting) {
      return HANDOFF_PROMPT_SHARED.formatSemanticHandoffPrompt(snapshot, lang, greetingPref);
    }

    async function loadHandoffBrief({ forceRefresh = false, stallConversationId, expectedIncidentKey, _retryDepth = 0 } = {}) {
      const previewEl = document.getElementById('kv-handoff-preview');
      const metaEl = document.getElementById('kv-handoff-meta');
      // Sync native conversation transition BEFORE incrementing handoffFetchSeq to avoid re-entrant double fetch
      syncNativeHostConversation({ reloadIfOpen: false });
      const effectiveNativeId = getEffectiveNativeConversationId();
      const activeConv = selectedConvOverride || effectiveNativeId || (!window.sidecar ? inferredFallbackConvId : '');
      const reqScope = currentScope;
      const reqHostEpoch = hostSwitchEpoch;
      let reqStallConvId = '';
      if (reqScope !== 'conversation') {
        if (typeof stallConversationId === 'string') {
          reqStallConvId = stallConversationId.trim();
          if (reqStallConvId && handoffDrawerTargetedAlert) {
            handoffDrawerTargetedConvId = reqStallConvId;
            handoffDrawerTargetedEnded = false;
          }
        } else if (handoffDrawerTargetedAlert) {
          const activeTarget = getActiveWatchdogCardTarget();
          if (activeTarget.stallConversationId && activeTarget.incidentKey) {
            reqStallConvId = activeTarget.stallConversationId;
            handoffDrawerTargetedConvId = activeTarget.stallConversationId;
            handoffDrawerTargetedEnded = false;
          } else {
            markTargetedHandoffAlertEnded();
            return null;
          }
        }
      }
      const reqIncidentKey =
        reqStallConvId && typeof expectedIncidentKey === 'string'
          ? expectedIncidentKey
          : getCurrentWatchdogIncidentKey();
      if (!forceRefresh) {
        const rescue = getMatchingRescueBrief();
        if (rescue) {
          ++handoffFetchSeq;
          handoffInFlightRequest = null;
          return applyHandoffSnapshot(rescue, {
            source: 'rescue',
            scope: 'conversation',
            expectedConfirmed: isCurrentConversationConfirmed(),
            expectedConfirmedConv: getConfirmedConversationId(),
            incidentKey: rescue.incidentKey || reqIncidentKey
          });
        }
      }
      const reqSeq = ++handoffFetchSeq;
      const confirmed = isCurrentConversationConfirmed();
      const confirmedConv = getConfirmedConversationId();
      const convId = reqScope === 'conversation' ? (confirmed ? confirmedConv : activeConv) : '';

      handoffLoading = true;
      cachedHandoffSnapshot = null;
      cachedHandoffData = null;
      lastHandoffMarkdown = '';
      renderHandoffWarmthHint();
      updateHandoffActionButtons();
      if (metaEl) metaEl.textContent = t('handoffGenerating');
      if (previewEl) {
        previewEl.textContent = t('handoffGeneratingBody');
      }
      const reloadForCurrentTarget = () => {
        if (handoffDrawerTargetedAlert && currentScope !== 'conversation') {
          const nextTarget = getActiveWatchdogCardTarget();
          if (nextTarget.stallConversationId && nextTarget.incidentKey) {
            handoffDrawerTargetedConvId = nextTarget.stallConversationId;
            handoffDrawerTargetedEnded = false;
            return loadHandoffBrief({
              forceRefresh: true,
              stallConversationId: nextTarget.stallConversationId,
              expectedIncidentKey: nextTarget.incidentKey,
              _retryDepth: _retryDepth + 1
            });
          }
          markTargetedHandoffAlertEnded();
          return null;
        }
        return loadHandoffBrief({ forceRefresh: true, _retryDepth: _retryDepth + 1 });
      };
      const rawFetch = (async () => {
        try {
          const reqBody = {
            scope: reqScope,
            conversationId: convId,
            ...(reqStallConvId ? { stallConversationId: reqStallConvId } : {}),
            mode: 'agent',
            conversationConfirmed: confirmed,
            ...(window.sidecar ? { fromSidecarHost: true } : {})
          };
          const res = await apiFetch('/api/handoff', {
            method: 'POST',
            body: JSON.stringify(reqBody)
          });
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          return await res.json();
        } finally {
          if (handoffInFlightRequest && handoffInFlightRequest.seq === reqSeq) {
            handoffInFlightRequest = null;
          }
        }
      })();
      const runFetch = (async () => {
        try {
          const data = await rawFetch;
          syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
          if (reqSeq !== handoffFetchSeq) {
            return null;
          }
          const curIncident = getCurrentWatchdogIncidentKey();
          const curCardConvId = getCurrentWatchdogCardConversationId();
          const hasDataIncident = Boolean(data && typeof data.incidentKey === 'string');
          const dataIncident = hasDataIncident ? data.incidentKey : '';
          const dataStallConvId = typeof data?.stallConversationId === 'string' ? data.stallConversationId : '';
          const targetMismatch =
            hostSwitchEpoch !== reqHostEpoch ||
            currentScope !== reqScope ||
            isCurrentConversationConfirmed() !== confirmed ||
            getConfirmedConversationId() !== confirmedConv ||
            (Boolean(reqStallConvId) &&
              (!isWatchdogIncidentAlignedWithTarget({ requireActive: true }) ||
                !curIncident ||
                curCardConvId !== reqStallConvId));
          const attributionValid = isHandoffPayloadAttributionValid(data, {
            expectedScope: reqScope,
            expectedConfirmed: confirmed,
            expectedConfirmedConv: confirmedConv,
            requireScope: true,
            requireDisplayAnchor: true
          });
          if (!targetMismatch && !attributionValid) {
            resetInvalidHandoffDrawerUi();
            return null;
          }
          const clientIncidentChanged = curIncident !== reqIncidentKey;
          const serverAheadIncidentMismatch =
            !targetMismatch &&
            !clientIncidentChanged &&
            ((reqScope === 'conversation' && confirmed) || Boolean(reqStallConvId)) &&
            (
              (Boolean(reqStallConvId) && dataStallConvId !== reqStallConvId) ||
              (dataIncident !== '' && dataIncident !== curIncident) ||
              (hasDataIncident && dataIncident === '' && curIncident !== '')
            );
          const incidentMismatch =
            clientIncidentChanged ||
            serverAheadIncidentMismatch ||
            ((reqScope === 'conversation' || Boolean(reqStallConvId)) &&
              dataIncident !== '' &&
              dataIncident !== curIncident);
          if (targetMismatch || incidentMismatch) {
            if (handoffDrawerOpen) {
              if (serverAheadIncidentMismatch) {
                if (_retryDepth < 1) {
                  // Server Watchdog transitioned ahead of client's 5s poll: refresh Watchdog
                  // state first instead of applying stale cachedWatchdog or blindly retrying.
                  const wasAutoRefreshing = autoRefreshInFlight;
                  const syncMarker = {
                    seq: reqSeq,
                    scope: reqScope,
                    hostEpoch: reqHostEpoch,
                    confirmed,
                    confirmedConv,
                    stallConversationId: reqStallConvId,
                    incidentKey: dataIncident
                  };
                  pendingServerAheadSync = syncMarker;
                  try {
                    await refreshData(false);
                    if (
                      wasAutoRefreshing &&
                      reqSeq === handoffFetchSeq &&
                      (getCurrentWatchdogIncidentKey() !== dataIncident ||
                        (reqStallConvId && getCurrentWatchdogCardConversationId() !== reqStallConvId))
                    ) {
                      if (handoffDrawerOpen) {
                        await refreshData(false);
                      } else {
                        refreshData(false);
                      }
                    }
                  } catch {
                  } finally {
                    if (pendingServerAheadSync === syncMarker) {
                      pendingServerAheadSync = null;
                    }
                  }
                  syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
                  if (reqSeq !== handoffFetchSeq) {
                    return null;
                  }
                  if (!handoffDrawerOpen) {
                    clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: false });
                    return null;
                  }
                  const refreshedIncident = getCurrentWatchdogIncidentKey();
                  const refreshedCardConvId = getCurrentWatchdogCardConversationId();
                  const refreshedTargetOk =
                    hostSwitchEpoch === reqHostEpoch &&
                    currentScope === reqScope &&
                    isCurrentConversationConfirmed() === confirmed &&
                    getConfirmedConversationId() === confirmedConv &&
                    isHandoffPayloadAttributionValid(data, {
                      expectedScope: reqScope,
                      expectedConfirmed: confirmed,
                      expectedConfirmedConv: confirmedConv,
                      requireScope: true,
                      requireDisplayAnchor: true
                    }) &&
                    (!reqStallConvId ||
                      (isWatchdogIncidentAlignedWithTarget({ requireActive: true }) &&
                        Boolean(refreshedIncident) &&
                        refreshedCardConvId === reqStallConvId &&
                        dataStallConvId === reqStallConvId));
                  if (refreshedTargetOk && refreshedIncident === dataIncident) {
                    const refreshedRescue = getMatchingRescueBrief();
                    if (refreshedRescue) {
                      ++handoffFetchSeq;
                      return applyHandoffSnapshot(refreshedRescue, {
                        source: 'rescue',
                        scope: 'conversation',
                        expectedConfirmed: confirmed,
                        expectedConfirmedConv: confirmedConv,
                        incidentKey: refreshedRescue.incidentKey || refreshedIncident
                      });
                    }
                    return applyHandoffSnapshot(data, {
                      source: 'api',
                      scope: reqScope,
                      expectedConfirmed: confirmed,
                      expectedConfirmedConv: confirmedConv,
                      incidentKey: dataIncident,
                      ...(reqStallConvId ? { stallConversationId: dataStallConvId } : {})
                    });
                  }
                  return reloadForCurrentTarget();
                }
              } else {
                const rescue = getMatchingRescueBrief();
                if (rescue) {
                  ++handoffFetchSeq;
                  return applyHandoffSnapshot(rescue, {
                    source: 'rescue',
                    scope: 'conversation',
                    expectedConfirmed: isCurrentConversationConfirmed(),
                    expectedConfirmedConv: getConfirmedConversationId(),
                    incidentKey: rescue.incidentKey || curIncident
                  });
                }
                if (_retryDepth < 1) {
                  return reloadForCurrentTarget();
                }
              }
            } else if (serverAheadIncidentMismatch) {
              refreshData(false);
            }
            clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: false });
            return null;
          }
          const resolvedIncidentKey =
            ((reqScope === 'conversation' && confirmed) || Boolean(reqStallConvId)) && hasDataIncident
              ? dataIncident
              : reqScope !== 'conversation' && !reqStallConvId
                ? dataIncident
                : dataIncident || curIncident;
          return applyHandoffSnapshot(data, {
            source: 'api',
            scope: reqScope,
            expectedConfirmed: confirmed,
            expectedConfirmedConv: confirmedConv,
            incidentKey: resolvedIncidentKey,
            ...(reqStallConvId ? { stallConversationId: dataStallConvId } : {}),
            _cardIncidentKey: curIncident
          });
        } catch (err) {
          if (reqSeq !== handoffFetchSeq) return null;
          handoffLoading = false;
          cachedHandoffSnapshot = null;
          cachedHandoffData = null;
          lastHandoffMarkdown = '';
          renderHandoffWarmthHint();
          updateHandoffActionButtons();
          if (metaEl) metaEl.textContent = t('handoffError');
          if (previewEl) previewEl.textContent = t('handoffFailBody', { msg: err?.message || String(err) });
          return null;
        } finally {
          if (handoffInFlightRequest && handoffInFlightRequest.seq === reqSeq) {
            handoffInFlightRequest = null;
          }
        }
      })();
      handoffInFlightRequest = {
        seq: reqSeq,
        scope: reqScope,
        hostEpoch: reqHostEpoch,
        confirmed,
        confirmedConv,
        conversationId: convId,
        stallConversationId: reqStallConvId,
        incidentKey: reqIncidentKey,
        rawPromise: rawFetch,
        promise: runFetch
      };
      return runFetch;
    }

    function toggleHandoffDrawer(forceState) {
      const drawer = document.getElementById('kv-handoff-drawer');
      if (!drawer) return;
      const switchEndedTargetedToOverview =
        typeof forceState !== 'boolean' &&
        handoffDrawerOpen &&
        handoffDrawerTargetedAlert &&
        handoffDrawerTargetedEnded;
      const nextOpen =
        typeof forceState === 'boolean'
          ? forceState
          : switchEndedTargetedToOverview
            ? true
            : !handoffDrawerOpen;
      handoffDrawerOpen = nextOpen;
      resetHandoffDrawerTargetMode();
      if (handoffDrawerOpen) {
        drawer.classList.remove('hidden');
        loadHandoffBrief({ forceRefresh: false });
        if (typeof drawer.scrollIntoView === 'function') {
          drawer.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
        }
      } else {
        drawer.classList.add('hidden');
        safetyHandoffGuided = false;
        safetyHandoffAutoCopied = false;
        const wasLoading = handoffLoading;
        ++handoffFetchSeq;
        handoffLoading = false;
        pendingServerAheadSync = null;
        if (wasLoading) {
          const previewEl = document.getElementById('kv-handoff-preview');
          const metaEl = document.getElementById('kv-handoff-meta');
          if (previewEl) previewEl.textContent = t('handoffPlaceholder');
          if (metaEl) metaEl.textContent = '--';
          renderHandoffWarmthHint();
          updateHandoffActionButtons();
        }
      }
      updatePopoutHandoffControls();
    }

    async function copyHandoffBrief() {
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      if (!isHandoffSnapshotCurrent(cachedHandoffSnapshot)) return;
      const btn = document.getElementById('kv-handoff-copy-btn');
      const text = cachedHandoffSnapshot?.markdown || '';
      if (!text) return;
      const copied = await copyTextToClipboard(text);
      if (btn) {
        btn.textContent = copied ? t('copiedBtn') : t('copyFailedBtn');
        if (handoffCopyResetTimer !== null) clearTimeout(handoffCopyResetTimer);
        handoffCopyResetTimer = setTimeout(() => {
          btn.textContent = t('copyBriefBtn');
          handoffCopyResetTimer = null;
        }, 2000);
      }
    }

    async function copyHandoffPrompt() {
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      if (!isHandoffSnapshotCurrent(cachedHandoffSnapshot)) return;
      const btn = document.getElementById('kv-handoff-prompt-btn');
      if (cachedHandoffGreeting.mode === 'custom' && handoffGreetingCustomDirty) {
        void commitHandoffGreetingCustom(cachedHandoffGreeting.custom, { fromDebounce: true });
      }
      const promptText = buildSemanticHandoffPrompt(cachedHandoffSnapshot, currentLang);
      if (!promptText) return;
      const copied = await copyTextToClipboard(promptText);
      if (btn) {
        btn.textContent = copied ? t('handoffPromptCopiedBtn') : t('copyFailedBtn');
        if (handoffPromptCopyResetTimer !== null) clearTimeout(handoffPromptCopyResetTimer);
        handoffPromptCopyResetTimer = setTimeout(() => {
          btn.textContent = t('copyPromptBtn');
          handoffPromptCopyResetTimer = null;
        }, 2000);
      }
    }

    async function copyCompactCommand() {
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      if (!isHandoffSnapshotCurrent(cachedHandoffSnapshot)) return;
      const btn = document.getElementById('kv-handoff-compact-btn');
      const cmdText = resolveCompactCommandText(cachedHandoffSnapshot, currentLang);
      if (!cmdText) return;
      const copied = await copyTextToClipboard(cmdText);
      if (btn) {
        btn.textContent = copied ? t('handoffCompactCopiedBtn') : t('copyFailedBtn');
        if (handoffCompactCopyResetTimer !== null) clearTimeout(handoffCompactCopyResetTimer);
        handoffCompactCopyResetTimer = setTimeout(() => {
          btn.textContent = t('copyCompactBtn');
          handoffCompactCopyResetTimer = null;
        }, 2000);
      }
    }

    const KV_COMPOSITION_SEGMENTS = [
      { key: 'thinking', label: 'Thinking', bgClass: 'seg-bg-thinking' },
      { key: 'fileReads', label: 'File Reads', bgClass: 'seg-bg-fileReads' },
      { key: 'toolResults', label: 'Tool Outputs', bgClass: 'seg-bg-toolResults' },
      { key: 'assistant', label: 'Assistant', bgClass: 'seg-bg-assistant' },
      { key: 'user', label: 'User', bgClass: 'seg-bg-user' },
      { key: 'toolCalls', label: 'Tool Calls', bgClass: 'seg-bg-toolCalls' },
      { key: 'media', label: 'Media', bgClass: 'seg-bg-media' }
    ];

    function fmtEstTokShort(tok) {
      const n = Number(tok);
      if (!Number.isFinite(n) || n <= 0) return '0';
      if (n >= 1000000) return `${(n / 1000000).toFixed(2)}M`;
      if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
      return String(Math.round(n));
    }

    function toFiniteNonNeg(val) {
      if (val === null || val === undefined || val === '' || typeof val === 'boolean') return null;
      const n = Number(val);
      return Number.isFinite(n) && n >= 0 ? n : null;
    }

    function renderContextComposition(comp, sub, apiContextTokens = null) {
      const rowEl = document.getElementById('kv-composition-row');
      const labelEl = document.getElementById('kv-composition-label');
      const totalEl = document.getElementById('kv-composition-total');
      const barEl = document.getElementById('kv-composition-bar');
      const legendEl = document.getElementById('kv-composition-legend');
      const subBadgeEl = document.getElementById('kv-subagent-badge');

      const rawTotal = comp ? toFiniteNonNeg(comp.totalEstTokens) : null;
      const totalEstTokens = rawTotal !== null && rawTotal > 0 ? Math.round(rawTotal) : 0;

      if (rowEl && barEl && legendEl) {
        if (totalEstTokens <= 0) {
          rowEl.classList.add('hidden');
          barEl.innerHTML = '';
          legendEl.innerHTML = '';
          if (labelEl) labelEl.textContent = t('compTitle');
          if (totalEl) totalEl.textContent = '--';
        } else {
          const activeSegs = [];
          for (const seg of KV_COMPOSITION_SEGMENTS) {
            const bucket = comp[seg.key];
            const rawEstTok = bucket ? toFiniteNonNeg(bucket.estTokens) : null;
            const estTok = rawEstTok !== null && rawEstTok > 0 ? Math.round(rawEstTok) : 0;
            if (estTok <= 0) continue;
            const exactPct = Math.max(0, Math.min(100, (estTok / totalEstTokens) * 100));
            const explicitPct = bucket ? toFiniteNonNeg(bucket.pct) : null;
            const rawPct = explicitPct !== null ? Math.min(100, explicitPct) : Number(exactPct.toFixed(1));
            const rawMediaCnt = seg.key === 'media' ? toFiniteNonNeg(bucket?.mediaCount ?? comp.mediaCount) : null;
            const mediaCnt = rawMediaCnt !== null ? Math.round(rawMediaCnt) : 0;
            activeSegs.push({
              ...seg,
              label: tSeg(seg.key, seg.label),
              estTokens: estTok,
              widthPct: exactPct,
              pct: rawPct,
              mediaCount: mediaCnt
            });
          }

          if (activeSegs.length === 0) {
            rowEl.classList.add('hidden');
            barEl.innerHTML = '';
            legendEl.innerHTML = '';
            if (labelEl) labelEl.textContent = t('compTitle');
            if (totalEl) totalEl.textContent = '--';
          } else {
            rowEl.classList.remove('hidden');
            const domSeg = KV_COMPOSITION_SEGMENTS.find((s) => s.key === comp.dominantCategory) || null;
            const rawTotalBytes = toFiniteNonNeg(comp.totalBytes);
            const safeTotalBytes = rawTotalBytes !== null ? Math.round(rawTotalBytes) : 0;
            if (labelEl) {
              labelEl.textContent = domSeg ? t('compTop', { name: tSeg(domSeg.key, domSeg.label) }) : t('compTitle');
            }
            if (totalEl) {
              const safeApiCtx = toFiniteNonNeg(apiContextTokens);
              const inferredPrefixTok =
                safeApiCtx !== null && safeApiCtx > totalEstTokens ? Math.round(safeApiCtx - totalEstTokens) : 0;
              if (inferredPrefixTok >= 1000) {
                totalEl.textContent = t('estTokWithPrefixShort', {
                  tok: fmtEstTokShort(totalEstTokens),
                  prefix: fmtEstTokShort(inferredPrefixTok)
                });
                totalEl.title = t('compTotalWithApiTip', {
                  tok: totalEstTokens.toLocaleString(),
                  bytes: safeTotalBytes.toLocaleString(),
                  api: Math.round(safeApiCtx).toLocaleString(),
                  prefix: inferredPrefixTok.toLocaleString()
                });
              } else {
                totalEl.textContent = t('estTokShort', { tok: fmtEstTokShort(totalEstTokens) });
                totalEl.title = t('compTotalTip', {
                  tok: totalEstTokens.toLocaleString(),
                  bytes: safeTotalBytes.toLocaleString()
                });
              }
            }
            barEl.innerHTML = activeSegs
              .map((s) => {
                const mediaNote = s.key === 'media' && s.mediaCount > 0 ? ` (${s.mediaCount} ${s.mediaCount === 1 ? t('itemOne') : t('itemMany')})` : '';
                const tip = escapeHtml(`${s.label}${mediaNote}: ~${s.estTokens.toLocaleString()} ${t('estTokUnit')} (${s.pct.toFixed(1)}%)`);
                return `<div class="comp-seg ${s.bgClass}" style="width:${s.widthPct.toFixed(2)}%" title="${tip}"></div>`;
              })
              .join('');
            legendEl.innerHTML = activeSegs
              .map((s) => {
                const mediaNote = s.key === 'media' && s.mediaCount > 0 ? ` (${s.mediaCount})` : '';
                const tip = escapeHtml(`${s.label}${mediaNote}: ~${s.estTokens.toLocaleString()} ${t('estTokUnit')} (${s.pct.toFixed(1)}%)`);
                const labelSafe = escapeHtml(`${s.label}${mediaNote}`);
                const pctSafe = escapeHtml(`${s.pct.toFixed(1)}%`);
                const tokSafe = escapeHtml(fmtEstTokShort(s.estTokens));
                return `<span class="comp-legend-item" title="${tip}"><span class="comp-dot ${s.bgClass}"></span><span>${labelSafe}</span><span class="mono">${pctSafe}</span><span class="muted-note mono">(${tokSafe})</span></span>`;
              })
              .join('');
          }
        }
      }

      if (subBadgeEl) {
        const subDeleg = Math.round(toFiniteNonNeg(sub?.subagentDelegations) ?? 0);
        const subTurns = Math.round(toFiniteNonNeg(sub?.subagentTurns) ?? 0);
        const priTurns = Math.round(toFiniteNonNeg(sub?.primaryTurns) ?? 0);
        const priTools = Math.round(toFiniteNonNeg(sub?.primaryToolCalls) ?? 0);
        const subTools = Math.round(toFiniteNonNeg(sub?.subagentToolCalls) ?? 0);
        const subTrafficTok = Math.round(
          toFiniteNonNeg(sub?.subagentTrafficEstTokens) ??
          toFiniteNonNeg(sub?.subagentResultEstTokens) ??
          0
        );
        const subShare = Math.min(100, toFiniteNonNeg(sub?.subagentSharePct) ?? 0);

        if (subDeleg > 0 || subTurns > 0) {
          const countPart = subDeleg > 0
            ? (subDeleg === 1 ? t('subagentCountOne') : t('subagentCountMany', { n: subDeleg }))
            : (subTurns === 1 ? t('subTurnCountOne') : t('subTurnCountMany', { n: subTurns }));
          const sharePart = subShare > 0 ? ` (${Math.round(subShare)}%)` : '';
          subBadgeEl.textContent = t('subagentsLabel', { count: countPart, share: sharePart });
          subBadgeEl.title = t('subagentTip', {
            deleg: subDeleg,
            priT: priTurns,
            subT: subTurns,
            priC: priTools,
            subC: subTools,
            tok: subTrafficTok.toLocaleString(),
            share: subShare.toFixed(1)
          });
          subBadgeEl.classList.remove('hidden');
        } else {
          subBadgeEl.textContent = '';
          subBadgeEl.title = '';
          subBadgeEl.classList.add('hidden');
        }
      }
    }

    const BORDERLANDS_PALETTES = new Set(['kairos', 'pandora', 'echo3']);
    let blHudLastConvKey = '';
    let blHudLastTokens = null;
    let blHudGhostConvKey = '';
    let blHudLastGuidanceConvKey = '';
    let blHudLastGuidanceTone = null;
    let blHudActiveHitClass = '';
    let blHudPopTimer = null;
    let blHudHitTimer = null;
    let blHudActiveFloatEl = null;
    let blHudFloatTimer = null;

    function isBorderlandsPaletteActive() {
      const domPal =
        typeof document !== 'undefined' &&
        document.documentElement &&
        typeof document.documentElement.getAttribute === 'function'
          ? String(document.documentElement.getAttribute('data-palette') || '').trim().toLowerCase()
          : '';
      if (domPal) return BORDERLANDS_PALETTES.has(domPal);
      if (typeof currentPaletteMode === 'string') {
        return BORDERLANDS_PALETTES.has(currentPaletteMode.trim().toLowerCase());
      }
      return false;
    }

    function prefersReducedMotion() {
      try {
        if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
          return Boolean(window.matchMedia('(prefers-reduced-motion: reduce)')?.matches);
        }
      } catch {}
      return false;
    }

    function isBorderlandsHudMotionActive() {
      if (!isBorderlandsPaletteActive()) return false;
      if (typeof isPopoutCompanionMode === 'function' && isPopoutCompanionMode()) return false;
      const popAttr =
        typeof document !== 'undefined' &&
        document.documentElement &&
        typeof document.documentElement.getAttribute === 'function'
          ? document.documentElement.getAttribute('data-popout')
          : null;
      if (popAttr === '1') return false;
      if (prefersReducedMotion()) return false;
      return true;
    }

    function resolveBorderlandsHudConvKey(kv = cachedKv) {
      const explicit =
        (kv && (kv.resolvedConversationId || kv.conversationId || kv.ttlKeepalive?.conversationId)) || '';
      if (typeof explicit === 'string' && explicit.trim()) return explicit.trim();
      const active = typeof getActiveConversationId === 'function' ? getActiveConversationId() : '';
      if (typeof active === 'string' && active.trim()) return active.trim();
      if (typeof cachedConvId === 'string' && cachedConvId.trim()) return cachedConvId.trim();
      return '__default__';
    }

    function removeBorderlandsFloatNode(node) {
      if (!node) return;
      try {
        if (typeof node.remove === 'function') {
          node.remove();
        } else if (node.parentNode && typeof node.parentNode.removeChild === 'function') {
          node.parentNode.removeChild(node);
        }
      } catch {}
    }

    function clearBorderlandsHudEffects() {
      if (blHudPopTimer !== null) {
        clearTimeout(blHudPopTimer);
        blHudPopTimer = null;
      }
      if (blHudHitTimer !== null) {
        clearTimeout(blHudHitTimer);
        blHudHitTimer = null;
      }
      if (blHudFloatTimer !== null) {
        clearTimeout(blHudFloatTimer);
        blHudFloatTimer = null;
      }
      if (blHudActiveFloatEl) {
        removeBorderlandsFloatNode(blHudActiveFloatEl);
        blHudActiveFloatEl = null;
      }
      blHudActiveHitClass = '';
      if (typeof document !== 'undefined' && typeof document.getElementById === 'function') {
        const ctxEl = document.getElementById('kv-ctx-tokens');
        if (ctxEl && ctxEl.classList) ctxEl.classList.remove('bl-pop');
        const barEl = document.getElementById('kv-guidance-bar');
        if (barEl && barEl.classList) barEl.classList.remove('bl-hit-nudge', 'bl-hit-shake');
      }
    }

    function resetBorderlandsHudMotionState() {
      clearBorderlandsHudEffects();
      blHudLastConvKey = '';
      blHudLastTokens = null;
      blHudGhostConvKey = '';
      blHudLastGuidanceConvKey = '';
      blHudLastGuidanceTone = null;
    }

    function formatBorderlandsTokenDelta(delta) {
      const absK = Math.abs(delta) / 1000;
      const numStr = absK >= 100 ? String(Math.round(absK)) : absK.toFixed(1).replace(/\.0$/, '');
      return delta < 0 ? `\u2212${numStr}k` : `+${numStr}k`;
    }

    function triggerBorderlandsTokenPopAndFloat(ctxEl, delta, watermark) {
      if (!ctxEl || !isBorderlandsHudMotionActive()) return;
      if (ctxEl.classList) {
        ctxEl.classList.remove('bl-pop');
        if (typeof ctxEl.offsetWidth === 'number') {
          void ctxEl.offsetWidth;
        }
        ctxEl.classList.add('bl-pop');
        if (blHudPopTimer !== null) clearTimeout(blHudPopTimer);
        const clearPop = () => {
          if (ctxEl.classList) ctxEl.classList.remove('bl-pop');
          if (blHudPopTimer !== null) {
            clearTimeout(blHudPopTimer);
            blHudPopTimer = null;
          }
        };
        if (typeof ctxEl.addEventListener === 'function') {
          ctxEl.addEventListener('animationend', clearPop, { once: true });
        }
        blHudPopTimer = setTimeout(clearPop, 500);
      }

      if (typeof document === 'undefined' || typeof document.createElement !== 'function') return;
      const host =
        ctxEl.parentElement ||
        (typeof document.querySelector === 'function' ? document.querySelector('.ctx-hero-main') : null);
      if (!host || typeof host.appendChild !== 'function') return;

      if (blHudFloatTimer !== null) {
        clearTimeout(blHudFloatTimer);
        blHudFloatTimer = null;
      }
      if (blHudActiveFloatEl) {
        removeBorderlandsFloatNode(blHudActiveFloatEl);
        blHudActiveFloatEl = null;
      }

      const span = document.createElement('span');
      const variant = delta < 0 ? ' is-heal' : watermark === 'critical' ? ' is-crit' : '';
      span.className = `bl-float-num${variant}`;
      span.textContent = formatBorderlandsTokenDelta(delta);
      if (typeof span.setAttribute === 'function') {
        span.setAttribute('aria-hidden', 'true');
      }
      host.appendChild(span);
      blHudActiveFloatEl = span;

      const cleanupFloat = () => {
        removeBorderlandsFloatNode(span);
        if (blHudActiveFloatEl === span) {
          blHudActiveFloatEl = null;
        }
        if (blHudFloatTimer !== null) {
          clearTimeout(blHudFloatTimer);
          blHudFloatTimer = null;
        }
      };
      if (typeof span.addEventListener === 'function') {
        span.addEventListener('animationend', cleanupFloat, { once: true });
      }
      blHudFloatTimer = setTimeout(cleanupFloat, 1300);
    }

    function triggerBorderlandsGuidanceHit(barEl, hitClass) {
      if (!barEl || !hitClass || !barEl.classList || !isBorderlandsHudMotionActive()) return;
      barEl.classList.remove('bl-hit-nudge', 'bl-hit-shake');
      if (typeof barEl.offsetWidth === 'number') {
        void barEl.offsetWidth;
      }
      barEl.classList.add(hitClass);
      blHudActiveHitClass = hitClass;
      if (blHudHitTimer !== null) clearTimeout(blHudHitTimer);
      const clearHit = () => {
        if (barEl.classList) barEl.classList.remove('bl-hit-nudge', 'bl-hit-shake');
        if (blHudActiveHitClass === hitClass) blHudActiveHitClass = '';
        if (blHudHitTimer !== null) {
          clearTimeout(blHudHitTimer);
          blHudHitTimer = null;
        }
      };
      if (typeof barEl.addEventListener === 'function') {
        barEl.addEventListener('animationend', clearHit, { once: true });
      }
      blHudHitTimer = setTimeout(clearHit, 560);
    }

    function renderSynthesizedContextSummary({ preserveCtxWhenMissing = false } = {}) {
      const boxEl = document.getElementById('ctx-overview-box');
      const pctEl = document.getElementById('kv-ctx-pct');
      const barFillEl = document.getElementById('kv-ctx-bar-fill');
      const barGhostEl = document.getElementById('kv-ctx-bar-ghost');
      const synthEl = document.getElementById('kv-ctx-synth-note');
      const savedSumEl = document.getElementById('kv-saved-summary');
      const savedSubEl = document.getElementById('kv-saved-sub');

      const totalRaw = Number(cachedStats?.totalRawBytes || 0);
      const totalRet = Number(cachedStats?.totalReturnedBytes || 0);
      const keptOut = Number(
        cachedStats?.keptOutBytes !== undefined ? cachedStats.keptOutBytes : Math.max(0, totalRaw - totalRet)
      );
      const rawRate = totalRaw > 0 ? (keptOut / totalRaw) * 100 : Number(cachedStats?.savingsPercent || 0);
      const safeRate = Number.isFinite(rawRate) && rawRate > 0 ? rawRate : 0;
      const rateStr = `${safeRate.toFixed(1)}%`;
      const tokensPreserved = Math.max(
        0,
        Math.round(
          Number(cachedStats?.tokensKeptOut !== undefined ? cachedStats.tokensKeptOut : Math.round(keptOut / 4)) || 0
        )
      );

      if (savedSumEl) {
        savedSumEl.innerText = `~${tokensPreserved.toLocaleString()} tok`;
      }
      if (savedSubEl) {
        savedSubEl.innerText = t('guardSavedSub', { rate: rateStr });
      }
      if (preserveCtxWhenMissing && !cachedKv) {
        renderKvCacheHealth();
        return;
      }

      const hasKv = Boolean(cachedKv && cachedKv.transcriptFound && cachedKv.turnsWithUsage);
      const curTok = hasKv ? Math.max(0, Number(cachedKv.currentContextTokens || 0)) : 0;
      const winTok =
        hasKv && Number(cachedKv.modelProfile?.windowTokens) > 0
          ? Number(cachedKv.modelProfile.windowTokens)
          : 200000;
      const pctVal = hasKv && winTok > 0 ? Math.max(0, Math.min(100, (curTok / winTok) * 100)) : 0;
      const pctStr = pctVal.toFixed(1);
      const wm = hasKv ? String(cachedKv.watermark || 'ok') : 'ok';

      if (boxEl) {
        boxEl.className =
          wm === 'critical'
            ? 'ctx-overview-box is-critical'
            : wm === 'warn'
              ? 'ctx-overview-box is-warn'
              : 'ctx-overview-box is-ok';
      }
      if (pctEl) {
        pctEl.textContent = hasKv ? `${pctStr}%` : '0%';
        pctEl.className =
          wm === 'critical'
            ? 'ctx-hero-pct is-critical'
            : wm === 'warn'
              ? 'ctx-hero-pct is-warn'
              : 'ctx-hero-pct';
      }
      if (barFillEl) {
        barFillEl.style.width = `${pctStr}%`;
        barFillEl.className =
          wm === 'critical'
            ? 'ctx-usage-fill is-critical'
            : wm === 'warn'
              ? 'ctx-usage-fill is-warn'
              : 'ctx-usage-fill';
      }
      if (barGhostEl) {
        if (isBorderlandsHudMotionActive()) {
          const ghostWidth = `${pctStr}%`;
          if (!hasKv) {
            if (barGhostEl.classList) barGhostEl.classList.add('is-snap');
            barGhostEl.style.width = '0%';
            if (typeof barGhostEl.offsetWidth === 'number') void barGhostEl.offsetWidth;
            if (barGhostEl.classList) barGhostEl.classList.remove('is-snap');
            blHudGhostConvKey = '';
          } else {
            const convKey = resolveBorderlandsHudConvKey(cachedKv);
            if (blHudGhostConvKey !== convKey) {
              if (barGhostEl.classList) barGhostEl.classList.add('is-snap');
              barGhostEl.style.width = ghostWidth;
              if (typeof barGhostEl.offsetWidth === 'number') void barGhostEl.offsetWidth;
              if (barGhostEl.classList) barGhostEl.classList.remove('is-snap');
              blHudGhostConvKey = convKey;
            } else if (barGhostEl.style.width !== ghostWidth) {
              if (barGhostEl.classList) barGhostEl.classList.remove('is-snap');
              barGhostEl.style.width = ghostWidth;
            }
          }
        } else {
          blHudGhostConvKey = '';
        }
      }
      if (synthEl) {
        const nextBase = hasKv
          ? t('ctxSynthActive', { pct: pctStr, tok: tokensPreserved.toLocaleString(), rate: rateStr })
          : t('ctxSynthIdle', { tok: tokensPreserved.toLocaleString(), rate: rateStr });
        synthEl.textContent = nextBase;
        if (synthEl.dataset) {
          delete synthEl.dataset.kvBaseText;
        }
      }
      renderKvCacheHealth();
    }

    function resetPanelGuidanceState() {
      cachedKv = null;
      cachedResume = null;
      errorViewerOpen = false;
      currentGuidanceErrorDetail = null;
      currentGuidanceErrorIsPrevious = false;
      resetBorderlandsHudMotionState();
      if (guidanceHandoffCopyResetTimer !== null) {
        clearTimeout(guidanceHandoffCopyResetTimer);
        guidanceHandoffCopyResetTimer = null;
      }
      renderPanelGuidance(null, null);
    }

    function stripCheckDurationSuffixClient(raw) {
      const collapsed = String(raw || '').replace(/\s+/g, ' ').trim();
      if (!collapsed) return '';
      return collapsed.replace(/\s+\(\d+(?:\.\d+)?\s*(?:ms|s)\)$/i, '').trim();
    }

    function formatPassedCheckDisplayName(rec) {
      if (!rec || typeof rec !== 'object') return '';
      if (Array.isArray(rec.batchNames) && rec.batchNames.length > 1) {
        const cleanBatch = rec.batchNames
          .map((n) => stripCheckDurationSuffixClient(n))
          .filter((n) => n && !/^(?:check|checks|verify|run_checks)$/i.test(n));
        if (cleanBatch.length > 0) {
          const sep = currentLang === 'zh' ? '、' : ', ';
          const shown = cleanBatch.slice(0, 3).join(sep);
          const label = cleanBatch.length > 3 ? `${shown} +${cleanBatch.length - 3}` : shown;
          return label.length > 64 ? `${label.slice(0, 61)}...` : label;
        }
      }
      const raw = stripCheckDurationSuffixClient(rec.name || rec.command || '');
      if (!raw || /^(?:check|checks|verify|run_checks)$/i.test(raw)) return '';
      return raw.length > 64 ? `${raw.slice(0, 61)}...` : raw;
    }

    function buildCheckpointCheckFallback(resumeData) {
      const cp = resumeData && typeof resumeData === 'object' ? resumeData.sessionCheckpoint : null;
      if (!cp || typeof cp !== 'object') return null;
      const items = [];
      const preservedFailures = [];
      const pushPreservedFailure = (fallbackKind, pf) => {
        if (!pf || typeof pf !== 'object') return;
        const pfKind = pf.kind || fallbackKind || 'test';
        const pfTs = pf.at ? Date.parse(pf.at) : 0;
        const pfSummary = String(pf.summary || '');
        const pfExcerpt = String(pf.failureExcerpt || '');
        const pfMissing = Boolean(pf.missingDetails);
        preservedFailures.push({
          outcome: 'fail',
          kind: pfKind,
          checkKey: pf.checkKey || '',
          name: pfMissing && !pf.command ? (pfSummary || 'run_checks') : (stripCheckDurationSuffixClient(pf.name || '') || pf.command || (pfKind === 'build' ? 'build' : 'test')),
          command: pf.command || '',
          exitCode: pfMissing ? null : (pf.exitCode ?? 1),
          firstErrorLine: pf.firstErrorLine || '',
          errorExcerpt: pfExcerpt || (pfMissing ? '' : pfSummary),
          missingDetails: pfMissing,
          missingFailureCount: pfMissing ? Math.max(1, Number(pf.missingFailureCount || 1)) : 0,
          summaryHeader: pfSummary,
          files: [],
          at: pf.at || null,
          _ts: Number.isFinite(pfTs) ? pfTs : 0
        });
      };
      const pushSlot = (kind, slot) => {
        if (!slot || typeof slot !== 'object') return;
        const ts = slot.at ? Date.parse(slot.at) : 0;
        const summaryStr = String(slot.summary || '');
        const excerptStr = String(slot.failureExcerpt || '');
        const hasExplicitTimeout = slot.outcome === 'timeout' || slot.timedOut === true;
        const hasLegacyTimeout =
          !slot.ok &&
          !slot.outcome &&
          (/(?:Verify \[TIMEOUT\b|\(timed out\)|## \[TIMEOUT\b)/i.test(summaryStr) ||
            (/^\s*(?:TIMED OUT|Command timed out\b)/i.test(excerptStr) &&
              !/\b(?:AssertionError|TypeError|ReferenceError|SyntaxError|error\s+TS\d+|FAIL\b)/i.test(excerptStr)));
        const isTimeout = Boolean(hasExplicitTimeout || hasLegacyTimeout);
        const outcome = slot.ok ? 'pass' : isTimeout ? 'timeout' : 'fail';
        let missingDetails = Boolean(slot.missingDetails);
        let missingFailureCount = Math.max(0, Number(slot.missingFailureCount || 0));
        if (outcome === 'fail' && !excerptStr && !missingDetails) {
          const sumFailMatch = summaryStr.match(/^Checks:\s*\d+\/\d+\s+passed,\s*(\d+)\s+failed/i);
          if (sumFailMatch && Number(sumFailMatch[1]) > 0) {
            missingDetails = true;
            missingFailureCount = Number(sumFailMatch[1]);
          }
        }
        items.push({
          outcome,
          kind,
          checkKey: slot.checkKey || '',
          name: missingDetails && !slot.command ? (summaryStr || 'run_checks') : (slot.command || (kind === 'build' ? 'build' : 'test')),
          command: slot.command || '',
          ...(Array.isArray(slot.batchNames) && slot.batchNames.length > 0 ? { batchNames: slot.batchNames.slice(0, 4) } : {}),
          exitCode: outcome === 'timeout' ? (slot.exitCode === 124 ? 124 : null) : (slot.exitCode ?? (slot.ok ? 0 : 1)),
          firstErrorLine: outcome === 'fail' ? (slot.firstErrorLine || '') : '',
          errorExcerpt: outcome === 'fail' ? (excerptStr || (missingDetails ? '' : summaryStr)) : '',
          missingDetails: outcome === 'fail' ? missingDetails : false,
          missingFailureCount: outcome === 'fail' && missingDetails ? Math.max(1, missingFailureCount || 1) : 0,
          summaryHeader: summaryStr,
          files: [],
          at: slot.at || null,
          _ts: Number.isFinite(ts) ? ts : 0
        });
        if (Array.isArray(slot.unresolvedFailures) && slot.unresolvedFailures.length > 0) {
          for (const pf of slot.unresolvedFailures) {
            pushPreservedFailure(kind, pf);
          }
        } else if (outcome === 'timeout' && slot.previousFailure && typeof slot.previousFailure === 'object') {
          pushPreservedFailure(kind, slot.previousFailure);
        }
      };
      pushSlot('test', cp.lastTest);
      pushSlot('build', cp.lastBuild);
      if (items.length === 0) return null;
      items.sort((a, b) => b._ts - a._ts);
      const rawFailures = [...preservedFailures, ...items.filter((item) => item.outcome === 'fail')].sort(
        (a, b) => b._ts - a._ts
      );
      const seenFailKeys = new Set();
      const unresolvedFailures = [];
      for (const f of rawFailures) {
        const dedup = f.checkKey || `${f.kind}:${f.command || f.name}:${f.missingDetails ? 'm' : 'r'}`;
        if (seenFailKeys.has(dedup)) continue;
        seenFailKeys.add(dedup);
        unresolvedFailures.push(f);
      }
      return {
        latestCheck: items[0],
        latestRealFailure: unresolvedFailures[0] || null,
        unresolvedFailures,
        hasConfirmedResult: true
      };
    }

    function resolvePanelGuidanceState(kvInput = cachedKv, resumeInput = cachedResume) {
      const kv = kvInput && typeof kvInput === 'object' ? kvInput : null;
      const hasTx = Boolean(kv && kv.transcriptFound && kv.turnsWithUsage);
      const isConvScope = currentScope === 'conversation';
      const isConfirmed = isCurrentConversationConfirmed();

      let checkStatus =
        isConvScope && kv?.checkStatus && typeof kv.checkStatus === 'object'
          ? kv.checkStatus
          : null;
      const cpFallback = isConvScope && isConfirmed ? buildCheckpointCheckFallback(resumeInput) : null;
      if ((!checkStatus || !checkStatus.hasConfirmedResult) && cpFallback) {
        checkStatus = cpFallback;
      }

      const latestCheck = checkStatus?.latestCheck || null;
      let unresolvedFailures = Array.isArray(checkStatus?.unresolvedFailures)
        ? checkStatus.unresolvedFailures.filter(Boolean)
        : [];
      let latestRealFailure = checkStatus?.latestRealFailure || unresolvedFailures[0] || null;

      if (latestRealFailure && !latestRealFailure.errorExcerpt && cpFallback?.latestRealFailure?.errorExcerpt) {
        latestRealFailure = {
          ...latestRealFailure,
          errorExcerpt: cpFallback.latestRealFailure.errorExcerpt,
          firstErrorLine: latestRealFailure.firstErrorLine || cpFallback.latestRealFailure.firstErrorLine || ''
        };
      }

      const lw = kv?.loopWatch || null;
      const oscCount = Number(lw?.editFailOscillations || 0);
      const oscFile =
        (Array.isArray(lw?.oscillatingFiles) && lw.oscillatingFiles[0]) ||
        (Array.isArray(latestRealFailure?.files) && latestRealFailure.files[0]) ||
        '';
      const isCritical = Boolean(hasTx && kv.watermark === 'critical');

      // Priority 1: Context critical watermark always wins
      if (isCritical) {
        const failDetail = latestRealFailure || (latestCheck?.outcome === 'fail' ? latestCheck : null);
        return {
          kind: kv.compactAdvice === 'handoff_fresh_window' ? 'fresh_window' : 'critical',
          tone: 'is-danger',
          text: kv.compactAdvice === 'handoff_fresh_window' ? t('guidanceFreshWindow') : t('guidanceCritical'),
          showHandoffBtn: true,
          errorDetail: failDetail,
          errorIsPrevious: Boolean(failDetail && latestCheck?.outcome === 'timeout')
        };
      }

      // Priority 2: Latest check only timed out
      if (latestCheck && latestCheck.outcome === 'timeout') {
        return {
          kind: 'timeout',
          tone: 'is-warn',
          text: t('guidanceTimeout'),
          showHandoffBtn: false,
          errorDetail: latestRealFailure,
          errorIsPrevious: true
        };
      }

      // Priority 3: Same file edited >= 2 rounds with real failures, or any unresolved real failure
      const hasRealFailure = Boolean(
        oscCount >= 2 ||
          (latestCheck && latestCheck.outcome === 'fail') ||
          unresolvedFailures.length > 0
      );
      if (hasRealFailure) {
        const failDetail =
          latestRealFailure ||
          (latestCheck?.outcome === 'fail' ? latestCheck : null) || {
            name: oscFile || 'check',
            command: '',
            exitCode: 1,
            firstErrorLine: '',
            errorExcerpt: '',
            files: oscFile ? [oscFile] : []
          };
        const isMissingDetailsFailure = Boolean(
          failDetail.missingDetails && !failDetail.errorExcerpt && !failDetail.firstErrorLine
        );
        let text = '';
        if (isMissingDetailsFailure) {
          const missCount = Math.max(1, Number(failDetail.missingFailureCount || unresolvedFailures.length || 1));
          if (latestCheck && latestCheck.outcome === 'pass') {
            text = t('guidanceFailPrevBatchMissingDetails');
          } else {
            text =
              missCount === 1
                ? t('guidanceFailMissingDetailsOne')
                : t('guidanceFailMissingDetailsMany', { n: missCount });
          }
        } else if (oscCount >= 2) {
          if (oscCount === 2) {
            text = oscFile
              ? t('guidanceFailTwoRoundsFile', { file: oscFile })
              : t('guidanceFailTwoRounds');
          } else {
            text = oscFile
              ? t('guidanceFailManyRoundsFile', { file: oscFile, n: oscCount })
              : t('guidanceFailManyRounds', { n: oscCount });
          }
        } else {
          const checkName = stripCheckDurationSuffixClient(latestRealFailure?.name || latestCheck?.name || '');
          if (latestCheck && latestCheck.outcome === 'pass' && checkName) {
            text = t('guidanceFailUnresolvedCheck', { name: checkName });
          } else {
            text = checkName
              ? t('guidanceFailSingleCheck', { name: checkName })
              : t('guidanceFailSingle');
          }
        }
        return {
          kind: 'fail',
          tone: 'is-danger',
          text,
          showHandoffBtn: false,
          errorDetail: failDetail,
          errorIsPrevious: false
        };
      }

      // Priority 3.5: Warn/Ok watermark fresh-window or high-reasoning purify guidance (never masks active check failures)
      if (hasTx && (kv.watermark === 'warn' || kv.watermark === 'ok')) {
        if (kv.compactAdvice === 'handoff_fresh_window') {
          return {
            kind: 'fresh_window',
            tone: 'is-danger',
            text: t('guidanceFreshWindow'),
            showHandoffBtn: true,
            errorDetail: null,
            errorIsPrevious: false
          };
        }
        if (kv.compactAdvice === 'high_reasoning_purify') {
          return {
            kind: 'purify',
            tone: 'is-warn',
            text: t('guidancePurify'),
            showHandoffBtn: true,
            errorDetail: null,
            errorIsPrevious: false
          };
        }
      }

      // Priority 4: Latest related check passed (and no unresolved failures)
      if (latestCheck && latestCheck.outcome === 'pass') {
        const passedName = formatPassedCheckDisplayName(latestCheck);
        return {
          kind: 'pass',
          tone: 'is-ok',
          text: passedName ? t('guidancePassNamed', { name: passedName }) : t('guidancePass'),
          showHandoffBtn: false,
          errorDetail: null,
          errorIsPrevious: false
        };
      }

      // Priority 5: No confirmed check result in current session
      return {
        kind: 'none',
        tone: 'is-neutral',
        text: t('guidanceNoCheck'),
        showHandoffBtn: false,
        errorDetail: null,
        errorIsPrevious: false
      };
    }

    function renderErrorViewer() {
      const viewerEl = document.getElementById('kv-error-viewer');
      const badgeEl = document.getElementById('kv-error-badge');
      const nameEl = document.getElementById('kv-error-check-name');
      const metaEl = document.getElementById('kv-error-meta');
      const preEl = document.getElementById('kv-error-excerpt');
      const errBtn = document.getElementById('kv-guidance-error-btn');

      const detail = currentGuidanceErrorDetail;
      if (!detail) {
        errorViewerOpen = false;
        if (viewerEl) viewerEl.classList.add('hidden');
        if (nameEl) { nameEl.textContent = '--'; nameEl.title = ''; }
        if (metaEl) { metaEl.textContent = ''; metaEl.classList.add('hidden'); }
        if (preEl) preEl.textContent = '';
        if (errBtn) {
          errBtn.classList.add('hidden');
          errBtn.textContent = t('guidanceViewErrorBtn');
        }
        return;
      }

      if (errBtn) {
        errBtn.classList.remove('hidden');
        errBtn.textContent = errorViewerOpen ? t('guidanceHideErrorBtn') : t('guidanceViewErrorBtn');
      }
      if (!viewerEl) return;
      if (!errorViewerOpen) {
        viewerEl.classList.add('hidden');
        return;
      }

      if (badgeEl) {
        badgeEl.className = currentGuidanceErrorIsPrevious ? 'meta-tag is-warn' : 'meta-tag is-danger';
        badgeEl.textContent = currentGuidanceErrorIsPrevious ? t('errorBadgePrevious') : t('errorBadgeLatest');
      }
      if (nameEl) {
        nameEl.textContent = detail.name || detail.summaryHeader || detail.command || 'check';
        nameEl.title = detail.command || detail.summaryHeader || detail.name || '';
      }
      if (metaEl) {
        const metaParts = [];
        if (typeof detail.exitCode === 'number' && Number.isFinite(detail.exitCode)) {
          metaParts.push(t('errorMetaExit', { code: detail.exitCode }));
        }
        if (Array.isArray(detail.files) && detail.files.length > 0) {
          metaParts.push(t('errorMetaFile', { file: detail.files.join(', ') }));
        }
        if (metaParts.length > 0) {
          metaEl.textContent = metaParts.join(' · ');
          metaEl.classList.remove('hidden');
        } else {
          metaEl.textContent = '';
          metaEl.classList.add('hidden');
        }
      }
      if (preEl) {
        const excerpt =
          (typeof detail.errorExcerpt === 'string' && detail.errorExcerpt.trim()) ||
          (typeof detail.firstErrorLine === 'string' && detail.firstErrorLine.trim()) ||
          '';
        preEl.textContent =
          excerpt ||
          (detail.missingDetails
            ? t('errorViewerMissingDetails', { n: Math.max(1, Number(detail.missingFailureCount || 1)) })
            : typeof detail.exitCode === 'number' && Number.isFinite(detail.exitCode)
              ? t('errorViewerNoExcerpt', { code: detail.exitCode })
              : t('errorViewerNoExcerptNoCode'));
      }
      viewerEl.classList.remove('hidden');
    }

    function toggleErrorViewer(forceState) {
      if (!currentGuidanceErrorDetail) {
        errorViewerOpen = false;
        renderErrorViewer();
        return;
      }
      errorViewerOpen = typeof forceState === 'boolean' ? forceState : !errorViewerOpen;
      renderErrorViewer();
    }

    function renderPanelGuidance(kvOverride = cachedKv, resumeOverride = cachedResume) {
      const state = resolvePanelGuidanceState(kvOverride, resumeOverride);
      const barEl = document.getElementById('kv-guidance-bar');
      const textEl = document.getElementById('kv-guidance-text');
      const actionsEl = document.getElementById('kv-guidance-actions');
      const errBtn = document.getElementById('kv-guidance-error-btn');
      const handoffBtn = document.getElementById('kv-guidance-handoff-btn');

      currentGuidanceErrorDetail = state.errorDetail || null;
      currentGuidanceErrorIsPrevious = Boolean(state.errorIsPrevious);
      if (!currentGuidanceErrorDetail) {
        errorViewerOpen = false;
      }

      if (barEl) {
        const motionActive = isBorderlandsHudMotionActive();
        const hasPayload = Boolean(kvOverride || resumeOverride);
        const convKey = hasPayload ? resolveBorderlandsHudConvKey(kvOverride) : '';
        let nextHitClass = '';
        if (!motionActive) {
          blHudLastGuidanceConvKey = '';
          blHudLastGuidanceTone = null;
          blHudActiveHitClass = '';
          if (blHudHitTimer !== null) {
            clearTimeout(blHudHitTimer);
            blHudHitTimer = null;
          }
        } else if (!hasPayload) {
          blHudLastGuidanceConvKey = '';
          blHudLastGuidanceTone = null;
          blHudActiveHitClass = '';
          if (blHudHitTimer !== null) {
            clearTimeout(blHudHitTimer);
            blHudHitTimer = null;
          }
        } else if (blHudLastGuidanceConvKey !== convKey || blHudLastGuidanceTone === null) {
          blHudLastGuidanceConvKey = convKey;
          blHudLastGuidanceTone = state.tone;
          blHudActiveHitClass = '';
          if (blHudHitTimer !== null) {
            clearTimeout(blHudHitTimer);
            blHudHitTimer = null;
          }
        } else if (blHudLastGuidanceTone !== state.tone) {
          blHudLastGuidanceTone = state.tone;
          if (state.tone === 'is-warn') {
            nextHitClass = 'bl-hit-nudge';
          } else if (state.tone === 'is-danger') {
            nextHitClass = 'bl-hit-shake';
          } else {
            blHudActiveHitClass = '';
            if (blHudHitTimer !== null) {
              clearTimeout(blHudHitTimer);
              blHudHitTimer = null;
            }
          }
        }
        const preserveHit =
          !nextHitClass &&
          motionActive &&
          blHudHitTimer !== null &&
          blHudActiveHitClass &&
          (state.tone === 'is-warn' || state.tone === 'is-danger');
        barEl.className = preserveHit ? `guidance-bar ${state.tone} ${blHudActiveHitClass}` : `guidance-bar ${state.tone}`;
        if (barEl.dataset) barEl.dataset.guidanceKind = state.kind;
        if (nextHitClass) {
          triggerBorderlandsGuidanceHit(barEl, nextHitClass);
        }
      }
      if (textEl) {
        textEl.textContent = state.text;
      }
      const hasErrBtn = Boolean(currentGuidanceErrorDetail);
      const hasHandoffBtn = Boolean(state.showHandoffBtn);
      if (actionsEl) {
        if (hasErrBtn || hasHandoffBtn) actionsEl.classList.remove('hidden');
        else actionsEl.classList.add('hidden');
      }
      if (errBtn) {
        if (hasErrBtn) errBtn.classList.remove('hidden');
        else errBtn.classList.add('hidden');
      }
      if (handoffBtn) {
        if (hasHandoffBtn) {
          handoffBtn.classList.remove('hidden');
          if (guidanceHandoffCopyResetTimer === null) {
            handoffBtn.textContent = t('guidanceCopyHandoffBtn');
          }
        } else {
          handoffBtn.classList.add('hidden');
        }
      }
      renderErrorViewer();
      return state;
    }

    async function copyGuidanceHandoffBrief() {
      syncNativeHostConversation({ reloadIfOpen: false });
      const reqHostEpoch = hostSwitchEpoch;
      const reqScope = currentScope;
      const reqConfirmedConv = getConfirmedConversationId();
      const btn = document.getElementById('kv-guidance-handoff-btn');

      if (!isHandoffSnapshotCurrent(cachedHandoffSnapshot)) {
        await loadHandoffBrief({ forceRefresh: false });
      }
      syncNativeHostConversation({ reloadIfOpen: false });
      if (
        hostSwitchEpoch !== reqHostEpoch ||
        currentScope !== reqScope ||
        getConfirmedConversationId() !== reqConfirmedConv ||
        !isHandoffSnapshotCurrent(cachedHandoffSnapshot)
      ) {
        return { ok: false, markdown: '' };
      }
      const text = cachedHandoffSnapshot?.markdown || '';
      if (!text) return { ok: false, markdown: '' };
      const copied = await copyTextToClipboard(text);
      if (btn) {
        btn.textContent = copied ? t('copiedBtn') : t('copyFailedBtn');
        if (guidanceHandoffCopyResetTimer !== null) clearTimeout(guidanceHandoffCopyResetTimer);
        guidanceHandoffCopyResetTimer = setTimeout(() => {
          btn.textContent = t('guidanceCopyHandoffBtn');
          guidanceHandoffCopyResetTimer = null;
        }, 2000);
      }
      return {
        ok: copied,
        markdown: text,
        conversationId: cachedHandoffSnapshot?.conversationId || ''
      };
    }

    function renderKvCacheCard(kv, { skipKeepaliveControls = false } = {}) {
      if (!kv) return;
      cachedKv = kv;
      const hitEl = document.getElementById('kv-hit-rate');
      const ctxEl = document.getElementById('kv-ctx-tokens');
      const bustEl = document.getElementById('kv-bust-count');
      const wasteEl = document.getElementById('kv-wasted-tokens');
      const wmEl = document.getElementById('kv-watermark-badge');
      const tempEl = document.getElementById('kv-temp-badge');
      const ttlEl = document.getElementById('kv-ttl-badge');
      const modelEl = document.getElementById('kv-model-badge');
      const savingsEl = document.getElementById('kv-cost-savings');
      const loopBadgeEl = document.getElementById('kv-loop-badge');
      const loopRowEl = document.getElementById('kv-loop-row');
      const turnsRowEl = document.getElementById('kv-turns-chart-row');
      const turnsLabelEl = document.getElementById('kv-turns-chart-label');
      const turnsBarsEl = document.getElementById('kv-turns-bars');
      const deltasRowEl = document.getElementById('kv-top-deltas-row');
      const causesEl = document.getElementById('kv-bust-causes');
      const idleRow = document.getElementById('kv-idle-wakeups');
      if (idleRow) {
        const blocked = Number(kv.idleWakeupProtection?.idleWakeupBlockedCount) || 0;
        const fallback = Number(kv.idleWakeupProtection?.idleWakeupSpinFallbackCount) || 0;
        const charged = Number(kv.hostIdleWakeups?.count) || 0;
        const observed = Number(kv.idleWakeupProtection?.idleWakeupObservedCount) || 0;
        if (blocked || fallback || charged || observed) idleRow.classList.remove('hidden');
        else idleRow.classList.add('hidden');
        idleRow.textContent = t('idleWakeupSummary', { blocked, fallback, charged, observed });
      }

      if (kv.ttlDesktopNotifyEnabled !== undefined) {
        updateFeaturePill('kv-ttl-notify-btn', t('kvTtlNotifyLabel'), kv.ttlDesktopNotifyEnabled === true);
      }
      if (!skipKeepaliveControls) {
        if (
          kv.globalTtlKeepaliveMaxCount !== undefined ||
          kv.ttlKeepalive?.globalMaxCount !== undefined ||
          kv.globalTtlKeepaliveMinContextPct !== undefined ||
          kv.ttlKeepalive?.minContextPct !== undefined ||
          kv.globalTtlKeepaliveIntervalSec !== undefined ||
          kv.ttlKeepalive?.globalIntervalSec !== undefined
        ) {
          syncGlobalKeepaliveFromPayload(
            kv.globalTtlKeepaliveMaxCount ?? kv.ttlKeepalive?.globalMaxCount,
            kv.fallbackTtlKeepaliveMaxCount ?? kv.ttlKeepalive?.fallbackMaxCount,
            kv.globalTtlKeepaliveMinContextPct ?? kv.ttlKeepalive?.minContextPct,
            kv.globalTtlKeepaliveIntervalSec ?? kv.ttlKeepalive?.globalIntervalSec,
            { fromServer: true }
          );
        }
        if (kv.ttlKeepalive) {
          if (shouldAcceptKeepalivePayload(kv.ttlKeepalive)) {
            if (cachedWatchdog) {
              cachedWatchdog.ttlKeepalive = kv.ttlKeepalive;
            }
            renderKeepaliveControls(kv.ttlKeepalive);
          } else if (window.sidecar && !getActiveConversationId()) {
            renderKeepaliveControls(unboundKeepaliveState);
          }
        }
        renderKeepaliveMinContextControls(
          inFlightMinCtxActionCount > 0
            ? cachedGlobalKeepalive.minContextPct
            : (kv.globalTtlKeepaliveMinContextPct ?? kv.ttlKeepalive?.minContextPct),
          kv.modelProfile?.windowTokens ?? kv.ttlKeepalive?.windowTokens
        );
      }

      if (!kv.transcriptFound || !kv.turnsWithUsage) {
        blHudLastTokens = null;
        blHudLastConvKey = '';
        blHudGhostConvKey = '';
        if (hitEl) { hitEl.innerText = '--%'; hitEl.title = ''; }
        if (ctxEl) { ctxEl.innerText = '0 tok'; ctxEl.title = ''; }
        if (bustEl) bustEl.innerText = '0';
        if (wasteEl) { wasteEl.innerText = '0'; wasteEl.title = ''; }
        if (wmEl) {
          wmEl.className = 'meta-tag is-ok';
          wmEl.innerText = t('wmOk');
          wmEl.title = '';
        }
        if (tempEl) {
          tempEl.className = 'meta-tag';
          tempEl.innerText = t('tempCold');
        }
        if (ttlEl) {
          ttlEl.className = 'meta-tag';
          ttlEl.innerText = 'TTL: --';
          ttlEl.title = '';
        }
        if (modelEl) modelEl.classList.add('hidden');
        if (savingsEl) { savingsEl.classList.add('hidden'); savingsEl.title = ''; }
        if (loopBadgeEl) loopBadgeEl.classList.add('hidden');
        if (loopRowEl) loopRowEl.classList.add('hidden');
        const shortGapRowElEmpty = document.getElementById('kv-short-gap-row');
        if (shortGapRowElEmpty) {
          shortGapRowElEmpty.classList.add('hidden');
          shortGapRowElEmpty.innerHTML = '';
        }
        if (turnsRowEl) turnsRowEl.classList.add('hidden');
        if (deltasRowEl) deltasRowEl.classList.add('hidden');
        if (causesEl) causesEl.innerHTML = `<span class="muted-note">${escapeHtml(t('noTranscriptUsage'))}</span>`;
        renderSynthesizedContextSummary();
        renderContextComposition(
          kv.transcriptFound ? kv.contextComposition : null,
          kv.transcriptFound ? kv.subagentBreakdown : null
        );
        syncKvTtlState(null);
        updateHandoffButtonStyle('none');
        renderPanelGuidance(kv);
        renderSafetyContextSynergyTip();
        return;
      }

      const warnK = Math.round((kv.warnTokens || 130000) / 1000);
      const critK = Math.round((kv.criticalTokens || 160000) / 1000);
      const winK = kv.modelProfile?.windowTokens ? Math.round(kv.modelProfile.windowTokens / 1000) : 200;
      const winSrc = kv.windowSource || kv.modelProfile?.windowSource || 'profile';
      const ttlSrc = kv.ttlSource || 'profile';
      const winSrcLabel = fmtSourceLabel(winSrc);
      const ttlSrcLabel = fmtSourceLabel(ttlSrc);
      const writeMult = Number(kv.cacheWriteMultiplier || kv.modelProfile?.cacheWriteMultiplier || 1);

      const unreportedTurns = isNonNegFiniteCount(kv.unreportedCacheTurns) ? Math.floor(kv.unreportedCacheTurns) : 0;
      const unreportedTok = isNonNegFiniteCount(kv.unreportedCacheInputTokensTotal) ? Math.floor(kv.unreportedCacheInputTokensTotal) : 0;
      const reportedTurns = isNonNegFiniteCount(kv.reportedCacheTurns)
        ? Math.floor(kv.reportedCacheTurns)
        : Math.max(0, (Number(kv.turnsWithUsage) || 0) - unreportedTurns);
      const allUnreported = unreportedTurns > 0 && reportedTurns === 0;
      const samplingMode = String(kv.transcriptSampling?.mode || (kv.transcriptSampling?.isTailSampled ? 'tail' : 'full'));
      const samplingLabel =
        samplingMode === 'compact_full'
          ? t('samplingCompactFull')
          : samplingMode === 'stream_full'
            ? t('samplingStreamFull')
            : samplingMode === 'tail'
              ? t('samplingTail')
              : t('samplingFull');

      if (hitEl) {
        if (allUnreported) {
          hitEl.innerText = '--%';
          hitEl.title = t('hitRateTipAllUnreported', { sampling: samplingLabel, n: unreportedTurns });
        } else {
          hitEl.innerText = `${(Number(kv.weightedHitRate || 0) * 100).toFixed(1)}%`;
          const cachedTok = Number(kv.cachedTokensTotal || 0);
          const totalAllTok = cachedTok + Number(kv.uncachedInputTokensTotal || 0) + Number(kv.cacheCreationTokensTotal || 0);
          const reportedPromptTok = isNonNegFiniteCount(kv.reportedInputTokensTotal)
            ? Math.floor(kv.reportedInputTokensTotal)
            : Math.max(0, totalAllTok - unreportedTok);
          const unrepPart = unreportedTurns > 0 ? t('hitRateTipUnreportedPart', { n: unreportedTurns }) : '';
          hitEl.title = t('hitRateTipSingle', {
            sampling: samplingLabel,
            cached: cachedTok.toLocaleString(),
            total: reportedPromptTok.toLocaleString(),
            turns: reportedTurns,
            unreported: unrepPart
          });
        }
      }
      if (ctxEl) {
        const curTokens = Math.max(0, Number(kv.currentContextTokens || 0));
        const curK = Math.round(curTokens / 1000);
        ctxEl.innerText = `${curK}k / ${winK}k`;
        ctxEl.title = t('ctxTip', {
          cur: curTokens.toLocaleString(),
          win: (kv.modelProfile?.windowTokens || 200000).toLocaleString(),
          src: winSrcLabel
        });
        if (isBorderlandsHudMotionActive()) {
          const convKey = resolveBorderlandsHudConvKey(kv);
          if (blHudLastConvKey !== convKey || blHudLastTokens === null) {
            blHudLastConvKey = convKey;
            blHudLastTokens = curTokens;
          } else {
            const delta = curTokens - blHudLastTokens;
            blHudLastTokens = curTokens;
            if (Math.abs(delta) >= 1000) {
              triggerBorderlandsTokenPopAndFloat(ctxEl, delta, kv.watermark);
            }
          }
        } else {
          if (blHudLastTokens !== null || blHudActiveFloatEl) {
            clearBorderlandsHudEffects();
          }
          blHudLastConvKey = '';
          blHudLastTokens = null;
        }
      }
      if (bustEl) bustEl.innerText = String(kv.bustCount || 0);
      if (wasteEl) {
        wasteEl.innerText = `${Math.round((kv.wastedTokensTotal || 0) / 1000)}k tok`;
        const wastedUsd = Number(kv.estimatedWastedUsd || 0);
        wasteEl.title = wastedUsd > 0
          ? t('wasteTipUsd', { usd: fmtUsd(wastedUsd), tok: (kv.wastedTokensTotal || 0).toLocaleString() })
          : t('wasteTipTok', { tok: (kv.wastedTokensTotal || 0).toLocaleString() });
      }

      if (wmEl) {
        const popoutCompact = isPopoutCompanionMode();
        if (kv.watermark === 'critical') {
          wmEl.className = 'meta-tag is-danger';
          wmEl.innerText = popoutCompact ? t('popoutWmCritical') : t('wmCritical', { k: critK });
        } else if (kv.watermark === 'warn') {
          wmEl.className = 'meta-tag is-warn';
          wmEl.innerText = popoutCompact ? t('popoutWmHigh') : t('wmHigh', { k: warnK });
        } else {
          wmEl.className = 'meta-tag is-ok';
          wmEl.innerText = t('wmOk');
        }
        wmEl.title = t('wmTip', { win: winK, src: winSrcLabel, warn: warnK, crit: critK });
      }

      if (tempEl) {
        const temp = String(kv.cacheTemperature || 'cold').toLowerCase();
        if (temp === 'hot') {
          tempEl.className = 'meta-tag is-ok';
          tempEl.innerText = t('tempHot');
        } else if (temp === 'warm') {
          tempEl.className = 'meta-tag is-info';
          tempEl.innerText = t('tempWarm');
        } else {
          tempEl.className = 'meta-tag';
          tempEl.innerText = t('tempCold');
        }
      }

      if (modelEl) {
        if (kv.modelProfile?.id) {
          modelEl.innerText = `${kv.modelProfile.id}`;
          modelEl.title = t('modelTip', {
            model: kv.currentModel || 'default',
            win: winK,
            src: winSrcLabel,
            disc: Math.round((kv.cacheDiscountRate ?? 0.9) * 100),
            mult: writeMult.toFixed(2)
          });
          modelEl.classList.remove('hidden');
        } else {
          modelEl.classList.add('hidden');
        }
      }

      if (savingsEl) {
        const pct = Number(kv.estimatedCostSavingsPct || 0);
        const savedUsd = Number(kv.estimatedSavedUsd);
        const hasUsd = Number.isFinite(savedUsd) && Math.abs(savedUsd) >= 0.005;
        if (hasUsd) {
          savingsEl.innerText = savedUsd >= 0
            ? t('estSavedUsd', { pct: Math.round(pct), usd: fmtUsd(savedUsd) })
            : t('estNegUsd', { pct: Math.round(pct), usd: fmtUsd(savedUsd) });
        } else {
          savingsEl.innerText = t('estSavedPct', { pct: Math.round(pct) });
        }
        savingsEl.className = pct < 0 ? 'meta-tag is-warn' : 'meta-tag is-ok';
        const writeHint = kv.cacheCreationTokensTotal ? t('savingsWritesPart', { k: Math.round(kv.cacheCreationTokensTotal / 1000) }) : '';
        savingsEl.title = t('savingsTip', {
          cost: fmtUsd(kv.estimatedInputCostUsd || 0),
          saved: fmtUsd(kv.estimatedSavedUsd || 0),
          mult: writeMult.toFixed(2),
          writes: writeHint
        });
        savingsEl.classList.remove('hidden');
      }

      const kvTurnActive = isCurrentConversationTurnActive(kv);
      if (ttlEl) {
        if (kvTurnActive) {
          ttlEl.className = 'meta-tag is-info';
          ttlEl.innerText = t('ttlActiveBadge');
        } else if (kv.ttlStatus === 'expired') {
          ttlEl.className = 'meta-tag is-danger';
          ttlEl.innerText = t('ttlExpiredBadge', { idle: fmtSec(kv.idleSeconds) });
        } else if (kv.ttlStatus === 'expiring') {
          ttlEl.className = 'meta-tag is-warn';
          ttlEl.innerText = t('ttlLeftBadge', { rem: fmtSec(kv.ttlRemainingSec) });
        } else if (kv.ttlStatus === 'warm') {
          ttlEl.className = 'meta-tag is-info';
          ttlEl.innerText = t('ttlLeftBadge', { rem: fmtSec(kv.ttlRemainingSec) });
        } else {
          ttlEl.className = 'meta-tag';
          ttlEl.innerText = t('ttlColdBadge');
        }
        const gapTip = kv.maxWarmHitGapSec ? t('ttlGapPart', { gap: fmtSec(kv.maxWarmHitGapSec) }) : '';
        let calTip = '';
        const cal = kv.ttlCalibration;
        if (cal && (cal.warmSamples > 0 || cal.coldSamples > 0 || cal.origin === 'history' || cal.origin === 'session')) {
          const boundParts = [];
          if (cal.maxWarmGapSec) boundParts.push(`>=${fmtSec(cal.maxWarmGapSec)}`);
          if (cal.minColdMissGapSec) boundParts.push(`<${fmtSec(cal.minColdMissGapSec)}`);
          const boundsTxt = boundParts.length > 0 ? ` [${boundParts.join(', ')}]` : '';
          calTip = t('ttlCalPart', {
            origin: fmtSourceLabel(cal.origin || ttlSrc),
            w: cal.warmSamples || 0,
            c: cal.coldSamples || 0,
            bounds: boundsTxt
          });
        }
        ttlEl.title = t('ttlTip', { ttl: fmtSec(kv.cacheTtlSec), src: ttlSrcLabel, gap: gapTip, cal: calTip });
      }

      renderSynthesizedContextSummary();
      renderFramelessCapsule();
      updateHandoffButtonStyle(
        kvTurnActive &&
          (kv.compactAdvice === 'opportunistic_cold_compact' || kv.compactAdvice === 'high_reasoning_purify')
          ? 'none'
          : kv.compactAdvice
      );
      syncKvTtlState(kv);
      const isMultiSessionKv = Number(kv.sessions) > 1;
      renderContextComposition(
        kv.contextComposition,
        kv.subagentBreakdown,
        isMultiSessionKv ? null : kv.currentContextTokens
      );

      const lw = kv.loopWatch;
      const guidanceState = renderPanelGuidance(kv);
      renderSafetyContextSynergyTip();
      const showRepeatLoopRow = Boolean(
        lw &&
          (lw.status === 'warn' || lw.status === 'critical') &&
          (lw.reason === 'repeat_loop' || lw.reason === 'repeat_and_oscillation') &&
          lw.maxRepeatCount >= 3
      );
      if (lw && (lw.status === 'warn' || lw.status === 'critical')) {
        const isCrit = lw.status === 'critical';
        if (loopBadgeEl) {
          loopBadgeEl.className = isCrit ? 'meta-tag is-danger' : 'meta-tag is-warn';
          loopBadgeEl.innerText = lw.editFailOscillations >= 2
            ? t('oscillationBadge', { n: lw.editFailOscillations })
            : t('loopBadge', { n: lw.maxRepeatCount });
          loopBadgeEl.classList.remove('hidden');
        }
        if (loopRowEl) {
          if (showRepeatLoopRow || guidanceState?.kind === 'none') {
            const parts = [];
            if (lw.editFailOscillations >= 2) {
              const fTxt = Array.isArray(lw.oscillatingFiles) && lw.oscillatingFiles.length > 0 ? ` (${lw.oscillatingFiles.join(', ')})` : '';
              parts.push(t('oscillationPart', { n: lw.editFailOscillations, files: fTxt }));
            }
            const showRepeat = lw.reason === 'repeat_loop' || lw.reason === 'repeat_and_oscillation';
            if (showRepeat && lw.maxRepeatCount >= 3) {
              parts.push(t('repeatPart', { pct: Math.round((lw.repeatRate || 0) * 100), tool: lw.topRepeatedCall || 'tool', n: lw.maxRepeatCount }));
            }
            const statusLabel = isCrit ? t('loopStatusCritical') : t('loopStatusWarn');
            loopRowEl.className = isCrit ? 'alert-strip is-danger' : 'alert-strip is-warn';
            loopRowEl.innerText = t('convergenceWatch', { status: statusLabel, parts: parts.join(' + ') });
            loopRowEl.classList.remove('hidden');
          } else {
            loopRowEl.classList.add('hidden');
          }
        }
      } else {
        if (loopBadgeEl) loopBadgeEl.classList.add('hidden');
        if (loopRowEl) loopRowEl.classList.add('hidden');
      }

      const turns = Array.isArray(kv.recentTurns) ? kv.recentTurns : [];
      if (turnsRowEl && turnsBarsEl) {
        if (turns.length > 0) {
          turnsRowEl.classList.remove('hidden');
          if (turnsLabelEl) turnsLabelEl.innerText = t('recentTurnsLabel', { n: turns.length });
          turnsBarsEl.innerHTML = turns.map((turnItem, turnIdx) => {
            const isUnreportedTurn = turnItem.cacheReadReported === false || turnItem.hitRate === null;
            const deltaStr = Number(turnItem.deltaTokens || 0) >= 0 ? `+${Math.round((turnItem.deltaTokens || 0) / 1000)}k` : `${Math.round((turnItem.deltaTokens || 0) / 1000)}k`;
            if (isUnreportedTurn) {
              const tip = escapeHtml(
                t('turnBarUnreportedTip', {
                  turn: turnItem.turn,
                  ctx: Math.round((turnItem.ctxTokens || 0) / 1000),
                  delta: deltaStr,
                  tool: turnItem.triggerTool ? ` | ${turnItem.triggerTool}` : ''
                })
              );
              return `<div class="turn-bar-col" title="${tip}"><div class="turn-bar is-unreported" style="height:28%"></div></div>`;
            }
            const pctVal = Math.max(0, Math.min(100, Math.round(Number(turnItem.hitRate || 0) * 100)));
            const hPct = Math.max(10, pctVal);
            const cls = turnItem.isBust
              ? 'is-bust'
              : pctVal >= 85
                ? 'is-good'
                : pctVal >= 50
                  ? 'is-mid'
                  : 'is-low';
            const tip = escapeHtml(
              t('turnBarTip', {
                turn: turnItem.turn,
                pct: pctVal,
                ctx: Math.round((turnItem.ctxTokens || 0) / 1000),
                delta: deltaStr,
                tool: turnItem.triggerTool ? ` | ${turnItem.triggerTool}` : '',
                bust: fmtTurnBustDetail(turnItem, turns, turnIdx, isMultiSessionKv)
              })
            );
            return `<div class="turn-bar-col" title="${tip}"><div class="turn-bar ${cls}" style="height:${hPct}%"></div></div>`;
          }).join('');
        } else {
          turnsRowEl.classList.add('hidden');
        }
      }

      if (deltasRowEl) {
        const deltas = Array.isArray(kv.topContextDeltas) ? kv.topContextDeltas : [];
        if (deltas.length > 0) {
          deltasRowEl.classList.remove('hidden');
          deltasRowEl.innerHTML =
            `<span class="muted-note">${escapeHtml(t('topGrowth'))}</span>` +
            deltas.map((d) => {
              const deltaNum = Number(d.deltaTokens || 0);
              const kStr = `+${(deltaNum / 1000).toFixed(1)}k`;
              const safeLbl = escapeHtml(d.label || d.tool || 'tool');
              const turnNum = Number(d.turn || 0);
              const rawCount = toFiniteNonNeg(d.toolCount);
              const toolCount = rawCount !== null ? Math.round(rawCount) : 1;
              let tipText = t('turnDeltaTip', { turn: turnNum, delta: deltaNum.toLocaleString() });
              if (toolCount > 1) {
                const pTools = Array.isArray(d.parallelTools) ? d.parallelTools : [];
                const breakdown = pTools
                  .slice(0, 6)
                  .map((pt) => {
                    const pLbl = String(pt?.label || pt?.tool || 'tool');
                    const pShare = toFiniteNonNeg(pt?.sharePct);
                    return pShare !== null ? `${pLbl} ~${Math.round(pShare)}%` : pLbl;
                  })
                  .join(', ');
                tipText = breakdown
                  ? t('turnDeltaParallelTip', {
                      turn: turnNum,
                      count: toolCount,
                      delta: deltaNum.toLocaleString(),
                      breakdown
                    })
                  : t('turnDeltaParallelFallbackTip', {
                      turn: turnNum,
                      count: toolCount,
                      delta: deltaNum.toLocaleString()
                    });
              }
              return `<span class="delta-chip" title="${escapeHtml(tipText)}"><strong>${kStr}</strong> ${safeLbl}</span>`;
            }).join('');
        } else {
          deltasRowEl.classList.add('hidden');
        }
      }

      if (causesEl) {
        const c = kv.bustsByCause || {};
        const dupCnt = Number(kv.duplicateReadCount) || 0;
        const driftCnt = Number(c.prefix_drift) || 0;
        const db = kv.driftBreakdown;
        let driftSpanHtml = `<span>${escapeHtml(t('bustDrift'))} <strong>${driftCnt}</strong></span>`;
        if (hasValidDriftBreakdown(db, driftCnt)) {
          const detailText = t('bustDriftBreakdown', {
            zero: Number(db.zeroRead),
            partial: Number(db.partialRead),
            unreported: Number(db.unreportedRead)
          });
          const driftTip = escapeHtml(t('bustDriftTip', { detail: detailText }));
          const inlineDetail = driftCnt > 0 ? `<span class="muted-note">${escapeHtml(t('bustDriftInline', { detail: detailText }))}</span>` : '';
          driftSpanHtml = `<span title="${driftTip}">${escapeHtml(t('bustDrift'))} <strong>${driftCnt}</strong>${inlineDetail}</span>`;
        }
        const turnNumByStep = new Map();
        if (!isMultiSessionKv) {
          for (const item of turns) {
            if (item && isNonNegFiniteCount(item.stepIndex) && isNonNegFiniteCount(item.turn)) {
              if (turnNumByStep.has(item.stepIndex)) {
                turnNumByStep.set(item.stepIndex, null);
              } else {
                turnNumByStep.set(item.stepIndex, item.turn);
              }
            }
          }
        }
        const fmtStepOrTurn = (stepVal) => {
          const mapped = turnNumByStep.get(stepVal);
          if (isNonNegFiniteCount(mapped)) return t('turnRefNum', { turn: mapped });
          return t('stepRefNum', { step: stepVal });
        };
        const priorKeyOf = (b) =>
          `${b.at ?? ''}|${isNonNegFiniteCount(b.stepIndex) ? b.stepIndex : '?'}|${b.priorContextMatch.referenceStepIndex}|${b.priorContextMatch.recoveryStepIndex}`;
        const bustPriors = Array.isArray(kv.recentBusts)
          ? kv.recentBusts.filter((b) => b && hasValidPriorContextMatch(b.priorContextMatch))
          : [];
        const bustPriorCounts = new Map();
        for (const b of bustPriors) {
          const k = priorKeyOf(b);
          bustPriorCounts.set(k, (bustPriorCounts.get(k) || 0) + 1);
        }
        const extraTurnPriors = [];
        for (const item of turns) {
          if (!item || !hasValidPriorContextMatch(item.priorContextMatch)) continue;
          const k = priorKeyOf(item);
          const rem = bustPriorCounts.get(k) || 0;
          if (rem > 0) {
            bustPriorCounts.set(k, rem - 1);
          } else {
            extraTurnPriors.push(item);
          }
        }
        const priorMatches = [...extraTurnPriors, ...bustPriors];
        const priorChipHtml =
          priorMatches.length > 0
            ? `<span title="${escapeHtml(
                priorMatches
                  .map((b) =>
                    t('priorContextMatchTipItem', {
                      bust: isNonNegFiniteCount(b.stepIndex) ? fmtStepOrTurn(b.stepIndex) : t('stepRefNum', { step: '?' }),
                      ref: fmtStepOrTurn(b.priorContextMatch.referenceStepIndex),
                      rec: fmtStepOrTurn(b.priorContextMatch.recoveryStepIndex)
                    })
                  )
                  .join(t('turnBustDetailSep'))
              )}">${escapeHtml(t('priorContextMatchChip'))} <strong>${priorMatches.length}</strong></span>`
            : '';
        const unreportedChipHtml =
          unreportedTurns > 0
            ? `<span class="muted-note" title="${escapeHtml(t('bustUnreportedTip', { n: unreportedTurns, tok: unreportedTok.toLocaleString() }))}">${escapeHtml(t('bustUnreportedChip'))} <strong>${unreportedTurns}</strong></span>`
            : '';
        causesEl.innerHTML = [
          `<span class="muted-note">${escapeHtml(t('bustsLabel'))}</span>`,
          `<span>${escapeHtml(t('bustTtl'))} <strong>${Number(c.ttl_idle_expiry) || 0}</strong></span>`,
          `<span>${escapeHtml(t('bustCompact'))} <strong>${Number(c.compaction_or_truncation) || 0}</strong></span>`,
          `<span>${escapeHtml(t('bustModel'))} <strong>${Number(c.model_switch) || 0}</strong></span>`,
          `<span>${escapeHtml(t('bustSysMsg'))} <strong>${Number(c.system_injection) || 0}</strong></span>`,
          `<span>${escapeHtml(t('bustMedia'))} <strong>${Number(c.multimodal_media) || 0}</strong></span>`,
          driftSpanHtml,
          priorChipHtml,
          unreportedChipHtml,
          dupCnt > 0 ? `<span class="val-warn">${escapeHtml(t('bustDupReads'))} <strong>${dupCnt}</strong></span>` : '',
          kv.cacheCreationTokensTotal ? `<span title="${escapeHtml(t('bustWritesTip', { mult: writeMult.toFixed(2) }))}">${escapeHtml(t('bustWrites'))} <strong>${Math.round(kv.cacheCreationTokensTotal / 1000)}k</strong></span>` : '',
          kv.thinkingTokensTotal ? `<span title="${escapeHtml(t('bustThinkTip'))}">${escapeHtml(t('bustThink'))} <strong>${Math.round(kv.thinkingTokensTotal / 1000)}k</strong></span>` : ''
        ].filter(Boolean).join('');
      }
      const shortGapRowEl = document.getElementById('kv-short-gap-row');
      if (shortGapRowEl) {
        const sg = kv.shortGapColdSummary && typeof kv.shortGapColdSummary === 'object' ? kv.shortGapColdSummary : null;
        const sgCountRaw = sg ? Number(sg.count) : 0;
        const sgCount = Number.isFinite(sgCountRaw) && sgCountRaw > 0 ? Math.floor(sgCountRaw) : 0;
        if (sgCount > 0) {
          const sgMinRaw = Number(sg.minGapSec);
          const sgMin = Number.isFinite(sgMinRaw) && sgMinRaw >= 0 ? Math.round(sgMinRaw) : 0;
          const sgKey = sg.attribution === 'server_cliff_likely' ? 'shortGapColdCliff' : 'shortGapColdUnknown';
          shortGapRowEl.innerHTML = `<span>${escapeHtml(t(sgKey, { count: sgCount, minGap: sgMin }))}</span>`;
          shortGapRowEl.classList.remove('hidden');
        } else {
          shortGapRowEl.classList.add('hidden');
          shortGapRowEl.innerHTML = '';
        }
      }
      if (handoffDrawerOpen) {
        renderHandoffWarmthHint();
      }
    }

    function stopWdLiveTimer() {
      if (wdLiveTimer !== null) {
        clearInterval(wdLiveTimer);
        wdLiveTimer = null;
      }
    }

    function renderWatchdogLocalTick() {
      const timerRow = document.getElementById('wd-timer-row');
      const timerText = document.getElementById('wd-timer-text');
      const barTrack = document.getElementById('wd-bar-track');
      const barFill = document.getElementById('wd-bar-fill');
      const sevBadge = document.getElementById('wd-severity-badge');

      if (!wdLiveState || !wdLiveState.stalledSec || wdLiveState.phase === 'IDLE') {
        if (timerRow) timerRow.classList.add('hidden');
        stopWdLiveTimer();
        return;
      }

      const nowClientMs = Date.now();
      if (Number.isFinite(wdLiveState.lastTickClientMs)) {
        const tickDeltaMs = nowClientMs - wdLiveState.lastTickClientMs;
        if (tickDeltaMs > 15000 || tickDeltaMs < -5000) {
          // Guard client tab against OS sleep/resume wall-clock jumps until Sidecar poll reconciles
          wdLiveState.sleepJumpOffsetMs = (wdLiveState.sleepJumpOffsetMs || 0) + (tickDeltaMs - 1000);
        }
      }
      wdLiveState.lastTickClientMs = nowClientMs;
      const elapsedLocalSec = Math.max(
        0,
        Math.round((nowClientMs - wdLiveState.syncedAtClientMs - (wdLiveState.sleepJumpOffsetMs || 0)) / 1000)
      );
      const silentSec = Math.max(0, (wdLiveState.baseSilentSec || 0) + elapsedLocalSec);
      const suspectSec = wdLiveState.suspectSec || Math.max(5, Math.round(wdLiveState.stalledSec * 0.6));
      const stalledSec = wdLiveState.stalledSec;
      const pct = Math.max(0, Math.min(100, (silentSec / stalledSec) * 100));

      let liveSev = wdLiveState.severity || 'active';
      if (liveSev !== 'snoozed') {
        if (silentSec >= stalledSec) liveSev = 'stalled';
        else if (silentSec >= suspectSec) liveSev = 'suspect';
        else liveSev = 'active';
      }

      if (timerRow) timerRow.classList.remove('hidden');
      if (timerText) {
        timerText.textContent = t('wdTimerFmt', {
          silent: fmtSec(silentSec),
          thresh: fmtSec(stalledSec),
          warn: fmtSec(suspectSec)
        });
        timerText.className = liveSev === 'stalled' ? 'ttl-text-danger' : liveSev === 'suspect' ? 'ttl-text-warn' : 'ttl-text-ok';
      }
      if (barFill) {
        barFill.style.width = `${pct.toFixed(1)}%`;
        barFill.className = liveSev === 'stalled' ? 'ttl-fill is-expired' : liveSev === 'suspect' ? 'ttl-fill is-expiring' : 'ttl-fill';
      }
      if (barTrack) {
        barTrack.className = liveSev === 'stalled' ? 'ttl-track is-expired' : liveSev === 'suspect' ? 'ttl-track is-expiring' : 'ttl-track';
      }
      if (sevBadge && wdLiveState.enabled) {
        if (liveSev === 'stalled') {
          sevBadge.className = 'meta-tag is-danger';
          sevBadge.textContent = t('wdSevStalled');
        } else if (liveSev === 'suspect') {
          sevBadge.className = 'meta-tag is-warn';
          sevBadge.textContent = t('wdSevSuspect');
        } else if (liveSev === 'snoozed') {
          sevBadge.className = 'meta-tag is-info';
          sevBadge.textContent = t('wdSevSnoozed');
        } else {
          sevBadge.className = 'meta-tag is-ok';
          sevBadge.textContent = t('wdSevActive');
        }
      }
    }

    const WD_BUCKET_I18N_KEYS = {
      llm_low_ctx: 'wdBucketLlmLow',
      llm_high_ctx: 'wdBucketLlmHigh',
      llm_compact: 'wdBucketLlmCompact',
      llm_multimodal_high_ctx: 'wdBucketLlmMedia',
      llm_reasoning: 'wdBucketLlmReasoning',
      llm_ultra_high_ctx: 'wdBucketLlmUltraHigh',
      llm_reasoning_compound: 'wdBucketLlmCompound',
      subagent_llm: 'wdBucketSubagentLlm',
      tool_sync_cmd: 'wdBucketToolCmd',
      tool_mcp_long: 'wdBucketToolMcpLong',
      tool_mcp_fast: 'wdBucketToolMcpFast',
      tool_read: 'wdBucketToolRead',
      tool_host: 'wdBucketToolHost',
      subagent_bg: 'wdBucketBg'
    };

    function formatWdBucketLabel(bucket, fallback) {
      const key = bucket && WD_BUCKET_I18N_KEYS[bucket];
      if (key) return t(key);
      return fallback || bucket || '';
    }

    function formatWdPhaseLabel(phase) {
      if (phase === 'LLM_INFLIGHT') return t('wdPhaseLlm');
      if (phase === 'TOOL_RUNNING') return t('wdPhaseTool');
      if (phase === 'SUBAGENT_BG') return t('wdPhaseBg');
      return t('wdPhaseIdle');
    }

    function renderSessionSwitcher(wd = cachedWatchdog) {
      renderAutoFollowChip(wd);
      const sessionSwitcher = document.getElementById('wd-session-switcher');
      if (!sessionSwitcher) return;
      const MAX_SWITCHER_ENTRIES = 8;
      const confirmedId = getConfirmedConversationId(wd);
      const wdEnabled = Boolean(wd && wd.enabled !== false);
      const curId = confirmedId || getActiveConversationId() || (wdEnabled ? wd.current?.conversationId : '') || '';
      const leaseList = [];
      const leaseMap = new Map();

      if (wdEnabled && Array.isArray(wd.sessions)) {
        for (const s of wd.sessions) {
          if (!s || s.isSubagent || !isValidSwitcherConvId(s.conversationId)) continue;
          const cid = s.conversationId.trim();
          if (leaseMap.has(cid)) continue;
          const normalized = { ...s, conversationId: cid };
          leaseMap.set(cid, normalized);
          leaseList.push(normalized);
        }
      }

      const entries = [];
      const seen = new Set();
      const priorityIds = [selectedConvOverride, confirmedId, !window.sidecar ? inferredFallbackConvId : ''];
      for (const cand of priorityIds) {
        if (entries.length >= MAX_SWITCHER_ENTRIES) break;
        if (!isValidSwitcherConvId(cand)) continue;
        const cid = cand.trim();
        if (seen.has(cid) || isDisqualifiedSession(cid, wd)) continue;
        seen.add(cid);
        if (leaseMap.has(cid)) {
          entries.push(leaseMap.get(cid));
          continue;
        }
        const kvMatches = Boolean(
          cachedKv &&
            (cachedKv.resolvedConversationId === cid || cachedKv.ttlKeepalive?.conversationId === cid)
        );
        entries.push({
          conversationId: cid,
          workspaceLabel: '',
          convTitle: knownHostFocusTitles.get(cid) || '',
          cwd: '',
          phase: 'IDLE',
          severity: 'idle',
          contextTokens: kvMatches ? Number(cachedKv.currentContextTokens || 0) : 0,
          watermark: kvMatches ? (cachedKv.watermark || '') : '',
          isSubagent: false
        });
      }

      for (const s of leaseList) {
        if (entries.length >= MAX_SWITCHER_ENTRIES) break;
        if (seen.has(s.conversationId)) continue;
        seen.add(s.conversationId);
        entries.push(s);
      }

      const needsConfirmEntry = entries.length >= 1 && (!isCurrentConversationConfirmed() || Boolean(selectedConvOverride));
      const shouldShowSwitcher =
        entries.length >= 2 ||
        needsConfirmEntry ||
        entries.some((s) => String(s.conversationId) !== curId);

      if (shouldShowSwitcher) {
        sessionSwitcher.classList.remove('hidden');
        sessionSwitcher.innerHTML =
          `<span class="wd-session-label">${escapeHtml(t('wdSessionsPrefix'))}</span>` +
          entries
            .slice(0, MAX_SWITCHER_ENTRIES)
            .map((s) => {
              const rawId = String(s.conversationId || '');
              const safeId = escapeHtml(rawId);
              const safeCwd = escapeHtml(s.cwd || '');
              const safeWsLabel = escapeHtml(s.workspaceLabel || '');
              const isCurrent = Boolean(confirmedId && rawId === confirmedId);
              const labelText = [s.workspaceLabel, s.convTitle]
                .map((v) => (typeof v === 'string' ? v.trim() : ''))
                .filter(Boolean)
                .join(' · ') || rawId.slice(0, 8);
              const ctxK = Number(s.contextTokens) >= 1000 ? ` · ${Math.round(Number(s.contextTokens) / 1000)}k` : '';
              let toneCls = '';
              if (s.severity === 'stalled' || s.watermark === 'critical') toneCls = ' is-danger';
              else if (s.severity === 'suspect' || s.watermark === 'warn') toneCls = ' is-warn';
              else if (s.phase && s.phase !== 'IDLE') toneCls = ' is-info';
              const curCls = isCurrent ? ' is-current' : '';
              const tipText = escapeHtml(
                isCurrent ? t('wdCurrentSessionTip', { id: rawId }) : t('wdJumpTip', { id: rawId })
              );
              const curAttr = isCurrent ? ' aria-current="true"' : '';
              return `<button type="button" class="wd-session-pill${toneCls}${curCls}" data-jump-conv="${safeId}" data-jump-cwd="${safeCwd}" data-jump-ws="${safeWsLabel}" title="${tipText}"${curAttr}><span class="wd-session-pill-text">${escapeHtml(labelText)}${escapeHtml(ctxK)}</span></button>`;
            })
            .join('');
      } else {
        sessionSwitcher.classList.add('hidden');
        sessionSwitcher.innerHTML = '';
      }
    }

    function renderWatchdogCard(wd, { preserveEpoch = false, expectedEpoch = null } = {}) {
      if (!wd) return;
      let hostSwitched = false;
      if (!preserveEpoch) {
        const prevEpoch = hostSwitchEpoch;
        syncNativeHostConversation({ reloadIfOpen: false });
        hostSwitched = hostSwitchEpoch !== prevEpoch;
        const stampedEpoch = Number.isFinite(expectedEpoch)
          ? expectedEpoch
          : Number.isFinite(wd._hostEpoch)
            ? wd._hostEpoch
            : null;
        if (stampedEpoch !== null && stampedEpoch !== hostSwitchEpoch) {
          updateWatchdogIncidentButtons();
          if (hostSwitched && handoffDrawerOpen) {
            clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: true });
          }
          return;
        }
        const storedWd = { ...wd };
        Object.defineProperty(storedWd, '_hostEpoch', {
          value: hostSwitchEpoch,
          writable: true,
          configurable: true,
          enumerable: false
        });
        cachedWatchdog = storedWd;
        ++watchdogRenderSeq;
      }
      if (!preserveEpoch && wd.handoffGreeting) {
        syncHandoffGreetingFromPayload(wd.handoffGreeting);
      }
      if (!preserveEpoch && wd.uiAppearance) {
        syncUiAppearanceFromPayload(wd.uiAppearance);
      }
      const sevBadge = document.getElementById('wd-severity-badge');
      const statusHint = document.getElementById('wd-status-hint');
      const phaseBadge = document.getElementById('wd-phase-badge');
      const bucketBadge = document.getElementById('wd-bucket-badge');
      const toolBadge = document.getElementById('wd-tool-badge');
      const metaExtra = document.getElementById('wd-meta-extra');
      const timerRow = document.getElementById('wd-timer-row');
      const rescueBox = document.getElementById('wd-rescue-box');
      const causeTitle = document.getElementById('wd-cause-title');
      const tipsList = document.getElementById('wd-tips-list');
      const otherAlerts = document.getElementById('wd-other-alerts');

      const runPostJumpWorkspaceReconcile = () => {
        if (
          preserveEpoch ||
          !window.sidecar ||
          !Array.isArray(cachedHostWorkspacePaths) ||
          cachedHostWorkspacePaths.length === 0 ||
          (!pendingWorkspaceReconcile && selectedConvOverride)
        ) {
          return false;
        }
        return reconcileActiveConversationWithWorkspace(cachedHostWorkspacePaths, {
          triggerRefresh: true,
          wd,
          workspaceChanged: pendingWorkspaceReconcile,
          fromFreshWatchdog: true
        });
      };
      if (wd.pendingJump && !preserveEpoch) {
        const myEpochAtJump = hostSwitchEpoch;
        const renderedWd = cachedWatchdog;
        Promise.resolve(consumePendingJumpIfEligible(wd)).then(() => {
          if (cachedWatchdog !== renderedWd || hostSwitchEpoch !== myEpochAtJump) return;
          runPostJumpWorkspaceReconcile();
        });
      } else {
        consumePendingJumpIfEligible(wd);
        if (runPostJumpWorkspaceReconcile()) {
          return;
        }
      }
      if (!preserveEpoch && maybeAdvanceStandaloneFallbackConversation(wd)) {
        return;
      }

      updateFeaturePill('wd-enable-btn', t('wdEnableLabel'), wd.enabled !== false);
      updateFeaturePill('wd-notify-btn', t('wdNotifyLabel'), wd.desktopNotifyEnabled === true);
      if (wd.remoteNotify && typeof wd.remoteNotify === 'object') {
        renderRemoteNotifyPanel(wd.remoteNotify);
      }
      if (wd.ttlDesktopNotifyEnabled !== undefined) {
        updateFeaturePill('kv-ttl-notify-btn', t('kvTtlNotifyLabel'), wd.ttlDesktopNotifyEnabled === true);
      }
      if (
        wd.globalTtlKeepaliveMaxCount !== undefined ||
        wd.ttlKeepalive?.globalMaxCount !== undefined ||
        wd.globalTtlKeepaliveMinContextPct !== undefined ||
        wd.ttlKeepalive?.minContextPct !== undefined ||
        wd.globalTtlKeepaliveIntervalSec !== undefined ||
        wd.ttlKeepalive?.globalIntervalSec !== undefined
      ) {
        syncGlobalKeepaliveFromPayload(
          wd.globalTtlKeepaliveMaxCount ?? wd.ttlKeepalive?.globalMaxCount,
          wd.fallbackTtlKeepaliveMaxCount ?? wd.ttlKeepalive?.fallbackMaxCount,
          wd.globalTtlKeepaliveMinContextPct ?? wd.ttlKeepalive?.minContextPct,
          wd.globalTtlKeepaliveIntervalSec ?? wd.ttlKeepalive?.globalIntervalSec,
          { fromServer: true }
        );
      }
      if (wd.ttlKeepalive) {
        if (shouldAcceptKeepalivePayload(wd.ttlKeepalive)) {
          if (cachedKv) {
            cachedKv.ttlKeepalive = wd.ttlKeepalive;
          }
          if (
            wd.ttlKeepalive.hasLease === true &&
            wd.ttlKeepalive.leasePhase === 'IDLE' &&
            wd.ttlKeepalive.leaseSubphase === 'stopped' &&
            Number.isFinite(Number(wd.ttlKeepalive.cacheOriginTs)) &&
            Number(wd.ttlKeepalive.cacheOriginTs) > 0 &&
            Number.isFinite(Number(wd.ttlKeepalive.effectiveTtlSec)) &&
            Number(wd.ttlKeepalive.effectiveTtlSec) > 0
          ) {
            if (kvTtlState) {
              kvTtlState.lastPlannerMs = Math.floor(Number(wd.ttlKeepalive.cacheOriginTs));
              kvTtlState.cacheTtlSec = Math.floor(Number(wd.ttlKeepalive.effectiveTtlSec));
              if (Number.isFinite(Number(wd.serverNowMs)) && Number(wd.serverNowMs) > 0) {
                kvTtlState.clockOffsetMs = Number(wd.serverNowMs) - Date.now();
              }
            } else if (cachedKv) {
              syncKvTtlState(cachedKv);
            }
          }
          renderKeepaliveControls(wd.ttlKeepalive);
        } else if (window.sidecar && !getActiveConversationId()) {
          renderKeepaliveControls(unboundKeepaliveState);
        }
      }
      renderKeepaliveMinContextControls(
        inFlightMinCtxActionCount > 0
          ? cachedGlobalKeepalive.minContextPct
          : (wd.globalTtlKeepaliveMinContextPct ?? wd.ttlKeepalive?.minContextPct),
        cachedKv?.modelProfile?.windowTokens ?? wd.ttlKeepalive?.windowTokens ?? wd.current?.windowTokens
      );
      let shouldAutoSwitchLang = '';
      if (!preserveEpoch && wd.uiLangSource === 'default' && currentLang === 'zh' && !autoSyncedInitialZh) {
        autoSyncedInitialZh = true;
        syncUiLangToServer('zh');
      } else if (
        !preserveEpoch &&
        wd.uiLangSource &&
        wd.uiLangSource !== 'default' &&
        (wd.uiLang === 'zh' || wd.uiLang === 'en') &&
        !userSwitchedLang &&
        currentLang !== wd.uiLang
      ) {
        shouldAutoSwitchLang = wd.uiLang;
      }

      const nextIncidentKey =
        wd.enabled === false || !isWatchdogIncidentAlignedWithTarget({ requireActive: false })
          ? ''
          : computeWatchdogIncidentKey(wd.current || null);
      const nextCardConvId =
        wd.enabled === false || !isWatchdogIncidentAlignedWithTarget({ requireActive: false })
          ? ''
          : (typeof wd.current?.conversationId === 'string' ? wd.current.conversationId : '');
      const incidentChanged = !preserveEpoch && nextIncidentKey !== lastObservedWatchdogIncidentKey;
      const deferredToServerAheadSync =
        !preserveEpoch && !hostSwitched && isPendingServerAheadSyncMatch(nextIncidentKey, nextCardConvId);
      if (!preserveEpoch) {
        lastObservedWatchdogIncidentKey = nextIncidentKey;
        if (incidentChanged) {
          ++rescueCopySeq;
          if (!deferredToServerAheadSync) {
            ++handoffFetchSeq;
          }
        }
      }

      if (wd.enabled === false) {
        wdLiveState = null;
        stopWdLiveTimer();
        if (sevBadge) { sevBadge.className = 'meta-tag'; sevBadge.textContent = t('wdSevOff'); }
        if (phaseBadge) phaseBadge.classList.add('hidden');
        if (statusHint) { statusHint.textContent = t('wdHintOff'); statusHint.classList.remove('hidden'); }
        if (bucketBadge) bucketBadge.classList.add('hidden');
        if (toolBadge) toolBadge.classList.add('hidden');
        if (metaExtra) metaExtra.classList.add('hidden');
        if (timerRow) timerRow.classList.add('hidden');
        if (rescueBox) rescueBox.classList.add('hidden');
        if (otherAlerts) otherAlerts.classList.add('hidden');
        renderSessionSwitcher(wd);
        updateWatchdogIncidentButtons();
        if (kvTtlState) {
          renderLocalTtlCountdown();
        }
        if (!preserveEpoch && !deferredToServerAheadSync) {
          const isLegacyUnconfirmedRescueOnly = Boolean(
            !isCurrentConversationConfirmed() &&
              !handoffLoading &&
              cachedHandoffSnapshot &&
              cachedHandoffSnapshot.source === 'rescue' &&
              cachedHandoffSnapshot.mode !== 'agent' &&
              !cachedHandoffSnapshot.anchors
          );
          if (
            incidentChanged ||
            hostSwitched ||
            (cachedHandoffSnapshot && cachedHandoffSnapshot.markdown && !isHandoffSnapshotCurrent(cachedHandoffSnapshot))
          ) {
            clearHandoffSnapshot({
              resetPreview: true,
              reloadIfOpen: handoffDrawerOpen && !isLegacyUnconfirmedRescueOnly
            });
          } else if (handoffDrawerOpen) {
            renderHandoffWarmthHint();
            updateHandoffActionButtons();
          }
        }
        if (shouldAutoSwitchLang) {
          setLanguage(shouldAutoSwitchLang, false);
        }
        return;
      }

      const cur = wd.current || null;
      if (!cur || cur.phase === 'IDLE') {
        wdLiveState = null;
        stopWdLiveTimer();
        if (sevBadge) { sevBadge.className = 'meta-tag is-ok'; sevBadge.textContent = t('wdSevIdle'); }
        if (phaseBadge) phaseBadge.classList.add('hidden');
        if (statusHint) {
          statusHint.textContent = cur?.subphase === 'stopped_bg_pending' ? t('wdHintIdleBg') : t('wdHintIdle');
          statusHint.classList.remove('hidden');
        }
        if (bucketBadge) bucketBadge.classList.add('hidden');
        if (toolBadge) toolBadge.classList.add('hidden');
        if (metaExtra) {
          if (wd.sleepGuard?.triggeredCount > 0) {
            metaExtra.textContent = t('wdSleepGuardTag');
            metaExtra.className = 'meta-tag is-info';
            metaExtra.classList.remove('hidden');
          } else {
            metaExtra.classList.add('hidden');
          }
        }
        if (timerRow) timerRow.classList.add('hidden');
        if (rescueBox) rescueBox.classList.add('hidden');
      } else {
        if (statusHint) {
          statusHint.textContent = '';
          statusHint.classList.add('hidden');
        }
        if (phaseBadge) {
          phaseBadge.textContent = formatWdPhaseLabel(cur.phase);
          phaseBadge.className = cur.phase === 'SUBAGENT_BG' ? 'meta-tag is-info' : 'meta-tag';
        }
        if (bucketBadge) {
          const ctxPart = cur.contextTokens > 0 ? ` · ${Math.round(cur.contextTokens / 1000)}k` : '';
          const subPart = cur.isSubagent ? ` · ${t('wdSubagentTag')}` : '';
          const bucketText = formatWdBucketLabel(cur.bucket, cur.subphase || cur.phase);
          bucketBadge.textContent = `${bucketText}${ctxPart}${subPart}`;
          bucketBadge.title = [cur.workspaceLabel, cur.convTitle, cur.conversationId].filter(Boolean).join(' · ');
          bucketBadge.classList.remove('hidden');
        }
        if (toolBadge) {
          if (cur.activeTool) {
            const sum = cur.activeToolSummary ? `: ${cur.activeToolSummary.slice(0, 42)}` : '';
            toolBadge.textContent = `${cur.activeTool}${sum}`;
            toolBadge.title = cur.activeToolSummary || cur.activeTool;
            toolBadge.classList.remove('hidden');
          } else {
            toolBadge.classList.add('hidden');
          }
        }
        if (metaExtra) {
          if (cur.transcriptGrowing) {
            metaExtra.textContent = t('wdTranscriptGrowing');
            metaExtra.className = 'meta-tag is-ok';
            metaExtra.classList.remove('hidden');
          } else if (wd.sleepGuard?.triggeredCount > 0) {
            metaExtra.textContent = t('wdSleepGuardTag');
            metaExtra.className = 'meta-tag is-info';
            metaExtra.classList.remove('hidden');
          } else {
            metaExtra.classList.add('hidden');
          }
        }

        const syncedAtClientMs = Number.isFinite(wd._syncedAtClientMs) ? wd._syncedAtClientMs : Date.now();
        wd._syncedAtClientMs = syncedAtClientMs;
        wdLiveState = {
          enabled: true,
          conversationId: cur.conversationId,
          phase: cur.phase,
          severity: cur.severity,
          baseSilentSec: Number(cur.silentSec || 0),
          suspectSec: Number(cur.suspectSec || 0),
          stalledSec: Number(cur.stalledSec || 0),
          syncedAtClientMs,
          lastTickClientMs: Date.now(),
          sleepJumpOffsetMs: 0
        };
        renderWatchdogLocalTick();
        if (wdLiveTimer === null) {
          wdLiveTimer = setInterval(renderWatchdogLocalTick, 1000);
        }

        if (rescueBox && (cur.severity === 'suspect' || cur.severity === 'stalled')) {
          rescueBox.className = cur.severity === 'stalled' ? 'wd-rescue-box is-stalled' : 'wd-rescue-box';
          const diag = cur.diagnosis || null;
          if (causeTitle) {
            const label = diag ? (currentLang === 'zh' ? diag.labelZh : diag.label) : formatWdPhaseLabel(cur.phase);
            causeTitle.textContent = `${cur.severity === 'stalled' ? '!' : '~'} ${label}`;
          }
          if (tipsList) {
            const tips = diag ? (currentLang === 'zh' ? diag.tipsZh : diag.tips) : [];
            tipsList.innerHTML = (Array.isArray(tips) ? tips : [])
              .slice(0, 2)
              .map((tip) => `<li>${escapeHtml(tip)}</li>`)
              .join('');
          }
        } else if (rescueBox) {
          rescueBox.classList.add('hidden');
        }
      }

      if (otherAlerts) {
        const curId = cur?.conversationId || '';
        const others = (Array.isArray(wd.alertingSessions) ? wd.alertingSessions : []).filter(
          (s) => s.conversationId && s.conversationId !== curId
        );
        if (others.length > 0) {
          otherAlerts.classList.remove('hidden');
          otherAlerts.innerHTML =
            `<span>${escapeHtml(t('wdOtherAlertPrefix'))}</span>` +
            others
              .map((s) => {
                const rawId = String(s.conversationId || '');
                const labelText = [s.workspaceLabel, s.convTitle]
                  .map((v) => (typeof v === 'string' ? v.trim() : ''))
                  .filter(Boolean)
                  .join(' · ') || rawId.slice(0, 8);
                const displayLabel = escapeHtml(labelText);
                const fullIdTitle = escapeHtml(rawId);
                const safeCwd = escapeHtml(s.cwd || '');
                const safeWsLabel = escapeHtml(s.workspaceLabel || '');
                const sevTag = escapeHtml(s.severity === 'stalled' ? t('wdSevStalled') : t('wdSevSuspect'));
                const cls = s.severity === 'stalled' ? 'meta-tag is-danger' : 'meta-tag is-warn';
                const subMark = s.isSubagent ? ` (${escapeHtml(t('wdSubagentTag'))})` : '';
                return `<span class="${cls} wd-jump-pill is-clickable" role="button" tabindex="0" data-jump-conv="${fullIdTitle}" data-jump-cwd="${safeCwd}" data-jump-ws="${safeWsLabel}" title="${fullIdTitle}">${displayLabel}${subMark}: ${sevTag} ${escapeHtml(fmtSec(s.silentSec))}</span>`;
              })
              .join('');
        } else {
          otherAlerts.classList.add('hidden');
          otherAlerts.innerHTML = '';
        }
      }

      renderSessionSwitcher(wd);
      updateWatchdogIncidentButtons();
      if (kvTtlState) {
        renderLocalTtlCountdown();
      }
      if (!preserveEpoch && !deferredToServerAheadSync) {
        const nextRescue = getMatchingRescueBrief();
        const nextRescueKey = nextRescue ? (nextRescue.incidentKey || nextIncidentKey) : '';
        if (handoffDrawerOpen && nextRescue) {
          const snapAlreadyMatchesRescue = Boolean(
            cachedHandoffSnapshot &&
              (cachedHandoffSnapshot.source === 'rescue' || cachedHandoffSnapshot.source === 'rescue_api') &&
              cachedHandoffSnapshot.conversationId === nextRescue.conversationId &&
              (cachedHandoffSnapshot.incidentKey || '') === nextRescueKey &&
              cachedHandoffSnapshot.markdown === nextRescue.markdown &&
              isHandoffSnapshotCurrent(cachedHandoffSnapshot)
          );
          if (!snapAlreadyMatchesRescue) {
            ++handoffFetchSeq;
            handoffInFlightRequest = null;
            applyHandoffSnapshot(nextRescue, {
              source: 'rescue',
              scope: 'conversation',
              expectedConfirmed: isCurrentConversationConfirmed(),
              expectedConfirmedConv: getConfirmedConversationId(),
              incidentKey: nextRescueKey
            });
          }
        } else if (
          incidentChanged ||
          (cachedHandoffSnapshot && cachedHandoffSnapshot.markdown && !isHandoffSnapshotCurrent(cachedHandoffSnapshot))
        ) {
          const isLegacyUnconfirmedRescueOnly = Boolean(
            !isCurrentConversationConfirmed() &&
              !handoffLoading &&
              cachedHandoffSnapshot &&
              cachedHandoffSnapshot.source === 'rescue' &&
              cachedHandoffSnapshot.mode !== 'agent' &&
              !cachedHandoffSnapshot.anchors
          );
          if (
            !handoffDrawerOpen &&
            nextRescue &&
            cachedHandoffSnapshot &&
            (!cachedHandoffSnapshot.conversationId || nextRescue.conversationId === cachedHandoffSnapshot.conversationId)
          ) {
            ++handoffFetchSeq;
            handoffInFlightRequest = null;
            applyHandoffSnapshot(nextRescue, {
              source: 'rescue',
              scope: 'conversation',
              expectedConfirmed: isCurrentConversationConfirmed(),
              expectedConfirmedConv: getConfirmedConversationId(),
              incidentKey: nextRescueKey
            });
          } else {
            clearHandoffSnapshot({
              resetPreview: true,
              reloadIfOpen: handoffDrawerOpen && !isLegacyUnconfirmedRescueOnly
            });
          }
        } else if (hostSwitched && handoffDrawerOpen) {
          clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: true });
        } else if (handoffDrawerOpen) {
          renderHandoffWarmthHint();
          updateHandoffActionButtons();
        }
      }
      if (shouldAutoSwitchLang) {
        setLanguage(shouldAutoSwitchLang, false);
      }
    }

    function clearPendingJumpFallbackTimer() {
      if (pendingJumpFallbackTimer !== null) {
        clearTimeout(pendingJumpFallbackTimer);
        pendingJumpFallbackTimer = null;
      }
      pendingJumpFallbackId = '';
    }

    async function ackPendingJumpOnServer(jumpId) {
      if (!jumpId) return;
      try {
        await apiFetch('/api/watchdog/action', {
          method: 'POST',
          keepalive: true,
          body: JSON.stringify({
            scope: currentScope,
            conversationId: getActiveConversationId(),
            conversationConfirmed: isCurrentConversationConfirmed(),
            ...(window.sidecar ? { fromSidecarHost: true } : {}),
            action: 'ackJump',
            jumpId
          })
        });
      } catch {}
    }

    async function jumpToConversation(convId, opts = {}) {
      const targetId = typeof convId === 'string' ? convId.trim() : '';
      if (!isSpecificConversationId(targetId)) return { ok: false };
      const myJumpSeq = ++jumpActionSeq;

      const pillEl = opts?.pillEl || null;
      if (pillEl && pillEl.classList && typeof pillEl.classList.add === 'function') {
        if (lastFlashedPillEl && lastFlashedPillEl !== pillEl && lastFlashedPillEl.classList) {
          try { lastFlashedPillEl.classList.remove('is-jumped'); } catch {}
        }
        lastFlashedPillEl = pillEl;
        pillEl.classList.add('is-jumped');
        if (jumpPillFlashTimer !== null) clearTimeout(jumpPillFlashTimer);
        jumpPillFlashTimer = setTimeout(() => {
          try { pillEl.classList.remove('is-jumped'); } catch {}
          if (lastFlashedPillEl === pillEl) lastFlashedPillEl = null;
          jumpPillFlashTimer = null;
        }, 900);
      }

      const nativeId = getNativeHostConversationId();
      const hasHostToggle = typeof window.sidecar?.ui?.toggleConversation === 'function';

      if (opts && opts.fromPendingJump) {
        if (opts.jumpId) {
          rememberBoundedId(consumedJumpIds, opts.jumpId);
        }
        const nextOverride = targetId === nativeId ? '' : targetId;
        const clearedMismatch = Boolean(targetId === nativeId && workspaceMismatchNativeId === nativeId);
        const convChanged = selectedConvOverride !== nextOverride || clearedMismatch;
        const scopeChanged = currentScope !== 'conversation';
        selectedConvOverride = nextOverride;
        if (clearedMismatch) {
          workspaceMismatchNativeId = '';
          workspaceMismatchNativeCwd = '';
          workspaceMismatchNativeWsLabel = '';
        }
        pendingCustomOverrideConvId = '';
        sawOutOfOrderWatchdogAction = false;
        ++watchdogActionSeq;
        ++searchRequestSeq;
        if (scopeChanged) {
          applyScopeSelection('conversation');
        }
        if (convChanged || scopeChanged) {
          ++hostSwitchEpoch;
          ++refreshSeq;
          lastObservedWatchdogIncidentKey = '';
          resetManualWarmState();
          resetHandoffDrawerTargetMode();
          clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
          resetPanelGuidanceState();
          updateWatchdogIncidentButtons();
          renderSessionSwitcher(cachedWatchdog);
        }
        const ackPromise = opts.jumpId ? ackPendingJumpOnServer(opts.jumpId) : Promise.resolve();
        if (hasHostToggle) {
          try {
            window.sidecar.ui.toggleConversation(targetId);
          } catch {}
        }
        await ackPromise;
        if (myJumpSeq === jumpActionSeq) {
          refreshData(false, { queueIfInFlight: true });
        }
        return { ok: true, conversationId: targetId, fromPendingJump: true };
      }

      if (hasHostToggle) {
        try {
          window.sidecar.ui.toggleConversation(targetId);
        } catch {}
      }

      let sameWorkspaceConfirmed = false;
      let crossWorkspaceConfirmed = false;
      const targetCwd = typeof opts?.cwd === 'string' ? opts.cwd : '';
      const targetWsLabel = typeof opts?.workspaceLabel === 'string' ? opts.workspaceLabel : '';
      if (hasHostToggle && targetCwd) {
        const wsList = await resolveHostWorkspacePaths();
        if (wsList.length > 0) {
          sameWorkspaceConfirmed = doesWorkspaceMatchCwd(wsList, targetCwd, targetWsLabel);
          crossWorkspaceConfirmed = !sameWorkspaceConfirmed;
        }
      }
      if (!crossWorkspaceConfirmed && myJumpSeq === jumpActionSeq) {
        const nextOverride = targetId === nativeId ? '' : targetId;
        const clearedMismatch = Boolean(targetId === nativeId && workspaceMismatchNativeId === nativeId);
        const convChanged = selectedConvOverride !== nextOverride || clearedMismatch;
        const scopeChanged = currentScope !== 'conversation';
        selectedConvOverride = nextOverride;
        if (clearedMismatch) {
          workspaceMismatchNativeId = '';
          workspaceMismatchNativeCwd = '';
          workspaceMismatchNativeWsLabel = '';
        }
        pendingCustomOverrideConvId = '';
        sawOutOfOrderWatchdogAction = false;
        ++watchdogActionSeq;
        ++searchRequestSeq;
        if (scopeChanged) {
          applyScopeSelection('conversation');
        }
        if (convChanged || scopeChanged) {
          ++hostSwitchEpoch;
          ++refreshSeq;
          lastObservedWatchdogIncidentKey = '';
          resetManualWarmState();
          resetHandoffDrawerTargetMode();
          clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
          resetPanelGuidanceState();
          updateWatchdogIncidentButtons();
          renderSessionSwitcher(cachedWatchdog);
        }
      }

      try {
        ++refreshSeq;
        const reqHostEpoch = hostSwitchEpoch;
        const bodyPayload = {
          scope: currentScope,
          conversationId: targetId,
          conversationConfirmed: currentScope === 'conversation' && !crossWorkspaceConfirmed,
          ...(window.sidecar ? { fromSidecarHost: true } : {}),
          action: 'focusConversation'
        };
        if (sameWorkspaceConfirmed) {
          bodyPayload.skipOsFocus = true;
        }
        const res = await apiFetch('/api/watchdog/action', {
          method: 'POST',
          body: JSON.stringify(bodyPayload)
        });
        if (res.ok) {
          const data = await res.json();
          syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
          const createdJumpId = data?.pendingJump?.jumpId || '';
          if (createdJumpId) {
            rememberBoundedId(localOriginatedJumpIds, createdJumpId);
            if (sameWorkspaceConfirmed) {
              rememberBoundedId(consumedJumpIds, createdJumpId);
              await ackPendingJumpOnServer(createdJumpId);
            }
          }
          if (data && data.status && !crossWorkspaceConfirmed && myJumpSeq === jumpActionSeq && hostSwitchEpoch === reqHostEpoch) {
            renderWatchdogCard(
              { ...data.status, scope: data.status.scope || currentScope, _hostEpoch: reqHostEpoch },
              { expectedEpoch: reqHostEpoch }
            );
          }
        }
      } catch (e) {
        console.error(e);
      }

      if (myJumpSeq === jumpActionSeq) {
        refreshData(false, { queueIfInFlight: true });
      }
      return { ok: true, conversationId: targetId };
    }

    async function consumePendingJumpIfEligible(wd) {
      const pj = wd && wd.pendingJump && typeof wd.pendingJump === 'object' ? wd.pendingJump : null;
      if (!pj || !pj.jumpId || !pj.conversationId) {
        clearPendingJumpFallbackTimer();
        return false;
      }
      if (consumedJumpIds.has(pj.jumpId) || claimingJumpIds.has(pj.jumpId)) {
        return false;
      }
      if (typeof window.sidecar?.ui?.toggleConversation !== 'function') {
        return false;
      }
      if (localOriginatedJumpIds.has(pj.jumpId)) {
        const startJumpSeq = jumpActionSeq;
        const startHostEpoch = hostSwitchEpoch;
        const wsList = await resolveHostWorkspacePaths();
        if (jumpActionSeq !== startJumpSeq || hostSwitchEpoch !== startHostEpoch) {
          return false;
        }
        if (pj.cwd && doesWorkspaceMatchCwd(wsList, pj.cwd, pj.workspaceLabel || '')) {
          rememberBoundedId(consumedJumpIds, pj.jumpId);
          const nativeId = getNativeHostConversationId();
          const nextOverride = pj.conversationId === nativeId ? '' : pj.conversationId;
          const clearedMismatch = Boolean(pj.conversationId === nativeId && workspaceMismatchNativeId === nativeId);
          const changedConv = selectedConvOverride !== nextOverride || clearedMismatch;
          const changedScope = currentScope !== 'conversation';
          if (changedScope) {
            applyScopeSelection('conversation');
          }
          if (changedConv || changedScope) {
            selectedConvOverride = nextOverride;
            if (clearedMismatch) {
              workspaceMismatchNativeId = '';
              workspaceMismatchNativeCwd = '';
              workspaceMismatchNativeWsLabel = '';
            }
            pendingCustomOverrideConvId = '';
            sawOutOfOrderWatchdogAction = false;
            ++hostSwitchEpoch;
            ++watchdogActionSeq;
            ++searchRequestSeq;
            ++refreshSeq;
            lastObservedWatchdogIncidentKey = '';
            resetManualWarmState();
            resetHandoffDrawerTargetMode();
            clearHandoffSnapshot({ resetPreview: true, reloadIfOpen: handoffDrawerOpen });
            resetPanelGuidanceState();
            updateWatchdogIncidentButtons();
            renderSessionSwitcher(cachedWatchdog);
          }
          await ackPendingJumpOnServer(pj.jumpId);
          if (changedConv || changedScope) {
            refreshData(false, { queueIfInFlight: true });
          }
        }
        return false;
      }

      claimingJumpIds.add(pj.jumpId);
      try {
        const wsList = await resolveHostWorkspacePaths();
        if (consumedJumpIds.has(pj.jumpId)) return false;

        if (pj.cwd && wsList.length > 0) {
          const matchKind = classifyWorkspaceCwdMatch(wsList, pj.cwd, pj.workspaceLabel || '');
          const isWindowFocused = typeof document?.hasFocus !== 'function' || document.hasFocus();
          if (matchKind === 'exact' || (matchKind === 'ancestor' && isWindowFocused)) {
            clearPendingJumpFallbackTimer();
            await jumpToConversation(pj.conversationId, {
              fromPendingJump: true,
              jumpId: pj.jumpId,
              cwd: pj.cwd,
              workspaceLabel: pj.workspaceLabel || ''
            });
            return true;
          }
        }
      } finally {
        claimingJumpIds.delete(pj.jumpId);
      }

      if (typeof document !== 'undefined' && document.hidden === true) {
        return false;
      }
      if (pendingJumpFallbackId === pj.jumpId && pendingJumpFallbackTimer !== null) {
        return false;
      }
      clearPendingJumpFallbackTimer();
      const targetJumpId = pj.jumpId;
      pendingJumpFallbackId = targetJumpId;
      pendingJumpFallbackTimer = setTimeout(async () => {
        pendingJumpFallbackTimer = null;
        pendingJumpFallbackId = '';
        if (consumedJumpIds.has(targetJumpId) || localOriginatedJumpIds.has(targetJumpId)) return;
        try {
          const checkRes = await apiFetch('/api/watchdog', {
            method: 'POST',
            body: JSON.stringify({
              scope: currentScope,
              conversationId: getActiveConversationId(),
              conversationConfirmed: isCurrentConversationConfirmed(),
              ...(window.sidecar ? { fromSidecarHost: true } : {})
            })
          });
          if (!checkRes.ok) return;
          const latestWd = await checkRes.json();
          const latestPj = latestWd?.pendingJump;
          if (!latestPj || latestPj.jumpId !== targetJumpId || !latestPj.conversationId) {
            return;
          }
          await jumpToConversation(latestPj.conversationId, {
            fromPendingJump: true,
            jumpId: latestPj.jumpId,
            cwd: latestPj.cwd || '',
            workspaceLabel: latestPj.workspaceLabel || ''
          });
        } catch {}
      }, 1200);
      return false;
    }

    function findJumpTargetEl(startEl) {
      if (!startEl) return null;
      if (typeof startEl.closest === 'function') {
        return startEl.closest('[data-jump-conv]');
      }
      let curEl = startEl;
      while (curEl && curEl !== document) {
        if (curEl.dataset && curEl.dataset.jumpConv) return curEl;
        if (typeof curEl.getAttribute === 'function') {
          const attr = curEl.getAttribute('data-jump-conv');
          if (attr) return curEl;
        }
        curEl = curEl.parentElement || curEl.parentNode || null;
      }
      return null;
    }

    function handleWatchdogJumpEvent(ev) {
      if (!ev) return;
      if (ev.type === 'keydown' && ev.key !== 'Enter' && ev.key !== ' ') {
        return;
      }
      const pill = findJumpTargetEl(ev.target);
      if (!pill) return;
      const convId =
        (pill.dataset && pill.dataset.jumpConv) ||
        (typeof pill.getAttribute === 'function' ? pill.getAttribute('data-jump-conv') : '') ||
        '';
      const cwd =
        (pill.dataset && pill.dataset.jumpCwd) ||
        (typeof pill.getAttribute === 'function' ? pill.getAttribute('data-jump-cwd') : '') ||
        '';
      const workspaceLabel =
        (pill.dataset && pill.dataset.jumpWs) ||
        (typeof pill.getAttribute === 'function' ? pill.getAttribute('data-jump-ws') : '') ||
        '';
      if (!convId) return;
      if (ev.type === 'keydown' && typeof ev.preventDefault === 'function') {
        ev.preventDefault();
      }
      jumpToConversation(convId, { cwd, workspaceLabel, pillEl: pill });
    }

    function bindWatchdogJumpListeners() {
      for (const id of ['wd-other-alerts', 'wd-session-switcher']) {
        const el = document.getElementById(id);
        if (el && typeof el.addEventListener === 'function') {
          el.addEventListener('click', handleWatchdogJumpEvent);
          el.addEventListener('keydown', handleWatchdogJumpEvent);
        }
      }
    }

    async function copyWatchdogRescueBrief() {
      const btn = document.getElementById('wd-copy-rescue-btn');
      syncNativeHostConversation({ reloadIfOpen: false });
      updateWatchdogIncidentButtons();
      if (!isWatchdogIncidentAlignedWithTarget()) {
        return;
      }
      const effectiveNativeId = getEffectiveNativeConversationId();
      const activeConv = selectedConvOverride || effectiveNativeId || (!window.sidecar ? inferredFallbackConvId : '');
      const rescue = getMatchingRescueBrief();
      const reqIncidentKey = getCurrentWatchdogIncidentKey();
      const reqHostEpoch = hostSwitchEpoch;
      const reqScope = currentScope;
      const reqStallConvId = reqScope !== 'conversation' ? getCurrentWatchdogCardConversationId() : '';
      if (reqScope !== 'conversation' && (!reqStallConvId || !reqIncidentKey)) {
        return;
      }
      const startedWithDrawerOpen = handoffDrawerOpen;
      const startedWithDrawerTargeted = handoffDrawerTargetedAlert;
      const startedWithDrawerTargetedConvId = handoffDrawerTargetedConvId;
      const reqDrawerSelectionSeq = handoffDrawerSelectionSeq;
      const reqFetchSeq = handoffFetchSeq;
      let md = rescue?.markdown || '';
      if (!md) {
        const myCopySeq = ++rescueCopySeq;
        const confirmed = isCurrentConversationConfirmed();
        const confirmedConv = getConfirmedConversationId();
        const convId = reqScope === 'conversation' ? (confirmed ? confirmedConv : activeConv) : '';
        const matchingInFlight =
          handoffInFlightRequest &&
          handoffInFlightRequest.rawPromise &&
          handoffInFlightRequest.scope === reqScope &&
          handoffInFlightRequest.hostEpoch === reqHostEpoch &&
          handoffInFlightRequest.confirmed === confirmed &&
          handoffInFlightRequest.confirmedConv === confirmedConv &&
          (handoffInFlightRequest.conversationId || '') === convId &&
          (handoffInFlightRequest.stallConversationId || '') === reqStallConvId &&
          (handoffInFlightRequest.incidentKey || '') === (reqIncidentKey || '')
            ? handoffInFlightRequest
            : null;
        const reusedInFlight = Boolean(matchingInFlight);
        let data = null;
        try {
          if (matchingInFlight) {
            data = await matchingInFlight.rawPromise;
          } else {
            const res = await apiFetch('/api/handoff', {
              method: 'POST',
              body: JSON.stringify({
                scope: reqScope,
                conversationId: convId,
                ...(reqStallConvId ? { stallConversationId: reqStallConvId } : {}),
                mode: 'agent',
                includeStall: true,
                conversationConfirmed: confirmed,
                ...(window.sidecar ? { fromSidecarHost: true } : {})
              })
            });
            if (res.ok) {
              data = await res.json();
            }
          }
        } catch {}
        if (data && typeof data === 'object' && data.ok !== false) {
          syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
          const curIncidentKey = getCurrentWatchdogIncidentKey();
          const curCardConvId = getCurrentWatchdogCardConversationId();
          const hasDataIncidentKey = Boolean(typeof data.incidentKey === 'string');
          const dataIncidentKey = hasDataIncidentKey ? data.incidentKey : '';
          const dataStallConvId = typeof data?.stallConversationId === 'string' ? data.stallConversationId : '';
          const recoveredMismatch =
            ((reqScope === 'conversation' && confirmed) || Boolean(reqStallConvId)) &&
            hasDataIncidentKey &&
            dataIncidentKey === '' &&
            curIncidentKey !== '';
          const targetedStallMismatch =
            Boolean(reqStallConvId) &&
            (dataStallConvId !== reqStallConvId || dataIncidentKey !== curIncidentKey);
          const serverIncidentMismatch =
            recoveredMismatch ||
            targetedStallMismatch ||
            Boolean(dataIncidentKey && dataIncidentKey !== curIncidentKey);
          const stillTargetsRequest =
            myCopySeq === rescueCopySeq &&
            hostSwitchEpoch === reqHostEpoch &&
            currentScope === reqScope &&
            isCurrentConversationConfirmed() === confirmed &&
            getConfirmedConversationId() === confirmedConv &&
            isWatchdogIncidentAlignedWithTarget({ requireActive: Boolean(reqStallConvId || reqIncidentKey) }) &&
            curIncidentKey === reqIncidentKey &&
            (!reqStallConvId || curCardConvId === reqStallConvId);
          if (
            !stillTargetsRequest ||
            !isHandoffPayloadAttributionValid(data, {
              expectedScope: reqScope,
              expectedConfirmed: confirmed,
              expectedConfirmedConv: confirmedConv,
              requireScope: true,
              requireDisplayAnchor: true
            })
          ) {
            return;
          }
          if (serverIncidentMismatch) {
            refreshData(false);
            return;
          }
          md = typeof data.markdown === 'string' ? data.markdown : '';
          const canUpdateOpenDrawer = Boolean(
            !reusedInFlight &&
              md &&
              startedWithDrawerOpen &&
              handoffDrawerOpen &&
              !handoffLoading &&
              handoffDrawerSelectionSeq === reqDrawerSelectionSeq &&
              handoffFetchSeq === reqFetchSeq &&
              (!reqStallConvId ||
                (startedWithDrawerTargeted &&
                  handoffDrawerTargetedAlert &&
                  !handoffDrawerTargetedEnded &&
                  (!startedWithDrawerTargetedConvId || startedWithDrawerTargetedConvId === reqStallConvId) &&
                  (!handoffDrawerTargetedConvId || handoffDrawerTargetedConvId === reqStallConvId)))
          );
          if (canUpdateOpenDrawer) {
            ++handoffFetchSeq;
            handoffInFlightRequest = null;
            const resolvedRescueIncidentKey =
              ((reqScope === 'conversation' && confirmed) || Boolean(reqStallConvId)) && hasDataIncidentKey
                ? dataIncidentKey
                : dataIncidentKey || curIncidentKey;
            applyHandoffSnapshot(data, {
              source: 'rescue_api',
              scope: reqScope,
              expectedConfirmed: confirmed,
              expectedConfirmedConv: confirmedConv,
              incidentKey: resolvedRescueIncidentKey,
              ...(reqStallConvId ? { stallConversationId: dataStallConvId } : {})
            });
          }
        }
      }
      if (!md) return;
      const copied = await copyTextToClipboard(md);
      if (btn) {
        btn.textContent = copied ? t('copiedBtn') : t('copyFailedBtn');
        if (wdCopyResetTimer !== null) clearTimeout(wdCopyResetTimer);
        wdCopyResetTimer = setTimeout(() => {
          btn.textContent = t('wdCopyRescueBtn');
          wdCopyResetTimer = null;
        }, 2000);
      }
    }

    function openWatchdogRescueDrawer() {
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      updateWatchdogIncidentButtons();
      if (!isWatchdogIncidentAlignedWithTarget()) {
        return;
      }
      const rescue = getMatchingRescueBrief();
      if (rescue && rescue.markdown) {
        resetHandoffDrawerTargetMode();
        ++handoffFetchSeq;
        const drawer = document.getElementById('kv-handoff-drawer');
        if (drawer) {
          handoffDrawerOpen = true;
          drawer.classList.remove('hidden');
        }
        const rescueIncidentKey = rescue.incidentKey || getCurrentWatchdogIncidentKey();
        applyHandoffSnapshot(rescue, {
          source: 'rescue',
          scope: 'conversation',
          expectedConfirmed: isCurrentConversationConfirmed(),
          expectedConfirmedConv: getConfirmedConversationId(),
          incidentKey: rescueIncidentKey
        });
        if (drawer && typeof drawer.scrollIntoView === 'function') {
          drawer.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
        }
        return;
      }
      if (currentScope !== 'conversation') {
        const activeTarget = getActiveWatchdogCardTarget();
        if (!activeTarget.stallConversationId || !activeTarget.incidentKey) {
          return;
        }
        const drawer = document.getElementById('kv-handoff-drawer');
        if (drawer) {
          handoffDrawerOpen = true;
          drawer.classList.remove('hidden');
        }
        handoffDrawerTargetedAlert = true;
        handoffDrawerTargetedConvId = activeTarget.stallConversationId;
        handoffDrawerTargetedEnded = false;
        ++handoffDrawerSelectionSeq;
        loadHandoffBrief({
          forceRefresh: true,
          stallConversationId: activeTarget.stallConversationId,
          expectedIncidentKey: activeTarget.incidentKey
        });
        if (drawer && typeof drawer.scrollIntoView === 'function') {
          drawer.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
        }
        return;
      }
      toggleHandoffDrawer(true);
    }

    async function sendWatchdogAction(payload) {
      const act = payload?.action || '';
      const isIncidentAct = act === 'ack' || act === 'snooze' || act === 'clear' || act === 'markIdle';
      const isManualWarmAct = act === 'manualTtlKeepalive';
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      updateWatchdogIncidentButtons();
      if (
        isIncidentAct &&
        !isWatchdogIncidentAlignedWithTarget({ requireActive: act === 'ack' || act === 'snooze' })
      ) {
        return { ok: false, cancelled: true, reason: 'watchdog_target_unaligned' };
      }
      if (
        isManualWarmAct &&
        (!isCurrentConversationConfirmed() ||
          !payload?.conversationId ||
          payload.conversationId !== getConfirmedConversationId())
      ) {
        return { ok: false, cancelled: true, reason: 'manual_warm_target_unaligned' };
      }

      const reqActionSeq = ++watchdogActionSeq;
      latestStartedWatchdogActionSeq = reqActionSeq;
      inFlightWatchdogActionCount += 1;
      if (inFlightWatchdogActionCount > 1) {
        sawOutOfOrderWatchdogAction = true;
      }
      ++refreshSeq;
      const reqScope = currentScope;
      const reqNativeId = getNativeHostConversationId();
      const reqHostEpoch = hostSwitchEpoch;
      const activeId = getActiveConversationId();
      const confirmedId = getConfirmedConversationId();
      const curWd = cachedWatchdog?.current || null;
      const fallbackPrimaryConv =
        cachedWatchdog?.ttlKeepalive?.conversationId ||
        (!curWd?.isSubagent ? curWd?.conversationId : '') ||
        '';
      const convId = isIncidentAct
        ? (curWd?.conversationId || '')
        : (activeId || (window.sidecar ? '' : fallbackPrimaryConv));
      const confirmed = isIncidentAct
        ? Boolean(reqScope === 'conversation' && confirmedId && convId === confirmedId)
        : isCurrentConversationConfirmed();
      try {
        const res = await apiFetch('/api/watchdog/action', {
          method: 'POST',
          body: JSON.stringify({
            scope: reqScope,
            conversationId: convId,
            conversationConfirmed: confirmed,
            ...payload,
            ...(window.sidecar ? { fromSidecarHost: true } : {})
          })
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
        if (
          reqActionSeq !== watchdogActionSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          currentScope !== reqScope ||
          getNativeHostConversationId() !== reqNativeId ||
          (isIncidentAct &&
            (isCurrentConversationConfirmed() !== confirmed ||
              (confirmed && getConfirmedConversationId() !== convId)))
        ) {
          if (latestStartedWatchdogActionSeq === watchdogActionSeq) {
            sawOutOfOrderWatchdogAction = true;
          }
          return data;
        }
        latestAppliedWatchdogActionSeq = reqActionSeq;
        pendingCustomOverrideConvId = '';
        if (inFlightWatchdogActionCount > 1 && latestStartedWatchdogActionSeq === watchdogActionSeq) {
          sawOutOfOrderWatchdogAction = true;
        }
        if (data && data.status) {
          const nextWd = { ...data.status, scope: data.status.scope || reqScope, _hostEpoch: reqHostEpoch };
          if (
            data.status.enabled === false ||
            payload?.action === 'clear' ||
            payload?.action === 'markIdle' ||
            (data.status.current &&
              data.status.current.phase === 'IDLE' &&
              data.status.current.subphase !== 'stopped_bg_pending')
          ) {
            if (cachedKv) cachedKv.conversationActive = false;
            if (kvTtlState) kvTtlState.conversationActive = false;
          }
          if (cachedKv && data.status.ttlKeepalive && shouldAcceptKeepalivePayload(data.status.ttlKeepalive)) {
            cachedKv.ttlKeepalive = data.status.ttlKeepalive;
          }
          renderWatchdogCard(nextWd, { expectedEpoch: reqHostEpoch });
        } else {
          refreshData(false);
        }
        return data;
      } catch (err) {
        if (
          (reqActionSeq !== watchdogActionSeq || inFlightWatchdogActionCount > 1) &&
          latestStartedWatchdogActionSeq === watchdogActionSeq
        ) {
          sawOutOfOrderWatchdogAction = true;
        }
        throw err;
      } finally {
        inFlightWatchdogActionCount = Math.max(0, inFlightWatchdogActionCount - 1);
        if (inFlightWatchdogActionCount === 0) {
          pendingCustomOverrideConvId = '';
          if (sawOutOfOrderWatchdogAction && latestStartedWatchdogActionSeq === watchdogActionSeq) {
            sawOutOfOrderWatchdogAction = false;
            refreshData(true);
          }
        }
      }
    }

    async function snoozeWatchdogAlert() {
      try {
        await sendWatchdogAction({ action: 'ack', snoozeSec: 300 });
      } catch (e) {
        console.error(e);
      }
    }

    async function markWatchdogIdle() {
      try {
        await sendWatchdogAction({ action: 'clear' });
      } catch (e) {
        console.error(e);
      }
    }

    async function toggleWatchdogEnabled() {
      const btn = document.getElementById('wd-enable-btn');
      const next = btn?.dataset?.enabled !== '1';
      try {
        await sendWatchdogAction({ action: 'setEnabled', enabled: next });
      } catch (e) {
        console.error(e);
      }
    }

    async function toggleWatchdogNotify() {
      const btn = document.getElementById('wd-notify-btn');
      const next = btn?.dataset?.enabled !== '1';
      try {
        await sendWatchdogAction({ action: 'setDesktopNotify', enabled: next });
      } catch (e) {
        console.error(e);
      }
    }

    let cachedRemoteNotify = null;
    let remoteNotifyDirty = false;
    let remoteNotifyPendingClearToken = false;
    let remoteNotifyPendingClearUrl = false;
    let remoteNotifyDraftEnabled = false;
    let remoteNotifyDraftEvents = ['stall', 'safety_monitor', 'watermark_critical', 'keepalive_exhausted'];
    const REMOTE_NOTIFY_EVENT_KEYS = ['stall', 'safety_monitor', 'watermark_critical', 'keepalive_exhausted'];

    function markRemoteNotifyDirty() {
      remoteNotifyDirty = true;
    }

    function getRemoteChannelLabel(ch) {
      const map = {
        webhook: 'rnChannelWebhook',
        telegram: 'rnChannelTelegram',
        feishu: 'rnChannelFeishu',
        dingtalk: 'rnChannelDingtalk',
        bark: 'rnChannelBark',
        ntfy: 'rnChannelNtfy'
      };
      return t(map[ch] || 'rnChannelWebhook');
    }

    function setClassFlag(el, cls, on) {
      if (!el || !el.classList) return;
      if (on) el.classList.add(cls);
      else el.classList.remove(cls);
    }

    function syncRemoteChannelFields(channel) {
      const ch = channel || 'webhook';
      const urlRow = document.getElementById('rn-url-row');
      const urlLabel = document.getElementById('rn-url-label');
      const urlInput = document.getElementById('rn-url-input');
      const tokenRow = document.getElementById('rn-token-row');
      const tokenLabel = document.getElementById('rn-token-label');
      const targetRow = document.getElementById('rn-target-row');
      const targetLabel = document.getElementById('rn-target-label');
      const targetInput = document.getElementById('rn-target-input');

      setClassFlag(urlRow, 'hidden', ch === 'telegram');
      if (urlLabel) {
        urlLabel.textContent = ch === 'bark' || ch === 'ntfy' ? t('rnUrlServerLabel') : t('rnUrlLabel');
      }
      if (urlInput) {
        urlInput.placeholder =
          ch === 'bark' ? t('rnUrlBarkPlaceholder') : ch === 'ntfy' ? t('rnUrlNtfyPlaceholder') : t('rnUrlPlaceholder');
      }

      if (tokenRow && tokenRow.classList) tokenRow.classList.remove('hidden');
      if (tokenLabel) {
        tokenLabel.textContent =
          ch === 'telegram'
            ? t('rnTokenBotLabel')
            : ch === 'bark'
              ? t('rnTokenBarkLabel')
              : ch === 'ntfy'
                ? t('rnTokenBearerLabel')
                : t('rnTokenSecretLabel');
      }

      const showTarget = ch === 'telegram' || ch === 'ntfy';
      setClassFlag(targetRow, 'hidden', !showTarget);
      if (targetLabel) {
        targetLabel.textContent = ch === 'ntfy' ? t('rnTargetTopicLabel') : t('rnTargetChatLabel');
      }
      if (targetInput) {
        targetInput.placeholder = ch === 'ntfy' ? t('rnTargetTopicPlaceholder') : t('rnTargetChatPlaceholder');
      }
    }

    function renderRemoteNotifyEventChips() {
      for (const evKey of REMOTE_NOTIFY_EVENT_KEYS) {
        const btn = document.getElementById(`rn-ev-${evKey}`);
        if (!btn) continue;
        const on = remoteNotifyDraftEvents.includes(evKey);
        if (btn.dataset) btn.dataset.enabled = on ? '1' : '0';
        setClassFlag(btn, 'is-on', on);
      }
    }

    function setRemoteNotifyStatusMessage(msg, kind = '') {
      const el = document.getElementById('rn-status-msg');
      if (!el) return;
      if (!msg) {
        el.textContent = '';
        el.className = 'rn-status-msg hidden';
        return;
      }
      el.textContent = msg;
      el.className = `rn-status-msg${kind === 'ok' ? ' is-ok' : kind === 'err' ? ' is-err' : ''}`;
    }

    function renderRemoteNotifySavedHints(rn, activeChannel) {
      const sameChannel = !rn || activeChannel === (rn.channel || 'webhook');
      const envLocked = Boolean(rn?.envLocked);

      const urlHint = document.getElementById('rn-url-hint');
      const urlClearBtn = document.getElementById('rn-url-clear-btn');
      const hasUrlVisible = Boolean(sameChannel && rn?.hasUrl && rn?.urlPreview && !remoteNotifyPendingClearUrl);
      if (urlHint) {
        urlHint.textContent = hasUrlVisible ? rn.urlPreview : '';
        setClassFlag(urlHint, 'hidden', !hasUrlVisible);
      }
      setClassFlag(urlClearBtn, 'hidden', !hasUrlVisible || envLocked);

      const tokenSaved = document.getElementById('rn-token-saved');
      const tokenClearBtn = document.getElementById('rn-token-clear-btn');
      const hasTokenVisible = Boolean(sameChannel && rn?.hasToken && !remoteNotifyPendingClearToken);
      setClassFlag(tokenSaved, 'hidden', !hasTokenVisible);
      setClassFlag(tokenClearBtn, 'hidden', !hasTokenVisible || envLocked);

      const targetHint = document.getElementById('rn-target-hint');
      const hasTargetVisible = Boolean(sameChannel && rn?.hasTarget && rn?.targetPreview);
      if (targetHint) {
        targetHint.textContent = hasTargetVisible ? rn.targetPreview : '';
        setClassFlag(targetHint, 'hidden', !hasTargetVisible);
      }
    }

    function applyRemoteNotifyLockState(envLocked) {
      const locked = Boolean(envLocked);
      const ids = [
        'rn-enable-btn',
        'rn-channel-select',
        'rn-cooldown-input',
        'rn-url-input',
        'rn-token-input',
        'rn-target-input',
        'rn-save-btn'
      ];
      for (const id of ids) {
        const el = document.getElementById(id);
        if (el) el.disabled = locked;
      }
      for (const evKey of REMOTE_NOTIFY_EVENT_KEYS) {
        const btn = document.getElementById(`rn-ev-${evKey}`);
        if (btn) btn.disabled = locked;
      }
    }

    function renderRemoteNotifyPanel(rn, { forceLabelsOnly = false } = {}) {
      if (!rn || typeof rn !== 'object') return;
      cachedRemoteNotify = rn;

      const pill = document.getElementById('rn-status-pill');
      const overrideBadge = document.getElementById('rn-override-badge');
      const circuit = rn.circuit || null;
      if (pill) {
        if (!rn.enabled) {
          pill.textContent = t('rnStatusOff');
          pill.className = 'meta-tag';
        } else if (circuit && circuit.state === 'open') {
          pill.textContent = t('rnStatusCircuitOpen', { s: circuit.retryInSec || 60 });
          pill.className = 'meta-tag is-warn';
        } else if (!rn.configured) {
          pill.textContent = t('rnStatusUnconfigured');
          pill.className = 'meta-tag is-warn';
        } else {
          pill.textContent = t('rnStatusOn', { ch: getRemoteChannelLabel(rn.channel) });
          pill.className = 'meta-tag is-ok';
        }
      }
      if (overrideBadge) {
        if (rn.envLocked) {
          overrideBadge.textContent = t('rnEnvLockedBadge');
          setClassFlag(overrideBadge, 'hidden', false);
        } else {
          overrideBadge.textContent = '';
          setClassFlag(overrideBadge, 'hidden', true);
        }
      }

      const details = document.getElementById('remote-notify-details');
      const shouldSyncInputs = !forceLabelsOnly && !(details && details.open && remoteNotifyDirty);
      if (shouldSyncInputs) {
        remoteNotifyDirty = false;
        remoteNotifyDraftEnabled = Boolean(rn.enabled);
        remoteNotifyDraftEvents = Array.isArray(rn.events) ? [...rn.events] : [...REMOTE_NOTIFY_EVENT_KEYS];
        remoteNotifyPendingClearToken = false;
        remoteNotifyPendingClearUrl = false;
        const chSel = document.getElementById('rn-channel-select');
        if (chSel && rn.channel) chSel.value = rn.channel;
        const cdInput = document.getElementById('rn-cooldown-input');
        if (cdInput && Number.isFinite(Number(rn.cooldownSec))) cdInput.value = String(rn.cooldownSec);
        const urlEl = document.getElementById('rn-url-input');
        const tokEl = document.getElementById('rn-token-input');
        const tgtEl = document.getElementById('rn-target-input');
        if (urlEl) urlEl.value = '';
        if (tokEl) tokEl.value = '';
        if (tgtEl) tgtEl.value = '';
      }

      const activeChannel = document.getElementById('rn-channel-select')?.value || rn.channel || 'webhook';
      renderRemoteNotifySavedHints(rn, activeChannel);
      applyRemoteNotifyLockState(rn.envLocked);
      updateFeaturePill('rn-enable-btn', t('rnEnableLabel'), remoteNotifyDraftEnabled);
      renderRemoteNotifyEventChips();
      syncRemoteChannelFields(activeChannel);
    }

    function onRemoteNotifyChannelChange() {
      remoteNotifyDirty = true;
      remoteNotifyPendingClearToken = false;
      remoteNotifyPendingClearUrl = false;
      const ch = document.getElementById('rn-channel-select')?.value || 'webhook';
      syncRemoteChannelFields(ch);
      renderRemoteNotifySavedHints(cachedRemoteNotify, ch);
    }

    function toggleRemoteNotifyEnabled() {
      if (cachedRemoteNotify?.envLocked) return;
      remoteNotifyDirty = true;
      remoteNotifyDraftEnabled = !remoteNotifyDraftEnabled;
      updateFeaturePill('rn-enable-btn', t('rnEnableLabel'), remoteNotifyDraftEnabled);
    }

    function toggleRemoteNotifyEvent(evKey) {
      if (cachedRemoteNotify?.envLocked) return;
      if (!REMOTE_NOTIFY_EVENT_KEYS.includes(evKey)) return;
      remoteNotifyDirty = true;
      const idx = remoteNotifyDraftEvents.indexOf(evKey);
      if (idx >= 0) remoteNotifyDraftEvents.splice(idx, 1);
      else remoteNotifyDraftEvents.push(evKey);
      renderRemoteNotifyEventChips();
    }

    function clearRemoteNotifyUrl() {
      if (cachedRemoteNotify?.envLocked) return;
      remoteNotifyDirty = true;
      remoteNotifyPendingClearUrl = true;
      const urlInput = document.getElementById('rn-url-input');
      if (urlInput) urlInput.value = '';
      const urlHint = document.getElementById('rn-url-hint');
      const urlClearBtn = document.getElementById('rn-url-clear-btn');
      if (urlHint) urlHint.textContent = '';
      setClassFlag(urlHint, 'hidden', true);
      setClassFlag(urlClearBtn, 'hidden', true);
    }

    function clearRemoteNotifyToken() {
      if (cachedRemoteNotify?.envLocked) return;
      remoteNotifyDirty = true;
      remoteNotifyPendingClearToken = true;
      const tokenInput = document.getElementById('rn-token-input');
      if (tokenInput) tokenInput.value = '';
      const tokenSaved = document.getElementById('rn-token-saved');
      const tokenClearBtn = document.getElementById('rn-token-clear-btn');
      setClassFlag(tokenSaved, 'hidden', true);
      setClassFlag(tokenClearBtn, 'hidden', true);
    }

    async function saveRemoteNotifyConfig() {
      if (cachedRemoteNotify?.envLocked) {
        setRemoteNotifyStatusMessage(t('rnEnvLockedNotice'), 'err');
        return;
      }
      const ch = document.getElementById('rn-channel-select')?.value || 'webhook';
      const urlVal = (document.getElementById('rn-url-input')?.value || '').trim();
      const tokenVal = (document.getElementById('rn-token-input')?.value || '').trim();
      const targetVal = (document.getElementById('rn-target-input')?.value || '').trim();
      const cdRaw = Number(document.getElementById('rn-cooldown-input')?.value || 300);
      const cooldownSec = Number.isFinite(cdRaw) ? Math.min(3600, Math.max(30, Math.floor(cdRaw))) : 300;
      const payload = {
        action: 'save',
        enabled: remoteNotifyDraftEnabled,
        channel: ch,
        events: [...remoteNotifyDraftEvents],
        cooldownSec
      };
      if (remoteNotifyPendingClearUrl && !urlVal) payload.clearUrl = true;
      else if (urlVal) payload.url = urlVal;
      if (remoteNotifyPendingClearToken && !tokenVal) payload.clearToken = true;
      else if (tokenVal) payload.token = tokenVal;
      if (targetVal) payload.target = targetVal;

      setRemoteNotifyStatusMessage('');
      try {
        const res = await apiFetch('/api/remote-notify', {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        const body = await res.json().catch(() => ({}));
        if (!res.ok || body.ok === false) {
          setRemoteNotifyStatusMessage(t('rnSaveFailMsg', { err: body.error || `HTTP ${res.status}` }), 'err');
          return;
        }
        remoteNotifyDirty = false;
        remoteNotifyPendingClearToken = false;
        remoteNotifyPendingClearUrl = false;
        const urlEl = document.getElementById('rn-url-input');
        const tokEl = document.getElementById('rn-token-input');
        const tgtEl = document.getElementById('rn-target-input');
        if (urlEl) urlEl.value = '';
        if (tokEl) tokEl.value = '';
        if (tgtEl) tgtEl.value = '';
        if (body.remoteNotify) renderRemoteNotifyPanel(body.remoteNotify);
        setRemoteNotifyStatusMessage(t('rnSavedMsg'), 'ok');
      } catch (e) {
        setRemoteNotifyStatusMessage(t('rnSaveFailMsg', { err: e?.message || 'network error' }), 'err');
      }
    }

    async function sendTestRemoteNotify() {
      const btn = document.getElementById('rn-test-btn');
      if (btn) {
        btn.disabled = true;
        btn.textContent = t('rnTestingBtn');
      }
      setRemoteNotifyStatusMessage('');
      try {
        if (remoteNotifyDirty && !cachedRemoteNotify?.envLocked) {
          await saveRemoteNotifyConfig();
          if (remoteNotifyDirty) return;
        }
        const res = await apiFetch('/api/remote-notify', {
          method: 'POST',
          body: JSON.stringify({ action: 'test' })
        });
        const body = await res.json().catch(() => ({}));
        if (body.remoteNotify) renderRemoteNotifyPanel(body.remoteNotify);
        if (!res.ok || body.ok === false) {
          setRemoteNotifyStatusMessage(t('rnTestFailMsg', { err: body.error || body.reason || `HTTP ${res.status}` }), 'err');
          return;
        }
        setRemoteNotifyStatusMessage(
          t('rnTestOkMsg', { ch: getRemoteChannelLabel(body.channel || cachedRemoteNotify?.channel), ms: Number(body.latencyMs || 0) }),
          'ok'
        );
      } catch (e) {
        setRemoteNotifyStatusMessage(t('rnTestFailMsg', { err: e?.message || 'network error' }), 'err');
      } finally {
        if (btn) {
          btn.disabled = false;
          btn.textContent = t('rnTestBtn');
        }
      }
    }

    const KEEPALIVE_INTERVAL_PRESETS = [0, 240, 540, 900];
    let cachedGlobalKeepalive = { globalMaxCount: 0, fallbackMaxCount: 1, minContextPct: 15, globalIntervalSec: 0 };
    let globalKeepaliveHydrated = false;
    let globalKeepaliveMaxDirty = false;
    let globalCustomIntervalOpen = false;
    let windowCustomIntervalOpen = false;
    let minCtxActionSeq = 0;
    let inFlightMinCtxActionCount = 0;
    let globalKeepaliveActionSeq = 0;
    let inFlightGlobalKeepaliveActionCount = 0;
    let globalIntervalActionSeq = 0;
    let inFlightGlobalIntervalActionCount = 0;
    let unboundKeepaliveState = {
      enabled: false,
      maxCount: 1,
      globalMaxCount: 0,
      fallbackMaxCount: 1,
      intervalSec: 0,
      globalIntervalSec: 0,
      isCustomOverride: false,
      usedCount: 0,
      coldMissTripped: false,
      lastError: ''
    };

    function parseFiniteIntInRange(raw, min, max) {
      if (raw === null || raw === undefined || typeof raw === 'boolean' || typeof raw === 'object') return null;
      if (typeof raw === 'string' && raw.trim() === '') return null;
      const n = Number(raw);
      if (!Number.isFinite(n)) return null;
      return Math.min(max, Math.max(min, Math.floor(n)));
    }

    function bootstrapGlobalKeepaliveFromDom() {
      const btn = document.getElementById('kv-global-keepalive-btn');
      if (!btn || btn.dataset?.hydrated !== '1') return false;
      const ssrMax = parseFiniteIntInRange(btn.dataset.max, 0, 20);
      if (ssrMax === null) return false;
      const ssrFallback = parseFiniteIntInRange(btn.dataset.fallback, 1, 20) ?? (ssrMax >= 1 ? ssrMax : 1);
      const ssrInterval = normalizeKeepaliveIntervalSecClient(btn.dataset.interval, 0);
      const ssrMinPct = parseFiniteIntInRange(btn.dataset.minPct, 0, 100) ?? cachedGlobalKeepalive.minContextPct;
      globalKeepaliveHydrated = true;
      cachedGlobalKeepalive = {
        globalMaxCount: ssrMax,
        fallbackMaxCount: ssrFallback,
        minContextPct: ssrMinPct,
        globalIntervalSec: ssrInterval
      };
      unboundKeepaliveState = {
        ...unboundKeepaliveState,
        enabled: ssrMax >= 1,
        maxCount: ssrMax >= 1 ? ssrMax : ssrFallback,
        globalMaxCount: ssrMax,
        fallbackMaxCount: ssrFallback,
        intervalSec: ssrInterval,
        globalIntervalSec: ssrInterval
      };
      return true;
    }

    function markGlobalKeepaliveMaxDirty() {
      globalKeepaliveMaxDirty = true;
    }

    function syncGlobalKeepaliveMaxOnBlur() {
      globalKeepaliveMaxDirty = false;
      const maxInput = document.getElementById('kv-global-keepalive-max');
      if (!maxInput) return;
      if (!globalKeepaliveHydrated) {
        maxInput.value = '';
        return;
      }
      maxInput.value = String(cachedGlobalKeepalive.globalMaxCount);
    }

    function normalizeKeepaliveIntervalSecClient(raw, fallback = 0) {
      if (raw === null || raw === undefined || raw === '') return fallback;
      const n = Number(raw);
      if (!Number.isFinite(n)) return fallback;
      const floored = Math.floor(n);
      if (floored <= 0) return 0;
      return Math.min(3600, Math.max(60, floored));
    }

    function syncKeepaliveIntervalOptionLabels(prefix) {
      const mapping = [
        ['0', 'kvKeepaliveIntervalAuto'],
        ['240', 'kvKeepaliveInterval4m'],
        ['540', 'kvKeepaliveInterval9m'],
        ['900', 'kvKeepaliveInterval15m'],
        ['custom', 'kvKeepaliveIntervalCustom']
      ];
      for (const [suffix, key] of mapping) {
        const opt = document.getElementById(`${prefix}-opt-${suffix}`);
        if (opt) opt.textContent = t(key);
      }
    }

    function resolveActiveWindowCapTokens(explicitWinTokens) {
      const candidates = [
        explicitWinTokens,
        cachedKv?.modelProfile?.windowTokens,
        cachedKv?.ttlKeepalive?.windowTokens,
        cachedWatchdog?.ttlKeepalive?.windowTokens,
        cachedWatchdog?.current?.windowTokens
      ];
      for (const c of candidates) {
        const n = Number(c);
        if (Number.isFinite(n) && n >= 8000) return Math.floor(n);
      }
      return 200000;
    }

    function renderKeepaliveMinContextControls(rawPct, rawWinTokens) {
      const pctInput = document.getElementById('ka-min-ctx-pct-input');
      const hintEl = document.getElementById('ka-min-ctx-k-hint');
      const ctrlEl = document.getElementById('ka-min-ctx-control');
      const lblEl = document.getElementById('ka-min-ctx-label');
      const pct = Number.isFinite(Number(rawPct))
        ? Math.min(100, Math.max(0, Math.floor(Number(rawPct))))
        : cachedGlobalKeepalive.minContextPct;
      const winTokens = resolveActiveWindowCapTokens(rawWinTokens);
      if (lblEl) lblEl.textContent = t('kaMinCtxLabel');
      if (ctrlEl) ctrlEl.title = t('kaMinCtxTip');
      if (pctInput && document.activeElement !== pctInput) {
        pctInput.value = String(pct);
      }
      if (hintEl) {
        if (pct <= 0) {
          hintEl.textContent = t('kaMinCtxNoMin');
        } else {
          const minTok = Math.round((winTokens * pct) / 100);
          const kNum = Math.round(minTok / 1000);
          const kStr = kNum > 0 ? `${kNum}k` : `${(minTok / 1000).toFixed(1)}k`;
          const winK = Math.round(winTokens / 1000);
          hintEl.textContent = `≈${kStr}/${winK}k`;
        }
      }
    }

    async function changeTtlKeepaliveMinContextPct(rawVal) {
      const prevPct = cachedGlobalKeepalive.minContextPct;
      const pctInput = document.getElementById('ka-min-ctx-pct-input');
      const trimmed = rawVal === null || rawVal === undefined ? '' : String(rawVal).trim();
      if (trimmed === '' || !Number.isFinite(Number(trimmed))) {
        if (pctInput) pctInput.value = String(prevPct);
        renderKeepaliveMinContextControls(prevPct);
        return;
      }
      const parsed = Math.min(100, Math.max(0, Math.floor(Number(trimmed))));
      if (pctInput) pctInput.value = String(parsed);
      cachedGlobalKeepalive = { ...cachedGlobalKeepalive, minContextPct: parsed };
      renderKeepaliveMinContextControls(parsed);
      const myMinCtxSeq = ++minCtxActionSeq;
      inFlightMinCtxActionCount += 1;
      const expectedSeq = watchdogActionSeq + 1;
      try {
        const data = await sendWatchdogAction({
          action: 'setTtlKeepaliveMinContextPct',
          minContextPct: parsed
        });
        const effPct = data?.globalTtlKeepaliveMinContextPct ?? data?.status?.globalTtlKeepaliveMinContextPct;
        if (myMinCtxSeq === minCtxActionSeq && Number.isFinite(Number(effPct))) {
          const snapped = Math.min(100, Math.max(0, Math.floor(Number(effPct))));
          cachedGlobalKeepalive = { ...cachedGlobalKeepalive, minContextPct: snapped };
          if (pctInput) pctInput.value = String(snapped);
          renderKeepaliveMinContextControls(snapped);
        }
      } catch (e) {
        console.error(e);
        if (myMinCtxSeq === minCtxActionSeq && watchdogActionSeq === expectedSeq) {
          cachedGlobalKeepalive = { ...cachedGlobalKeepalive, minContextPct: prevPct };
          if (pctInput) pctInput.value = String(prevPct);
          renderKeepaliveMinContextControls(prevPct);
        }
      } finally {
        inFlightMinCtxActionCount = Math.max(0, inFlightMinCtxActionCount - 1);
      }
    }

    function syncGlobalKeepaliveFromPayload(
      rawGlobalMax,
      rawFallbackMax,
      rawMinContextPct,
      rawGlobalIntervalSec,
      { fromServer = false, forceApplyGlobal = false, forceApplyInterval = false } = {}
    ) {
      const parsedGlobal = parseFiniteIntInRange(rawGlobalMax, 0, 20);
      const parsedFallback = parseFiniteIntInRange(rawFallbackMax, 1, 20);
      const parsedMinPct = parseFiniteIntInRange(rawMinContextPct, 0, 100);
      const hasInterval = rawGlobalIntervalSec !== undefined && rawGlobalIntervalSec !== null && rawGlobalIntervalSec !== '';
      if (fromServer && parsedGlobal !== null) {
        globalKeepaliveHydrated = true;
      }
      const blockGlobalFromPoll = fromServer && !forceApplyGlobal && inFlightGlobalKeepaliveActionCount > 0;
      const blockIntervalFromPoll = fromServer && !forceApplyInterval && inFlightGlobalIntervalActionCount > 0;
      const nextGlobal = blockGlobalFromPoll
        ? cachedGlobalKeepalive.globalMaxCount
        : parsedGlobal !== null
          ? parsedGlobal
          : cachedGlobalKeepalive.globalMaxCount;
      const nextFallback = blockGlobalFromPoll
        ? cachedGlobalKeepalive.fallbackMaxCount
        : parsedFallback !== null
          ? parsedFallback
          : nextGlobal >= 1
            ? nextGlobal
            : cachedGlobalKeepalive.fallbackMaxCount;
      const nextMinPct =
        inFlightMinCtxActionCount > 0
          ? cachedGlobalKeepalive.minContextPct
          : parsedMinPct !== null
            ? parsedMinPct
            : cachedGlobalKeepalive.minContextPct;
      const nextGlobalInterval = blockIntervalFromPoll
        ? cachedGlobalKeepalive.globalIntervalSec
        : hasInterval
          ? normalizeKeepaliveIntervalSecClient(rawGlobalIntervalSec, cachedGlobalKeepalive.globalIntervalSec)
          : cachedGlobalKeepalive.globalIntervalSec;
      cachedGlobalKeepalive = {
        globalMaxCount: nextGlobal,
        fallbackMaxCount: nextFallback,
        minContextPct: nextMinPct,
        globalIntervalSec: nextGlobalInterval
      };
      if (!unboundKeepaliveState.isCustomOverride) {
        unboundKeepaliveState = {
          ...unboundKeepaliveState,
          enabled: nextGlobal >= 1,
          maxCount: nextGlobal >= 1 ? nextGlobal : nextFallback,
          globalMaxCount: nextGlobal,
          fallbackMaxCount: nextFallback,
          intervalSec: nextGlobalInterval,
          globalIntervalSec: nextGlobalInterval
        };
      } else {
        unboundKeepaliveState = {
          ...unboundKeepaliveState,
          globalMaxCount: nextGlobal,
          fallbackMaxCount: nextFallback,
          globalIntervalSec: nextGlobalInterval
        };
      }
      renderGlobalKeepaliveControls(nextGlobal, nextFallback, nextGlobalInterval);
      renderKeepaliveMinContextControls(nextMinPct);
    }

    function renderGlobalKeepaliveControls(rawGlobalMax, rawFallbackMax, rawGlobalIntervalSec) {
      const btn = document.getElementById('kv-global-keepalive-btn');
      const grp = document.getElementById('kv-global-keepalive-group');
      const maxInput = document.getElementById('kv-global-keepalive-max');
      const intervalSelect = document.getElementById('kv-global-keepalive-interval');
      const customWrap = document.getElementById('kv-global-keepalive-interval-custom-wrap');
      const customInput = document.getElementById('kv-global-keepalive-interval-custom');
      const parsedGlobal = parseFiniteIntInRange(rawGlobalMax, 0, 20);
      const parsedFallback = parseFiniteIntInRange(rawFallbackMax, 1, 20);
      const globalMax = parsedGlobal !== null ? parsedGlobal : cachedGlobalKeepalive.globalMaxCount;
      const fallbackMax =
        parsedFallback !== null
          ? parsedFallback
          : globalMax >= 1
            ? globalMax
            : cachedGlobalKeepalive.fallbackMaxCount;
      const globalInterval =
        rawGlobalIntervalSec !== undefined && rawGlobalIntervalSec !== null && rawGlobalIntervalSec !== ''
          ? normalizeKeepaliveIntervalSecClient(rawGlobalIntervalSec, cachedGlobalKeepalive.globalIntervalSec)
          : cachedGlobalKeepalive.globalIntervalSec;
      const label = t('kvGlobalKeepaliveLabel');
      const sep = currentLang === 'zh' ? '：' : ': ';
      syncKeepaliveIntervalOptionLabels('kv-global-keepalive-interval');
      if (!globalKeepaliveHydrated) {
        if (btn) {
          btn.disabled = true;
          if (btn.dataset) {
            btn.dataset.hydrated = '0';
          }
          btn.className = 'toggle-chip';
          btn.innerText = `${label}${sep}--`;
          btn.title = t('kvGlobalKeepaliveTip');
        }
        if (grp) {
          grp.className = 'keepalive-group keepalive-global-group';
        }
        if (maxInput) {
          maxInput.disabled = true;
          if (!globalKeepaliveMaxDirty) {
            maxInput.value = '';
          }
        }
        if (intervalSelect) {
          intervalSelect.disabled = true;
          intervalSelect.title = t('kvGlobalKeepaliveIntervalTip');
        }
        if (customWrap) {
          customWrap.className = 'keepalive-interval-custom-wrap hidden';
        }
        if (customInput) {
          customInput.disabled = true;
        }
        return;
      }
      const isOn = globalMax >= 1;
      if (btn) {
        btn.disabled = false;
        if (btn.dataset) {
          btn.dataset.hydrated = '1';
          btn.dataset.max = String(globalMax);
          btn.dataset.fallback = String(fallbackMax);
          btn.dataset.interval = String(globalInterval);
          btn.dataset.minPct = String(cachedGlobalKeepalive.minContextPct);
        }
        btn.className = isOn ? 'toggle-chip is-on' : 'toggle-chip';
        btn.innerText = isOn ? `${label}${sep}×` : `${label}${sep}${t('stateOff')}`;
        btn.title = t('kvGlobalKeepaliveTip');
      }
      if (grp) {
        grp.className = isOn
          ? 'keepalive-group keepalive-global-group is-on'
          : 'keepalive-group keepalive-global-group';
      }
      if (maxInput) {
        maxInput.disabled = false;
        if (!globalKeepaliveMaxDirty || document.activeElement !== maxInput) {
          maxInput.value = String(globalMax);
        }
      }
      const isPreset = KEEPALIVE_INTERVAL_PRESETS.includes(globalInterval);
      const showCustom = !isPreset || globalCustomIntervalOpen;
      if (intervalSelect) {
        intervalSelect.disabled = false;
        intervalSelect.title = t('kvGlobalKeepaliveIntervalTip');
        if (document.activeElement !== intervalSelect) {
          intervalSelect.value = showCustom ? 'custom' : String(globalInterval);
        }
      }
      if (customWrap) {
        customWrap.title = t('kvKeepaliveIntervalCustomTip');
        customWrap.className = showCustom
          ? 'keepalive-interval-custom-wrap'
          : 'keepalive-interval-custom-wrap hidden';
      }
      if (customInput) {
        customInput.disabled = false;
        if (!isPreset && document.activeElement !== customInput) {
          customInput.value = String(Math.max(1, Math.min(60, Math.round(globalInterval / 60))));
        }
      }
    }

    async function toggleGlobalTtlKeepalive() {
      if (!globalKeepaliveHydrated) {
        refreshData(false);
        return null;
      }
      const curGlobal = cachedGlobalKeepalive.globalMaxCount;
      const curFallback = cachedGlobalKeepalive.fallbackMaxCount;
      const nextMax = curGlobal >= 1 ? 0 : curFallback;
      return changeGlobalTtlKeepaliveMax(nextMax);
    }

    async function changeGlobalTtlKeepaliveMax(rawVal) {
      globalKeepaliveMaxDirty = false;
      const maxInput = document.getElementById('kv-global-keepalive-max');
      if (!globalKeepaliveHydrated) {
        if (maxInput) maxInput.value = '';
        refreshData(false);
        return null;
      }
      const prevGlobalMax = cachedGlobalKeepalive.globalMaxCount;
      const prevFallbackMax = cachedGlobalKeepalive.fallbackMaxCount;
      const prevUnbound = { ...unboundKeepaliveState };
      const prevWindowSnap = snapshotKeepaliveUiState();
      const trimmed = rawVal === null || rawVal === undefined ? '' : String(rawVal).trim();
      if (trimmed === '' || !Number.isFinite(Number(trimmed))) {
        if (maxInput) maxInput.value = String(prevGlobalMax);
        return null;
      }
      const parsed = Math.min(20, Math.max(0, Math.floor(Number(trimmed))));
      if (parsed === prevGlobalMax && inFlightGlobalKeepaliveActionCount === 0) {
        if (maxInput) maxInput.value = String(prevGlobalMax);
        return null;
      }
      const nextFallback = parsed >= 1 ? parsed : prevFallbackMax;
      if (maxInput) maxInput.value = String(parsed);
      syncGlobalKeepaliveFromPayload(parsed, nextFallback);
      const curTargetId = resolveKeepaliveConversationId() || '__default__';
      const hasInFlightWindowCustom =
        Boolean(pendingCustomOverrideConvId) && pendingCustomOverrideConvId === curTargetId;
      if (!prevWindowSnap.isSubagent && !prevWindowSnap.isCustomOverride && !hasInFlightWindowCustom) {
        renderKeepaliveControls({
          ...prevWindowSnap,
          enabled: parsed >= 1,
          maxCount: parsed >= 1 ? parsed : nextFallback,
          globalMaxCount: parsed,
          fallbackMaxCount: nextFallback
        });
      }
      const myGlobalSeq = ++globalKeepaliveActionSeq;
      inFlightGlobalKeepaliveActionCount += 1;
      const expectedSeq = watchdogActionSeq + 1;
      try {
        const data = await sendWatchdogAction({
          action: 'setGlobalTtlKeepalive',
          maxCount: parsed
        });
        const effGlobal = parseFiniteIntInRange(
          data?.globalTtlKeepaliveMaxCount ?? data?.status?.globalTtlKeepaliveMaxCount,
          0,
          20
        );
        const effFallback = parseFiniteIntInRange(
          data?.fallbackTtlKeepaliveMaxCount ?? data?.status?.fallbackTtlKeepaliveMaxCount,
          1,
          20
        );
        if (myGlobalSeq === globalKeepaliveActionSeq && effGlobal !== null) {
          syncGlobalKeepaliveFromPayload(effGlobal, effFallback, undefined, undefined, {
            fromServer: true,
            forceApplyGlobal: true
          });
          if (maxInput && effGlobal !== parsed) {
            maxInput.value = String(effGlobal);
          }
        }
      } catch (e) {
        console.error(e);
        if (myGlobalSeq === globalKeepaliveActionSeq && watchdogActionSeq === expectedSeq) {
          cachedGlobalKeepalive = {
            ...cachedGlobalKeepalive,
            globalMaxCount: prevGlobalMax,
            fallbackMaxCount: prevFallbackMax
          };
          unboundKeepaliveState = prevUnbound;
          renderGlobalKeepaliveControls(prevGlobalMax, prevFallbackMax, cachedGlobalKeepalive.globalIntervalSec);
          renderKeepaliveControls(prevWindowSnap);
        }
      } finally {
        inFlightGlobalKeepaliveActionCount = Math.max(0, inFlightGlobalKeepaliveActionCount - 1);
      }
    }

    async function commitGlobalTtlKeepaliveInterval(nextIntervalSec) {
      if (!globalKeepaliveHydrated) {
        refreshData(false);
        return null;
      }
      const prevGlobalInterval = cachedGlobalKeepalive.globalIntervalSec;
      const prevUnbound = { ...unboundKeepaliveState };
      const prevWindowSnap = snapshotKeepaliveUiState();
      const parsed = normalizeKeepaliveIntervalSecClient(nextIntervalSec, 0);
      globalCustomIntervalOpen = false;
      syncGlobalKeepaliveFromPayload(
        cachedGlobalKeepalive.globalMaxCount,
        cachedGlobalKeepalive.fallbackMaxCount,
        undefined,
        parsed
      );
      const curTargetId = resolveKeepaliveConversationId() || '__default__';
      const hasInFlightWindowCustom =
        Boolean(pendingCustomOverrideConvId) && pendingCustomOverrideConvId === curTargetId;
      if (!prevWindowSnap.isSubagent && !prevWindowSnap.isCustomOverride && !hasInFlightWindowCustom) {
        renderKeepaliveControls({
          ...prevWindowSnap,
          intervalSec: parsed,
          globalIntervalSec: parsed
        });
      }
      const myIntervalSeq = ++globalIntervalActionSeq;
      inFlightGlobalIntervalActionCount += 1;
      const expectedSeq = watchdogActionSeq + 1;
      try {
        const data = await sendWatchdogAction({
          action: 'setGlobalTtlKeepaliveInterval',
          intervalSec: parsed
        });
        const effInterval = data?.globalTtlKeepaliveIntervalSec ?? data?.status?.globalTtlKeepaliveIntervalSec;
        if (myIntervalSeq === globalIntervalActionSeq && Number.isFinite(Number(effInterval))) {
          const snapped = normalizeKeepaliveIntervalSecClient(effInterval, parsed);
          syncGlobalKeepaliveFromPayload(
            cachedGlobalKeepalive.globalMaxCount,
            cachedGlobalKeepalive.fallbackMaxCount,
            undefined,
            snapped,
            { fromServer: true, forceApplyInterval: true }
          );
        }
      } catch (e) {
        console.error(e);
        if (myIntervalSeq === globalIntervalActionSeq && watchdogActionSeq === expectedSeq) {
          cachedGlobalKeepalive = {
            ...cachedGlobalKeepalive,
            globalIntervalSec: prevGlobalInterval
          };
          unboundKeepaliveState = prevUnbound;
          renderGlobalKeepaliveControls(
            cachedGlobalKeepalive.globalMaxCount,
            cachedGlobalKeepalive.fallbackMaxCount,
            prevGlobalInterval
          );
          renderKeepaliveControls(prevWindowSnap);
        }
      } finally {
        inFlightGlobalIntervalActionCount = Math.max(0, inFlightGlobalIntervalActionCount - 1);
      }
    }

    async function changeGlobalTtlKeepaliveInterval(rawPreset) {
      if (!globalKeepaliveHydrated) {
        refreshData(false);
        return null;
      }
      const str = String(rawPreset ?? '').trim();
      if (str === 'custom') {
        globalCustomIntervalOpen = true;
        const customInput = document.getElementById('kv-global-keepalive-interval-custom');
        const curSec = cachedGlobalKeepalive.globalIntervalSec;
        if (customInput) {
          customInput.value = String(curSec >= 60 ? Math.max(1, Math.min(60, Math.round(curSec / 60))) : 5);
        }
        renderGlobalKeepaliveControls(
          cachedGlobalKeepalive.globalMaxCount,
          cachedGlobalKeepalive.fallbackMaxCount,
          curSec
        );
        if (customInput && typeof customInput.focus === 'function') customInput.focus();
        if (customInput && typeof customInput.select === 'function') customInput.select();
        return;
      }
      return commitGlobalTtlKeepaliveInterval(normalizeKeepaliveIntervalSecClient(str, 0));
    }

    async function changeGlobalTtlKeepaliveCustomMin(rawMin) {
      if (!globalKeepaliveHydrated) {
        refreshData(false);
        return null;
      }
      const trimmed = rawMin === null || rawMin === undefined ? '' : String(rawMin).trim();
      const num = Number(trimmed);
      if (trimmed === '' || !Number.isFinite(num)) {
        globalCustomIntervalOpen = false;
        renderGlobalKeepaliveControls(
          cachedGlobalKeepalive.globalMaxCount,
          cachedGlobalKeepalive.fallbackMaxCount,
          cachedGlobalKeepalive.globalIntervalSec
        );
        return;
      }
      const mins = Math.min(60, Math.max(1, Math.floor(num)));
      const customInput = document.getElementById('kv-global-keepalive-interval-custom');
      if (customInput) customInput.value = String(mins);
      return commitGlobalTtlKeepaliveInterval(mins * 60);
    }

    function resolveKeepaliveConversationId() {
      const activeId = getActiveConversationId();
      if (activeId) return activeId;
      if (!window.sidecar) {
        return (
          cachedWatchdog?.ttlKeepalive?.conversationId ||
          cachedKv?.ttlKeepalive?.conversationId ||
          (!cachedWatchdog?.current?.isSubagent ? cachedWatchdog?.current?.conversationId : '') ||
          ''
        );
      }
      return '__unbound__';
    }

    function shouldAcceptKeepalivePayload(ka) {
      if (!ka || typeof ka !== 'object') return false;
      if (ka.conversationId === undefined) return true;
      const activeId = getActiveConversationId();
      if (activeId) {
        return ka.conversationId === activeId;
      }
      if (window.sidecar) {
        if (ka.conversationId === '__unbound__') {
          unboundKeepaliveState = { ...unboundKeepaliveState, ...ka };
          return true;
        }
        return false;
      }
      return true;
    }

    function snapshotKeepaliveUiState() {
      const btn = document.getElementById('kv-keepalive-btn');
      const maxInput = document.getElementById('kv-keepalive-max');
      const isSubagent = btn ? btn.dataset?.subagent === '1' : false;
      const isCustomOverride = !isSubagent && (btn ? btn.dataset?.custom === '1' : false);
      const coldMissTripped = !isSubagent && (btn ? btn.dataset?.cold === '1' : false);
      const intervalSec = btn && btn.dataset?.interval !== undefined && btn.dataset?.interval !== ''
        ? normalizeKeepaliveIntervalSecClient(btn.dataset.interval, cachedGlobalKeepalive.globalIntervalSec)
        : cachedGlobalKeepalive.globalIntervalSec;
      return {
        isSubagent,
        isCustomOverride,
        coldMissTripped,
        enabled: !isSubagent && btn?.dataset?.enabled === '1',
        maxCount: Math.min(20, Math.max(1, parseInt(btn?.dataset?.max || maxInput?.value || '1', 10) || 1)),
        intervalSec,
        usedCount: isSubagent ? 0 : Math.max(0, parseInt(btn?.dataset?.used || '0', 10) || 0)
      };
    }

    function renderKeepaliveControls(ka) {
      const btn = document.getElementById('kv-keepalive-btn');
      const grp = document.getElementById('kv-keepalive-group');
      const maxInput = document.getElementById('kv-keepalive-max');
      const intervalSelect = document.getElementById('kv-keepalive-interval');
      const customWrap = document.getElementById('kv-keepalive-interval-custom-wrap');
      const customInput = document.getElementById('kv-keepalive-interval-custom');
      const followBtn = document.getElementById('kv-keepalive-follow-btn');
      const resetBtn = document.getElementById('kv-keepalive-reset-btn');
      if (
        ka &&
        ka !== unboundKeepaliveState &&
        (ka.globalMaxCount !== undefined ||
          ka.fallbackMaxCount !== undefined ||
          ka.minContextPct !== undefined ||
          ka.globalIntervalSec !== undefined)
      ) {
        syncGlobalKeepaliveFromPayload(
          ka.globalMaxCount,
          ka.fallbackMaxCount,
          ka.minContextPct,
          ka.globalIntervalSec
        );
      }
      if (!btn) return;
      const isSubagent = ka ? ka.isSubagent === true : (btn.dataset?.subagent === '1');
      const isCustom = !isSubagent && (ka ? ka.isCustomOverride === true : (btn.dataset?.custom === '1'));
      const enabled = !isSubagent && (ka?.enabled ?? (btn.dataset?.enabled === '1'));
      const maxCount = ka && Number.isFinite(Number(ka.maxCount))
        ? Math.min(20, Math.max(1, Math.floor(Number(ka.maxCount))))
        : Math.min(20, Math.max(1, parseInt(btn.dataset?.max || maxInput?.value || '1', 10) || 1));
      const intervalSec =
        ka && ka.intervalSec !== undefined && ka.intervalSec !== null
          ? normalizeKeepaliveIntervalSecClient(ka.intervalSec, cachedGlobalKeepalive.globalIntervalSec)
          : btn.dataset?.interval !== undefined && btn.dataset?.interval !== ''
            ? normalizeKeepaliveIntervalSecClient(btn.dataset.interval, cachedGlobalKeepalive.globalIntervalSec)
            : cachedGlobalKeepalive.globalIntervalSec;
      const usedCount = isSubagent
        ? 0
        : ka && Number.isFinite(Number(ka.usedCount))
          ? Math.max(0, Math.floor(Number(ka.usedCount)))
          : Math.max(0, parseInt(btn.dataset?.used || '0', 10) || 0);
      const coldMissTripped = isSubagent
        ? false
        : ka && ka.coldMissTripped !== undefined
          ? Boolean(ka.coldMissTripped)
          : (btn.dataset?.cold === '1');
      if (btn.dataset) {
        btn.dataset.subagent = isSubagent ? '1' : '0';
        btn.dataset.custom = isCustom ? '1' : '0';
        btn.dataset.enabled = enabled ? '1' : '0';
        btn.dataset.max = String(maxCount);
        btn.dataset.interval = String(intervalSec);
        btn.dataset.used = String(usedCount);
        btn.dataset.cold = coldMissTripped ? '1' : '0';
      }
      btn.className = enabled ? 'toggle-chip is-on' : 'toggle-chip';
      if (grp) {
        const exhausted = enabled && (usedCount >= maxCount || coldMissTripped);
        const baseCls = enabled
          ? (exhausted ? 'keepalive-group is-on is-exhausted' : 'keepalive-group is-on')
          : 'keepalive-group';
        grp.className = isCustom ? `${baseCls} is-custom` : baseCls;
      }
      const popoutCompact = isPopoutCompanionMode();
      const label = popoutCompact
        ? t('popoutKeepaliveShortLabel')
        : isSubagent
          ? t('kvKeepaliveLabel')
          : isCustom
            ? t('kvKeepaliveCustomLabel')
            : t('kvKeepaliveLabel');
      const sep = popoutCompact ? ':' : currentLang === 'zh' ? '：' : ': ';
      btn.innerText = isSubagent
        ? `${label}${sep}${t('kvKeepaliveSubagentState')}`
        : enabled
          ? `${label}${sep}${usedCount}/${maxCount}${coldMissTripped ? t('kvKeepaliveColdSuffix') : ''}`
          : `${label}${sep}${t('stateOff')}`;
      if (isSubagent) {
        btn.title = t('kvKeepaliveSubagentTip');
      } else {
        const baseTip =
          intervalSec > 0
            ? t('kvKeepaliveFixedTip', { min: Math.max(1, Math.round(intervalSec / 60)) })
            : t('kvKeepaliveTip');
        const coldNote = coldMissTripped ? ` — ${t('kvKeepaliveColdTip')}` : '';
        let minGateNote = '';
        if (!coldMissTripped && enabled && !isCustom && cachedKv?.transcriptFound && Number(cachedKv.currentContextTokens) > 0) {
          const effPct = cachedGlobalKeepalive.minContextPct;
          const winCap = resolveActiveWindowCapTokens(ka?.windowTokens);
          const reqMinTok = effPct > 0 ? Math.round((winCap * effPct) / 100) : 0;
          if (reqMinTok > 0 && Number(cachedKv.currentContextTokens) < reqMinTok) {
            minGateNote = ` — ${t('kvKeepaliveBelowMinTip', {
              cur: Math.max(1, Math.round(Number(cachedKv.currentContextTokens) / 1000)),
              min: Math.max(1, Math.round(reqMinTok / 1000)),
              pct: effPct
            })}`;
          }
        }
        const errText = ka && typeof ka.lastError === 'string' ? ka.lastError.trim() : '';
        const narrowNote =
          ka?.narrowMarginSkipped === true
            ? ` — ${t('kvKeepaliveNarrowSkipTip', {
                rem: fmtSec(ka.narrowMarginRemSec ?? ka.remainingSec ?? 0),
                minRem: fmtSec(ka.effectiveMinRemainSec ?? ka.minRemainSec ?? 15)
              })}`
            : '';
        const cliffSkipObj = ka?.shortCliffSkip && typeof ka.shortCliffSkip === 'object' ? ka.shortCliffSkip : null;
        const cliffCntRaw = cliffSkipObj ? Number(cliffSkipObj.count) : 0;
        const cliffCnt = Number.isFinite(cliffCntRaw) && cliffCntRaw >= 0 ? Math.floor(cliffCntRaw) : 0;
        const cliffMinRaw = cliffSkipObj ? Number(cliffSkipObj.minGapSec) : 0;
        const cliffMin = Number.isFinite(cliffMinRaw) && cliffMinRaw >= 0 ? Math.round(cliffMinRaw) : 0;
        const cliffNote = cliffSkipObj
          ? ` — ${t('ttlShortCliffSkippedBadge')} (${t('ttlShortCliffSkippedTip', { count: cliffCnt, minGap: cliffMin })})`
          : '';
        btn.title = errText
          ? `${baseTip}${coldNote}${narrowNote}${cliffNote}${minGateNote} (⚠️ ${errText})`
          : `${baseTip}${coldNote}${narrowNote}${cliffNote}${minGateNote}`;
      }
      if (maxInput) {
        maxInput.disabled = isSubagent;
        if (document.activeElement !== maxInput) {
          maxInput.value = String(maxCount);
        }
      }
      syncKeepaliveIntervalOptionLabels('kv-keepalive-interval');
      const isPreset = KEEPALIVE_INTERVAL_PRESETS.includes(intervalSec);
      const showCustom = !isSubagent && (!isPreset || windowCustomIntervalOpen);
      if (intervalSelect) {
        intervalSelect.disabled = isSubagent;
        intervalSelect.title = t('kvKeepaliveIntervalTip');
        if (document.activeElement !== intervalSelect) {
          intervalSelect.value = showCustom ? 'custom' : String(intervalSec);
        }
      }
      if (customWrap) {
        customWrap.title = t('kvKeepaliveIntervalCustomTip');
        customWrap.className = showCustom
          ? 'keepalive-interval-custom-wrap'
          : 'keepalive-interval-custom-wrap hidden';
      }
      if (customInput) {
        customInput.disabled = isSubagent;
        if (!isPreset && document.activeElement !== customInput) {
          customInput.value = String(Math.max(1, Math.min(60, Math.round(intervalSec / 60))));
        }
      }
      if (followBtn) {
        followBtn.textContent = t('kvKeepaliveFollowBtn');
        followBtn.title = t('kvKeepaliveFollowTip');
        followBtn.className = !isSubagent && isCustom ? 'keepalive-follow-btn' : 'keepalive-follow-btn hidden';
      }
      if (resetBtn) {
        resetBtn.className =
          !isSubagent && (usedCount > 0 || coldMissTripped)
            ? 'keepalive-reset-btn'
            : 'keepalive-reset-btn hidden';
      }
      syncManualWarmWaitFromKeepalive(ka);
      if (kvTtlState) {
        renderLocalTtlCountdown();
      } else {
        renderManualWarmControls(null, false);
      }
    }

    const MANUAL_WARM_WAIT_TIMEOUT_MS = 60000;
    const INELIGIBLE_LEASE_STOP_RE =
      /^(?:EXECUTOR_TERMINATION_REASON_)?(?:USER_CANCELED|USER_CANCELLED|CANCELED|CANCELLED|ABORTED|ERROR|watchdog_disabled|stale_|orphan_)/i;
    let manualWarmTimeoutTimer = null;
    let manualWarmState = {
      requestInFlight: false,
      waitingAck: false,
      convId: '',
      clickSeq: 0,
      feedbackKey: '',
      feedbackParams: null,
      feedbackRawError: '',
      feedbackTone: ''
    };

    function clearManualWarmTimeoutTimer() {
      if (manualWarmTimeoutTimer !== null) {
        clearTimeout(manualWarmTimeoutTimer);
        manualWarmTimeoutTimer = null;
      }
    }

    function resetManualWarmState() {
      clearManualWarmTimeoutTimer();
      manualWarmState = {
        requestInFlight: false,
        waitingAck: false,
        convId: '',
        clickSeq: manualWarmState.clickSeq + 1,
        feedbackKey: '',
        feedbackParams: null,
        feedbackRawError: '',
        feedbackTone: ''
      };
    }

    function getManualWarmTargetConversationId() {
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      return isCurrentConversationConfirmed() ? getConfirmedConversationId() : '';
    }

    function resolveCurrentKeepalivePayload(targetConvIdOverride = '') {
      const wdKa = cachedWatchdog?.ttlKeepalive;
      const kvKa = cachedKv?.ttlKeepalive;
      const activeId = targetConvIdOverride || getActiveConversationId();
      if (activeId) {
        if (wdKa && wdKa.conversationId === activeId) return wdKa;
        if (kvKa && kvKa.conversationId === activeId) return kvKa;
      }
      if (targetConvIdOverride) return null;
      if (wdKa && shouldAcceptKeepalivePayload(wdKa)) return wdKa;
      if (kvKa && shouldAcceptKeepalivePayload(kvKa)) return kvKa;
      return null;
    }

    function syncManualWarmWaitFromKeepalive(ka) {
      if (!manualWarmState.waitingAck || !ka || typeof ka !== 'object') return;
      const activeId = getManualWarmTargetConversationId();
      if (!activeId || (manualWarmState.convId && manualWarmState.convId !== activeId)) {
        resetManualWarmState();
        return;
      }
      if (ka.conversationId && manualWarmState.convId && ka.conversationId !== manualWarmState.convId) {
        return;
      }
      const turnActive = isCurrentConversationTurnActive();
      const settled =
        turnActive ||
        (ka.inFlight === false && ka.pendingAck === false) ||
        Boolean(ka.coldMissTripped) ||
        Boolean(typeof ka.lastError === 'string' && ka.lastError.trim());
      if (settled) {
        clearManualWarmTimeoutTimer();
        manualWarmState.waitingAck = false;
        if (typeof ka.lastError === 'string' && ka.lastError.trim()) {
          manualWarmState.feedbackKey = 'kvWarmErrNote';
          manualWarmState.feedbackParams = null;
          manualWarmState.feedbackRawError = ka.lastError.trim();
          manualWarmState.feedbackTone = 'danger';
        } else if (manualWarmState.feedbackKey === 'kvWarmDispatchedNote') {
          manualWarmState.feedbackKey = '';
          manualWarmState.feedbackParams = null;
          manualWarmState.feedbackRawError = '';
          manualWarmState.feedbackTone = '';
        }
      }
    }

    function mapManualWarmSkipReason(reason, ttlSec) {
      const ttlLabel = fmtSec(ttlSec > 0 ? ttlSec : 300);
      switch (reason) {
        case 'turn_active':
          return { key: 'kvWarmSkipTurnActive', params: null, tone: 'warn' };
        case 'cold_miss_tripped':
          return { key: 'kvWarmSkipCold', params: null, tone: 'danger' };
        case 'no_lease':
          return { key: 'kvWarmSkipNoLease', params: null, tone: 'warn' };
        case 'already_expired':
          return { key: 'kvWarmSkipExpired', params: { ttl: ttlLabel }, tone: 'danger' };
        case 'in_flight':
        case 'pending_ack':
          return { key: 'kvWarmSkipPending', params: null, tone: 'warn' };
        case 'cooldown':
          return { key: 'kvWarmSkipCooldown', params: null, tone: 'warn' };
        case 'already_dispatched':
          return { key: 'kvWarmSkipAlreadyDispatched', params: null, tone: 'warn' };
        case 'idle_cycle_changed':
          return { key: 'kvWarmSkipCycleChanged', params: null, tone: 'warn' };
        case 'ineligible_stop_state':
        case 'ineligible_stop_reason':
          return { key: 'kvWarmSkipIneligible', params: null, tone: 'warn' };
        case 'no_time_anchor':
          return { key: 'kvWarmSkipNoAnchor', params: null, tone: 'warn' };
        case 'subagent':
          return { key: 'kvWarmSkipSubagent', params: null, tone: 'warn' };
        case 'killed':
          return { key: 'kvWarmSkipKilled', params: null, tone: 'danger' };
        case 'archived':
          return { key: 'kvWarmSkipArchived', params: null, tone: 'warn' };
        case 'unsupported':
          return { key: 'kvWarmSkipUnsupported', params: null, tone: 'warn' };
        default:
          return { key: 'kvWarmErrNote', params: null, rawError: String(reason || 'blocked'), tone: 'warn' };
      }
    }

    function evaluateManualWarmUiState(snapOverride = null, turnActiveOverride = null) {
      const targetConvId = getManualWarmTargetConversationId();
      const ka = targetConvId ? resolveCurrentKeepalivePayload(targetConvId) : null;
      const snap = snapOverride || computeLocalTtlSnapshot(kvTtlState);
      const turnActive = turnActiveOverride !== null ? Boolean(turnActiveOverride) : isCurrentConversationTurnActive();
      const isBoundSpecific = Boolean(targetConvId && isSpecificConversationId(targetConvId));
      const isSubagent = Boolean(ka?.isSubagent === true);
      const unsupported = Boolean(ka && ka.supported === false);
      if (!kvTtlState || !snap || !isBoundSpecific || isSubagent || unsupported) {
        return { visible: false, canClick: false, mode: 'hidden', targetConvId, ka, snap, turnActive };
      }
      const sameConvWait = Boolean(
        manualWarmState.convId === targetConvId &&
          (manualWarmState.requestInFlight || manualWarmState.waitingAck)
      );
      const isBusy = Boolean(sameConvWait || ka?.inFlight === true || ka?.pendingAck === true);
      const isLeaseRunning = Boolean(
        ka?.hasLease === true &&
          ((ka.leasePhase && ka.leasePhase !== 'IDLE') || ka.leaseSubphase === 'stopped_bg_pending')
      );
      if (turnActive || isLeaseRunning) {
        return { visible: true, canClick: false, mode: 'active', targetConvId, ka, snap, turnActive: true };
      }
      if (isBusy) {
        return { visible: true, canClick: false, mode: 'pending', targetConvId, ka, snap, turnActive: false };
      }
      if (ka?.coldMissTripped === true) {
        return { visible: true, canClick: false, mode: 'cold', targetConvId, ka, snap, turnActive: false };
      }
      if (ka && ka.hasLease === false) {
        return { visible: true, canClick: false, mode: 'no_lease', targetConvId, ka, snap, turnActive: false };
      }
      if (
        ka?.hasLease === true &&
        ((ka.leaseSubphase && ka.leaseSubphase !== 'stopped') ||
          (ka.leaseStopReason && INELIGIBLE_LEASE_STOP_RE.test(ka.leaseStopReason)))
      ) {
        return { visible: true, canClick: false, mode: 'ineligible', targetConvId, ka, snap, turnActive: false };
      }
      if (snap.ttlStatus === 'expired' || snap.remainingSec <= 0) {
        return { visible: true, canClick: false, mode: 'expired', targetConvId, ka, snap, turnActive: false };
      }
      const effMinRem =
        ka && Number.isFinite(Number(ka.effectiveMinRemainSec))
          ? Math.max(0, Math.floor(Number(ka.effectiveMinRemainSec)))
          : 0;
      if (effMinRem > 0 && snap.remainingSec <= effMinRem) {
        return { visible: true, canClick: true, mode: 'tight', targetConvId, ka, snap, turnActive: false, effMinRem };
      }
      return { visible: true, canClick: true, mode: 'ready', targetConvId, ka, snap, turnActive: false, effMinRem };
    }

    function renderManualWarmControls(snapOverride = null, turnActiveOverride = null) {
      const btn = document.getElementById('kv-warm-now-btn');
      const skipBadge = document.getElementById('kv-ttl-auto-skip-badge');
      const noteEl = document.getElementById('kv-warm-now-note');
      if (!btn && !skipBadge && !noteEl) return;

      const st = evaluateManualWarmUiState(snapOverride, turnActiveOverride);
      if (!st.visible) {
        if (btn) {
          btn.className = 'warm-now-btn hidden';
          btn.disabled = true;
          btn.textContent = '';
          btn.title = '';
          if (btn.dataset) btn.dataset.mode = 'hidden';
        }
        if (skipBadge) {
          skipBadge.className = 'meta-tag is-warn hidden';
          skipBadge.textContent = '';
          skipBadge.title = '';
        }
        if (noteEl) {
          noteEl.className = 'warm-now-note hidden';
          noteEl.textContent = '';
        }
        return;
      }

      const { ka, snap } = st;
      const ttlFmt = fmtSec(snap.cacheTtlSec);
      const remFmt = fmtSec(snap.remainingSec);
      const delivSec = ka && Number(ka.deliveryLatencyMs) > 0 ? Math.min(20, Math.ceil(Number(ka.deliveryLatencyMs) / 1000)) : 0;
      const effMinRem =
        ka && Number.isFinite(Number(ka.effectiveMinRemainSec))
          ? Math.max(0, Math.floor(Number(ka.effectiveMinRemainSec)))
          : 15;

      const popoutCompact = isPopoutCompanionMode();
      if (skipBadge) {
        const cliffSkip = ka?.shortCliffSkip && typeof ka.shortCliffSkip === 'object' ? ka.shortCliffSkip : null;
        if (cliffSkip && !st.turnActive) {
          const cliffCntRaw = Number(cliffSkip.count);
          const cliffCnt = Number.isFinite(cliffCntRaw) && cliffCntRaw >= 0 ? Math.floor(cliffCntRaw) : 0;
          const cliffMinRaw = Number(cliffSkip.minGapSec);
          const cliffMin = Number.isFinite(cliffMinRaw) && cliffMinRaw >= 0 ? Math.round(cliffMinRaw) : 0;
          skipBadge.className = 'meta-tag is-warn';
          skipBadge.textContent = popoutCompact ? t('popoutTtlShortCliffBadge') : t('ttlShortCliffSkippedBadge');
          skipBadge.title = t('ttlShortCliffSkippedTip', { count: cliffCnt, minGap: cliffMin });
        } else if (ka?.narrowMarginSkipped === true && !st.turnActive && snap.remainingSec > 0) {
          skipBadge.className = 'meta-tag is-warn';
          skipBadge.textContent = popoutCompact ? t('popoutTtlAutoSkippedBadge') : t('ttlAutoSkippedBadge');
          skipBadge.title = t('ttlAutoSkippedTip', { minRem: fmtSec(effMinRem) });
        } else {
          skipBadge.className = 'meta-tag is-warn hidden';
          skipBadge.textContent = '';
          skipBadge.title = '';
        }
      }

      if (btn) {
        if (btn.dataset) btn.dataset.mode = st.mode;
        btn.disabled = !st.canClick;
        if (st.mode === 'active') {
          btn.className = 'warm-now-btn is-disabled';
          btn.textContent = t('kvWarmNowBtn');
          btn.title = t('kvWarmActiveTip');
        } else if (st.mode === 'pending') {
          btn.className = 'warm-now-btn is-pending';
          btn.textContent = t('kvWarmPendingBtn');
          btn.title = t('kvWarmPendingTip');
        } else if (st.mode === 'cold') {
          btn.className = 'warm-now-btn is-blocked';
          btn.textContent = t('kvWarmColdBtn');
          btn.title = t('kvWarmColdTip');
        } else if (st.mode === 'no_lease') {
          btn.className = 'warm-now-btn is-blocked';
          btn.textContent = t('kvWarmNoLeaseBtn');
          btn.title = t('kvWarmNoLeaseTip');
        } else if (st.mode === 'ineligible') {
          btn.className = 'warm-now-btn is-blocked';
          btn.textContent = t('kvWarmBlockedBtn');
          btn.title = t('kvWarmIneligibleTip');
        } else if (st.mode === 'expired') {
          btn.className = 'warm-now-btn is-expired';
          btn.textContent = popoutCompact ? t('popoutKvWarmExpiredBtn') : t('kvWarmExpiredBtn');
          btn.title = t('kvWarmExpiredTip', { ttl: ttlFmt });
        } else if (st.mode === 'tight') {
          btn.className = 'warm-now-btn is-tight';
          btn.textContent = popoutCompact ? t('popoutKvWarmTightBtn') : t('kvWarmTightBtn');
          btn.title = t('kvWarmTightTip', {
            rem: remFmt,
            minRem: fmtSec(effMinRem),
            deliv: fmtSec(delivSec)
          });
        } else {
          btn.className = 'warm-now-btn';
          btn.textContent = t('kvWarmNowBtn');
          btn.title = t('kvWarmNowTip', { rem: remFmt, ttl: ttlFmt });
        }
      }

      if (noteEl) {
        let noteText = '';
        let noteTone = '';
        const isCurrentFeedback = !manualWarmState.convId || manualWarmState.convId === st.targetConvId;
        if (isCurrentFeedback && manualWarmState.feedbackKey) {
          if (manualWarmState.feedbackKey === 'kvWarmErrNote') {
            noteText = t('kvWarmErrNote', { msg: manualWarmState.feedbackRawError || 'error' });
          } else {
            noteText = t(manualWarmState.feedbackKey, manualWarmState.feedbackParams || undefined);
          }
          noteTone = manualWarmState.feedbackTone || '';
        } else if (ka && typeof ka.lastError === 'string' && ka.lastError.trim()) {
          noteText = t('kvWarmErrNote', { msg: ka.lastError.trim() });
          noteTone = 'danger';
        }
        if (noteText) {
          noteEl.textContent = noteText;
          noteEl.className = noteTone === 'danger'
            ? 'warm-now-note is-danger'
            : noteTone === 'warn'
              ? 'warm-now-note is-warn'
              : 'warm-now-note';
        } else {
          noteEl.textContent = '';
          noteEl.className = 'warm-now-note hidden';
        }
      }
    }

    async function triggerManualTtlKeepalive() {
      const st = evaluateManualWarmUiState();
      if (!st.visible) return null;
      if (manualWarmState.requestInFlight || (manualWarmState.waitingAck && manualWarmState.convId === st.targetConvId)) {
        return null;
      }
      if (!st.canClick) {
        const mappedReason =
          st.mode === 'active'
            ? 'turn_active'
            : st.mode === 'pending'
              ? 'pending_ack'
              : st.mode === 'cold'
                ? 'cold_miss_tripped'
                : st.mode === 'no_lease'
                  ? 'no_lease'
                  : st.mode === 'expired'
                    ? 'already_expired'
                    : 'ineligible_stop_state';
        const fb = mapManualWarmSkipReason(mappedReason, st.snap?.cacheTtlSec);
        manualWarmState.convId = st.targetConvId;
        manualWarmState.feedbackKey = fb.key;
        manualWarmState.feedbackParams = fb.params;
        manualWarmState.feedbackRawError = fb.rawError || '';
        manualWarmState.feedbackTone = fb.tone;
        renderManualWarmControls(st.snap, st.turnActive);
        return null;
      }

      const reqConvId = st.targetConvId;
      const reqHostEpoch = hostSwitchEpoch;
      const reqScope = currentScope;
      const myClickSeq = ++manualWarmState.clickSeq;
      clearManualWarmTimeoutTimer();
      manualWarmState = {
        requestInFlight: true,
        waitingAck: false,
        convId: reqConvId,
        clickSeq: myClickSeq,
        feedbackKey: 'kvWarmDispatchedNote',
        feedbackParams: null,
        feedbackRawError: '',
        feedbackTone: ''
      };
      renderManualWarmControls();

      try {
        if (!isCurrentConversationConfirmed()) {
          manualWarmState.requestInFlight = false;
          return null;
        }
        const data = await sendWatchdogAction({
          action: 'manualTtlKeepalive',
          conversationId: reqConvId
        });
        const isStale =
          manualWarmState.clickSeq !== myClickSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          currentScope !== reqScope ||
          getManualWarmTargetConversationId() !== reqConvId;
        if (isStale || data?.cancelled === true) {
          if (manualWarmState.clickSeq === myClickSeq) {
            manualWarmState.requestInFlight = false;
            manualWarmState.waitingAck = false;
            manualWarmState.feedbackKey = '';
            renderManualWarmControls();
          }
          return null;
        }
        manualWarmState.requestInFlight = false;
        if (data && data.dispatched === true) {
          manualWarmState.waitingAck = true;
          manualWarmState.feedbackKey = 'kvWarmDispatchedNote';
          manualWarmState.feedbackParams = null;
          manualWarmState.feedbackRawError = '';
          manualWarmState.feedbackTone = '';
          clearManualWarmTimeoutTimer();
          manualWarmTimeoutTimer = setTimeout(() => {
            manualWarmTimeoutTimer = null;
            if (
              manualWarmState.clickSeq !== myClickSeq ||
              hostSwitchEpoch !== reqHostEpoch ||
              getManualWarmTargetConversationId() !== reqConvId
            ) {
              return;
            }
            manualWarmState.waitingAck = false;
            manualWarmState.feedbackKey = 'kvWarmTimeoutNote';
            manualWarmState.feedbackParams = null;
            manualWarmState.feedbackRawError = '';
            manualWarmState.feedbackTone = 'warn';
            renderManualWarmControls();
            refreshData(true);
          }, MANUAL_WARM_WAIT_TIMEOUT_MS);
          renderManualWarmControls();
          return data;
        }
        const reason = data?.skippedReason || data?.error || 'blocked';
        const ttlSec = Number(data?.effectiveTtlSec) || Number(kvTtlState?.cacheTtlSec) || 300;
        const fb = mapManualWarmSkipReason(reason, ttlSec);
        manualWarmState.waitingAck = false;
        manualWarmState.feedbackKey = fb.key;
        manualWarmState.feedbackParams = fb.params;
        manualWarmState.feedbackRawError = fb.rawError || '';
        manualWarmState.feedbackTone = fb.tone;
        renderManualWarmControls();
        return data;
      } catch (err) {
        const isStale =
          manualWarmState.clickSeq !== myClickSeq ||
          hostSwitchEpoch !== reqHostEpoch ||
          currentScope !== reqScope ||
          getManualWarmTargetConversationId() !== reqConvId;
        if (isStale) {
          return null;
        }
        manualWarmState.requestInFlight = false;
        manualWarmState.waitingAck = false;
        manualWarmState.feedbackKey = 'kvWarmErrNote';
        manualWarmState.feedbackParams = null;
        manualWarmState.feedbackRawError = String(err?.message || err || 'request_failed');
        manualWarmState.feedbackTone = 'danger';
        renderManualWarmControls();
        return null;
      }
    }

    async function toggleTtlKeepalive() {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const next = !prevSnap.enabled;
      const targetId = resolveKeepaliveConversationId();
      pendingCustomOverrideConvId = targetId || '__default__';
      const optimistic = { ...prevSnap, isCustomOverride: true, enabled: next };
      if (targetId === '__unbound__') {
        unboundKeepaliveState = { ...unboundKeepaliveState, ...optimistic };
      }
      renderKeepaliveControls(optimistic);
      const expectedSeq = watchdogActionSeq + 1;
      try {
        await sendWatchdogAction({
          action: 'setTtlKeepalive',
          enabled: next,
          ...(targetId ? { conversationId: targetId } : {})
        });
      } catch (e) {
        console.error(e);
        if (watchdogActionSeq === expectedSeq && resolveKeepaliveConversationId() === targetId) {
          pendingCustomOverrideConvId = '';
          if (targetId === '__unbound__') {
            unboundKeepaliveState = { ...unboundKeepaliveState, ...prevSnap };
          }
          renderKeepaliveControls(prevSnap);
        }
      }
    }

    async function changeTtlKeepaliveMax(rawVal) {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const trimmed = rawVal === null || rawVal === undefined ? '' : String(rawVal).trim();
      if (trimmed === '') {
        return resetTtlKeepaliveOverride();
      }
      const maxInput = document.getElementById('kv-keepalive-max');
      const num = Number(trimmed);
      if (!Number.isFinite(num)) {
        if (maxInput) maxInput.value = String(prevSnap.maxCount);
        return;
      }
      const parsed = Math.min(20, Math.max(1, Math.floor(num)));
      if (maxInput) maxInput.value = String(parsed);
      const targetId = resolveKeepaliveConversationId();
      pendingCustomOverrideConvId = targetId || '__default__';
      const optimistic = { ...prevSnap, isCustomOverride: true, enabled: true, maxCount: parsed };
      if (targetId === '__unbound__') {
        unboundKeepaliveState = { ...unboundKeepaliveState, ...optimistic };
      }
      renderKeepaliveControls(optimistic);
      const expectedSeq = watchdogActionSeq + 1;
      try {
        const data = await sendWatchdogAction({
          action: 'setTtlKeepalive',
          maxCount: parsed,
          ...(targetId ? { conversationId: targetId } : {})
        });
        const effMax = data?.ttlKeepaliveMaxCount ?? data?.status?.ttlKeepalive?.maxCount;
        if (
          watchdogActionSeq === expectedSeq &&
          resolveKeepaliveConversationId() === targetId &&
          maxInput &&
          Number.isFinite(Number(effMax)) &&
          Number(effMax) !== parsed
        ) {
          maxInput.value = String(Math.min(20, Math.max(1, Math.floor(Number(effMax)))));
        }
      } catch (e) {
        console.error(e);
        if (watchdogActionSeq === expectedSeq && resolveKeepaliveConversationId() === targetId) {
          pendingCustomOverrideConvId = '';
          if (maxInput) maxInput.value = String(prevSnap.maxCount);
          if (targetId === '__unbound__') {
            unboundKeepaliveState = { ...unboundKeepaliveState, ...prevSnap };
          }
          renderKeepaliveControls(prevSnap);
        }
      }
    }

    async function commitTtlKeepaliveInterval(nextIntervalSec) {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const parsed = normalizeKeepaliveIntervalSecClient(nextIntervalSec, 0);
      windowCustomIntervalOpen = false;
      const targetId = resolveKeepaliveConversationId();
      pendingCustomOverrideConvId = targetId || '__default__';
      const nextEnabled = parsed >= 60 ? true : prevSnap.enabled;
      const optimistic = {
        ...prevSnap,
        isCustomOverride: true,
        enabled: nextEnabled,
        intervalSec: parsed
      };
      if (targetId === '__unbound__') {
        unboundKeepaliveState = { ...unboundKeepaliveState, ...optimistic };
      }
      renderKeepaliveControls(optimistic);
      const expectedSeq = watchdogActionSeq + 1;
      try {
        const data = await sendWatchdogAction({
          action: 'setTtlKeepalive',
          intervalSec: parsed,
          ...(targetId ? { conversationId: targetId } : {})
        });
        const effInterval = data?.ttlKeepaliveIntervalSec ?? data?.status?.ttlKeepalive?.intervalSec;
        if (
          watchdogActionSeq === expectedSeq &&
          resolveKeepaliveConversationId() === targetId &&
          Number.isFinite(Number(effInterval))
        ) {
          const snapped = normalizeKeepaliveIntervalSecClient(effInterval, parsed);
          renderKeepaliveControls({ ...optimistic, intervalSec: snapped });
        }
      } catch (e) {
        console.error(e);
        if (watchdogActionSeq === expectedSeq && resolveKeepaliveConversationId() === targetId) {
          pendingCustomOverrideConvId = '';
          if (targetId === '__unbound__') {
            unboundKeepaliveState = { ...unboundKeepaliveState, ...prevSnap };
          }
          renderKeepaliveControls(prevSnap);
        }
      }
    }

    async function changeTtlKeepaliveInterval(rawPreset) {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const str = String(rawPreset ?? '').trim();
      if (str === 'custom') {
        windowCustomIntervalOpen = true;
        const customInput = document.getElementById('kv-keepalive-interval-custom');
        if (customInput) {
          customInput.value = String(
            prevSnap.intervalSec >= 60 ? Math.max(1, Math.min(60, Math.round(prevSnap.intervalSec / 60))) : 5
          );
        }
        renderKeepaliveControls(prevSnap);
        if (customInput && typeof customInput.focus === 'function') customInput.focus();
        if (customInput && typeof customInput.select === 'function') customInput.select();
        return;
      }
      return commitTtlKeepaliveInterval(normalizeKeepaliveIntervalSecClient(str, 0));
    }

    async function changeTtlKeepaliveCustomMin(rawMin) {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const trimmed = rawMin === null || rawMin === undefined ? '' : String(rawMin).trim();
      const num = Number(trimmed);
      if (trimmed === '' || !Number.isFinite(num)) {
        windowCustomIntervalOpen = false;
        renderKeepaliveControls(prevSnap);
        return;
      }
      const mins = Math.min(60, Math.max(1, Math.floor(num)));
      const customInput = document.getElementById('kv-keepalive-interval-custom');
      if (customInput) customInput.value = String(mins);
      return commitTtlKeepaliveInterval(mins * 60);
    }

    async function resetTtlKeepaliveOverride() {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const targetId = resolveKeepaliveConversationId();
      pendingCustomOverrideConvId = '';
      windowCustomIntervalOpen = false;
      const gm = cachedGlobalKeepalive.globalMaxCount;
      const fm = cachedGlobalKeepalive.fallbackMaxCount;
      const gi = cachedGlobalKeepalive.globalIntervalSec;
      const optimistic = {
        ...prevSnap,
        isCustomOverride: false,
        enabled: gm >= 1,
        maxCount: gm >= 1 ? gm : fm,
        intervalSec: gi,
        globalIntervalSec: gi
      };
      const maxInput = document.getElementById('kv-keepalive-max');
      if (maxInput) maxInput.value = String(optimistic.maxCount);
      if (targetId === '__unbound__') {
        unboundKeepaliveState = { ...unboundKeepaliveState, ...optimistic };
      }
      renderKeepaliveControls(optimistic);
      const expectedSeq = watchdogActionSeq + 1;
      try {
        await sendWatchdogAction({
          action: 'resetTtlKeepaliveOverride',
          ...(targetId ? { conversationId: targetId } : {})
        });
      } catch (e) {
        console.error(e);
        if (watchdogActionSeq === expectedSeq && resolveKeepaliveConversationId() === targetId) {
          if (maxInput) maxInput.value = String(prevSnap.maxCount);
          if (targetId === '__unbound__') {
            unboundKeepaliveState = { ...unboundKeepaliveState, ...prevSnap };
          }
          renderKeepaliveControls(prevSnap);
        }
      }
    }

    async function resetTtlKeepalive() {
      const prevSnap = snapshotKeepaliveUiState();
      if (prevSnap.isSubagent) return;
      const targetId = resolveKeepaliveConversationId();
      const optimistic = { ...prevSnap, usedCount: 0, coldMissTripped: false };
      if (targetId === '__unbound__') {
        unboundKeepaliveState = { ...unboundKeepaliveState, ...optimistic };
      }
      renderKeepaliveControls(optimistic);
      const expectedSeq = watchdogActionSeq + 1;
      try {
        await sendWatchdogAction({
          action: 'resetTtlKeepalive',
          ...(targetId ? { conversationId: targetId } : {})
        });
      } catch (e) {
        console.error(e);
        if (watchdogActionSeq === expectedSeq && resolveKeepaliveConversationId() === targetId) {
          if (targetId === '__unbound__') {
            unboundKeepaliveState = { ...unboundKeepaliveState, ...prevSnap };
          }
          renderKeepaliveControls(prevSnap);
        }
      }
    }

    async function toggleTtlNotify() {
      const btn = document.getElementById('kv-ttl-notify-btn');
      const next = btn?.dataset?.enabled !== '1';
      try {
        await sendWatchdogAction({ action: 'setTtlDesktopNotify', enabled: next });
      } catch (e) {
        console.error(e);
      }
    }

    async function runMaintenanceVacuum() {
      const btn = document.getElementById('vacuum-btn');
      if (btn) btn.innerText = t('vacuumingBtn');
      try {
        const res = await apiFetch('/api/maintenance', {
          method: 'POST',
          body: JSON.stringify({ action: 'vacuum', maxAgeDays: 14 })
        });
        const data = await res.json().catch(() => null);
        if (!res.ok || !data || data.ok === false) {
          throw new Error(data?.error || data?.reason || `HTTP ${res.status}`);
        }
        if (data.vacuumed === false) {
          if (btn) btn.innerText = t('vacuumBtn');
          refreshData(true);
          alert(t('alertMaintPartial', { msg: data.error || data.reason || 'compaction_skipped' }));
          return;
        }
        if (data.checkpointStatus === 'failed') {
          if (btn) btn.innerText = t('vacuumBtn');
          refreshData(true);
          alert(t('alertMaintFail', { msg: data.checkpointError || 'wal_checkpoint_failed' }));
          return;
        }
        if (data.checkpointStatus === 'busy') {
          if (btn) btn.innerText = t('vacuumDeferredBtn');
          setTimeout(() => { if (btn) btn.innerText = t('vacuumBtn'); }, 2500);
          refreshData(true);
          alert(t('alertVacuumDeferred'));
          return;
        }
        if (btn) btn.innerText = data.reclaimedBytes > 0 ? t('vacuumFreedBtn', { size: formatBytes(data.reclaimedBytes) }) : t('vacuumOkBtn');
        setTimeout(() => { if (btn) btn.innerText = t('vacuumBtn'); }, 2500);
        refreshData(true);
      } catch (err) {
        if (btn) btn.innerText = t('vacuumBtn');
        alert(t('alertMaintFail', { msg: err.message }));
      }
    }

    async function runStorageVacuumOnly() {
      const btn = document.getElementById('vacuum-only-btn');
      if (btn) btn.innerText = t('vacuumingBtn');
      try {
        const res = await apiFetch('/api/maintenance', {
          method: 'POST',
          body: JSON.stringify({ action: 'vacuum_only' })
        });
        const data = await res.json().catch(() => null);
        if (!res.ok || !data || data.ok === false || data.vacuumed === false) {
          throw new Error(data?.error || data?.reason || `HTTP ${res.status}`);
        }
        if (data.checkpointStatus === 'failed') {
          if (btn) btn.innerText = t('vacuumOnlyBtn');
          refreshData(true);
          alert(t('alertMaintFail', { msg: data.checkpointError || 'wal_checkpoint_failed' }));
          return;
        }
        if (data.checkpointStatus === 'busy') {
          if (btn) btn.innerText = t('vacuumDeferredBtn');
          setTimeout(() => { if (btn) btn.innerText = t('vacuumOnlyBtn'); }, 2500);
          refreshData(true);
          alert(t('alertVacuumDeferred'));
          return;
        }
        if (btn) btn.innerText = data.reclaimedBytes > 0 ? t('vacuumFreedBtn', { size: formatBytes(data.reclaimedBytes) }) : t('vacuumOkBtn');
        setTimeout(() => { if (btn) btn.innerText = t('vacuumOnlyBtn'); }, 2500);
        refreshData(true);
      } catch (err) {
        if (btn) btn.innerText = t('vacuumOnlyBtn');
        alert(t('alertMaintFail', { msg: err.message }));
      }
    }

    async function handlePurgeClick() {
      const convId = getActiveConversationId();

      let confirmMsg = t('confirmPurgeConv');
      if (currentScope === 'app') {
        confirmMsg = t('confirmPurgeApp');
      } else if (currentScope === 'lifetime') {
        confirmMsg = t('confirmPurgeLifetime');
      }

      if (!confirm(confirmMsg)) return;
      ++refreshSeq;

      try {
        const res = await apiFetch('/api/purge', {
          method: 'POST',
          body: JSON.stringify({ scope: currentScope, conversationId: convId })
        });
        const data = await res.json().catch(() => null);
        if (!res.ok || data?.ok === false) {
          throw new Error(data?.error || data?.reason || `HTTP ${res.status}`);
        }
        refreshData(true);
        if (data?.checkpointStatus === 'busy') {
          alert(t('alertPurgeDeferred', { msg: 'wal_checkpoint_busy' }));
        } else if (data?.checkpointStatus === 'failed') {
          alert(t('alertPurgeDeferred', { msg: data.checkpointError || 'wal_checkpoint_failed' }));
        } else if (currentScope === 'lifetime' && data?.vacuumed === false) {
          alert(t('alertPurgeDeferred', { msg: data.error || data.reason || 'vacuum_skipped' }));
        }
      } catch (err) {
        alert(t('alertPurgeFail', { msg: err.message }));
      }
    }

    function checkHostConversationSwitch() {
      if (typeof document !== 'undefined' && document.hidden === true) return false;
      const prevEpoch = hostSwitchEpoch;
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      if (hostSwitchEpoch !== prevEpoch) {
        refreshData(false, { queueIfInFlight: true, forceRestart: true });
        return true;
      }
      return false;
    }

    function triggerWakeupRefresh({ forcePreempt = false } = {}) {
      if (pollTimer === null || (isPopoutCompanionMode() && !popoutTickerWorker)) {
        startDashboardPolling();
      }
      ensureKvTtlTimerAlive();
      const prevEpoch = hostSwitchEpoch;
      syncNativeHostConversation({ reloadIfOpen: handoffDrawerOpen });
      const switchedNow = hostSwitchEpoch !== prevEpoch;
      const targetKey = getCurrentRefreshTargetKey();
      const nowMs = Date.now();
      const inFlightStartedMs = autoRefreshInFlight ? autoRefreshStartedMs : activeRefreshStartedMs;
      const staleInFlight = Boolean(
        (autoRefreshInFlight || activeRefreshPromise) &&
        inFlightStartedMs > 0 &&
        nowMs - inFlightStartedMs >= WAKEUP_PREEMPT_STALE_MS
      );
      const shouldForceRestart = Boolean(switchedNow || forcePreempt || staleInFlight);
      const duplicateBurstInFlight = Boolean(
        !shouldForceRestart &&
        autoRefreshInFlight &&
        autoRefreshTargetKey === targetKey &&
        lastWakeupTargetKey === targetKey &&
        nowMs - lastWakeupStartedMs < 250
      );
      const wakeupSeqAtStart = refreshSeq;
      if (!duplicateBurstInFlight) {
        lastWakeupStartedMs = nowMs;
        lastWakeupTargetKey = targetKey;
        refreshData(false, { queueIfInFlight: true, forceRestart: shouldForceRestart, includeDoctor: true });
      }
      if (focusFollowupTimer !== null) clearTimeout(focusFollowupTimer);
      focusFollowupTimer = setTimeout(() => {
        focusFollowupTimer = null;
        if (!isPopoutCompanionMode() && typeof document !== 'undefined' && document.hidden === true) return;
        if (checkHostConversationSwitch()) return;
        if (refreshSeq === wakeupSeqAtStart) {
          refreshData(false, { queueIfInFlight: true });
        }
      }, 200);
    }

    function setElVisible(el, visible) {
      if (!el) return;
      if (visible) {
        el.classList?.remove?.('hidden');
        el.hidden = false;
      } else {
        el.classList?.add?.('hidden');
        el.hidden = true;
      }
    }

    function isSafeReleaseUrl(rawUrl) {
      if (typeof rawUrl !== 'string') return false;
      return rawUrl === GITHUB_RELEASES_URL || rawUrl.startsWith(GITHUB_RELEASES_URL + '/tag/');
    }

    function formatVersionRateLimit(retryAt) {
      if (!Number.isFinite(retryAt) || retryAt <= 0) return t('versionErrRateLimit');
      try {
        const locale = currentLang === 'zh' ? 'zh-CN' : 'en-US';
        const time = new Intl.DateTimeFormat(locale, {
          hour: '2-digit',
          minute: '2-digit',
          second: '2-digit',
          hourCycle: 'h23'
        }).format(retryAt);
        return t('versionErrRateLimitUntil', { time });
      } catch {
        return t('versionErrRateLimit');
      }
    }

    function formatVersionError(payload, isUpdate) {
      const reason = payload?.reason || '';
      if (reason === 'rateLimit') return formatVersionRateLimit(payload?.retryAt);
      if (reason === 'http') return t('versionErrHttp', { status: payload?.httpStatus || '--' });
      const keyMap = {
        timeout: 'versionErrTimeout',
        noRelease: 'versionErrNoRelease',
        invalidRelease: 'versionErrInvalidRelease',
        network: 'versionErrNetwork',
        localVersion: 'versionErrLocalVersion',
        busy: 'versionErrBusy',
        releaseChanged: 'versionErrReleaseChanged',
        releaseCheck: 'versionErrNetwork',
        download: 'versionErrDownload',
        redirect: 'versionErrRedirect',
        size: 'versionErrSize',
        integrity: 'versionErrIntegrity',
        noVerifiedAsset: 'versionErrNoVerifiedAsset',
        archive: 'versionErrArchive',
        version: 'versionErrArchive',
        incomplete: 'versionErrArchive',
        notInstalled: 'versionErrNotInstalled',
        gitCheckout: 'versionErrGitCheckout',
        permission: 'versionErrPermission',
        locked: 'versionErrLocked',
        pathConflict: 'versionErrInstall',
        recovery: 'versionErrRecovery'
      };
      const base = t(keyMap[reason] || (isUpdate ? 'versionErrInstall' : 'versionErrNetwork'));
      const restored = isUpdate && payload?.diagnostics?.restored === true ? t('versionErrRestoredSuffix') : '';
      return base + restored;
    }

    function updateAutoUpdateInstallBtn() {
      const btn = document.getElementById('auto-update-install-btn');
      if (!btn) return;
      const info = versionCheckState.autoUpdateInstall || { enabled: false, source: 'default' };
      const enabled = Boolean(info.enabled);
      const lockedByEnv = info.source === 'env';
      const sep = currentLang === 'zh' ? '：' : ': ';
      btn.dataset.enabled = enabled ? '1' : '0';
      btn.disabled = versionCheckState.autoUpdateToggling || lockedByEnv;
      btn.className = enabled ? 'toggle-chip is-on' : 'toggle-chip';
      btn.textContent = `${t('autoUpdateInstallLabel')}${sep}${enabled ? t('stateOn') : t('stateOff')}`;
      btn.title = lockedByEnv ? t('autoUpdateInstallEnvTip') : t('autoUpdateInstallTip');
    }

    async function toggleAutoUpdateInstall() {
      if (versionCheckState.autoUpdateToggling) return null;
      const curInfo = versionCheckState.autoUpdateInstall || { enabled: false, source: 'default' };
      if (curInfo.source === 'env') return null;
      const nextEnabled = !curInfo.enabled;
      versionCheckState.autoUpdateToggling = true;
      versionCheckState.autoUpdateInstall = { enabled: nextEnabled, source: 'sqlite' };
      updateAutoUpdateInstallBtn();
      try {
        const res = await apiFetch('/api/auto-update', {
          method: 'POST',
          body: JSON.stringify({ enabled: nextEnabled })
        });
        const data = res && res.ok ? await res.json().catch(() => null) : null;
        if (data?.ok && data.autoUpdateInstall) {
          versionCheckState.autoUpdateInstall = data.autoUpdateInstall;
          return data;
        }
        versionCheckState.autoUpdateInstall = curInfo;
        return null;
      } catch {
        versionCheckState.autoUpdateInstall = curInfo;
        return null;
      } finally {
        versionCheckState.autoUpdateToggling = false;
        updateAutoUpdateInstallBtn();
      }
    }

    function renderVersionUpdateUi() {
      const btn = document.getElementById('version-check-btn');
      const btnDot = document.getElementById('version-check-dot');
      const btnLabel = document.getElementById('version-check-label');
      const banner = document.getElementById('version-update-banner');
      const statusEl = document.getElementById('version-status-text');
      const detailEl = document.getElementById('version-detail-text');
      const updateBtn = document.getElementById('version-update');
      const releaseLink = document.getElementById('version-release-link');
      const dismissBtn = document.getElementById('version-dismiss-btn');

      const avail = versionCheckState.available;
      const hasUpdate = Boolean(avail && avail.latestVersion);
      const isDismissed =
        hasUpdate &&
        !versionCheckState.updating &&
        !versionCheckState.updated &&
        versionCheckState.dismissedVersion === avail.latestVersion &&
        !versionCheckState.manual &&
        versionCheckState.lastUpdate?.status !== 'error';

      const autoNotice =
        versionCheckState.autoUpdatedNotice &&
        versionCheckState.autoUpdatedNotice.version &&
        versionCheckState.dismissedAutoNoticeVersion !== versionCheckState.autoUpdatedNotice.version
          ? versionCheckState.autoUpdatedNotice
          : null;

      let state = '';
      if (versionCheckState.updating) state = 'updating';
      else if (versionCheckState.updated) state = 'updated';
      else if (versionCheckState.lastUpdate?.status === 'error') state = 'error';
      else if (hasUpdate && !isDismissed) state = 'available';
      else if (versionCheckState.checking && versionCheckState.manual) state = 'checking';
      else if (versionCheckState.manual && versionCheckState.lastCheck?.status === 'error') state = 'check-error';
      else if (versionCheckState.manual && versionCheckState.lastCheck?.status === 'current') state = 'current';
      else if (autoNotice) state = 'auto-updated';

      if (btn) {
        btn.disabled = versionCheckState.checking || versionCheckState.updating;
        if (hasUpdate && !versionCheckState.updated) btn.classList.add('has-update');
        else btn.classList.remove('has-update');
      }
      setElVisible(btnDot, hasUpdate && !versionCheckState.updated);
      if (btnLabel) {
        if (versionCheckState.checking) btnLabel.textContent = t('versionCheckingBtn');
        else if (versionCheckState.updating) btnLabel.textContent = t('versionUpdatingBtn');
        else btnLabel.textContent = t('versionCheckBtn');
      }

      if (!banner) return;
      banner.dataset.state = state;
      setElVisible(banner, Boolean(state));
      if (!state) return;

      let titleText = '';
      let detailText = '';
      let showUpdateBtn = false;
      let updateBtnText = t('versionUpdateBtn');
      let releaseHref = '';
      let releaseLabel = t('versionReleaseBtn');

      if (state === 'checking') {
        titleText = t('versionChecking');
      } else if (state === 'current') {
        const ver = versionCheckState.lastCheck?.currentVersion || (cachedStats?.version || '').replace(/^v/, '') || '--';
        titleText = t('versionUpToDate', { version: ver });
      } else if (state === 'available') {
        titleText = t('versionAvailable', {
          current: avail.currentVersion || '--',
          latest: avail.latestVersion
        });
        if (versionCheckState.refreshedNoticeVersion === avail.latestVersion) {
          detailText = t('versionRefreshedConfirm', { latest: avail.latestVersion });
        }
        showUpdateBtn = true;
        updateBtnText = t('versionUpdateBtn');
        releaseHref = isSafeReleaseUrl(avail.releaseUrl) ? avail.releaseUrl : GITHUB_RELEASES_URL;
      } else if (state === 'updating') {
        titleText = t('versionUpdatingBtn');
        detailText = t('versionAvailable', {
          current: avail?.currentVersion || '--',
          latest: avail?.latestVersion || '--'
        });
      } else if (state === 'updated') {
        const targetVer = versionCheckState.lastUpdate?.version || avail?.latestVersion || '--';
        titleText = t('versionUpdatedTitle', { version: targetVer });
        detailText = versionCheckState.reloadPending
          ? t('versionUpdatedDetailReloading')
          : t('versionUpdatedDetailManual');
      } else if (state === 'auto-updated') {
        titleText = autoNotice.previousVersion
          ? t('versionAutoUpdatedTitleFrom', { version: autoNotice.version, prev: autoNotice.previousVersion })
          : t('versionAutoUpdatedTitle', { version: autoNotice.version });
        detailText = t('versionAutoUpdatedDetail');
        releaseHref = isSafeReleaseUrl(autoNotice.releaseUrl) ? autoNotice.releaseUrl : GITHUB_RELEASES_URL;
      } else if (state === 'check-error') {
        titleText = t('versionCheckFailed');
        detailText = formatVersionError(versionCheckState.lastCheck, false);
        showUpdateBtn = true;
        updateBtnText = t('versionRetryBtn');
        if (versionCheckState.lastCheck?.reason === 'rateLimit') {
          releaseHref = GITHUB_RELEASES_URL;
          releaseLabel = t('versionManualBtn');
        }
      } else if (state === 'error') {
        titleText = t('versionUpdateFailed');
        detailText = formatVersionError(versionCheckState.lastUpdate, true);
        showUpdateBtn = true;
        updateBtnText = t('versionRetryBtn');
        releaseHref = isSafeReleaseUrl(avail?.releaseUrl) ? avail.releaseUrl : GITHUB_RELEASES_URL;
        releaseLabel = t('versionManualBtn');
      }

      if (statusEl) statusEl.textContent = titleText;
      if (detailEl) {
        detailEl.textContent = detailText;
        setElVisible(detailEl, Boolean(detailText));
      }
      if (updateBtn) {
        updateBtn.textContent = updateBtnText;
        updateBtn.disabled = versionCheckState.updating || versionCheckState.checking;
        setElVisible(updateBtn, showUpdateBtn);
      }
      if (releaseLink) {
        if (releaseHref) {
          releaseLink.href = releaseHref;
          releaseLink.textContent = releaseLabel;
        }
        setElVisible(releaseLink, Boolean(releaseHref));
      }
      if (dismissBtn) {
        dismissBtn.disabled = versionCheckState.updating;
        dismissBtn.textContent = state === 'auto-updated' ? t('versionAckBtn') : t('versionDismissBtn');
        setElVisible(dismissBtn, !versionCheckState.updating);
      }
    }

    function getSavedUpdateSource() {
      try {
        const raw = localStorage.getItem('agyDartUpdateSource');
        return raw === 'official' || raw === 'cn' ? raw : 'auto';
      } catch {
        return 'auto';
      }
    }

    function renderUpdateSourceUi() {
      const src = getSavedUpdateSource();
      const isZh = typeof currentLang === 'string' && currentLang.toLowerCase().startsWith('zh');
      const labels = isZh
        ? { auto: '自动', official: '官方直连', cn: '国内镜像' }
        : { auto: 'Auto', official: 'Official', cn: 'CN Mirror' };
      const lbl = typeof document !== 'undefined' && typeof document.getElementById === 'function'
        ? document.getElementById('update-source-label')
        : null;
      if (lbl) lbl.textContent = labels[src] || labels.auto;
      if (typeof document !== 'undefined' && typeof document.querySelectorAll === 'function') {
        const btns = document.querySelectorAll('#update-source-fold [data-update-source]');
        if (btns && typeof btns.forEach === 'function') {
          btns.forEach((btn) => {
            if (!btn) return;
            const key = typeof btn.getAttribute === 'function' ? btn.getAttribute('data-update-source') : '';
            btn.textContent = labels[key] || key;
            const active = key === src;
            if (btn.classList) {
              if (typeof btn.classList.toggle === 'function') btn.classList.toggle('is-on', active);
              else if (active && typeof btn.classList.add === 'function') btn.classList.add('is-on');
              else if (!active && typeof btn.classList.remove === 'function') btn.classList.remove('is-on');
            }
            if (typeof btn.setAttribute === 'function') {
              btn.setAttribute('aria-pressed', active ? 'true' : 'false');
            }
          });
        }
      }
    }

    function setUpdateSource(source) {
      const next = source === 'official' || source === 'cn' ? source : 'auto';
      try {
        localStorage.setItem('agyDartUpdateSource', next);
      } catch {}
      renderUpdateSourceUi();
      const fold = document.getElementById('update-source-fold');
      if (fold) fold.open = false;
      const bannerActive =
        !versionCheckState.checking &&
        !versionCheckState.updating &&
        !versionCheckState.updated &&
        Boolean(
          versionCheckState.available ||
            versionCheckState.lastUpdate?.status === 'error' ||
            (versionCheckState.manual &&
              (versionCheckState.lastCheck?.status === 'error' || versionCheckState.lastCheck?.status === 'current'))
        );
      if (bannerActive) {
        void checkForUpdates(true, { fresh: true });
      }
    }

    async function checkForUpdates(manual = false, { fresh = false } = {}) {
      if (versionCheckState.checking || versionCheckState.updating) return null;
      versionCheckState.checking = true;
      versionCheckState.manual = Boolean(manual);
      if (manual) {
        versionCheckState.updated = false;
        versionCheckState.lastUpdate = null;
        versionCheckState.refreshedNoticeVersion = '';
        versionCheckState.dismissedVersion = '';
      }
      renderVersionUpdateUi();
      try {
        const payload = { mode: manual ? 'manual' : 'auto' };
        if (fresh) payload.fresh = true;
        const savedSource = getSavedUpdateSource();
        if (savedSource !== 'auto') payload.source = savedSource;
        const uiLang = typeof currentLang === 'string' && currentLang ? currentLang : (navigator.language || '');
        if (uiLang && !uiLang.toLowerCase().startsWith('zh')) payload.lang = uiLang.slice(0, 16);
        const res = await apiFetch('/api/version', {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        const data = res ? await res.json().catch(() => null) : null;
        if (!data || typeof data.status !== 'string' || !['update', 'current', 'idle', 'error'].includes(data.status)) {
          if (manual) {
            versionCheckState.lastCheck = {
              status: 'error',
              reason: res && !res.ok && Number.isFinite(res.status) ? 'http' : 'network',
              ...(res && !res.ok && Number.isFinite(res.status) ? { httpStatus: res.status } : {})
            };
          }
          return null;
        }
        versionCheckState.lastCheck = data;
        if (data.status === 'update' && typeof data.latestVersion === 'string' && data.latestVersion) {
          versionCheckState.available = data;
          versionCheckState.updated = false;
        } else if (data.status === 'current') {
          versionCheckState.available = null;
        }
        return data;
      } catch {
        if (manual) {
          versionCheckState.lastCheck = { status: 'error', reason: 'network' };
        }
        return null;
      } finally {
        versionCheckState.checking = false;
        renderVersionUpdateUi();
      }
    }

    function formatQuotaCountdownShort(resetAtMs, remainingPct, nowMs = Date.now()) {
      const ts = Number(resetAtMs || 0);
      if (!Number.isFinite(ts) || ts <= 0) {
        return Number(remainingPct) >= 100 ? t('quotaFullShort') : '--';
      }
      const diffSec = Math.floor((ts - nowMs) / 1000);
      if (diffSec <= 0) return t('quotaResetSoon');
      if (diffSec >= 86400) {
        const d = Math.floor(diffSec / 86400);
        const h = Math.floor((diffSec % 86400) / 3600);
        return `${d}d${String(h).padStart(2, '0')}h`;
      }
      if (diffSec >= 3600) {
        const h = Math.floor(diffSec / 3600);
        const m = Math.floor((diffSec % 3600) / 60);
        return `${h}h${String(m).padStart(2, '0')}m`;
      }
      if (diffSec >= 60) {
        return `${Math.ceil(diffSec / 60)}m`;
      }
      return '<1m';
    }

    function formatQuotaLocalClock(resetAtMs, nowMs = Date.now()) {
      const ts = Number(resetAtMs || 0);
      if (!Number.isFinite(ts) || ts <= 0) return '';
      try {
        const d = new Date(ts);
        const now = new Date(nowMs);
        const hh = String(d.getHours()).padStart(2, '0');
        const mm = String(d.getMinutes()).padStart(2, '0');
        if (
          d.getFullYear() === now.getFullYear() &&
          d.getMonth() === now.getMonth() &&
          d.getDate() === now.getDate()
        ) {
          return `${hh}:${mm}`;
        }
        const mo = String(d.getMonth() + 1).padStart(2, '0');
        const da = String(d.getDate()).padStart(2, '0');
        return `${mo}/${da} ${hh}:${mm}`;
      } catch {
        return '';
      }
    }

    function formatQuotaAgo(fetchedAt, nowMs = Date.now()) {
      const ts = Number(fetchedAt || 0);
      if (!Number.isFinite(ts) || ts <= 0) return t('quotaJustNow');
      const sec = Math.max(0, Math.floor((nowMs - ts) / 1000));
      if (sec < 60) return t('quotaJustNow');
      if (sec < 3600) return t('quotaMinsAgo', { m: Math.floor(sec / 60) });
      return t('quotaHoursAgo', { h: Math.floor(sec / 3600) });
    }

    function resolveQuotaLevel(bucket) {
      if (!bucket || typeof bucket !== 'object') return 'ok';
      if (bucket.level === 'critical' || bucket.level === 'warn' || bucket.level === 'ok') {
        return bucket.level;
      }
      const pct = Number(bucket.remainingPct);
      if (Number.isFinite(pct)) {
        if (pct <= 5) return 'critical';
        if (pct <= 20) return 'warn';
      }
      return 'ok';
    }

    function buildQuotaTooltip(quota, nowMs = Date.now()) {
      if (!quota || !quota.available || !quota.gemini) return t('quotaClickRefreshTip');
      const lines = [];
      const fmtLine = (tplKey, bucket) => {
        if (!bucket || bucket.disabled) return;
        const pct = Number.isFinite(Number(bucket.remainingPctExact))
          ? bucket.remainingPctExact
          : Number(bucket.remainingPct || 0);
        let reset = '';
        if (bucket.resetAtMs > 0) {
          const at = formatQuotaLocalClock(bucket.resetAtMs, nowMs);
          const inStr = formatQuotaCountdownShort(bucket.resetAtMs, bucket.remainingPct, nowMs);
          if (bucket.resetAtMs <= nowMs) {
            reset = at ? t('quotaTipResetSoonAt', { at }) : '';
          } else {
            reset = at ? t('quotaTipResetAt', { at, in: inStr }) : '';
          }
        } else if (pct >= 100) {
          reset = t('quotaTipFullReady');
        }
        lines.push(t(tplKey, { pct, reset }));
      };
      fmtLine('quotaTip5hLine', quota.gemini.fiveHour);
      fmtLine('quotaTipWkLine', quota.gemini.weekly);
      const tp = quota.thirdParty;
      if (tp && (tp.fiveHour || tp.weekly)) {
        const p5h = tp.fiveHour && !tp.fiveHour.disabled ? tp.fiveHour.remainingPct : '--';
        const pwk = tp.weekly && !tp.weekly.disabled ? tp.weekly.remainingPct : '--';
        lines.push(t('quotaTip3pLine', { p5h, pwk }));
      }
      if (quotaManualRefreshing || quota.refreshing) {
        lines.push(t('quotaTipRefreshing'));
      } else if (quota.stale) {
        lines.push(t('quotaTipStale'));
      } else {
        lines.push(t('quotaTipSynced', { ago: formatQuotaAgo(quota.fetchedAt, nowMs) }));
      }
      return lines.join('\n');
    }

    function renderQuotaUi(quota = cachedQuotaState, { nowMs = Date.now() } = {}) {
      const cardEl = document.getElementById('quota-header-card');
      const popEl = document.getElementById('popout-quota-strip');
      if (!cardEl && !popEl) return;

      const gem = quota && quota.available && quota.gemini ? quota.gemini : null;
      const b5h = gem && gem.fiveHour && !gem.fiveHour.disabled ? gem.fiveHour : null;
      const bWk = gem && gem.weekly && !gem.weekly.disabled ? gem.weekly : null;
      if (!b5h && !bWk) {
        if (cardEl) cardEl.classList.add('hidden');
        if (popEl) popEl.classList.add('hidden');
        return;
      }

      const l5h = b5h ? resolveQuotaLevel(b5h) : 'ok';
      const lWk = bWk ? resolveQuotaLevel(bWk) : 'ok';
      const cardLevel =
        l5h === 'critical' || lWk === 'critical'
          ? 'critical'
          : l5h === 'warn' || lWk === 'warn'
            ? 'warn'
            : 'ok';
      const isRefreshing = Boolean(quotaManualRefreshing || quota.refreshing);
      const isStale = Boolean(quota.stale);
      const tip = buildQuotaTooltip(quota, nowMs);

      const renderRow = (suffix, bucket, level) => {
        const rowEl = document.getElementById(`quota-row-${suffix}`);
        const barEl = document.getElementById(`quota-bar-${suffix}`);
        const pctEl = document.getElementById(`quota-pct-${suffix}`);
        const rstEl = document.getElementById(`quota-reset-${suffix}`);
        const popCol = document.getElementById(`popout-quota-col-${suffix}`);
        const popBar = document.getElementById(`popout-quota-bar-${suffix}`);
        const popVal = document.getElementById(`popout-quota-val-${suffix}`);
        if (!bucket) {
          if (rowEl) rowEl.classList.add('hidden');
          if (popCol) popCol.classList.add('hidden');
          return;
        }
        const pct = Math.max(0, Math.min(100, Math.round(Number(bucket.remainingPct || 0))));
        const resetText = formatQuotaCountdownShort(bucket.resetAtMs, pct, nowMs);
        if (rowEl) {
          rowEl.classList.remove('hidden');
          rowEl.setAttribute('data-level', level);
        }
        if (barEl) barEl.style.width = `${pct}%`;
        if (pctEl) pctEl.textContent = `${pct}%`;
        if (rstEl) rstEl.textContent = resetText;

        if (popCol) {
          popCol.classList.remove('hidden');
          popCol.setAttribute('data-level', level);
        }
        if (popBar) popBar.style.width = `${pct}%`;
        if (popVal) {
          popVal.textContent =
            resetText && resetText !== '--' ? `${pct}% · ${resetText}` : `${pct}%`;
        }
      };

      renderRow('5h', b5h, l5h);
      renderRow('wk', bWk, lWk);

      const lbl5h = document.getElementById('quota-label-5h');
      const lblWk = document.getElementById('quota-label-wk');
      const popLbl5h = document.getElementById('popout-quota-label-5h');
      const popLblWk = document.getElementById('popout-quota-label-wk');
      if (lbl5h) lbl5h.textContent = t('quota5hShort');
      if (lblWk) lblWk.textContent = t('quotaWkShort');
      if (popLbl5h) popLbl5h.textContent = t('quota5hShort');
      if (popLblWk) popLblWk.textContent = t('quotaWkShort');

      if (cardEl) {
        cardEl.classList.remove('hidden');
        if (isRefreshing) cardEl.classList.add('is-refreshing');
        else cardEl.classList.remove('is-refreshing');
        if (isStale) cardEl.classList.add('is-stale');
        else cardEl.classList.remove('is-stale');
        cardEl.setAttribute('data-level', cardLevel);
        cardEl.title = tip;
        cardEl.setAttribute('aria-busy', isRefreshing ? 'true' : 'false');
      }
      if (popEl) {
        if (isPopoutCompanionMode() && !popoutShowQuota) {
          popEl.classList.add('hidden');
        } else {
          popEl.classList.remove('hidden');
          if (isRefreshing) popEl.classList.add('is-refreshing');
          else popEl.classList.remove('is-refreshing');
          popEl.setAttribute('data-level', cardLevel);
          popEl.title = tip;
          popEl.setAttribute('aria-busy', isRefreshing ? 'true' : 'false');
        }
        if (isFramelessIslandMode() && framelessIslandExpanded) {
          scheduleFramelessBoundsRecheck(24);
        }
      }

      const crossed =
        (b5h && b5h.resetAtMs > 0 && nowMs >= b5h.resetAtMs && quota.fetchedAt > 0 && quota.fetchedAt < b5h.resetAtMs) ||
        (bWk && bWk.resetAtMs > 0 && nowMs >= bWk.resetAtMs && quota.fetchedAt > 0 && quota.fetchedAt < bWk.resetAtMs);
      if (crossed && !isRefreshing && nowMs - lastQuotaResetAutoTriggerMs >= 180000) {
        lastQuotaResetAutoTriggerMs = nowMs;
        void refreshQuotaData(false);
      }
    }

    async function refreshQuotaData(manual = true) {
      if (quotaManualRefreshing) return cachedQuotaState;
      const reqReason = manual ? 'manual' : 'reset_crossed';
      quotaManualRefreshing = true;
      renderQuotaUi(cachedQuotaState);
      try {
        const res = await apiFetch('/api/quota', {
          method: 'POST',
          body: JSON.stringify({ refresh: true, reason: reqReason })
        });
        if (res && res.ok) {
          const payload = await res.json().catch(() => null);
          if (payload && payload.quota && typeof payload.quota === 'object') {
            cachedQuotaState = payload.quota;
            if (cachedStats && typeof cachedStats === 'object') {
              cachedStats.quota = payload.quota;
            }
          }
        }
      } catch (err) {
        if (typeof console !== 'undefined' && typeof console.error === 'function') {
          console.error('Quota refresh failed:', err);
        }
      } finally {
        quotaManualRefreshing = false;
        renderQuotaUi(cachedQuotaState);
      }
      return cachedQuotaState;
    }

    function handleVersionButtonClick() {
      return checkForUpdates(true, { fresh: true });
    }

    function handleVersionUpdateClick() {
      if (
        (versionCheckState.manual && versionCheckState.lastCheck?.status === 'error' && !versionCheckState.available) ||
        (versionCheckState.lastUpdate?.status === 'error' &&
          (versionCheckState.lastUpdate?.reason === 'releaseChanged' || !versionCheckState.available))
      ) {
        return checkForUpdates(true, { fresh: true });
      }
      return runPluginUpdate();
    }

    function pollForUpdatedRestart(targetVersion, attempt = 0) {
      if (attempt >= 12) {
        versionCheckState.reloadPending = false;
        renderVersionUpdateUi();
        return;
      }
      versionReloadTimer = setTimeout(async () => {
        versionReloadTimer = null;
        try {
          const res = await apiFetch('/api/stats', {
            method: 'POST',
            body: JSON.stringify({ scope: currentScope, conversationId: getActiveConversationId() })
          });
          if (res && res.ok) {
            const s = await res.json().catch(() => null);
            const rawVer = typeof s?.version === 'string' ? s.version.replace(/^v/, '') : '';
            if (rawVer === targetVersion) {
              if (typeof window?.location?.reload === 'function') {
                window.location.reload();
                return;
              }
            }
          }
        } catch {}
        pollForUpdatedRestart(targetVersion, attempt + 1);
      }, 750);
    }

    async function runPluginUpdate() {
      const targetVersion = versionCheckState.available?.latestVersion;
      if (!targetVersion || versionCheckState.updating || versionCheckState.checking) return null;
      versionCheckState.updating = true;
      versionCheckState.updated = false;
      versionCheckState.lastUpdate = null;
      versionCheckState.refreshedNoticeVersion = '';
      versionCheckState.manual = true;
      renderVersionUpdateUi();
      try {
        const payload = { version: targetVersion, source: getSavedUpdateSource() };
        const uiLang = typeof currentLang === 'string' && currentLang ? currentLang : (navigator.language || '');
        if (uiLang) payload.lang = uiLang.slice(0, 16);
        const res = await apiFetch('/api/update', {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        const data = res ? await res.json().catch(() => null) : null;
        if (!data || (data.status !== 'updated' && data.status !== 'error')) {
          versionCheckState.lastUpdate = { status: 'error', reason: 'install' };
          return versionCheckState.lastUpdate;
        }
        versionCheckState.lastUpdate = data;
        if (data.status === 'updated') {
          const nextVer = data.version || targetVersion;
          versionCheckState.updated = true;
          versionCheckState.available = null;
          versionCheckState.reloadPending = Boolean(window?.sidecar);
          if (versionCheckState.reloadPending) {
            pollForUpdatedRestart(nextVer, 0);
          } else {
            const verEl = document.getElementById('dashboard-version');
            if (verEl && nextVer) verEl.textContent = 'v' + nextVer;
          }
        } else if (data.status === 'error' && data.reason === 'releaseChanged') {
          const freshRel =
            data.latestRelease &&
            typeof data.latestRelease === 'object' &&
            typeof data.latestRelease.latestVersion === 'string' &&
            data.latestRelease.latestVersion
              ? data.latestRelease
              : null;
          if (freshRel) {
            versionCheckState.available = { status: 'update', ...freshRel };
            versionCheckState.refreshedNoticeVersion = freshRel.latestVersion;
            versionCheckState.lastUpdate = null;
            versionCheckState.dismissedVersion = '';
          } else if (data.alreadyCurrent === true) {
            versionCheckState.available = null;
            versionCheckState.lastUpdate = null;
            versionCheckState.lastCheck = {
              ok: true,
              status: 'current',
              currentVersion:
                (typeof data.currentVersion === 'string' && data.currentVersion) ||
                (cachedStats?.version || '').replace(/^v/, '') ||
                ''
            };
          } else {
            versionCheckState.available = null;
          }
        }
        return data;
      } catch {
        versionCheckState.lastUpdate = { status: 'error', reason: 'network' };
        return versionCheckState.lastUpdate;
      } finally {
        versionCheckState.updating = false;
        renderVersionUpdateUi();
      }
    }

    function dismissVersionBanner() {
      if (versionCheckState.updating) return;
      const activeNoticeVer = versionCheckState.autoUpdatedNotice?.version || '';
      if (versionCheckState.available?.latestVersion) {
        versionCheckState.dismissedVersion = versionCheckState.available.latestVersion;
      }
      if (activeNoticeVer) {
        versionCheckState.dismissedAutoNoticeVersion = activeNoticeVer;
        versionCheckState.autoUpdatedNotice = null;
        void apiFetch('/api/auto-update', {
          method: 'POST',
          body: JSON.stringify({ dismissNotice: true })
        }).catch(() => {});
      }
      versionCheckState.manual = false;
      versionCheckState.updated = false;
      versionCheckState.lastCheck = null;
      versionCheckState.lastUpdate = null;
      versionCheckState.refreshedNoticeVersion = '';
      renderVersionUpdateUi();
    }


    function handleHostRouteChange() {
      checkHostConversationSwitch();
    }

    function handleHostBridgeMessage(ev) {
      if (!window.sidecar || typeof window.sidecar !== 'object') return;
      if (
        typeof window !== 'undefined' &&
        window.parent &&
        window.parent !== window &&
        ev &&
        ev.source !== undefined &&
        ev.source !== null &&
        ev.source !== window.parent
      ) {
        return;
      }
      const msgType = ev && ev.data && typeof ev.data.type === 'string' ? ev.data.type : '';
      if (msgType === 'conversation-change' || msgType === 'active-conversation-change') {
        const nextId =
          typeof ev.data?.payload?.conversationId === 'string'
            ? ev.data.payload.conversationId.trim()
            : typeof ev.data?.conversationId === 'string'
              ? ev.data.conversationId.trim()
              : '';
        if (!isSpecificConversationId(nextId)) return;
        bridgedHostConvId = nextId;
        try {
          window.sidecar.conversationId = nextId;
        } catch {}
        if (!checkHostConversationSwitch()) {
          markNativeHostFocusEvent({ force: true });
          refreshData(false, { queueIfInFlight: true, forceRestart: true });
        }
      }
    }

    function handleSidecarHostInteraction(ev) {
      if (!window.sidecar) return;
      if (ev?.target && typeof ev.target.closest === 'function' && ev.target.closest('#popout-window-btn')) {
        return;
      }
      markNativeHostFocusEvent({ triggerRefresh: true, force: false });
    }

    function initContainerRevealObserver() {
      if (
        containerRevealObserver ||
        typeof IntersectionObserver !== 'function' ||
        typeof document === 'undefined' ||
        !document.body
      ) {
        return;
      }
      try {
        containerRevealObserver = new IntersectionObserver((entries) => {
          const entry = Array.isArray(entries) && entries.length > 0 ? entries[entries.length - 1] : null;
          if (!entry) return;
          const isVisible = Boolean(entry.isIntersecting || (entry.intersectionRatio && entry.intersectionRatio > 0));
          if (!isVisible) {
            lastContainerWasHidden = true;
          } else if (lastContainerWasHidden) {
            lastContainerWasHidden = false;
            markNativeHostFocusEvent({ force: false });
            triggerWakeupRefresh();
          }
        }, { threshold: 0 });
        containerRevealObserver.observe(document.body);
      } catch {
        containerRevealObserver = null;
      }
    }

    function bindHostSwitchListeners() {
      if (hostSwitchListenersBound) return;
      hostSwitchListenersBound = true;
      if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
        window.addEventListener('popstate', handleHostRouteChange);
        window.addEventListener('hashchange', handleHostRouteChange);
        window.addEventListener('message', handleHostBridgeMessage);
      }
      if (window.sidecar && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
        document.addEventListener('pointerdown', handleSidecarHostInteraction, true);
        document.addEventListener('keydown', handleSidecarHostInteraction, true);
      }
    }

    function startHostSwitchWatcher() {
      if (hostSwitchWatchTimer !== null) return;
      if (typeof setInterval !== 'function') return;
      hostSwitchWatchTimer = setInterval(() => {
        checkHostConversationSwitch();
      }, HOST_SWITCH_WATCH_MS);
    }

    function ensureKvTtlTimerAlive() {
      if (!kvTtlState) return;
      renderLocalTtlCountdown();
      if (kvTtlTimer === null && kvTtlState && computeLocalTtlSnapshot(kvTtlState) && typeof setInterval === 'function') {
        kvTtlTimer = setInterval(renderLocalTtlCountdown, 1000);
      }
    }

    function runAutoPollTick({ fromWorker = false } = {}) {
      const popoutMode = isPopoutCompanionMode();
      if (!popoutMode && typeof document !== 'undefined' && document.hidden === true) return;
      const nowMs = Date.now();
      if (popoutMode) {
        if (fromWorker && kvTtlState) {
          renderLocalTtlCountdown();
        }
        const minGapMs = Math.max(400, POPOUT_POLL_INTERVAL_MS - 250);
        const shouldCoalesce = fromWorker || Boolean(popoutTickerWorker);
        if (
          shouldCoalesce &&
          lastAutoPollTriggerMs > 0 &&
          nowMs >= lastAutoPollTriggerMs &&
          nowMs - lastAutoPollTriggerMs < minGapMs
        ) {
          return;
        }
      }
      lastAutoPollTriggerMs = nowMs;
      if (cachedQuotaState && cachedQuotaState.available) {
        renderQuotaUi(cachedQuotaState, { nowMs });
      }
      refreshData(false);
      if (!popoutMode && nowMs - lastSafetyAuditFetchMs >= 15000) {
        void refreshSafetyAudit(false);
      }
    }

    function stopPopoutWorkerTicker() {
      if (!popoutTickerWorker) return;
      const worker = popoutTickerWorker;
      popoutTickerWorker = null;
      try { worker.postMessage?.({ type: 'stop' }); } catch {}
      try { worker.terminate?.(); } catch {}
    }

    function startPopoutWorkerTicker() {
      if (!isPopoutCompanionMode() || popoutTickerWorker || typeof Worker !== 'function') {
        return false;
      }
      try {
        const worker = new Worker('/ui/popout-worker.js');
        worker.onmessage = (ev) => {
          const msg = ev && ev.data && typeof ev.data === 'object' ? ev.data : null;
          if (msg && msg.type && msg.type !== 'tick') return;
          runAutoPollTick({ fromWorker: true });
        };
        worker.onerror = () => {
          stopPopoutWorkerTicker();
        };
        popoutTickerWorker = worker;
        return true;
      } catch {
        popoutTickerWorker = null;
        return false;
      }
    }

    function startDashboardPolling() {
      startHostSwitchWatcher();
      if (pollTimer === null && typeof setInterval === 'function') {
        const pollMs = isPopoutCompanionMode() ? POPOUT_POLL_INTERVAL_MS : 3000;
        pollTimer = setInterval(() => {
          runAutoPollTick({ fromWorker: false });
        }, pollMs);
      }
      startPopoutWorkerTicker();
    }

    function teardownDashboardLifecycle() {
      abortInFlightAutoRefresh();
      stopPopoutWorkerTicker();
      stopKvTtlTimer();
      stopWdLiveTimer();
      clearPendingJumpFallbackTimer();
      clearManualWarmTimeoutTimer();
      if (popoutFeedbackTimer !== null) {
        clearTimeout(popoutFeedbackTimer);
        popoutFeedbackTimer = null;
      }
      popoutFeedbackTipKey = '';
      popoutFeedbackLabelKey = '';
      popoutQuickHandoffBusyKind = '';
      if (safetyAuditTimer !== null) {
        clearTimeout(safetyAuditTimer);
        safetyAuditTimer = null;
      }
      if (versionReloadTimer !== null) {
        clearTimeout(versionReloadTimer);
        versionReloadTimer = null;
      }
      if (focusFollowupTimer !== null) {
        clearTimeout(focusFollowupTimer);
        focusFollowupTimer = null;
      }
      if (jumpPillFlashTimer !== null) {
        clearTimeout(jumpPillFlashTimer);
        jumpPillFlashTimer = null;
      }
      if (pollTimer !== null) {
        clearInterval(pollTimer);
        pollTimer = null;
      }
      if (hostSwitchWatchTimer !== null) {
        clearInterval(hostSwitchWatchTimer);
        hostSwitchWatchTimer = null;
      }
      if (handoffCopyResetTimer !== null) {
        clearTimeout(handoffCopyResetTimer);
        handoffCopyResetTimer = null;
      }
      if (handoffPromptCopyResetTimer !== null) {
        clearTimeout(handoffPromptCopyResetTimer);
        handoffPromptCopyResetTimer = null;
      }
      if (handoffCompactCopyResetTimer !== null) {
        clearTimeout(handoffCompactCopyResetTimer);
        handoffCompactCopyResetTimer = null;
      }
      if (handoffGreetingCustomDebounceTimer !== null) {
        clearTimeout(handoffGreetingCustomDebounceTimer);
        handoffGreetingCustomDebounceTimer = null;
      }
      if (popoutQuickPromptResetTimer !== null) {
        clearTimeout(popoutQuickPromptResetTimer);
        popoutQuickPromptResetTimer = null;
      }
      if (popoutQuickBriefResetTimer !== null) {
        clearTimeout(popoutQuickBriefResetTimer);
        popoutQuickBriefResetTimer = null;
      }
      if (popoutQuickCompactResetTimer !== null) {
        clearTimeout(popoutQuickCompactResetTimer);
        popoutQuickCompactResetTimer = null;
      }
      if (wdCopyResetTimer !== null) {
        clearTimeout(wdCopyResetTimer);
        wdCopyResetTimer = null;
      }
      if (starCopyHideTimer !== null) {
        clearTimeout(starCopyHideTimer);
        starCopyHideTimer = null;
      }
      if (sectionNavFlashTimer !== null) {
        clearTimeout(sectionNavFlashTimer);
        sectionNavFlashTimer = null;
      }
      if (sectionJumpResizeObserver && typeof sectionJumpResizeObserver.disconnect === 'function') {
        sectionJumpResizeObserver.disconnect();
        sectionJumpResizeObserver = null;
      }
      if (containerRevealObserver && typeof containerRevealObserver.disconnect === 'function') {
        containerRevealObserver.disconnect();
        containerRevealObserver = null;
      }
      stopFramelessIslandStream();
      if (framelessHoverExpandTimer !== null) {
        clearTimeout(framelessHoverExpandTimer);
        framelessHoverExpandTimer = null;
      }
      if (framelessHoverCollapseTimer !== null) {
        clearTimeout(framelessHoverCollapseTimer);
        framelessHoverCollapseTimer = null;
      }
      if (framelessResizeTimer !== null) {
        clearTimeout(framelessResizeTimer);
        framelessResizeTimer = null;
      }
      if (framelessResizeObserver && typeof framelessResizeObserver.disconnect === 'function') {
        framelessResizeObserver.disconnect();
        framelessResizeObserver = null;
      }
      unbindFramelessIslandListeners();
      lastContainerWasHidden = false;
      lastWakeupStartedMs = 0;
      lastWakeupTargetKey = '';
      sectionJumpListenersBound = false;
      hostSwitchListenersBound = false;
      if (typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
        window.removeEventListener('scroll', scheduleSectionSpy);
        window.removeEventListener('resize', scheduleSectionJumpLayout);
        window.removeEventListener('wheel', clearPinnedJumpSection);
        window.removeEventListener('touchstart', clearPinnedJumpSection);
        window.removeEventListener('keydown', handleSectionManualScrollKey);
        window.removeEventListener('popstate', handleHostRouteChange);
        window.removeEventListener('hashchange', handleHostRouteChange);
        window.removeEventListener('message', handleHostBridgeMessage);
      }
      if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
        document.removeEventListener('pointerdown', handleSidecarHostInteraction, true);
        document.removeEventListener('keydown', handleSidecarHostInteraction, true);
      }
      if (themeMediaQuery && themeMediaQueryHandler) {
        if (typeof themeMediaQuery.removeEventListener === 'function') {
          themeMediaQuery.removeEventListener('change', themeMediaQueryHandler);
        } else if (typeof themeMediaQuery.removeListener === 'function') {
          themeMediaQuery.removeListener(themeMediaQueryHandler);
        }
        themeMediaQuery = null;
        themeMediaQueryHandler = null;
      }
    }

    function resumeDashboardLifecycle() {
      initThemeSync();
      initSectionJumpSpy();
      initContainerRevealObserver();
      bindHostSwitchListeners();
      if (isFramelessIslandMode()) {
        bindFramelessIslandListeners();
        void startFramelessIslandStream();
      }
      triggerWakeupRefresh({ forcePreempt: true });
    }

    initThemeSync();
    initSectionJumpSpy();
    initContainerRevealObserver();
    bindHostSwitchListeners();
    bindWatchdogJumpListeners();
    resolveHostWorkspacePaths();
    bootstrapGlobalKeepaliveFromDom();
    applyLanguageUi();
    void initPopoutUi();
    refreshData(true, { fromStartup: true });
    scheduleInitialSafetyAudit();
    startDashboardPolling();
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', () => {
        const wasHidden = lastDocHiddenForFocus;
        lastDocHiddenForFocus = Boolean(document.hidden);
        if (document.hidden === false) {
          if (wasHidden) {
            markNativeHostFocusEvent({ force: false });
          }
          triggerWakeupRefresh({ forcePreempt: isPopoutCompanionMode() });
        }
      });
      document.addEventListener('resume', () => {
        triggerWakeupRefresh({ forcePreempt: true });
      });
    }
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('focus', () => {
        markNativeHostFocusEvent({ force: false });
        triggerWakeupRefresh();
      });
      window.addEventListener('beforeunload', teardownDashboardLifecycle);
      window.addEventListener('pagehide', teardownDashboardLifecycle);
      window.addEventListener('pageshow', (ev) => {
        if (ev && ev.persisted) {
          resumeDashboardLifecycle();
        }
      });
    }
