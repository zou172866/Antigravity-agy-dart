package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	agydart "agy-dart"
	"agy-dart/internal/mcp"
	"agy-dart/internal/stablejson"
)

const DefaultPrefixBudgetLimitTokens = 4000

type PrefixBudgetInput struct {
	FastTools           []mcp.Tool
	ContextTools        []mcp.Tool
	RulesMarkdown       []byte
	SkillMarkdown       []byte
	ContextInstructions string
	JSON                bool
	BudgetLimitTokens   int
}

type PrefixBudgetSection struct {
	Name   string `json:"name"`
	Bytes  int    `json:"bytes"`
	Tokens int    `json:"tokens"`
}

type ConfiguredStartupBudget struct {
	RulesBytes                int `json:"rulesBytes"`
	RulesTokens               int `json:"rulesTokens"`
	SkillFrontmatterBytes     int `json:"skillFrontmatterBytes"`
	SkillFrontmatterTokens    int `json:"skillFrontmatterTokens"`
	ContextInstructionsBytes  int `json:"contextInstructionsBytes"`
	ContextInstructionsTokens int `json:"contextInstructionsTokens"`
	FastEagerBytes            int `json:"fastEagerBytes"`
	FastEagerTokens           int `json:"fastEagerTokens"`
	LazyBytes                 int `json:"lazyBytes"`
	LazyTokens                int `json:"lazyTokens"`
	EagerBytes                int `json:"eagerBytes"`
	EagerTokens               int `json:"eagerTokens"`
	LazySavingsTokens         int `json:"lazySavingsTokens"`
}

type PrefixBudgetReport struct {
	FastFingerprint    string                   `json:"fastFingerprint"`
	ContextFingerprint string                   `json:"contextFingerprint"`
	ToolsFingerprint   string                   `json:"toolsFingerprint"`
	FastSorted         bool                     `json:"fastSorted"`
	ContextSorted      bool                     `json:"contextSorted"`
	CanonicalSorted    bool                     `json:"canonicalSorted"`
	FastToolCount      int                      `json:"fastToolCount"`
	ContextToolCount   int                      `json:"contextToolCount"`
	Sections           []PrefixBudgetSection    `json:"sections"`
	TotalBytes         int                      `json:"totalBytes"`
	TotalTokens        int                      `json:"totalTokens"`
	SkillBodyBytes     int                      `json:"skillBodyBytes"`
	SkillBodyTokens    int                      `json:"skillBodyTokens"`
	ConfiguredStartup  *ConfiguredStartupBudget `json:"configuredStartup,omitempty"`
	BudgetLimitTokens  int                      `json:"budgetLimitTokens"`
	WithinBudget       bool                     `json:"withinBudget"`
}

