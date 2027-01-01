package sidecar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/store"
)

func TestHandleHandoffContractAndSecurity(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	convID := identity.ConvID("conv-handoff-contract-1")
	wsDir := t.TempDir()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
		Cwd:       wsDir,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyUIAppearance(), store.UIAppearance{
		Theme:           "light",
		Palette:         "macaron",
		Lang:            "zh",
		HandoffGreeting: "partner",
	}); err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	passedFalse := false
	if _, err := db.Q.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Name:           "unit-test",
		Command:        "go test ./internal/sidecar",
		ExitCode:       &exitCode,
		Passed:         &passedFalse,
		Summary:        "FAIL TestHandleHandoff",
		FailureExcerpt: "FAIL TestHandleHandoff\nextra detail",
	}); err != nil {
		t.Fatal(err)
	}

	post := func(body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(body))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode (%s): %v (%s)", body, err, rec.Body.String())
		}
		return rec.Code, out
	}

	code, promptResp := post(`{"scope":"conversation","conversationId":"conv-handoff-contract-1","conversationConfirmed":true,"mode":"agent","includeHandoffPrompt":true}`)
	if code != http.StatusOK {
		t.Fatalf("prompt payload HTTP %d: %v", code, promptResp)
	}
	if promptResp["scope"] != "conversation" || promptResp["conversationId"] != string(convID) {
		t.Fatalf("unexpected scope/conversationId: %v", promptResp)
	}
	if promptResp["confirmedConversation"] != true || promptResp["secretRedactionEnabled"] != true {
		t.Fatalf("expected confirmedConversation=true and secretRedactionEnabled=true: %v", promptResp)
	}
	if sampled, _ := promptResp["sampledAt"].(string); sampled == "" {
		t.Fatalf("expected non-empty sampledAt: %v", promptResp)
	}
	anchors, ok := promptResp["anchors"].(map[string]any)
	if !ok || anchors["confirmed"] != true || anchors["conversationId"] != string(convID) {
		t.Fatalf("unexpected anchors: %v", promptResp["anchors"])
	}
	if _, ok := anchors["failingChecks"].([]any); !ok {
		t.Fatalf("expected failingChecks in anchors: %v", anchors)
	}
	hp, ok := promptResp["handoffPrompt"].(map[string]any)
	if !ok {
		t.Fatalf("missing handoffPrompt: %v", promptResp)
	}
	zhPrompt, _ := hp["zh"].(string)
	enPrompt, _ := hp["en"].(string)
	if !strings.Contains(zhPrompt, "伙伴") || !strings.Contains(enPrompt, "Partner") {
		t.Fatalf("expected stored partner greeting in handoffPrompt, got zh=%q en=%q", zhPrompt, enPrompt)
	}

	code, fullResp := post(`{"scope":"conversation","conversationId":"conv-handoff-contract-1","conversationConfirmed":true,"mode":"full"}`)
	if code != http.StatusOK {
		t.Fatalf("full payload HTTP %d: %v", code, fullResp)
	}
	md, _ := fullResp["markdown"].(string)
	if md == "" || int(fullResp["bytes"].(float64)) != len(md) {
		t.Fatalf("markdown/bytes mismatch: bytes=%v len=%d", fullResp["bytes"], len(md))
	}
	if _, hasPrompt := fullResp["handoffPrompt"]; hasPrompt {
		t.Fatalf("mode=full must not emit handoffPrompt")
	}
	cc, ok := fullResp["compactCommand"].(map[string]any)
	if !ok || cc["zh"] == "" || cc["en"] == "" {
		t.Fatalf("expected compactCommand {zh,en}, got %v", fullResp["compactCommand"])
	}

	code, compactResp := post(`{"scope":"conversation","conversationId":"conv-handoff-contract-1","conversationConfirmed":true,"mode":"agent"}`)
	if code != http.StatusOK {
		t.Fatalf("compact payload HTTP %d: %v", code, compactResp)
	}
	if _, hasPrompt := compactResp["handoffPrompt"]; hasPrompt {
		t.Fatalf("omitted includeHandoffPrompt must not emit handoffPrompt")
	}
	ccAgent, ok := compactResp["compactCommand"].(map[string]any)
	if !ok {
		t.Fatalf("missing compactCommand in agent mode: %v", compactResp)
	}
	if !strings.Contains(ccAgent["en"].(string), "go test ./internal/sidecar") {
		t.Fatalf("expected failing check in compactCommand.en, got %q", ccAgent["en"])
	}

	for _, body := range []string{
		`{"scope":"conversation","conversationId":"__unbound__","conversationConfirmed":true,"mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"conversation","conversationId":"default","mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"conversation","conversationId":"../escape","conversationConfirmed":true,"mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"conversation","conversationId":"conv-handoff-contract-1","conversationConfirmed":false,"mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"app","conversationId":"conv-handoff-contract-1","conversationConfirmed":true,"mode":"agent","includeHandoffPrompt":true}`,
	} {
		code, resp := post(body)
		if code != http.StatusOK {
			t.Fatalf("body=%s HTTP %d: %v", body, code, resp)
		}
		if resp["confirmedConversation"] != false {
			t.Fatalf("body=%s expected confirmedConversation=false, got %v", body, resp["confirmedConversation"])
		}
		anc := resp["anchors"].(map[string]any)
		if anc["confirmed"] != false {
			t.Fatalf("body=%s expected anchors.confirmed=false, got %v", body, anc)
		}
		if _, leaked := anc["workspace"]; leaked {
			t.Fatalf("body=%s leaked workspace in unconfirmed anchors: %v", body, anc)
		}
		if _, leaked := anc["failingChecks"]; leaked {
			t.Fatalf("body=%s leaked failingChecks in unconfirmed anchors: %v", body, anc)
		}
		if md, _ := resp["markdown"].(string); strings.Contains(md, "FAIL TestHandleHandoff") {
			t.Fatalf("body=%s leaked conversation verification failure into unconfirmed/aggregate markdown: %q", body, md)
		}
		if cc, ok := resp["compactCommand"].(map[string]any); ok {
			if zh, _ := cc["zh"].(string); strings.Contains(zh, "FAIL TestHandleHandoff") || strings.Contains(zh, "go test ./internal/sidecar") {
				t.Fatalf("body=%s leaked conversation verification into compactCommand.zh: %q", body, zh)
			}
			if en, _ := cc["en"].(string); strings.Contains(en, "FAIL TestHandleHandoff") || strings.Contains(en, "go test ./internal/sidecar") {
				t.Fatalf("body=%s leaked conversation verification into compactCommand.en: %q", body, en)
			}
		}
		hp := resp["handoffPrompt"].(map[string]any)
		if hp["zh"] != "" || hp["en"] != "" {
			t.Fatalf("body=%s expected empty handoffPrompt, got %v", body, hp)
		}
	}

	for _, body := range []string{
		`{"conversationConfirmed":123}`,
		`{"conversationConfirmed":"maybe"}`,
		`{"confirmed":[]}`,
		`{"includeHandoffPrompt":{"bad":true}}`,
		`{"fromSidecarHost":"nope"}`,
		`{"includeSafety":42}`,
		`{"forCopy":"maybe"}`,
		`{"forCopy":123}`,
	} {
		code, _ := post(body)
		if code != http.StatusBadRequest {
			t.Fatalf("body=%s: got HTTP %d, want 400", body, code)
		}
	}

	code, forCopyResp := post(`{"scope":"conversation","conversationId":"conv-handoff-contract-1","conversationConfirmed":true,"mode":"agent","forCopy":true}`)
	if code != http.StatusOK || forCopyResp["ok"] != true {
		t.Fatalf("forCopy=true HTTP %d: %v", code, forCopyResp)
	}

	sparse := handoff.Brief{SessionID: "s"}
	if got := buildCompactCommand(sparse, true, "en"); !strings.HasPrefix(got, "/compact Preserve current task goal") {
		t.Fatalf("sparse compactCommand.en = %q", got)
	}
	big := handoff.Brief{
		OpenTasks: []string{strings.Repeat("甲", 300), strings.Repeat("乙", 300), strings.Repeat("丙", 300)},
	}
	gotBig := buildCompactCommand(big, true, "zh")
	if len([]rune(gotBig)) > compactCommandMaxRunes {
		t.Fatalf("compactCommand exceeded %d runes: got %d", compactCommandMaxRunes, len([]rune(gotBig)))
	}
}

