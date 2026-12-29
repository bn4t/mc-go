package server

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"mc-go/internal/nbt"
)

// maxFunctionLineLength mirrors vanilla's CommandFunction line length ceiling
// (2,000,000 UTF-16 code units), enforced during continuation joining and macro
// template substitution.
const maxFunctionLineLength = 2_000_000

// macroTemplate represents a parsed `$` macro command line split into literal
// segments interleaved with `$(var)` variable names.
type macroTemplate struct {
	segments  []string
	variables []string
}

// splitFunctionLines splits raw .mcfunction text on \r\n, \n, or \r without
// emitting a trailing empty line after a final line terminator, matching Java's
// BufferedReader.lines().
func splitFunctionLines(raw string) []string {
	if raw == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '\n':
			lines = append(lines, raw[start:i])
			start = i + 1
		case '\r':
			lines = append(lines, raw[start:i])
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(raw) {
		lines = append(lines, raw[start:])
	}
	return lines
}

// trimJava strips leading and trailing ASCII control/space bytes (<= 0x20),
// matching Java String.trim().
func trimJava(s string) string {
	start := 0
	for start < len(s) && s[start] <= ' ' {
		start++
	}
	end := len(s)
	for end > start && s[end-1] <= ' ' {
		end--
	}
	return s[start:end]
}

// parseFunctionFileLines parses a .mcfunction file with vanilla's exact line
// continuation, comment, leading-slash, macro template, and plain-command
// validation rules. Returns ok=false if the file fails compilation.
func parseFunctionFileLines(raw string, known map[string]bool) ([]string, bool) {
	rawLines := splitFunctionLines(raw)
	var out []string
	for i := 0; i < len(rawLines); i++ {
		line := trimJava(rawLines[i])
		if len(line) > 0 && line[len(line)-1] == '\\' {
			buf := []byte(line)
			u16 := nbt.UTF16Len(line)
			for {
				i++
				if i >= len(rawLines) {
					return nil, false
				}
				next := trimJava(rawLines[i])
				buf = append(buf[:len(buf)-1], next...)
				u16 = u16 - 1 + nbt.UTF16Len(next)
				if u16 > maxFunctionLineLength {
					return nil, false
				}
				if len(buf) == 0 || buf[len(buf)-1] != '\\' {
					line = string(buf)
					break
				}
			}
		} else if nbt.UTF16Len(line) > maxFunctionLineLength {
			return nil, false
		}
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '/' {
			return nil, false
		}
		if line[0] == '$' {
			if _, ok := parseMacroTemplate(line[1:]); !ok {
				return nil, false
			}
			out = append(out, line)
			continue
		}
		fields := splitCommandArgs(line)
		if len(fields) == 0 || !known[fields[0]] || commandLevel(fields[0]) > functionPermLevel || len(fields) == 1 && commandNeedsArgs[fields[0]] {
			return nil, false
		}
		out = append(out, line)
	}
	return out, true
}

// parseMacroTemplate parses the body of a `$` macro line (without the leading
// `$`). A valid macro line contains at least one `$(var)` placeholder whose
// name consists only of Unicode letters, digits, or `_` (empty `$()` is valid).
// Unpaired `$` characters not followed by `(` remain literal.
func parseMacroTemplate(body string) (macroTemplate, bool) {
	var tmpl macroTemplate
	cursor := 0
	n := len(body)
	pos := strings.IndexByte(body, '$')
	for pos != -1 {
		if pos == n-1 || body[pos+1] != '(' {
			next := strings.IndexByte(body[pos+1:], '$')
			if next == -1 {
				break
			}
			pos = pos + 1 + next
			continue
		}
		tmpl.segments = append(tmpl.segments, body[cursor:pos])
		closeRel := strings.IndexByte(body[pos+1:], ')')
		if closeRel == -1 {
			return macroTemplate{}, false
		}
		closeIdx := pos + 1 + closeRel
		name := body[pos+2 : closeIdx]
		if !isValidMacroVarName(name) {
			return macroTemplate{}, false
		}
		tmpl.variables = append(tmpl.variables, name)
		cursor = closeIdx + 1
		next := strings.IndexByte(body[cursor:], '$')
		if next == -1 {
			break
		}
		pos = cursor + next
	}
	if cursor == 0 {
		return macroTemplate{}, false
	}
	if cursor != n {
		tmpl.segments = append(tmpl.segments, body[cursor:])
	}
	return tmpl, true
}