func BuildPrefixBudget(in PrefixBudgetInput) (PrefixBudgetReport, error) {
	limit := in.BudgetLimitTokens
	if limit <= 0 {
		limit = DefaultPrefixBudgetLimitTokens
	}

	rulesMD := in.RulesMarkdown
	if rulesMD == nil {
		if data, err := fs.ReadFile(agydart.Bundle(), "rules/AGENTS.md"); err == nil {
			rulesMD = data
		}
	}
	skillMD := in.SkillMarkdown
	if skillMD == nil {
		if data, err := fs.ReadFile(agydart.Bundle(), "skills/agy-dart/SKILL.md"); err == nil {
			skillMD = data
		}
	}

	fastCanon, fastSorted, err := canonicalizeTools(in.FastTools)
	if err != nil {
		return PrefixBudgetReport{}, fmt.Errorf("canonicalize fast tools: %w", err)
	}
	fastBytes, err := stablejson.Marshal(fastCanon)
	if err != nil {
		return PrefixBudgetReport{}, fmt.Errorf("marshal fast tools: %w", err)
	}

	ctxCanon, ctxSorted, err := canonicalizeTools(in.ContextTools)
	if err != nil {
		return PrefixBudgetReport{}, fmt.Errorf("canonicalize context tools: %w", err)
	}
	ctxBytes, err := stablejson.Marshal(ctxCanon)
	if err != nil {
		return PrefixBudgetReport{}, fmt.Errorf("marshal context tools: %w", err)
	}

	allCanon := stablejson.Ordered{
		{Key: "fast", Value: fastCanon},
		{Key: "context", Value: ctxCanon},
	}
	allBytes, err := stablejson.Marshal(allCanon)
	if err != nil {
		return PrefixBudgetReport{}, fmt.Errorf("marshal combined tools: %w", err)
	}

	fastLen := len(fastBytes)
	if len(in.FastTools) == 0 {
		fastLen = 0
	}
	ctxLen := len(ctxBytes)
	if len(in.ContextTools) == 0 {
		ctxLen = 0
	}

	skillFM, skillBody, _ := splitSkillFrontmatter(string(skillMD))
	rulesLen := len(rulesMD)
	skillFMLen := len(skillFM)
	skillBodyLen := len(skillBody)
	ctxInstLen := len(in.ContextInstructions)

	fastTokens := estimateTokens(fastLen)
	ctxTokens := estimateTokens(ctxLen)
	rulesTokens := estimateTokens(rulesLen)
	skillFMTokens := estimateTokens(skillFMLen)
	skillBodyTokens := estimateTokens(skillBodyLen)
	ctxInstTokens := estimateTokens(ctxInstLen)

	sections := []PrefixBudgetSection{
		{Name: "fastTools", Bytes: fastLen, Tokens: fastTokens},
		{Name: "contextTools", Bytes: ctxLen, Tokens: ctxTokens},
		{Name: "rulesMarkdown", Bytes: rulesLen, Tokens: rulesTokens},
		{Name: "skillFrontmatter", Bytes: skillFMLen, Tokens: skillFMTokens},
		{Name: "skillMarkdown", Bytes: len(skillMD), Tokens: estimateTokens(len(skillMD))},
		{Name: "contextInstructions", Bytes: ctxInstLen, Tokens: ctxInstTokens},
	}

	// Mode totals intentionally sum per-section ASCII byte-only ceil(bytes/4) counts to stay
	// aligned with store.Default*StandingTaxTokens (may exceed ceil(totalBytes/4) by 1 token).
	lazyBytes := rulesLen + skillFMLen + ctxInstLen
	lazyTokens := rulesTokens + skillFMTokens + ctxInstTokens
	fastEagerBytes := lazyBytes + fastLen
	fastEagerTokens := lazyTokens + fastTokens
	eagerBytes := fastEagerBytes + ctxLen
	eagerTokens := fastEagerTokens + ctxTokens

	startup := &ConfiguredStartupBudget{
		RulesBytes:                rulesLen,
		RulesTokens:               rulesTokens,
		SkillFrontmatterBytes:     skillFMLen,
		SkillFrontmatterTokens:    skillFMTokens,
		ContextInstructionsBytes:  ctxInstLen,
		ContextInstructionsTokens: ctxInstTokens,
		FastEagerBytes:            fastEagerBytes,
		FastEagerTokens:           fastEagerTokens,
		LazyBytes:                 lazyBytes,
		LazyTokens:                lazyTokens,
		EagerBytes:                eagerBytes,
		EagerTokens:               eagerTokens,
		LazySavingsTokens:         fastEagerTokens - lazyTokens,
	}

	return PrefixBudgetReport{
		FastFingerprint:    stablejson.SHA256Hex(fastBytes),
		ContextFingerprint: stablejson.SHA256Hex(ctxBytes),
		ToolsFingerprint:   stablejson.SHA256Hex(allBytes),
		FastSorted:         fastSorted,
		ContextSorted:      ctxSorted,
		CanonicalSorted:    fastSorted && ctxSorted,
		FastToolCount:      len(in.FastTools),
		ContextToolCount:   len(in.ContextTools),
		Sections:           sections,
		TotalBytes:         eagerBytes,
		TotalTokens:        eagerTokens,
		SkillBodyBytes:     skillBodyLen,
		SkillBodyTokens:    skillBodyTokens,
		ConfiguredStartup:  startup,
		BudgetLimitTokens:  limit,
		WithinBudget:       eagerTokens <= limit,
	}, nil
}

func RunPrefixBudget(in PrefixBudgetInput) (string, error) {
	rep, err := BuildPrefixBudget(in)
	if err != nil {
		return "", err
	}
	if in.JSON {
		return formatJSON(rep)
	}
	return formatPrefixBudgetMarkdown(rep), nil
}

func canonicalizeTools(tools []mcp.Tool) ([]stablejson.Ordered, bool, error) {
	sorted := true
	out := make([]stablejson.Ordered, 0, len(tools))
	for i, t := range tools {
		if i > 0 && tools[i-1].Name > t.Name {
			sorted = false
		}
		fields := stablejson.Ordered{
			{Key: "name", Value: t.Name},
		}
		if t.Description != "" {
			fields = append(fields, stablejson.Field{Key: "description", Value: t.Description})
		}
		rawSchema := t.Schema.Compact
		if len(bytes.TrimSpace(rawSchema)) == 0 {
			rawSchema = t.Schema.Full
		}
		if len(bytes.TrimSpace(rawSchema)) > 0 {
			v, err := decodeJSONValue(rawSchema)
			if err != nil {
				return nil, false, fmt.Errorf("tool %q schema: %w", t.Name, err)
			}
			fields = append(fields, stablejson.Field{Key: "inputSchema", Value: v})
		}
		out = append(out, fields)
	}
	return out, sorted, nil
}

