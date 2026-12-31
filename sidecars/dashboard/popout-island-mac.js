/**
 * Zero-dependency macOS frameless Dynamic Island companion host
 * powered by built-in AppKit (NSPanel) + WebKit (WKWebView) via JXA (`osascript -l JavaScript`).
 *
 * Capabilities:
 *   - Starts as a compact top-center floating capsule and morphs smoothly on hover/click via
 *     a same-origin `webkit.messageHandlers.agyIsland` bridge (`resize`, `setPin`, `setHostOnly`,
 *     `focus`, `startDrag`, `copyText`, `close`).
 *   - Supports dynamic always-on-top level switching, Antigravity-only auto-hide (`hostOnly` via
 *     `NSWorkspaceDidActivateApplicationNotification`), native `NSPasteboard` copy, parent PID
 *     orphan guard, kernel-backed `flock` single-instance lock (exit 11 on contention), bounded
 *     crash log, and deterministic Demo smoke mode for CI.
 *
 * Security invariants:
 *   - Reads loopback URL and config strictly from `AGY_DART_ISLAND_*` env vars (never argv).
 *   - Rejects any non-HTTP or non-loopback origin (exit code 2) before creating WebView.
 *   - Enforces same-origin checks on every `WKScriptMessageHandler` call and blocks external
 *     navigations inside WebView (opening external http/https links in the system browser).
 *   - Rejects symlinks and path traversal on lock/log paths.
 */
ObjC.import("Cocoa");
ObjC.import("WebKit");
ObjC.import("stdlib");

var LOCK_EX = 2;
var LOCK_NB = 4;
var LOCK_UN = 8;
var MAX_LOG_BYTES = 131072;
var MAX_CLIPBOARD_CHARS = 524288;

var _flockBound = false;
var _killBound = false;
var _errnoBound = false;
var _evalJsBound = false;
var _evalJsSel = null;
var _evalJsBindErr = "";
var _lockHandle = null;
var _lockFd = -1;
var _crashLogPath = "";

try {
  ObjC.bindFunction("flock", ["int", ["int", "int"]]);
  _flockBound = true;
} catch (e) {}

try {
  ObjC.bindFunction("kill", ["int", ["int", "int"]]);
  _killBound = true;
} catch (e) {}

try {
  ObjC.bindFunction("__error", ["int*", []]);
  _errnoBound = true;
} catch (e) {}

try {
  ObjC.bindFunction("sel_registerName", ["void*", ["string"]]);
  ObjC.bindFunction("objc_msgSend", ["void", ["id", "void*", "id", "void*"]]);
  _evalJsSel = $.sel_registerName("evaluateJavaScript:completionHandler:");
  _evalJsBound = Boolean(_evalJsSel);
} catch (e) {
  _evalJsBindErr = String(e);
}

function isObjCNil(v) {
  if (!v) return true;
  try {
    return typeof v.isNil === "function" && Boolean(v.isNil());
  } catch (e) {
    return false;
  }
}

function unwrapStr(nsVal) {
  if (isObjCNil(nsVal)) return "";
  try {
    var out = ObjC.unwrap(nsVal);
    return typeof out === "string" ? out : "";
  } catch (e) {
    return "";
  }
}

function readEnv(name, fallback) {
  try {
    var ptr = $.getenv(name);
    if (!ptr) return fallback;
    var val = unwrapStr($.NSString.stringWithUTF8String(ptr));
    return val && val.trim() ? val.trim() : fallback;
  } catch (e) {
    return fallback;
  }
}

function clampNum(raw, min, max, fallback) {
  var n = Number(raw);
  if (!Number.isFinite(n)) return fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
}

function parseLoopbackOrigin(raw) {
  if (!raw || typeof raw !== "string") return "";
  var m = /^(http:\/\/(?:127\.0\.0\.1|localhost|\[::1\]):([1-9]\d{0,4}))(\/[^\s]*)?$/i.exec(raw.trim());
  if (!m) return "";
  var port = Number(m[2]);
  if (!Number.isFinite(port) || port < 1 || port > 65535) return "";
  return m[1].toLowerCase();
}

function isSafeLoopbackUrl(raw) {
  return Boolean(parseLoopbackOrigin(raw));
}

