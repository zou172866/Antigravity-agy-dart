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
	"strings"
	"time"

	"agy-dart/internal/config"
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
	terminalCustomHookRE    = lazyre.New(`(?i)^(?:EXECUTOR_TERMINATION_REASON_)?TERMINAL_CUSTOM_HOOK$`)
	headlessFinishPromptRE  = lazyre.New(`(?i)\bWhen you are done,\s*call the finish tool with your result\.`)
	subagentGenesisSysMsgRE = lazyre.New(`(?i)\[Message\]\s+timestamp=\S+\s+sender=[0-9a-f-]{8,}|<original_task>|<subagent_reminder>|\brunning as a subagent,\s*invoked by a caller agent\b|<swarm_(?:brief|board|assignment)>|\[Swarm\s+(?:Brief|Assignment|Worker)\b|\bYou are a swarm worker\b|\bswarm_monitor\s+SKILL\.md\b`)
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
	explicitSubagent := c.ID.Role != identity.Primary ||
		headlessFinishPromptRE.MatchString(c.Turn.LastUserInput)
	detectedSubagent := explicitSubagent || (hasExisting && existing.IsSubagent)
	healSubagent := false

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
	canHealExisting := hasExisting && existing.IsSubagent && !explicitSubagent && existing.ParentConversationID == ""

	if txPath == "" && (!detectedSubagent || canHealExisting) && allowDefaultSummaryDB {
		if loc, err := transcript.LocateTranscript(c.ID.Direct); err == nil {
			txPath = loc
		}
	}

	if ((!detectedSubagent && (!hasExisting || existing.ConvTitle == "")) || canHealExisting) && (allowDefaultSummaryDB || txPath != "") {
		var hostOpts hostapi.Options
		if strings.TrimSpace(sumDBEnv) != "" {
			if abs, err := pathutil.Resolve("", strings.TrimSpace(sumDBEnv)); err == nil {
				hostOpts.SummaryDBPath = abs
			}
		}
		sum, hasSum := hostapi.New(hostOpts).Summary(c.ID.Direct)
		if hasSum {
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
			if canHealExisting && sum.Found && sum.IdentityKnown && !sum.IsSubagent && resolvedParentConvID == "" {
				if txPath == "" || !detectSubagentFromTranscriptFile(txPath) {
					detectedSubagent = false
					healSubagent = true
				}
			}
		}
		if !detectedSubagent && resolvedSummaryTitle == "" && txPath != "" {
			if detectSubagentFromTranscriptFile(txPath) {
				detectedSubagent = true
			}
		}
	}

	ttlNotifyEnabled := rt.Config.TTLDesktopNotify
	if rt.Config.SourceOf("ttlDesktopNotify") < config.SourceEnvLegacy {
		if rawVal, ok, err := store.GetMeta(db.Q, store.KeyTTLDesktopNotify()); err == nil && ok {
			if parsed, valid := store.ParseMetaBool(rawVal); valid {
				ttlNotifyEnabled = parsed
			}
		}
	}
	watermarkNotifyActive := (rt.Config.WatermarkDesktopNotify != nil && *rt.Config.WatermarkDesktopNotify) ||
		(rt.Config.WatermarkDesktopNotify == nil && ttlNotifyEnabled)

	var tail transcript.Tail
	var hasTail bool
	if !detectedSubagent && txPath != "" {
		if t, err := transcript.ReadTail(txPath, 256<<10); err == nil {
			tail = t
			hasTail = true
		}
	}
	compactedAfterLastPlanner := hasTail && transcript.InspectLatestTurn(tail.Steps).HasCompactionAfterLastPlanner
	var ttlObs transcript.TTLObservation
	var hasTTLObs bool
	if hasTail && !detectedSubagent {
		ttlObs, hasTTLObs = transcript.ExtractLatestTTLObservation(tail.Steps, string(c.ID.Direct))
	}

	var notifyWatermark string
	var notifyCtxTokens int
	var notifyWindowTokens int
	watchdogPath := watchdogTranscriptPath(rt.Env, c.ID.Direct, txPath)
	err := db.Update(rt.Ctx, func(tx *store.Tx) error {
		blockedKey := store.KeyIdleBlockedTurn(c.ID.Direct)
		if blocked, ok, _ := store.GetMeta(tx.Q, blockedKey); ok && blocked == "1" {
			if terminalCustomHookRE.MatchString(strings.TrimSpace(c.StopReason)) {
				return nil
			}
			_ = store.DelMeta(tx.Q, blockedKey)
		}

		if hasTTLObs {
			calKey := store.KeyTTLCalibration(ttlObs.ProfileID)
			curCal, _, _ := store.GetMeta(tx.Q, calKey)
			var wIn, cIn *store.TTLSample
			if ttlObs.Warm != nil {
				wIn = &store.TTLSample{GapSec: ttlObs.Warm.GapSec, AtMs: ttlObs.Warm.AtMs, Conv: ttlObs.Warm.Conv}
			}
			if ttlObs.Cold != nil {
				cIn = &store.TTLSample{GapSec: ttlObs.Cold.GapSec, AtMs: ttlObs.Cold.AtMs, Conv: ttlObs.Cold.Conv}
			}
			if merged, changed := store.MergeTTLCalibration(curCal, ttlObs.ProfileID, wIn, cIn, ttlObs.Seen1hWrite, ttlObs.ColdFloorSec, nowMs); changed {
				_ = store.SetMeta(tx.Q, calKey, merged)
			}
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
			} else if healSubagent && sw.IsSubagent {
				sw.IsSubagent = false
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
				Reason:    c.StopReason,
				FullyIdle: c.FullyIdle,
			}, nowMs)
			if watchdogPath != "" && next.TranscriptPath != watchdogPath {
				next.TranscriptPath = watchdogPath
				changed = true
			}
			if detectedSubagent && !next.IsSubagent {
				next.IsSubagent = true
				changed = true
			} else if healSubagent && next.IsSubagent {
				next.IsSubagent = false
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
			if !detectedSubagent {
				tailFreshForModel := hasTail && tail.PrimaryModel != "" &&
					(old.Model == "" || strings.EqualFold(tail.PrimaryModel, old.Model) ||
						(!tail.PrimaryPlannerAt.IsZero() && (old.StartedTs <= 0 || tail.PrimaryPlannerAt.UnixMilli() >= old.StartedTs-5000)))
				resolvedModel := strings.TrimSpace(c.Turn.Model)
				if resolvedModel == "" && tailFreshForModel {
					resolvedModel = tail.PrimaryModel
				}
				if resolvedModel == "" {
					resolvedModel = old.Model
				}

				resolvedCtx := 0
				if c.Turn.HasContextTokens {
					resolvedCtx = int(c.Turn.ContextTokens)
				} else if !compactedAfterLastPlanner {
					if hasTail && tail.PrimaryUsage.ContextTokens > 0 && (tailFreshForModel || old.Model == "" || strings.EqualFold(tail.PrimaryModel, resolvedModel)) {
						resolvedCtx = tail.PrimaryUsage.ContextTokens
					} else if old.ContextTokens > 0 {
						resolvedCtx = old.ContextTokens
					} else if timedTok, ok, _ := store.GetMeta(tx.Q, store.KeyCtxTokens(c.ID.Direct)); ok && timedTok.V > 0 {
						resolvedCtx = int(timedTok.V)
					}
				}

				ctxPol, ttlSec, ttlSrc := resolveHookContextPolicy(rt.Config, tx.Q, resolvedModel, resolvedCtx, nowMs)
				if resolvedModel != "" && next.Model != resolvedModel {
					next.Model = resolvedModel
					changed = true
				}
				if next.WindowTokens != ctxPol.WindowTokens {
					next.WindowTokens = ctxPol.WindowTokens
					changed = true
				}
				if next.WarnTokens != ctxPol.WarnTokens {
					next.WarnTokens = ctxPol.WarnTokens
					changed = true
				}
				if next.CriticalTokens != ctxPol.CriticalTokens {
					next.CriticalTokens = ctxPol.CriticalTokens
					changed = true
				}
				if ttlSec > 0 && next.CacheTtlSec != ttlSec {
					next.CacheTtlSec = ttlSec
					changed = true
				}
				if ttlSrc != "" && next.TtlSource != ttlSrc {
					next.TtlSource = ttlSrc
					changed = true
				}

				if compactedAfterLastPlanner && !c.Turn.HasContextTokens {
					if next.ContextTokens != 0 {
						next.ContextTokens = 0
						changed = true
					}
					if next.Watermark != "" && next.Watermark != "ok" {
						next.Watermark = "ok"
						changed = true
					}
				} else if resolvedCtx > 0 {
					if next.ContextTokens != resolvedCtx {
						next.ContextTokens = resolvedCtx
						changed = true
					}
					wm := ctxPol.Watermark
					if (wm == "critical" && old.Watermark != "critical") || (wm == "warn" && old.Watermark != "warn" && old.Watermark != "critical") {
						notifyWatermark = wm
						notifyCtxTokens = resolvedCtx
						notifyWindowTokens = ctxPol.WindowTokens
					}
					if next.Watermark != wm {
						next.Watermark = wm
						changed = true
					}
				}
			}
			return next, changed
		})
	})
	rt.Diag.Err("stop", err)

	if !detectedSubagent && notifyWatermark != "" && (watermarkNotifyActive || rt.Config.RemoteNotifyEnabled) {
		h.sendWatermarkNotification(rt, c, existing, resolvedSummaryTitle, notifyWatermark, notifyCtxTokens, notifyWindowTokens, watermarkNotifyActive)
	}

	if rt.Config.MemoryBank && rt.Config.MemoryAutoDistill && !detectedSubagent {
		h.runMemoryAutoDistill(rt, c, db, existing)
	}

	return Emit(StopAllow)
}

