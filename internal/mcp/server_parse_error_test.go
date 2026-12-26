package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestServerMalformedJSONReturnsParseError32700(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	var out bytes.Buffer
	in := strings.NewReader("not json at all\n42\n")
	if rc := srv.ServeStream(context.Background(), in, &out); rc != 0 {
		t.Fatalf("ServeStream rc = %d, want 0", rc)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 error responses, got %d: %q", len(lines), out.String())
	}
	var r1, r2 struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &r1); err != nil {
		t.Fatalf("unmarshal resp 1: %v", err)
	}
	if r1.Error.Code != -32700 {
		t.Fatalf("malformed JSON code = %d, want -32700 (%s)", r1.Error.Code, lines[0])
	}
	if err := json.Unmarshal([]byte(lines[1]), &r2); err != nil {
		t.Fatalf("unmarshal resp 2: %v", err)
	}
	if r2.Error.Code != -32600 {
		t.Fatalf("non-object valid JSON code = %d, want -32600 (%s)", r2.Error.Code, lines[1])
	}
}

func TestServerShortNDJSONFrameDoesNotBlockWaitingFor16Bytes(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- srv.ServeStream(context.Background(), inR, outW)
		_ = outW.Close()
	}()

	// Write a 3-byte NDJSON frame WITHOUT closing stdin; server must respond immediately.
	if _, err := io.WriteString(inW, "42\n"); err != nil {
		t.Fatal(err)
	}
	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(outR).ReadString('\n')
		lineCh <- line
	}()

	select {
	case line := <-lineCh:
		var r struct {
			Error struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &r); err != nil {
			t.Fatalf("unmarshal short frame resp: %v (%q)", err, line)
		}
		if r.Error.Code != -32600 {
			t.Fatalf("short frame code = %d, want -32600", r.Error.Code)
		}
	case <-time.After(2 * time.Second):
		_ = inW.Close()
		t.Fatal("short 3-byte NDJSON frame blocked waiting for more bytes")
	}
	_ = inW.Close()
	<-done
}

func TestPipelinedResumeBeforeSearchOrdering(t *testing.T) {
	resumeEntered := make(chan struct{})
	releaseResume := make(chan struct{})
	var eventsMu bytes.Buffer
	resumedDone := false

	srv := NewServer(Options{
		Name:    "test",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "ctx_resume",
				Call: func(ctx context.Context, c Call) Reply {
					close(resumeEntered)
					<-releaseResume
					resumedDone = true
					eventsMu.WriteString("resume;")
					return Text("ok-resume")
				},
			},
			{
				Name: "ctx_search",
				Call: func(ctx context.Context, c Call) Reply {
					if !resumedDone {
						eventsMu.WriteString("search-before-resume;")
					} else {
						eventsMu.WriteString("search;")
					}
					return Text("ok-search")
				},
			},
		},
	})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- srv.ServeStream(context.Background(), inR, outW)
		_ = outW.Close()
	}()

	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`+"\n")
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ctx_resume","arguments":{}}}`+"\n")
	<-resumeEntered
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ctx_search","arguments":{}}}`+"\n")
	// Give the read loop a moment to dispatch ctx_search; it must block on ctx_resume's barrier.
	time.Sleep(50 * time.Millisecond)
	close(releaseResume)
	_ = inW.Close()

	_, _ = io.ReadAll(outR)
	<-done
	if eventsMu.String() != "resume;search;" {
		t.Fatalf("expected resume;search;, got %q", eventsMu.String())
	}
}