function isSafePosixAbsPath(raw) {
  if (!raw || typeof raw !== "string") return false;
  var p = raw.trim();
  if (!p || p.length > 512) return false;
  if (/[\x00-\x1f\x7f]/.test(p)) return false;
  if (p.charAt(0) !== "/" || p.indexOf("//") === 0) return false;
  var parts = p.split("/");
  for (var i = 0; i < parts.length; i++) {
    if (parts[i] === "..") return false;
  }
  return true;
}

function isPathSymlink(absPath) {
  try {
    var fm = $.NSFileManager.defaultManager;
    var attrs = fm.attributesOfItemAtPathError($(absPath), $());
    if (isObjCNil(attrs)) return false;
    var ftype = unwrapStr(attrs.objectForKey($.NSFileType));
    return ftype === unwrapStr($.NSFileTypeSymbolicLink);
  } catch (e) {
    return false;
  }
}

function getTempDir() {
  var raw = unwrapStr($.NSTemporaryDirectory());
  if (raw && raw.charAt(0) === "/") {
    return raw.replace(/\/+$/, "");
  }
  return "";
}

function resolveSafeLogPath(raw) {
  if (isSafePosixAbsPath(raw)) return raw.trim();
  var dir = getTempDir();
  if (!dir) return "";
  return dir + "/agy-dart-island-crash.log";
}

function writeCrashStderr(line) {
  try {
    var nsData = $(line).dataUsingEncoding($.NSUTF8StringEncoding);
    if (isObjCNil(nsData)) return;
    var stderr = $.NSFileHandle.fileHandleWithStandardError;
    if (!isObjCNil(stderr)) {
      stderr.writeData(nsData);
    }
  } catch (e) {}
}

function logCrash(source, detail) {
  try {
    var line = new Date().toISOString() + " [" + String(source || "island") + "] " + String(detail || "") + "\n";
    if (!_crashLogPath || !isSafePosixAbsPath(_crashLogPath)) {
      writeCrashStderr(line);
      return;
    }
    if (isPathSymlink(_crashLogPath)) {
      writeCrashStderr(line);
      return;
    }
    var fm = $.NSFileManager.defaultManager;
    var nsPath = $(_crashLogPath);
    var dir = unwrapStr(nsPath.stringByDeletingLastPathComponent);
    if (dir && !fm.fileExistsAtPath($(dir))) {
      fm.createDirectoryAtPathWithIntermediateDirectoriesAttributesError($(dir), true, $(), $());
    }
    var nsData = $(line).dataUsingEncoding($.NSUTF8StringEncoding);
    if (isObjCNil(nsData)) return;
    var truncate = false;
    if (fm.fileExistsAtPath(nsPath)) {
      var attrs = fm.attributesOfItemAtPathError(nsPath, $());
      if (!isObjCNil(attrs)) {
        var sizeNum = attrs.objectForKey($.NSFileSize);
        if (!isObjCNil(sizeNum) && Number(ObjC.unwrap(sizeNum)) >= MAX_LOG_BYTES) {
          truncate = true;
        }
      }
    } else {
      truncate = true;
    }
    if (truncate) {
      nsData.writeToFileAtomically(nsPath, true);
    } else {
      var fh = $.NSFileHandle.fileHandleForWritingAtPath(nsPath);
      if (!isObjCNil(fh)) {
        fh.seekToEndOfFile;
        fh.writeData(nsData);
        fh.closeFile;
      } else {
        nsData.writeToFileAtomically(nsPath, true);
      }
    }
  } catch (e) {}
}

