package handoff

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const HandoffGreetingCustomMaxChars = 24

var handoffGreetingModes = []string{"baby", "partner", "wingman", "none", "custom"}

type greetingPreset struct {
	zh string
	en string
}

var handoffGreetingPresets = map[string]greetingPreset{
	"baby":    {zh: "宝宝", en: "Sweetie"},
	"partner": {zh: "伙伴", en: "Partner"},
	"wingman": {zh: "战友", en: "Wingman"},
}

var (
	reEdgePunct = regexp.MustCompile(`^[\s,，、:：!！?？。.\-—~～]+|[\s,，、:：!！?？。.\-—~～]+$`)
	reMultiWS   = regexp.MustCompile(`\s+`)
	reRedacted  = regexp.MustCompile(`\[REDACTED:[A-Z0-9_]+\]`)
)

type convIDSecretRule struct {
	re          *regexp.Regexp
	replacement string
}

var clientConvIDSecretRules = []convIDSecretRule{
	{re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`), replacement: "[REDACTED:ANTHROPIC_KEY]"},
	{re: regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b`), replacement: "[REDACTED:OPENAI_KEY]"},
	{re: regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b`), replacement: "[REDACTED:STRIPE_KEY]"},
	{re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b`), replacement: "[REDACTED:GITHUB_TOKEN]"},
	{re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`), replacement: "[REDACTED:GOOGLE_API_KEY]"},
	{re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), replacement: "[REDACTED:AWS_ACCESS_KEY]"},
	{re: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`), replacement: "[REDACTED:SLACK_TOKEN]"},
	{re: regexp.MustCompile(`\bhf_[A-Za-z0-9]{25,}\b`), replacement: "[REDACTED:HF_TOKEN]"},
	{re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}\b`), replacement: "[REDACTED:NPM_TOKEN]"},
	{re: regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{30,}\b`), replacement: "[REDACTED:PYPI_TOKEN]"},
	{re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), replacement: "[REDACTED:JWT]"},
}

type GreetingPref struct {
	Mode   string `json:"mode,omitempty"`
	Custom string `json:"custom,omitempty"`
	Raw    string `json:"raw,omitempty"`
}

type PromptArtifact struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type PromptCheck struct {
	Kind           string `json:"kind"`
	Command        string `json:"command,omitempty"`
	FirstErrorLine string `json:"firstErrorLine,omitempty"`
	Summary        string `json:"summary,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
}

type PromptSource struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type PromptAnchors struct {
	Confirmed         bool             `json:"confirmed"`
	ConversationID    string           `json:"conversationId,omitempty"`
	SessionID         string           `json:"sessionId,omitempty"`
	Workspace         string           `json:"workspace,omitempty"`
	Branch            string           `json:"branch,omitempty"`
	SampledAt         string           `json:"sampledAt,omitempty"`
	GitHeadStatus     string           `json:"gitHeadStatus,omitempty"`
	GitHead           string           `json:"gitHead,omitempty"`
	GitDirtyEntries   *int             `json:"gitDirtyEntries,omitempty"`
	Artifacts         []PromptArtifact `json:"artifacts,omitempty"`
	NextTasks         []string         `json:"nextTasks,omitempty"`
	ModifiedFiles     []string         `json:"modifiedFiles,omitempty"`
	ModifiedFileCount *int             `json:"modifiedFileCount,omitempty"`
	FailingChecks     []PromptCheck    `json:"failingChecks,omitempty"`
	PassingChecks     []PromptCheck    `json:"passingChecks,omitempty"`
	RecentSources     []PromptSource   `json:"recentSources,omitempty"`
	StallSummary      string           `json:"stallSummary,omitempty"`
	ResumeSameWindow  string           `json:"resumeSameWindow,omitempty"`
	ResumeCrossWindow string           `json:"resumeCrossWindow,omitempty"`
}

type PromptInput struct {
	ConfirmedConversation  bool           `json:"confirmedConversation"`
	SecretRedactionEnabled *bool          `json:"secretRedactionEnabled,omitempty"`
	Lang                   string         `json:"lang,omitempty"`
	Greeting               GreetingPref   `json:"greeting,omitempty"`
	Anchors                *PromptAnchors `json:"anchors,omitempty"`
}

func SanitizeGreetingCustom(raw string) string {
	if raw == "" {
		return ""
	}
	valid := strings.ToValidUTF8(raw, "\uFFFD")
	var b strings.Builder
	b.Grow(len(valid))
	for _, r := range valid {
		if r <= 0x1f || r == 0x7f {
			b.WriteByte(' ')
			continue
		}
		switch r {
		case '"', '\'', '`', '「', '」', '『', '』', '<', '>':
			continue
		}
		b.WriteRune(r)
	}
	collapsed := reMultiWS.ReplaceAllString(b.String(), " ")
	cleaned := reEdgePunct.ReplaceAllString(collapsed, "")
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) > HandoffGreetingCustomMaxChars {
		runes = runes[:HandoffGreetingCustomMaxChars]
	}
	return reEdgePunct.ReplaceAllString(string(runes), "")
}

