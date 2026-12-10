package hooks

import (
	"errors"
	"fmt"
	"strings"

	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
)

const (
	defaultContextWarnTokens     = 130000
	defaultContextCriticalTokens = 160000
	defaultAnchorMaxBytes        = 1500
)

var errAnchorAlreadyInjected = errors.New("compact anchor already injected for episode")

type preInvocationHandler struct{}

func isGuardOnlyConfig(rt *Runtime) bool {
	c := rt.Config
	return !c.CacheWatch &&
		!c.StallWatchdog &&
		!c.TTLDesktopNotify &&
		!c.TTLKeepalive &&
		!c.QuotaWatch &&
		!c.PostCompactAutoInject
}

func (preInvocationHandler) Gate(rt *Runtime) Step[PreInvocationVerdict] {
	if isGuardOnlyConfig(rt) && strings.EqualFold(rt.Config.IdleWakeupGuard, "off") {
		return Done(NoOp())
	}
	return Continue[PreInvocationVerdict]()
}

func (preInvocationHandler) Fast(rt *Runtime, c Call) Step[PreInvocationVerdict] {
	if isGuardOnlyConfig(rt) {
		if strings.EqualFold(rt.Config.IdleWakeupGuard, "off") || c.Transcript == "" {
			return Done(NoOp())
		}
		if !rt.DBExists() {
			tail, err := transcript.ReadTail(c.Transcript, 128<<10)
			if err != nil {
				return Done(NoOp())
			}
			initSteps := 0
			if c.Turn.HasStepIdx {
				initSteps = c.Turn.StepIdx
			}
			iw := transcript.DetectIdleWakeup(tail.Steps, initSteps, c.Transcript, c.ID.Direct)
			if !iw.Matched {
				return Done(NoOp())
			}
			if strings.EqualFold(rt.Config.IdleWakeupGuard, "block") {
				return Done(Terminate())
			}
			return Done(NoOp())
		}
	}
	return Continue[PreInvocationVerdict]()
}