func (h stopHandler) sendWatermarkNotification(rt *Runtime, c Call, existing lease.Lease, summaryTitle, wm string, ctxTokens, windowTokens int, watermarkNotifyActive bool) {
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
		Metrics: map[string]any{
			"contextTokens": ctxTokens,
			"windowTokens":  windowTokens,
		},
	}

	nCtx, cancel := context.WithTimeout(rt.Ctx, 2*time.Second)
	defer cancel()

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

	bank, err := memorybank.ForWorkspace(workDir, rt.Env.Home(), rt.Config.MemoryDir)
	if err != nil {
		rt.Diag.Err("stop_memory_bank", err)
		return
	}

	cp, cpErr := db.CheckpointRaw(c.ID.Session)
	if (cpErr != nil || (cp.ModifiedFileCount == 0 && cp.LastTest == nil && cp.LastBuild == nil)) && c.ID.Direct != "" {
		if convCP, cErr := db.CheckpointRaw(identity.SessionID(c.ID.Direct)); cErr == nil {
			cp = convCP
		}
	}

	if cp.ModifiedFileCount > 0 || cp.LastTest != nil || cp.LastBuild != nil {
		_, dErr := bank.DistillSession(rt.Ctx, db, memorybank.DistillInput{
			Trigger:        "stop",
			ConversationID: string(c.ID.Direct),
			Checkpoint:     &cp,
			Now:            time.UnixMilli(rt.Now()).UTC(),
		})
		rt.Diag.Err("stop_memory_pitfalls", dErr)

		fpRaw, _ := json.Marshal(struct {
			UpdatedAt string `json:"u"`
			ModCount  int    `json:"m"`
			LastTest  any    `json:"t"`
			LastBuild any    `json:"b"`
		}{
			UpdatedAt: cp.UpdatedAt,
			ModCount:  cp.ModifiedFileCount,
			LastTest:  cp.LastTest,
			LastBuild: cp.LastBuild,
		})
		sum := sha256.Sum256(fpRaw)
		fp := hex.EncodeToString(sum[:6])

		var parts []string
		if len(cp.ModifiedFiles) > 0 {
			limit := min(6, len(cp.ModifiedFiles))
			parts = append(parts, "modified: "+strings.Join(cp.ModifiedFiles[:limit], ", "))
		}
		if cp.LastTest != nil {
			parts = append(parts, fmt.Sprintf("test: %s (%s)", cp.LastTest.Command, cp.LastTest.Outcome))
		}
		if cp.LastBuild != nil {
			parts = append(parts, fmt.Sprintf("build: %s (%s)", cp.LastBuild.Command, cp.LastBuild.Outcome))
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

func extractGenesisStepText(step map[string]any) string {
	for _, k := range []string{"content", "user_input", "userInput", "text"} {
		if s, ok := step[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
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
				typ := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(fmt.Sprint(step["type"]))), "CORTEX_STEP_TYPE_")
				role := strings.ToLower(strings.TrimSpace(fmt.Sprint(step["role"])))
				if b, _ := step["isSubagent"].(bool); b {
					return true
				}
				if b, _ := step["is_subagent"].(bool); b {
					return true
				}
				if typ == "PLANNER_RESPONSE" || role == "assistant" || role == "model" {
					break
				}
				text := extractGenesisStepText(step)
				if typ == "USER_INPUT" || role == "user" {
					return headlessFinishPromptRE.MatchString(text)
				}
				if typ == "SYSTEM_MESSAGE" || role == "system" {
					if subagentGenesisSysMsgRE.MatchString(text) || headlessFinishPromptRE.MatchString(text) {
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
