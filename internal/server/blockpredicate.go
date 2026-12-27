package server

import (
	"slices"
	"strings"

	"mc-go/internal/world"
)

// Block predicates keep the properties the caller specified. A placement
// also needs the default values of every unspecified property and the
// original tag, including the numeric types of block entity data.
func parseBlockPredicateNBT(token string, tokenIndex int) (world.Block, map[string]string, map[string]any, *reply) {
	state, props, tag, bad := parseCommandBlockState(token, tokenIndex)
	var pattern map[string]any
	if tag != nil {
		pattern = snbtToValue(tag).(map[string]any)
	}
	return state, props, pattern, bad
}

func parseCommandBlockState(token string, index int) (world.Block, map[string]string, *snbtTag, *reply) {
	fail := func(key string, offset int, args ...any) (world.Block, map[string]string, *snbtTag, *reply) {
		return world.Air, nil, nil, errp(errTokenOff(key, index, offset, args...))
	}
	if strings.HasPrefix(token, "#") {
		return fail("argument.block.tag.disallowed", 0)
	}
	cursor := 0
	for cursor < len(token) && blockPredicateResourceChar(token[cursor]) {
		cursor++
	}
	id := componentResourceID(token[:cursor])
	if cursor != 0 && !validJavaIdentifier(token[:cursor]) {
		return fail("argument.id.invalid", 0)
	}
	name := strings.TrimPrefix(id, "minecraft:")
	state, ok := world.BlockStateOf(name, nil)
	if !ok {
		return fail("argument.block.id.invalid", 0, id)
	}
	var props map[string]string
	if cursor < len(token) && token[cursor] == '[' {
		props = map[string]string{}
		names := world.BlockPropNames(name)
		cursor = snbtSkipWhitespace(token, cursor+1)
		for cursor < len(token) && token[cursor] != ']' {
			start := cursor
			key, next, issue := readCommandString(token, cursor)
			if issue != nil {
				return fail(issue.key, issue.pos, issue.with...)
			}
			if !slices.Contains(names, key) {
				return fail("argument.block.property.unknown", start, id, key)
			}
			if _, seen := props[key]; seen {
				return fail("argument.block.property.duplicate", start, key, id)
			}
			cursor = snbtSkipWhitespace(token, next)
			if cursor == len(token) || token[cursor] != '=' {
				return fail("argument.block.property.novalue", cursor, key, id)
			}
			cursor = snbtSkipWhitespace(token, cursor+1)
			value, next, issue := readCommandString(token, cursor)
			if issue != nil {
				return fail(issue.key, issue.pos, issue.with...)
			}
			props[key] = value
			state, ok = world.BlockStateOf(name, props)
			if !ok {
				return fail("argument.block.property.invalid", cursor, id, value, key)
			}
			cursor = snbtSkipWhitespace(token, next)
			if cursor == len(token) || token[cursor] != ',' {
				break
			}
			cursor = snbtSkipWhitespace(token, cursor+1)
		}
		if cursor == len(token) || token[cursor] != ']' {
			return fail("argument.block.property.unclosed", cursor)
		}
		cursor++
	}
	var tag *snbtTag
	if cursor < len(token) && token[cursor] == '{' {
		var issue *snbtError
		tag, cursor, issue = parseSNBTCompound(token, cursor)
		if issue != nil {
			return fail(issue.key, issue.pos, issue.with...)
		}
	}
	if cursor != len(token) {
		return fail("command.expected.separator", cursor)
	}
	return state, props, tag, nil
}

func (s *Server) blockPredicateNBTMatches(d *dimension, pos world.Pos, pattern map[string]any) bool {
	actual, ok := s.blockEntitySaveMap(d, pos)
	if !ok {
		return false
	} // Even {} requires a block entity.
	// Predicates use saveWithFullMetadata, not the chunk-storage wrapper.
	delete(actual, "keepPacked")
	return nbtSubset(actual, pattern)
}
