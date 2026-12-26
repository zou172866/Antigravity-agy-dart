package islandwin

// copy.go is a 1:1 port of the copy-button controller in
// the C++ island's state.{h,cpp} (state.h:69-137, state.cpp:589-912):
// it turns Prompt / Live Brief / compact clicks into /api/handoff requests
// and UI effects, and drops every response that arrives after a timeout,
// a newer click or a target/language change.

// HandoffTimeoutMs bounds one /api/handoff copy request.
const HandoffTimeoutMs = 12000

// FeedbackHoldMs keeps the island open while copy feedback is shown.
const FeedbackHoldMs int64 = 1700

// CopyRequestSpec is the HTTP request the host must start for a copy click.
type CopyRequestSpec struct {
	OpSeq     int
	Btn       FlashButtonID
	Route     string
	Payload   map[string]any
	TimeoutMs int
}

// CopyUIEffect lists what the host must do after a controller call.
type CopyUIEffect struct {
	HasFlash              bool
	FlashBtn              FlashButtonID
	FlashText             string
	IsBusyFlash           bool
	ClearFlash            bool
	StartDeadlineTimer    bool
	DeadlineMs            int
	StopDeadlineTimer     bool
	StopCollapseTimer     bool
	ScheduleCollapseCheck bool
	FocusHoldMs           int64
	StartRequest          bool
	Request               CopyRequestSpec
}

func newCopyUIEffect() CopyUIEffect {
	return CopyUIEffect{
		DeadlineMs: HandoffTimeoutMs,
		Request:    CopyRequestSpec{Route: "/api/handoff", TimeoutMs: HandoffTimeoutMs},
	}
}

// ClipboardWriteFunc writes text to the clipboard and reports success.
type ClipboardWriteFunc func(text string) bool

// CopyActionController owns the single in-flight copy request.
type CopyActionController struct {
	nextOpSeq             int
	targetEpoch           uint64
	pending               bool
	activeOpSeq           int
	activeBtn             FlashButtonID
	activeConvID          string
	activeIsZh            bool
	activeEpoch           uint64
	activeCompactFallback string
}

// NewCopyActionController returns an idle controller at target epoch 1.
func NewCopyActionController() *CopyActionController {
	return &CopyActionController{targetEpoch: 1, activeIsZh: true}
}

// IsPending reports whether a copy request is in flight.
func (c *CopyActionController) IsPending() bool { return c.pending }

// ActiveOpSeq returns the in-flight request sequence, or 0.
func (c *CopyActionController) ActiveOpSeq() int {
	if c.pending {
		return c.activeOpSeq
	}
	return 0
}

// TargetEpoch returns the current target epoch.
func (c *CopyActionController) TargetEpoch() uint64 { return c.targetEpoch }

// PendingBtn returns the button of the in-flight request, or FlashButtonNone.
func (c *CopyActionController) PendingBtn() FlashButtonID {
	if c.pending {
		return c.activeBtn
	}
	return FlashButtonNone
}

func (c *CopyActionController) clearActive() {
	c.pending = false
	c.activeOpSeq = 0
	c.activeBtn = FlashButtonNone
	c.activeConvID = ""
	c.activeCompactFallback = ""
}

// OnContextChanged starts a new target epoch (conversation, lock or
// language changed) and abandons the in-flight request.
func (c *CopyActionController) OnContextChanged(state *IslandState) CopyUIEffect {
	eff := newCopyUIEffect()
	c.targetEpoch++
	if c.pending {
		c.clearActive()
		eff.StopDeadlineTimer = true
		eff.ClearFlash = true
		eff.ScheduleCollapseCheck = true
	} else if state.FlashedBtn != FlashButtonNone {
		eff.ClearFlash = true
	}
	return eff
}

// CancelAll abandons the in-flight request and invalidates every op sequence.
func (c *CopyActionController) CancelAll() CopyUIEffect {
	eff := newCopyUIEffect()
	c.targetEpoch++
	c.nextOpSeq++
	if c.pending {
		c.clearActive()
		eff.StopDeadlineTimer = true
		eff.ClearFlash = true
	}
	return eff
}

func makeGenericCompactCommand(isZh bool) string {
	if isZh {
		return "/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。"
	}
	return "/compact Preserve current task goal, user constraints, modified files, and failing checks; Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue."
}

func writeClipboard(write ClipboardWriteFunc, text string) bool {
	return write != nil && write(text)
}

