package nbt

import (
	"unicode/utf16"
	"unicode/utf8"
)

// NBT strings use Java modified UTF-8 in files and on the wire. Measured
// with JDK 25 DataInputStream/DataOutputStream and a 26.2 anvil name:
// NUL uses two bytes; supplementary scalars use two encoded UTF-16 units.
// Unpaired surrogate units are retained as their three-byte encodings in
// Go strings, allowing Java strings without a Unicode scalar equivalent
// to survive decoding and re-encoding without replacement.
func encodeModifiedUTF8(s string, fallback bool) ([]byte, error) {
	b := make([]byte, 0, min(len(s), 65535))
	unit := func(v uint16) {
		switch {
		case v > 0 && v < 0x80:
			b = append(b, byte(v))
		case v < 0x800:
			b = append(b, 0xc0|byte(v>>6), 0x80|byte(v&63))
		default:
			b = append(b, 0xe0|byte(v>>12), 0x80|byte((v>>6)&63), 0x80|byte(v&63))
		}
	}
	for i := 0; i < len(s); {
		r, n := decodeJavaStringRune(s[i:])
		if r == utf8.RuneError && n == 1 {
			return nil, ErrBadString
		}
		i += n
		if r > 0xffff {
			high, low := utf16.EncodeRune(r)
			unit(uint16(high))
			unit(uint16(low))
		} else {
			unit(uint16(r))
		}
		if len(b) > 65535 {
			if fallback {
				return nil, nil
			}
			return nil, ErrBadString
		}
	}
	return b, nil
}

func decodeJavaStringRune(s string) (rune, int) {
	if len(s) >= 3 && s[0] == 0xed && s[1] >= 0xa0 && s[1] <= 0xbf && s[2]&0xc0 == 0x80 {
		return rune(s[0]&15)<<12 | rune(s[1]&63)<<6 | rune(s[2]&63), 3
	}
	return utf8.DecodeRuneInString(s)
}

// UTF16Len counts Java code units, including lone surrogates, without a copy.
func UTF16Len(s string) int {
	units := 0
	for len(s) > 0 {
		r, n := decodeJavaStringRune(s)
		s = s[n:]
		units++
		if r > 0xffff {
			units++
		}
	}
	return units
}

// UTF16Units includes lone surrogate units retained by the NBT decoder.
func UTF16Units(s string) []uint16 {
	units := make([]uint16, 0, len(s))
	for len(s) > 0 {
		r, n := decodeJavaStringRune(s)
		s = s[n:]
		if r > 0xffff {
			high, low := utf16.EncodeRune(r)
			units = append(units, uint16(high), uint16(low))
		} else {
			units = append(units, uint16(r))
		}
	}
	return units
}

func decodeModifiedUTF8(b []byte) (string, error) {
	units := make([]uint16, 0, len(b))
	for i := 0; i < len(b); {
		first := b[i]
		var v uint16
		var n int
		switch {
		case first < 0x80:
			v = uint16(first)
			n = 1
		case first&0xe0 == 0xc0:
			v = uint16(first & 31)
			n = 2
		case first&0xf0 == 0xe0:
			v = uint16(first & 15)
			n = 3
		default:
			return "", ErrBadString
		}
		if i+n > len(b) {
			return "", ErrBadString
		}
		for j := 1; j < n; j++ {
			if b[i+j]&0xc0 != 0x80 {
				return "", ErrBadString
			}
			v = v<<6 | uint16(b[i+j]&63)
		}
		units = append(units, v)
		i += n
	}
	return StringFromUTF16(units), nil
}

// StringFromUTF16 retains unpaired units in the NBT string representation.
func StringFromUTF16(units []uint16) string {
	out := make([]byte, 0, len(units))
	for i := 0; i < len(units); i++ {
		v := units[i]
		if v >= 0xd800 && v <= 0xdbff && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
			r := 0x10000 + (rune(v)-0xd800)*1024 + rune(units[i+1]) - 0xdc00
			out = utf8.AppendRune(out, r)
			i++
		} else if v >= 0xd800 && v <= 0xdfff {
			out = append(out, 0xe0|byte(v>>12), 0x80|byte((v>>6)&63), 0x80|byte(v&63))
		} else {
			out = utf8.AppendRune(out, rune(v))
		}
	}
	return string(out)
}