func TestHandoffPreviewCopies(t *testing.T) {
	brief := handoff.Brief{
		SessionID:       "preview",
		Workspace:       "/repo",
		UserConstraints: []string{"private_constraint_do_not_copy"},
		OpenTasks:       []string{"one", "two", "three", "four", "five"},
		Checkpoint:      store.SessionCheckpoint{LastTest: &store.VerificationSlot{Command: "node bad.cjs", Summary: "ERR_731"}, ModifiedFiles: []string{strings.Repeat("长", 70), strings.Repeat("二", 70), strings.Repeat("三", 70), strings.Repeat("四", 70), strings.Repeat("五", 70), strings.Repeat("六", 70)}},
	}
	anchors := buildHandoffAnchors(brief, true, "preview", "preview", "")
	for _, lang := range []string{"zh", "en"} {
		compact := buildCompactCommand(brief, true, lang)
		prompt := handoff.FormatSemanticPrompt(handoff.PromptInput{ConfirmedConversation: true, Lang: lang, Anchors: anchors})
		for _, copied := range []string{compact, prompt} {
			if !strings.Contains(copied, "ctx_resume") || !strings.Contains(copied, "task.md") || strings.Contains(copied, "private_constraint_do_not_copy") || !strings.Contains(copied, "ERR_731") {
				t.Errorf("missing preview guard or failure: %s", copied)
			}
		}
		if len([]rune(compact)) > compactCommandMaxRunes || strings.Contains(buildCompactCommand(brief, false, lang), "ERR_731") {
			t.Error("budget or unconfirmed conversation")
		}
	}
}