func (preInvocationHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[PreInvocationVerdict] {
	nowMs := rt.Now()
	txPath := c.Transcript
	if txPath == "" && c.ID.Direct != "" && c.ID.Direct != "default" {
		if loc, err := transcript.LocateTranscript(c.ID.Direct); err == nil {
			txPath = loc
		}
	}

	var tail transcript.Tail
	var hasTail bool
	if txPath != "" {
		if t, err := transcript.ReadTail(txPath, 256<<10); err == nil {
			tail = t
			hasTail = true
		}
	}

	if !strings.EqualFold(rt.Config.IdleWakeupGuard, "off") && hasTail {
		initSteps := 0
		if c.Turn.HasStepIdx {
			initSteps = c.Turn.StepIdx
		}
		iw := transcript.DetectIdleWakeup(tail.Steps, initSteps, txPath, c.ID.Direct)
		if iw.Matched && strings.EqualFold(rt.Config.IdleWakeupGuard, "block") {
			inCooldown := false
			if rt.Config.IdleWakeupSpinCooldownSec > 0 && c.ID.Direct != "" {
				if last, ok, _ := store.GetMeta(db.Q, store.KeyIdleLastBlockTs(c.ID.Direct)); ok {
					if nowMs-last.V < int64(rt.Config.IdleWakeupSpinCooldownSec)*1000 {
						inCooldown = true
					}
				}
			}
			if !inCooldown {
				_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
					if c.ID.Direct != "" {
						_ = store.SetMeta(tx.Q, store.KeyIdleBlockedTurn(c.ID.Direct), "1")
						_ = store.SetMeta(tx.Q, store.KeyIdleLastBlockTs(c.ID.Direct), store.Timed[int64]{
							V:  nowMs,
							Ts: nowMs,
						})
					}
					return nil
				})
				return Emit(Terminate())
			}
		}
	}

	convID := c.ID.Direct
	if convID == "" {
		convID = "default"
	}
	// The custom Stop belongs to the previous blocked turn only until another invocation starts.
	if convID != "default" {
		if blocked, ok, _ := store.GetMeta(db.Q, store.KeyIdleBlockedTurn(convID)); ok && blocked == "1" {
			_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
				return store.DelMeta(tx.Q, store.KeyIdleBlockedTurn(convID))
			})
		}
	}
	isKeepaliveTurn := false
	if c.ID.Role == identity.Primary && convID != "default" {
		isKeepaliveTurn = transcript.DetectKeepaliveTurn(tail.Steps, c.Turn.LastUserInput)
	}
	isCompactCmd := !isKeepaliveTurn && transcript.IsSlashCompactText(c.Turn.LastUserInput)
	ctxTokens := c.Turn.ContextTokens
	if !c.Turn.HasContextTokens && hasTail && tail.Usage.ContextTokens > 0 {
		ctxTokens = int64(tail.Usage.ContextTokens)
	}
	modelName := c.Turn.Model
	if modelName == "" && hasTail {
		modelName = tail.Model
	}

	_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
		if !isKeepaliveTurn {
			_, _ = store.BumpTurnSeq(tx, convID)
			if ctxTokens > 0 {
				_ = store.SetCtxTokens(tx, convID, ctxTokens, nil)
			}
			if c.Cwd != "" && convID != "default" && !pathutil.InsideInstalledPlugin(c.Cwd) {
				active := true
				isSubagent := c.ID.Role != identity.Primary
				rootID := c.ID.Root
				if rootID == "" && !isSubagent {
					rootID = c.ID.Direct
				}
				_ = store.SetMeta(tx.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
					Workspace:     string(c.Cwd),
					Cwd:           string(c.Cwd),
					Active:        &active,
					UpdatedTs:     nowMs,
					IsSubagent:    isSubagent,
					RootSessionID: rootID,
				})
			}
		}
		if rt.Config.StallWatchdog && convID != "default" {
			_ = store.UpdateLease(tx, convID, func(old lease.Lease) (lease.Lease, bool) {
				var invPtr, stepPtr *int
				if c.Turn.HasInvocationNum {
					v := c.Turn.InvocationNum
					invPtr = &v
				}
				if c.Turn.HasStepIdx {
					v := c.Turn.StepIdx
					stepPtr = &v
				}
				subphase := lease.DeriveLLMSubphase(int(ctxTokens), 0, isCompactCmd, modelName)
				if isKeepaliveTurn {
					subphase = "ttl_keepalive"
				}
				return lease.Transition(old, lease.PreInvocation{
					InvocationNum: invPtr,
					InitialSteps:  stepPtr,
					UserInput:     c.Turn.LastUserInput,
					IsCompactCmd:  isCompactCmd,
					Synthetic:     isKeepaliveTurn,
					Subphase:      subphase,
					Model:         modelName,
					ContextTokens: int(ctxTokens),
				}, nowMs)
			})
		}
		return nil
	})

	if hasTail {
		if sig, ok := transcript.ExtractCompactionSignal(tail.Steps); ok {
			episodeKey := fmt.Sprintf("%s:%d:%s", sig.Kind, sig.StepIndex, sig.Stamp)
			prevInv, hasPrevInv, _ := store.GetMeta(db.Q, store.KeyCompactInvalidated(convID))
			if !hasPrevInv || prevInv != episodeKey {
				_ = db.ClearSessionReads(c.ID.Session)
				_ = store.SetMeta(db.Q, store.KeyCompactInvalidated(convID), episodeKey)
			}

			isTurn0 := !c.Turn.HasInvocationNum || c.Turn.InvocationNum == 0
			if rt.Config.PostCompactAutoInject && isTurn0 {
				anchorText := buildAnchorForSession(db, c, txPath, rt.Config.PostCompactAnchorMaxBytes)
				if anchorText != "" {
					anchorKey := store.KeyCompactAnchorInjected(convID)
					return Outcome[PreInvocationVerdict]{
						Verdict: Anchor(anchorText),
						Sealed: func(tx *store.Tx) error {
							prev, ok, err := store.GetMeta(tx.Q, anchorKey)
							if err != nil {
								return err
							}
							if ok && prev == episodeKey {
								return errAnchorAlreadyInjected
							}
							return store.SetMeta(tx.Q, anchorKey, episodeKey)
						},
					}
				}
			}
		}
	}

	if rt.Config.CacheWatch && rt.Config.CacheWatchInlineAlerts && ctxTokens > 0 {
		warnTok := int64(defaultContextWarnTokens)
		if rt.Config.WarnTokens != nil && *rt.Config.WarnTokens > 0 {
			warnTok = int64(*rt.Config.WarnTokens)
		}
		critTok := int64(defaultContextCriticalTokens)
		if rt.Config.CriticalTokens != nil && *rt.Config.CriticalTokens > 0 {
			critTok = int64(*rt.Config.CriticalTokens)
		}
		if ctxTokens >= critTok {
			return Emit(UIAlert(fmt.Sprintf("> **[agy-dart KV-Cache Watch]** Context at %dk tokens (critical threshold %dk). Consider compacting or handoff.", ctxTokens/1000, critTok/1000)))
		}
		if ctxTokens >= warnTok {
			return Emit(UIAlert(fmt.Sprintf("> **[agy-dart KV-Cache Watch]** Context at %dk tokens (warn threshold %dk).", ctxTokens/1000, warnTok/1000)))
		}
	}

	return Emit(NoOp())
}

