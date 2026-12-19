package textdiff

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
)

func applyHunks(oldLines []string, hunks []Hunk) []string {
	var out []string
	cursor := 0
	for _, h := range hunks {
		startIdx := h.OldStart - 1
		if h.OldCount == 0 {
			startIdx = h.OldStart
		}
		for cursor < startIdx {
			out = append(out, oldLines[cursor])
			cursor++
		}
		for _, op := range h.Ops {
			switch op.Kind {
			case OpEqual:
				if oldLines[cursor] != op.Line {
					panic(fmt.Sprintf("equal mismatch at %d: %q vs %q", cursor, oldLines[cursor], op.Line))
				}
				out = append(out, op.Line)
				cursor++
			case OpDelete:
				if oldLines[cursor] != op.Line {
					panic(fmt.Sprintf("delete mismatch at %d: %q vs %q", cursor, oldLines[cursor], op.Line))
				}
				cursor++
			case OpInsert:
				out = append(out, op.Line)
			}
		}
	}
	for cursor < len(oldLines) {
		out = append(out, oldLines[cursor])
		cursor++
	}
	return out
}

func TestDiffRoundTripAndFallback(t *testing.T) {
	cases := []struct {
		name string
		a, b []string
		opt  Options
	}{
		{"identical", []string{"a", "b"}, []string{"a", "b"}, Options{}},
		{"empty_to_lines", nil, []string{"x", "y"}, Options{}},
		{"lines_to_empty", []string{"x", "y"}, nil, Options{}},
		{"multi_hunk", []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}, []string{"1", "X", "3", "4", "5", "6", "7", "8", "Y", "10"}, Options{ContextLines: 1}},
		{"zero_context", []string{"a", "b", "c"}, []string{"a", "B", "c"}, Options{ContextLines: 0}},
		{"linear_fallback", []string{"a", "b", "c", "d", "e"}, []string{"1", "2", "3", "4", "5"}, Options{MaxD: 2, MaxWork: 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hunks := Diff(tc.a, tc.b, tc.opt)
			got := applyHunks(tc.a, hunks)
			if !slices.Equal(got, tc.b) {
				t.Fatalf("round-trip failed: got %v, want %v", got, tc.b)
			}
		})
	}

	rng := rand.New(rand.NewSource(99))
	for iter := 0; iter < 100; iter++ {
		n := rng.Intn(80)
		m := rng.Intn(80)
		a := make([]string, n)
		b := make([]string, m)
		for i := range a {
			a[i] = fmt.Sprintf("line-%d", rng.Intn(12))
		}
		for j := range b {
			b[j] = fmt.Sprintf("line-%d", rng.Intn(12))
		}
		hunks := Diff(a, b, Options{ContextLines: rng.Intn(4)})
		got := applyHunks(a, hunks)
		if !slices.Equal(got, b) {
			t.Fatalf("random iter %d round-trip failed", iter)
		}
	}
}

func TestUnifiedAndStartLine(t *testing.T) {
	if got := Unified("a\r\nb\r\n", "a\nb\n", 1, 3); got != "" {
		t.Fatalf("CRLF-only difference should be empty, got %q", got)
	}
	got := Unified("alpha\nbeta\ngamma\n", "alpha\nBETA\ngamma\n", 10, 1)
	want := "@@ -10,3 +10,3 @@\n alpha\n-beta\n+BETA\n gamma"
	if got != want {
		t.Fatalf("Unified =\n%s\nwant:\n%s", got, want)
	}
}

func TestConcurrentDiffGoroutineSafe(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			a := make([]string, 200)
			b := make([]string, 200)
			for i := 0; i < 200; i++ {
				a[i] = fmt.Sprintf("row-%d-%d", id, i)
				b[i] = a[i]
			}
			b[50] = "changed-50"
			b[150] = "changed-150"
			out := Unified(strings.Join(a, "\n"), strings.Join(b, "\n"), 1, 2)
			if !strings.Contains(out, "+changed-50") || !strings.Contains(out, "+changed-150") {
				t.Errorf("goroutine %d unexpected diff output", id)
			}
		}(g)
	}
	wg.Wait()
}
