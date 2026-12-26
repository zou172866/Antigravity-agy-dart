package hooks

import (
	"agy-dart/internal/lazyre"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

var (
	terminalCustomHookRE = lazyre.New(`(?i)^(?:EXECUTOR_TERMINATION_REASON_)?TERMINAL_CUSTOM_HOOK$`)
	headlessPromptRE     = lazyre.New(`(?i)\b(?:invoke_subagent|send_message|subagent\b|headless\s+worker|you\s+are\s+a\s+(?:subagent|worker))\b`)
)

type stopHandler struct {
	desktop notify.Desktop
	remote  notify.Remote
}

func (stopHandler) Gate(rt *Runtime) Step[StopVerdict] {
	if !rt.DBExists() {
		return Done(StopAllow)
	}
	return Continue[StopVerdict]()
}

func (stopHandler) Fast(_ *Runtime, c Call) Step[StopVerdict] {
	if c.ID.Direct == "" || c.ID.Direct == "default" {
		return Done(StopAllow)
	}
	return NeedStore[StopVerdict](store.MustExist)
}

func (h stopHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[StopVerdict] {
	nowMs := rt.Now()

	existing, hasExisting, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(c.ID.Direct))
	detectedSubagent := c.ID.Role != identity.Primary ||
		(hasExisting && existing.IsSubagent) ||
		headlessPromptRE.MatchString(c.Turn.LastUserInput)

	resolvedParentConvID := identity.ConvID("")
	if hasExisting {
		resolvedParentConvID = existing.ParentConversationID
	}
	resolvedSummaryTitle := ""

	txPath := c.Transcript
	if txPath == "" && hasExisting && existing.TranscriptPath != "" {
		if abs, err := pathutil.Resolve(c.CwdRaw, existing.TranscriptPath); err == nil {
			txPath = abs
		}
	}

	var sumDBEnv string
	if rt != nil && rt.Env != nil {
		sumDBEnv, _ = rt.Env.Lookup("AGY_DART_SUMMARY_DB_PATH")
	} else {
		sumDBEnv = os.Getenv("AGY_DART_SUMMARY_DB_PATH")
	}
	allowDefaultSummaryDB := strings.TrimSpace(sumDBEnv) != "" || rt.Config.SourceOf("dbPath") == config.SourceDefault

	if txPath == "" && !detectedSubagent && (!hasExisting || existing.ConvTitle == "") && allowDefaultSummaryDB {
		if loc, err := transcript.LocateTranscript(c.ID.Direct); err == nil {
			txPath = loc
		}
	}

	if !detectedSubagent && (!hasExisting || existing.ConvTitle == "") && (allowDefaultSummaryDB || txPath != "") {
		var hostOpts hostapi.Options
		if strings.TrimSpace(sumDBEnv) != "" {
			if abs, err := pathutil.Resolve("", strings.TrimSpace(sumDBEnv)); err == nil {
				hostOpts.SummaryDBPath = abs
			}
		}
		if sum, ok := hostapi.New(hostOpts).Summary(c.ID.Direct); ok {
			if sum.IsSubagent {
				detectedSubagent = true
			}
			if sum.ParentConversationID != "" && sum.ParentConversationID != c.ID.Direct {
				resolvedParentConvID = sum.ParentConversationID
				detectedSubagent = true
			}
			if sum.Title != "" {
				resolvedSummaryTitle = sum.Title
			}
		}
		if !detectedSubagent && resolvedSummaryTitle == "" && txPath != "" {
			if detectSubagentFromTranscriptFile(txPath) {
				detectedSubagent = true
			}
		}
	}

	watermarkNotifyActive := (rt.Config.WatermarkDesktopNotify != nil && *rt.Config.WatermarkDesktopNotify) ||
		(rt.Config.WatermarkDesktopNotify == nil && rt.Config.TTLDesktopNotify)

	var ctxTokens int
	var modelName string
	if !detectedSubagent && txPath != "" {
		if tail, err := transcript.ReadTail(txPath, 256<<10); err == nil {
			if tail.Usage.ContextTokens > 0 {
				ctxTokens = tail.Usage.ContextTokens
			}
			if tail.Model != "" {
				modelName = tail.Model
			}
		}
	}
	if ctxTokens <= 0 && hasExisting && existing.ContextTokens > 0 {
		ctxTokens = existing.ContextTokens
	}
	if ctxTokens <= 0 {
		if timedTok, ok, _ := store.GetMeta(db.Q, store.KeyCtxTokens(c.ID.Direct)); ok && timedTok.V > 0 {
			ctxTokens = int(timedTok.V)
		}
	}

	wm := ""
	if !detectedSubagent && ctxTokens > 0 {
		warnTok := defaultContextWarnTokens
		if rt.Config.WarnTokens != nil && *rt.Config.WarnTokens > 0 {
			warnTok = int(*rt.Config.WarnTokens)
		}
		critTok := defaultContextCriticalTokens
		if rt.Config.CriticalTokens != nil && *rt.Config.CriticalTokens > 0 {
			critTok = int(*rt.Config.CriticalTokens)
		}
		switch {
		case ctxTokens >= critTok:
			wm = "critical"
		case ctxTokens >= warnTok:
			wm = "warn"
		default:
			wm = "ok"
		}
	}

	var notifyWatermark string
	err := db.Update(rt.Ctx, func(tx *store.Tx) error {
		blockedKey := store.KeyIdleBlockedTurn(c.ID.Direct)
		if blocked, ok, _ := store.GetMeta(tx.Q, blockedKey); ok && blocked == "1" {
			if terminalCustomHookRE.MatchString(strings.TrimSpace(c.StopReason)) {
				return nil
			}
			_ = store.DelMeta(tx.Q, blockedKey)
		}

		var convEnabled *bool
		var convMax *int
		if kaState, ok, _ := store.GetMeta(tx.Q, store.KeyKeepaliveConv(c.ID.Direct)); ok {
			convEnabled = kaState.Enabled
			convMax = kaState.MaxCount
		}

		policy := keepalive.Resolve(keepaliveSources(rt.Config, detectedSubagent, convEnabled, convMax))
		_ = policy

		if sw, ok, _ := store.GetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct)); ok {
			inactive := false
			sw.Active = &inactive
			sw.UpdatedTs = nowMs
			if sw.Cwd == "" && sw.Workspace != "" {
				sw.Cwd = sw.Workspace
			}
			if sw.Workspace == "" && sw.Cwd != "" {
				sw.Workspace = sw.Cwd
			}
			if detectedSubagent && !sw.IsSubagent {
				sw.IsSubagent = true
			}
			if sw.RootSessionID == "" && c.ID.Root != "" {
				sw.RootSessionID = c.ID.Root
			}
			_ = store.SetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct), sw)
		} else if c.Cwd != "" && !pathutil.InsideInstalledPlugin(c.Cwd) {
			inactive := false
			_ = store.SetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct), store.SessionWorkspace{
				Workspace:     string(c.Cwd),
				Cwd:           string(c.Cwd),
				Active:        &inactive,
				UpdatedTs:     nowMs,
				IsSubagent:    detectedSubagent,
				RootSessionID: c.ID.Root,
			})
		}

		return store.UpdateLease(tx, c.ID.Direct, func(old lease.Lease) (lease.Lease, bool) {
			if old.UpdatedTs == 0 && !rt.Config.StallWatchdog && !rt.Config.TTLDesktopNotify && !watermarkNotifyActive && !policy.Enabled && !detectedSubagent {
				return old, false
			}
			next, changed := lease.Transition(old, lease.Stop{
				Reason: c.StopReason,
			}, nowMs)
			if detectedSubagent && !next.IsSubagent {
				next.IsSubagent = true
				changed = true
			}
			if resolvedParentConvID != "" && next.ParentConversationID == "" {
				next.ParentConversationID = resolvedParentConvID
				changed = true
			}
			if resolvedSummaryTitle != "" && next.ConvTitle == "" {
				next.ConvTitle = resolvedSummaryTitle
				changed = true
			}
			if !detectedSubagent && wm != "" {
				if ctxTokens > 0 && next.ContextTokens != ctxTokens {
					next.ContextTokens = ctxTokens
					changed = true
				}
				if modelName != "" && next.Model == "" {
					next.Model = modelName
					changed = true
				}
				if (wm == "critical" && old.Watermark != "critical") || (wm == "warn" && old.Watermark != "warn" && old.Watermark != "critical") {
					notifyWatermark = wm
					next.Watermark = wm
					changed = true
				} else if wm == "ok" && old.Watermark != "" && old.Watermark != "ok" {
					next.Watermark = "ok"
					changed = true
				}
			}
			return next, changed
		})
	})
	rt.Diag.Err("stop", err)

	if !detectedSubagent && notifyWatermark != "" && (watermarkNotifyActive || rt.Config.RemoteNotifyEnabled) {
		h.sendWatermarkNotification(rt, c, existing, resolvedSummaryTitle, notifyWatermark, ctxTokens)
	}

	if rt.Config.MemoryBank && rt.Config.MemoryAutoDistill && !detectedSubagent {
		h.runMemoryAutoDistill(rt, c, db, existing)
	}

	return Emit(StopAllow)
}

