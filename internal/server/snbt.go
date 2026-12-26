package server

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SNBT for item modifiers and block/entity command arguments.
//
// Argument tokenization retains structured whitespace: compounds, lists,
// byte/int/long arrays, quoted
// and bare strings, and numbers. The parser below reads that subset
// and prints it back canonically - sorted keys, quoted strings,
// suffixed numbers - because the real server echoes what it read that
// way in its failures ("No key function in MapLike[{foo:\"bar\"}]" for
// an input written {foo:bar}).
//
// Error positions are offsets within the token, which errTokenOff turns
// into fail marks. Anything the probes did not pin is marked as a
// guess where it is made.

// snbtKind is one parsed value's shape.
type snbtKind int

const (
	snbtCompound snbtKind = iota
	snbtList
	snbtString
	snbtNumber
)

// snbtTag is one parsed value: a compound's entries, a list's items, a
// string, or a number kept in its canonical text (1.5d, 1b, -2). end is
// the offset just past the value, which is where the real server
// reports an id it read there but does not hold. quoted tells a quoted
// string from a bare word: after a complete value the reader wants ","
// for the former and "(" for the latter. numWant is what the reader
// reaches for after a complete number: "." for an integer, "e|E" for a
// dotted double.
type snbtTag struct {
	kind    snbtKind
	str     string
	num     string
	vals    map[string]*snbtTag
	items   []*snbtTag
	end     int
	keyPos  int // first insertion in a compound, including overwritten keys
	quoted  bool
	numWant string
}

// snbtError is a grammar failure at an offset within the token.
type snbtError struct {
	key  string
	with []any
	pos  int
}

// snbtLit builds a literal.incorrect failure expecting arg at pos.
func snbtLit(pos int, arg string) *snbtError {
	return &snbtError{key: "argument.literal.incorrect", with: []any{arg}, pos: pos}
}

// isBareChar reports whether c continues an unquoted word.
func isBareChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c >= '0' && c <= '9' || c == '_' || c == '.' ||
		c == '+' || c == '-'
}

// Java25 Character.isWhitespace includes the ASCII separators and excludes
// NEL/nonbreaking spaces. Preserve source offsets while skipping boundaries.
func snbtSkipWhitespace(s string, i int) int {
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r >= 0x1c && r <= 0x1f || unicode.IsSpace(r) && r != 0x85 && r != 0xa0 && r != 0x2007 && r != 0x202f {
			i += n
			continue
		}
		break
	}
	return i
}

// parseSNBTTag reads one value at i. A character that cannot start a
// value fails wanting an unquoted string at the end: {a:} and {foo:}
// both point past the token rather than at the brace.
func parseSNBTTag(s string, i int) (*snbtTag, int, *snbtError) {
	i = snbtSkipWhitespace(s, i)
	if i < len(s) {
		switch s[i] {
		case '{':
			return parseSNBTCompound(s, i)
		case '[':
			return parseSNBTList(s, i)
		case '"', '\'':
			str, next, ok := parseSNBTQuoted(s, i)
			if !ok {
				return nil, i, &snbtError{key: "snbt.parser.invalid_string_contents", pos: len(s)}
			}
			return &snbtTag{kind: snbtString, str: str, end: next, quoted: true}, next, nil
		}
		if isBareChar(s[i]) {
			return parseSNBTWord(s, i)
		}
	}
	// A character that cannot start a value fails there, not at the
	// end: [1,,2] points at the second comma.
	return nil, i, &snbtError{key: "snbt.parser.expected_unquoted_string", pos: i}
}

