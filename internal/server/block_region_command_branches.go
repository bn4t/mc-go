package server

import (
	"slices"

	"mc-go/internal/protocol"
)

func blockRegionCommandBranches(name string) []commandBranch {
	const executableArg = cmdNodeArgument | cmdNodeExecutable
	const executableLiteral = cmdNodeLiteral | cmdNodeExecutable
	blockRange := func(from, to string, end ...commandBranch) commandBranch {
		return commandBranch{flags: cmdNodeArgument, name: from, parser: "minecraft:block_pos", children: []commandBranch{
			{flags: cmdNodeArgument, name: to, parser: "minecraft:block_pos", children: end},
		}}
	}
	switch name {
	case "clone":
		modes := []commandBranch{
			{flags: executableLiteral, name: "force"}, {flags: executableLiteral, name: "move"}, {flags: executableLiteral, name: "normal"},
		}
		filters := []commandBranch{
			{flags: executableLiteral, name: "replace", children: modes},
			{flags: executableLiteral, name: "masked", children: modes},
			{flags: cmdNodeLiteral, name: "filtered", children: []commandBranch{
				{flags: executableArg, name: "filter", parser: "minecraft:block_predicate", children: modes},
			}},
		}
		destination := commandBranch{flags: executableArg, name: "destination", parser: "minecraft:block_pos",
			children: append(slices.Clone(filters), commandBranch{flags: executableLiteral, name: "strict", children: filters})}
		to := commandBranch{flags: cmdNodeLiteral, name: "to", children: []commandBranch{
			{flags: cmdNodeArgument, name: "targetDimension", parser: "minecraft:dimension", children: []commandBranch{destination}},
		}}
		region := blockRange("begin", "end", destination, to)
		return []commandBranch{region, {flags: cmdNodeLiteral, name: "from", children: []commandBranch{
			{flags: cmdNodeArgument, name: "sourceDimension", parser: "minecraft:dimension", children: []commandBranch{region}},
		}}}
	case "fill":
		modes := []commandBranch{
			{flags: executableLiteral, name: "outline"}, {flags: executableLiteral, name: "hollow"},
			{flags: executableLiteral, name: "destroy"}, {flags: executableLiteral, name: "strict"},
		}
		choices := append(slices.Clone(modes), commandBranch{flags: executableLiteral, name: "replace", children: []commandBranch{
			{flags: executableArg, name: "filter", parser: "minecraft:block_predicate", children: modes},
		}}, commandBranch{flags: executableLiteral, name: "keep"})
		return []commandBranch{blockRange("from", "to", commandBranch{
			flags: executableArg, name: "block", parser: "minecraft:block_state", children: choices,
		})}
	case "fillbiome":
		var biomeRegistry protocol.Buffer
		biomeRegistry.String("minecraft:worldgen/biome")
		filter := commandBranch{flags: executableArg, name: "filter", parser: "minecraft:resource_or_tag", properties: biomeRegistry.Bytes()}
		return []commandBranch{blockRange("from", "to", commandBranch{
			flags: executableArg, name: "biome", parser: "minecraft:resource", properties: biomeRegistry.Bytes(),
			children: []commandBranch{{flags: cmdNodeLiteral, name: "replace", children: []commandBranch{filter}}},
		})}
	case "forceload":
		columns := []commandBranch{{flags: executableArg, name: "from", parser: "minecraft:column_pos", children: []commandBranch{
			{flags: executableArg, name: "to", parser: "minecraft:column_pos"},
		}}}
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "add", children: columns},
			{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{columns[0], {flags: executableLiteral, name: "all"}}},
			{flags: executableLiteral, name: "query", children: []commandBranch{
				{flags: executableArg, name: "pos", parser: "minecraft:column_pos"},
			}},
		}
	}
	return nil
}
