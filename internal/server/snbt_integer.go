package server

import (
	"strconv"
	"strings"
)

// SNBT permits both signed and unsigned input. The resulting NBT
// number has a signed representation at the requested width.
type snbtInteger struct {
	digits string
	radix  int
	bits   int
	signed bool
	end    int
	want   string
}

func snbtIntegerWidth(c byte) int {
	switch c {
	case 'b', 'B':
		return 8
	case 's', 'S':
		return 16
	case 'i', 'I':
		return 32
	case 'l', 'L':
		return 64
	}
	return 0
}

// A lone s selects a short. Before another width it selects signed
// input. Whitespace can separate either suffix from the number.
func (v *snbtInteger) suffix(s string, array byte) *snbtError {
	v.bits = snbtIntegerWidth(array)
	v.want = "u|U"
	if array == 0 {
		v.bits = 32
		if v.radix == 10 {
			v.want = "."
		}
	}
	v.signed = v.radix == 10
	pos := snbtSkipWhitespace(s, v.end)
	if pos == len(s) {
		return nil
	}
	c := s[pos]
	if c == 's' || c == 'S' || c == 'u' || c == 'U' {
		pos = snbtSkipWhitespace(s, pos+1)
		if pos == len(s) || snbtIntegerWidth(s[pos]) == 0 {
			if c == 'u' || c == 'U' {
				return snbtLit(pos, "b|B")
			}
			v.end, v.bits, v.want = pos, 16, "b|B"
			return nil
		}
		v.signed = c == 's' || c == 'S'
	}
	if bits := snbtIntegerWidth(s[pos]); bits != 0 {
		v.end, v.bits, v.want = pos+1, bits, ","
	}
	return nil
}

func snbtNumberStart(s string, i int) int {
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		return snbtSkipWhitespace(s, i+1)
	}
	return i
}

// A zero with a b suffix is ambiguous. A separator or the end of
// input makes it a byte, otherwise the b introduces a binary value.
func snbtRadixHead(s string, i int) (int, int) {
	zero := snbtNumberStart(s, i)
	if zero >= len(s) || s[zero] != '0' {
		return 0, 0
	}
	p := snbtSkipWhitespace(s, zero+1)
	if p >= len(s) {
		return 0, 0
	}
	switch s[p] {
	case 'x', 'X':
		return 16, snbtSkipWhitespace(s, p+1)
	case 'b', 'B':
		j := snbtSkipWhitespace(s, p+1)
		if j < len(s) && s[j] != ',' && s[j] != ']' && s[j] != '}' {
			return 2, j
		}
	}
	return 0, 0
}

