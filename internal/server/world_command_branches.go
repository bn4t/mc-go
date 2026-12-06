package server

import (
	"maps"
	"math"
	"slices"
	"strings"

	"mc-go/internal/protocol"
)

func worldCommandBranches(name string) (byte, []commandBranch) {
	restricted := byte(cmdNodeLiteral | cmdNodeRestricted)
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	switch name {
	case "gamerule":
		return restricted, gameRuleCommandBranches()
	case "locate":
		locate := func(name, parser, key string) commandBranch {
			var registry protocol.Buffer
			registry.String(key)
			return commandBranch{flags: cmdNodeLiteral, name: name, children: []commandBranch{
				{flags: arg, name: name, parser: parser, properties: registry.Bytes()},
			}}
		}
		return restricted, []commandBranch{
			locate("structure", "minecraft:resource_or_tag_key", "minecraft:worldgen/structure"),
			locate("biome", "minecraft:resource_or_tag", "minecraft:worldgen/biome"),
			locate("poi", "minecraft:resource_or_tag", "minecraft:point_of_interest_type"),
		}
	case "setblock":
		return restricted, []commandBranch{
			{flags: cmdNodeArgument, name: "pos", parser: "minecraft:block_pos", children: []commandBranch{
				{flags: arg, name: "block", parser: "minecraft:block_state", children: []commandBranch{
					{flags: literal, name: "destroy"}, {flags: literal, name: "keep"},
					{flags: literal, name: "replace"}, {flags: literal, name: "strict"},
				}},
			}},
		}
	case "spawnpoint", "setworldspawn":
		pos := []commandBranch{{flags: arg, name: "pos", parser: "minecraft:block_pos",
			children: []commandBranch{{flags: arg, name: "rotation", parser: "minecraft:rotation"}}}}
		if name == "spawnpoint" {
			return restricted | cmdNodeExecutable, []commandBranch{
				{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: pos},
			}
		}
		return restricted | cmdNodeExecutable, pos
	case "tick":
		var rates protocol.Buffer
		rates.Byte(3)
		rates.Float(1)
		rates.Float(10000)
		stopAndDuration := []commandBranch{
			{flags: literal, name: "stop"},
			timeArgument(arg|cmdNodeSuggestions, "time", 1),
		}
		return restricted, []commandBranch{
			{flags: literal, name: "query"},
			{flags: cmdNodeLiteral, name: "rate", children: []commandBranch{
				{flags: arg | cmdNodeSuggestions, name: "rate", parser: "brigadier:float", properties: rates.Bytes()},
			}},
			{flags: literal, name: "step", children: stopAndDuration},
			{flags: cmdNodeLiteral, name: "sprint", children: stopAndDuration},
			{flags: literal, name: "unfreeze"},
			{flags: literal, name: "freeze"},
		}
	case "title":
		fadeOut := timeArgument(arg, "fadeOut", 0)
		stay := timeArgument(cmdNodeArgument, "stay", 0, fadeOut)
		fadeIn := timeArgument(cmdNodeArgument, "fadeIn", 0, stay)
		title := []commandBranch{{flags: arg, name: "title", parser: "minecraft:component"}}
		return restricted, []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
				{flags: literal, name: "clear"},
				{flags: literal, name: "reset"},
				{flags: cmdNodeLiteral, name: "title", children: title},
				{flags: cmdNodeLiteral, name: "subtitle", children: title},
				{flags: cmdNodeLiteral, name: "actionbar", children: title},
				{flags: cmdNodeLiteral, name: "times", children: []commandBranch{fadeIn}},
			}},
		}
	case "weather":
		duration := []commandBranch{timeArgument(arg, "duration", 1)}
		return restricted, []commandBranch{
			{flags: literal, name: "clear", children: duration},
			{flags: literal, name: "rain", children: duration},
			{flags: literal, name: "thunder", children: duration},
		}
	case "worldborder":
		return restricted, worldBorderCommandBranches()
	}
	return 0, nil
}

func gameRuleCommandBranches() []commandBranch {
	rules := defaultGameRules()
	branches := make([]commandBranch, 0, 2*len(rules))
	for _, key := range slices.Sorted(maps.Keys(rules)) {
		value := commandBranch{flags: cmdNodeArgument | cmdNodeExecutable, name: "value", parser: "brigadier:bool"}
		if rules[key] != "true" && rules[key] != "false" {
			minimum, maximum := gameRuleIntegerBounds(key)
			value = integerArgumentWithMinimum("value", minimum)
			if maximum != math.MaxInt32 {
				var bounds protocol.Buffer
				bounds.Byte(3)
				bounds.Int(minimum)
				bounds.Int(maximum)
				value.properties = bounds.Bytes()
			}
		}
		for _, name := range []string{strings.TrimPrefix(key, "minecraft:"), key} {
			branches = append(branches, commandBranch{flags: cmdNodeLiteral | cmdNodeExecutable, name: name, children: []commandBranch{value}})
		}
	}
	return branches
}

func timeArgument(flags byte, name string, minimum int32, children ...commandBranch) commandBranch {
	var bounds protocol.Buffer
	bounds.Int(minimum)
	return commandBranch{flags: flags, name: name, parser: "minecraft:time", properties: bounds.Bytes(), children: children}
}

func worldBorderCommandBranches() []commandBranch {
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	var distance, nonnegativeFloat protocol.Buffer
	distance.Byte(3)
	distance.Double(-59999968)
	distance.Double(59999968)
	nonnegativeFloat.Byte(1)
	nonnegativeFloat.Float(0)
	resize := []commandBranch{
		{flags: arg, name: "distance", parser: "brigadier:double", properties: distance.Bytes(),
			children: []commandBranch{timeArgument(arg, "time", 0)}},
	}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "add", children: resize},
		{flags: cmdNodeLiteral, name: "set", children: resize},
		{flags: cmdNodeLiteral, name: "center", children: []commandBranch{
			{flags: arg, name: "pos", parser: "minecraft:vec2"},
		}},
		{flags: cmdNodeLiteral, name: "damage", children: []commandBranch{
			{flags: cmdNodeLiteral, name: "amount", children: []commandBranch{
				{flags: arg, name: "damagePerBlock", parser: "brigadier:float", properties: nonnegativeFloat.Bytes()},
			}},
			{flags: cmdNodeLiteral, name: "buffer", children: []commandBranch{
				{flags: arg, name: "distance", parser: "brigadier:float", properties: nonnegativeFloat.Bytes()},
			}},
		}},
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "get"},
		{flags: cmdNodeLiteral, name: "warning", children: []commandBranch{
			{flags: cmdNodeLiteral, name: "distance", children: []commandBranch{
				integerArgumentWithMinimum("distance", 0),
			}},
			{flags: cmdNodeLiteral, name: "time", children: []commandBranch{timeArgument(arg, "time", 0)}},
		}},
	}
}
