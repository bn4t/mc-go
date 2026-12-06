package server

import (
	"slices"

	"mc-go/internal/protocol"
)

func itemCommandBranches() []commandBranch {
	const executable = cmdNodeArgument | cmdNodeExecutable
	modifier := commandBranch{flags: executable, name: "modifier", parser: "minecraft:loot_modifier"}
	targets := func(children ...commandBranch) []commandBranch {
		slot := []commandBranch{{flags: cmdNodeArgument, name: "slot", parser: "minecraft:item_slot", children: children}}
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "block", children: []commandBranch{
				{flags: cmdNodeArgument, name: "pos", parser: "minecraft:block_pos", children: slot},
			}},
			{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
				{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: slot},
			}},
		}
	}
	sourceSlot := []commandBranch{{flags: executable, name: "sourceSlot", parser: "minecraft:item_slot", children: []commandBranch{modifier}}}
	from := commandBranch{flags: cmdNodeLiteral, name: "from", children: []commandBranch{
		{flags: cmdNodeLiteral, name: "block", children: []commandBranch{
			{flags: cmdNodeArgument, name: "source", parser: "minecraft:block_pos", children: sourceSlot},
		}},
		{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
			{flags: cmdNodeArgument, name: "source", parser: "minecraft:entity", properties: []byte{1}, children: sourceSlot},
		}},
	}}
	count := boundedCommandInteger(executable, "count", 1, 99)
	with := commandBranch{flags: cmdNodeLiteral, name: "with", children: []commandBranch{
		{flags: executable, name: "item", parser: "minecraft:item_stack", children: []commandBranch{count}},
	}}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "replace", children: targets(with, from)},
		{flags: cmdNodeLiteral, name: "modify", children: targets(modifier)},
	}
}

func lootCommandBranches() []commandBranch {
	const executable = cmdNodeArgument | cmdNodeExecutable
	const literal = cmdNodeLiteral | cmdNodeExecutable
	tools := []commandBranch{
		{flags: executable, name: "tool", parser: "minecraft:item_stack"},
		{flags: literal, name: "mainhand"}, {flags: literal, name: "offhand"},
	}
	pos := commandBranch{flags: executable, name: "pos", parser: "minecraft:block_pos", children: tools}
	sources := []commandBranch{
		{flags: cmdNodeLiteral, name: "fish", children: []commandBranch{
			{flags: cmdNodeArgument, name: "loot_table", parser: "minecraft:loot_table", children: []commandBranch{pos}},
		}},
		{flags: cmdNodeLiteral, name: "loot", children: []commandBranch{{flags: executable, name: "loot_table", parser: "minecraft:loot_table"}}},
		{flags: cmdNodeLiteral, name: "kill", children: []commandBranch{{flags: executable, name: "target", parser: "minecraft:entity", properties: []byte{1}}}},
		{flags: cmdNodeLiteral, name: "mine", children: []commandBranch{pos}},
	}
	count := integerArgumentWithMinimum("count", 0)
	count.flags = cmdNodeArgument
	count.children = sources
	slot := commandBranch{flags: cmdNodeArgument, name: "slot", parser: "minecraft:item_slot", children: append(slices.Clone(sources), count)}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "replace", children: []commandBranch{
			{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
				{flags: cmdNodeArgument, name: "entities", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{slot}},
			}},
			{flags: cmdNodeLiteral, name: "block", children: []commandBranch{
				{flags: cmdNodeArgument, name: "targetPos", parser: "minecraft:block_pos", children: []commandBranch{slot}},
			}},
		}},
		{flags: cmdNodeLiteral, name: "insert", children: []commandBranch{
			{flags: cmdNodeArgument, name: "targetPos", parser: "minecraft:block_pos", children: sources},
		}},
		{flags: cmdNodeLiteral, name: "give", children: []commandBranch{
			{flags: cmdNodeArgument, name: "players", parser: "minecraft:entity", properties: []byte{2}, children: sources},
		}},
		{flags: cmdNodeLiteral, name: "spawn", children: []commandBranch{
			{flags: cmdNodeArgument, name: "targetPos", parser: "minecraft:vec3", children: sources},
		}},
	}
}

func placeCommandBranches() []commandBranch {
	const executable = cmdNodeArgument | cmdNodeExecutable
	key := func(flags byte, name, registry string, children ...commandBranch) commandBranch {
		var b protocol.Buffer
		b.String(registry)
		return commandBranch{flags: flags, name: name, parser: "minecraft:resource_key", properties: b.Bytes(), children: children}
	}
	pos := commandBranch{flags: executable, name: "pos", parser: "minecraft:block_pos"}
	depth := boundedCommandInteger(executable, "max_depth", 1, 20)
	depth.children = []commandBranch{{flags: executable, name: "position", parser: "minecraft:block_pos"}}
	var integrityBounds protocol.Buffer
	integrityBounds.Byte(3)
	integrityBounds.Float(0)
	integrityBounds.Float(1)
	templatePos := pos
	templatePos.children = []commandBranch{{flags: executable, name: "rotation", parser: "minecraft:template_rotation", children: []commandBranch{
		{flags: executable, name: "mirror", parser: "minecraft:template_mirror", children: []commandBranch{
			{flags: executable, name: "integrity", parser: "brigadier:float", properties: integrityBounds.Bytes(), children: []commandBranch{
				{flags: executable, name: "seed", parser: "brigadier:integer", properties: []byte{0}, children: []commandBranch{
					{flags: cmdNodeLiteral | cmdNodeExecutable, name: "strict"},
				}},
			}},
		}},
	}}}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "feature", children: []commandBranch{key(executable, "feature", "minecraft:worldgen/configured_feature", pos)}},
		{flags: cmdNodeLiteral, name: "jigsaw", children: []commandBranch{key(cmdNodeArgument, "pool", "minecraft:worldgen/template_pool",
			commandBranch{flags: cmdNodeArgument, name: "target", parser: "minecraft:resource_location", children: []commandBranch{depth}})}},
		{flags: cmdNodeLiteral, name: "structure", children: []commandBranch{key(executable, "structure", "minecraft:worldgen/structure", pos)}},
		{flags: cmdNodeLiteral, name: "template", children: []commandBranch{
			{flags: executable | cmdNodeSuggestions, name: "template", parser: "minecraft:resource_location", children: []commandBranch{templatePos}},
		}},
	}
}

func boundedCommandInteger(flags byte, name string, minimum, maximum int32) commandBranch {
	var bounds protocol.Buffer
	bounds.Byte(3)
	bounds.Int(minimum)
	bounds.Int(maximum)
	return commandBranch{flags: flags, name: name, parser: "brigadier:integer", properties: bounds.Bytes()}
}