func TestHandoffAnchorsAndCompactPreservePassWithUnresolvedFailures(t *testing.T) {
	exit0, exit7, exit2 := 0, 7, 2
	secret := "sk-ant-api03-123456789012345678901234567890"

	t.Run("passing latest test and build with explicit unresolved failures", func(t *testing.T) {
		brief := handoff.Brief{
			SessionID: "sess-item2",
			Workspace: "/repo",
			Branch:    "fix/b4",
			Checkpoint: store.SessionCheckpoint{
				LastTest: &store.VerificationSlot{
					OK:              true,
					Outcome:         "pass",
					ExitCode:        &exit0,
					Command:         "node good.cjs",
					UnresolvedCount: 1,
					UnresolvedFailures: []store.UnresolvedFailure{
						{
							Command:        "node bad.cjs",
							FailureExcerpt: "ERR_731\nstack line",
							ExitCode:       &exit7,
							SourceID:       "src-bad-1",
						},
					},
				},
				LastBuild: &store.VerificationSlot{
					OK:              true,
					Outcome:         "pass",
					ExitCode:        &exit0,
					Command:         "go build ./ok",
					UnresolvedCount: 2,
					UnresolvedFailures: []store.UnresolvedFailure{
						{
							Kind:           "build",
							Command:        "go build ./broken",
							FailureExcerpt: "undefined: Widget",
							ExitCode:       &exit2,
						},
					},
				},
			},
		}

		anchors := buildHandoffAnchors(brief, true, "conv-item2", identity.SessionID("sess-item2"), "2026-12-26T09:00:00Z")
		if len(anchors.PassingChecks) != 2 {
			t.Fatalf("expected 2 passing checks (test+build), got %+v", anchors.PassingChecks)
		}
		if anchors.PassingChecks[0].Command != "node good.cjs" || anchors.PassingChecks[1].Command != "go build ./ok" {
			t.Fatalf("unexpected passing checks: %+v", anchors.PassingChecks)
		}
		if len(anchors.FailingChecks) != 2 {
			t.Fatalf("expected 2 failing checks, got %+v", anchors.FailingChecks)
		}
		if anchors.FailingChecks[0].Command != "node bad.cjs" ||
			anchors.FailingChecks[0].SourceID != "src-bad-1" ||
			!strings.Contains(anchors.FailingChecks[0].FirstErrorLine, "ERR_731") ||
			!strings.Contains(anchors.FailingChecks[0].FirstErrorLine, "1 unresolved") {
			t.Fatalf("unexpected test failing check: %+v", anchors.FailingChecks[0])
		}
		if anchors.FailingChecks[1].Kind != "build" ||
			anchors.FailingChecks[1].Command != "go build ./broken" ||
			!strings.Contains(anchors.FailingChecks[1].FirstErrorLine, "2 unresolved") ||
			!strings.Contains(anchors.FailingChecks[1].FirstErrorLine, "+1 more unresolved; recover via ctx_resume") {
			t.Fatalf("unexpected build failing check: %+v", anchors.FailingChecks[1])
		}

		for _, lang := range []string{"en", "zh"} {
			prompt := handoff.FormatSemanticPrompt(handoff.PromptInput{
				ConfirmedConversation: true,
				Lang:                  lang,
				Anchors:               anchors,
			})
			if !strings.Contains(prompt, "`node good.cjs`") || !strings.Contains(prompt, "`node bad.cjs`") || !strings.Contains(prompt, "ERR_731") {
				t.Fatalf("lang=%s prompt missing pass/fail details: %s", lang, prompt)
			}
			if strings.Contains(prompt, "Test FAIL — `node good.cjs`") || strings.Contains(prompt, "测试失败 — `node good.cjs`") {
				t.Fatalf("lang=%s prompt mislabeled passing check as failing: %s", lang, prompt)
			}
		}

		enCompact := buildCompactCommand(brief, true, "en")
		if !strings.Contains(enCompact, "Latest pass: node good.cjs | go build ./ok") {
			t.Fatalf("compact.en missing latest pass: %q", enCompact)
		}
		if !strings.Contains(enCompact, "Failing: 1 unresolved (node bad.cjs: ERR_731) | 2 unresolved (go build ./broken: undefined: Widget; +1 more)") {
			t.Fatalf("compact.en missing unresolved details: %q", enCompact)
		}
		if strings.Contains(enCompact, "Failing: node good.cjs") {
			t.Fatalf("compact.en mislabeled passing command as failing: %q", enCompact)
		}

		zhCompact := buildCompactCommand(brief, true, "zh")
		if !strings.Contains(zhCompact, "最近通过：node good.cjs；go build ./ok") {
			t.Fatalf("compact.zh missing latest pass: %q", zhCompact)
		}
		if !strings.Contains(zhCompact, "未通过检查：1 项未解决（node bad.cjs: ERR_731）；2 项未解决（go build ./broken: undefined: Widget；另 1 项）") {
			t.Fatalf("compact.zh missing unresolved details: %q", zhCompact)
		}
		if len([]rune(enCompact)) > compactCommandMaxRunes || len([]rune(zhCompact)) > compactCommandMaxRunes {
			t.Fatalf("compact command exceeded %d runes: en=%d zh=%d", compactCommandMaxRunes, len([]rune(enCompact)), len([]rune(zhCompact)))
		}
	})

	t.Run("count-only omitted unresolved failures and secret redaction", func(t *testing.T) {
		brief := handoff.Brief{
			SessionID: "sess-omitted",
			Workspace: "/repo",
			Checkpoint: store.SessionCheckpoint{
				LastTest: &store.VerificationSlot{
					OK:              true,
					Outcome:         "pass",
					ExitCode:        &exit0,
					Command:         "node good.cjs",
					UnresolvedCount: 3,
					PreviousFailure: &store.UnresolvedFailure{
						Command:  "node hidden.cjs",
						SourceID: "src-omit-9",
					},
				},
				LastBuild: &store.VerificationSlot{
					OK:              false,
					Outcome:         "fail",
					ExitCode:        &exit2,
					Command:         "go build -key=" + secret,
					FailureExcerpt:  "leak=" + secret,
					UnresolvedCount: 2,
					UnresolvedFailures: []store.UnresolvedFailure{
						{
							Kind:           "build",
							Command:        "go build ./extra",
							FailureExcerpt: "secret=" + secret,
						},
					},
				},
			},
		}

		anchors := buildHandoffAnchors(brief, true, "conv-omit", identity.SessionID("sess-omitted"), "2026-12-26T09:00:00Z")
		if len(anchors.PassingChecks) != 1 || anchors.PassingChecks[0].Command != "node good.cjs" {
			t.Fatalf("expected node good.cjs in passingChecks, got %+v", anchors.PassingChecks)
		}
		if len(anchors.FailingChecks) != 3 {
			t.Fatalf("expected 1 omitted test + 2 build failing checks, got %+v", anchors.FailingChecks)
		}
		omittedTest := anchors.FailingChecks[0]
		if omittedTest.Command != "" {
			t.Fatalf("count-only omitted entry must never label node good.cjs as failing, got %+v", omittedTest)
		}
		if !strings.Contains(omittedTest.Summary, "3 unresolved") || !strings.Contains(omittedTest.Summary, "ctx_resume") || omittedTest.SourceID != "src-omit-9" {
			t.Fatalf("unexpected count-only omitted failing check: %+v", omittedTest)
		}
		for _, fc := range anchors.FailingChecks {
			if strings.Contains(fc.Command, secret) || strings.Contains(fc.FirstErrorLine, secret) || strings.Contains(fc.Summary, secret) {
				t.Fatalf("secret leaked into failing check: %+v", fc)
			}
		}

		enCompact := buildCompactCommand(brief, true, "en")
		if !strings.Contains(enCompact, "3 unresolved") || !strings.Contains(enCompact, "Latest pass: node good.cjs") || !strings.Contains(enCompact, "ctx_resume({})") {
			t.Fatalf("unexpected count-only compact.en: %q", enCompact)
		}
		if strings.Contains(enCompact, secret) {
			t.Fatalf("secret leaked into compact.en: %q", enCompact)
		}

		zhCompact := buildCompactCommand(brief, true, "zh")
		if !strings.Contains(zhCompact, "3 项未解决") || !strings.Contains(zhCompact, "最近通过：node good.cjs") || !strings.Contains(zhCompact, "ctx_resume({})") {
			t.Fatalf("unexpected count-only compact.zh: %q", zhCompact)
		}
		if strings.Contains(zhCompact, secret) {
			t.Fatalf("secret leaked into compact.zh: %q", zhCompact)
		}
	})
}

