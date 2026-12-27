package server

import (
	"fmt"
	"strings"

	"mc-go/internal/nbt"
)

// The command reader keeps trailing blanks outside quoted arguments.
// One space after a terminal value is unexpected at its own position.
// A second character may instead start an optional argument.
type commandTail struct {
	input string
	end   int
}

func (t commandTail) extra() bool { return t.end+1 < len(t.input) }
func (t commandTail) reject(literal bool, previous int, reason string) *reply {
	if t.end >= len(t.input) {
		return nil
	}
	if t.input[t.end] != ' ' {
		if literal {
			return errp(errToken("command.unknown.argument", previous))
		}
		return errp(errAbsCmd("command.expected.separator", t.end))
	}
	if t.extra() {
		return errp(errAbsCmd(reason, t.end+1))
	}
	return errp(errAbsCmd("command.unknown.argument", t.end))
}

// Validate only the arguments that can be checked without consulting
// the target. A syntax error survives an empty execute fork and must
// be returned before a mutation like setblock is allowed to run.
func (s *Server) validateCommandEnd(input string, at int, name string, args []string) *reply {
	if input == "" {
		return nil
	}
	if name == "help" {
		start, end := tokenBounds(input, at)
		if input[start:end] == "help" && end < len(input) {
			if input[end] != ' ' {
				if at == 0 {
					return errp(errAbsCmd("command.unknown.command", start))
				}
				return errp(errAbsCmd("command.unknown.argument", start))
			}
			if end+1 == len(input) {
				return errp(errAbsCmd("command.unknown.argument", end))
			}
		}
		return nil
	}
	if name == "weather" {
		return weatherCommandSpacing(input, at, args)
	}
	end := len(strings.TrimRight(input, " \t"))
	if end == len(input) && name != "data" && name != "time" && name != "setblock" {
		return nil
	}
	tail := commandTail{input, end}
	last := at + len(args)
	const unexpected = "command.unknown.argument"
	if name == "setblock" {
		_, bad := s.parseSetblock(&commandSourceFrame{}, args, at+1, tail)
		return bad
	}
	if len(args) == 0 {
		switch name {
		case "execute", "difficulty", "list", "seed":
			if end < len(input) && input[end] == '\t' && at == 0 {
				return errp(errToken("command.unknown.command", 0))
			}
			return tail.reject(true, last, unexpected)
		}
		return nil
	}
	switch name {
	case "time":
		return tail.clockQuery(at, args)
	case "data":
		return tail.dataQuery(at, args)
	case "list":
		if len(args) == 1 && args[0] == "uuids" {
			return tail.reject(true, last, unexpected)
		}
	case "difficulty":
		if len(args) == 1 {
			return tail.reject(true, last, unexpected)
		}
	case "scoreboard":
		if len(args) == 2 && args[1] == "list" && (args[0] == "objectives" || args[0] == "players") {
			if args[0] == "players" && end+2 < len(input) && input[end:end+2] == "  " {
				return errp(errAbsCmd(unexpected, end+2))
			}
			return tail.reject(true, last, unexpected)
		}
		if len(args) == 3 && args[0] == "players" && args[1] == "list" {
			if !strings.HasPrefix(args[2], "@") {
				tail.consumeTabs(&args[2])
			}
			return tail.reject(false, last, unexpected)
		}
	case "gamerule":
		if len(args) <= 2 {
			key := "minecraft:" + strings.TrimPrefix(args[0], "minecraft:")
			s.rulesMu.RLock()
			value, known := s.gameRules[key]
			s.rulesMu.RUnlock()
			if !known {
				return nil
			}
			if len(args) == 2 {
				return tail.reject(false, last, unexpected)
			}
			if value == "true" || value == "false" {
				return tail.reject(true, last, "parsing.bool.expected")
			}
			return tail.reject(true, last, "parsing.int.expected")
		}
	case "tick":
		if len(args) == 1 {
			switch args[0] {
			case "query", "freeze", "unfreeze":
				return tail.reject(true, last, unexpected)
			case "step":
				return tail.reject(true, last, "parsing.float.expected")
			}
		}
	}
	return nil
}