// Prefixes choose the integer radix. Decimal words can also be
// floating-point numbers or unquoted strings.
func parseSNBTWord(s string, i int) (*snbtTag, int, *snbtError) {
	if base, start := snbtRadixHead(s, i); base != 0 {
		v, fail := snbtRadixDigits(s, i, start, base)
		if fail != nil {
			if base == 16 && start < len(s) && isBareChar(s[start]) && snbtBareEnd(s, i) >= start {
				return snbtWordFallback(s, i)
			}
			return nil, fail.pos, fail
		}
		return v.scalar(s)
	}
	body, suffix, end, ok, xpos := snbtNumberToken(s, i)
	if ok {
		if berr := snbtBadExp(body, end); berr != nil {
			// The exponent marker commits: [1e] ends wanting "+".
			return nil, end, berr
		}
		if suffix == 0 {
			if k := snbtSkipWhitespace(s, end); k < len(s) && strings.IndexByte("fFdD", s[k]) >= 0 {
				suffix, end = s[k], k+1
			}
		}
		if snbtBadZero(body) && suffix != 'f' && suffix != 'F' && suffix != 'd' && suffix != 'D' {
			// An underscore immediately after the zero commits to the
			// decimal digits but leaves an integer suffix unread.
			start := snbtNumberStart(s, i)
			if start+1 < len(s) && s[start+1] == '_' {
				if suffix != 0 {
					end--
				}
				return nil, end, snbtLit(end, ".")
			}
			if suffix != 0 || (end < len(s) && (isWordLetter(s[end]) || s[end] == '+' || s[end] == '-')) {
				return snbtWordFallback(s, i)
			}
			return nil, end, snbtLit(end, ".")
		}
		// After digits-dot the reader still wants fraction digits, an
		// exponent, or the value's end: a second dot is not an
		// exponent marker, and neither is anything else that cannot
		// continue the number - [1..5], [1.+5] and [-5.x] all end
		// wanting a decimal numeral where the dot's tail stopped,
		// and a dot with nothing after it at all does too ([1.
		// ends wanting one at the end).
		if suffix == 0 && strings.HasSuffix(body, ".") {
			if end >= len(s) {
				return nil, end, &snbtError{key: "snbt.parser.expected_decimal_numeral", pos: end}
			}
			if c := s[end]; c != ',' && c != ']' && c != '}' && snbtSkipWhitespace(s, end) == end {
				return nil, end, &snbtError{key: "snbt.parser.expected_decimal_numeral", pos: end}
			}
		}
		if !strings.ContainsAny(body, ".eE") && (suffix == 0 || snbtIntegerWidth(suffix) != 0) {
			if suffix != 0 {
				end--
			}
			v := snbtInteger{digits: strings.TrimPrefix(body, "+"), radix: 10, end: end}
			return v.scalar(s)
		}
		bits, unit := 64, "d"
		if suffix == 'f' || suffix == 'F' {
			bits, unit = 32, "f"
		}
		if num, want, ok := snbtFloat(body, bits, unit, suffix != 0); ok {
			return &snbtTag{kind: snbtNumber, num: num, end: end, numWant: snbtFloatWant(body, suffix)}, end, nil
		} else if want == "INF" {
			// An explicit float suffix that still overflows is not a
			// number at all: [1e999f] ends as infinity_not_allowed.
			return nil, end, &snbtError{key: "snbt.parser.infinity_not_allowed", pos: end}
		} else if want != "" {
			return nil, end, snbtLit(end, want)
		}
	}
	if xpos >= 0 {
		// A zero-led run with a separator and no digit after it
		// wants the hex marker: [0_] ends wanting "x|X" past the
		// zero.
		return nil, xpos, snbtLit(xpos, "x|X")
	}
	// A sign or dot that starts no number still commits, but what it
	// commits to depends on what follows it: a letter or digit
	// anywhere in the word makes it a word (-abc, -.x, -..x and -..5
	// all end wanting "("), while a bare sign, a lone dot, and a sign
	// or dot left hanging before the closer want a decimal numeral
	// past what the number reader took (-. and +. end past the dot).
	if i < len(s) && (s[i] == '+' || s[i] == '-' || s[i] == '.') {
		j := i + 1
		if j >= len(s) || !isWordLetter(s[j]) {
			k := j
			for k < len(s) && isBareChar(s[k]) {
				if isWordLetter(s[k]) || s[k] >= '0' && s[k] <= '9' {
					goto word
				}
				k++
			}
			if j < len(s) && s[j] == '.' {
				return nil, j + 1, &snbtError{key: "snbt.parser.expected_decimal_numeral", pos: j + 1}
			}
			return nil, j, &snbtError{key: "snbt.parser.expected_decimal_numeral", pos: j}
		}
	}
word:
	return snbtWordFallback(s, i)
}

