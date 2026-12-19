package fasttools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/fasttools"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
)

func (c *pipeClient) callToolNoMeta(name string, args any) (text string, isError bool, wireBytes int) {
	c.t.Helper()
	raw, n := c.call("tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if n > utf8cap.MaxWireBytes {
		c.t.Fatalf("wire frame for %s exceeded %d bytes: got %d", name, utf8cap.MaxWireBytes, n)
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal tool response: %v\nraw: %s", err, string(raw))
	}
	if resp.Error != nil {
		c.t.Fatalf("unexpected JSON-RPC error for %s: %d %s", name, resp.Error.Code, resp.Error.Message)
	}
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.IsError, n
}

func TestReview4RunChecksTwoFailuresAndEnvSessionID(t *testing.T) {
	for _, mode := range []string{"compact", "full"} {
		t.Run(mode, func(t *testing.T) {
			convID := "conv-r4-fast-" + mode
			t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", "")
			t.Setenv("ANTIGRAVITY_PARENT_CONVERSATION_ID", "")
			t.Setenv("CONVERSATION_ID", "")
			t.Setenv("ANTIGRAVITY_CONVERSATION_ID", convID)

			wsDir := t.TempDir()
			dbDir := t.TempDir()
			storeFn := openTestStore(t, dbDir)

			if err := os.WriteFile(filepath.Join(wsDir, "alpha.cjs"), []byte("console.error('Error: APRICOT_731'); process.exitCode = 7;\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(wsDir, "beta.cjs"), []byte("console.error('Error: BERRY_842'); process.exitCode = 9;\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			pc := startTestMCP(t, mcp.Compact, fasttools.Deps{Store: storeFn})
			txt, isErr, _ := pc.callToolNoMeta("run_checks", map[string]any{
				"cwd":        wsDir,
				"outputMode": mode,
				"failFast":   false,
				"commands": []any{
					map[string]any{"name": "A", "command": "node alpha.cjs"},
					map[string]any{"name": "B", "command": "node beta.cjs"},
				},
			})
			if isErr || !strings.Contains(txt, "APRICOT_731") || !strings.Contains(txt, "BERRY_842") {
				t.Fatalf("unexpected run_checks output (isErr=%v):\n%s", isErr, txt)
			}

			db, _ := storeFn()
			cp, err := db.Checkpoint(identity.SessionID(convID))
			if err != nil {
				t.Fatalf("Checkpoint: %v", err)
			}
			if cp.LastTest == nil {
				t.Fatalf("expected LastTest written under env session ID %q, got nil", convID)
			}
			if cp.LastTest.OK || cp.LastTest.Outcome != "fail" || cp.LastTest.RuleID != "run_checks" {
				t.Fatalf("unexpected LastTest: %+v", cp.LastTest)
			}
			if cp.LastTest.UnresolvedCount != 2 || len(cp.LastTest.UnresolvedFailures) != 2 {
				t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest)
			}
			fA, fB := cp.LastTest.UnresolvedFailures[0], cp.LastTest.UnresolvedFailures[1]
			if fA.Name != "A" || fA.Command != "node alpha.cjs" || fA.ExitCode == nil || *fA.ExitCode != 7 || !strings.Contains(fA.FailureExcerpt, "APRICOT_731") {
				t.Fatalf("unexpected failure A: %+v", fA)
			}
			if fB.Name != "B" || fB.Command != "node beta.cjs" || fB.ExitCode == nil || *fB.ExitCode != 9 || !strings.Contains(fB.FailureExcerpt, "BERRY_842") {
				t.Fatalf("unexpected failure B: %+v", fB)
			}
		})
	}
}
