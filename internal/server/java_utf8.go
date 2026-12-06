package server

import (
	"strings"
	"unicode/utf8"
)

// decodeJavaUTF8 replaces malformed input as the Java network string decoder
// does. A truncated sequence consumes its valid continuation prefix. A
// surrogate encoded directly in UTF-8 consumes its whole sequence.
func decodeJavaUTF8(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var text strings.Builder
	text.Grow(len(raw))
	for len(raw) != 0 {
		value, width := utf8.DecodeRune(raw)
		if value == utf8.RuneError && width == 1 {
			width = malformedJavaUTF8Width(raw)
		}
		text.WriteRune(value)
		raw = raw[width:]
	}
	return text.String()
}

func malformedJavaUTF8Width(raw []byte) int {
	if len(raw) < 2 {
		return 1
	}
	var expected int
	switch lead := raw[0]; {
	case lead >= 0xe0 && lead <= 0xef:
		if lead == 0xe0 && raw[1] < 0xa0 {
			return 1
		}
		expected = 3
	case lead >= 0xf0 && lead <= 0xf4:
		if (lead == 0xf0 && raw[1] < 0x90) || (lead == 0xf4 && raw[1] > 0x8f) {
			return 1
		}
		expected = 4
	default:
		return 1
	}
	width := 1
	for width < expected && width < len(raw) && raw[width]&0xc0 == 0x80 {
		width++
	}
	return width
}