func (tail commandTail) clockQuery(at int, args []string) *reply {
	if args[0] != "query" {
		return nil
	}
	if len(args) == 1 {
		if tail.extra() && tail.input[tail.end] == ' ' {
			return errp(errAbsCmd("argument.resource.not_found", tail.end+1, "minecraft:", "minecraft:timeline"))
		}
		return tail.reject(true, at+len(args), "command.unknown.argument")
	}
	resource, _, bad := parseClockQuery(args[1:], at+2, true)
	if bad != nil {
		return bad
	}
	if tail.end < len(tail.input) && tail.input[tail.end] == '\t' && (args[1] == "time" || args[1] == "gametime") {
		return errp(errAbsCmd("argument.resource.not_found", tail.end, resource, "minecraft:timeline"))
	}
	return tail.reject(len(args) == 3, at+len(args), "command.unknown.argument")
}

func (tail commandTail) dataQuery(at int, args []string) *reply {
	if len(args) < 3 || args[0] != "get" {
		return nil
	}
	path := dataPathArgument(args[1])
	if path == 0 || len(args) < path {
		return nil
	}
	if len(args) == path {
		if len(tail.input) > tail.end+2 && tail.input[tail.end:tail.end+2] == "  " {
			return errp(errAbsCmd("parsing.double.expected", tail.end+2))
		}
		return tail.reject(false, at+len(args), "command.unknown.argument")
	}
	// Keep the original end for an unfinished index. A following tab is
	// input to the integer reader, even if a bare key would consume it.
	indexCursor := tail.end
	if len(args) == path+1 {
		if bad := tail.pathEnd(&args[path]); bad != nil {
			return bad
		}
	}
	if _, _, bad := parseDataQuery(args[path:], at+path+1); bad != nil {
		if bad.fail != nil {
			return bad
		}
		if path := strings.TrimRight(args[path], " \t"); strings.HasSuffix(path, "[") {
			if indexCursor < len(tail.input) {
				return errp(errAbsCmd("parsing.int.expected", indexCursor))
			}
			size := nbt.UTF16Len(tail.input)
			return errp(errAbsCmd("command.exception", indexCursor, fmt.Sprintf("Index %d out of bounds for length %d", size, size)))
		}
		return nil
	}
	if len(args) == path+1 {
		return tail.reject(false, at+len(args), "parsing.double.expected")
	}
	return tail.reject(false, at+len(args), "command.unknown.argument")
}

func dataPathArgument(target string) int {
	switch target {
	case "block":
		return 5
	case "storage", "entity":
		return 3
	}
	return 0
}

// A tab can be the whole key or score holder on the console. Preserve
// that argument when the ordinary field reader would drop it entirely.
func consoleFields(input string) []string {
	words := splitCommandArgs(input)
	if len(words) < 3 {
		return words
	}
	text := strings.TrimRight(input, " ")
	prefix := strings.TrimRight(text, "\t")
	if len(prefix) == len(text) || !strings.HasSuffix(prefix, " ") || strings.HasSuffix(prefix, "  ") {
		return words
	}
	for i := len(words) - 3; i >= 0 && i >= len(words)-6; i-- {
		if i != 0 && (words[0] != "execute" || words[i-1] != "run") {
			continue
		}
		w := words[i:]
		if len(w) == 3 && w[0] == "scoreboard" && w[1] == "players" && w[2] == "list" ||
			w[0] == "data" && w[1] == "get" && len(w) == 1+dataPathArgument(w[2]) {
			return append(words, text[len(prefix):])
		}
	}
	return words
}

// A final bare key or score holder consumes tabs as part of the word.
// This may run twice for a nested command that falls back to dispatch.
func (t *commandTail) consumeTabs(word *string) {
	if t.end < len(t.input) && t.input[t.end] == ' ' && strings.HasPrefix(*word, "\t") {
		t.end++
	}
	start := t.end
	for t.end < len(t.input) && t.input[t.end] == '\t' {
		t.end++
	}
	if start < t.end && !strings.HasSuffix(*word, "\t") {
		*word += t.input[start:t.end]
	}
}

func (t *commandTail) pathEnd(path *string) *reply {
	if *path == "" || t.end >= len(t.input) {
		return nil
	}
	if strings.ContainsRune("]}\"'", rune((*path)[len(*path)-1])) {
		if t.input[t.end] == '\t' {
			return errp(errAbsCmd("parsing.expected", t.end, "."))
		}
		return nil
	}
	t.consumeTabs(path)
	return nil
}