func buildAnchorForSession(db *store.DB, c Call, txPath pathutil.Abs, maxBytes int) string {
	if maxBytes < 400 {
		maxBytes = defaultAnchorMaxBytes
	}
	if maxBytes > 3000 {
		maxBytes = 3000
	}

	var lines []string
	if txPath != "" {
		if res, err := transcript.RecoverUserInstructions(txPath); err == nil && len(res.Instructions) > 0 {
			var parts []string
			for i, inst := range res.Instructions {
				if i >= 3 {
					break
				}
				flat := strings.Join(strings.Fields(inst.Text), " ")
				if flat != "" {
					parts = append(parts, utf8cap.Truncate(flat, 160))
				}
			}
			if len(parts) > 0 {
				lines = append(lines, "- Redlines: "+strings.Join(parts, " | "))
			}
		}
	}

	if cp, err := db.Checkpoint(c.ID.Session); err == nil {
		if len(cp.ModifiedFiles) > 0 {
			limit := 8
			if len(cp.ModifiedFiles) < limit {
				limit = len(cp.ModifiedFiles)
			}
			lines = append(lines, "- Modified files: "+strings.Join(cp.ModifiedFiles[:limit], ", "))
		}
		var failing []string
		if cp.LastTest != nil && !cp.LastTest.OK {
			failing = append(failing, fmt.Sprintf("test (%s): %s", cp.LastTest.Command, cp.LastTest.Summary))
		}
		if cp.LastBuild != nil && !cp.LastBuild.OK {
			failing = append(failing, fmt.Sprintf("build (%s): %s", cp.LastBuild.Command, cp.LastBuild.Summary))
		}
		if len(failing) > 0 {
			lines = append(lines, "- Failing checks: "+strings.Join(failing, " | "))
		}
	}

	if len(lines) == 0 {
		return ""
	}
	header := "[agy-dart post-compact anchor]"
	footer := "Call ctx_resume({}) if full checkpoint/FTS5 handles are needed."
	body, _ := security.Redact(strings.Join(lines, "\n"))
	full := header + "\n" + body + "\n" + footer
	if len(full) <= maxBytes {
		return full
	}
	bodyBudget := maxBytes - len(header) - len(footer) - 8
	if bodyBudget < 32 {
		bodyBudget = 32
	}
	clipped := utf8cap.Truncate(body, bodyBudget)
	return utf8cap.Truncate(header+"\n"+clipped+"…\n"+footer, maxBytes)
}