func TestOverviewResumeAndHandoffIsolateSingleSessionCheckpoints(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	convA := identity.ConvID("conv-overview-alpha")
	wsA := t.TempDir()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convA), store.SessionWorkspace{
		Cwd:       wsA,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID(convA), []string{"alpha-secret-file.go"}, wsA, "edit"); err != nil {
		t.Fatal(err)
	}
	exit1 := 1
	passedFalse := false
	if _, err := db.Q.RecordVerification(identity.SessionID(convA), store.Verification{
		Kind:           "test",
		Name:           "alpha-test",
		Command:        "node alpha-fail.cjs",
		ExitCode:       &exit1,
		Passed:         &passedFalse,
		Summary:        "ALPHA_FAIL_EXCERPT_991",
		FailureExcerpt: "ALPHA_FAIL_EXCERPT_991",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.IndexContent(store.IndexInput{
		SessionID: identity.SessionID(convA),
		Kind:      "file",
		Label:     "alpha-source.log",
		Content:   "alpha source body",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID("app"), []string{"explicit-app-file.go"}, "", "edit"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.IndexContent(store.IndexInput{
		SessionID: identity.SessionID("app"),
		Kind:      "file",
		Label:     "explicit-app-source.log",
		Content:   "app source body",
	}); err != nil {
		t.Fatal(err)
	}

	post := func(path string, payload map[string]any) (int, map[string]any, string) {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(b)))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s (%s): %v (%s)", path, string(b), err, rec.Body.String())
		}
		return rec.Code, out, rec.Body.String()
	}

	// Conversation /api/resume returns the session's own checkpoint.
	code, convRes, _ := post("/api/resume", map[string]any{
		"scope":          "conversation",
		"conversationId": string(convA),
	})
	if code != http.StatusOK || convRes["sessionCheckpoint"] == nil {
		t.Fatalf("conversation /api/resume should include sessionCheckpoint: code=%d resp=%v", code, convRes)
	}

	// Overview /api/resume (app & lifetime) returns explicit sessionCheckpoint: null while keeping history arrays.
	for _, scope := range []string{"app", "lifetime"} {
		code, res, raw := post("/api/resume", map[string]any{
			"scope":          scope,
			"conversationId": string(convA),
			"cwd":            wsA,
		})
		if code != http.StatusOK {
			t.Fatalf("overview(%s) /api/resume HTTP %d: %s", scope, code, raw)
		}
		cpVal, hasKey := res["sessionCheckpoint"]
		if !hasKey || cpVal != nil {
			t.Fatalf("overview(%s) /api/resume must return explicit sessionCheckpoint: null, got hasKey=%v val=%v", scope, hasKey, cpVal)
		}
		if _, ok := res["recentSources"].([]any); !ok {
			t.Fatalf("overview(%s) /api/resume missing recentSources array: %v", scope, res)
		}
		if _, ok := res["recentEvents"].([]any); !ok {
			t.Fatalf("overview(%s) /api/resume missing recentEvents array: %v", scope, res)
		}
		if strings.Contains(raw, "alpha-secret-file.go") || strings.Contains(raw, "ALPHA_FAIL_EXCERPT_991") {
			t.Fatalf("overview(%s) /api/resume leaked single-session checkpoint: %s", scope, raw)
		}
	}

	// Lifetime /api/handoff (agent & full) must not leak single-session checkpoint, files, or cwd.
	for _, mode := range []string{"agent", "full"} {
		code, res, raw := post("/api/handoff", map[string]any{
			"scope":          "lifetime",
			"conversationId": string(convA),
			"cwd":            wsA,
			"mode":           mode,
		})
		if code != http.StatusOK {
			t.Fatalf("lifetime(%s) /api/handoff HTTP %d: %s", mode, code, raw)
		}
		for _, forbidden := range []string{"alpha-secret-file.go", "node alpha-fail.cjs", "ALPHA_FAIL_EXCERPT_991", "alpha-source.log", wsA} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("lifetime(%s) /api/handoff leaked %q: %s", mode, forbidden, raw)
			}
		}
		briefMap := res["brief"].(map[string]any)
		if briefMap["workspace"] != "" {
			t.Fatalf("lifetime(%s) /api/handoff must skip workspace inference, got workspace=%q", mode, briefMap["workspace"])
		}
	}

	// App /api/handoff skips workspace inference and leaks no conversation markers while preserving explicit app rows.
	code, appRes, appRaw := post("/api/handoff", map[string]any{
		"scope":          "app",
		"conversationId": string(convA),
		"cwd":            wsA,
		"mode":           "agent",
	})
	if code != http.StatusOK {
		t.Fatalf("app /api/handoff HTTP %d: %s", code, appRaw)
	}
	for _, forbidden := range []string{"alpha-secret-file.go", "node alpha-fail.cjs", "ALPHA_FAIL_EXCERPT_991", wsA} {
		if strings.Contains(appRaw, forbidden) {
			t.Fatalf("app /api/handoff leaked %q: %s", forbidden, appRaw)
		}
	}
	appBrief := appRes["brief"].(map[string]any)
	if appBrief["workspace"] != "" {
		t.Fatalf("app /api/handoff must skip workspace inference, got workspace=%q", appBrief["workspace"])
	}
	if !strings.Contains(appRaw, "explicit-app-file.go") || !strings.Contains(appRaw, "explicit-app-source.log") {
		t.Fatalf("app /api/handoff must preserve explicit app rows: %s", appRaw)
	}

	// Strict boolean validation on forCopy: accept true/false, reject null and string/number encodings.
	for _, validVal := range []bool{true, false} {
		code, _, raw := post("/api/handoff", map[string]any{
			"scope":          "app",
			"conversationId": string(convA),
			"forCopy":        validVal,
		})
		if code != http.StatusOK {
			t.Fatalf("forCopy=%v expected 200, got %d: %s", validVal, code, raw)
		}
	}
	for _, badVal := range []any{nil, "true", "false", "1", 1, []any{}} {
		code, _, raw := post("/api/handoff", map[string]any{
			"scope":          "app",
			"conversationId": string(convA),
			"forCopy":        badVal,
		})
		if code != http.StatusBadRequest {
			t.Fatalf("forCopy=%#v expected 400, got %d: %s", badVal, code, raw)
		}
	}
}

func newTestSetupWithEnv(t *testing.T, token string, env config.Env) (http.Handler, *store.DB) {
	t.Helper()
	db := newTestDB(t)
	host := &fakeConversations{}
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	appearanceFn := func() (store.UIAppearance, bool) {
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		return app, err == nil && ok
	}
	var svc *Service
	popMgr := NewPopoutManager(env, ModeStandalone, "", token, func(companionToken string) http.Handler {
		return NewHandler(svc.Routes(), StandaloneFront(companionToken), assets, page, appearanceFn)
	})
	t.Cleanup(popMgr.Close)
	svc = NewService(ServiceDeps{
		DB:         db,
		Host:       host,
		Env:        env,
		Popout:     popMgr,
		StreamPing: 50 * time.Millisecond,
		StreamPoll: 50 * time.Millisecond,
	})
	return NewHandler(svc.Routes(), StandaloneFront(token), assets, page, appearanceFn), db
}

