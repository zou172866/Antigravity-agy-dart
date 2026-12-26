package contexttools

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/mcp"
	"agy-dart/internal/security"
	"agy-dart/internal/sqlite"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func encodeUTF16LEBOM(s string) []byte {
	runes := []rune(s)
	out := make([]byte, 2, 2+len(runes)*2)
	out[0] = 0xFF
	out[1] = 0xFE
	for _, r := range runes {
		var buf [2]byte
		binary.LittleEndian.PutUint16(buf[:], uint16(r))
		out = append(out, buf[:]...)
	}
	return out
}

func TestPR12JITSearchFreshnessReverseEncodingsAndANSI(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)

	// Workspace-local tighten-only config + rejected loosening.
	wsCfgDir := filepath.Join(h.wsDir, ".agy-dart")
	if err := os.MkdirAll(wsCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCfgDir, "config.json"), []byte(`{
		"maxReadBytes": 16384,
		"maxDatabaseSizeMB": 128,
		"secretRedaction": false,
		"execEnvAllowlist": ["AWS_SECRET_ACCESS_KEY"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock FetchText for URL JIT search + SSRF check.
	h.deps.FetchText = func(_ context.Context, rawURL string, lim security.FetchLimits) (string, error) {
		if strings.Contains(rawURL, "127.0.0.1") && !lim.AllowPrivate {
			return "", fmt.Errorf("blocked private URL %s", rawURL)
		}
		return "Remote guide: \x1b[31msk-ant-api03-abcdefghijklmnopqrstuvwxyz123456\x1b[0m jit_url_needle_token", nil
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	// 1. UTF-16 LE BOM + ANSI secret via ctx_index.
	utf16Path := filepath.Join(h.wsDir, "notes-utf16.txt")
	utf16Secret := "sk-ant-api03-utf16secretvalue1234567890abcd"
	if err := os.WriteFile(utf16Path, encodeUTF16LEBOM("UTF16_NEEDLE_OK \x1b[32m"+utf16Secret+"\x1b[0m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idxUTF16, _, _ := pc.callTool("ctx_index", map[string]any{"cwd": h.wsDir, "path": "notes-utf16.txt"}, nil)
	if idxUTF16["sourceId"].(string) == "" {
		t.Fatalf("expected sourceId for UTF-16 file")
	}

	// Verify ANSI secret was stripped and redacted before SQLite persistence.
	srchUTF16, _, rawUTF16 := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"queries": []string{"UTF16_NEEDLE_OK"},
	}, nil)
	if int(srchUTF16["returned"].(float64)) != 1 || strings.Contains(rawUTF16, utf16Secret) || strings.Contains(rawUTF16, "\x1b[") {
		t.Fatalf("UTF-16 search leaked secret or ANSI or missed needle: %s", rawUTF16)
	}

	// 2. GB18030 file via JIT ctx_search(path).
	gbPath := filepath.Join(h.wsDir, "gb18030.txt")
	gbBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("中文編碼測試 gb18030_jit_needle\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gbPath, gbBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	srchGB, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "gb18030.txt",
		"queries": []string{"gb18030_jit_needle"},
	}, nil)
	if int(srchGB["returned"].(float64)) != 1 {
		t.Fatalf("expected GB18030 JIT hit, got %v", srchGB)
	}

	// 3. JIT freshness: unchanged file reuses sourceId; modified file re-indexes cleanly.
	codePath := filepath.Join(h.wsDir, "service.go")
	if err := os.WriteFile(codePath, []byte("package svc\n\nfunc FirstVersion() string {\n\treturn \"jit_fresh_v1\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s1, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "service.go",
		"queries": []string{"jit_fresh_v1"},
	}, nil)
	hits1 := s1["hits"].([]any)
	if len(hits1) != 1 {
		t.Fatalf("expected 1 hit for v1, got %v", s1)
	}
	firstSrcID := hits1[0].(map[string]any)["sourceId"].(string)
	if hits1[0].(map[string]any)["context"] != "func FirstVersion" {
		t.Fatalf("expected semantic context func FirstVersion, got %v", hits1[0])
	}

	// Second call on unchanged file must reuse same sourceId.
	s1b, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "service.go",
		"queries": []string{"jit_fresh_v1"},
	}, nil)
	hits1b := s1b["hits"].([]any)
	if hits1b[0].(map[string]any)["sourceId"].(string) != firstSrcID {
		t.Fatalf("expected unchanged file to reuse sourceId %s", firstSrcID)
	}

	// Modify file on disk -> old v1 token gone, new v2 token found!
	if err := os.WriteFile(codePath, []byte("package svc\n\nfunc SecondVersion() string {\n\treturn \"jit_fresh_v2\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s2Old, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "service.go",
		"queries": []string{"jit_fresh_v1"},
	}, nil)
	if int(s2Old["returned"].(float64)) != 0 {
		t.Fatalf("expected stale v1 token cleared after re-index, got %v", s2Old)
	}
	s2New, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "service.go",
		"queries": []string{"jit_fresh_v2"},
	}, nil)
	if int(s2New["returned"].(float64)) != 1 {
		t.Fatalf("expected v2 hit after file update, got %v", s2New)
	}

	// 4. Multi-path array (file + URL) in one call, plus ANSI secret redaction on URL.
	multiRes, _, multiRaw := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    []string{"service.go", "https://example.com/docs/jit"},
		"queries": []string{"jit_fresh_v2", "jit_url_needle_token"},
		"limit":   10,
	}, nil)
	if int(multiRes["returned"].(float64)) < 2 || strings.Contains(multiRaw, "abcdefghijklmnopqrstuvwxyz123456") {
		t.Fatalf("expected multi-path hits with redacted URL secret, got %s", multiRaw)
	}

	// SSRF private URL blocked in JIT path.
	ssrfResp, _ := pc.call("tools/call", map[string]any{
		"name":      "ctx_search",
		"arguments": map[string]any{"cwd": h.wsDir, "path": "http://127.0.0.1:9000/admin", "queries": []string{"admin"}},
	})
	if isErr, _ := ssrfResp["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected SSRF private URL blocked in ctx_search(path)")
	}

	// 5. Reverse chronological log search.
	logPath := filepath.Join(h.wsDir, "events.log")
	var logBuf strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&logBuf, "2026-12-10 12:%02d:00 ERROR tail_order_needle seq_%02d %s\n", i, i, strings.Repeat("padding ", 20))
	}
	if err := os.WriteFile(logPath, []byte(logBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	revRes, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "events.log",
		"queries": []string{"tail_order_needle"},
		"reverse": true,
		"limit":   10,
	}, nil)
	if revRes["reverse"] != true {
		t.Fatalf("expected reverse=true in response: %v", revRes)
	}
	revHits := revRes["hits"].([]any)
	if len(revHits) < 2 {
		t.Fatalf("expected >=2 reverse log hits, got %v", revRes)
	}
	firstOrd := int(revHits[0].(map[string]any)["ord"].(float64))
	lastOrd := int(revHits[len(revHits)-1].(map[string]any)["ord"].(float64))
	if firstOrd <= lastOrd {
		t.Fatalf("expected descending ord in reverse search, got first=%d last=%d", firstOrd, lastOrd)
	}

	// 6. Oversized directory breakdown (`oversizedDirs`).
	bigDir := filepath.Join(h.wsDir, "many")
	for _, sub := range []string{"alpha", "beta"} {
		subDir := filepath.Join(bigDir, sub)
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 60; i++ {
			if err := os.WriteFile(filepath.Join(subDir, fmt.Sprintf("f%02d.txt", i)), []byte(fmt.Sprintf("dir_needle_%s_%d %s\n", sub, i, strings.Repeat("d", 100))), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	dirRes, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "many",
		"queries": []string{"dir_needle_alpha_0"},
	}, nil)
	oversized, ok := dirRes["oversizedDirs"].([]any)
	if !ok || len(oversized) < 2 {
		t.Fatalf("expected oversizedDirs breakdown when >100 files, got %v", dirRes)
	}

	// 7. ctx_execute strips ANSI before redaction (output + SQLite).
	execSecret := "ghp_0123456789abcdef0123456789abcdef0123"
	var cmdCode string
	if runtime.GOOS == "windows" {
		cmdCode = fmt.Sprintf("$e=[char]27; Write-Output \"EXEC_ANSI_NEEDLE $e[31m%s$e[0m\"", execSecret)
		_, _, execRaw := pc.callTool("ctx_execute", map[string]any{
			"cwd":      h.wsDir,
			"language": "powershell",
			"code":     cmdCode,
		}, nil)
		if strings.Contains(execRaw, execSecret) {
			t.Fatalf("ctx_execute leaked ANSI secret: %s", execRaw)
		}
	} else {
		cmdCode = fmt.Sprintf("printf 'EXEC_ANSI_NEEDLE \\033[31m%s\\033[0m\\n'", execSecret)
		_, _, execRaw := pc.callTool("ctx_execute", map[string]any{
			"cwd":      h.wsDir,
			"language": "shell",
			"code":     cmdCode,
		}, nil)
		if strings.Contains(execRaw, execSecret) {
			t.Fatalf("ctx_execute leaked ANSI secret: %s", execRaw)
		}
	}
	srchExec, _, srchExecRaw := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"queries": []string{"EXEC_ANSI_NEEDLE"},
	}, nil)
	if int(srchExec["returned"].(float64)) < 1 || strings.Contains(srchExecRaw, execSecret) {
		t.Fatalf("SQLite stored unredacted ANSI secret or missed needle: %s", srchExecRaw)
	}

	// 8. ctx_doctor reports maxDatabaseSizeMB (workspace override rejected) and workspace overrides + rejections.
	docRes, _, _ := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	docObj := docRes["doctor"].(map[string]any)
	if int(docObj["maxDatabaseSizeMB"].(float64)) != 500 {
		t.Fatalf("expected maxDatabaseSizeMB=500 (workspace override rejected), got %v", docObj)
	}
	cfgObj := docRes["config"].(map[string]any)
	wsObj := cfgObj["workspace"].(map[string]any)
	if wsObj["loaded"] != true {
		t.Fatalf("expected workspace config loaded=true, got %v", wsObj)
	}
	applied := wsObj["applied"].([]any)
	rejected := wsObj["rejected"].([]any)
	if len(applied) == 0 || len(rejected) < 3 {
		t.Fatalf("expected workspace applied and >=3 rejected in ctx_doctor, got applied=%v rejected=%v", applied, rejected)
	}

	// 9. ctx_purge with stale/deleted file pruning.
	if err := os.Remove(gbPath); err != nil {
		t.Fatal(err)
	}
	purgeRes, _, _ := pc.callTool("ctx_purge", map[string]any{"cwd": h.wsDir, "scope": "stale", "vacuum": true}, nil)
	if purgeRes["ok"] != true {
		t.Fatalf("ctx_purge failed: %v", purgeRes)
	}
	_ = json.RawMessage(nil)
}

func TestPR12F1JITIsolationIdenticalFilesAndCtxIndex(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	// 1. Two identical files a/__init__.py and b/__init__.py.
	dirA := filepath.Join(h.wsDir, "pkg_a")
	dirB := filepath.Join(h.wsDir, "pkg_b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(dirA, "__init__.py")
	fileB := filepath.Join(dirB, "__init__.py")
	origInit := "SHARED_INIT_TOKEN = 'v1'\n"
	if err := os.WriteFile(fileA, []byte(origInit), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte(origInit), 0o644); err != nil {
		t.Fatal(err)
	}

	resA1, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pkg_a/__init__.py",
		"queries": []string{"SHARED_INIT_TOKEN"},
	}, nil)
	resB1, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pkg_b/__init__.py",
		"queries": []string{"SHARED_INIT_TOKEN"},
	}, nil)
	hitsA1 := resA1["hits"].([]any)
	hitsB1 := resB1["hits"].([]any)
	if len(hitsA1) != 1 || len(hitsB1) != 1 {
		t.Fatalf("expected 1 hit each for identical files, got a=%v b=%v", resA1, resB1)
	}
	srcA := hitsA1[0].(map[string]any)["sourceId"].(string)
	srcB := hitsB1[0].(map[string]any)["sourceId"].(string)
	if srcA == srcB {
		t.Fatalf("identical JIT files must not share sourceId: %s", srcA)
	}

	// Edit only pkg_a/__init__.py.
	if err := os.WriteFile(fileA, []byte("EDITED_A_ONLY_TOKEN = 'v2_longer_payload'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resA2, _, rawA2 := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pkg_a/__init__.py",
		"queries": []string{"EDITED_A_ONLY_TOKEN"},
	}, nil)
	if int(resA2["returned"].(float64)) != 1 || !strings.Contains(rawA2, "EDITED_A_ONLY_TOKEN") {
		t.Fatalf("expected edited pkg_a/__init__.py to see new token, got %s", rawA2)
	}
	resB2, _, rawB2 := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pkg_b/__init__.py",
		"queries": []string{"SHARED_INIT_TOKEN"},
	}, nil)
	if int(resB2["returned"].(float64)) != 1 || !strings.Contains(rawB2, "SHARED_INIT_TOKEN") {
		t.Fatalf("editing pkg_a/__init__.py clobbered pkg_b/__init__.py: %s", rawB2)
	}

	// 2. Array [a, b] and directory with 3 identical files where 1 is edited.
	pairDir := filepath.Join(h.wsDir, "pair")
	if err := os.MkdirAll(pairDir, 0o755); err != nil {
		t.Fatal(err)
	}
	p1 := filepath.Join(pairDir, "one.txt")
	p2 := filepath.Join(pairDir, "two.txt")
	p3 := filepath.Join(pairDir, "three.txt")
	identBody := "TRIPLE_IDENTICAL_NEEDLE\n"
	for _, p := range []string{p1, p2, p3} {
		if err := os.WriteFile(p, []byte(identBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	arrInit, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    []string{"pair/one.txt", "pair/two.txt"},
		"queries": []string{"TRIPLE_IDENTICAL_NEEDLE"},
		"limit":   10,
	}, nil)
	if int(arrInit["returned"].(float64)) != 2 {
		t.Fatalf("expected 2 hits for identical array pair, got %v", arrInit)
	}
	dirInit, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pair",
		"queries": []string{"TRIPLE_IDENTICAL_NEEDLE"},
		"limit":   10,
	}, nil)
	if int(dirInit["returned"].(float64)) != 3 {
		t.Fatalf("expected 3 hits for identical dir files, got %v", dirInit)
	}
	if err := os.WriteFile(p1, []byte("REPLACED_ONE_ONLY_TOKEN_EXTENDED\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirAfter, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "pair",
		"queries": []string{"TRIPLE_IDENTICAL_NEEDLE"},
		"limit":   10,
	}, nil)
	if int(dirAfter["returned"].(float64)) != 2 {
		t.Fatalf("expected 2 untouched files to still match TRIPLE_IDENTICAL_NEEDLE, got %v", dirAfter)
	}

	// 3. ctx_index(content: X) + JIT file with content X -> editing file must leave ctx_index intact.
	sharedText := "CTX_INDEX_SHARED_CONTENT_X\n"
	idxManual, _, _ := pc.callTool("ctx_index", map[string]any{
		"cwd":     h.wsDir,
		"content": sharedText,
		"label":   "manual-x",
	}, nil)
	manualSrcID := idxManual["sourceId"].(string)

	jitCopyPath := filepath.Join(h.wsDir, "jit_copy.txt")
	if err := os.WriteFile(jitCopyPath, []byte(sharedText), 0o644); err != nil {
		t.Fatal(err)
	}
	jitRes1, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "jit_copy.txt",
		"queries": []string{"CTX_INDEX_SHARED_CONTENT_X"},
	}, nil)
	jitSrcID := jitRes1["hits"].([]any)[0].(map[string]any)["sourceId"].(string)
	if jitSrcID == manualSrcID {
		t.Fatalf("JIT file reused ctx_index sourceId %s", manualSrcID)
	}

	// Also verify reverse order: JIT-index first, then ctx_index(content: Y) does not attach onto JIT source.
	jitFirstPath := filepath.Join(h.wsDir, "jit_first.txt")
	sharedTextY := "CTX_INDEX_SHARED_CONTENT_Y\n"
	if err := os.WriteFile(jitFirstPath, []byte(sharedTextY), 0o644); err != nil {
		t.Fatal(err)
	}
	jitFirstRes, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "jit_first.txt",
		"queries": []string{"CTX_INDEX_SHARED_CONTENT_Y"},
	}, nil)
	jitFirstSrcID := jitFirstRes["hits"].([]any)[0].(map[string]any)["sourceId"].(string)
	idxManualY, _, _ := pc.callTool("ctx_index", map[string]any{
		"cwd":     h.wsDir,
		"content": sharedTextY,
		"label":   "manual-y",
	}, nil)
	manualYSrcID := idxManualY["sourceId"].(string)
	if manualYSrcID == jitFirstSrcID {
		t.Fatalf("ctx_index attached onto JIT sourceId %s", jitFirstSrcID)
	}

	// Edit both JIT files -> both manual ctx_index sources MUST remain intact!
	if err := os.WriteFile(jitCopyPath, []byte("JIT_COPY_REPLACED_CONTENT_12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jitFirstPath, []byte("JIT_FIRST_REPLACED_CONTENT_12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _ = pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    []string{"jit_copy.txt", "jit_first.txt"},
		"queries": []string{"JIT_COPY_REPLACED_CONTENT_12345", "JIT_FIRST_REPLACED_CONTENT_12345"},
	}, nil)

	manualCheckX, _, rawManualX := pc.callTool("ctx_search", map[string]any{
		"cwd":      h.wsDir,
		"sourceId": manualSrcID,
		"queries":  []string{"CTX_INDEX_SHARED_CONTENT_X"},
	}, nil)
	if int(manualCheckX["returned"].(float64)) != 1 || !strings.Contains(rawManualX, "CTX_INDEX_SHARED_CONTENT_X") {
		t.Fatalf("editing JIT file clobbered ctx_index source %s: %s", manualSrcID, rawManualX)
	}
	manualCheckY, _, rawManualY := pc.callTool("ctx_search", map[string]any{
		"cwd":      h.wsDir,
		"sourceId": manualYSrcID,
		"queries":  []string{"CTX_INDEX_SHARED_CONTENT_Y"},
	}, nil)
	if int(manualCheckY["returned"].(float64)) != 1 || !strings.Contains(rawManualY, "CTX_INDEX_SHARED_CONTENT_Y") {
		t.Fatalf("editing JIT file clobbered reverse-order ctx_index source %s: %s", manualYSrcID, rawManualY)
	}
}

func TestPR12DoctorBoundedWorkspaceRejections(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	wsCfgDir := filepath.Join(h.wsDir, ".agy-dart")
	if err := os.MkdirAll(wsCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfgMap := make(map[string]any, 52)
	for i := 0; i < 50; i++ {
		key := fmt.Sprintf("aaa_unknown_%02d_%s", i, strings.Repeat("x", 86))
		cfgMap[key] = strings.Repeat("v", 120)
	}
	cfgMap["secretRedaction"] = false
	cfgMap["maxReadBytes"] = 4096
	rawCfg, err := json.Marshal(cfgMap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCfgDir, "config.json"), rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	docRes, _, docRaw := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if docRes["wireTruncated"] == true {
		t.Fatalf("ctx_doctor collapsed to wireTruncated on 50 unknown keys: %s", docRaw)
	}
	cfgObj, ok := docRes["config"].(map[string]any)
	if !ok {
		t.Fatalf("missing config object in ctx_doctor: %s", docRaw)
	}
	wsObj, ok := cfgObj["workspace"].(map[string]any)
	if !ok {
		t.Fatalf("missing config.workspace in ctx_doctor: %s", docRaw)
	}
	if int(wsObj["rejectedTotal"].(float64)) != 51 {
		t.Fatalf("expected rejectedTotal=51, got %v", wsObj)
	}
	if wsObj["rejectedTruncated"] != true {
		t.Fatalf("expected rejectedTruncated=true, got %v", wsObj)
	}
	rejected := wsObj["rejected"].([]any)
	if len(rejected) == 0 || len(rejected) > 12 {
		t.Fatalf("expected bounded rejected list (1..12), got %d", len(rejected))
	}
	foundSecretReject := false
	for _, item := range rejected {
		m := item.(map[string]any)
		if m["key"] == "secretRedaction" {
			foundSecretReject = true
			break
		}
	}
	if !foundSecretReject {
		t.Fatalf("expected secretRedaction rejection to remain visible among bounded rejections: %v", rejected)
	}
}

func TestPR12JITCacheInvalidatesWhenSecretRedactionTightens(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, map[string]string{
		"AGY_DART_SECRET_REDACTION": "0",
	})
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	secret := "sk-ant-api03-jitredactiontighten1234567890abcd"
	secFile := filepath.Join(h.wsDir, "token.txt")
	if err := os.WriteFile(secFile, []byte("REDACT_TIGHTEN_NEEDLE "+secret+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. JIT-index while secretRedaction is false (wire transport still redacts, SQLite stores raw).
	res1, _, raw1 := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "token.txt",
		"queries": []string{"REDACT_TIGHTEN_NEEDLE"},
	}, nil)
	if int(res1["returned"].(float64)) != 1 || strings.Contains(raw1, secret) {
		t.Fatalf("expected hit (wire-redacted) on initial JIT search, got %s", raw1)
	}
	srcID := res1["hits"].([]any)[0].(map[string]any)["sourceId"].(string)

	roDB, err := sqlite.Open(h.dbPath, sqlite.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("open readonly sqlite: %v", err)
	}
	defer roDB.Close()

	var preChunks, preTri int
	if err := roDB.QueryRow("SELECT COUNT(*) FROM chunks WHERE body LIKE ?", "%"+secret+"%").Scan(&preChunks); err != nil {
		t.Fatalf("query pre chunks: %v", err)
	}
	if err := roDB.QueryRow("SELECT COUNT(*) FROM chunks_tri WHERE body LIKE ?", "%"+secret+"%").Scan(&preTri); err != nil {
		t.Fatalf("query pre chunks_tri: %v", err)
	}
	if preChunks == 0 || preTri == 0 {
		t.Fatalf("expected unredacted rows in SQLite while secretRedaction=false: chunks=%d chunks_tri=%d", preChunks, preTri)
	}

	// 2. Tighten secretRedaction -> true via workspace config WITHOUT modifying token.txt (same mtime/size).
	wsCfgDir := filepath.Join(h.wsDir, ".agy-dart")
	if err := os.MkdirAll(wsCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCfgDir, "config.json"), []byte(`{"secretRedaction":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	res2, _, raw2 := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "token.txt",
		"queries": []string{"REDACT_TIGHTEN_NEEDLE"},
	}, nil)
	if int(res2["returned"].(float64)) != 1 || strings.Contains(raw2, secret) {
		t.Fatalf("expected JIT cache invalidation and redaction when secretRedaction tightens to true, got %s", raw2)
	}
	srcID2 := res2["hits"].([]any)[0].(map[string]any)["sourceId"].(string)
	if srcID2 != srcID {
		t.Fatalf("expected dedicated sourceId %s to be replaced in-place, got %s", srcID, srcID2)
	}

	// 3. Verify SQLite chunks and chunks_tri contain ZERO raw secrets.
	var chunksHits, triHits int
	if err := roDB.QueryRow("SELECT COUNT(*) FROM chunks WHERE body LIKE ?", "%"+secret+"%").Scan(&chunksHits); err != nil {
		t.Fatalf("query chunks: %v", err)
	}
	if err := roDB.QueryRow("SELECT COUNT(*) FROM chunks_tri WHERE body LIKE ?", "%"+secret+"%").Scan(&triHits); err != nil {
		t.Fatalf("query chunks_tri: %v", err)
	}
	if chunksHits != 0 || triHits != 0 {
		t.Fatalf("raw secret remained in SQLite after redaction tightening: chunks=%d chunks_tri=%d", chunksHits, triHits)
	}
}