func isValidMacroVarName(name string) bool {
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func (t macroTemplate) substitute(values []string) (string, bool) {
	var sb strings.Builder
	for i, v := range values {
		sb.WriteString(t.segments[i])
		sb.WriteString(v)
		if nbt.UTF16Len(sb.String()) > maxFunctionLineLength {
			return "", false
		}
	}
	if len(t.segments) > len(t.variables) {
		sb.WriteString(t.segments[len(t.segments)-1])
	}
	res := sb.String()
	if nbt.UTF16Len(res) > maxFunctionLineLength {
		return "", false
	}
	return res, true
}

func isMacroFunctionLines(lines []string) bool {
	for _, line := range lines {
		if strings.HasPrefix(line, "$") {
			return true
		}
	}
	return false
}

// instantiateFunction resolves any `$` macro lines in rawLines against args.
// Plain functions ignore args (even if non-nil). Macro functions require a
// non-nil compound containing every referenced variable, stringify values with
// vanilla MacroFunction.stringify rules, and validate every substituted line
// before any command executes.
func (s *Server) instantiateFunction(id string, rawLines []string, args map[string]any) ([]string, *reply) {
	if !isMacroFunctionLines(rawLines) {
		return rawLines, nil
	}
	if args == nil {
		return nil, errp(macroInstantiationReply(id, translatable("commands.function.error.missing_arguments", id)))
	}
	type parsedEntry struct {
		plain  string
		isMac  bool
		tmpl   macroTemplate
		pIndex []int
	}
	var params []string
	paramMap := map[string]int{}
	entries := make([]parsedEntry, len(rawLines))
	for i, line := range rawLines {
		if !strings.HasPrefix(line, "$") {
			entries[i] = parsedEntry{plain: line}
			continue
		}
		tmpl, ok := parseMacroTemplate(line[1:])
		if !ok {
			return nil, errp(macroInstantiationReply(id, translatable("commands.function.error.parse", id, line[1:], "Invalid macro template")))
		}
		idxs := make([]int, len(tmpl.variables))
		for j, v := range tmpl.variables {
			idx, exists := paramMap[v]
			if !exists {
				idx = len(params)
				paramMap[v] = idx
				params = append(params, v)
			}
			idxs[j] = idx
		}
		entries[i] = parsedEntry{isMac: true, tmpl: tmpl, pIndex: idxs}
	}
	paramValues := make([]string, len(params))
	for i, p := range params {
		val, exists := args[p]
		if !exists {
			return nil, errp(macroInstantiationReply(id, translatable("commands.function.error.missing_argument", id, p)))
		}
		paramValues[i] = stringifyMacroTag(val)
	}
	out := make([]string, len(entries))
	localVals := make([]string, 0, len(params))
	for i, e := range entries {
		if !e.isMac {
			out[i] = e.plain
			continue
		}
		localVals = localVals[:0]
		for _, idx := range e.pIndex {
			localVals = append(localVals, paramValues[idx])
		}
		substituted, ok := e.tmpl.substitute(localVals)
		if !ok {
			return nil, errp(macroInstantiationReply(id, translatable("commands.function.error.parse", id, substituted, "Command too long")))
		}
		if reason := s.validateMacroSubstitutedLine(substituted); reason != "" {
			return nil, errp(macroInstantiationReply(id, translatable("commands.function.error.parse", id, substituted, reason)))
		}
		out[i] = substituted
	}
	return out, nil
}

func macroInstantiationReply(id string, detail component) reply {
	r := componentReply(commandError("commands.function.instantiationFailure", id, detail))
	r.hasResult = true
	r.outcome = commandFailed
	return r
}

// validateMacroSubstitutedLine checks that a post-substitution macro line is a
// syntactically valid command at functionPermLevel before execution begins.
func (s *Server) validateMacroSubstitutedLine(line string) string {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '/' || line[0] == '#' {
		return "Unknown or incomplete command"
	}
	fields := splitCommandArgs(line)
	if len(fields) == 0 {
		return "Unknown or incomplete command"
	}
	cmd := fields[0]
	if !s.commandExists(cmd) || commandLevel(cmd) > functionPermLevel {
		return "Unknown or incomplete command"
	}
	if len(fields) == 1 && commandNeedsArgs[cmd] {
		return "Unknown or incomplete command"
	}
	if bad := s.validateCommandEnd(line, 0, cmd, fields[1:]); bad != nil && bad.fail != nil {
		return bad.comp.plain()
	}
	switch cmd {
	case "return":
		return s.validateMacroReturnArgs(fields[1:])
	case "scoreboard":
		return validateMacroScoreboardArgs(fields[1:])
	case "execute":
		if _, err, handled := s.compileExecutePlan(neutralCommandActor, fields[1:], 1); handled && err != nil && err.fail != nil {
			return err.comp.plain()
		}
	}
	return ""
}

func (s *Server) validateMacroReturnArgs(args []string) string {
	if len(args) == 0 {
		return "Unknown or incomplete command"
	}
	if args[0] == "fail" {
		if len(args) > 1 {
			return "Incorrect argument for command"
		}
		return ""
	}
	if args[0] == "run" {
		if len(args) < 2 {
			return "Unknown or incomplete command"
		}
		return s.validateMacroSubstitutedLine(strings.Join(args[1:], " "))
	}
	if _, err := strconv.ParseInt(args[0], 10, 32); err != nil {
		return "Expected integer"
	}
	if len(args) > 1 {
		return "Incorrect argument for command"
	}
	return ""
}

func validateMacroScoreboardArgs(args []string) string {
	if len(args) < 2 {
		return "Unknown or incomplete command"
	}
	if args[0] == "players" {
		switch args[1] {
		case "set", "add", "remove":
			if len(args) != 5 {
				return "Unknown or incomplete command"
			}
			if _, err := strconv.ParseInt(args[4], 10, 32); err != nil {
				return "Expected integer"
			}
		}
	}
	return ""
}

// parseFunctionArguments parses optional macro arguments after `function <name>`:
// either a literal SNBT compound `{...}` or `with entity|block|storage <src> [path]`.
func (s *Server) parseFunctionArguments(player string, args []string) (map[string]any, *reply) {
	if len(args) == 0 {
		return nil, nil
	}
	if strings.HasPrefix(args[0], "{") {
		if len(args) > 1 {
			return nil, errp(errToken("command.unknown.argument", 3))
		}
		tg, end, perr := parseSNBTCompound(args[0], 0)
		if perr != nil {
			return nil, errp(snbtReply(2, args[0], perr))
		}
		if end < len(args[0]) {
			return nil, errp(errTokenOff("command.expected.separator", 2, end))
		}
		val, ok := snbtToValue(tg).(map[string]any)
		if !ok {
			return nil, errp(errTokenEnd("argument.nbt.expected.compound", 2))
		}
		return val, nil
	}
	if args[0] != "with" {
		return nil, errp(errTokenEnd("argument.nbt.expected.compound", 2))
	}
	if len(args) < 2 {
		return nil, errp(errTokenEnd("command.unknown.command", 2))
	}
	var root map[string]any
	var pathArgs []string
	var pathTok int
	switch args[1] {
	case "entity":
		if len(args) < 3 {
			return nil, errp(errTokenEnd("command.unknown.command", 3))
		}
		if len(args) > 4 {
			return nil, errp(errToken("command.unknown.argument", 6))
		}
		tgt, rep := s.resolveDataEntity(player, args[2], 4)
		if tgt == nil {
			r := *rep
			r.hasResult = true
			r.outcome = commandFailed
			return nil, &r
		}
		root = tgt.saveMap(s.clock.count, s.entities).m
		pathArgs = args[3:]
		pathTok = 5
	case "block":
		if len(args) < 5 {
			return nil, errp(errTokenEnd("command.unknown.command", 1+len(args)))
		}
		if len(args) > 6 {
			return nil, errp(errToken("command.unknown.argument", 8))
		}
		_, _, be, bad := s.readDataBlock(player, args[2:5], 4)
		if bad != nil {
			r := *bad
			if r.fail == nil {
				r.hasResult = true
				r.outcome = commandFailed
			}
			return nil, &r
		}
		root = be
		pathArgs = args[5:]
		pathTok = 7
	case "storage":
		if len(args) < 3 {
			return nil, errp(errTokenEnd("command.unknown.command", 3))
		}
		if len(args) > 4 {
			return nil, errp(errToken("command.unknown.argument", 6))
		}
		id, valid := commandStorageID(args[2])
		if !valid {
			return nil, errp(errToken("argument.id.invalid", 4))
		}
		root = s.storageRead(id)
		pathArgs = args[3:]
		pathTok = 5
	default:
		return nil, errp(errToken("command.unknown.argument", 3))
	}
	var target any = root
	if len(pathArgs) > 0 {
		var bad *reply
		target, _, bad = readDataQuery(root, pathArgs[:1], pathTok)
		if bad != nil {
			return nil, bad
		}
	}
	compound, ok := target.(map[string]any)
	if !ok {
		r := componentReply(commandError("commands.function.error.argument_not_compound", nbtTagTypeName(target)))
		r.hasResult = true
		r.outcome = commandFailed
		return nil, &r
	}
	return nbtDeepCopy(compound).(map[string]any), nil
}

// nbtTagTypeName returns vanilla TagType.getName() for NBT values.
func nbtTagTypeName(v any) string {
	switch v.(type) {
	case int8:
		return "BYTE"
	case int16:
		return "SHORT"
	case int32:
		return "INT"
	case int64:
		return "LONG"
	case float32:
		return "FLOAT"
	case float64:
		return "DOUBLE"
	case string:
		return "STRING"
	case nbt.List, []any:
		return "LIST"
	case map[string]any:
		return "COMPOUND"
	case []byte:
		return "BYTE[]"
	case []int32:
		return "INT[]"
	case []int64:
		return "LONG[]"
	default:
		return "END"
	}
}

// stringifyMacroTag formats an NBT value for macro substitution, matching
// vanilla's MacroFunction.stringify(Tag):
// - Byte/Short/Int/Long -> plain decimal integer (no suffix)
// - Float/Double -> DecimalFormat("#", Locale.ROOT) with maxFractionDigits=15
// - String -> raw unquoted value
// - Compound/List/Arrays -> StringTagVisitor SNBT (sorted compound keys)
func stringifyMacroTag(v any) string {
	switch t := v.(type) {
	case float32:
		return formatMacroDecimal(float64(t))
	case float64:
		return formatMacroDecimal(t)
	case int8:
		return strconv.Itoa(int(t))
	case int16:
		return strconv.Itoa(int(t))
	case int32:
		return strconv.Itoa(int(t))
	case int64:
		return strconv.FormatInt(t, 10)
	case string:
		return t
	default:
		var sb strings.Builder
		writeMacroSNBT(&sb, v)
		return sb.String()
	}
}

// formatMacroDecimal reproduces Java's DecimalFormat("#", Locale.ROOT) with
// setMaximumFractionDigits(15) on double values.
func formatMacroDecimal(d float64) string {
	if math.IsNaN(d) {
		return "NaN"
	}
	if math.IsInf(d, 1) {
		return "∞"
	}
	if math.IsInf(d, -1) {
		return "-∞"
	}
	neg := math.Signbit(d)
	abs := math.Abs(d)
	if abs == 0 {
		if neg {
			return "-0"
		}
		return "0"
	}
	// Start from shortest decimal digits, matching Java FloatingDecimal.
	sci := strconv.FormatFloat(abs, 'e', -1, 64)
	eIdx := strings.IndexByte(sci, 'e')
	mantissa := sci[:eIdx]
	exp, _ := strconv.Atoi(sci[eIdx+1:])
	var digits []byte
	for i := 0; i < len(mantissa); i++ {
		if mantissa[i] != '.' {
			digits = append(digits, mantissa[i])
		}
	}
	// Value is 0.<digits> * 10^(exp+1), so decimal point sits after `decPos` digits.
	decPos := exp + 1
	// Maximum total significant digits kept after decimal point is 15.
	// Total digit index for the 15th fractional place is decPos + 15.
	keep := decPos + 15
	if keep < 0 {
		if neg {
			return "-0"
		}
		return "0"
	}
	if keep < len(digits) {
		// Round half-to-even at position `keep`.
		roundUp := false
		if digits[keep] > '5' {
			roundUp = true
		} else if digits[keep] == '5' {
			trailingNonZero := false
			for j := keep + 1; j < len(digits); j++ {
				if digits[j] != '0' {
					trailingNonZero = true
					break
				}
			}
			if trailingNonZero {
				roundUp = true
			} else if keep > 0 && (digits[keep-1]-'0')%2 == 1 {
				roundUp = true
			}
		}
		digits = append([]byte(nil), digits[:keep]...)
		if roundUp {
			carry := true
			for j := len(digits) - 1; j >= 0 && carry; j-- {
				if digits[j] == '9' {
					digits[j] = '0'
				} else {
					digits[j]++
					carry = false
				}
			}
			if carry {
				digits = append([]byte{'1'}, digits...)
				decPos++
			}
		}
	}
	var intPart, fracPart string
	if decPos <= 0 {
		var fb strings.Builder
		for i := 0; i < -decPos; i++ {
			fb.WriteByte('0')
		}
		fb.Write(digits)
		fracPart = strings.TrimRight(fb.String(), "0")
	} else if decPos >= len(digits) {
		var ib strings.Builder
		ib.Write(digits)
		for i := len(digits); i < decPos; i++ {
			ib.WriteByte('0')
		}
		intPart = ib.String()
	} else {
		intPart = string(digits[:decPos])
		fracPart = strings.TrimRight(string(digits[decPos:]), "0")
	}
	intPart = strings.TrimLeft(intPart, "0")
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	if intPart == "" && fracPart == "" {
		out.WriteByte('0')
		return out.String()
	}
	out.WriteString(intPart)
	if fracPart != "" {
		out.WriteByte('.')
		out.WriteString(fracPart)
	}
	return out.String()
}

// writeMacroSNBT reproduces vanilla StringTagVisitor for compounds, lists, and
// typed arrays substituted into macro commands.
func writeMacroSNBT(sb *strings.Builder, v any) {
	switch t := v.(type) {
	case map[string]any:
		sb.WriteByte('{')
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeMacroSNBTKey(sb, k)
			sb.WriteByte(':')
			writeMacroSNBT(sb, t[k])
		}
		sb.WriteByte('}')
	case nbt.List:
		sb.WriteByte('[')
		for i, it := range t.Items {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeMacroSNBT(sb, nbtListItem(it))
		}
		sb.WriteByte(']')
	case []any:
		sb.WriteByte('[')
		for i, it := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeMacroSNBT(sb, it)
		}
		sb.WriteByte(']')
	case []byte:
		sb.WriteString("[B;")
		for i, b := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(int(int8(b))))
			sb.WriteByte('B')
		}
		sb.WriteByte(']')
	case []int32:
		sb.WriteString("[I;")
		for i, n := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(int(n)))
		}
		sb.WriteByte(']')
	case []int64:
		sb.WriteString("[L;")
		for i, n := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.FormatInt(n, 10))
			sb.WriteByte('L')
		}
		sb.WriteByte(']')
	case string:
		writeMacroSNBTQuoted(sb, t)
	case int8:
		sb.WriteString(strconv.Itoa(int(t)))
		sb.WriteByte('b')
	case int16:
		sb.WriteString(strconv.Itoa(int(t)))
		sb.WriteByte('s')
	case int32:
		sb.WriteString(strconv.Itoa(int(t)))
	case int64:
		sb.WriteString(strconv.FormatInt(t, 10))
		sb.WriteByte('L')
	case float32:
		sb.WriteString(javaFloatStr32(t))
		sb.WriteByte('f')
	case float64:
		sb.WriteString(javaFloatStr(t))
		sb.WriteByte('d')
	default:
		sb.WriteString("END")
	}
}