// snbtWordFallback reads the maximal bare word at i: true and false
// read as bytes but trailer like words, while other letter-led words
// are strings. A word opened by a sign, a dot or a digit is not a
// value the reader finishes: [-abc] and [007s] both end wanting "("
// past themselves, while [abc] reads as a string.
func snbtWordFallback(s string, i int) (*snbtTag, int, *snbtError) {
	j := snbtBareEnd(s, i)
	if s[i] == '+' || s[i] == '-' || s[i] == '.' || (s[i] >= '0' && s[i] <= '9') {
		return nil, j, snbtLit(j, "(")
	}
	return snbtBareWord(s[i:j], j)
}

func snbtBareEnd(s string, i int) int {
	for i < len(s) && isBareChar(s[i]) {
		i++
	}
	return i
}

// isWordLetter reports whether c opens a word the reader finishes:
// after a committed sign a letter runs to the word's end wanting "(".
func isWordLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// snbtNumberToken matches a number at i: a sign, digit runs with at
// most one dot (or a leading dot with digits), an optional exponent,
// and an optional single suffix letter. Underscores may separate
// digits: [1_2] reads 12, [1__2] too. It reports the body with
// separators stripped, the suffix, and the raw end offset. The
// exponent marker is always taken: 1e without digits still ends past
// the e, and the caller reports that. A separator with no digit after
// it ends the number: [1_] is no number at all (ok is false), and a
// zero-led run there ends wanting "x|X" past the zero, which comes
// back as xpos.
func snbtNumberToken(s string, i int) (body string, suffix byte, end int, ok bool, xpos int) {
	xpos = -1
	j := snbtNumberStart(s, i)
	intStart := j
	j, intDigits, intTrail := snbtDigitRun(s, j)
	intEnd := j
	fracStart := -1
	if intDigits > 0 {
		if j < len(s) && s[j] == '.' && !intTrail {
			fracStart = j + 1
			j++
			var fracTrail bool
			j, _, fracTrail = snbtDigitRun(s, j)
			intTrail = fracTrail
		}
	} else {
		if j >= len(s) || s[j] != '.' || j+1 >= len(s) || s[j+1] < '0' || s[j+1] > '9' {
			return "", 0, i, false, -1
		}
		fracStart = j + 1
		j++
		var fracTrail bool
		j, _, fracTrail = snbtDigitRun(s, j)
		intTrail = fracTrail
	}
	expStart := -1
	if j < len(s) && (s[j] == 'e' || s[j] == 'E') && !intTrail {
		expStart = j
		k := j + 1
		if k < len(s) && (s[k] == '+' || s[k] == '-') {
			k++
		}
		var expTrail bool
		k, _, expTrail = snbtDigitRun(s, k)
		intTrail = expTrail
		// The marker commits even with no digits after it: 1e ends
		// past the e, 1e+ past the sign.
		j = k
	}
	stripped := snbtStripSeps(s[intStart:intEnd])
	if fracStart >= 0 {
		fracEnd := j
		if expStart >= 0 {
			fracEnd = expStart
		}
		stripped += "." + snbtStripSeps(s[fracStart:fracEnd])
	}
	if expStart >= 0 {
		stripped += snbtStripSeps(s[expStart:j])
	}
	if intTrail {
		// A separator with no digit after it ends the number: [1_]
		// is no number, while a zero-led int run wants the hex
		// marker past its zero instead ([0_] ends wanting "x|X"
		// there). A trailing separator past the dot is always a
		// word: [.0_] ends wanting "(".
		firstDigit := intStart
		if intDigits == 0 {
			firstDigit = fracStart
		}
		if intDigits > 0 && firstDigit < len(s) && s[firstDigit] == '0' {
			return "", 0, firstDigit + 1, false, firstDigit + 1
		}
		return "", 0, i, false, -1
	}
	body = stripped
	if intStart != i {
		body = s[i:i+1] + stripped
	}
	// An int suffix fits any integer; on a dotted or exponent double
	// only a float suffix still fits: 1.5s ends past the 5, leaving
	// the s for the trailer. A bare exponent marker takes no suffix:
	// 1ef ends wanting "+" at the f, not past it. The probes pinned a
	// plain i suffix as an int ([1i] reads 1); doubles keep rejecting
	// it ([1.5i] ends wanting "e|E" at the i, probe pending).
	if j < len(s) && strings.IndexByte("bBsSlLfFdDiI", s[j]) >= 0 && snbtBadExp(body, j) == nil {
		dd := strings.ContainsAny(body, ".eE")
		if !dd || s[j] == 'f' || s[j] == 'F' || s[j] == 'd' || s[j] == 'D' {
			suffix, j = s[j], j+1
		}
	}
	return body, suffix, j, true, -1
}

