package server

import (
	"strings"

	"mc-go/internal/world"
)

// Execute conditions redirect into another command node. One separator
// reaches that node without supplying a command. A second is unexpected.
func executeRedirectEnd(input string, end int) *reply {
	if end >= len(input) {
		return nil
	}
	if input[end] != ' ' {
		return errp(errAbsCmd("command.expected.separator", end))
	}
	if end+1 == len(input) {
		return errp(errAbsCmd("command.unknown.command", end+1))
	}
	if input[end+1] == ' ' || input[end+1] == '\t' {
		return errp(errAbsCmd("command.unknown.argument", end+1))
	}
	return nil
}

// Keep the cursor on the current redirect. In particular a space
// following run is consumed even when no command follows.
func executeRunSeparator(input string, token int) *reply {
	if input == "" {
		return nil
	}
	start, end := tokenBounds(input, token)
	if input[start:end] != "run" {
		return nil
	}
	if end < len(input) && input[end] != ' ' {
		return errp(errAbsCmd("command.unknown.argument", start))
	}
	return executeRedirectEnd(input, end)
}

// Most arguments consume exactly one separator. The item predicate
// itself can skip extra whitespace, but the preceding slot cannot.
func extraCommandSpace(input string, previous int) (int, bool) {
	if input == "" {
		return 0, false
	}
	_, end := tokenBounds(input, previous)
	return end + 1, end+1 < len(input) && input[end] == ' ' && input[end+1] == ' '
}

func incompleteItemSource(input string, last int) *reply {
	if input != "" {
		if _, end := tokenBounds(input, last); end < len(input) {
			return errp(errAbsCmd("command.unknown.argument", end))
		}
	}
	return errp(errTokenEnd("command.unknown.command", last))
}

type executeItemSource struct {
	pos      world.Pos
	name     string
	selector *selectorSpec
	slot     int
}

// Parse selector syntax now, but defer entity lookup until the slot and
// filter have also parsed. A syntax error must win over a missing source.
func (s *Server) parseItemConditionSource(ctx *executeContext, args []string, base int, input string) (executeItemSource, *reply) {
	var out executeItemSource
	for _, previous := range []int{base - 1, base} {
		if at, extra := extraCommandSpace(input, previous); extra {
			return out, errp(errAbsCmd("command.unknown.argument", at))
		}
	}
	if len(args) < 2 {
		return out, incompleteItemSource(input, base)
	}
	switch args[1] {
	case "entity":
		if at, extra := extraCommandSpace(input, base+1); extra {
			return out, errp(errAbsCmd("argument.entity.invalid", at))
		}
		if len(args) < 3 {
			return out, incompleteItemSource(input, base+1)
		}
		if bad := out.readEntity(args[2], base+2, len(args) > 3 || strings.HasSuffix(input, " ")); bad != nil {
			return out, bad
		}
		out.slot = 3
		if at, extra := extraCommandSpace(input, base+2); extra {
			return out, errp(errAbsCmd("slot.unknown", at, ""))
		}
	case "block":
		if len(args) < 3 && !strings.HasSuffix(input, "  ") {
			return out, incompleteItemSource(input, base+1)
		}
		if bad := s.readItemBlockPosition(ctx, &out, args, base, input); bad != nil {
			return out, bad
		}
	default:
		return out, errp(errToken("command.unknown.argument", base+1))
	}
	if len(args) <= out.slot {
		return out, incompleteItemSource(input, base+len(args)-1)
	}
	return out, nil
}

func (out *executeItemSource) readEntity(tok string, idx int, followed bool) *reply {
	if !strings.HasPrefix(tok, "@") {
		name, end, issue := readCommandString(tok, 0)
		if issue != nil {
			return errp(errTokenOff(issue.key, idx, issue.pos, issue.with...))
		}
		if _, uuid := commandEntityUUID(name); !uuid && (name == "" || len(utf16Of(name)) > 16) {
			return errp(errToken("argument.entity.invalid", idx))
		}
		if end < len(tok) {
			return errp(errTokenOff("command.expected.separator", idx, end))
		}
		out.name = name
		return nil
	}
	if tok == "@" {
		if !followed {
			return errp(errTokenEnd("argument.entity.selector.missing", idx))
		}
		return errp(errTokenOff("argument.entity.selector.unknown", idx, 1, "@ "))
	}
	end := 2
	if len(tok) > end && tok[end] == '[' {
		end = strings.LastIndexByte(tok, ']') + 1
		if end == 0 {
			end = len(tok)
		}
	}
	spec, bad := parseSelector(tok[:end], idx)
	if bad != nil {
		return bad
	}
	if end < len(tok) {
		return errp(errTokenOff("command.expected.separator", idx, end))
	}
	out.selector = &spec
	return nil
}

// A block position reads three axes separated by literal spaces. An
// empty absolute axis in the middle consumes no token and means zero.
// Keep that distinct from reaching the end with a missing coordinate.
func (s *Server) readItemBlockPosition(ctx *executeContext, out *executeItemSource, args []string, base int, input string) *reply {
	coords := args[2:]
	out.slot = 5
	last := -1
	if input != "" {
		_, last = tokenBounds(input, base+1)
		out.slot = 2
		coords = make([]string, 0, 3)
		for len(coords) < 3 && last < len(input) && input[last] == ' ' {
			last++
			if last == len(input) {
				// Report an invalid earlier axis before the missing one.
				if len(coords) > 0 && !strings.HasPrefix(coords[0], "^") {
					check := [3]string{"0", "0", "0"}
					copy(check[:], coords)
					if _, bad := s.executeSourceBlockPos(ctx, check[:], base+2); bad != nil {
						return bad
					}
				}
				reason := "argument.pos.missing.int"
				if len(coords) > 0 && strings.HasPrefix(coords[0], "^") {
					reason = "argument.pos.missing.double"
				}
				return errp(errAbsCmd(reason, last))
			}
			if input[last] == ' ' {
				coords = append(coords, "0")
				continue
			}
			if out.slot >= len(args) {
				break
			}
			axis := args[out.slot]
			coords = append(coords, axis)
			out.slot++
			last += len(axis)
		}
	}
	pos, bad := s.executeSourceBlockPos(ctx, coords, base+2)
	if bad != nil {
		return bad
	}
	if last >= 0 && last < len(input) {
		if input[last] != ' ' {
			return errp(errAbsCmd("command.expected.separator", last))
		}
		if last+1 == len(input) {
			return errp(errAbsCmd("command.unknown.argument", last))
		}
		if input[last+1] == ' ' {
			return errp(errAbsCmd("slot.unknown", last+1, ""))
		}
	}
	out.pos = pos
	return nil
}