// writeMacroSNBTKey matches StringTagVisitor.handleKeyEscape: keys matching
// `[A-Za-z._]+[A-Za-z0-9._+-]*` (excluding case-insensitive "true"/"false")
// stay unquoted; all other keys use StringTag.quoteAndEscape.
func writeMacroSNBTKey(sb *strings.Builder, key string) {
	if isUnquotedMacroSNBTKey(key) {
		sb.WriteString(key)
		return
	}
	writeMacroSNBTQuoted(sb, key)
}

func isUnquotedMacroSNBTKey(s string) bool {
	if s == "" || strings.EqualFold(s, "true") || strings.EqualFold(s, "false") {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '.' || c0 == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '+' || c == '-') {
			return false
		}
	}
	return true
}

// writeMacroSNBTQuoted matches StringTag.quoteAndEscape (choosing `'` when `"`
// appears before `'`, else `"`, and escaping control chars).
func writeMacroSNBTQuoted(sb *strings.Builder, s string) {
	var quote byte
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			quote = '\''
			break
		}
		if s[i] == '\'' {
			quote = '"'
			break
		}
	}
	if quote == 0 {
		quote = '"'
	}
	sb.WriteByte(quote)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			sb.WriteString(`\\`)
		case '"', '\'':
			if c == quote {
				sb.WriteByte('\\')
			}
			sb.WriteByte(c)
		case '\b':
			sb.WriteString(`\b`)
		case '\f':
			sb.WriteString(`\f`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(sb, `\x%02x`, c)
			} else {
				sb.WriteByte(c)
			}
		}
	}
	sb.WriteByte(quote)
}