func TestHandoffMalformedTranscriptRetainsRestrictionsAndWarns(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	geminiDir := t.TempDir()
	homeDir := t.TempDir()
	wsDir := t.TempDir()
	convID := identity.ConvID("conv-handoff-malformed-1")
	t.Setenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS", "1")

	logsDir := filepath.Join(geminiDir, "antigravity", "brain", string(convID), ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","content":"禁止修改 a.ts。"}`,
		`{"type":"GENERIC","content":"unfinished`,
		`{"step_index":3,"type":"USER_INPUT","content":"禁止修改 b.ts。"}`,
		`{"step_index":4,"type":"CHECKPOINT","compacted":true}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"ANTIGRAVITY_GEMINI_DIR":        geminiDir,
			"AGY_DART_DISABLE_POPOUT_SPAWN": "1",
		},
		HomeDir: homeDir,
	}
	h, db := newTestSetupWithEnv(t, tok, env)
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
		Cwd:       wsDir,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"scope":                 "conversation",
		"conversationId":        string(convID),
		"conversationConfirmed": true,
		"cwd":                   wsDir,
		"mode":                  "agent",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(string(payload)))
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agy-Dart-Token", tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/handoff HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var resp HandoffResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	if !strings.Contains(resp.Markdown, "禁止修改 a.ts") || !strings.Contains(resp.Markdown, "禁止修改 b.ts") {
		t.Fatalf("expected both restrictions in /api/handoff markdown, got:\n%s", resp.Markdown)
	}
	if !strings.Contains(resp.Markdown, "Transcript evidence is incomplete.") {
		t.Fatalf("expected incomplete-evidence warning in /api/handoff markdown, got:\n%s", resp.Markdown)
	}
	if strings.Contains(resp.Markdown, "Transcript records disagree.") {
		t.Fatalf("must not emit disagreement warning for malformed transcript:\n%s", resp.Markdown)
	}
}

func TestHandoffCheckAttributionMixedBatchAndPriorFailure(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)
	convID := identity.ConvID("conv-handoff-checks-2")
	wsDir := t.TempDir()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
		Cwd:       wsDir,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}

	exit0 := 0
	exit1 := 1
	passedFalse := false
	passedTrue := true
	if _, err := db.Q.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Command:        "node bad.cjs",
		ExitCode:       &exit1,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "ERR_BAD_2B",
		SourceID:       "src-bad-2b",
		Worktree:       wsDir,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:     "test",
		Command:  "node good.cjs",
		ExitCode: &exit0,
		Passed:   &passedTrue,
		Outcome:  "pass",
		SourceID: "src-good-2b",
		Worktree: wsDir,
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"scope":                 "conversation",
		"conversationId":        string(convID),
		"conversationConfirmed": true,
		"cwd":                   wsDir,
		"mode":                  "agent",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(string(payload)))
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agy-Dart-Token", tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/handoff HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var resp HandoffResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	if strings.Contains(resp.Markdown, "FAIL (exit 0)") {
		t.Fatalf("must not print FAIL (exit 0) for passing node good.cjs:\n%s", resp.Markdown)
	}
	if !strings.Contains(resp.Markdown, "**Last Test**: PASS (exit 0) `node good.cjs`") {
		t.Fatalf("expected PASS (exit 0) for node good.cjs:\n%s", resp.Markdown)
	}
	if !strings.Contains(resp.Markdown, "`node bad.cjs`") || !strings.Contains(resp.Markdown, "(exit 1)") || !strings.Contains(resp.Markdown, "ERR_BAD_2B") || !strings.Contains(resp.Markdown, "src-bad-2b") {
		t.Fatalf("expected separate prior unresolved failure details for node bad.cjs:\n%s", resp.Markdown)
	}

	// Mixed run_checks batch: test passes, lint fails; both slots preserve their own check identity.
	convMixed := identity.ConvID("conv-handoff-mixed-2a")
	wsMixed := t.TempDir()
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convMixed), store.SessionWorkspace{
		Cwd:       wsMixed,
		UpdatedTs: 1001,
	}); err != nil {
		t.Fatal(err)
	}
	exit2 := 2
	testItem := store.BatchCheckItem{Name: "test", Command: "npm test", Cwd: wsMixed}
	lintItem := store.BatchCheckItem{Name: "lint", Command: "npm run lint", Cwd: wsMixed, ExitCode: &exit2, FailureExcerpt: "ERR_LINT"}
	if _, err := db.Q.RecordVerification(identity.SessionID(convMixed), store.Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         "npm run lint",
		ExitCode:        &exit2,
		Passed:          &passedFalse,
		Outcome:         "fail",
		Summary:         "Checks: 1/2 passed, 1 failed",
		FailureExcerpt:  "ERR_LINT",
		Worktree:        wsMixed,
		Cwd:             wsMixed,
		BatchTotalCount: 2,
		BatchCommands:   []store.BatchCheckItem{testItem, lintItem},
		PassedCommands:  []store.BatchCheckItem{testItem},
		FailedCommands:  []store.BatchCheckItem{lintItem},
	}); err != nil {
		t.Fatal(err)
	}
	mixedPayload, _ := json.Marshal(map[string]any{
		"scope":                 "conversation",
		"conversationId":        string(convMixed),
		"conversationConfirmed": true,
		"cwd":                   wsMixed,
		"mode":                  "agent",
	})
	mReq := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(string(mixedPayload)))
	mReq.Host = "127.0.0.1:8765"
	mReq.Header.Set("Content-Type", "application/json")
	mReq.Header.Set("X-Agy-Dart-Token", tok)
	mRec := httptest.NewRecorder()
	h.ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("mixed /api/handoff HTTP %d: %s", mRec.Code, mRec.Body.String())
	}
	var mResp HandoffResponse
	if err := json.Unmarshal(mRec.Body.Bytes(), &mResp); err != nil {
		t.Fatalf("decode mixed response: %v (%s)", err, mRec.Body.String())
	}
	if !strings.Contains(mResp.Markdown, "**Last Test**: PASS (exit 0) `npm test`") {
		t.Fatalf("expected Last Test PASS npm test in mixed /api/handoff markdown:\n%s", mResp.Markdown)
	}
	if !strings.Contains(mResp.Markdown, "**Last Build**: FAIL (exit 2) `npm run lint`") || !strings.Contains(mResp.Markdown, "ERR_LINT") {
		t.Fatalf("expected Last Build FAIL npm run lint + ERR_LINT in mixed /api/handoff markdown:\n%s", mResp.Markdown)
	}
}

func TestHandoffOpenTasksTaskMdAndMirroredPlan(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS", "1")
	geminiDir := t.TempDir()
	homeDir := t.TempDir()
	env := config.MapEnv{
		Vars: map[string]string{
			"ANTIGRAVITY_GEMINI_DIR":        geminiDir,
			"AGY_DART_DISABLE_POPOUT_SPAWN": "1",
		},
		HomeDir: homeDir,
	}
	h, db := newTestSetupWithEnv(t, tok, env)

	writeConv := func(t *testing.T, id string, liveLines, fullLines []string, taskMD string) (identity.ConvID, string) {
		t.Helper()
		cid := identity.ConvID(id)
		wsDir := t.TempDir()
		convDir := filepath.Join(geminiDir, "antigravity", "brain", id)
		logsDir := filepath.Join(convDir, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(strings.Join(liveLines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if fullLines != nil {
			if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if taskMD != "" {
			if err := os.WriteFile(filepath.Join(convDir, "task.md"), []byte(taskMD), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.SetMeta(db.Q, store.KeySessionWorkspace(cid), store.SessionWorkspace{
			Cwd:       wsDir,
			UpdatedTs: 1000,
		}); err != nil {
			t.Fatal(err)
		}
		return cid, wsDir
	}

	callHandoff := func(t *testing.T, cid identity.ConvID, wsDir string, confirmed bool) HandoffResponse {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"scope":                 "conversation",
			"conversationId":        string(cid),
			"conversationConfirmed": confirmed,
			"cwd":                   wsDir,
			"mode":                  "agent",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(string(payload)))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agy-Dart-Token", tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/handoff HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var resp HandoffResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
		}
		return resp
	}

	t.Run("task_md_pickup_visible_when_confirmed_and_hidden_when_unconfirmed", func(t *testing.T) {
		cid, wsDir := writeConv(t, "conv-handoff-taskmd-3a",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"continue"}`,
				`{"type":"CHECKPOINT","step_index":2,"compacted":true}`,
			},
			nil,
			"- [ ] PICK_UP_A\n",
		)
		confResp := callHandoff(t, cid, wsDir, true)
		if !strings.Contains(strings.Join(confResp.Brief.OpenTasks, "\n"), "PICK_UP_A") || !strings.Contains(confResp.Markdown, "PICK_UP_A") {
			t.Fatalf("expected PICK_UP_A in confirmed /api/handoff, tasks=%+v md=\n%s", confResp.Brief.OpenTasks, confResp.Markdown)
		}
		unconfResp := callHandoff(t, cid, wsDir, false)
		if strings.Contains(unconfResp.Markdown, "PICK_UP_A") || len(unconfResp.Brief.OpenTasks) != 0 {
			t.Fatalf("unconfirmed /api/handoff leaked task.md: tasks=%+v md=\n%s", unconfResp.Brief.OpenTasks, unconfResp.Markdown)
		}
	})

	t.Run("mirrored_update_steps_returns_new_plan", func(t *testing.T) {
		cid, wsDir := writeConv(t, "conv-handoff-mirror-3b",
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
			},
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"new-plan","status":"pending"}]}}]}`,
			},
			"",
		)
		resp := callHandoff(t, cid, wsDir, true)
		if !strings.Contains(strings.Join(resp.Brief.OpenTasks, "\n"), "new-plan") || strings.Contains(resp.Markdown, "old-live") {
			t.Fatalf("expected new-plan without old-live in /api/handoff, tasks=%+v md=\n%s", resp.Brief.OpenTasks, resp.Markdown)
		}
	})

	t.Run("explicit_empty_plan_stays_empty", func(t *testing.T) {
		cid, wsDir := writeConv(t, "conv-handoff-empty-3c",
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
			},
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"done"}]}}]}`,
			},
			"",
		)
		resp := callHandoff(t, cid, wsDir, true)
		if len(resp.Brief.OpenTasks) != 0 || strings.Contains(resp.Markdown, "## Open Tasks") || strings.Contains(resp.Markdown, "old-live") {
			t.Fatalf("expected empty openTasks for completed plan, tasks=%+v md=\n%s", resp.Brief.OpenTasks, resp.Markdown)
		}
	})
}

