package sidecar

import (
	"encoding/json"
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