func decodeJSONValue(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func estimateTokens(n int) int {
	if n <= 0 {
		return 0
	}
	return (n + 3) / 4
}

func isCJKCodePoint(r rune) bool {
	return (r >= 0x2E80 && r <= 0x9FFF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE30 && r <= 0xFE4F) ||
		(r >= 0xFF00 && r <= 0xFFEF) ||
		(r >= 0x20000 && r <= 0x2FA1F)
}

// EstimateTokensText estimates token count using quarter-token codepoint weighting:
// ASCII <=0x7F (+1), CJK/Kana/Hangul/Fullwidth (+5), astral >0xFFFF (+6), other BMP (+4).
func EstimateTokensText(s string) int {
	if s == "" {
		return 0
	}
	q := 0
	for _, r := range s {
		switch {
		case r <= 0x7F:
			q++
		case isCJKCodePoint(r):
			q += 5
		case r > 0xFFFF:
			q += 6
		default:
			q += 4
		}
	}
	return (q + 3) / 4
}

func formatPrefixBudgetMarkdown(rep PrefixBudgetReport) string {
	status := "PASS"
	if !rep.WithinBudget {
		status = "OVER_BUDGET"
	}
	var b strings.Builder
	b.WriteString("# agy-dart Prefix Budget\n\n")
	fmt.Fprintf(&b, "- **Status**: %s (%d / %d tokens)\n", status, rep.TotalTokens, rep.BudgetLimitTokens)
	fmt.Fprintf(&b, "- **Tools Fingerprint**: `%s`\n", rep.ToolsFingerprint)
	fmt.Fprintf(&b, "- **Fast Fingerprint**: `%s` (%d tools, sorted=%t)\n", rep.FastFingerprint, rep.FastToolCount, rep.FastSorted)
	fmt.Fprintf(&b, "- **Context Fingerprint**: `%s` (%d tools, sorted=%t)\n", rep.ContextFingerprint, rep.ContextToolCount, rep.ContextSorted)
	fmt.Fprintf(&b, "- **Canonical Sorted**: %t\n\n", rep.CanonicalSorted)

	b.WriteString("| Section | Bytes | Est. Tokens |\n")
	b.WriteString("| :--- | ---: | ---: |\n")
	for _, s := range rep.Sections {
		fmt.Fprintf(&b, "| %s | %d | %d |\n", s.Name, s.Bytes, s.Tokens)
	}
	fmt.Fprintf(&b, "| **Total (Turn-0 upper bound)** | **%d** | **%d** |\n", rep.TotalBytes, rep.TotalTokens)
	if rep.SkillBodyBytes > 0 {
		fmt.Fprintf(&b, "\n> On-demand `SKILL.md` body (%d B / %d tok) is excluded from Turn-0 Total; only `skillFrontmatter` is counted as standing tax.\n", rep.SkillBodyBytes, rep.SkillBodyTokens)
	}
	if cs := rep.ConfiguredStartup; cs != nil {
		b.WriteString("\n## Configured Startup Standing Tax (fast-eager vs lazy vs eager)\n\n")
		b.WriteString("| Mode | Bytes | Est. Tokens | Notes |\n")
		b.WriteString("| :--- | ---: | ---: | :--- |\n")
		fmt.Fprintf(&b, "| lazy | %d | %d | rules + skillFrontmatter + contextInstructions (saves %d tok vs fast-eager) |\n", cs.LazyBytes, cs.LazyTokens, cs.LazySavingsTokens)
		fmt.Fprintf(&b, "| fast-eager | %d | %d | lazy + fastTools |\n", cs.FastEagerBytes, cs.FastEagerTokens)
		fmt.Fprintf(&b, "| eager | %d | %d | fast-eager + contextTools (Turn-0 upper bound) |\n", cs.EagerBytes, cs.EagerTokens)
		b.WriteString("\n> Mode token totals sum per-section ASCII `ceil(bytes/4)` ceilings (aligned with `store.Default*StandingTaxTokens`), so they can exceed `ceil(totalBytes/4)` by 1 token; `audit cache` uses CJK-weighted `EstimateTokensText` separately and excludes MCP tool schemas.\n")
	}
	return b.String()
}

func formatJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return buf.String(), nil
}
