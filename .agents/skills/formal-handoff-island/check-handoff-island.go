// Run from the module root. Overlay a test in the real sidecar package.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	mutant := flag.Bool("break-opseq", false, "overlay the controller without its opSeq guard (expect a race failure)")
	flag.Parse()
	if err := run(*mutant); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(mutant bool) error {
	dir, err := os.MkdirTemp("", "handoff-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	files := map[string]string{}
	add := func(name, src string) error {
		data, err := format.Source([]byte(src))
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.Base(name))
		files[filepath.Join(root, name)] = dst
		return os.WriteFile(dst, data, 0600)
	}
	if err := add("internal/sidecar/formal_handoff_island_test.go", testSource); err != nil {
		return err
	}
	if mutant {
		const path = "internal/islandwin/copy.go"
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		const guard = "opSeq == c.activeOpSeq &&"
		if strings.Count(string(data), guard) != 1 {
			return fmt.Errorf("opSeq guard changed")
		}
		if err := add(path, strings.Replace(string(data), guard, "", 1)); err != nil {
			return err
		}
	}
	data, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		return err
	}
	overlay := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return err
	}
	cmd := exec.Command("go", "test", "-count=1", "-overlay", overlay, "-v", "-run", "^TestFormalHandoffIsland$", "./internal/sidecar")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

