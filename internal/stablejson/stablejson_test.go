package stablejson

import (
	"encoding/json"
	"testing"
)

func TestMarshalDeterministicAndNoHTMLEscape(t *testing.T) {
	in := map[string]any{
		"z": 1,
		"a": "<script>&ok</script>",
		"m": []any{
			map[string]any{"b": 2, "a": 1},
			"x>y",
		},
	}
	got, err := Marshal(in)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := `{"a":"<script>&ok</script>","m":[{"a":1,"b":2},"x>y"],"z":1}`
	if string(got) != want {
		t.Fatalf("Marshal = %s, want %s", got, want)
	}
}

func TestMarshalStructAndNumbers(t *testing.T) {
	type inner struct {
		Zebra string `json:"zebra"`
		Alpha int64  `json:"alpha"`
	}
	type outer struct {
		Second inner  `json:"second"`
		First  string `json:"first"`
	}
	got, err := Marshal(outer{
		Second: inner{Zebra: "z", Alpha: 9007199254740993},
		First:  "one",
	})
	if err != nil {
		t.Fatalf("Marshal struct failed: %v", err)
	}
	want := `{"first":"one","second":{"alpha":9007199254740993,"zebra":"z"}}`
	if string(got) != want {
		t.Fatalf("Marshal struct = %s, want %s", got, want)
	}
}

func TestOrderedPreservesKeyOrder(t *testing.T) {
	o := Ordered{
		{Key: "executionReceipt", Value: map[string]any{"z": 1, "a": 2}},
		{Key: "alpha", Value: "<tag>"},
		{Key: "nested", Value: Ordered{{Key: "zFirst", Value: true}, {Key: "aSecond", Value: false}}},
	}

	gotDirect, err := Marshal(o)
	if err != nil {
		t.Fatalf("Marshal(Ordered) failed: %v", err)
	}
	want := `{"executionReceipt":{"a":2,"z":1},"alpha":"<tag>","nested":{"zFirst":true,"aSecond":false}}`
	if string(gotDirect) != want {
		t.Fatalf("Marshal(Ordered) = %s, want %s", gotDirect, want)
	}

	gotStd, err := json.Marshal(o)
	if err != nil {
		t.Fatalf("json.Marshal(Ordered) failed: %v", err)
	}
	wantStd := `{"executionReceipt":{"a":2,"z":1},"alpha":"\u003ctag\u003e","nested":{"zFirst":true,"aSecond":false}}`
	if string(gotStd) != wantStd {
		t.Fatalf("json.Marshal(Ordered) = %s, want %s", gotStd, wantStd)
	}
}

func TestOrderedNestedPreservesKeyOrder(t *testing.T) {
	inner := Ordered{{Key: "zFirst", Value: 1}, {Key: "aSecond", Value: "<ok>"}}
	ptrInner := &Ordered{{Key: "yFirst", Value: true}, {Key: "bSecond", Value: false}}

	gotSlice, err := Marshal([]Ordered{inner})
	if err != nil {
		t.Fatalf("Marshal([]Ordered) failed: %v", err)
	}
	if want := `[{"zFirst":1,"aSecond":"<ok>"}]`; string(gotSlice) != want {
		t.Fatalf("Marshal([]Ordered) = %s, want %s", gotSlice, want)
	}

	gotMap, err := Marshal(map[string]any{"b": ptrInner, "a": inner})
	if err != nil {
		t.Fatalf("Marshal(map[string]any with Ordered) failed: %v", err)
	}
	if want := `{"a":{"zFirst":1,"aSecond":"<ok>"},"b":{"yFirst":true,"bSecond":false}}`; string(gotMap) != want {
		t.Fatalf("Marshal(map[string]any with Ordered) = %s, want %s", gotMap, want)
	}

	type wrapper struct {
		Second Ordered `json:"second"`
		First  any     `json:"first"`
	}
	gotStruct, err := Marshal(wrapper{Second: inner, First: []any{ptrInner}})
	if err != nil {
		t.Fatalf("Marshal(struct with Ordered) failed: %v", err)
	}
	if want := `{"first":[{"yFirst":true,"bSecond":false}],"second":{"zFirst":1,"aSecond":"<ok>"}}`; string(gotStruct) != want {
		t.Fatalf("Marshal(struct with Ordered) = %s, want %s", gotStruct, want)
	}
}

func TestSHA256Hex(t *testing.T) {
	if got := SHA256Hex(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("SHA256Hex(nil) = %s", got)
	}
	if got := SHA256Hex([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("SHA256Hex(abc) = %s", got)
	}
}
