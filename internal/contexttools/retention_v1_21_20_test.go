package contexttools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestSearchChunkWindowByteOffsetLosslessContinuation(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Build a single chunk with multibyte UTF-8 exceeding a tight wire budget.
	bigBody := strings.Repeat("中文測試資料塊-", 300) + "END_MARKER_OK"
	src := handoff.UserInstructionSource{
		SourceID: "user-instructions:test-lossless",
		Label:    "User instructions",
		Chunks: []handoff.InstructionChunk{
			{Ord: 0, Title: "User instruction 1", Body: bigBody},
		},
	}
	win, ok := handoff.InstructionWindow(src, 0, 0)
	if !ok {
		t.Fatal("expected instruction window")
	}

	// Reassemble full body across byteOffset continuations under a 1600-byte budget.
	var reassembled strings.Builder
	var off *int
	for iter := 0; iter < 20; iter++ {
		p := buildChunkWindowReply(&win, 0, off).Fit(utf8cap.Budget(1600))
		if p.IsError {
			t.Fatalf("iter %d unexpected error: %s", iter, p.Text)
		}
		var doc struct {
			Truncated      bool          `json:"truncated"`
			NextByteOffset int           `json:"nextByteOffset"`
			Chunks         []store.Chunk `json:"chunks"`
		}
		if err := json.Unmarshal([]byte(p.Text), &doc); err != nil {
			t.Fatalf("unmarshal iter %d: %v", iter, err)
		}
		if len(doc.Chunks) != 1 {
			t.Fatalf("expected 1 chunk, got %d", len(doc.Chunks))
		}
		reassembled.WriteString(doc.Chunks[0].Body)
		if !doc.Truncated {
			break
		}
		next := doc.NextByteOffset
		off = &next
	}
	if reassembled.String() != bigBody {
		t.Fatalf("lossless byteOffset continuation mismatch: got len=%d want len=%d", reassembled.Len(), len(bigBody))
	}

	// Invalid mid-UTF-8 byteOffset MUST return error.
	badOff := 1 // inside 3-byte UTF-8 '中'
	badPayload := buildChunkWindowReply(&win, 0, &badOff).Fit(utf8cap.Budget(4000))
	if !badPayload.IsError || !strings.Contains(badPayload.Text, "UTF-8 boundary") {
		t.Fatalf("expected UTF-8 boundary error, got %+v", badPayload)
	}
}

func TestSearchUserInstructionsHostIdentityProtection(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cache := newIssuedInstructionCache()
	src := handoff.BuildInstructionSource("conv-A", ws, []string{"Do not push to main"}, false)
	d := Deps{
		Store:              func() (*store.DB, error) { return db, nil },
		Env:                &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: ws, CwdDir: ws},
		issuedInstructions: cache,
	}
	cache.Put(src, identity.ConvID("conv-A"), d.now())

	// Same host identity succeeds.
	argsJSON, _ := json.Marshal(map[string]any{
		"cwd":      ws,
		"sourceId": src.SourceID,
		"ord":      0,
	})
	rep := d.callSearch(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: "conv-A"},
	}).Fit(utf8cap.Budget(8800))
	if rep.IsError || !strings.Contains(rep.Text, "Do not push to main") {
		t.Fatalf("expected conv-A to read own instructions, got %+v", rep)
	}

	// Different host identity passing args.sessionId="conv-A" MUST NOT spoof conv-A.
	spoofArgs, _ := json.Marshal(map[string]any{
		"cwd":       ws,
		"sourceId":  src.SourceID,
		"ord":       0,
		"sessionId": "conv-A",
	})
	spoofRep := d.callSearch(context.Background(), mcp.Call{
		Args: spoofArgs,
		Meta: mcp.Meta{ConversationID: "conv-B"},
	}).Fit(utf8cap.Budget(8800))
	if strings.Contains(spoofRep.Text, "Do not push to main") {
		t.Fatalf("cross-session spoof must not leak conv-A instructions: %s", spoofRep.Text)
	}
}
