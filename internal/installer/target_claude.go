package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	agydart "agy-dart"
	"agy-dart/internal/pathutil"
)

type claudeTarget struct{}

func (claudeTarget) Name() TargetName { return TargetClaude }

func (claudeTarget) Detect(l Layout) bool {
	for _, p := range []string{".claude", ".claude.json"} {
		if _, err := os.Stat(filepath.Join(string(l.Home), p)); err == nil {
			return true
		}
	}
	return false
}

func (claudeTarget) Precondition(l Layout, _ Options, readFile func(pathutil.Abs) ([]byte, error)) error {
	if readFile == nil {
		readFile = readFileSafe
	}
	for _, rel := range []string{".claude.json", filepath.Join(".claude", "settings.json")} {
		p := pathutil.Abs(filepath.Join(string(l.Home), rel))
		raw, err := readFile(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return fmt.Errorf("expected a JSON configuration object in %s", p)
		}
	}
	return nil
}

func claudeRuntimeBin(l Layout) string {
	if l.Bin != "" {
		return string(l.Bin)
	}
	return filepath.Join(string(l.Runtime), "bin", binaryFileName())
}

func claudeHookEntries(binStr string) []JSONEntry {
	settingsPath := pathutil.Abs(filepath.Join(string(binStr)))
	_ = settingsPath
	return nil
}

func (claudeTarget) Desired(l Layout, o Options) []Artifact {
	binPath := pathutil.Abs(claudeRuntimeBin(l))
	binStr := string(binPath)

	claudeJSON := pathutil.Abs(filepath.Join(string(l.Home), ".claude.json"))
	settingsJSON := pathutil.Abs(filepath.Join(string(l.Home), ".claude", "settings.json"))

	hookItem := func(matcher, event string) map[string]any {
		return map[string]any{
			"matcher": matcher,
			"hooks": []map[string]any{
				{
					"type":    "command",
					"command": hookCommandString(binStr, event),
				},
			},
		}
	}

	return []Artifact{
		Binary{Dst: binPath, SrcPath: o.SourceBinary},
		JSONEntry{
			Path:    claudeJSON,
			Pointer: []string{"mcpServers"},
			Value: map[string]any{
				"agy-dart_fast": map[string]any{
					"command": binStr,
					"args":    []string{"mcp", "fast"},
				},
				"agy-dart_context": map[string]any{
					"command": binStr,
					"args":    []string{"mcp", "context"},
				},
			},
		},
		JSONEntry{
			Path:       settingsJSON,
			Pointer:    []string{"hooks", "PreToolUse"},
			IsArray:    true,
			ArrayItems: []any{hookItem("Read|Bash", "pre-tool-use")},
		},
		JSONEntry{
			Path:       settingsJSON,
			Pointer:    []string{"hooks", "PostToolUse"},
			IsArray:    true,
			ArrayItems: []any{hookItem("Read", "post-tool-use")},
		},
		JSONEntry{
			Path:       settingsJSON,
			Pointer:    []string{"hooks", "PostToolUseFailure"},
			IsArray:    true,
			ArrayItems: []any{hookItem("Read", "post-tool-use")},
		},
		Tree{
			Dst:       pathutil.Abs(filepath.Join(string(l.Home), ".claude", "skills", "agy-dart")),
			Src:       agydart.Bundle(),
			SrcPrefix: "skills/agy-dart",
		},
	}
}
