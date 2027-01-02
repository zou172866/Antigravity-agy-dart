package installer

import (
	"math"
	"testing"
)

func TestDSHYAMLNumericScalarParity(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want any
	}{
		{"plain_dec", "v: 42\n", int64(42)},
		{"neg_dec", "v: -42\n", int64(-42)},
		{"pos_dec", "v: +42\n", int64(42)},
		{"leading_zero_base10", "v: 0755\n", int64(755)},
		{"neg_leading_zero_base10", "v: -0755\n", int64(-755)},
		{"leading_zero_89_base10", "v: 089\n", int64(89)},
		{"octal_0o", "v: 0o755\n", int64(0o755)},
		{"hex_0x", "v: 0x1a\n", int64(0x1a)},
		{"underscored_int_stays_string", "v: 1_000\n", "1_000"},
		{"underscored_hex_stays_string", "v: 0x1_0\n", "0x1_0"},
		{"binary_0b_stays_string", "v: 0b101\n", "0b101"},
		{"exponent_no_dot_float", "v: 1e5\n", float64(1e5)},
		{"exponent_neg_no_dot_float", "v: 1E-3\n", float64(1e-3)},
		{"exponent_with_dot_float", "v: 1.5e-2\n", float64(1.5e-2)},
		{"leading_dot_float", "v: .5\n", float64(0.5)},
		{"trailing_dot_float", "v: 5.\n", float64(5.0)},
		{"quoted_int_stays_string", "v: \"0755\"\n", "0755"},
		{"bool_true", "v: true\n", true},
		{"bool_false", "v: FALSE\n", false},
		{"yaml11_yes_stays_string", "v: yes\n", "yes"},
		{"yaml11_on_stays_string", "v: on\n", "on"},
		{"null_tilde", "v: ~\n", nil},
		{"null_word", "v: Null\n", nil},
		{"null_empty", "v:\n", nil},
		{"pos_inf", "v: .inf\n", math.Inf(1)},
		{"neg_inf", "v: -.Inf\n", math.Inf(-1)},
		{"nan_val", "v: .NaN\n", math.NaN()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseYAMLBlock(tc.yaml)
			if !ok {
				t.Fatalf("ParseYAMLBlock(%q) rejected, want ok", tc.yaml)
			}
			m, isMap := got.(map[string]any)
			if !isMap {
				t.Fatalf("ParseYAMLBlock(%q) = %T, want map[string]any", tc.yaml, got)
			}
			val := m["v"]
			if !DeepEqualYAML(val, tc.want) {
				t.Fatalf("ParseYAMLBlock(%q)[v] = %#v (%T), want %#v (%T)", tc.yaml, val, val, tc.want, tc.want)
			}
		})
	}

	// Verify DeepEqualYAML distinguishes string "1_000" from int64(1000) and "0b101" from int64(5)
	a, ok1 := ParseYAMLBlock("- v: 1_000\n")
	b, ok2 := ParseYAMLBlock("- v: 1000\n")
	if !ok1 || !ok2 || DeepEqualYAML(a, b) {
		t.Fatalf("expected 1_000 (string) != 1000 (int64): ok=(%v,%v) a=%#v b=%#v", ok1, ok2, a, b)
	}
	c, ok3 := ParseYAMLBlock("- v: 0755\n")
	d, ok4 := ParseYAMLBlock("- v: 755\n")
	if !ok3 || !ok4 || !DeepEqualYAML(c, d) {
		t.Fatalf("expected 0755 (base-10) == 755: ok=(%v,%v) c=%#v d=%#v", ok3, ok4, c, d)
	}
}

func TestDSHYAMLTabAndSecurityRejectionParity(t *testing.T) {
	rejectCases := []struct {
		name string
		yaml string
	}{
		{"tab_indent_root", "\tid: foo\n"},
		{"space_then_tab_indent", "  \tid: foo\n"},
		{"tab_after_seq_dash", "-\tid: foo\n"},
		{"space_tab_after_seq_dash", "-  \tid: foo\n"},
		{"tab_after_empty_seq_dash", "-\t\n"},
		{"multiline_seq_tab_next_line", "-\n\tid: foo\n"},
		{"nested_seq_tab_after_dash", "- items:\n  -\tbar\n"},
		{"block_scalar_tab_in_struct_indent", "- desc: |\n    ok\n  \tbad\n"},
		{"anchor", "- &a id: foo\n"},
		{"alias", "- *a\n"},
		{"tag", "- !!str foo\n"},
		{"directive", "%YAML 1.2\n- id: foo\n"},
		{"doc_start", "---\n- id: foo\n"},
		{"doc_end", "- id: foo\n...\n"},
		{"multi_doc", "- id: a\n---\n- id: b\n"},
		{"duplicate_key", "- id: a\n  id: b\n"},
		{"comment_inside_block", "- id: a # comment\n"},
		{"merge_key", "- <<: {}\n"},
		{"explicit_mapping_key", "- ? a\n  : b\n"},
		{"forbidden_at_scalar", "- id: @bad\n"},
		{"forbidden_backtick_scalar", "- id: `bad`\n"},
		{"trailing_garbage", "- id: a\n]garbage\n"},
	}
	for _, tc := range rejectCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if got, ok := ParseYAMLBlock(tc.yaml); ok {
				t.Fatalf("ParseYAMLBlock(%q) unexpectedly accepted -> %#v", tc.yaml, got)
			}
		})
	}

	acceptCases := []struct {
		name string
		yaml string
	}{
		{"quoted_tab", "- id: \"a\tb\"\n"},
		{"single_quoted_tab", "- id: 'a\tb'\n"},
		{"block_scalar_body_tab", "- desc: |\n    line1\n    \tindented_tab\n"},
		{"multiline_seq_spaces", "-\n  id: foo\n"},
		{"nested_seq_spaces", "- items:\n  - a\n  - b\n"},
		{"empty_seq_item", "-\n- id: b\n"},
		{"crlf_normal", "- id: a\r\n  val: 1e5\r\n"},
	}
	for _, tc := range acceptCases {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			if _, ok := ParseYAMLBlock(tc.yaml); !ok {
				t.Fatalf("ParseYAMLBlock(%q) unexpectedly rejected", tc.yaml)
			}
		})
	}
}