// snbtDigitRun scans digits with underscore separators at j, reporting
// the offset past them, how many digits they held, and whether a
// separator with no digit after it ends the run. A leading separator
// is not one: [_1] scans no digits.
func snbtDigitRun(s string, j int) (int, int, bool) {
	digits := 0
	trail := false
	for j < len(s) {
		c := s[j]
		if c >= '0' && c <= '9' {
			j++
			digits++
			trail = false
			continue
		}
		if c == '_' && digits > 0 {
			j++
			trail = true
			continue
		}
		break
	}
	return j, digits, trail
}

// snbtStripSeps drops the underscore separators from a digit run.
func snbtStripSeps(run string) string {
	if strings.IndexByte(run, '_') < 0 {
		return run
	}
	var b strings.Builder
	for i := 0; i < len(run); i++ {
		if run[i] != '_' {
			b.WriteByte(run[i])
		}
	}
	return b.String()
}

// The next possible token determines the reported literal when a
// separator is missing after a floating-point value.
func snbtFloatWant(body string, suffix byte) string {
	if suffix != 0 {
		return ","
	}
	if strings.ContainsAny(body, "eE") {
		return "f|F"
	}
	return "e|E"
}

// snbtBadExp reports a committed exponent marker with no digits: 1e
// ends wanting the sign, 1e+ wanting a decimal numeral past the sign.
func snbtBadExp(body string, end int) *snbtError {
	n := len(body)
	if n >= 1 && (body[n-1] == 'e' || body[n-1] == 'E') {
		return snbtLit(end, "+")
	}
	if n >= 2 && (body[n-2] == 'e' || body[n-2] == 'E') &&
		(body[n-1] == '+' || body[n-1] == '-') {
		return &snbtError{key: "snbt.parser.expected_decimal_numeral", pos: end}
	}
	return nil
}

// snbtBadZero reports the leading zeroes the real server does not
// take: 007 fails where 0, 0.5 and even 00.5 pass.
func snbtBadZero(body string) bool {
	intPart := body
	if strings.HasPrefix(intPart, "+") || strings.HasPrefix(intPart, "-") {
		intPart = intPart[1:]
	}
	if dot := strings.IndexAny(intPart, ".eE"); dot >= 0 {
		return false
	}
	return len(intPart) > 1 && strings.HasPrefix(intPart, "0")
}

// snbtBareWord classifies a non-numeric word: true and false read as
// bytes but trailer like words, ending wanting "(" past themselves.
func snbtBareWord(w string, end int) (*snbtTag, int, *snbtError) {
	switch w {
	case "true":
		return &snbtTag{kind: snbtNumber, num: "1b", end: end, numWant: "("}, end, nil
	case "false":
		return &snbtTag{kind: snbtNumber, num: "0b", end: end, numWant: "("}, end, nil
	}
	return &snbtTag{kind: snbtString, str: w, end: end}, end, nil
}

// snbtFloat canonicalizes a decimal word through a float of the tag's
// width, printed the way Java's Double and Float toString print: 2.0
// reads back as 2.0d, [1e-320] as 1.0E-320d. A double that overflows
// wants a float suffix instead ([1e999] ends wanting "f|F"), but an
// explicit suffix that still overflows is not a number at all: [1e999f]
// ends as infinity_not_allowed.
func snbtFloat(body string, bitSize int, suffix string, explicit bool) (num, want string, ok bool) {
	f, err := strconv.ParseFloat(body, bitSize)
	if math.IsInf(f, 0) {
		if explicit {
			return "", "INF", false
		}
		return "", "f|F", false
	}
	if err != nil {
		return "", "", false
	}
	// Parsed NBT float and double tags canonicalize either signed zero to
	// positive zero; keep the original width and all nonzero values.
	if f == 0 {
		f = 0
	}
	return snbtJavaFloat(f, bitSize) + suffix, "", true
}