func TestCompactFilePath(t *testing.T) {
	longPosix := "workspace/monorepo/packages/very-long-service-name/internal/sidecar/handoff_response.go"
	longWin := `C:\Users\Alice\Workspaces\very-long-organization-name\internal\sidecar\handoff_response.go`
	longCJK := "项目根目录/超长子模块名称一二三四五六七八九十/子目录甲乙丙丁戊己庚辛壬癸/内部服务目录/关键配置文件.go"
	exact64 := strings.Repeat("a", 56) + "/file.go" // 64 runes
	over65 := strings.Repeat("a", 57) + "/file.go"  // 65 runes
	overFilename := "dir/" + strings.Repeat("x", 60) + "_handoff_response.go"
	trailingSlash := "workspace/monorepo/packages/very-long-service-name/internal/sidecar/subdir///"

	cases := []struct {
		name     string
		in       string
		maxRunes int
		want     string
		suffix   string
	}{
		{name: "short_unchanged", in: "internal/sidecar/handoff_response.go", maxRunes: 64, want: "internal/sidecar/handoff_response.go"},
		{name: "unlimited", in: longPosix, maxRunes: 0, want: longPosix},
		{name: "exact_64_boundary", in: exact64, maxRunes: 64, want: exact64},
		{name: "65_rune_keeps_tail_segment", in: over65, maxRunes: 64, want: "…/file.go"},
		{name: "posix_long_keeps_dir_and_file", in: longPosix, maxRunes: 64, suffix: "/internal/sidecar/handoff_response.go"},
		{name: "windows_long_keeps_backslash_tail", in: longWin, maxRunes: 64, suffix: `\internal\sidecar\handoff_response.go`},
		{name: "cjk_long_keeps_utf8_tail", in: longCJK, maxRunes: 32, suffix: "/关键配置文件.go"},
		{name: "overlong_single_filename_keeps_extension", in: overFilename, maxRunes: 64, suffix: "_handoff_response.go"},
		{name: "exact_filename_plus_ellipsis_boundary", in: "a/b/c/file.go", maxRunes: 8, want: "…file.go"},
		{name: "exact_sep_and_filename_boundary", in: "a/b/c/file.go", maxRunes: 9, want: "…/file.go"},
		{name: "filename_fills_budget_keeps_tail_extension", in: "a/b/c/file.go", maxRunes: 7, want: "…ile.go"},
		{name: "trailing_slashes_stripped_before_cut", in: trailingSlash, maxRunes: 32, want: "…/internal/sidecar/subdir"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compactFilePath(tc.in, tc.maxRunes)
			if tc.maxRunes > 0 && len([]rune(got)) > tc.maxRunes {
				t.Fatalf("compactFilePath(%q, %d) exceeded maxRunes: len=%d got=%q", tc.in, tc.maxRunes, len([]rune(got)), got)
			}
			if tc.want != "" && got != tc.want {
				t.Fatalf("compactFilePath(%q, %d) = %q, want %q", tc.in, tc.maxRunes, got, tc.want)
			}
			if tc.suffix != "" {
				if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, tc.suffix) {
					t.Fatalf("compactFilePath(%q, %d) = %q, want prefix '…' and suffix %q", tc.in, tc.maxRunes, got, tc.suffix)
				}
			}
		})
	}
}