// Note: open(..., O_NOFOLLOW) is variadic and unsafe to bind via ObjC.bindFunction on arm64 Darwin,
// so lock/log paths stay in per-user NSTemporaryDirectory() (or explicit env paths) and check symlink state.
function acquireSingleInstanceLock(lockPath) {
  if (!_flockBound) {
    logCrash("lock", "flock_unbound");
    return false;
  }
  if (!isSafePosixAbsPath(lockPath)) {
    logCrash("lock", "invalid_lock_path:" + (lockPath || "<empty>"));
    return false;
  }
  if (isPathSymlink(lockPath)) {
    logCrash("lock", "symlink_refused");
    return false;
  }
  try {
    var fm = $.NSFileManager.defaultManager;
    var nsPath = $(lockPath);
    var dir = unwrapStr(nsPath.stringByDeletingLastPathComponent);
    if (dir && !fm.fileExistsAtPath($(dir))) {
      var dirAttrs = $.NSDictionary.dictionaryWithObjectForKey(
        $.NSNumber.numberWithUnsignedLong(448),
        $.NSFilePosixPermissions
      );
      if (!fm.createDirectoryAtPathWithIntermediateDirectoriesAttributesError($(dir), true, dirAttrs, $())) {
        logCrash("lock", "mkdir_failed");
        return false;
      }
    }
    if (!fm.fileExistsAtPath(nsPath)) {
      var fileAttrs = $.NSDictionary.dictionaryWithObjectForKey(
        $.NSNumber.numberWithUnsignedLong(384),
        $.NSFilePosixPermissions
      );
      if (!fm.createFileAtPathContentsAttributes(nsPath, $.NSData.data, fileAttrs)) {
        logCrash("lock", "create_failed");
        return false;
      }
    }
    if (isPathSymlink(lockPath)) {
      logCrash("lock", "symlink_refused_after_create");
      return false;
    }
    var fh = $.NSFileHandle.fileHandleForUpdatingAtPath(nsPath);
    if (isObjCNil(fh)) {
      logCrash("lock", "open_failed");
      return false;
    }
    var fd = fh.fileDescriptor;
    if (typeof fd !== "number" || fd <= 2) {
      fh.closeFile;
      logCrash("lock", "invalid_fd:" + String(fd));
      return false;
    }
    var rc = $.flock(fd, LOCK_EX | LOCK_NB);
    if (rc !== 0) {
      fh.closeFile;
      logCrash("lock", "flock_busy_or_failed");
      return false;
    }
    try {
      var pidData = $(String($.NSProcessInfo.processInfo.processIdentifier) + "\n").dataUsingEncoding(
        $.NSUTF8StringEncoding
      );
      if (!isObjCNil(pidData)) {
        fh.truncateFileAtOffset(0);
        fh.writeData(pidData);
      }
    } catch (e) {}
    _lockHandle = fh;
    _lockFd = fd;
    return true;
  } catch (e) {
    logCrash("lock", String(e));
    return false;
  }
}

function releaseSingleInstanceLock() {
  try {
    if (_flockBound && _lockFd >= 0) {
      $.flock(_lockFd, LOCK_UN);
    }
  } catch (e) {}
  try {
    if (_lockHandle) {
      _lockHandle.closeFile;
    }
  } catch (e) {}
  _lockHandle = null;
  _lockFd = -1;
}

function isParentAlive(parentPid) {
  if (!parentPid || parentPid <= 1 || !_killBound) return true;
  try {
    if ($.kill(parentPid, 0) === 0) return true;
    // Darwin EPERM means the process exists. Only ESRCH confirms its exit.
    return !_errnoBound || $.__error()[0] !== 3;
  } catch (e) {
    return true;
  }
}

function isAntigravityHostApp(runningApp, ownPid) {
  if (isObjCNil(runningApp)) return false;
  try {
    var pid = Number(runningApp.processIdentifier);
    if (pid && ownPid && pid === ownPid) return true;
    var name = unwrapStr(runningApp.localizedName).toLowerCase().trim();
    var bundleId = unwrapStr(runningApp.bundleIdentifier).toLowerCase().trim();
    var execUrl = runningApp.executableURL;
    var execPath = !isObjCNil(execUrl) ? unwrapStr(execUrl.path).toLowerCase().trim() : "";

    if (
      name === "antigravity" ||
      name === "antigravity ide" ||
      name === "antigravity-ide" ||
      name === "antigravity-desktop"
    ) {
      return true;
    }
    if (bundleId && bundleId.indexOf("antigravity") >= 0) {
      return true;
    }
    if (execPath) {
      var slashIdx = execPath.lastIndexOf("/");
      var base = slashIdx >= 0 ? execPath.slice(slashIdx + 1) : execPath;
      if (
        base === "antigravity" ||
        base === "antigravity ide" ||
        base === "antigravity-ide" ||
        base === "antigravity-desktop"
      ) {
        return true;
      }
      if (
        base === "electron" &&
        (execPath.indexOf("/antigravity") >= 0 || execPath.indexOf("antigravity.app/") >= 0)
      ) {
        return true;
      }
    }
  } catch (e) {
    return true;
  }
  return false;
}