// snbtJavaFloat prints f the way Java's Double and Float toString do.
// The shortest digits that parse back are not always what it prints:
// 5e-324 parses to the least denormal but reads back as 4.9E-324d,
// while 1e-320 reads back as 1.0E-320d. What it prints is the shortest
// rounding of the exact value with at least two significant digits
// that reads back: rounding the least denormal to one digit gives
// 5E-324, which parses back but is not what it prints, while two
// digits give 4.9E-324. The search below rounds the exact decimal
// expansion - from math/big, which is exact for binary floats - to n
// digits for n upward from two, renders the rounding in Java's
// notation, and takes the first that parses back to f and re-derives
// itself. Past the cap a value falls back to Go's shortest digits in
// Java's notation; the probes have not caught that path firing.
func snbtJavaFloat(f float64, bitSize int) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	neg := math.Signbit(f)
	digits, exp := snbtExactDigits(f)
	maxN := 20
	if bitSize == 32 {
		maxN = 12
	}
	for n := 2; n <= maxN; n++ {
		d, e := snbtRoundSig(digits, exp, n)
		c := snbtRenderJava(d, e, neg)
		if g, err := strconv.ParseFloat(c, bitSize); err != nil || g != f {
			continue
		}
		rd, re := snbtRoundSig(digits, exp, snbtSigCount(c))
		if snbtRenderJava(rd, re, neg) == c {
			return c
		}
	}
	e := strconv.FormatFloat(f, 'e', -1, bitSize)
	return snbtRenderGoShortest(e, neg)
}

// snbtExactDigits returns the exact decimal significant digits of a
// nonzero finite float and the decimal exponent of its first digit: a
// binary fraction always terminates in decimal, and 1200 fraction
// digits hold the longest expansion one needs.
func snbtExactDigits(f float64) (digits string, exp int) {
	r := new(big.Rat).SetFloat64(math.Abs(f))
	s := r.FloatString(1200)
	dot := strings.IndexByte(s, '.')
	intPart, fracPart := s[:dot], s[dot+1:]
	intPart = strings.TrimLeft(intPart, "0")
	if intPart != "" {
		digits = strings.TrimRight(intPart+fracPart, "0")
		return digits, len(intPart) - 1
	}
	k := 0
	for k < len(fracPart) && fracPart[k] == '0' {
		k++
	}
	digits = strings.TrimRight(fracPart[k:], "0")
	return digits, -(k + 1)
}

// snbtRoundSig rounds exact significant digits with decimal exponent
// exp to n digits, half up: a carry past the front pushes the exponent
// one up.
func snbtRoundSig(digits string, exp, n int) (string, int) {
	if n >= len(digits) {
		return digits, exp
	}
	pre, next := digits[:n], digits[n]
	if next < '5' {
		return pre, exp
	}
	b := []byte(pre)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] != '9' {
			b[i]++
			return string(b), exp
		}
		b[i] = '0'
	}
	return "1", exp + 1
}

// snbtSigCount counts the significant digits in a rendered mantissa:
// the digits past the point without trailing zeroes.
func snbtSigCount(c string) int {
	m := c
	if strings.HasPrefix(m, "-") {
		m = m[1:]
	}
	if i := strings.IndexAny(m, "Ee"); i >= 0 {
		m = m[:i]
	}
	m = strings.Replace(m, ".", "", 1)
	m = strings.TrimLeft(m, "0")
	m = strings.TrimRight(m, "0")
	if m == "" {
		return 1
	}
	return len(m)
}