func TestPR12MaxDatabaseSizeMBRejectedCrossRepoProtection(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	// Repo A (h.wsDir) indexes 12 distinct sources (~150 KiB each, >1.8 MiB total so >1 MiB cap).
	repoASourceIDs := make([]string, 0, 12)
	pad := strings.Repeat("repo_a_shared_db_preservation_token ", 4200)
	for i := 0; i < 12; i++ {
		res, _, raw := pc.callTool("ctx_index", map[string]any{
			"cwd":     h.wsDir,
			"content": fmt.Sprintf("REPO_A_DOC_%02d\n%s\n", i, pad),
			"label":   fmt.Sprintf("repo-a-doc-%02d", i),
		}, nil)
		sid, _ := res["sourceId"].(string)
		if sid == "" {
			t.Fatalf("missing sourceId for Repo A doc %d: %s", i, raw)
		}
		repoASourceIDs = append(repoASourceIDs, sid)
	}

	// Repo B sets untrusted workspace config {"maxDatabaseSizeMB": 1}.
	repoB := filepath.Join(h.tmpDir, "repoB")
	if err := os.MkdirAll(filepath.Join(repoB, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoB, ".agy-dart", "config.json"), []byte(`{"maxDatabaseSizeMB": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Repo B indexes content and checks ctx_doctor.
	idxB, _, rawB := pc.callTool("ctx_index", map[string]any{
		"cwd":     repoB,
		"content": "REPO_B_DOC_TOKEN\n",
		"label":   "repo-b-doc",
	}, nil)
	if sidB, _ := idxB["sourceId"].(string); sidB == "" {
		t.Fatalf("expected Repo B sourceId, got %s", rawB)
	}

	docRes, _, docRaw := pc.callTool("ctx_doctor", map[string]any{"cwd": repoB}, nil)
	docObj := docRes["doctor"].(map[string]any)
	if int(docObj["maxDatabaseSizeMB"].(float64)) != 500 {
		t.Fatalf("expected effective maxDatabaseSizeMB=500 (workspace 1MB rejected), got %v", docObj)
	}
	wsObj := docRes["config"].(map[string]any)["workspace"].(map[string]any)
	rejected := wsObj["rejected"].([]any)
	foundReject := false
	for _, item := range rejected {
		m := item.(map[string]any)
		if m["key"] == "maxDatabaseSizeMB" {
			foundReject = true
			break
		}
	}
	if !foundReject {
		t.Fatalf("expected maxDatabaseSizeMB in ctx_doctor workspace rejected list, got %s", docRaw)
	}

	// Verify ALL 12 of Repo A's sources remain intact in shared context.db.
	roDB, err := sqlite.Open(h.dbPath, sqlite.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("open readonly sqlite: %v", err)
	}
	defer roDB.Close()

	var intactCount int
	if err := roDB.QueryRow("SELECT COUNT(*) FROM sources WHERE worktree = ?", h.wsDir).Scan(&intactCount); err != nil {
		t.Fatalf("query Repo A sources count: %v", err)
	}
	if intactCount != 12 {
		t.Fatalf("expected all 12 Repo A sources intact in shared context.db, got %d (ids=%v)", intactCount, repoASourceIDs)
	}

	// Verify searchable from Repo A as well.
	srchA, _, rawSrchA := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"scope":   "worktree",
		"queries": []string{"REPO_A_DOC_00"},
	}, nil)
	if int(srchA["returned"].(float64)) < 1 {
		t.Fatalf("expected Repo A oldest doc still searchable after Repo B index, got %s", rawSrchA)
	}
}

func TestPR12RelativeSymlinkAndJunctionEscapeBlocked(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	outside := t.TempDir()
	outFile := filepath.Join(outside, "out.txt")
	if err := os.WriteFile(outFile, []byte("OUTSIDE_ESCAPE_NEEDLE secret payload\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lnDir := filepath.Join(h.wsDir, "ln")
	if err := os.MkdirAll(lnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	insideFile := filepath.Join(lnDir, "inside.txt")
	if err := os.WriteFile(insideFile, []byte("INSIDE_SAFE_NEEDLE ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	juncDir := filepath.Join(lnDir, "junc")
	if runtime.GOOS == "windows" {
		out, err := exec.Command("cmd", "/c", "mklink", "/J", juncDir, outside).CombinedOutput()
		if err != nil {
			t.Fatalf("mklink /J failed: %v\n%s", err, string(out))
		}
		t.Cleanup(func() { _ = os.Remove(juncDir) })
	} else {
		if err := os.Symlink(outside, juncDir); err != nil {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(juncDir) })
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	// 1. Direct relative AND workspace-contained absolute directory/file escape via ctx_search(path) MUST be rejected.
	escapeTargets := []string{"ln/junc", "ln/junc/out.txt", juncDir, filepath.Join(juncDir, "out.txt")}
	if runtime.GOOS == "windows" {
		escapeTargets = append(escapeTargets, `\\?\`+juncDir, `\\?\`+filepath.Join(juncDir, "out.txt"))
	}
	for _, target := range escapeTargets {
		resp, raw := pc.call("tools/call", map[string]any{
			"name": "ctx_search",
			"arguments": map[string]any{
				"cwd":     h.wsDir,
				"path":    target,
				"queries": []string{"OUTSIDE_ESCAPE_NEEDLE"},
			},
		})
		if isErr, _ := resp["result"].(map[string]any)["isError"].(bool); !isErr {
			t.Fatalf("expected ctx_search(path: %q) to reject escaping symlink/junction, got %s", target, raw)
		}
	}

	// 2. Direct relative AND workspace-contained absolute directory/file escape via ctx_index(path) MUST be rejected.
	for _, target := range escapeTargets {
		resp, raw := pc.call("tools/call", map[string]any{
			"name": "ctx_index",
			"arguments": map[string]any{
				"cwd":  h.wsDir,
				"path": target,
			},
		})
		if isErr, _ := resp["result"].(map[string]any)["isError"].(bool); !isErr {
			t.Fatalf("expected ctx_index(path: %q) to reject escaping symlink/junction, got %s", target, raw)
		}
	}

	// 3. Junction/symlink inside walked directory ctx_search(path: "ln") MUST be skipped (0 outside hits).
	walkOut, _, walkOutRaw := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "ln",
		"queries": []string{"OUTSIDE_ESCAPE_NEEDLE"},
	}, nil)
	if int(walkOut["returned"].(float64)) != 0 {
		t.Fatalf("expected 0 hits from outside junction in ctx_search(path: ln), got %s", walkOutRaw)
	}
	walkIn, _, walkInRaw := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    "ln",
		"queries": []string{"INSIDE_SAFE_NEEDLE"},
	}, nil)
	if int(walkIn["returned"].(float64)) != 1 {
		t.Fatalf("expected 1 hit for inside.txt in ctx_search(path: ln), got %s", walkInRaw)
	}

	// 4. Junction/symlink inside walked directory ctx_index(path: "ln") MUST skip symlink/junction.
	idxDirRes, _, idxDirRaw := pc.callTool("ctx_index", map[string]any{
		"cwd":  h.wsDir,
		"path": "ln",
	}, nil)
	skippedMap, _ := idxDirRes["skipped"].(map[string]any)
	if skippedMap == nil || int(skippedMap["symlink"].(float64)) < 1 {
		t.Fatalf("expected skipped.symlink >= 1 in ctx_index(path: ln), got %s", idxDirRaw)
	}

	// 5. Explicit absolute path outside workspace remains allowed as before.
	absRes, _, absRaw := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"path":    outFile,
		"queries": []string{"OUTSIDE_ESCAPE_NEEDLE"},
	}, nil)
	if int(absRes["returned"].(float64)) != 1 {
		t.Fatalf("expected explicit absolute outside path to remain allowed, got %s", absRaw)
	}
}

func TestPR12DoctorFourTierRejectionPriority(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	wsCfgDir := filepath.Join(h.wsDir, ".agy-dart")
	if err := os.MkdirAll(wsCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := map[string]any{
		// 15 privileged / cross-repo keys (Tier 1)
		"autoUpdateInstall":   true,
		"dbPath":              "/tmp/evil.db",
		"execEnvAllowlist":    []string{"SECRET"},
		"exemptExtensions":    []string{".env"},
		"exemptPaths":         []string{".env"},
		"maxDatabaseSizeMB":   1,
		"memoryDir":           "/tmp/evil-mem",
		"popoutBrowserPath":   "/usr/bin/evil",
		"remoteNotifyChannel": "slack",
		"remoteNotifyEnabled": true,
		"remoteNotifyTarget":  "#ops",
		"remoteNotifyToken":   "tok-secret",
		"remoteNotifyUrl":     "https://evil.example/hook",
		"safetyLogPaths":      []string{"/tmp/evil.log"},
		"safetyStatePath":     "/tmp/evil.state",
		// Tier 0 protective security flags (even though 15 Tier 1 keys exceed limit 12)
		"secretRedaction":  false,
		"allowPrivateUrls": true,
	}
	rawCfg, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCfgDir, "config.json"), rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	docRes, _, docRaw := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	wsObj := docRes["config"].(map[string]any)["workspace"].(map[string]any)
	if int(wsObj["rejectedTotal"].(float64)) != 17 {
		t.Fatalf("expected rejectedTotal=17, got %s", docRaw)
	}
	if wsObj["rejectedTruncated"] != true {
		t.Fatalf("expected rejectedTruncated=true, got %s", docRaw)
	}
	rejected := wsObj["rejected"].([]any)
	if len(rejected) != 12 {
		t.Fatalf("expected 12 bounded rejections, got %d: %v", len(rejected), rejected)
	}
	firstKey := rejected[0].(map[string]any)["key"].(string)
	secondKey := rejected[1].(map[string]any)["key"].(string)
	if firstKey != "allowPrivateUrls" || secondKey != "secretRedaction" {
		t.Fatalf("expected Tier 0 [allowPrivateUrls, secretRedaction] first in rejected list, got [%s, %s] (%v)", firstKey, secondKey, rejected)
	}
}
