package identity

import (
	"strings"
	"testing"
)

func TestConvIDIsDefaultOrEmpty(t *testing.T) {
	cases := []struct {
		id   ConvID
		want bool
	}{
		{"", true},
		{"   ", true},
		{"default", true},
		{"DEFAULT", true},
		{"conv-123", false},
	}
	for _, tc := range cases {
		if got := tc.id.IsDefaultOrEmpty(); got != tc.want {
			t.Errorf("ConvID(%q).IsDefaultOrEmpty() = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestSanitizeConvID(t *testing.T) {
	cases := []struct {
		raw  string
		want ConvID
	}{
		{"", ""},
		{"default", ""},
		{"ALL", ""},
		{"lifetime", ""},
		{"app", ""},
		{".", ""},
		{"..", ""},
		{"a..b", ""},
		{"bad/id", ""},
		{"bad id", ""},
		{strings.Repeat("a", 129), ""},
		{"  abc-123_XYZ.1  ", "abc-123_XYZ.1"},
	}
	for _, tc := range cases {
		if got := SanitizeConvID(tc.raw); got != tc.want {
			t.Errorf("SanitizeConvID(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestAnonymousSession(t *testing.T) {
	got := AnonymousSession("/tmp/demo-ws")
	want := SessionID("workspace:847e8a946275bc81f2d00b6452c7a91b220124014f823bafac94cfe303af19ae")
	if got != want {
		t.Fatalf("AnonymousSession(/tmp/demo-ws) = %q, want %q", got, want)
	}
	if other := AnonymousSession("/tmp/other-ws"); other == got {
		t.Fatalf("distinct workspaces produced identical AnonymousSession %q", got)
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		name     string
		raw      map[string]any
		env      func(*Bag)
		wantRole Role
		wantDir  ConvID
		wantRoot ConvID
		wantPar  ConvID
		wantAnon bool
	}{
		{
			name:     "primary conversation",
			raw:      map[string]any{"conversationId": "conv-1"},
			wantRole: Primary,
			wantDir:  "conv-1",
			wantRoot: "conv-1",
		},
		{
			name: "battle mode branch without parent is human-owned BattleBranch",
			raw: map[string]any{
				"conversationId":     "branch-2",
				"rootConversationId": "root-1",
				"isBattleMode":       true,
			},
			wantRole: BattleBranch,
			wantDir:  "branch-2",
			wantRoot: "root-1",
		},
		{
			name: "battle mode branch with explicit parent is Subagent",
			raw: map[string]any{
				"conversationId":       "worker-3",
				"rootConversationId":   "root-1",
				"parentConversationId": "branch-2",
				"is_battle_mode":       "true",
			},
			wantRole: Subagent,
			wantDir:  "worker-3",
			wantRoot: "root-1",
			wantPar:  "branch-2",
		},
		{
			name: "non-battle root mismatch is Subagent",
			raw: map[string]any{
				"conversation_id":      "child-1",
				"root_conversation_id": "root-1",
			},
			wantRole: Subagent,
			wantDir:  "child-1",
			wantRoot: "root-1",
		},
		{
			name: "nested metadata nestingDepth > 0",
			raw: map[string]any{
				"conversationId": "conv-depth",
				"metadata":       map[string]any{"nesting_depth": 1},
			},
			wantRole: Subagent,
			wantDir:  "conv-depth",
			wantRoot: "conv-depth",
		},
		{
			name: "nested common workerName and primary agentRole",
			raw: map[string]any{
				"conversationId": "conv-worker",
				"common":         map[string]any{"workerName": "verifier-1"},
			},
			wantRole: Subagent,
			wantDir:  "conv-worker",
			wantRoot: "conv-worker",
		},
		{
			name: "primary host agent name is not subagent",
			raw: map[string]any{
				"conversationId": "conv-main",
				"agentName":      "Antigravity",
				"role":           "coordinator",
			},
			wantRole: Primary,
			wantDir:  "conv-main",
			wantRoot: "conv-main",
		},
		{
			name: "subagent role in metadata",
			raw: map[string]any{
				"conversationId": "conv-rev",
				"metadata":       map[string]any{"agentRole": "reviewer"},
			},
			wantRole: Subagent,
			wantDir:  "conv-rev",
			wantRoot: "conv-rev",
		},
		{
			name: "swarm coordinator is primary, swarm worker is subagent",
			raw: map[string]any{
				"conversationId": "conv-coord",
				"swarm":          map[string]any{"role": "coordinator", "name": "coordinator"},
			},
			wantRole: Primary,
			wantDir:  "conv-coord",
			wantRoot: "conv-coord",
		},
		{
			name: "anonymous workspace session",
			raw: map[string]any{
				"sessionId": "workspace:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			},
			wantRole: Primary,
			wantAnon: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := ExtractBag(tc.raw)
			if tc.env != nil {
				tc.env(&b)
			}
			got := Classify(b)
			if got.Role != tc.wantRole {
				t.Errorf("Role = %v, want %v", got.Role, tc.wantRole)
			}
			if got.Direct != tc.wantDir {
				t.Errorf("Direct = %q, want %q", got.Direct, tc.wantDir)
			}
			if got.Root != tc.wantRoot {
				t.Errorf("Root = %q, want %q", got.Root, tc.wantRoot)
			}
			if got.Parent != tc.wantPar {
				t.Errorf("Parent = %q, want %q", got.Parent, tc.wantPar)
			}
			if got.Anonymous != tc.wantAnon {
				t.Errorf("Anonymous = %v, want %v", got.Anonymous, tc.wantAnon)
			}
		})
	}
}