func snbtRadixDigits(s string, i, start, radix int) (snbtInteger, *snbtError) {
	end := start
	for end < len(s) {
		c := s[end]
		binary := c == '0' || c == '1'
		hex := radix == 16 && (c >= '2' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
		if c != '_' && !binary && !hex {
			break
		}
		end++
	}
	if end == start {
		key := "snbt.parser.expected_binary_numeral"
		if radix == 16 {
			key = "snbt.parser.expected_hex_numeral"
		}
		return snbtInteger{}, &snbtError{key: key, pos: start}
	}
	if s[start] == '_' || s[end-1] == '_' {
		return snbtInteger{}, &snbtError{key: "snbt.parser.underscore_not_allowed", pos: start}
	}
	digits := snbtStripSeps(s[start:end])
	if s[i] == '-' {
		digits = "-" + digits
	}
	return snbtInteger{digits: digits, radix: radix, end: end}, nil
}

func (v snbtInteger) value(array byte) (string, *snbtError) {
	bits := v.bits
	if array != 0 && bits > snbtIntegerWidth(array) {
		return "", &snbtError{key: "snbt.parser.invalid_array_element_type"}
	}
	if !v.signed && strings.HasPrefix(v.digits, "-") {
		return "", &snbtError{key: "snbt.parser.expected_non_negative_number"}
	}
	d, base := v.digits, v.radix
	var n int64
	var bad string
	// Byte and short literals are parsed as signed 32-bit integers
	// before the narrower range is checked.
	if v.signed || bits < 32 {
		raw, err := strconv.ParseInt(d, base, max(32, bits))
		if err != nil {
			bad = "For input string: \"" + d + "\""
			if base != 10 {
				bad += " under radix " + strconv.Itoa(base)
			}
		} else if v.signed {
			if bits < 32 && (raw < -(1<<(bits-1)) || raw >= (1<<(bits-1))) {
				bad = "Value out of range. Value:\"" + d + "\" Radix:" + strconv.Itoa(base)
			}
		} else if raw >= 1<<bits {
			bad = "out of range: " + strconv.FormatInt(raw, 10)
		}
		n = raw
	} else {
		raw, err := strconv.ParseUint(d, base, bits)
		if err != nil {
			typ := "int"
			if bits == 64 {
				typ = "long"
			}
			bad = "String value " + d + " exceeds range of unsigned " + typ + "."
		}
		n = int64(raw)
	}
	if bad != "" {
		return "", &snbtError{key: "snbt.parser.number_parse_failure", with: []any{bad}}
	}
	shift := 64 - bits
	n = n << shift >> shift
	if array != 0 {
		bits = snbtIntegerWidth(array)
	}
	suffix := ""
	switch bits {
	case 8:
		suffix = "b"
	case 16:
		suffix = "s"
	case 64:
		suffix = "L"
	}
	return strconv.FormatInt(n, 10) + suffix, nil
}

func (v snbtInteger) scalar(s string) (*snbtTag, int, *snbtError) {
	if fail := v.suffix(s, 0); fail != nil {
		return nil, fail.pos, fail
	}
	num, fail := v.value(0)
	if fail != nil {
		fail.pos = v.end
		if v.want != "," {
			fail = snbtLit(snbtSkipWhitespace(s, v.end), v.want)
		}
		return nil, fail.pos, fail
	}
	return &snbtTag{kind: snbtNumber, num: num, end: v.end, numWant: v.want}, v.end, nil
}

// Typed arrays use their own element width for unsuffixed integers.
// A narrower suffix is evaluated first, then sign-extended to the array
// type. Lexical failures are immediate. A conversion failure is only
// reported after a syntactically complete array.
func parseSNBTArray(s string, i int, array byte, tag *snbtTag) (*snbtTag, int, *snbtError) {
	var conversion *snbtError
	i = snbtSkipWhitespace(s, i)
	for i >= len(s) || s[i] != ']' {
		v, lexical := snbtArrayInteger(s, i)
		if lexical != nil {
			return nil, lexical.pos, lexical
		}
		if lexical = v.suffix(s, array); lexical != nil {
			return nil, lexical.pos, lexical
		}
		if conversion == nil {
			var num string
			num, conversion = v.value(array)
			if conversion == nil {
				tag.items = append(tag.items, &snbtTag{kind: snbtNumber, num: num, end: v.end})
			}
		}
		i = snbtSkipWhitespace(s, v.end)
		if i < len(s) && s[i] == ']' {
			break
		}
		if i >= len(s) || s[i] != ',' {
			return nil, i, snbtLit(i, v.want)
		}
		i = snbtSkipWhitespace(s, i+1)
	}
	tag.end = i + 1
	if conversion != nil {
		conversion.pos = tag.end
		return nil, tag.end, conversion
	}
	return tag, tag.end, nil
}

func snbtArrayInteger(s string, i int) (snbtInteger, *snbtError) {
	if base, digits := snbtRadixHead(s, i); base != 0 {
		return snbtRadixDigits(s, i, digits, base)
	}
	start := snbtNumberStart(s, i)
	end, _, trailing := snbtDigitRun(s, start)
	if end == start {
		if start == i {
			return snbtInteger{}, snbtLit(i, "+")
		}
		return snbtInteger{}, snbtLit(start, "0")
	}
	if s[start] == '0' && (start+1 < len(s) && s[start+1] == '_' || trailing) {
		return snbtInteger{}, snbtLit(start+1, "x|X")
	}
	if trailing {
		return snbtInteger{}, snbtLit(i, "+")
	}
	d := snbtStripSeps(s[start:end])
	if len(d) > 1 && d[0] == '0' {
		return snbtInteger{}, &snbtError{key: "snbt.parser.leading_zero_not_allowed", pos: end}
	}
	if s[i] == '-' {
		d = "-" + d
	}
	return snbtInteger{digits: d, radix: 10, end: end}, nil
}
