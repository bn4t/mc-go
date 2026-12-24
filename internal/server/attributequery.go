package server

import (
	"math"
	"strings"
)

// Parse the complete argument before requesting a writable instance.
// The command reader accepts decimal numbers without exponent notation.
func attributeNumber(token string, at int) (float64, *reply) {
	v, end, bad := readCommandDouble(token, at, 0)
	if bad == nil && end != len(token) {
		bad = errp(errTokenOff("command.expected.separator", at, end))
	}
	return v, bad
}

func attributeScale(args []string, index int) (float64, *reply) {
	if len(args) <= index {
		return 1, nil
	}
	v, bad := attributeNumber(args[index], index+1)
	if bad == nil && len(args) > index+1 {
		bad = errp(errToken("command.unknown.argument", index+2))
	}
	return v, bad
}

func attributeModifierID(token string, at int) (string, *reply) {
	end := reslocRead(token)
	id, ok := reslocID(token[:end])
	if !ok {
		return "", errp(errToken("argument.id.invalid", at))
	}
	if end != len(token) {
		return "", errp(errTokenOff("command.expected.separator", at, end))
	}
	if strings.HasPrefix(id, ":") {
		id = "minecraft" + id
	}
	return id, nil
}

// AttributeCommand getters multiply in double precision, then use Java's
// narrowing int conversion: truncate toward zero, saturate, NaN becomes zero.
func attributeScaledResult(value, scale float64) int {
	value *= scale
	switch {
	case math.IsNaN(value):
		return 0
	case value >= math.MaxInt32:
		return math.MaxInt32
	case value <= math.MinInt32:
		return math.MinInt32
	default:
		return int(value)
	}
}

func attributeQueryReply(message component, value, scale float64) reply {
	out := componentReply(message)
	out.result, out.hasResult = attributeScaledResult(value, scale), true
	return out
}

// Executed attribute mutators return one; runtime exceptions complete with
// zero. Parser failures retain their existing no-result marker. Getters set
// their scaled numeric result explicitly, including successful zero.
func finishAttributeReply(out reply) reply {
	if out.fail != nil {
		return out
	}
	switch out.outcome {
	case commandSucceeded:
		if !out.hasResult {
			out.result, out.hasResult = 1, true
		}
	case commandFailed:
		out.result, out.hasResult = 0, true
	}
	return out
}
