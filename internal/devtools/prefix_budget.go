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

type PrefixBudgetReport struct {
	FastFingerprint    string                `json:"fastFingerprint"`
	ContextFingerprint string                `json:"contextFingerprint"`
	ToolsFingerprint   string                `json:"toolsFingerprint"`
	FastSorted         bool                  `json:"fastSorted"`
	ContextSorted      bool                  `json:"contextSorted"`
	CanonicalSorted    bool                  `json:"canonicalSorted"`
	FastToolCount      int                   `json:"fastToolCount"`
	ContextToolCount   int                   `json:"contextToolCount"`
	Sections           []PrefixBudgetSection `json:"sections"`
	TotalBytes         int                   `json:"totalBytes"`
	TotalTokens        int                   `json:"totalTokens"`
	BudgetLimitTokens  int                   `json:"budgetLimitTokens"`
	WithinBudget       bool                  `json:"withinBudget"`
}

// BuildPrefixBudget computes Turn-0 prefix sizes, token estimates, and deterministic
// SHA-256 tool schema fingerprints.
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

	sections := []PrefixBudgetSection{
		{Name: "fastTools", Bytes: fastLen, Tokens: estimateTokens(fastLen)},
		{Name: "contextTools", Bytes: ctxLen, Tokens: estimateTokens(ctxLen)},
		{Name: "rulesMarkdown", Bytes: len(rulesMD), Tokens: estimateTokens(len(rulesMD))},
		{Name: "skillMarkdown", Bytes: len(skillMD), Tokens: estimateTokens(len(skillMD))},
		{Name: "contextInstructions", Bytes: len(in.ContextInstructions), Tokens: estimateTokens(len(in.ContextInstructions))},
	}

	totalBytes := 0
	totalTokens := 0
	for _, s := range sections {
		totalBytes += s.Bytes
		totalTokens += s.Tokens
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
		TotalBytes:         totalBytes,
		TotalTokens:        totalTokens,
		BudgetLimitTokens:  limit,
		WithinBudget:       totalTokens <= limit,
	}, nil
}

// RunPrefixBudget formats the Turn-0 prefix budget report as JSON or Markdown.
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
			{Key: "description", Value: t.Description},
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
		if len(bytes.TrimSpace(t.Schema.Annotations)) > 0 {
			v, err := decodeJSONValue(t.Schema.Annotations)
			if err != nil {
				return nil, false, fmt.Errorf("tool %q annotations: %w", t.Name, err)
			}
			fields = append(fields, stablejson.Field{Key: "annotations", Value: v})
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
	fmt.Fprintf(&b, "| **Total** | **%d** | **%d** |\n", rep.TotalBytes, rep.TotalTokens)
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