func (h stopHandler) sendWatermarkNotification(rt *Runtime, c Call, existing lease.Lease, summaryTitle, wm string, ctxTokens int) {
	title := summaryTitle
	if title == "" {
		title = existing.ConvTitle
	}
	cwd := string(c.Cwd)
	if cwd == "" {
		cwd = existing.Cwd
	}
	sev := "warn"
	if wm == "critical" {
		sev = "critical"
	}
	msg := notify.Message{
		Event:     notify.EventWatermarkCritical,
		Severity:  sev,
		Conv:      c.ID.Direct,
		ConvTitle: title,
		Cwd:       cwd,
		Title:     fmt.Sprintf("agy-dart Context Watermark (%s)", strings.ToUpper(wm)),
		Body:      fmt.Sprintf("Context reached %dk tokens (%s watermark).", ctxTokens/1000, wm),
	}

	nCtx, cancel := context.WithTimeout(rt.Ctx, 2*time.Second)
	defer cancel()

	watermarkNotifyActive := (rt.Config.WatermarkDesktopNotify != nil && *rt.Config.WatermarkDesktopNotify) ||
		(rt.Config.WatermarkDesktopNotify == nil && rt.Config.TTLDesktopNotify)
	if watermarkNotifyActive {
		d := h.desktop
		if d == nil {
			d = notify.NewDesktop()
		}
		if _, dErr := d.Show(nCtx, msg); dErr != nil {
			rt.Diag.Err("stop_watermark_desktop", dErr)
		}
	}

	if rt.Config.RemoteNotifyEnabled && (h.remote != nil || strings.TrimSpace(rt.Config.RemoteNotifyURL) != "") && wm == "critical" {
		r := h.remote
		if r == nil {
			events := make([]notify.EventKind, 0, len(rt.Config.RemoteNotifyEvents))
			for _, ev := range rt.Config.RemoteNotifyEvents {
				events = append(events, notify.EventKind(ev))
			}
			r = notify.NewRemoteWithOptions(notify.RemoteConfig{
				Enabled:     true,
				Channel:     notify.Channel(rt.Config.RemoteNotifyChannel),
				URL:         rt.Config.RemoteNotifyURL,
				Token:       rt.Config.RemoteNotifyToken,
				Target:      rt.Config.RemoteNotifyTarget,
				Events:      events,
				CooldownSec: rt.Config.RemoteNotifyCooldownSec,
				TimeoutMs:   rt.Config.RemoteNotifyTimeoutMs,
			}, rt.Config.AllowPrivateURLs, nil, nil)
		}
		rCtx, rCancel := context.WithTimeout(nCtx, 1200*time.Millisecond)
		if rErr := r.Send(rCtx, msg); rErr != nil {
			rt.Diag.Err("stop_watermark_remote", rErr)
		}
		rCancel()
	}
}