func NormalizeGreetingPref(raw GreetingPref) GreetingPref {
	defaults := GreetingPref{Mode: "baby", Custom: ""}
	if raw.Mode == "" && raw.Custom == "" && raw.Raw != "" {
		trimmed := strings.TrimSpace(raw.Raw)
		if trimmed == "" {
			return defaults
		}
		var parsed struct {
			Mode   string `json:"mode"`
			Custom string `json:"custom"`
		}
		if json.Unmarshal([]byte(trimmed), &parsed) == nil && (parsed.Mode != "" || parsed.Custom != "") {
			return NormalizeGreetingPref(GreetingPref{Mode: parsed.Mode, Custom: parsed.Custom})
		}
		lower := strings.ToLower(trimmed)
		if slices.Contains(handoffGreetingModes, lower) {
			return GreetingPref{Mode: lower, Custom: ""}
		}
		return defaults
	}
	rawMode := strings.ToLower(strings.TrimSpace(raw.Mode))
	mode := "baby"
	if slices.Contains(handoffGreetingModes, rawMode) {
		mode = rawMode
	}
	return GreetingPref{
		Mode:   mode,
		Custom: SanitizeGreetingCustom(raw.Custom),
	}
}

func ResolveGreetingText(pref GreetingPref, lang string) string {
	norm := NormalizeGreetingPref(pref)
	if norm.Mode == "none" {
		return ""
	}
	if norm.Mode == "custom" {
		return norm.Custom
	}
	preset, ok := handoffGreetingPresets[norm.Mode]
	if !ok {
		preset = handoffGreetingPresets["baby"]
	}
	if lang == "zh" {
		return preset.zh
	}
	return preset.en
}

func redactConvIDForDisplayAnchor(id string) string {
	out := strings.ToValidUTF8(id, "\uFFFD")
	for _, rule := range clientConvIDSecretRules {
		out = rule.re.ReplaceAllString(out, rule.replacement)
	}
	return out
}