function openExternalUrl(rawUrl) {
  if (!rawUrl || typeof rawUrl !== "string") return;
  if (!/^https?:\/\//i.test(rawUrl)) return;
  try {
    var nsUrl = $.NSURL.URLWithString($(rawUrl));
    if (!isObjCNil(nsUrl)) {
      $.NSWorkspace.sharedWorkspace.openURL(nsUrl);
    }
  } catch (e) {}
}

function copyTextToPasteboard(text) {
  if (typeof text !== "string" || !text.length) return false;
  var safeText = text.length > MAX_CLIPBOARD_CHARS ? text.slice(0, MAX_CLIPBOARD_CHARS) : text;
  try {
    var pb = $.NSPasteboard.generalPasteboard;
    if (isObjCNil(pb)) return false;
    pb.clearContents;
    return Boolean(pb.setStringForType($(safeText), $.NSPasteboardTypeString));
  } catch (e) {
    logCrash("pasteboard", String(e));
    return false;
  }
}

function run() {
  var isDemoMode = readEnv("AGY_DART_ISLAND_DEMO", "0") === "1";
  var smokeExitMs = clampNum(readEnv("AGY_DART_ISLAND_SMOKE_EXIT_MS", "0"), 0, 60000, 0);
  var targetUrl = readEnv("AGY_DART_ISLAND_URL", "");
  var rawLogPath = readEnv("AGY_DART_ISLAND_LOG_PATH", "");
  _crashLogPath = resolveSafeLogPath(rawLogPath);

  var allowedOrigin = "";
  if (!isDemoMode) {
    allowedOrigin = parseLoopbackOrigin(targetUrl);
    if (!allowedOrigin) {
      $.exit(2);
      return;
    }
  } else if (targetUrl) {
    allowedOrigin = parseLoopbackOrigin(targetUrl);
  }

  var defaultLockName = isDemoMode ? "agy-dart-island-demo.lock" : "agy-dart-island.lock";
  var rawLockPath = readEnv("AGY_DART_ISLAND_LOCK_PATH", "");
  var lockDir = getTempDir();
  var lockPath = isSafePosixAbsPath(rawLockPath) ? rawLockPath : lockDir ? lockDir + "/" + defaultLockName : "";
  if (!acquireSingleInstanceLock(lockPath)) {
    $.exit(11);
    return;
  }

  var initialWidth = clampNum(readEnv("AGY_DART_ISLAND_WIDTH", "276"), 220, 440, 276);
  var startW = isDemoMode ? 276 : Math.min(initialWidth, 276);
  var startH = 36;
  var wantPin = readEnv("AGY_DART_ISLAND_PIN", "1") !== "0";
  var wantHostOnly = readEnv("AGY_DART_ISLAND_HOST_ONLY", "1") !== "0";
  var parentPid = clampNum(readEnv("AGY_DART_ISLAND_PARENT_PID", "0"), 0, 4194304, 0);
  var ownPid = Number($.NSProcessInfo.processInfo.processIdentifier) || 0;

  var app = $.NSApplication.sharedApplication;
  app.setActivationPolicy($.NSApplicationActivationPolicyAccessory);

  function getActiveVisibleFrame(panelRef) {
    var screen = null;
    try {
      if (!isObjCNil(panelRef)) screen = panelRef.screen;
    } catch (e) {}
    if (isObjCNil(screen)) {
      try {
        screen = $.NSScreen.mainScreen;
      } catch (e) {}
    }
    if (!isObjCNil(screen)) {
      var vf = screen.visibleFrame;
      if (vf && vf.size && vf.size.width > 100 && vf.size.height > 100) {
        return vf;
      }
    }
    return $.NSMakeRect(0, 0, 1440, 900);
  }

  var visFrame = getActiveVisibleFrame(null);
  var topInset = 8;
  var anchorCenterX = Math.round(visFrame.origin.x + visFrame.size.width / 2);
  var anchorTopY = Math.round(visFrame.origin.y + visFrame.size.height - topInset);
  var userMoved = false;
  var isDragging = false;
  var isExpanded = false;
  var isExpandedLocked = false;
  var isOverlayVisible = true;
  var parentMissCount = 0;
  var pointerGuardTimer = null;
  var outsideSinceMs = 0;
  var focusHoldUntilMs = 0;
  var bridgeDelegate = null;
  var webView = null;

  var startX = Math.round(anchorCenterX - startW / 2);
  var startY = Math.round(anchorTopY - startH);
  var initFrame = $.NSMakeRect(startX, startY, startW, startH);

  var styleMask = $.NSWindowStyleMaskBorderless | $.NSWindowStyleMaskNonactivatingPanel;
  var panel = $.NSPanel.alloc.initWithContentRectStyleMaskBackingDefer(
    initFrame,
    styleMask,
    $.NSBackingStoreBuffered,
    false
  );
  panel.setTitle($("agy-dart Companion"));
  panel.setOpaque(false);
  panel.setBackgroundColor($.NSColor.clearColor);
  panel.setHasShadow(true);
  panel.setMovableByWindowBackground(true);
  panel.setHidesOnDeactivate(false);
  panel.setWorksWhenModal(true);
  panel.setAcceptsMouseMovedEvents(true);
  panel.setLevel(wantPin ? $.NSFloatingWindowLevel : $.NSNormalWindowLevel);
  panel.setCollectionBehavior(
    $.NSWindowCollectionBehaviorCanJoinAllSpaces | $.NSWindowCollectionBehaviorFullScreenAuxiliary
  );

  var contentView = panel.contentView;
  contentView.setWantsLayer(true);
  contentView.layer.setCornerRadius(18.0);
  contentView.layer.setMasksToBounds(true);

  function captureAnchorFromPanel() {
    try {
      var f = panel.frame;
      anchorCenterX = Math.round(f.origin.x + f.size.width / 2);
      anchorTopY = Math.round(f.origin.y + f.size.height);
    } catch (e) {}
  }

  function applyPanelBounds(reqW, reqH, reqRadius, animate) {
    var w = clampNum(reqW, 220, 440, 276);
    var h = clampNum(reqH, 34, 480, 36);
    var r = clampNum(reqRadius, 0, 24, 18);
    var vf = getActiveVisibleFrame(panel);

    if (!userMoved) {
      anchorCenterX = Math.round(vf.origin.x + vf.size.width / 2);
      anchorTopY = Math.round(vf.origin.y + vf.size.height - topInset);
    }

    var minX = Math.round(vf.origin.x + 6);
    var maxX = Math.round(vf.origin.x + vf.size.width - w - 6);
    var x = Math.round(anchorCenterX - w / 2);
    if (x < minX) x = minX;
    if (x > maxX) x = Math.max(minX, maxX);

    var minY = Math.round(vf.origin.y + 6);
    var maxY = Math.round(vf.origin.y + vf.size.height - h - 4);
    var y = Math.round(anchorTopY - h);
    if (y < minY) y = minY;
    if (y > maxY) y = Math.max(minY, maxY);

    var nextFrame = $.NSMakeRect(x, y, w, h);
    contentView.layer.setCornerRadius(r);
    panel.setFrameDisplayAnimate(nextFrame, true, Boolean(animate));
    panel.invalidateShadow;
  }

  function applyPinLevel(enabled) {
    wantPin = Boolean(enabled);
    panel.setLevel(wantPin ? $.NSFloatingWindowLevel : $.NSNormalWindowLevel);
    if (wantPin && isOverlayVisible) {
      panel.orderFrontRegardless;
    }
  }

  function evalWebViewJs(jsCode, allowInDemo) {
    try {
      if ((!allowInDemo && isDemoMode) || isObjCNil(webView) || !jsCode) return;
      if (!_evalJsBound || !_evalJsSel) {
        if (allowInDemo) {
          logCrash("evalJsBind", _evalJsBindErr || "objc_msgSend_unbound");
        }
        return;
      }
      $.objc_msgSend(webView, _evalJsSel, $(jsCode), $());
    } catch (e) {
      logCrash("evalJs", String(e));
    }
  }

  function isPointerInsidePanel(marginPx) {
    try {
      if (!isOverlayVisible || isObjCNil(panel)) return false;
      var pt = $.NSEvent.mouseLocation;
      var f = panel.frame;
      if (!pt || !f || !f.origin || !f.size) return true;
      var pad = typeof marginPx === "number" ? marginPx : 10;
      return (
        pt.x >= f.origin.x - pad &&
        pt.x <= f.origin.x + f.size.width + pad &&
        pt.y >= f.origin.y - pad &&
        pt.y <= f.origin.y + f.size.height + pad
      );
    } catch (e) {
      return true;
    }
  }

  function stopPointerGuardTimer() {
    try {
      if (pointerGuardTimer && !isObjCNil(pointerGuardTimer)) {
        pointerGuardTimer.invalidate;
      }
    } catch (e) {}
    pointerGuardTimer = null;
    outsideSinceMs = 0;
  }

  function syncPointerGuardTimer() {
    if (isDemoMode || !bridgeDelegate || !isOverlayVisible || !isExpanded || isExpandedLocked || isDragging) {
      stopPointerGuardTimer();
      return;
    }
    if (!pointerGuardTimer) {
      try {
        pointerGuardTimer = $.NSTimer.scheduledTimerWithTimeIntervalTargetSelectorUserInfoRepeats(
          0.12,
          bridgeDelegate,
          "onPointerGuardTick:",
          $(),
          true
        );
      } catch (e) {
        logCrash("pointerGuard", String(e));
      }
    }
  }

  function syncHostOnlyVisibility() {
    if (isDemoMode) return;
    if (!wantHostOnly || isDragging) {
      if (!isOverlayVisible) {
        isOverlayVisible = true;
        panel.orderFrontRegardless;
        syncPointerGuardTimer();
      }
      return;
    }
    var front = $.NSWorkspace.sharedWorkspace.frontmostApplication;
    var hostActive = isAntigravityHostApp(front, ownPid);
    if (hostActive && !isOverlayVisible) {
      isOverlayVisible = true;
      panel.orderFrontRegardless;
      syncPointerGuardTimer();
    } else if (!hostActive && isOverlayVisible) {
      if (isExpanded && !isExpandedLocked) {
        evalWebViewJs("window.__agyIslandNativeHostHide && window.__agyIslandNativeHostHide()");
      }
      isOverlayVisible = false;
      stopPointerGuardTimer();
      panel.orderOut($());
    }
  }

  function terminateClean(code) {
    stopPointerGuardTimer();
    releaseSingleInstanceLock();
    try {
      panel.orderOut($());
    } catch (e) {}
    $.exit(typeof code === "number" ? code : 0);
  }

  function handleBridgePayload(body) {
    if (!body || typeof body !== "object") return;
    var type = typeof body.type === "string" ? body.type.trim() : "";
    if (!type) return;

    if (type === "resize") {
      if (typeof body.expanded === "boolean") {
        isExpanded = body.expanded;
        if (!isExpanded) {
          focusHoldUntilMs = 0;
          outsideSinceMs = 0;
        }
      }
      if (typeof body.locked === "boolean") {
        isExpandedLocked = body.locked;
      }
      applyPanelBounds(body.width, body.height, body.radius, body.animate !== false);
      syncPointerGuardTimer();
      return;
    }
    if (type === "setPin") {
      applyPinLevel(body.enabled !== false);
      return;
    }
    if (type === "setHostOnly") {
      wantHostOnly = body.enabled !== false;
      syncHostOnlyVisibility();
      return;
    }
    if (type === "setLocked") {
      isExpandedLocked = Boolean(body.locked);
      if (isExpandedLocked) {
        outsideSinceMs = 0;
      }
      syncPointerGuardTimer();
      return;
    }
    if (type === "focus") {
      isOverlayVisible = true;
      focusHoldUntilMs = Date.now() + 2500;
      outsideSinceMs = 0;
      panel.orderFrontRegardless;
      syncPointerGuardTimer();
      return;
    }
    if (type === "startDrag") {
      try {
        var ev = app.currentEvent;
        if (!isObjCNil(ev)) {
          var beforeFrame = panel.frame;
          isDragging = true;
          stopPointerGuardTimer();
          panel.performWindowDragWithEvent(ev);
          isDragging = false;
          var afterFrame = panel.frame;
          var movedX = beforeFrame && afterFrame ? Math.abs(afterFrame.origin.x - beforeFrame.origin.x) : 0;
          var movedY = beforeFrame && afterFrame ? Math.abs(afterFrame.origin.y - beforeFrame.origin.y) : 0;
          if (movedX > 2 || movedY > 2) {
            userMoved = true;
            captureAnchorFromPanel();
          }
          syncPointerGuardTimer();
        }
      } catch (e) {
        isDragging = false;
        syncPointerGuardTimer();
      }
      return;
    }
    if (type === "copyText") {
      copyTextToPasteboard(typeof body.text === "string" ? body.text : "");
      return;
    }
    if (type === "openExternal") {
      openExternalUrl(typeof body.url === "string" ? body.url : "");
      return;
    }
    if (type === "close") {
      terminateClean(0);
    }
  }

  function enforceLoopbackOrigin(wv) {
    try {
      if (isDemoMode || isObjCNil(wv)) return;
      var curUrl = !isObjCNil(wv.URL) ? unwrapStr(wv.URL.absoluteString) : "";
      if (!curUrl || curUrl === "about:blank") return;
      if (parseLoopbackOrigin(curUrl) !== allowedOrigin) {
        wv.stopLoading;
        if (/^https?:\/\//i.test(curUrl)) {
          openExternalUrl(curUrl);
        }
        var backUrl = $.NSURL.URLWithString($(targetUrl));
        if (!isObjCNil(backUrl)) {
          wv.loadRequest($.NSURLRequest.requestWithURL(backUrl));
        }
      }
    } catch (e) {
      logCrash("navGuard", String(e));
    }
  }

  ObjC.registerSubclass({
    name: "AgyDartIslandBridgeDelegate",
    superclass: "NSObject",
    methods: {
      "userContentController:didReceiveScriptMessage:": {
        types: ["void", ["id", "id"]],
        implementation: function (_controller, message) {
          try {
            if (isObjCNil(message)) return;
            if (!isDemoMode) {
              var frameInfo = message.frameInfo;
              if (isObjCNil(frameInfo) || !Boolean(frameInfo.isMainFrame)) return;
              var req = frameInfo.request;
              var reqUrl = !isObjCNil(req) && !isObjCNil(req.URL) ? unwrapStr(req.URL.absoluteString) : "";
              if (!reqUrl || parseLoopbackOrigin(reqUrl) !== allowedOrigin) {
                return;
              }
            }
            var body = ObjC.deepUnwrap(message.body);
            handleBridgePayload(body);
          } catch (e) {
            logCrash("bridge", String(e));
          }
        }
      },
      // JXA bridges Objective-C NSBlock params as opaque objects rather than callable JS functions,
      // so decidePolicyForNavigationAction:decisionHandler: cannot safely invoke its handler without
      // risking NSInternalInconsistencyException; enforce origin across all three navigation callbacks.
      "webView:didStartProvisionalNavigation:": {
        types: ["void", ["id", "id"]],
        implementation: function (wv, _nav) {
          enforceLoopbackOrigin(wv);
        }
      },
      "webView:didReceiveServerRedirectForProvisionalNavigation:": {
        types: ["void", ["id", "id"]],
        implementation: function (wv, _nav) {
          enforceLoopbackOrigin(wv);
        }
      },
      "webView:didCommitNavigation:": {
        types: ["void", ["id", "id"]],
        implementation: function (wv, _nav) {
          enforceLoopbackOrigin(wv);
        }
      },
      "webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:": {
        types: ["id", ["id", "id", "id", "id"]],
        implementation: function (_wv, _cfg, navAction, _features) {
          try {
            var req = !isObjCNil(navAction) ? navAction.request : null;
            var dest = !isObjCNil(req) && !isObjCNil(req.URL) ? unwrapStr(req.URL.absoluteString) : "";
            if (dest && /^https?:\/\//i.test(dest)) {
              openExternalUrl(dest);
            }
          } catch (e) {}
          return $();
        }
      },
      "onWorkspaceAppActivated:": {
        types: ["void", ["id"]],
        implementation: function (_notif) {
          syncHostOnlyVisibility();
        }
      },
      "mouseEntered:": {
        types: ["void", ["id"]],
        implementation: function (_ev) {
          if (!isOverlayVisible || isDragging) return;
          focusHoldUntilMs = 0;
          outsideSinceMs = 0;
          evalWebViewJs("window.__agyIslandNativePointerEnter && window.__agyIslandNativePointerEnter()");
        }
      },
      "mouseExited:": {
        types: ["void", ["id"]],
        implementation: function (_ev) {
          if (!isOverlayVisible || isDragging) return;
          evalWebViewJs("window.__agyIslandNativePointerLeave && window.__agyIslandNativePointerLeave(false)");
        }
      },
      "onPointerGuardTick:": {
        types: ["void", ["id"]],
        implementation: function (_timer) {
          if (!isOverlayVisible || !isExpanded || isExpandedLocked || isDragging) {
            stopPointerGuardTimer();
            return;
          }
          if (isPointerInsidePanel(10)) {
            outsideSinceMs = 0;
            focusHoldUntilMs = 0;
            return;
          }
          var now = Date.now();
          if (now < focusHoldUntilMs) return;
          if (!outsideSinceMs) {
            outsideSinceMs = now;
            return;
          }
          if (now - outsideSinceMs >= 260) {
            outsideSinceMs = now;
            evalWebViewJs("window.__agyIslandNativePointerLeave && window.__agyIslandNativePointerLeave(true)");
          }
        }
      },
      "onHealthTick:": {
        types: ["void", ["id"]],
        implementation: function (_timer) {
          if (parentPid > 1) {
            if (isParentAlive(parentPid)) {
              parentMissCount = 0;
            } else {
              parentMissCount += 1;
              if (parentMissCount >= 2) {
                terminateClean(0);
                return;
              }
            }
          }
          syncHostOnlyVisibility();
        }
      },
      "onSmokeExit:": {
        types: ["void", ["id"]],
        implementation: function (_timer) {
          terminateClean(0);
        }
      }
    }
  });

  bridgeDelegate = $.AgyDartIslandBridgeDelegate.alloc.init;

  var userContentController = $.WKUserContentController.alloc.init;
  userContentController.addScriptMessageHandlerName(bridgeDelegate, $("agyIsland"));

  var webConfig = $.WKWebViewConfiguration.alloc.init;
  webConfig.setUserContentController(userContentController);

  webView = $.WKWebView.alloc.initWithFrameConfiguration(
    $.NSMakeRect(0, 0, startW, startH),
    webConfig
  );
  webView.setAutoresizingMask($.NSViewWidthSizable | $.NSViewHeightSizable);
  webView.setValueForKey($.NSNumber.numberWithBool(false), $("drawsBackground"));
  webView.setNavigationDelegate(bridgeDelegate);
  webView.setUIDelegate(bridgeDelegate);
  contentView.addSubview(webView);

  try {
    var trackingOpts =
      ($.NSTrackingMouseEnteredAndExited || 0x01) |
      ($.NSTrackingActiveAlways || 0x80) |
      ($.NSTrackingInVisibleRect || 0x200);
    var trackingArea = $.NSTrackingArea.alloc.initWithRectOptionsOwnerUserInfo(
      $.NSMakeRect(0, 0, 0, 0),
      trackingOpts,
      bridgeDelegate,
      $()
    );
    if (!isObjCNil(trackingArea)) {
      contentView.addTrackingArea(trackingArea);
    }
  } catch (e) {
    logCrash("trackingArea", String(e));
  }

  if (isDemoMode && !allowedOrigin) {
    var demoHtml =
      "<!doctype html><html><head><meta charset='utf-8'><style>" +
      "html,body{margin:0;padding:0;width:100%;height:100%;overflow:hidden;background:transparent;" +
      "font-family:'Source Han Sans CN',sans-serif;}" +
      ".pill{box-sizing:border-box;width:100%;height:36px;border-radius:18px;background:#161822;" +
      "color:#f4f4f0;border:1px solid rgba(255,255,255,.14);display:flex;align-items:center;" +
      "justify-content:center;gap:8px;font-size:12px;font-weight:600;}" +
      "</style></head><body><div class='pill'>agy-dart Island Demo</div></body></html>";
    webView.loadHTMLStringBaseURL($(demoHtml), $());
    if (smokeExitMs > 0) {
      try {
        isPointerInsidePanel(10);
        evalWebViewJs("document.title='ok'", true);
      } catch (e) {
        logCrash("demoSmokeProbe", String(e));
      }
    }
  } else {
    var nsUrl = $.NSURL.URLWithString($(targetUrl));
    var req = $.NSURLRequest.requestWithURL(nsUrl);
    webView.loadRequest(req);
  }

  $.NSWorkspace.sharedWorkspace.notificationCenter.addObserverSelectorNameObject(
    bridgeDelegate,
    "onWorkspaceAppActivated:",
    $.NSWorkspaceDidActivateApplicationNotification,
    $()
  );

  $.NSTimer.scheduledTimerWithTimeIntervalTargetSelectorUserInfoRepeats(
    2.0,
    bridgeDelegate,
    "onHealthTick:",
    $(),
    true
  );

  if (isDemoMode && smokeExitMs > 0) {
    $.NSTimer.scheduledTimerWithTimeIntervalTargetSelectorUserInfoRepeats(
      smokeExitMs / 1000.0,
      bridgeDelegate,
      "onSmokeExit:",
      $(),
      false
    );
  }

  panel.orderFrontRegardless;
  if (!isDemoMode) {
    syncHostOnlyVisibility();
  }
  app.run;
}
