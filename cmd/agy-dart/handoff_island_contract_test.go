package main_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/islandwin"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sidecar"
	"agy-dart/internal/store"
)

func TestIslandCopyControllerWithRealHandoffHandler(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	tmp := t.TempDir()
	db, err := store.Open(pathutil.Abs(filepath.Join(tmp, "context.db")), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	convID := identity.ConvID("conv-island-contract-1")
	wsDir := filepath.Join(tmp, "repo")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
		Cwd:       wsDir,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	passedFalse := false
	if _, err := db.Q.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Name:           "unit-test",
		Command:        "go test ./...",
		ExitCode:       &exitCode,
		Passed:         &passedFalse,
		Summary:        "FAIL TestHandoff",
		FailureExcerpt: "FAIL TestHandoff",
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  tmp,
		Vars:    map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"},
	}
	cfg := config.NewProvider(env)
	page, err := sidecar.NewPageRenderer(agydart.Dashboard(), "1.0.0-test")
	if err != nil {
		t.Fatal(err)
	}
	svc := sidecar.NewService(sidecar.ServiceDeps{
		DB:     db,
		Config: cfg,
		Env:    env,
	})
	appearanceFn := func() (store.UIAppearance, bool) {
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		return app, err == nil && ok
	}
	h := sidecar.NewHandler(svc.Routes(), sidecar.StandaloneFront(tok), agydart.Dashboard(), page, appearanceFn)

	callHandoff := func(route string, payload map[string]any) map[string]any {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(b))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agy-Dart-Token", tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s (%s): HTTP %d %s", route, string(b), rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return out
	}

	for _, lang := range []string{"zh", "en"} {
		isZh := lang == "zh"
		wantCopied := islandwin.GetUIText("copied", isZh)
		for _, btn := range []islandwin.FlashButtonID{
			islandwin.FlashButtonCopyPrompt,
			islandwin.FlashButtonCopyBrief,
			islandwin.FlashButtonCopyCompact,
		} {
			st := islandwin.NewIslandState()
			st.Lang = lang
			st.AutoFollow = true
			st.ActiveConvID = string(convID)
			ctrl := islandwin.NewCopyActionController()

			var wrote string
			writeFn := func(text string) bool {
				wrote = text
				return true
			}
			trig := ctrl.Trigger(btn, st, true, writeFn)
			if !trig.StartRequest {
				t.Fatalf("lang=%s btn=%d: expected StartRequest", lang, btn)
			}
			snap := callHandoff(trig.Request.Route, trig.Request.Payload)
			eff := ctrl.OnHTTPResponse(trig.Request.OpSeq, snap, st, writeFn)
			if !eff.HasFlash || eff.FlashText != wantCopied {
				t.Fatalf("lang=%s btn=%d: FlashText=%q, want %q (snap=%v)", lang, btn, eff.FlashText, wantCopied, snap)
			}
			if strings.TrimSpace(wrote) == "" {
				t.Fatalf("lang=%s btn=%d: expected non-empty clipboard text", lang, btn)
			}
			if btn == islandwin.FlashButtonCopyCompact && !strings.HasPrefix(wrote, "/compact ") {
				t.Fatalf("lang=%s compact text = %q, want /compact prefix", lang, wrote)
			}
		}
	}

	st := islandwin.NewIslandState()
	st.Lang = "en"
	st.AutoFollow = true
	st.ActiveConvID = string(convID)
	unconfSnap := callHandoff("/api/handoff", map[string]any{
		"scope":                 "conversation",
		"conversationId":        string(convID),
		"conversationConfirmed": false,
		"mode":                  "agent",
		"includeHandoffPrompt":  true,
	})
	res := islandwin.ResolvePromptFromHandoff(unconfSnap, string(convID), false)
	if res.Status != islandwin.PromptStatusUnconfirmed || res.Text != "" {
		t.Fatalf("unconfirmed prompt resolve = %+v, want unconfirmed empty", res)
	}
}
