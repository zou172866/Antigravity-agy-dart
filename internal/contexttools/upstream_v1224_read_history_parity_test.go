package contexttools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestUpstreamV1224ReadHistoryRecovery(t *testing.T) {
	rhCall := func(id any, name string, args map[string]any) map[string]any {
		return map[string]any{
			"type":       "PLANNER_RESPONSE",
			"tool_calls": []any{map[string]any{"id": id, "name": name, "args": args}},
		}
	}
	rhReply := func(id any, content string, meta map[string]any) map[string]any {
		m := map[string]any{
			"type":         "GENERIC",
			"tool_call_id": id,
			"content":      content,
		}
		for k, v := range meta {
			m[k] = v
		}
		return m
	}

	t.Run("handles_survive_volume_differences_and_reject_rewritten_or_rotated_evidence", func(t *testing.T) {
		temp := t.TempDir()
		cwd := filepath.Join(temp, "work")
		brain := filepath.Join(temp, "brain")
		sid := identity.ConvID("volume-history")
		logs := filepath.Join(brain, string(sid), ".system_generated", "logs")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(logs, 0o755); err != nil {
			t.Fatal(err)
		}
		txFile := filepath.Join(logs, "transcript.jsonl")
		content := "invoice-review = A"
		rows := []map[string]any{
			rhCall("view", "read_file", map[string]any{"Path": "ledger.txt"}),
			rhReply("view", content, nil),
			{"type": "CHECKPOINT"},
		}
		var sb strings.Builder
		for _, r := range rows {
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			sb.Write(b)
			sb.WriteByte('\n')
		}
		transcript := sb.String()
		if err := os.WriteFile(txFile, []byte(transcript), 0o644); err != nil {
			t.Fatal(err)
		}

		dbPath := filepath.Join(temp, "store.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		d := Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: temp, CwdDir: cwd},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
			DisableDefaultBrainRoots: true,
		}

		resArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": string(sid)})
		resPay := d.callResume(context.Background(), mcp.Call{
			Args: resArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800))
		if resPay.IsError {
			t.Fatalf("ctx_resume error: %s", resPay.Text)
		}
		var resDoc struct {
			Hint string `json:"hint"`
		}
		if err := json.Unmarshal([]byte(resPay.Text), &resDoc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(resDoc.Hint, "ctx_search") {
			t.Fatalf("expected hint to mention ctx_search, got %q", resDoc.Hint)
		}

		queryArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "queries": []string{"invoice-review"}})
		srchPay := d.callSearch(context.Background(), mcp.Call{
			Args: queryArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800))
		var srchDoc struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
			t.Fatal(err)
		}
		if len(srchDoc.Hits) != 1 || srchDoc.Hits[0].Snippet != content {
			t.Fatalf("expected single hit with snippet %q, got %s", content, srchPay.Text)
		}
		handleArgs, _ := json.Marshal(map[string]any{
			"cwd":      cwd,
			"sourceId": srchDoc.Hits[0].SourceID,
			"ord":      srchDoc.Hits[0].Ord,
		})

		rawMarker, ok := db.Q.GetReadHistoryMeta(string(sid))
		if !ok {
			t.Fatal("missing read_history meta")
		}
		current, ok := decodeReadHistoryMeta(rawMarker)
		if !ok || len(current.Logs) != 1 {
			t.Fatalf("invalid read_history meta: %q", rawMarker)
		}

		// Legacy marker without fileIdentity; on Windows, path stat reports dev=0.
		legacy := current
		legacy.FileIdentity = ""
		legacy.Logs = append([]readHistoryLogMeta(nil), current.Logs...)
		if runtime.GOOS == "windows" {
			var zeroDev uint64
			legacy.Logs[0].Dev = &zeroDev
		}

		for _, marker := range []readHistoryMeta{legacy, current} {
			encoded, err := encodeReadHistoryMeta(marker, time.Now().UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Q.SetReadHistoryMeta(string(sid), encoded); err != nil {
				t.Fatal(err)
			}
			expPay := d.callSearch(context.Background(), mcp.Call{
				Args: handleArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			var expDoc struct {
				Found  bool          `json:"found"`
				Chunks []store.Chunk `json:"chunks"`
			}
			if err := json.Unmarshal([]byte(expPay.Text), &expDoc); err != nil {
				t.Fatal(err)
			}
			if !expDoc.Found || len(expDoc.Chunks) == 0 || expDoc.Chunks[0].Body != content {
				t.Fatalf("expected expanded chunk %q, got %s", content, expPay.Text)
			}
		}

		var curDev uint64
		if current.Logs[0].Dev != nil {
			curDev = *current.Logs[0].Dev
		}
		otherDevice := uint64(0)
		if curDev == 0 {
			otherDevice = 1
		}
		var curIno uint64
		if current.Logs[0].Ino != nil {
			curIno = *current.Logs[0].Ino
		}
		otherIno := curIno + 65536

		for _, tc := range []struct {
			name   string
			mutate func(*readHistoryLogMeta)
		}{
			{name: "dev", mutate: func(lm *readHistoryLogMeta) { lm.Dev = &otherDevice }},
			{name: "ino", mutate: func(lm *readHistoryLogMeta) { lm.Ino = &otherIno }},
		} {
			mismatched := current
			mismatched.Logs = append([]readHistoryLogMeta(nil), current.Logs...)
			tc.mutate(&mismatched.Logs[0])
			encoded, err := encodeReadHistoryMeta(mismatched, time.Now().UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Q.SetReadHistoryMeta(string(sid), encoded); err != nil {
				t.Fatal(err)
			}
			expPay := d.callSearch(context.Background(), mcp.Call{
				Args: handleArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			var expDoc struct {
				Found bool `json:"found"`
			}
			_ = json.Unmarshal([]byte(expPay.Text), &expDoc)
			if expDoc.Found {
				t.Fatalf("%s differs from the indexed handle, expected found=false, got %s", tc.name, expPay.Text)
			}
		}

		// Restore current marker.
		encodedCur, err := encodeReadHistoryMeta(current, time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Q.SetReadHistoryMeta(string(sid), encodedCur); err != nil {
			t.Fatal(err)
		}

		// Grow the file so the same-size mtime guard cannot mask a wrong byte proof.
		if err := os.WriteFile(txFile, []byte(strings.ReplaceAll(transcript, content, "invoice-review = B")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var expAfterRewrite struct {
			Found bool `json:"found"`
		}
		_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
			Args: handleArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800)).Text), &expAfterRewrite)
		if expAfterRewrite.Found {
			t.Fatal("expected found=false after rewriting transcript")
		}
		var qAfterRewrite struct {
			TotalMatches int `json:"totalMatches"`
		}
		_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
			Args: queryArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800)).Text), &qAfterRewrite)
		if qAfterRewrite.TotalMatches != 0 {
			t.Fatalf("expected totalMatches=0 after rewrite, got %d", qAfterRewrite.TotalMatches)
		}

		// Rotate to a distinct file containing the original bytes at the original offsets.
		if err := os.Rename(txFile, filepath.Join(logs, "rotated.jsonl")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(txFile, []byte(transcript+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, marker := range []readHistoryMeta{legacy, current} {
			encoded, err := encodeReadHistoryMeta(marker, time.Now().UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Q.SetReadHistoryMeta(string(sid), encoded); err != nil {
				t.Fatal(err)
			}
			var expRot struct {
				Found bool `json:"found"`
			}
			_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
				Args: handleArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800)).Text), &expRot)
			if expRot.Found {
				t.Fatal("expected found=false after file rotation")
			}
			var qRot struct {
				TotalMatches int `json:"totalMatches"`
			}
			_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
				Args: queryArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800)).Text), &qRot)
			if qRot.TotalMatches != 0 {
				t.Fatalf("expected totalMatches=0 after file rotation, got %d", qRot.TotalMatches)
			}
		}
	})

	t.Run("ctx_search_pages_current_fts_and_delivered_reads_preserving_privacy_and_handles", func(t *testing.T) {
		temp := t.TempDir()
		cwd := filepath.Join(temp, "repo")
		brain := filepath.Join(temp, "brain")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		ledgerPath := filepath.Join(cwd, "ledger.txt")
		if err := os.WriteFile(ledgerPath, []byte("invoice-freeze = CURRENT"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, ".antigravityignore"), []byte("restricted.txt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dbPath := filepath.Join(temp, "store.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sid := identity.ConvID("owned-history")
		other := identity.ConvID("sibling-history")
		writeSteps := func(id identity.ConvID, filename string, steps []map[string]any) string {
			logs := filepath.Join(brain, string(id), ".system_generated", "logs")
			if err := os.MkdirAll(logs, 0o755); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(logs, filename)
			var sb strings.Builder
			for i, s := range steps {
				row := map[string]any{
					"step_index": i,
					"created_at": time.Date(2024, 7, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
				}
				for k, v := range s {
					row[k] = v
				}
				b, err := json.Marshal(row)
				if err != nil {
					t.Fatal(err)
				}
				sb.Write(b)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(out, []byte(sb.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			return out
		}
		own := func(name string, args map[string]any, value string, meta map[string]any) []map[string]any {
			return []map[string]any{
				rhCall(value, name, args),
				rhReply(value, "invoice-freeze = "+value, meta),
			}
		}
		absPath := ledgerPath
		if runtime.GOOS == "windows" {
			absPath = strings.ToUpper(ledgerPath)
		}
		native := own("view_file", map[string]any{"AbsolutePath": absPath, "StartLine": 4, "EndLine": 4}, "OLD-NATIVE", nil)
		leaked := "HIDDEN"
		checkpoint := map[string]any{
			"type":       "CHECKPOINT",
			"created_at": "2024-08-01T00:00:00Z",
			"content":    "# Resuming from a compaction",
		}
		var compactSteps []map[string]any
		compactSteps = append(compactSteps, native...)
		compactSteps = append(compactSteps, checkpoint)
		compactSteps = append(compactSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-AFTER", nil)...)
		compact := writeSteps(sid, "transcript.jsonl", compactSteps)

		var fullSteps []map[string]any
		fullSteps = append(fullSteps, native...)
		fullSteps = append(fullSteps,
			rhCall("slice", "read_slices", map[string]any{"lineRanges": []string{"ledger.txt:1-2"}}),
			rhReply("slice", "## Slice: ledger.txt (2 lines)\n--- L1-L2 (of 2) ---\n1: invoice-freeze = OLD-SLICES", nil),
			rhCall("wrong-file", "read_slices", map[string]any{"lineRanges": []string{"ledger.txt:1-1"}}),
			rhReply("wrong-file", "## Slice: .env (1 lines)\n1: invoice-freeze = HIDDEN-UNDECLARED", nil),
			rhCall(nil, "read_file", map[string]any{"Path": ledgerPath}),
			rhReply(nil, "invoice-freeze = OLD-ANONYMOUS-PAIR", map[string]any{"type": "TOOL_RESULT"}),
			rhCall(nil, "read_file", map[string]any{"Path": ledgerPath}),
			rhReply(nil, "invoice-freeze = "+leaked+"-AMBIGUOUS-GENERIC", nil),
		)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": ".env"}, leaked+"-ENV", nil)...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": "restricted.txt"}, leaked+"-IGNORED", nil)...)
		fullSteps = append(fullSteps, own("read_slices", map[string]any{"lineRanges": []string{"ledger.txt:3-4", ".env:1"}}, leaked+"-MIXED", nil)...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": filepath.Join(temp, "outside.txt")}, leaked+"-OUTSIDE", nil)...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-ERROR", map[string]any{"isError": true})...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-CANCEL", map[string]any{"cancelled": true})...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-SUBAGENT", map[string]any{"subagent": true})...)
		fullSteps = append(fullSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-FOREIGN", map[string]any{"conversation_id": string(other)})...)
		fullSteps = append(fullSteps,
			rhCall("wrong", "read_file", map[string]any{"Path": ledgerPath}),
			rhReply("other", "invoice-freeze = "+leaked+"-UNPAIRED", nil),
			rhCall("waiting", "read_file", map[string]any{"Path": ledgerPath}),
			map[string]any{"type": "USER_INPUT", "content": "interrupted"},
			rhReply("waiting", "invoice-freeze = "+leaked+"-STALE", nil),
			rhCall("redact", "read_file", map[string]any{"Path": ledgerPath}),
			rhReply("redact", "invoice-freeze api_key=synthetic_secret_abcdef012345", nil),
			rhCall("undated", "view_file", map[string]any{"Path": ledgerPath}),
			rhReply("undated", leaked+" invoice-freeze no time", map[string]any{"created_at": nil}),
			rhCall("late", "view_file", map[string]any{"Path": ledgerPath}),
			rhReply("late", leaked+" invoice-freeze later", map[string]any{"created_at": "2024-09-01T00:00:00Z"}),
		)
		full := writeSteps(sid, "transcript_full.jsonl", fullSteps)

		var siblingSteps []map[string]any
		siblingSteps = append(siblingSteps, own("read_file", map[string]any{"Path": ledgerPath}, leaked+"-SIBLING", nil)...)
		siblingSteps = append(siblingSteps, checkpoint)
		writeSteps(other, "transcript.jsonl", siblingSteps)

		makeDeps := func() Deps {
			return Deps{
				Store:                    func() (*store.DB, error) { return db, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: temp, CwdDir: cwd},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}
		}
		d := makeDeps()
		callSearch := func(direct identity.ConvID, args map[string]any) string {
			if _, hasCwd := args["cwd"]; !hasCwd {
				args["cwd"] = cwd
			}
			b, _ := json.Marshal(args)
			return d.callSearch(context.Background(), mcp.Call{
				Args: b,
				Meta: mcp.Meta{ConversationID: string(direct)},
			}).Fit(utf8cap.Budget(8800)).Text
		}
		callResume := func(direct identity.ConvID) struct {
			Hint string `json:"hint"`
		} {
			b, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": string(sid)})
			pay := d.callResume(context.Background(), mcp.Call{
				Args: b,
				Meta: mcp.Meta{ConversationID: string(direct)},
			}).Fit(utf8cap.Budget(8800))
			var out struct {
				Hint string `json:"hint"`
			}
			_ = json.Unmarshal([]byte(pay.Text), &out)
			return out
		}

		curContent, err := os.ReadFile(ledgerPath)
		if err != nil {
			t.Fatal(err)
		}
		curRef, err := db.IndexContent(store.IndexInput{
			SessionID: identity.SessionID(sid),
			Worktree:  cwd,
			Label:     "current",
			Content:   string(curContent),
		})
		if err != nil {
			t.Fatal(err)
		}

		// Ordinary queries before ctx_resume do not scan the transcript.
		var preDoc struct {
			TotalMatches int `json:"totalMatches"`
		}
		_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}})), &preDoc)
		if preDoc.TotalMatches != 1 {
			t.Fatalf("ordinary queries must not scan transcript: got totalMatches=%d", preDoc.TotalMatches)
		}

		if res := callResume(sid); !strings.Contains(res.Hint, "ctx_search") {
			t.Fatalf("expected ctx_resume hint to mention ctx_search, got %q", res.Hint)
		}
		marker, _ := db.Q.GetReadHistoryMeta(string(sid))
		if regexp.MustCompile(`ledger|OLD-|invoice|synthetic_secret`).MatchString(marker) {
			t.Fatalf("read_history marker leaked sensitive text: %s", marker)
		}

		fFull, err := os.OpenFile(full, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fFull.WriteString(`{"type":"USER_INPUT","content":"ordinary follow-up"}` + "\n")
		_ = fFull.Close()

		firstRaw := callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}, "limit": 1})
		var firstDoc struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(firstRaw), &firstDoc); err != nil {
			t.Fatal(err)
		}
		if len(firstDoc.Hits) != 1 || firstDoc.Hits[0].SourceID != curRef.SourceID || firstDoc.TotalMatches != 5 {
			t.Fatalf("expected current hit first and totalMatches=5, got %s", firstRaw)
		}

		restRaw := callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}, "offset": 1, "limit": 10})
		var restDoc struct {
			Returned int         `json:"returned"`
			Hits     []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(restRaw), &restDoc); err != nil {
			t.Fatal(err)
		}
		if restDoc.Returned != 4 {
			t.Fatalf("expected returned=4, got %s", restRaw)
		}
		for _, want := range []string{"OLD-NATIVE", "OLD-SLICES", "OLD-ANONYMOUS-PAIR"} {
			if !strings.Contains(restRaw, want) {
				t.Fatalf("expected %q in rest hits: %s", want, restRaw)
			}
		}
		if regexp.MustCompile(`HIDDEN|synthetic_secret|CURRENT`).MatchString(restRaw) {
			t.Fatalf("leaked forbidden content in rest hits: %s", restRaw)
		}

		var oldHit *store.Hit
		for i := range restDoc.Hits {
			if strings.Contains(restDoc.Hits[i].Snippet, "OLD-NATIVE") {
				oldHit = &restDoc.Hits[i]
				break
			}
		}
		if oldHit == nil {
			t.Fatalf("missing OLD-NATIVE hit in %s", restRaw)
		}
		if exp := callSearch(sid, map[string]any{"sourceId": oldHit.SourceID, "ord": oldHit.Ord}); !strings.Contains(exp, "OLD-NATIVE") {
			t.Fatalf("expected expanded handle to contain OLD-NATIVE, got %s", exp)
		}
		for _, srcID := range []string{oldHit.SourceID, curRef.SourceID} {
			var doc struct {
				TotalMatches int `json:"totalMatches"`
			}
			_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}, "sourceId": srcID})), &doc)
			if doc.TotalMatches != 1 {
				t.Fatalf("expected totalMatches=1 for sourceId=%s, got %d", srcID, doc.TotalMatches)
			}
		}

		for _, scope := range []string{"all", "worktree"} {
			var qDoc struct {
				TotalMatches int `json:"totalMatches"`
			}
			_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}, "scope": scope})), &qDoc)
			if qDoc.TotalMatches != 1 {
				t.Fatalf("expected scope=%s totalMatches=1, got %d", scope, qDoc.TotalMatches)
			}
			var hDoc struct {
				Found bool `json:"found"`
			}
			_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"sourceId": oldHit.SourceID, "ord": oldHit.Ord, "scope": scope})), &hDoc)
			if hDoc.Found {
				t.Fatalf("expected scope=%s handle lookup found=false", scope)
			}
		}

		for _, tc := range []struct {
			name   string
			direct identity.ConvID
			args   map[string]any
		}{
			{name: "wrong_cwd", direct: sid, args: map[string]any{"cwd": temp, "sourceId": oldHit.SourceID, "ord": oldHit.Ord}},
			{name: "sibling_conv", direct: other, args: map[string]any{"sourceId": oldHit.SourceID, "ord": oldHit.Ord}},
			{name: "null_conv", direct: "", args: map[string]any{"sourceId": oldHit.SourceID, "ord": oldHit.Ord}},
		} {
			var doc struct {
				Found bool `json:"found"`
			}
			_ = json.Unmarshal([]byte(callSearch(tc.direct, tc.args)), &doc)
			if doc.Found {
				t.Fatalf("%s expected found=false", tc.name)
			}
		}

		var secDoc struct {
			TotalMatches int `json:"totalMatches"`
		}
		_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"queries": []string{"synthetic_secret_abcdef012345"}})), &secDoc)
		if secDoc.TotalMatches != 0 {
			t.Fatalf("expected secret query totalMatches=0, got %d", secDoc.TotalMatches)
		}

		fullRaw, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(strings.ReplaceAll(string(fullRaw), "OLD-SLICES", "NEW-SLICES")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		afterRep := callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}})
		if regexp.MustCompile(`OLD-SLICES|NEW-SLICES`).MatchString(afterRep) {
			t.Fatalf("replaced slice should not appear: %s", afterRep)
		}

		// Direct session visiting a second workspace makes unattributed relative paths ambiguous.
		fComp, err := os.OpenFile(compact, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fComp.WriteString(fmt.Sprintf(`{"type":"USER_INPUT","cwd":%q,"content":"switch workspaces"}`+"\n", temp))
		_ = fComp.Close()
		callResume(sid)
		afterSwitch := callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}})
		if regexp.MustCompile(`OLD-SLICES|NEW-SLICES`).MatchString(afterSwitch) {
			t.Fatalf("relative slice should remain excluded after workspace switch: %s", afterSwitch)
		}
		if !strings.Contains(afterSwitch, "OLD-NATIVE") {
			t.Fatalf("expected OLD-NATIVE to survive workspace switch: %s", afterSwitch)
		}

		if _, err := db.Purge(store.PurgeSpec{Scope: store.PurgeWorktree, Worktree: cwd}); err != nil {
			t.Fatal(err)
		}
		if _, ok := db.Q.GetReadHistoryMeta(string(sid)); ok {
			t.Fatal("expected read_history meta to be cleared on worktree purge")
		}
		callResume(sid)
		if err := os.WriteFile(compact, []byte(`{"type":"USER_INPUT","content":"no checkpoint"}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if res := callResume(sid); res.Hint != "" {
			t.Fatalf("expected empty hint when no checkpoint, got %q", res.Hint)
		}
		var zeroDoc struct {
			TotalMatches int `json:"totalMatches"`
		}
		_ = json.Unmarshal([]byte(callSearch(sid, map[string]any{"queries": []string{"invoice-freeze"}})), &zeroDoc)
		if zeroDoc.TotalMatches != 0 {
			t.Fatalf("expected totalMatches=0 with no checkpoint, got %d", zeroDoc.TotalMatches)
		}
		if _, err := db.Purge(store.PurgeSpec{Scope: store.PurgeSession, SessionID: identity.SessionID(sid)}); err != nil {
			t.Fatal(err)
		}
		if _, ok := db.Q.GetReadHistoryMeta(string(sid)); ok {
			t.Fatal("expected read_history meta to be cleared on session purge")
		}
	})

	t.Run("measured_primary_context_drop_recovers_read_and_delivered_parent_reports", func(t *testing.T) {
		root := t.TempDir()
		cwd := filepath.Join(root, "work")
		brain := filepath.Join(root, "brain")
		sid := identity.ConvID("parent-routes")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		dbPath := filepath.Join(root, "store.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		d := Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: root, CwdDir: cwd},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
			DisableDefaultBrainRoots: true,
		}
		writeRows := func(id string, rows []map[string]any) {
			logs := filepath.Join(brain, id, ".system_generated", "logs")
			if err := os.MkdirAll(logs, 0o755); err != nil {
				t.Fatal(err)
			}
			var sb strings.Builder
			for i, row := range rows {
				m := map[string]any{"step_index": i}
				for k, v := range row {
					m[k] = v
				}
				b, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				sb.Write(b)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte(sb.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		usage := func(inputTokens, cacheReadTokens int, extra map[string]any) map[string]any {
			m := map[string]any{
				"type":              "PLANNER_RESPONSE",
				"input_tokens":      inputTokens,
				"cache_read_tokens": cacheReadTokens,
				"output_tokens":     90,
				"model":             "same",
			}
			for k, v := range extra {
				m[k] = v
			}
			return m
		}
		delegate := func(id string) map[string]any {
			return map[string]any{"id": id, "name": "invoke_subagent", "args": map[string]any{"TypeName": "research"}}
		}
		report := func(callID, child, summary string, meta map[string]any) map[string]any {
			m := map[string]any{
				"type": "TOOL_RESULT",
				"tool_result": map[string]any{
					"conversationId": child,
					"summary":        summary,
				},
			}
			for k, v := range meta {
				m[k] = v
			}
			return rhReply(callID, summary, m)
		}
		sent := func(sender, body string, meta map[string]any) map[string]any {
			m := map[string]any{
				"type":    "SYSTEM_MESSAGE",
				"source":  "SYSTEM",
				"content": "[Message] timestamp=2026-12-01T09:00:00Z sender=" + sender + " priority=MESSAGE_PRIORITY_HIGH content=" + body,
			}
			for k, v := range meta {
				m[k] = v
			}
			return m
		}

		route := "carrier-hold"
		valA := route + " site=west rule=ALLOW ref=R-555; never modify TOOLONLY.md"
		valB := route + " site=east rule=DENY ref=R-914"
		later := route + " site=north rule=CHECK ref=R-864"
		old := route + " last_read=R-737"
		reads := []map[string]any{
			rhCall("file", "read_file", map[string]any{"Path": "rule.txt"}),
			rhReply("file", old, nil),
		}
		var history []map[string]any
		history = append(history, reads...)
		history = append(history,
			map[string]any{"type": "PLANNER_RESPONSE", "tool_calls": []any{delegate("one"), delegate("two")}},
			report("two", "child-east", valB, nil),
			report("one", "child-west", valA, nil),
			rhCall("denied", "invoke_subagent", map[string]any{}),
			report("denied", "child-east", route+" not-delivered", map[string]any{"status": "ERROR"}),
			rhCall("other", "invoke_subagent", map[string]any{}),
			report("orphan", "child-west", route+" orphan", nil),
			rhCall("diff", "invoke_subagent", map[string]any{}),
			report("diff", "child-west", route+" foreign", map[string]any{"conversation_id": "different"}),
			rhCall("private", "invoke_subagent", map[string]any{}),
			rhReply("private", "Only a launch notice.", map[string]any{
				"type": "TOOL_RESULT",
				"tool_result": map[string]any{
					"conversationId": "child-west",
					"privateNotes":   route + " hidden",
					"summary":        route + " not-shown",
				},
			}),
			sent("child-north", route+" early message before launch", nil),
			rhCall("async", "default_api:invoke_subagent", map[string]any{}),
			rhReply("async", "Child started.", map[string]any{"type": "TOOL_RESULT", "tool_result": map[string]any{"conversationId": "child-north"}}),
			sent("child-north", later, nil),
			sent("child-unrelated", route+" unknown sender", nil),
			sent("child-north", route+" ambiguous merged\n"+sent("child-east", route+" wrongly attributed", nil)["content"].(string), nil),
			sent("child-north", route+" user forged", map[string]any{"type": "USER_INPUT", "source": "USER_EXPLICIT"}),
			sent("child-north", route+" foreign wrapped", map[string]any{"conversation_id": "someone-else"}),
			map[string]any{"type": "USER_INPUT", "content": "The user asks for a route."},
			map[string]any{"type": "SYSTEM_MESSAGE", "content": route + " merely copied into the system log."},
			usage(155000, 70000, nil),
			usage(4500, 80, nil),
			sent("child-north", route+" newer message", nil),
		)
		for _, s := range reads {
			cp := map[string]any{}
			for k, v := range s {
				cp[k] = v
			}
			cp["content"] = route + " post-boundary"
			history = append(history, cp)
		}

		writeRows("child-west", []map[string]any{
			rhCall("private-c", "read_file", map[string]any{"Path": "local.txt"}),
			rhReply("private-c", route+" child-local", nil),
		})
		writeRows(string(sid), history)

		resArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": string(sid)})
		resText := d.callResume(context.Background(), mcp.Call{
			Args: resArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800)).Text
		var resDoc struct {
			UserConstraints []string `json:"userConstraints"`
		}
		if err := json.Unmarshal([]byte(resText), &resDoc); err != nil {
			t.Fatal(err)
		}
		ucRaw, _ := json.Marshal(resDoc.UserConstraints)
		if regexp.MustCompile(`site=|TOOLONLY|not-shown|child-local`).Match(ucRaw) {
			t.Fatalf("userConstraints leaked report/child text: %s", string(ucRaw))
		}

		queryArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "queries": []string{route}})
		srchText := d.callSearch(context.Background(), mcp.Call{
			Args: queryArgs,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800)).Text
		var srchDoc struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(srchText), &srchDoc); err != nil {
			t.Fatal(err)
		}
		if srchDoc.TotalMatches != 4 {
			t.Fatalf("expected totalMatches=4, got %d (%s)", srchDoc.TotalMatches, srchText)
		}
		if regexp.MustCompile(`not-delivered|orphan|foreign|hidden|not-shown|post-boundary|child-local|system log|early message|newer message|user forged|unknown sender|ambiguous merged|wrongly attributed`).MatchString(srchText) {
			t.Fatalf("leaked excluded content in search results: %s", srchText)
		}

		for _, pair := range [][2]string{{"child-east", valB}, {"child-west", valA}, {"child-north", later}} {
			child, value := pair[0], pair[1]
			var hit *store.Hit
			for i := range srchDoc.Hits {
				if strings.Contains(srchDoc.Hits[i].Snippet, value) {
					hit = &srchDoc.Hits[i]
					break
				}
			}
			if hit == nil || !strings.Contains(hit.Title, child) || !regexp.MustCompile(`(?i)subagent report`).MatchString(hit.Title) {
				t.Fatalf("missing or malformed hit for %s: %+v", child, hit)
			}
			hArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "sourceId": hit.SourceID, "ord": hit.Ord})
			if exp := d.callSearch(context.Background(), mcp.Call{
				Args: hArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800)).Text; !strings.Contains(exp, value) {
				t.Fatalf("expected expanded report for %s to contain %q, got %s", child, value, exp)
			}
			var childExp struct {
				Found bool `json:"found"`
			}
			_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
				Args: hArgs,
				Meta: mcp.Meta{ConversationID: child},
			}).Fit(utf8cap.Budget(8800)).Text), &childExp)
			if childExp.Found {
				t.Fatalf("child %s must not be able to expand parent report handle", child)
			}
		}

		foundOld := false
		for _, h := range srchDoc.Hits {
			if strings.Contains(h.Snippet, old) {
				foundOld = true
				break
			}
		}
		if !foundOld {
			t.Fatalf("expected pre-drop read %q in hits: %s", old, srchText)
		}

		controls := [][]map[string]any{
			{usage(155000, 70000, nil), usage(4500, 80, map[string]any{"subagent": true})},
			{usage(155000, 70000, nil), usage(4500, 80, map[string]any{"status": "FAILED"})},
			{usage(155000, 70000, nil), usage(225000, 0, nil)},
			{usage(155000, 70000, nil), usage(4500, 80, map[string]any{"model": "different"})},
			{usage(155000, 70000, map[string]any{"step_index": 9}), usage(4500, 80, map[string]any{"step_index": 9})},
		}
		for i, ctrl := range controls {
			rows := append([]map[string]any{}, reads...)
			rows = append(rows, ctrl...)
			writeRows(string(sid), rows)
			d.callResume(context.Background(), mcp.Call{
				Args: resArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			var cDoc struct {
				TotalMatches int `json:"totalMatches"`
			}
			_ = json.Unmarshal([]byte(d.callSearch(context.Background(), mcp.Call{
				Args: queryArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800)).Text), &cDoc)
			if cDoc.TotalMatches != 0 {
				t.Fatalf("negative control %d expected totalMatches=0, got %d", i, cDoc.TotalMatches)
			}
		}
	})
}
