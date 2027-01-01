package lazyre

import (
	"reflect"
	"sync"
	"testing"
)

func TestLazyCompilation(t *testing.T) {
	re := New(`(?P<word>[a-z]+)-(\d+)`)
	if re.re != nil {
		t.Fatal("expected regex not to be compiled before first use")
	}
	if got := re.String(); got != `(?P<word>[a-z]+)-(\d+)` {
		t.Fatalf("String() = %q", got)
	}
	if re.re != nil {
		t.Fatal("expected String() not to trigger compilation")
	}
	if !re.MatchString("abc-42") {
		t.Fatal("expected MatchString to match")
	}
	if re.re == nil {
		t.Fatal("expected regex to be compiled after first use")
	}
	if first, second := re.Get(), re.Get(); first != second {
		t.Fatal("expected Get() to return the same compiled instance")
	}
	if !re.Get().Match([]byte("xyz-9")) {
		t.Fatal("expected Match to match")
	}
	if got := re.FindString("pre abc-42 post"); got != "abc-42" {
		t.Fatalf("FindString = %q", got)
	}
	if got := re.FindStringSubmatch("abc-42"); !reflect.DeepEqual(got, []string{"abc-42", "abc", "42"}) {
		t.Fatalf("FindStringSubmatch = %v", got)
	}
	if got := re.FindStringIndex("..abc-42"); !reflect.DeepEqual(got, []int{2, 8}) {
		t.Fatalf("FindStringIndex = %v", got)
	}
	if got := re.FindStringSubmatchIndex("abc-42"); !reflect.DeepEqual(got, []int{0, 6, 0, 3, 4, 6}) {
		t.Fatalf("FindStringSubmatchIndex = %v", got)
	}
	if got := re.FindAllString("a-1 b-2", -1); !reflect.DeepEqual(got, []string{"a-1", "b-2"}) {
		t.Fatalf("FindAllString = %v", got)
	}
	if got := re.FindAllStringSubmatch("a-1 b-2", -1); len(got) != 2 || got[1][1] != "b" || got[1][2] != "2" {
		t.Fatalf("FindAllStringSubmatch = %v", got)
	}
	if got := re.FindAllStringSubmatchIndex("a-1 b-2", -1); len(got) != 2 || !reflect.DeepEqual(got[0], []int{0, 3, 0, 1, 2, 3}) {
		t.Fatalf("FindAllStringSubmatchIndex = %v", got)
	}
	if got := re.FindAllStringIndex("a-1 b-2", -1); !reflect.DeepEqual(got, [][]int{{0, 3}, {4, 7}}) {
		t.Fatalf("FindAllStringIndex = %v", got)
	}
	if got := re.ReplaceAllString("a-1", "${word}:$2"); got != "a:1" {
		t.Fatalf("ReplaceAllString = %q", got)
	}
	if got := re.ReplaceAllStringFunc("a-1", func(s string) string { return "[" + s + "]" }); got != "[a-1]" {
		t.Fatalf("ReplaceAllStringFunc = %q", got)
	}
	if got := re.Get().ReplaceAllLiteralString("a-1", "$1"); got != "$1" {
		t.Fatalf("ReplaceAllLiteralString = %q", got)
	}
	if got := re.Split("x a-1 y b-2 z", -1); !reflect.DeepEqual(got, []string{"x ", " y ", " z"}) {
		t.Fatalf("Split = %v", got)
	}
	if got := re.Get().SubexpNames(); !reflect.DeepEqual(got, []string{"", "word", ""}) {
		t.Fatalf("SubexpNames = %v", got)
	}
}

func TestConcurrentGetAndMatch(t *testing.T) {
	re := New(`^item-\d+$`)
	const goroutines = 32
	results := make(chan bool, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			results <- re.MatchString("item-123") && !re.MatchString("bad")
		}()
	}
	wg.Wait()
	close(results)
	for ok := range results {
		if !ok {
			t.Fatal("concurrent MatchString returned unexpected result")
		}
	}
}

func TestInvalidExprPanicsOnFirstUse(t *testing.T) {
	re := New(`[unclosed`)
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic for invalid regex on first use")
		}
	}()
	_ = re.Get()
}
