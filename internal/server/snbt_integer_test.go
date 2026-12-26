package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSNBTIntegerValues(t *testing.T) {
	check := func(input string, want any) {
		t.Helper()
		tag, end, err := parseSNBTTag(input, 0)
		if err != nil || end != len(input) {
			t.Fatalf("%q stopped at %d with %v", input, end, err)
		}
		if got := snbtToValue(tag); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q got %T(%v), want %T(%v)", input, got, got, want, want)
		}
	}
	for i := range 256 {
		check(fmt.Sprintf("0b%08bb", i), int8(i))
		check(fmt.Sprintf("0x%02Xub", i), int8(i))
		check(fmt.Sprintf("%dub", i), int8(i))
		check(fmt.Sprintf("%dsb", int8(i)), int8(i))
	}
	for _, tc := range []struct {
		input string
		want  any
	}{
		{"0b", int8(0)}, {"0 B", int8(0)}, {"0b0", int32(0)},
		{"- 0 b 10sb", int8(-2)}, {"0 x f", int32(15)}, {"0xff", int32(255)},
		{"0b10__10us", int16(10)}, {"0xFFFFs", int16(-1)}, {"-0x8000ss", int16(-32768)},
		{"-0b11si", int32(-3)}, {"0x80000000i", int32(-2147483648)}, {"4294967295ui", int32(-1)},
		{"0xffffffffffffffffL", int64(-1)}, {"18446744073709551615ul", int64(-1)},
		{"0x100000000L", int64(4294967296)}, {"001  f", float32(1)}, {"00.05", float64(.05)},
		{"[B;0b1,0xff,+1sb,-128b,255ub,]", []byte{1, 255, 1, 128, 255}},
		{"[I;0xffub,65535us,0xff,0b101]", []int32{-1, -1, 255, 5}},
		{"[L;0xffffffff,0xffffffffui,0xffffus,0b11]", []int64{4294967295, -1, -1, 3}},
	} {
		check(tc.input, tc.want)
	}
}

func TestSNBTIntegerFailures(t *testing.T) {
	for _, tc := range []struct{ marked, key, arg string }{
		{"{a:0b|2}", "snbt.parser.expected_binary_numeral", ""},
		{"{a:0b|1_}", "snbt.parser.underscore_not_allowed", ""},
		{"{a:0b11|2}", "argument.literal.incorrect", "u|U"},
		{"{a:0b11u |}", "argument.literal.incorrect", "b|B"},
		{"{a:-0b1b|}", "snbt.parser.expected_non_negative_number", ""},
		{"{a:01b|}", "argument.literal.incorrect", "("},
		{"{a:0|1_x}", "argument.literal.incorrect", "x|X"},
		{"{a:0_1|b}", "argument.literal.incorrect", "."},
		{"{a:0b11111111sb|}", "snbt.parser.number_parse_failure", `Value out of range. Value:"11111111" Radix:2`},
		{"{a:0x100ub|}", "snbt.parser.number_parse_failure", "out of range: 256"},
		{"{a:0x80000000si|}", "snbt.parser.number_parse_failure", `For input string: "80000000" under radix 16`},
		{"[1e|f]", "argument.literal.incorrect", "+"},
		{"[1e+|f]", "snbt.parser.expected_decimal_numeral", ""},
		{"[1E-|f]", "snbt.parser.expected_decimal_numeral", ""},
		{"{a:[B;0b1s,1]|}", "snbt.parser.invalid_array_element_type", ""},
		{"{a:[I;0b1L,0b0]|}", "snbt.parser.invalid_array_element_type", ""},
		{"{a:[B;0b1s,0b0|x]}", "argument.literal.incorrect", "u|U"},
		{"{a:[I;0x|_1]}", "snbt.parser.underscore_not_allowed", ""},
	} {
		before, after, _ := strings.Cut(tc.marked, "|")
		_, _, err := parseSNBTTag(before+after, 0)
		var args []any
		if tc.arg != "" {
			args = []any{tc.arg}
		}
		if err == nil || err.key != tc.key || err.pos != len(before) || !reflect.DeepEqual(err.with, args) {
			t.Errorf("%s got %#v, want %s %v at %d", tc.marked, err, tc.key, args, len(before))
		}
	}
}
