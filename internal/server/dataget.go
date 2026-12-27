package server

import (
	"fmt"
	"math"
	"math/big"
	"strconv"

	"mc-go/internal/nbt"
)

type dataQueryScale struct {
	path   string
	factor float64
}

func readQueryPath(path string, token int, input string) ([]nbtPathStep, *reply) {
	steps, issue := readPathSteps(path, true, queryPath)
	if issue == nil {
		return steps, nil
	}
	if issue.exception {
		// A final '[' reads beyond the end of the entire command. A
		// following space or tab is instead the first invalid index byte.
		size := nbt.UTF16Len(path)
		if input != "" {
			start, _ := tokenBounds(input, token)
			if start+issue.pos < len(input) {
				return nil, errp(errTokenOff("parsing.int.expected", token, issue.pos))
			}
			size = nbt.UTF16Len(input)
		}
		return nil, errp(errTokenOff("command.exception", token, issue.pos, fmt.Sprintf("Index %d out of bounds for length %d", size, size)))
	}
	if issue.key == "" {
		issue.key = "arguments.nbtpath.node.invalid"
	}
	return nil, errp(errTokenOff(issue.key, token, issue.pos, issue.with...))
}

// Parse a nonempty path and optional scale without opening the target.
// Syntax errors apply even when a preceding execute condition is false.
func parseDataQuery(args []string, pathToken int, input string) ([]nbtPathStep, *dataQueryScale, *reply) {
	path := args[0]
	steps, bad := readQueryPath(path, pathToken, input)
	if bad != nil {
		return nil, nil, bad
	}
	var scale *dataQueryScale
	if len(args) > 1 {
		scaleToken := pathToken + 1
		factor, end, bad := readCommandDouble(args[1], scaleToken, 0)
		if bad != nil {
			return nil, nil, bad
		}
		if end != len(args[1]) {
			return nil, nil, errp(errTokenOff("command.expected.separator", scaleToken, end))
		}
		if len(args) > 2 {
			return nil, nil, errp(errToken("command.unknown.argument", scaleToken+1))
		}
		scale = &dataQueryScale{path: path, factor: factor}
	}

	return steps, scale, nil
}

func readDataQuery(root any, args []string, pathToken int) (any, *dataQueryScale, *reply) {
	if len(args) == 0 {
		return root, nil, nil
	}
	steps, scale, bad := parseDataQuery(args, pathToken, "")
	if bad != nil {
		return nil, nil, bad
	}
	target, count, deepest := findDataQueryValue(root, steps)
	switch count {
	case 0:
		return nil, nil, errp(dataQueryFailure("arguments.nbtpath.nothing_found", args[0][:steps[deepest].end]))
	case 1:
		return target, scale, nil
	default:
		return nil, nil, errp(dataQueryFailure("commands.data.get.multiple"))
	}
}

func findDataQueryValue(root any, steps []nbtPathStep) (target any, count, deepest int) {
	deepest = visitDataPath(root, steps, func(value any) bool {
		target = value
		count++
		return count < 2
	})
	return target, count, deepest
}

// visitDataPath yields matches in selection order. When none survive,
// deepest identifies the step where the entire selection became empty.
func visitDataPath(root any, steps []nbtPathStep, yield func(any) bool) (deepest int) {
	var walk func(any, int) bool
	walk = func(value any, depth int) bool {
		deepest = max(deepest, depth)
		if depth == len(steps) {
			return yield(value)
		}
		return steps[depth].visit(value, func(child any) bool {
			return walk(child, depth+1)
		})
	}
	walk(root, 0)
	return deepest
}

func (scale *dataQueryScale) reply(target any, key string, location ...any) reply {
	value, ok := nbtDouble(target)
	if !ok {
		return dataQueryFailure("commands.data.get.invalid", scale.path)
	}
	result := dataNumericResult(value * scale.factor)
	// The scale label rounds the shortest decimal representation to two
	// places with ties away from zero. The result uses the original double.
	label := strconv.FormatFloat(scale.factor, 'f', 2, 64)
	if scale.factor != 0 {
		decimal, _ := new(big.Rat).SetString(strconv.FormatFloat(scale.factor, 'g', -1, 64))
		label = decimal.FloatString(2)
	}
	args := append([]any{scale.path}, location...)
	args = append(args, label, int32(result))
	r := componentReply(translatable(key, args...))
	r.result, r.hasResult = result, true
	return r
}

func dataQueryReply(message component, target any, hasPath bool) reply {
	r := componentReply(message)
	r.result, r.hasResult = 1, true
	if hasPath {
		r.result = nbtResult(target)
	}
	return r
}

func dataQueryFailure(key string, args ...any) reply {
	r := componentReply(commandError(key, args...))
	r.hasResult = true
	return r
}

func dataNumericResult(value float64) int {
	switch {
	case math.IsNaN(value):
		return 0
	case value >= math.MaxInt32:
		return math.MaxInt32
	case value <= math.MinInt32:
		return math.MinInt32
	default:
		return int(math.Floor(value))
	}
}

func nbtResult(value any) int {
	if number, ok := nbtDouble(value); ok {
		return dataNumericResult(number)
	}
	switch tag := value.(type) {
	case []byte:
		return len(tag)
	case []int32:
		return len(tag)
	case []int64:
		return len(tag)
	case []any:
		return len(tag)
	case map[string]any:
		return len(tag)
	case nbt.List:
		return len(tag.Items)
	case string:
		return nbt.UTF16Len(tag)
	}
	return 0
}