// Trigger handles a copy button click. Demo mode and targetless or
// offline compact clicks resolve locally; otherwise it starts a request,
// coalescing a repeat click for the same button, target, language and epoch.
func (c *CopyActionController) Trigger(btn FlashButtonID, state *IslandState, hasNetClient bool, write ClipboardWriteFunc) CopyUIEffect {
	eff := newCopyUIEffect()
	if btn == FlashButtonNone {
		return eff
	}
	isZh := state.IsZh()

	writeAndFeedback := func(text, okKey string) {
		key := "copyClipErr"
		if writeClipboard(write, text) {
			key = okKey
		}
		eff.HasFlash = true
		eff.FlashBtn = btn
		eff.FlashText = GetUIText(key, isZh)
		eff.IsBusyFlash = false
		eff.FocusHoldMs = FeedbackHoldMs
		eff.ScheduleCollapseCheck = true
	}
	localError := func(errKey string) {
		eff.HasFlash = true
		eff.FlashBtn = btn
		eff.FlashText = GetUIText(errKey, isZh)
		eff.IsBusyFlash = false
		eff.FocusHoldMs = FeedbackHoldMs
		eff.ScheduleCollapseCheck = true
	}

	if state.IsDemoMode {
		if c.pending {
			c.pending = false
			c.activeOpSeq = 0
			eff.StopDeadlineTimer = true
		}
		c.nextOpSeq++
		switch btn {
		case FlashButtonCopyPrompt:
			writeAndFeedback("[agy-dart] Handoff Prompt Demo", "copied")
		case FlashButtonCopyBrief:
			writeAndFeedback("[agy-dart] Live Brief Demo", "copied")
		case FlashButtonCopyCompact:
			writeAndFeedback(makeGenericCompactCommand(isZh), "copied")
		}
		return eff
	}

	cid := state.ResolveTargetConvID()

	if c.pending && c.activeBtn == btn && c.activeConvID == cid &&
		c.activeIsZh == isZh && c.activeEpoch == c.targetEpoch {
		return eff
	}

	if cid == "" || !hasNetClient {
		if c.pending {
			c.clearActive()
			eff.StopDeadlineTimer = true
		}
		c.nextOpSeq++
		switch {
		case btn == FlashButtonCopyCompact:
			writeAndFeedback(makeGenericCompactCommand(isZh), "copiedGeneric")
		case cid == "":
			localError("copyFail")
		default:
			localError("copyErr")
		}
		return eff
	}

	c.nextOpSeq++
	opSeq := c.nextOpSeq
	c.pending = true
	c.activeOpSeq = opSeq
	c.activeBtn = btn
	c.activeConvID = cid
	c.activeIsZh = isZh
	c.activeEpoch = c.targetEpoch
	c.activeCompactFallback = ""
	if btn == FlashButtonCopyCompact {
		c.activeCompactFallback = makeGenericCompactCommand(isZh)
	}

	body := map[string]any{
		"scope":                 "conversation",
		"conversationId":        cid,
		"conversationConfirmed": true,
	}
	switch btn {
	case FlashButtonCopyPrompt:
		body["mode"] = "agent"
		body["includeHandoffPrompt"] = true
	case FlashButtonCopyBrief:
		body["mode"] = "full"
	case FlashButtonCopyCompact:
		body["mode"] = "agent"
	}

	eff.HasFlash = true
	eff.FlashBtn = btn
	eff.FlashText = GetUIText("copyBusy", isZh)
	eff.IsBusyFlash = true
	eff.StopCollapseTimer = true
	eff.StartDeadlineTimer = true
	eff.DeadlineMs = HandoffTimeoutMs
	eff.StartRequest = true
	eff.Request = CopyRequestSpec{
		OpSeq:     opSeq,
		Btn:       btn,
		Route:     "/api/handoff",
		Payload:   body,
		TimeoutMs: HandoffTimeoutMs,
	}
	return eff
}

// isCurrent reports whether opSeq is still the live request for the
// current epoch, language and target.
func (c *CopyActionController) isCurrent(opSeq int, state *IslandState) bool {
	return c.pending && opSeq == c.activeOpSeq && c.activeEpoch == c.targetEpoch &&
		state.IsZh() == c.activeIsZh && state.ResolveTargetConvID() == c.activeConvID
}