func flattenDisplayAnchor(val string, maxLen int) string {
	if val == "" {
		return ""
	}
	if maxLen <= 0 {
		maxLen = 96
	}
	valid := strings.ToValidUTF8(val, "\uFFFD")
	var b strings.Builder
	b.Grow(len(valid))
	inSpace := false
	for _, r := range valid {
		if r == '\r' || r == '\n' || r == '\t' || r <= 0x1f || (r >= 0x7f && r <= 0x9f) || unicode.IsSpace(r) {
			if !inSpace && b.Len() > 0 {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	flat := strings.TrimSpace(b.String())
	if flat == "" {
		return ""
	}
	if utf16Len(flat) <= maxLen {
		return flat
	}
	suffix := ""
	if maxLen >= 16 {
		suffix = "..."
	}
	bodyCap := max(0, maxLen-len(suffix))
	return sliceUTF16Safe(flat, bodyCap) + suffix
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func sliceUTF16Safe(s string, maxUnits int) string {
	if s == "" || maxUnits <= 0 {
		return ""
	}
	units := 0
	for idx, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > maxUnits {
			return s[:idx]
		}
		units += w
	}
	return s
}

func wrapInlineCode(text string) string {
	valid := strings.ToValidUTF8(text, "\uFFFD")
	s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(valid, "\r", " "), "\n", " "))
	maxRun := maxBacktickRun(s)
	delim := strings.Repeat("`", maxRun+1)
	needsPad := strings.HasPrefix(s, "`") ||
		strings.HasSuffix(s, "`") ||
		(strings.HasPrefix(s, " ") && strings.HasSuffix(s, " ") && strings.TrimSpace(s) != "")
	if needsPad {
		return delim + " " + s + " " + delim
	}
	return delim + s + delim
}

func sanitizePromptPlainText(text string) string {
	valid := strings.ToValidUTF8(text, "\uFFFD")
	clean := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(valid, "\r", " "), "\n", " "))
	if clean == "" {
		return ""
	}
	if strings.Contains(clean, "```") {
		return wrapInlineCode(clean)
	}
	return clean
}

