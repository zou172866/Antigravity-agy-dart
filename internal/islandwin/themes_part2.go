package islandwin

import (
	"agy-dart/internal/handoff"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// GetUIText returns the localized UI string for key, or key itself when the
// key is unknown.
func GetUIText(key string, isZh bool) string {
	t, ok := uiTexts[key]
	if !ok {
		return key
	}
	if isZh {
		return t.zh
	}
	return t.en
}

// FormatCompactTokens renders a token count as "850", "86.4k" or "125k".
func FormatCompactTokens(tok int) string {
	if tok <= 0 {
		return "0"
	}
	if tok >= 100000 {
		return fmt.Sprintf("%dk", int(math.Round(float64(tok)/1000.0)))
	}
	if tok >= 1000 {
		return fmt.Sprintf("%.1fk", float64(tok)/1000.0)
	}
	return fmt.Sprintf("%d", tok)
}

// FormatTTL renders seconds as "MM:SS".
func FormatTTL(sec int) string {
	if sec <= 0 {
		return "00:00"
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

// FormatQuotaCountdown renders the time until a quota reset.
func FormatQuotaCountdown(resetAtMs int64, pct int, nowMs int64, isZh bool) string {
	if resetAtMs <= 0 {
		if pct >= 100 {
			return GetUIText("quotaFull", isZh)
		}
		return ""
	}
	diffSec := int64(math.Floor(float64(resetAtMs-nowMs) / 1000.0))
	if diffSec <= 0 {
		return GetUIText("quotaSoon", isZh)
	}
	if diffSec >= 86400 {
		return fmt.Sprintf("%dd%02dh", diffSec/86400, (diffSec%86400)/3600)
	}
	if diffSec >= 3600 {
		return fmt.Sprintf("%dh%02dm", diffSec/3600, (diffSec%3600)/60)
	}
	if diffSec >= 60 {
		return fmt.Sprintf("%dm", int64(math.Ceil(float64(diffSec)/60.0)))
	}
	return "<1m"
}

// collapseLineBreaks replaces each run of CR/LF characters with one space.
func collapseLineBreaks(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	prevCrLf := false
	for _, r := range text {
		if r == '\r' || r == '\n' {
			if !prevCrLf {
				b.WriteByte(' ')
				prevCrLf = true
			}
			continue
		}
		b.WriteRune(r)
		prevCrLf = false
	}
	return b.String()
}

// WrapInlineCode wraps text in a Markdown code span whose delimiter is one
// backtick longer than the longest backtick run inside it.
func WrapInlineCode(text string) string {
	s := trimASCII(collapseLineBreaks(text))
	maxRun, curRun := 0, 0
	for _, r := range s {
		if r == '`' {
			curRun++
			if curRun > maxRun {
				maxRun = curRun
			}
		} else {
			curRun = 0
		}
	}
	delim := strings.Repeat("`", maxRun+1)
	if s != "" && (strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`")) {
		return delim + " " + s + " " + delim
	}
	return delim + s + delim
}

// SanitizePromptPlainText flattens line breaks and code-wraps text that
// contains a code fence so it cannot break out of a single prompt line.
func SanitizePromptPlainText(text string) string {
	s := trimASCII(collapseLineBreaks(text))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "```") {
		return WrapInlineCode(s)
	}
	return s
}

// PromptResolveStatus says where a resolved handoff prompt came from.
type PromptResolveStatus int

const (
	PromptStatusServer PromptResolveStatus = iota
	PromptStatusLegacyCompat
	PromptStatusUnconfirmed
	PromptStatusInvalidOrMissing
)

// PromptResolveResult is the outcome of ResolvePromptFromHandoff.
type PromptResolveResult struct {
	Status PromptResolveStatus
	Text   string
}

func jsonBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

func jsonString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func jsonObject(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok && m != nil
}

func jsonNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func isConfirmed(m map[string]any, key string) bool {
	b, ok := jsonBool(m[key])
	return ok && b
}

func trimmedString(m map[string]any, key string) string {
	s, _ := jsonString(m[key])
	return trimASCII(s)
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, _ := jsonString(item)
		out = append(out, s)
	}
	return out
}

// legacyPromptInput converts a pre-handoffPrompt anchors object into the
// shared handoff.PromptInput so the island reuses handoff.FormatSemanticPrompt.
func legacyPromptInput(anchors map[string]any, isZh bool) handoff.PromptInput {
	a := &handoff.PromptAnchors{
		Confirmed:      isConfirmed(anchors, "confirmed"),
		ConversationID: trimmedString(anchors, "conversationId"),
		SessionID:      trimmedString(anchors, "sessionId"),
		Workspace:      trimmedString(anchors, "workspace"),
		Branch:         trimmedString(anchors, "branch"),
		SampledAt:      trimmedString(anchors, "sampledAt"),
		GitHeadStatus:  trimmedString(anchors, "gitHeadStatus"),
		GitHead:        trimmedString(anchors, "gitHead"),
		NextTasks:      stringList(anchors["nextTasks"]),
		ModifiedFiles:  stringList(anchors["modifiedFiles"]),
	}
	if a.GitHeadStatus == "" && a.GitHead != "" {
		a.GitHeadStatus = "commit"
	}
	if f, ok := jsonNumber(anchors["gitDirtyEntries"]); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
		n := int(math.Floor(f))
		a.GitDirtyEntries = &n
	}
	lang := "en"
	if isZh {
		lang = "zh"
	}
	return handoff.PromptInput{
		ConfirmedConversation: true,
		Lang:                  lang,
		Greeting:              handoff.GreetingPref{Mode: "none"},
		Anchors:               a,
	}
}

// serverPrompt returns the non-empty localized handoffPrompt string, if any.
func serverPrompt(snap map[string]any, isZh bool) (string, bool) {
	hp, ok := jsonObject(snap["handoffPrompt"])
	if !ok {
		return "", false
	}
	langKey := "en"
	if isZh {
		langKey = "zh"
	}
	s, ok := jsonString(hp[langKey])
	if !ok || trimASCII(s) == "" {
		return "", false
	}
	return s, true
}

// ResolvePromptFromHandoff picks the prompt to copy from a /handoff snapshot
// decoded by encoding/json. The snapshot must belong to expectedConvID and be
// confirmed. A present handoffPrompt is authoritative: when it is empty or
// malformed the result is PromptStatusInvalidOrMissing and the markdown field
// is never used. Without handoffPrompt the anchors are formatted through
// handoff.FormatSemanticPrompt.
func ResolvePromptFromHandoff(snap map[string]any, expectedConvID string, isZh bool) PromptResolveResult {
	res := PromptResolveResult{Status: PromptStatusInvalidOrMissing}
	if snap == nil {
		return res
	}
	if v, present := snap["ok"]; present {
		if b, ok := jsonBool(v); !ok || !b {
			return res
		}
	}
	if trimmedString(snap, "scope") != "conversation" {
		return res
	}
	if expectedConvID == "" || trimmedString(snap, "conversationId") != expectedConvID {
		return res
	}
	anchors, anchorsOK := jsonObject(snap["anchors"])
	if !isConfirmed(snap, "confirmedConversation") || !anchorsOK || !isConfirmed(anchors, "confirmed") {
		res.Status = PromptStatusUnconfirmed
		return res
	}
	if _, present := snap["handoffPrompt"]; present {
		text, ok := serverPrompt(snap, isZh)
		if !ok {
			return res
		}
		return PromptResolveResult{Status: PromptStatusServer, Text: text}
	}
	return PromptResolveResult{
		Status: PromptStatusLegacyCompat,
		Text:   handoff.FormatSemanticPrompt(legacyPromptInput(anchors, isZh)),
	}
}

// BuildPromptFromHandoff is the owner-agnostic variant used when no
// conversation id is known: server handoffPrompt first, then the legacy
// anchors through handoff.FormatSemanticPrompt. It returns "" when the
// snapshot is unconfirmed or carries an empty handoffPrompt.
func BuildPromptFromHandoff(snap map[string]any, isZh bool) string {
	if snap == nil {
		return ""
	}
	if v, present := snap["ok"]; present {
		if b, ok := jsonBool(v); !ok || !b {
			return ""
		}
	}
	if scope, present := snap["scope"]; present {
		if s, ok := jsonString(scope); !ok || trimASCII(s) != "conversation" {
			return ""
		}
	}
	anchors, anchorsOK := jsonObject(snap["anchors"])
	if !isConfirmed(snap, "confirmedConversation") || !anchorsOK || !isConfirmed(anchors, "confirmed") {
		return ""
	}
	if _, present := snap["handoffPrompt"]; present {
		text, _ := serverPrompt(snap, isZh)
		return text
	}
	return handoff.FormatSemanticPrompt(legacyPromptInput(anchors, isZh))
}