func TestBuildCompactCommandModifiedBudgetPreservesFilenames(t *testing.T) {
	// Each path compresses under compactFilePath(..., 64) to exactly 64 runes (…/ + 62 runes),
	// so 6 paths (~394 runes) + failing check (~140 runes) exceed both ZH (~518) and EN (~418)
	// body budgets and MUST trigger secondary file-dropping with recalculated (+N more).
	mkLongPath := func(name string) string {
		prefix := "org/monorepo/root/pkg/"
		tail := "/sidecar/" + name
		pad := 63 - len([]rune(tail)) - len([]rune("/mod_"))
		return prefix + "mod_" + strings.Repeat("p", pad) + tail
	}
	files := []string{
		mkLongPath("alpha_handler.go"),
		mkLongPath("beta_handler.go"),
		mkLongPath("gamma_handler.go"),
		mkLongPath("delta_handler.go"),
		mkLongPath("epsilon_handler.go"),
		mkLongPath("zeta_handler.go"),
		mkLongPath("eta_handler.go"),
	}
	for _, f := range files[:6] {
		if gotLen := len([]rune(compactFilePath(f, 64))); gotLen != 64 {
			t.Fatalf("fixture path %q compressed to %d runes, want 64", f, gotLen)
		}
	}
	exit1 := 1
	brief := handoff.Brief{
		SessionID:       "sess-budget",
		Workspace:       "/repo",
		UserConstraints: []string{"keep-strict"},
		OpenTasks:       []string{"task-1", "task-2", "task-3", "task-4"},
		Checkpoint: store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				OK:             false,
				Command:        "go test ./internal/sidecar -run TestCompactCommandLongName",
				FailureExcerpt: "ERR_BUDGET_CHECK: expected tail filename preserved without mid-word truncation",
				ExitCode:       &exit1,
			},
			ModifiedFiles:     files,
			ModifiedFileCount: len(files),
		},
	}

	for _, lang := range []string{"zh", "en"} {
		got := buildCompactCommand(brief, true, lang)
		if len([]rune(got)) > compactCommandMaxRunes {
			t.Fatalf("lang=%s exceeded %d runes: %d (%q)", lang, compactCommandMaxRunes, len([]rune(got)), got)
		}
		if !strings.Contains(got, "alpha_handler.go") {
			t.Fatalf("lang=%s expected intact first filename alpha_handler.go: %q", lang, got)
		}
		// Ensure secondary budget clipping actually dropped below the 6-file cap and kept every shown filename intact.
		marker := "已改文件："
		sep := "；"
		if lang == "en" {
			marker = "Modified: "
			sep = "; "
		}
		_, after, ok := strings.Cut(got, marker)
		if !ok {
			t.Fatalf("lang=%s missing modified segment %q in %q", lang, marker, got)
		}
		modSeg, _, _ := strings.Cut(after, sep)
		if idx := strings.Index(modSeg, " (+"); idx >= 0 {
			modSeg = modSeg[:idx]
		}
		shownFiles := strings.Split(modSeg, ", ")
		if len(shownFiles) == 0 || len(shownFiles) >= 6 {
			t.Fatalf("lang=%s expected secondary budget drop to keep 1..5 files, got %d (%v) in %q", lang, len(shownFiles), shownFiles, got)
		}
		for _, item := range shownFiles {
			if !strings.HasSuffix(item, ".go") {
				t.Fatalf("lang=%s file entry chopped mid-filename: %q (full=%q)", lang, item, got)
			}
		}
		wantMore := fmt.Sprintf("(+%d more)", len(files)-len(shownFiles))
		if !strings.Contains(got, wantMore) {
			t.Fatalf("lang=%s expected %q for %d shown of %d total files: %q", lang, wantMore, len(shownFiles), len(files), got)
		}
	}

	// Tight single-file budget (e.g., 7-rune "…/db.go" under singleBudget=7) should still be preserved.
	shortPath := "org/monorepo/packages/storage/internal/store/db.go"
	tightZH := formatModifiedCompactSegment([]string{compactFilePath(shortPath, 64)}, 2, false, len([]rune("已改文件：…/db.go (+1 more)")))
	if tightZH != "已改文件：…/db.go (+1 more)" {
		t.Fatalf("tight single-file budget dropped short filename: got %q", tightZH)
	}
	tooTight := formatModifiedCompactSegment([]string{compactFilePath(shortPath, 64)}, 2, false, len([]rune("已改文件： (+1 more)"))+2)
	if tooTight != "" {
		t.Fatalf("impossibly tight single-file budget should return empty, got %q", tooTight)
	}
}