func TestOversizedNDJSONLineDrainsTrailingSmuggledPayload(t *testing.T) {
	var called bool
	srv := NewServer(Options{
		Name:    "test",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "smuggled",
				Call: func(ctx context.Context, c Call) Reply {
					called = true
					return Text("smuggled")
				},
			},
		},
	})
	oversized := strings.Repeat("a", maxFrameBytes+128) + `{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"smuggled","arguments":{}}}` + "\n"
	valid := `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"
	var out bytes.Buffer
	if rc := srv.ServeStream(context.Background(), strings.NewReader(oversized+valid), &out); rc != 0 {
		t.Fatalf("ServeStream rc = %d, want 0", rc)
	}
	if called {
		t.Fatal("trailing payload on oversized NDJSON line was executed")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses (size error + ping), got %d: %q", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "-32600") || !strings.Contains(lines[1], `"id":2`) {
		t.Fatalf("unexpected responses: %v", lines)
	}
}

func TestFramingFatalHeaderHardeningAndNDJSONDrain(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	smuggledBody := `{"jsonrpc":"2.0","id":99,"method":"ping"}`
	followUp := `{"jsonrpc":"2.0","id":100,"method":"ping"}` + "\n"

	ndjsonSmuggled := `{"jsonrpc":"2.0","id":99,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxFrameBytes+65536) + `"}}` + "\n" + followUp
	var outBuf bytes.Buffer
	if rc := srv.ServeStream(context.Background(), strings.NewReader(ndjsonSmuggled), &outBuf); rc != 0 {
		t.Fatalf("oversized NDJSON ServeStream rc = %d, want 0", rc)
	}
	outStr := outBuf.String()
	if strings.Contains(outStr, `"id":99`) {
		t.Fatalf("oversized NDJSON line executed smuggled trailing payload: %q", outStr)
	}
	if !strings.Contains(outStr, "-32600") || !strings.Contains(outStr, `"id":100`) || strings.Count(outStr, "\n") != 2 {
		t.Fatalf("expected -32600 error line followed by id:100 response, got %q", outStr)
	}

	cases := []struct {
		name      string
		payload   string
		wantMsg   string
		wantIDOne bool
	}{
		{
			name:    "oversized_header_after_cl",
			payload: fmt.Sprintf("Content-Length: %d\r\nX-Pad: %s\r\n\r\n%s%s", len(smuggledBody), strings.Repeat("A", maxHeaderBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "late_cl_oversized_header",
			payload: fmt.Sprintf("Content-Type: application/json\r\nX-Pad: %s\r\nContent-Length: %d\r\n\r\n%s%s", strings.Repeat("B", maxHeaderBytes+1024), len(smuggledBody), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "cl_exceeds_max_frame",
			payload: fmt.Sprintf("Content-Length: %d\r\n\r\n%s%s", maxFrameBytes+1, smuggledBody, followUp),
			wantMsg: "frame exceeds size limit",
		},
		{
			name:    "negative_cl",
			payload: fmt.Sprintf("Content-Length: -1\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "frame exceeds size limit",
		},
		{
			name:    "alpha_cl",
			payload: fmt.Sprintf("Content-Length: abc\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "frame exceeds size limit",
		},
		{
			name:    "plus_signed_cl",
			payload: fmt.Sprintf("Content-Length: +42\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "frame exceeds size limit",
		},
		{
			name:    "minus_zero_cl",
			payload: fmt.Sprintf("Content-Length: -0\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "frame exceeds size limit",
		},
		{
			name:    "missing_cl_header",
			payload: fmt.Sprintf("Content-Type: application/json\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "missing Content-Length header",
		},
		{
			name:    "duplicate_cl_header",
			payload: fmt.Sprintf("Content-Length: %d\r\nContent-Length: %d\r\n\r\n%s%s", len(smuggledBody), maxFrameBytes+1, smuggledBody, followUp),
			wantMsg: "duplicate Content-Length header",
		},
		{
			name:    "oversized_cl_42_line_16mb",
			payload: fmt.Sprintf("Content-Length: 42%s\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "oversized_cl_neg1_line_16mb",
			payload: fmt.Sprintf("Content-Length: -1%s\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "oversized_cl_gt_max_line_16mb",
			payload: fmt.Sprintf("Content-Length: %d%s\r\n\r\n%s%s", maxFrameBytes+1, strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "oversized_ct_line_16mb",
			payload: fmt.Sprintf("Content-Type: application/json%s\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "oversized_leading_ws_cl_line",
			payload: fmt.Sprintf("%sContent-Length: 42%s\r\n\r\n%s%s", strings.Repeat(" \t", maxHeaderBytes/2), strings.Repeat(" ", 1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "16mb_leading_spaces_before_cl_42",
			payload: fmt.Sprintf("%sContent-Length: 42\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "16mb_leading_tabs_before_cl_42",
			payload: fmt.Sprintf("%sContent-Length: 42\r\n\r\n%s%s", strings.Repeat("\t", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "16mb_leading_spaces_before_ct",
			payload: fmt.Sprintf("%sContent-Type: application/json\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:    "leading_spaces_exact_max_header_plus_one",
			payload: fmt.Sprintf("%sContent-Length: 42\r\n\r\n%s%s", strings.Repeat(" ", maxHeaderBytes+1), smuggledBody, followUp),
			wantMsg: "oversized header",
		},
		{
			name:      "id1_cl_then_16mb_leading_spaces_cl_42",
			payload:   fmt.Sprintf("Content-Length: 60\r\n\r\n{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}\r\n%sContent-Length: 42\r\n\r\n%s%s", strings.Repeat(" ", maxFrameBytes+1024), smuggledBody, followUp),
			wantMsg:   "oversized header",
			wantIDOne: true,
		},
		{
			name:    "whitespace_before_colon_after_ct",
			payload: fmt.Sprintf("Content-Type: application/json\r\nContent-Length : 42\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "malformed Content-Length header",
		},
		{
			name:    "tab_before_colon_after_ct",
			payload: fmt.Sprintf("Content-Type: application/json\r\nContent-Length\t: 42\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "malformed Content-Length header",
		},
		{
			name:    "whitespace_before_colon_after_valid_cl",
			payload: fmt.Sprintf("Content-Length: 42\r\nContent-Length : 99\r\n\r\n%s%s", smuggledBody, followUp),
			wantMsg: "malformed Content-Length header",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outBuf.Reset()
			if rc := srv.ServeStream(context.Background(), strings.NewReader(tc.payload), &outBuf); rc != 0 {
				t.Fatalf("ServeStream rc = %d, want 0", rc)
			}
			got := outBuf.String()
			if strings.Contains(got, `"id":99`) || strings.Contains(got, `"id":100`) {
				t.Fatalf("fatal framing error did not terminate stream: %q", got)
			}
			if tc.wantIDOne && !strings.Contains(got, `"id":1`) {
				t.Fatalf("expected initialize id:1 response before fatal header error, got %q", got)
			}
			wantFrames := 1
			if tc.wantIDOne {
				wantFrames = 2
			}
			if strings.Count(got, "Content-Length:") != wantFrames || !strings.Contains(got, "-32600") || !strings.Contains(got, tc.wantMsg) {
				t.Fatalf("expected %d Content-Length frame(s) with -32600 %q, got %q", wantFrames, tc.wantMsg, got)
			}
		})
	}
}

func TestFramingOversizedHeaderNameAndLineOneMalformedPrefix(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	followUp := `{"jsonrpc":"2.0","id":100,"method":"ping"}` + "\n"

	oversizedCases := []struct {
		name    string
		payload string
	}{
		{
			name:    "cl_16mib_spaces_before_colon",
			payload: "Content-Length" + strings.Repeat(" ", maxFrameBytes) + ": 42\n" + followUp,
		},
		{
			name:    "cl_17kib_spaces_before_colon",
			payload: "Content-Length" + strings.Repeat(" ", 17*1024) + ": 42\n" + followUp,
		},
		{
			name:    "ct_16mib_spaces_before_colon",
			payload: "Content-Type" + strings.Repeat(" ", maxFrameBytes) + ": application/json\n" + followUp,
		},
		{
			name:    "cl_nbsp_16mib_spaces_before_colon",
			payload: "Content-Length\u00a0" + strings.Repeat(" ", maxFrameBytes) + ": 42\n" + followUp,
		},
		{
			name:    "leading_ws_cl_16mib_spaces_before_colon",
			payload: strings.Repeat(" ", maxHeaderBytes-4) + "Content-Length" + strings.Repeat(" ", maxFrameBytes) + ": 42\n" + followUp,
		},
	}
	for _, tc := range oversizedCases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			start := time.Now()
			rc := srv.ServeStream(context.Background(), strings.NewReader(tc.payload), &out)
			elapsed := time.Since(start)
			if rc != 0 {
				t.Fatalf("ServeStream rc = %d, want 0", rc)
			}
			got := out.String()
			if strings.Contains(got, `"id":100`) {
				t.Fatalf("oversized header executed trailing id:100: %q", got)
			}
			if !strings.Contains(got, "-32600") || !strings.Contains(got, "oversized header") {
				t.Fatalf("expected fatal -32600 oversized header, got %q", got)
			}
			if elapsed >= time.Second {
				t.Fatalf("expected fast fail < 1s, took %v", elapsed)
			}
		})
	}

	lineOneCases := []struct {
		name    string
		payload string
	}{
		{
			name:    "space_before_colon",
			payload: "Content-Length : 42\r\n\r\n" + followUp,
		},
		{
			name:    "tab_before_colon",
			payload: "Content-Length\t: 42\r\n\r\n" + followUp,
		},
		{
			name:    "vtab_before_colon",
			payload: "Content-Length\v: 42\r\n\r\n" + followUp,
		},
		{
			name:    "nbsp_before_colon",
			payload: "Content-Length\u00a0: 42\r\n\r\n" + followUp,
		},
	}
	for _, tc := range lineOneCases {
		t.Run("line1_"+tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if rc := srv.ServeStream(context.Background(), strings.NewReader(tc.payload), &out); rc != 0 {
				t.Fatalf("ServeStream rc = %d, want 0", rc)
			}
			got := out.String()
			if strings.Contains(got, `"id":100`) {
				t.Fatalf("line-1 malformed Content-Length executed trailing id:100: %q", got)
			}
			if strings.Count(got, "Content-Length:") != 1 || !strings.Contains(got, "-32600") || !strings.Contains(got, "malformed Content-Length header") {
				t.Fatalf("expected fatal -32600 malformed Content-Length header, got %q", got)
			}
		})
	}

	t.Run("non_header_cl_suffix_drains_nonfatally", func(t *testing.T) {
		var out bytes.Buffer
		payload := "Content-Lengthfoo" + strings.Repeat(" ", maxFrameBytes+4096) + "\n" + followUp
		start := time.Now()
		rc := srv.ServeStream(context.Background(), strings.NewReader(payload), &out)
		elapsed := time.Since(start)
		if rc != 0 {
			t.Fatalf("ServeStream rc = %d, want 0", rc)
		}
		got := out.String()
		if !strings.Contains(got, "-32600") || !strings.Contains(got, "frame exceeds size limit") || !strings.Contains(got, `"id":100`) {
			t.Fatalf("expected non-fatal drain serving id:100, got %q", got)
		}
		if elapsed >= time.Second {
			t.Fatalf("expected fast drain < 1s, took %v", elapsed)
		}
	})
}