// snbtRenderJava renders significant digits with decimal exponent exp
// in Java's notation: plain between 1e-3 and 1e7, scientific outside,
// with trailing fraction zeroes stripped past one digit.
func snbtRenderJava(digits string, exp int, neg bool) string {
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		digits = "0"
	}
	var out string
	switch {
	case exp < -3 || exp >= 7:
		rest := digits[1:]
		if rest == "" {
			rest = "0"
		}
		out = digits[:1] + "." + rest + "E" + strconv.Itoa(exp)
	case exp+1 <= 0:
		out = "0." + strings.Repeat("0", -exp-1) + digits
	case exp+1 >= len(digits):
		out = digits + strings.Repeat("0", exp+1-len(digits)) + ".0"
	default:
		out = digits[:exp+1] + "." + digits[exp+1:]
	}
	if i := strings.IndexByte(out, 'E'); i < 0 {
		if dot := strings.IndexByte(out, '.'); dot >= 0 {
			out = strings.TrimRight(out, "0")
			if strings.HasSuffix(out, ".") {
				out += "0"
			}
		}
	} else {
		head, tail := out[:i], out[i:]
		if dot := strings.IndexByte(head, '.'); dot >= 0 {
			head = strings.TrimRight(head, "0")
			if strings.HasSuffix(head, ".") {
				head += "0"
			}
		}
		out = head + tail
	}
	if neg {
		return "-" + out
	}
	return out
}

// snbtRenderGoShortest renders Go's shortest scientific digits in
// Java's notation: the fallback when the rounding search exhausts its
// cap.
func snbtRenderGoShortest(e string, neg bool) string {
	if strings.HasPrefix(e, "-") {
		e = e[1:]
	}
	ei := strings.IndexByte(e, 'e')
	mant, expStr := e[:ei], e[ei+1:]
	exp, _ := strconv.Atoi(expStr)
	return snbtRenderJava(strings.Replace(mant, ".", "", 1), exp, neg)
}

// parseSNBTQuoted reads a quoted string at i, handling the escapes.
func parseSNBTQuoted(s string, i int) (string, int, bool) {
	q := s[i]
	var b strings.Builder
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		if c == q {
			return b.String(), j + 1, true
		}
		if c == '\\' && j+1 < len(s) {
			j++
			switch s[j] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'u':
				if j+4 < len(s) {
					if n, err := strconv.ParseUint(s[j+1:j+5], 16, 32); err == nil {
						b.WriteRune(rune(n))
						j += 4
						break
					}
				}
				b.WriteByte('u')
			default:
				b.WriteByte(s[j])
			}
			continue
		}
		b.WriteByte(c)
	}
	return "", i, false
}

// parseSNBTCompound reads a compound at i; s[i] is '{'.
func parseSNBTCompound(s string, i int) (*snbtTag, int, *snbtError) {
	tag := &snbtTag{kind: snbtCompound, vals: map[string]*snbtTag{}}
	i = snbtSkipWhitespace(s, i+1)
	if i < len(s) && s[i] == '}' {
		tag.end = i + 1
		return tag, i + 1, nil
	}
	for {
		var key string
		if i < len(s) && (s[i] == '"' || s[i] == '\'') {
			k, next, ok := parseSNBTQuoted(s, i)
			if !ok {
				return nil, i, &snbtError{key: "snbt.parser.invalid_string_contents", pos: len(s)}
			}
			key, i = k, next
		} else {
			j := i
			for j < len(s) && isBareChar(s[j]) {
				j++
			}
			if j == i {
				// No key where one starts: {a:1, ends wanting a quote.
				return nil, i, snbtLit(i, `"`)
			}
			key, i = s[i:j], j
		}
		i = snbtSkipWhitespace(s, i)
		if i >= len(s) || s[i] != ':' {
			return nil, i, snbtLit(i, ":")
		}
		i++
		val, next, lerr := parseSNBTTag(s, i)
		if lerr != nil {
			return nil, next, lerr
		}
		val.keyPos = i
		if prev := tag.vals[key]; prev != nil {
			val.keyPos = prev.keyPos
		}
		tag.vals[key] = val
		i = snbtSkipWhitespace(s, next)
		if i < len(s) && s[i] == ',' {
			i = snbtSkipWhitespace(s, i+1)
			// A comma before the closer is tolerated: {a:1,} decodes
			// the {a:1} part.
			if i < len(s) && s[i] == '}' {
				tag.end = i + 1
				return tag, i + 1, nil
			}
			continue
		}
		if i < len(s) && s[i] == '}' {
			tag.end = i + 1
			return tag, i + 1, nil
		}
		// After a complete value the reader reaches for more of it
		// first: the want depends on what it read, a number reaching
		// for "." ({a:1] and [1,2 both end there), a bare string for
		// "(" ([b;1] and {function:minecraft:x} both end there). A
		// compound or list reaching past its bracket is a guess.
		if terr := snbtTrailer(s, i, val, '}'); terr != nil {
			return nil, i, terr
		}
	}
}

