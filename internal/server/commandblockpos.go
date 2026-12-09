package server

import (
	"math"
	"strconv"
	"strings"

	"mc-go/internal/world"
)

func commandNumberPrefix(token string) string {
	for i := 0; i < len(token); i++ {
		c := token[i]
		if !(c >= '0' && c <= '9' || c == '-' || c == '.') {
			return token[:i]
		}
	}
	return token
}

func readCommandDouble(token string, tokIdx, offset int) (float64, int, *reply) {
	if offset != 0 && len(token) == offset {
		return 0, offset, nil
	}
	number := commandNumberPrefix(token[offset:])
	if number == "" {
		return 0, 0, errp(errTokenOff("parsing.double.expected", tokIdx, offset))
	}
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0, 0, errp(errTokenOff("parsing.double.invalid", tokIdx, offset, number))
	}
	return value, offset + len(number), nil
}

// commandSourceSnapshot returns the active command source for actor. Direct
// player commands have no explicit frame, so derive one through the same
// function-source path used by execute/function leaves: session position,
// view rotation and feet anchor.
func (s *Server) commandSourceSnapshot(actor string) *commandSourceFrame {
	if frame := s.commandFrame(actor); frame != nil {
		return frame
	}
	source := s.functionSource(actor)
	source.level = s.permissionLevel(actor)
	return source
}

// commandLocalBlockPos resolves a caret blockpos triple for a direct command.
// local is false when the triple has no caret token, leaving the caller's
// existing integer/~ parser in charge. The resolved point uses the command
// source's rotation and feet/eyes anchor, then floors to a block position.
func (s *Server) commandLocalBlockPos(actor string, toks []string, tokBase int) (pos world.Pos, bad *reply, local bool) {
	for k := 0; k < len(toks) && k < 3; k++ {
		if strings.HasPrefix(toks[k], "^") {
			local = true
			break
		}
	}
	if !local {
		return world.Pos{}, nil, false
	}
	if r := validateLocalTriple(toks, tokBase); r != nil {
		return world.Pos{}, r, true
	}
	source := s.commandSourceSnapshot(actor)
	origin := source.pos
	if source.anchorEyes {
		origin[1] += s.commandSourceEyeHeight(source.executor)
	}
	x, y, z := tpResolveSourceCoords(toks[:3], origin[0], origin[1], origin[2], source.rotation)
	return world.Pos{X: int(math.Floor(x)), Y: int(math.Floor(y)), Z: int(math.Floor(z))}, nil, true
}

// parseSourceBlockPos uses the current source for world and local coordinates.
func (s *Server) parseSourceBlockPos(actor string, source *commandSourceFrame, args []string, tokBase int) ([3]int, *reply) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "^") {
		return parseWorldBlockPos(args, tokBase, source.pos)
	}
	if len(args) < 3 {
		return [3]int{}, errp(errToken("argument.pos3d.incomplete", tokBase))
	}
	pos, bad, _ := s.commandLocalBlockPos(actor, args, tokBase)
	if bad != nil {
		return [3]int{}, bad
	}
	return [3]int{pos.X, pos.Y, pos.Z}, nil
}

// parseWorldBlockPos reads a world-coordinate triple. Absolute positions are
// integers. Relative positions use decimal offsets from the exact source.
func parseWorldBlockPos(args []string, tokBase int, base [3]float64) ([3]int, *reply) {
	var pos [3]int
	for axis := range pos {
		if axis >= len(args) {
			return [3]int{}, errp(errToken("argument.pos3d.incomplete", tokBase))
		}
		token := args[axis]
		tokIdx := tokBase + axis
		end := 0
		switch {
		case strings.HasPrefix(token, "^"):
			return [3]int{}, errp(errToken("argument.pos.mixed", tokIdx))
		case strings.HasPrefix(token, "~"):
			offset, next, bad := readCommandDouble(token, tokIdx, 1)
			if bad != nil {
				return [3]int{}, bad
			}
			pos[axis] = floor(base[axis] + offset)
			end = next
		default:
			number := commandNumberPrefix(token)
			if number == "" {
				return [3]int{}, errp(errToken("parsing.int.expected", tokIdx))
			}
			value, err := strconv.ParseInt(number, 10, 32)
			if err != nil {
				return [3]int{}, errp(errToken("parsing.int.invalid", tokIdx, number))
			}
			pos[axis] = int(value)
			end = len(number)
		}
		if end != len(token) {
			if axis < 2 {
				return [3]int{}, errp(errToken("argument.pos3d.incomplete", tokBase))
			}
			return [3]int{}, errp(errTokenOff("command.expected.separator", tokIdx, end))
		}
	}
	return pos, nil
}

// parseBlockPosCommand resolves a blockpos argument for a command that
// already has a Session-based integer/~ parser. Caret triples use the command
// source frame; ordinary syntax stays on parseBlockPos unchanged.
func (s *Server) parseBlockPosCommand(actor string, sender *Session, args []string, tokBase int) ([3]int, *reply) {
	if pos, r, local := s.commandLocalBlockPos(actor, args, tokBase); local {
		if r != nil {
			return [3]int{}, r
		}
		return [3]int{pos.X, pos.Y, pos.Z}, nil
	}
	return s.parseBlockPos(sender, args, tokBase)
}