// OnHTTPResponse completes the request opSeq with the decoded /api/handoff
// body (nil on transport or parse failure). Stale responses are dropped
// without feedback, fallback or clipboard writes.
func (c *CopyActionController) OnHTTPResponse(opSeq int, snap map[string]any, state *IslandState, write ClipboardWriteFunc) CopyUIEffect {
	eff := newCopyUIEffect()
	if !c.isCurrent(opSeq, state) {
		return eff
	}

	btn := c.activeBtn
	expectedCid := c.activeConvID
	isZh := c.activeIsZh
	compactFallback := c.activeCompactFallback
	c.clearActive()

	eff.StopDeadlineTimer = true
	eff.FocusHoldMs = FeedbackHoldMs
	eff.ScheduleCollapseCheck = true

	finishClip := func(text, okKey string) {
		key := "copyClipErr"
		if writeClipboard(write, text) {
			key = okKey
		}
		eff.HasFlash = true
		eff.FlashBtn = btn
		eff.FlashText = GetUIText(key, isZh)
		eff.IsBusyFlash = false
	}
	finishError := func(errKey string) {
		eff.HasFlash = true
		eff.FlashBtn = btn
		eff.FlashText = GetUIText(errKey, isZh)
		eff.IsBusyFlash = false
	}
	scopeMatches := func() bool {
		scope, scopeOK := jsonString(snap["scope"])
		conv, convOK := jsonString(snap["conversationId"])
		return scopeOK && trimASCII(scope) == "conversation" && convOK && trimASCII(conv) == expectedCid
	}

	switch btn {
	case FlashButtonCopyPrompt:
		if snap == nil {
			finishError("copyErr")
			return eff
		}
		pr := ResolvePromptFromHandoff(snap, expectedCid, isZh)
		switch {
		case pr.Status == PromptStatusServer && pr.Text != "":
			finishClip(pr.Text, "copied")
		case pr.Status == PromptStatusLegacyCompat && pr.Text != "":
			finishClip(pr.Text, "copiedCompat")
		case pr.Status == PromptStatusUnconfirmed:
			finishError("copyFail")
		default:
			finishError("copyErr")
		}

	case FlashButtonCopyBrief:
		if snap == nil {
			finishError("copyErr")
			return eff
		}
		if okVal, present := snap["ok"]; present && !jAsBool(okVal, false) {
			finishError("copyErr")
			return eff
		}
		if !scopeMatches() {
			finishError("copyErr")
			return eff
		}
		if confirmedVal, present := snap["confirmedConversation"]; present && !jAsBool(confirmedVal, false) {
			finishError("copyFail")
			return eff
		}
		md, ok := jsonString(snap["markdown"])
		if !ok || trimASCII(md) == "" {
			if briefObj, briefOK := jsonObject(snap["brief"]); briefOK {
				md, ok = jsonString(briefObj["markdown"])
			}
		}
		if !ok || trimASCII(md) == "" {
			finishError("copyErr")
			return eff
		}
		finishClip(md, "copied")

	case FlashButtonCopyCompact:
		if okVal, present := snap["ok"]; snap == nil || (present && !jAsBool(okVal, false)) {
			finishClip(compactFallback, "copiedGeneric")
			return eff
		}
		if !scopeMatches() {
			finishError("copyErr")
			return eff
		}
		if confirmedVal, present := snap["confirmedConversation"]; present && !jAsBool(confirmedVal, false) {
			finishError("copyFail")
			return eff
		}
		cmd := ""
		if cc, ok := jsonObject(snap["compactCommand"]); ok {
			pref := "en"
			if isZh {
				pref = "zh"
			}
			for _, k := range [...]string{pref, "zh", "en"} {
				if v, ok := jsonString(cc[k]); ok && trimASCII(v) != "" {
					cmd = v
					break
				}
			}
		}
		if cmd != "" {
			finishClip(cmd, "copied")
		} else {
			finishClip(compactFallback, "copiedGeneric")
		}
	}
	return eff
}

// OnDeadlineTimeout fires when the request deadline passes: compact copies
// the generic fallback, the other buttons show a timeout.
func (c *CopyActionController) OnDeadlineTimeout(opSeq int, state *IslandState, write ClipboardWriteFunc) CopyUIEffect {
	eff := newCopyUIEffect()
	if !c.isCurrent(opSeq, state) {
		return eff
	}

	btn := c.activeBtn
	isZh := c.activeIsZh
	compactFallback := c.activeCompactFallback
	c.clearActive()
	c.nextOpSeq++

	eff.StopDeadlineTimer = true
	eff.FocusHoldMs = FeedbackHoldMs
	eff.ScheduleCollapseCheck = true
	eff.HasFlash = true
	eff.FlashBtn = btn
	eff.IsBusyFlash = false
	if btn == FlashButtonCopyCompact {
		key := "copyClipErr"
		if writeClipboard(write, compactFallback) {
			key = "copiedGeneric"
		}
		eff.FlashText = GetUIText(key, isZh)
	} else {
		eff.FlashText = GetUIText("copyTimeout", isZh)
	}
	return eff
}