func (h stopHandler) runMemoryAutoDistill(rt *Runtime, c Call, db *store.DB, existing lease.Lease) {
	workDir := string(c.Cwd)
	if workDir == "" {
		workDir = existing.Cwd
	}
	if workDir == "" {
		if sw, ok, _ := store.GetMeta(db.Q, store.KeySessionWorkspace(c.ID.Direct)); ok {
			workDir = sw.Dir()
		}
	}
	if workDir == "" {
		return
	}

	memDir := strings.TrimSpace(rt.Config.MemoryDir)
	if memDir == "" {
		memDir = filepath.Join(workDir, ".agy-dart", "memory")
	}
	bank, err := memorybank.New(memDir)
	if err != nil {
		rt.Diag.Err("stop_memory_bank", err)
		return
	}

	cpSessionID := c.ID.Session
	cp, cpErr := db.CheckpointRaw(c.ID.Session)
	if (cpErr != nil || (cp.ModifiedFileCount == 0 && cp.LastTest == nil && cp.LastBuild == nil)) && c.ID.Direct != "" {
		if convCP, cErr := db.CheckpointRaw(identity.SessionID(c.ID.Direct)); cErr == nil {
			cp = convCP
			cpSessionID = identity.SessionID(c.ID.Direct)
		}
	}

	if cp.ModifiedFileCount > 0 || cp.LastTest != nil || cp.LastBuild != nil {
		roots, includeDefault, lookupEnv := envBrainRootsAndDefault(rt.Env, inferBrainRootsFromTranscriptPath(c.Transcript, c.ID.Direct))
		restoredCP := handoff.RestoreLegacyCheckpoint(c.ID.Direct, cp, handoff.LegacyCheckEvidenceOptions{
			CheckpointSessionID: string(cpSessionID),
			TranscriptPath:      c.Transcript,
			BrainRoots:          roots,
			IncludeDefaultRoots: includeDefault,
			LookupEnv:           lookupEnv,
		})

		_, dErr := bank.DistillSession(rt.Ctx, db, memorybank.DistillInput{
			Trigger:        "stop",
			ConversationID: string(c.ID.Direct),
			Checkpoint:     &restoredCP,
			Now:            time.UnixMilli(rt.Now()).UTC(),
		})
		rt.Diag.Err("stop_memory_pitfalls", dErr)

		fpRaw, _ := json.Marshal(struct {
			UpdatedAt string `json:"u"`
			ModCount  int    `json:"m"`
			LastTest  any    `json:"t"`
			LastBuild any    `json:"b"`
		}{
			UpdatedAt: restoredCP.UpdatedAt,
			ModCount:  restoredCP.ModifiedFileCount,
			LastTest:  restoredCP.LastTest,
			LastBuild: restoredCP.LastBuild,
		})
		sum := sha256.Sum256(fpRaw)
		fp := hex.EncodeToString(sum[:6])

		var parts []string
		if len(restoredCP.ModifiedFiles) > 0 {
			limit := min(6, len(restoredCP.ModifiedFiles))
			parts = append(parts, "modified: "+strings.Join(restoredCP.ModifiedFiles[:limit], ", "))
		}
		if restoredCP.LastTest != nil {
			parts = append(parts, fmt.Sprintf("test: %s (%s)", restoredCP.LastTest.Command, restoredCP.LastTest.Outcome))
		}
		if restoredCP.LastBuild != nil {
			parts = append(parts, fmt.Sprintf("build: %s (%s)", restoredCP.LastBuild.Command, restoredCP.LastBuild.Outcome))
		}
		if len(parts) > 0 {
			entry := fmt.Sprintf("<!-- fp:%s -->\n- [%s] %s", fp, time.UnixMilli(rt.Now()).UTC().Format(time.RFC3339), strings.Join(parts, "; "))
			_, wErr := bank.WriteTopic("session-log", nil, func(st memorybank.FileState) (string, bool, error) {
				if strings.Contains(st.Body, "fp:"+fp) {
					return "", false, nil
				}
				body := strings.TrimRight(st.Body, "\r\n")
				if body == "" {
					return "# Session Log\n\n" + entry + "\n", true, nil
				}
				return body + "\n" + entry + "\n", true, nil
			})
			rt.Diag.Err("stop_memory_distill", wErr)
		}
	}

	_, syncErr := bank.SyncToFTS(rt.Ctx, db, c.ID.Session)
	rt.Diag.Err("stop_memory_sync", syncErr)
}

