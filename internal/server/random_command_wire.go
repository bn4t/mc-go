package server

import (
	"sort"
	"strconv"
	"strings"
)

func randomCommandBranches(level int) []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	sequence := commandBranch{
		flags: arg | cmdNodeSuggestions, name: "sequence", parser: "minecraft:resource_location",
	}
	drawRange := commandBranch{flags: arg, name: "range", parser: "minecraft:int_range"}
	if level >= 2 {
		drawSequence := sequence
		drawSequence.flags |= cmdNodeRestricted
		drawRange.children = []commandBranch{drawSequence}
	}
	drawArgs := []commandBranch{drawRange}
	branches := []commandBranch{
		{flags: cmdNodeLiteral, name: "value", children: drawArgs},
		{flags: cmdNodeLiteral, name: "roll", children: drawArgs},
	}
	if level < 2 {
		return branches
	}
	seed := []commandBranch{{
		flags: arg, name: "seed", parser: "brigadier:integer", properties: []byte{0},
		children: []commandBranch{{flags: arg, name: "includeWorldSeed", parser: "brigadier:bool",
			children: []commandBranch{{flags: arg, name: "includeSequenceId", parser: "brigadier:bool"}},
		}},
	}}
	sequence.children = seed
	return append(branches, commandBranch{
		flags: cmdNodeLiteral | cmdNodeRestricted, name: "reset",
		children: []commandBranch{
			{flags: cmdNodeLiteral | cmdNodeExecutable, name: "*", children: seed},
			sequence,
		},
	})
}

// The dispatcher may offer literals or draw-sequence candidates that the
// permission-filtered client tree omits. Reset's arguments still require an op.
func (s *Server) suggestRandomArguments(level int, args []string, word string) []string {
	if len(args) == 0 {
		return timeLiteralSuggestions(word, []string{"reset", "roll", "value"})
	}
	switch args[0] {
	case "value", "roll":
		if len(args) == 2 {
			if lo, hi, ok := parseRandomCommandRange(args[1]); ok && lo <= hi {
				return s.suggestRandomSequenceIDs(word)
			}
		}
	case "reset":
		if level >= 2 {
			return s.suggestRandomResetArguments(args[1:], word)
		}
	}
	return nil
}

func (s *Server) suggestRandomResetArguments(args []string, word string) []string {
	switch len(args) {
	case 0:
		matches := timeLiteralSuggestions(word, []string{"*"})
		return append(matches, s.suggestRandomSequenceIDs(word)...)
	case 2, 3:
		_, id := reslocID(args[0])
		if args[0] != "*" && (args[0] == "" || !id) {
			return nil
		}
		if _, err := strconv.ParseInt(args[1], 10, 32); err != nil {
			return nil
		}
		if len(args) == 3 && args[2] != "true" && args[2] != "false" {
			return nil
		}
		return timeLiteralSuggestions(word, []string{"false", "true"})
	}
	return nil
}

func (s *Server) suggestRandomSequenceIDs(word string) []string {
	var matches []string
	prefix := strings.ToLower(word)
	for id := range s.randomSequences.streams {
		if id != word && suggestionWordPrefix(id, prefix) {
			matches = append(matches, id)
		}
	}
	sort.Strings(matches)
	return matches
}