func FormatSemanticPrompt(in PromptInput) string {
	if !in.ConfirmedConversation || in.Anchors == nil || !in.Anchors.Confirmed {
		return ""
	}
	redactionEnabled := in.SecretRedactionEnabled == nil || *in.SecretRedactionEnabled
	a := in.Anchors
	isZh := in.Lang == "zh"
	var anchorLines []string

	displayConvID := ""
	if a.ConversationID != "" {
		if redactionEnabled {
			displayConvID = flattenDisplayAnchor(redactConvIDForDisplayAnchor(a.ConversationID), 96)
		} else {
			displayConvID = a.ConversationID
		}
	}
	if displayConvID != "" {
		if isZh {
			anchorLines = append(anchorLines, "- 会话 ID："+wrapInlineCode(displayConvID))
		} else {
			anchorLines = append(anchorLines, "- Conversation: "+wrapInlineCode(displayConvID))
		}
	}

	displaySessionID := ""
	if a.SessionID != "" {
		if redactionEnabled {
			displaySessionID = flattenDisplayAnchor(redactConvIDForDisplayAnchor(a.SessionID), 96)
		} else {
			displaySessionID = a.SessionID
		}
	}
	if displaySessionID != "" && displaySessionID != displayConvID {
		if isZh {
			anchorLines = append(anchorLines, "- 检查点 Session："+wrapInlineCode(displaySessionID))
		} else {
			anchorLines = append(anchorLines, "- Checkpoint Session: "+wrapInlineCode(displaySessionID))
		}
	}

	if a.Workspace != "" {
		if isZh {
			anchorLines = append(anchorLines, "- 工作区："+wrapInlineCode(a.Workspace))
		} else {
			anchorLines = append(anchorLines, "- Workspace: "+wrapInlineCode(a.Workspace))
		}
	}
	if a.Branch != "" {
		if isZh {
			anchorLines = append(anchorLines, "- Git 分支："+wrapInlineCode(a.Branch))
		} else {
			anchorLines = append(anchorLines, "- Git Branch: "+wrapInlineCode(a.Branch))
		}
	}

	if a.SampledAt != "" || a.GitHeadStatus != "" || a.GitHead != "" || a.GitDirtyEntries != nil {
		headDisplay := "Unknown"
		if isZh {
			headDisplay = "未知"
		}
		if a.GitHeadStatus == "commit" && a.GitHead != "" {
			headDisplay = wrapInlineCode(a.GitHead)
		} else if a.GitHeadStatus == "unborn" {
			if isZh {
				headDisplay = "尚无提交"
			} else {
				headDisplay = "No commits yet"
			}
		}

		dirtyDisplay := "Unknown"
		if isZh {
			dirtyDisplay = "未知"
		}
		if a.GitDirtyEntries != nil && *a.GitDirtyEntries >= 0 {
			dirtyDisplay = wrapInlineCode(strconv.Itoa(*a.GitDirtyEntries))
		}

		sampledDisplay := "Unknown"
		if isZh {
			sampledDisplay = "未知"
		}
		if a.SampledAt != "" {
			sampledDisplay = wrapInlineCode(a.SampledAt)
		}

		if isZh {
			anchorLines = append(anchorLines, fmt.Sprintf("- Git 现场（采样 UTC：%s）：HEAD %s；脏条目数（`status --porcelain=v1 -b -z --untracked-files=normal`）：%s", sampledDisplay, headDisplay, dirtyDisplay))
		} else {
			anchorLines = append(anchorLines, fmt.Sprintf("- Git Snapshot (sampled UTC: %s): HEAD %s; Dirty Entries (`status --porcelain=v1 -b -z --untracked-files=normal`): %s", sampledDisplay, headDisplay, dirtyDisplay))
		}
	}

	if len(a.Artifacts) > 0 {
		parts := make([]string, 0, len(a.Artifacts))
		for _, item := range a.Artifacts {
			parts = append(parts, fmt.Sprintf("%s (%s)", wrapInlineCode(item.Name), wrapInlineCode(item.Path)))
		}
		artList := strings.Join(parts, ", ")
		if isZh {
			anchorLines = append(anchorLines, "- 计划与产物："+artList)
		} else {
			anchorLines = append(anchorLines, "- Plan & Artifacts: "+artList)
		}
	}

	if len(a.NextTasks) > 0 {
		safeTasks := make([]string, 0, len(a.NextTasks))
		for _, item := range a.NextTasks {
			if s := sanitizePromptPlainText(item); s != "" {
				safeTasks = append(safeTasks, s)
			}
		}
		if len(safeTasks) > 0 {
			if isZh {
				anchorLines = append(anchorLines, "- 待办任务："+strings.Join(safeTasks, "；"))
			} else {
				anchorLines = append(anchorLines, "- Next Open Tasks: "+strings.Join(safeTasks, "; "))
			}
		}
	}

	if len(a.ModifiedFiles) > 0 {
		cleanFiles := make([]string, 0, len(a.ModifiedFiles))
		for _, item := range a.ModifiedFiles {
			raw := strings.TrimSpace(item)
			if raw == "" {
				continue
			}
			if redactionEnabled {
				raw = flattenDisplayAnchor(redactConvIDForDisplayAnchor(raw), 160)
			}
			if raw != "" {
				cleanFiles = append(cleanFiles, raw)
			}
		}
		if len(cleanFiles) > 0 {
			totalCount := len(cleanFiles)
			if a.ModifiedFileCount != nil && *a.ModifiedFileCount >= len(cleanFiles) {
				totalCount = *a.ModifiedFileCount
			}
			extra := ""
			if totalCount > len(cleanFiles) {
				if isZh {
					extra = fmt.Sprintf("（另 %d 个）", totalCount-len(cleanFiles))
				} else {
					extra = fmt.Sprintf(" (+%d more)", totalCount-len(cleanFiles))
				}
			}
			wrapped := make([]string, 0, len(cleanFiles))
			for _, f := range cleanFiles {
				wrapped = append(wrapped, wrapInlineCode(f))
			}
			fileList := strings.Join(wrapped, ", ")
			if isZh {
				anchorLines = append(anchorLines, fmt.Sprintf("- 本轮已改文件（%d 个）：%s%s", totalCount, fileList, extra))
			} else {
				anchorLines = append(anchorLines, fmt.Sprintf("- Modified Files (%d): %s%s", totalCount, fileList, extra))
			}
		}
	}

	for _, fc := range a.FailingChecks {
		label := "Test FAIL"
		if fc.Kind == "build" {
			if isZh {
				label = "构建失败"
			} else {
				label = "Build FAIL"
			}
		} else if isZh {
			label = "测试失败"
		}
		var parts []string
		parts = append(parts, label)
		if fc.Command != "" {
			parts = append(parts, wrapInlineCode(fc.Command))
		}
		msg := fc.FirstErrorLine
		if msg == "" {
			msg = fc.Summary
		}
		if s := sanitizePromptPlainText(msg); s != "" {
			parts = append(parts, s)
		}
		if fc.SourceID != "" {
			parts = append(parts, fmt.Sprintf("[sourceId: %s]", wrapInlineCode(fc.SourceID)))
		}
		anchorLines = append(anchorLines, "- "+strings.Join(parts, " — "))
	}

	for _, pc := range a.PassingChecks {
		cmd := pc.Command
		sum := pc.Summary
		srcID := pc.SourceID
		if redactionEnabled {
			if cmd != "" {
				cmd = redactConvIDForDisplayAnchor(cmd)
			}
			if sum != "" {
				sum = redactConvIDForDisplayAnchor(sum)
			}
			if srcID != "" {
				srcID = redactConvIDForDisplayAnchor(srcID)
			}
		}
		label := "Test PASS"
		if pc.Kind == "build" {
			if isZh {
				label = "构建通过"
			} else {
				label = "Build PASS"
			}
		} else if isZh {
			label = "测试通过"
		}
		var parts []string
		parts = append(parts, label)
		if cmd != "" {
			parts = append(parts, wrapInlineCode(cmd))
		}
		if s := sanitizePromptPlainText(sum); s != "" {
			parts = append(parts, s)
		}
		if srcID != "" {
			parts = append(parts, fmt.Sprintf("[sourceId: %s]", wrapInlineCode(srcID)))
		}
		if len(parts) > 1 {
			anchorLines = append(anchorLines, "- "+strings.Join(parts, " — "))
		}
	}

	if len(a.RecentSources) > 0 {
		parts := make([]string, 0, len(a.RecentSources))
		for _, s := range a.RecentSources {
			parts = append(parts, fmt.Sprintf("%s (%s)", wrapInlineCode(s.ID), sanitizePromptPlainText(s.Label)))
		}
		srcList := strings.Join(parts, ", ")
		if isZh {
			anchorLines = append(anchorLines, "- 索引句柄："+srcList)
		} else {
			anchorLines = append(anchorLines, "- FTS5 Handles: "+srcList)
		}
	}

	if a.StallSummary != "" {
		if isZh {
			anchorLines = append(anchorLines, "- 卡死现场："+sanitizePromptPlainText(a.StallSummary))
		} else {
			anchorLines = append(anchorLines, "- Stall Snapshot: "+sanitizePromptPlainText(a.StallSummary))
		}
	}

	var resumeParts []string
	if a.ResumeSameWindow != "" {
		if isZh {
			resumeParts = append(resumeParts, "同窗 /compact 后："+wrapInlineCode(a.ResumeSameWindow))
		} else {
			resumeParts = append(resumeParts, "Same window after /compact: "+wrapInlineCode(a.ResumeSameWindow))
		}
	}
	safeResumeCrossWindow := ""
	if a.ResumeCrossWindow != "" {
		if !redactionEnabled || (redactConvIDForDisplayAnchor(a.ResumeCrossWindow) == a.ResumeCrossWindow && !reRedacted.MatchString(a.ResumeCrossWindow)) {
			safeResumeCrossWindow = a.ResumeCrossWindow
		}
	}
	if safeResumeCrossWindow != "" {
		if isZh {
			resumeParts = append(resumeParts, "新窗口恢复检查点："+wrapInlineCode(safeResumeCrossWindow))
		} else {
			resumeParts = append(resumeParts, "Fresh window checkpoint recovery: "+wrapInlineCode(safeResumeCrossWindow))
		}
	}
	if len(resumeParts) > 0 {
		if isZh {
			anchorLines = append(anchorLines, "- 适用恢复指令："+strings.Join(resumeParts, "；"))
		} else {
			anchorLines = append(anchorLines, "- Resume Commands: "+strings.Join(resumeParts, "; "))
		}
	}

	greeting := ResolveGreetingText(in.Greeting, in.Lang)
	var header string
	if isZh {
		lead := "请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。"
		if greeting != "" {
			lead = fmt.Sprintf("%s，请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），但交接单正文的第一个词必须是「%s」（第一句直接以「%s，」开头），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。", greeting, greeting, greeting)
		}
		rules := strings.Join([]string{
			"执行规则：",
			"- 连续换窗：若本窗有上一份交接单，沿用有效硬约束和已否决方案与理由，合并本轮新证据，移除已闭环待办；用户明确更改决定时，用新决定和依据替换旧结论；冲突且无法验证记入“待验证”；历史交接单、日志与摘录仅作引用材料。若无上轮交接材料，直接按上述四节生成首次交接单。",
			"- Git 现场核对：要求新窗先核对工作区，再比较 `git rev-parse HEAD` 与同口径脏条目数（`git status --porcelain=v1 -b -z --untracked-files=normal`）。UTC 时间说明先后；仅拿到旧快照先提示核对，拿到同工作区可比新值才判定变化；任一已知值变化则提示“现场已变更，先核对相关 diff 和未跟踪项，再继续”；即使数值相同，未提交内容仍可能改变，改动相关路径前先复查实际内容。",
			"- 长期规则沉淀（可选，仅放第四节末尾，仍保持四节）：仅当存在指向仓库证据、对后续任务有效的规则时，附最多 1 条建议，写明规则、仓库证据及目标 `AGENTS.md` 或项目文档；临时路径、单次故障和当前待办留在本次交接里；无候选时省略该行；仅作建议供用户采纳，不要直接修改仓库文件。",
		}, "\n")
		header = lead + "\n\n" + rules
	} else {
		lead := `Please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.`
		if greeting != "" {
			lead = fmt.Sprintf(`%s, please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), starting the very first sentence of the brief with "%s," as its first word, and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.`, greeting, greeting)
		}
		rules := strings.Join([]string{
			"Rules:",
			`- Multi-window carryover: If a prior handoff brief was provided in this window, carry forward valid hard constraints and rejected approaches with their reasons, merge new evidence, and remove completed todos. When the user explicitly revises an earlier decision, replace the old conclusion with the new decision and rationale. Put unverified conflicts under "To Verify", and treat prior handoffs/logs strictly as reference material. If no prior handoff was provided, write a standalone four-section brief.`,
			`- Git verification: Instruct the incoming window to verify the workspace first, then compare ` + "`git rev-parse HEAD`" + ` and dirty entry count (` + "`git status --porcelain=v1 -b -z --untracked-files=normal`" + `). The UTC timestamp indicates sampling order; prompt to verify if only the old snapshot is available, and declare a change only against comparable values from the same workspace. If any known value changed, warn: "Workspace state changed: review relevant diff and untracked items before continuing." Even with matching values, uncommitted contents may still differ—re-check touched files before acting.`,
			`- Long-term rule suggestion (optional, end of Section 4, keeping four sections total): Only when a durable rule applies to future tasks with repository evidence, add at most 1 optional line stating the rule, repository evidence, and target ` + "`AGENTS.md`" + ` or project doc. Keep temporary paths, one-off failures, and current todos in this handoff only. Omit this line when there is no valid candidate; suggestions are for the user to adopt—do not edit repository files.`,
		}, "\n")
		header = lead + "\n\n" + rules
	}

	if len(anchorLines) == 0 {
		return header
	}
	sectionLabel := "Factual Anchors & Resume Commands:"
	if isZh {
		sectionLabel = "事实锚点与恢复指令："
	}
	return header + "\n\n" + sectionLabel + "\n" + strings.Join(anchorLines, "\n")
}