func detectSubagentFromTranscriptFile(txPath pathutil.Abs) bool {
	f, err := os.Open(string(txPath))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(io.LimitReader(f, 256*1024))
	parsed := 0
	for parsed < 10 {
		line, err := r.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			var step map[string]any
			if json.Unmarshal([]byte(trimmed), &step) == nil && step != nil {
				parsed++
				typ := strings.ToUpper(fmt.Sprint(step["type"]))
				src := strings.ToUpper(fmt.Sprint(step["source"]))
				if b, _ := step["isSubagent"].(bool); b {
					return true
				}
				if b, _ := step["is_subagent"].(bool); b {
					return true
				}
				if typ == "USER_INPUT" {
					content := fmt.Sprint(step["content"])
					return headlessPromptRE.MatchString(content)
				}
				if typ == "SYSTEM_MESSAGE" && src == "SYSTEM" {
					content := fmt.Sprint(step["content"])
					if headlessPromptRE.MatchString(content) {
						return true
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	return false
}

func keepaliveSources(cfg config.Snapshot, isSubagent bool, convEnabled *bool, convMax *int) keepalive.Sources {
	src := keepalive.Sources{
		IsSubagent:     isSubagent,
		ConvEnabled:    convEnabled,
		ConvMax:        convMax,
		ConfigEnabled:  cfg.TTLKeepalive,
		ConfigMaxCount: cfg.TTLKeepaliveMaxCount,
		ConfigExplicit: cfg.SourceOf("ttlKeepalive") != config.SourceDefault || cfg.SourceOf("ttlKeepaliveMaxCount") != config.SourceDefault,
	}
	if srcKA := cfg.SourceOf("ttlKeepalive"); srcKA == config.SourceEnv || srcKA == config.SourceEnvLegacy || srcKA == config.SourceEnvDisable {
		v := cfg.TTLKeepalive
		src.EnvEnabled = &v
	}
	if srcMax := cfg.SourceOf("ttlKeepaliveMaxCount"); srcMax == config.SourceEnv || srcMax == config.SourceEnvLegacy || srcMax == config.SourceEnvDisable {
		v := cfg.TTLKeepaliveMaxCount
		src.EnvMaxCount = &v
	}
	return src
}