// snbtTrailer reports what follows a complete value mid-structure:
// nothing when a separator or the closer follows, else the
// type-based want: a number reaches for more of itself, a bare word
// for "(", a quoted string, compound or list for ",".
func snbtTrailer(s string, i int, val *snbtTag, closer byte) *snbtError {
	if i < len(s) && (s[i] == ',' || s[i] == closer) {
		return nil
	}
	if val.kind == snbtNumber {
		want := val.numWant
		if want == "" {
			want = "."
		}
		return snbtLit(i, want)
	}
	if val.kind == snbtString && !val.quoted {
		return snbtLit(i, "(")
	}
	return snbtLit(i, ",")
}

// parseSNBTList reads a list or typed array at i; s[i] is '['.
func parseSNBTList(s string, i int) (*snbtTag, int, *snbtError) {
	tag := &snbtTag{kind: snbtList}
	i = snbtSkipWhitespace(s, i+1)
	if i < len(s) && s[i] == ']' {
		tag.end = i + 1
		return tag, i + 1, nil
	}
	var arrayType byte
	if i+1 < len(s) && s[i+1] == ';' && (s[i] == 'B' || s[i] == 'I' || s[i] == 'L') {
		arrayType = s[i]
		i += 2
	}
	if arrayType != 0 {
		// The list tag carries the array letter in str so a value
		// conversion can rebuild [B;], [I;] or [L;] from the items.
		tag.str = string(arrayType)
		return parseSNBTArray(s, i, arrayType, tag)
	}
	fresh := true
	for {
		if fresh && (i >= len(s) || (s[i] != '{' && s[i] != '[' && s[i] != '"' && s[i] != '\'' && !isBareChar(s[i]))) {
			// Where the first element starts the reader still wants
			// its array marker: "[" alone and "[," both end wanting
			// "B". Past a comma the same spot wants an unquoted
			// string instead ([1,).
			return nil, i, snbtLit(i, "B")
		}
		el, next, lerr := parseSNBTTag(s, i)
		if lerr != nil {
			return nil, next, lerr
		}
		tag.items = append(tag.items, el)
		i = snbtSkipWhitespace(s, next)
		fresh = false
		if i < len(s) && s[i] == ',' {
			i = snbtSkipWhitespace(s, i+1)
			// A comma before the closer is tolerated: [1,] is [1].
			if i < len(s) && s[i] == ']' {
				tag.end = i + 1
				return tag, i + 1, nil
			}
			continue
		}
		if i < len(s) && s[i] == ']' {
			tag.end = i + 1
			return tag, i + 1, nil
		}
		if terr := snbtTrailer(s, i, el, ']'); terr != nil {
			return nil, i, terr
		}
	}
}

// snbtCanon prints a tag the way the real server echoes what it read:
// sorted keys, quoted strings, canonical numbers, no spaces.
func snbtCanon(t *snbtTag) string {
	switch t.kind {
	case snbtString:
		return `"` + snbtEscape(t.str) + `"`
	case snbtNumber:
		return t.num
	case snbtList:
		parts := make([]string, 0, len(t.items))
		for _, el := range t.items {
			parts = append(parts, snbtCanon(el))
		}
		return "[" + strings.Join(parts, ",") + "]"
	default:
		keys := make([]string, 0, len(t.vals))
		for k := range t.vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, snbtCanonKey(k)+":"+snbtCanon(t.vals[k]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
}

// snbtCanonKey prints a compound key bare when it parses bare.
func snbtCanonKey(k string) string {
	if k == "" {
		return `""`
	}
	for i := 0; i < len(k); i++ {
		if !isBareChar(k[i]) {
			return `"` + snbtEscape(k) + `"`
		}
	}
	return k
}

// snbtEscape escapes a string for the canonical echo.
func snbtEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// snbtNum coerces a numeric tag to float64; non-numbers read 0.
func snbtNum(t *snbtTag) float64 {
	if t == nil || t.kind != snbtNumber {
		return 0
	}
	f, _ := strconv.ParseFloat(strings.TrimRight(t.num, "bslfBSLFdiI"), 64)
	return f
}
