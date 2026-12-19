package main

import (
	"bytes"
	"strings"
	"testing"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/proc"
)

func TestRunVersion(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"version"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out.String()) != buildinfo.Version {
		t.Fatalf("stdout = %q, want %q", out.String(), buildinfo.Version)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errBuf.String())
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"unknown-cmd"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if errBuf.Len() == 0 {
		t.Fatal("expected error message on stderr")
	}
}

func TestRunHookFailOpen(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"hook", "stop"}, proc.Stdio{
		In:  strings.NewReader("{}"),
		Out: &out,
		Err: &errBuf,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("stdout = %q, want %q", out.String(), `{"decision":"allow"}`)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errBuf.String())
	}
}