const testSource = `
package sidecar

import (
	"agy-dart/internal/identity"
	iw "agy-dart/internal/islandwin"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestFormalHandoffIsland(t *testing.T) {
	const token = "isolated-fixture-handoff-987"
	const a, b = "conv-alpha", "conv-beta"
	const marker, otherMarker = "ALPHA_MARKER_731", "BETA_MARKER_912"
	h, _, _, db := newTestSetup(t, ModeStandalone, token)
	const appMarker = "APP_MARKER_517"
	for id, label := range map[string]string{a: marker, b: otherMarker, "app": appMarker} {
		if _, err := db.Q.RecordModifiedFile(identity.SessionID(id), []string{"CP_" + label + ".go"}, "", "edit"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.IndexContent(store.IndexInput{SessionID: identity.SessionID(id), Kind: "file", Label: label, Content: label}); err != nil {
			t.Fatal(err)
		}
	}
	// An app-only fixture or a timestamp tie can hide cross-session fallback.
	// Make the newest checkpoint belong to the attached conversation.
	fixture, err := sqlite.Open(db.DBPath(), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	if _, err := fixture.Exec("UPDATE session_checkpoints SET updated_ts = CASE WHEN session_id = ? THEN 2 ELSE 1 END", a); err != nil {
		t.Fatal(err)
	}
	type M = map[string]any
	post := func(t *testing.T, p M) (M, string) {
		t.Helper()
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/handoff", bytes.NewReader(data))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agy-Dart-Token", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if strings.EqualFold(strings.TrimSpace(p["scope"].(string)), "global") {
			if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), appMarker) || strings.Contains(w.Body.String(), marker) || strings.Contains(w.Body.String(), otherMarker) {
				t.Fatalf("NoGlobalScopeEscalation: %d %s", w.Code, w.Body.String())
			}
			return nil, w.Body.String()
		}
		var snap M
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &snap) != nil || snap["ok"] != true {
			t.Fatalf("POST %s -> %d %s", data, w.Code, w.Body.String())
		}
		return snap, w.Body.String()
	}
	for _, scope := range []string{"global", "GLOBAL"} {
		for _, key := range []string{"conversationId", "sessionId", "both"} {
			t.Run(scope+"-"+key, func(t *testing.T) {
				p := M{"scope": scope, "mode": "agent", "conversationConfirmed": true, "includeHandoffPrompt": true}
				if key != "sessionId" {
					p["conversationId"] = a
				}
				if key != "conversationId" {
					p["sessionId"] = a
				}
				if _, _, err := resolveSessionScope(p); err == nil {
					t.Fatal("accepted global")
				}
				post(t, p)
			})
		}
	}
	for _, scope := range []string{"app", " SESSION "} {
		snap, raw := post(t, M{"scope": scope, "mode": "agent", "conversationId": a, "conversationConfirmed": true, "includeHandoffPrompt": true})
		appBrief := snap["brief"].(M)
		checkpoint := appBrief["checkpoint"].(M)["modifiedFiles"]
		sources := appBrief["recentSources"].([]any)
		if !reflect.DeepEqual(checkpoint, []any{"CP_" + appMarker + ".go"}) ||
			len(sources) != 1 || sources[0].(M)["label"] != appMarker ||
			strings.Contains(raw, marker) || strings.Contains(raw, otherMarker) || snap["scope"] != "app" || snap["sessionId"] != "app" || snap["confirmedConversation"] != false || snap["anchors"].(M)["confirmed"] != false || snap["handoffPrompt"].(M)["en"] != "" || snap["handoffPrompt"].(M)["zh"] != "" {
			t.Errorf("AppScopeIsAggregate scope=%q: %+v", scope, snap)
		}
	}
	const prompt, brief, compact = iw.FlashButtonCopyPrompt, iw.FlashButtonCopyBrief, iw.FlashButtonCopyCompact
	for _, btn := range []iw.FlashButtonID{prompt, brief, compact} {
		name := map[iw.FlashButtonID]string{prompt: "prompt", brief: "brief", compact: "compact"}[btn]
		t.Run(name, func(t *testing.T) {
			state := &iw.IslandState{ActiveConvID: a}
			c := iw.NewCopyActionController()
			var writes []string
			write := func(text string) bool { writes = append(writes, text); return true }
			start := func(button iw.FlashButtonID) iw.CopyRequestSpec {
				t.Helper()
				e := c.Trigger(button, state, true, write)
				r := e.Request
				mode := "agent"
				if button == brief {
					mode = "full"
				}
				if r.Payload["mode"] != mode || (r.Payload["includeHandoffPrompt"] == true) != (button == prompt) {
					t.Fatalf("wrong request for button %v: %+v", button, r)
				}
				if !e.StartRequest || !e.StartDeadlineTimer || e.DeadlineMs != 12000 || r.TimeoutMs != 12000 || r.Route != "/api/handoff" || r.OpSeq != c.ActiveOpSeq() || r.Payload["conversationId"] != a || r.Payload["scope"] != "conversation" || r.Payload["conversationConfirmed"] != true || len(writes) != 0 {
					t.Fatalf("Trigger %+v writes=%v", e, writes)
				}
				return r
			}
			r := start(btn)
			ok, body := post(t, r.Payload)
			if !strings.Contains(body, marker) || strings.Contains(body, otherMarker) || !strings.Contains(body, "CP_"+marker) || (btn != brief && (ok["confirmedConversation"] != true || ok["anchors"].(M)["confirmed"] != true)) {
				t.Fatalf("missing or mixed confirmed marker: %s", body)
			}
			if btn == prompt && iw.ResolvePromptFromHandoff(ok, a, state.IsZh()).Status != iw.PromptStatusServer {
				t.Fatal("missing server prompt")
			}
			finish := func(r iw.CopyRequestSpec, s M) {
				t.Helper()
				e := c.OnHTTPResponse(r.OpSeq, s, state, write)
				if c.IsPending() || !e.StopDeadlineTimer || !e.HasFlash || e.FlashBtn != r.Btn {
					t.Fatalf("NoDeadlock: %+v", e)
				}
			}
			success := func(r iw.CopyRequestSpec, s M) {
				t.Helper()
				finish(r, s)
				var expected string
				lang := "en"
				if state.IsZh() {
					lang = "zh"
				}
				switch r.Btn {
				case prompt:
					expected = s["handoffPrompt"].(M)[lang].(string)
				case brief:
					expected = s["markdown"].(string)
				case compact:
					expected = s["compactCommand"].(M)[lang].(string)
				}
				if expected == "" || len(writes) != 1 || writes[0] != expected {
					t.Fatalf("wrong clipboard: %v", writes)
				}
				writes = nil
			}
			success(r, ok)
			p := maps.Clone(r.Payload)
			p["conversationConfirmed"] = false
			denied, raw := post(t, p)
			empty := maps.Clone(p)
			empty["conversationId"] = "empty-fixture"
			control, _ := post(t, empty)
			if strings.Contains(raw, appMarker) || strings.Contains(raw, marker) || strings.Contains(raw, otherMarker) {
				t.Fatalf("unconfirmed leak: %s", raw)
			}
			for _, k := range []string{"markdown", "brief", "compactCommand", "summary"} {
				if !reflect.DeepEqual(denied[k], control[k]) {
					t.Fatalf("unconfirmed %s differs from empty session: %s", k, raw)
				}
			}
			if btn != brief {
				anchors := denied["anchors"].(M)
				if denied["confirmedConversation"] != false || anchors["confirmed"] != false || len(anchors) != 2 || (btn == prompt && !reflect.DeepEqual(denied["handoffPrompt"], M{"zh": "", "en": ""})) {
					t.Fatalf("unconfirmed agent data: %s", raw)
				}
			}
			other := maps.Clone(r.Payload)
			other["conversationId"] = b
			foreign, raw := post(t, other)
			if !strings.Contains(raw, otherMarker) || strings.Contains(raw, marker) {
				t.Fatal("foreign marker control failed")
			}
			bad := []M{foreign}
			if btn == brief {
				// Full mode omits confirmation. Only the empty-session template is safe.
				success(start(btn), denied)
			} else {
				bad = append(bad, denied)
			}
			app := maps.Clone(ok)
			app["scope"] = "app"
			bad = append(bad, app)
			for k, v := range (M{"scope": "global", "conversationId": b, "confirmedConversation": false}) {
				s := maps.Clone(ok)
				s[k] = v
				bad = append(bad, s)
			}
			if btn == prompt {
				s := maps.Clone(ok)
				s["anchors"] = M{"confirmed": false}
				bad = append(bad, s)
				legacy := maps.Clone(ok)
				delete(legacy, "handoffPrompt")
				if iw.ResolvePromptFromHandoff(legacy, a, state.IsZh()).Status != iw.PromptStatusLegacyCompat {
					t.Fatal("legacy")
				}
				finish(start(btn), legacy)
				if len(writes) != 1 || writes[0] == "" {
					t.Fatal("legacy clipboard")
				}
				writes = nil
			}
			for n, s := range bad {
				finish(start(btn), s)
				if len(writes) != 0 {
					t.Fatalf("NoUnconfirmedClipboardLeak case %d: %v", n, writes)
				}
			}

			stale := func(old int) {
				t.Helper()
				before := *c
				idle := iw.CopyUIEffect{DeadlineMs: 12000, Request: iw.CopyRequestSpec{Route: "/api/handoff", TimeoutMs: 12000}}
				for _, timeout := range []bool{false, true} {
					var e iw.CopyUIEffect
					if timeout {
						e = c.OnDeadlineTimeout(old, state, write)
					} else {
						e = c.OnHTTPResponse(old, ok, state, write)
					}
					if len(writes) != 0 || !reflect.DeepEqual(before, *c) || !reflect.DeepEqual(e, idle) {
						t.Fatalf("NoStaleEpochOrOpSeqWrite: late op=%d timeout=%t changed controller or UI: %+v writes=%d", old, timeout, e, len(writes))
					}
				}
			}
			old := start(btn)
			if c.Trigger(btn, state, true, write).StartRequest || c.ActiveOpSeq() != old.OpSeq {
				t.Fatal("repeat click did not coalesce")
			}
			next := brief
			if btn == brief {
				next = prompt
			}
			newer := start(next)
			if newer.OpSeq <= old.OpSeq {
				t.Fatal("opSeq reused")
			}
			stale(old.OpSeq)
			response, _ := post(t, newer.Payload)
			success(newer, response)
			stale(old.OpSeq)
			old = start(btn)
			epoch := c.TargetEpoch()
			state.ActiveConvID = b
			if !c.OnContextChanged(state).StopDeadlineTimer || c.IsPending() {
				t.Fatal("context did not cancel")
			}
			state.ActiveConvID = a
			c.OnContextChanged(state)
			if c.TargetEpoch() != epoch+2 {
				t.Fatal("A-B-A epoch")
			}
			newer = start(btn)
			stale(old.OpSeq)
			success(newer, ok)

			old = start(btn)
			e := c.OnDeadlineTimeout(old.OpSeq, state, write)
			if c.IsPending() || !e.StopDeadlineTimer || !e.HasFlash || e.FlashBtn != btn {
				t.Fatal("NoDeadlock: timeout")
			}
			if btn == compact {
				var generic string
				iw.NewCopyActionController().Trigger(compact, state, false, func(s string) bool { generic = s; return true })
				if len(writes) != 1 || writes[0] != generic || !strings.HasPrefix(generic, "/compact ") || strings.Contains(generic, marker) {
					t.Fatal("unsafe timeout fallback")
				}
				writes = nil
			} else if len(writes) != 0 {
				t.Fatal("timeout wrote clipboard")
			}
			stale(old.OpSeq)
			fmt.Println(name, "confirmed, unconfirmed, mismatched, superseded, A-B-A and deadline OK")
		})
	}
}
`