func TestCompactCommandWorkspaceVerification(t *testing.T) {
	// Unit matrix: verified vs missing vs unverified vs unconfirmed.
	base := handoff.Brief{
		SessionID:       "conv-ws-unit",
		UserConstraints: []string{"constraint-a"},
		OpenTasks:       []string{"finish check"},
		Checkpoint: store.SessionCheckpoint{
			ModifiedFiles: []string{"a/b/c/internal/sidecar/handoff_response.go"},
		},
	}

	verified := base
	verified.Workspace = "/repo"
	for _, lang := range []string{"zh", "en"} {
		got := buildCompactCommand(verified, true, lang)
		if !strings.Contains(got, "ctx_resume({})") || !strings.Contains(got, "task.md") {
			t.Fatalf("verified workspace lang=%s should keep ctx_resume({}) and task.md: %q", lang, got)
		}
	}

	for _, tc := range []struct {
		name      string
		ws        string
		unverif   bool
		confirmed bool
	}{
		{name: "no_workspace", ws: "", unverif: false, confirmed: true},
		{name: "unverified_workspace", ws: "/repo", unverif: true, confirmed: true},
		{name: "unconfirmed_conv", ws: "/repo", unverif: false, confirmed: false},
	} {
		t.Run("unit_"+tc.name, func(t *testing.T) {
			b := base
			b.Workspace = tc.ws
			b.WorkspaceUnverified = tc.unverif
			for _, lang := range []string{"zh", "en"} {
				got := buildCompactCommand(b, tc.confirmed, lang)
				if strings.Contains(got, "ctx_resume") || strings.Contains(got, "task.md") {
					t.Fatalf("%s lang=%s leaked ctx_resume/task.md: %q", tc.name, lang, got)
				}
				if tc.confirmed && !strings.Contains(got, "handoff_response.go") {
					t.Fatalf("%s lang=%s should still retain modified files: %q", tc.name, lang, got)
				}
			}
		})
	}

	// HTTP /api/handoff E2E matrix verifying handleHandoff workspace validation.
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	postHandoff := func(t *testing.T, payload map[string]any) (string, string) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/handoff", strings.NewReader(string(raw)))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agy-Dart-Token", tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/handoff HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			CompactCommand struct {
				Zh string `json:"zh"`
				En string `json:"en"`
			} `json:"compactCommand"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.CompactCommand.Zh, out.CompactCommand.En
	}

	wsValid := t.TempDir()
	wsOther := t.TempDir()
	wsPlugin := filepath.Join(t.TempDir(), ".agents", "plugins", "agy-dart")
	if err := os.MkdirAll(wsPlugin, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Valid session_workspace binding (even when Active=false after normal Stop) -> keeps ctx_resume({}).
	convValid := identity.ConvID("conv-compact-valid")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convValid), store.SessionWorkspace{
		Cwd: wsValid, Active: new(false), UpdatedTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID(convValid), []string{"a/b/c/internal/sidecar/handoff_response.go"}, wsValid, "edit"); err != nil {
		t.Fatal(err)
	}
	zhValid, enValid := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convValid), "conversationConfirmed": true})
	if !strings.Contains(zhValid, "ctx_resume({})") || !strings.Contains(enValid, "ctx_resume({})") {
		t.Fatalf("valid bound workspace should keep ctx_resume({}): zh=%q en=%q", zhValid, enValid)
	}

	// 2. Watchdog lease has workspace, but session_workspace binding is missing -> unverified.
	convLeaseOnly := identity.ConvID("conv-compact-lease-only")
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(convLeaseOnly), lease.Lease{
		V: 1, ConversationID: convLeaseOnly, Cwd: wsValid, LastHeartbeatTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	zhLease, enLease := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convLeaseOnly), "conversationConfirmed": true})
	if strings.Contains(zhLease, "ctx_resume") || strings.Contains(enLease, "ctx_resume") || strings.Contains(zhLease, "task.md") || strings.Contains(enLease, "task.md") {
		t.Fatalf("lease-only workspace must omit ctx_resume/task.md: zh=%q en=%q", zhLease, enLease)
	}

	// 3. session_workspace points to a deleted directory -> unverified.
	convDead := identity.ConvID("conv-compact-dead-ws")
	deadDir := filepath.Join(t.TempDir(), "removed-dir")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convDead), store.SessionWorkspace{
		Cwd: deadDir, Active: new(true), UpdatedTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	zhDead, enDead := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convDead), "conversationConfirmed": true})
	if strings.Contains(zhDead, "ctx_resume") || strings.Contains(enDead, "ctx_resume") {
		t.Fatalf("nonexistent workspace must omit ctx_resume: zh=%q en=%q", zhDead, enDead)
	}

	// 4. session_workspace points inside installed plugin directory -> unverified.
	convPlugin := identity.ConvID("conv-compact-plugin-ws")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convPlugin), store.SessionWorkspace{
		Cwd: wsPlugin, Active: new(true), UpdatedTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	zhPlug, enPlug := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convPlugin), "conversationConfirmed": true})
	if strings.Contains(zhPlug, "ctx_resume") || strings.Contains(enPlug, "ctx_resume") {
		t.Fatalf("plugin-dir workspace must omit ctx_resume: zh=%q en=%q", zhPlug, enPlug)
	}

	// 5. Requested cwd (known via event) differs from session_workspace binding -> unverified.
	convMismatch := identity.ConvID("conv-compact-mismatch-ws")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convMismatch), store.SessionWorkspace{
		Cwd: wsValid, Active: new(true), UpdatedTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID(convMismatch), []string{"other.go"}, wsOther, "edit"); err != nil {
		t.Fatal(err)
	}
	zhMis, enMis := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convMismatch), "cwd": wsOther, "conversationConfirmed": true})
	if strings.Contains(zhMis, "ctx_resume") || strings.Contains(enMis, "ctx_resume") {
		t.Fatalf("mismatched session_workspace must omit ctx_resume: zh=%q en=%q", zhMis, enMis)
	}

	// 6. Non-conversation scopes (app / lifetime) must omit ctx_resume even though briefConfirmed is true.
	for _, sc := range []string{"app", "lifetime"} {
		zhSc, enSc := postHandoff(t, map[string]any{"scope": sc})
		if strings.Contains(zhSc, "ctx_resume") || strings.Contains(enSc, "ctx_resume") || strings.Contains(zhSc, "task.md") || strings.Contains(enSc, "task.md") {
			t.Fatalf("scope=%s must omit ctx_resume/task.md: zh=%q en=%q", sc, zhSc, enSc)
		}
	}

	// 7. DB-less service with a real transcript-extracted workspace -> still unverified.
	noDBHome := t.TempDir()
	noDBConv := "11111111-2222-4333-8444-555555555557"
	txDir := filepath.Join(noDBHome, ".gemini", "antigravity", "brain", noDBConv, ".system_generated", "logs")
	if err := os.MkdirAll(txDir, 0o755); err != nil {
		t.Fatal(err)
	}
	txLine := `{"step_index":1,"type":"SYSTEM_MESSAGE","content":"[agy-dart startup snapshot] Workspace: ` + filepath.ToSlash(wsValid) + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(txDir, "transcript.jsonl"), []byte(txLine), 0o600); err != nil {
		t.Fatal(err)
	}
	svcNoDB := NewService(ServiceDeps{
		Env: config.MapEnv{HomeDir: noDBHome, Vars: map[string]string{"ANTIGRAVITY_GEMINI_DIR": filepath.Join(noDBHome, ".gemini")}},
	})
	noDBResp, err := svcNoDB.handleHandoff(context.Background(), httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/handoff", nil), map[string]any{
		"scope": "conversation", "conversationId": noDBConv, "conversationConfirmed": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hr := noDBResp.(HandoffResponse)
	if hr.Brief.Workspace == "" {
		t.Fatalf("expected transcript-extracted workspace on DB-less brief, got %+v", hr.Brief)
	}
	if strings.Contains(hr.CompactCommand.Zh, "ctx_resume") || strings.Contains(hr.CompactCommand.En, "ctx_resume") ||
		strings.Contains(hr.CompactCommand.Zh, "task.md") || strings.Contains(hr.CompactCommand.En, "task.md") {
		t.Fatalf("DB-less handoff must omit ctx_resume/task.md: zh=%q en=%q", hr.CompactCommand.Zh, hr.CompactCommand.En)
	}

	// 8. Child session with valid own session_workspace, but related root workspace is unverified
	//    (familyIncomplete == true) -> BuildBrief marks WorkspaceUnverified and omits ctx_resume/task.md.
	convChild := identity.ConvID("conv-compact-family-child")
	convRoot := identity.ConvID("conv-compact-family-root")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convChild), store.SessionWorkspace{
		Cwd: wsValid, Active: new(true), UpdatedTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(convChild), lease.Lease{
		V: 1, ConversationID: convChild, RootSessionID: convRoot, Cwd: wsValid, LastHeartbeatTs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID(convChild), []string{"child.go"}, wsValid, "edit"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.RecordModifiedFile(identity.SessionID(convRoot), []string{"root.go"}, wsOther, "edit"); err != nil {
		t.Fatal(err)
	}
	zhFam, enFam := postHandoff(t, map[string]any{"scope": "conversation", "conversationId": string(convChild), "conversationConfirmed": true})
	if strings.Contains(zhFam, "ctx_resume") || strings.Contains(enFam, "ctx_resume") || strings.Contains(zhFam, "task.md") || strings.Contains(enFam, "task.md") {
		t.Fatalf("familyIncomplete session must omit ctx_resume/task.md: zh=%q en=%q", zhFam, enFam)
	}
	if !strings.Contains(zhFam, "child.go") || !strings.Contains(enFam, "child.go") {
		t.Fatalf("familyIncomplete session should still retain its modified file: zh=%q en=%q", zhFam, enFam)
	}
}
