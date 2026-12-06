package server

import "mc-go/internal/protocol"

func executeCommandBranches() []commandBranch {
	conditions := executeConditionCommandBranches()
	stores := executeStoreCommandBranches()
	entities := executeContinueArgument("targets", "minecraft:entity", 0, []byte{0})
	var entityRegistry protocol.Buffer
	entityRegistry.String("minecraft:entity_type")
	summon := executeContinueArgument("entity", "minecraft:resource", cmdNodeSuggestions, entityRegistry.Bytes())
	summon.suggestion = "minecraft:summonable_entities"
	var relations []commandBranch
	for _, name := range []string{"owner", "leasher", "target", "attacker", "vehicle", "controller", "origin", "passengers"} {
		relations = append(relations, commandBranch{flags: cmdNodeLiteral | cmdNodeRedirect, name: name, redirect: "execute"})
	}
	return []commandBranch{
		{flags: cmdNodeLiteral | cmdNodeRedirect, name: "run"},
		executeLiteral("if", conditions...),
		executeLiteral("unless", conditions...),
		executeLiteral("as", entities),
		executeLiteral("at", entities),
		executeLiteral("store", executeLiteral("result", stores...), executeLiteral("success", stores...)),
		executeLiteral("positioned", executeContinueArgument("pos", "minecraft:vec3", 0, nil),
			executeLiteral("as", entities), executeLiteral("over", executeContinueArgument("heightmap", "minecraft:heightmap", 0, nil))),
		executeLiteral("rotated", executeContinueArgument("rot", "minecraft:rotation", 0, nil), executeLiteral("as", entities)),
		executeLiteral("facing", executeLiteral("entity", commandBranch{
			flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0},
			children: []commandBranch{executeContinueArgument("anchor", "minecraft:entity_anchor", 0, nil)},
		}), executeContinueArgument("pos", "minecraft:vec3", 0, nil)),
		executeLiteral("align", executeContinueArgument("axes", "minecraft:swizzle", 0, nil)),
		executeLiteral("anchored", executeContinueArgument("anchor", "minecraft:entity_anchor", 0, nil)),
		executeLiteral("in", executeContinueArgument("dimension", "minecraft:dimension", 0, nil)),
		executeLiteral("summon", summon),
		executeLiteral("on", relations...),
	}
}

func executeConditionCommandBranches() []commandBranch {
	const executable = cmdNodeExecutable
	const suggestions = cmdNodeSuggestions
	var biomeRegistry protocol.Buffer
	biomeRegistry.String("minecraft:worldgen/biome")
	sourceObjective := executeContinueArgument("sourceObjective", "minecraft:objective", executable, nil)
	scoreSource := commandBranch{flags: cmdNodeArgument | suggestions, name: "source", parser: "minecraft:score_holder", properties: []byte{0}, children: []commandBranch{sourceObjective}}
	var comparisons []commandBranch
	for _, name := range []string{"=", "<", "<=", ">", ">="} {
		comparisons = append(comparisons, executeLiteral(name, scoreSource))
	}
	comparisons = append(comparisons, executeLiteral("matches", executeContinueArgument("range", "minecraft:int_range", executable, nil)))
	objective := commandBranch{flags: cmdNodeArgument, name: "targetObjective", parser: "minecraft:objective", children: comparisons}
	blocks := commandBranch{flags: cmdNodeArgument, name: "start", parser: "minecraft:block_pos", children: []commandBranch{
		{flags: cmdNodeArgument, name: "end", parser: "minecraft:block_pos", children: []commandBranch{
			{flags: cmdNodeArgument, name: "destination", parser: "minecraft:block_pos", children: []commandBranch{
				{flags: cmdNodeLiteral | executable | cmdNodeRedirect, name: "all", redirect: "execute"},
				{flags: cmdNodeLiteral | executable | cmdNodeRedirect, name: "masked", redirect: "execute"},
			}},
		}},
	}}
	slots := []commandBranch{{flags: cmdNodeArgument, name: "slots", parser: "minecraft:item_slots", children: []commandBranch{
		executeContinueArgument("item_predicate", "minecraft:item_predicate", executable, nil),
	}}}
	path := executeContinueArgument("path", "minecraft:nbt_path", executable, nil)
	return []commandBranch{
		executeLiteral("block", commandBranch{flags: cmdNodeArgument, name: "pos", parser: "minecraft:block_pos", children: []commandBranch{
			executeContinueArgument("block", "minecraft:block_predicate", executable, nil),
		}}),
		executeLiteral("biome", commandBranch{flags: cmdNodeArgument, name: "pos", parser: "minecraft:block_pos", children: []commandBranch{
			executeContinueArgument("biome", "minecraft:resource_or_tag", executable, biomeRegistry.Bytes()),
		}}),
		executeLiteral("loaded", executeContinueArgument("pos", "minecraft:block_pos", executable, nil)),
		executeLiteral("dimension", executeContinueArgument("dimension", "minecraft:dimension", executable, nil)),
		executeLiteral("score", commandBranch{flags: cmdNodeArgument | suggestions, name: "target", parser: "minecraft:score_holder",
			properties: []byte{0}, children: []commandBranch{objective}}),
		executeLiteral("blocks", blocks),
		executeLiteral("entity", executeContinueArgument("entities", "minecraft:entity", executable, []byte{0})),
		executeLiteral("predicate", executeContinueArgument("predicate", "minecraft:loot_predicate", executable, nil)),
		executeLiteral("function", executeContinueArgument("name", "minecraft:function", suggestions, nil)),
		executeLiteral("items", executeLiteral("entity", commandBranch{
			flags: cmdNodeArgument, name: "entities", parser: "minecraft:entity", properties: []byte{0}, children: slots,
		}), executeLiteral("block", commandBranch{
			flags: cmdNodeArgument, name: "pos", parser: "minecraft:block_pos", children: slots,
		})),
		executeLiteral("stopwatch", commandBranch{flags: cmdNodeArgument | suggestions, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
			executeContinueArgument("range", "minecraft:float_range", executable, nil),
		}}),
		executeLiteral("data", dataObjectCommandBranches("source", cmdNodeArgument, path)...),
	}
}

func executeStoreCommandBranches() []commandBranch {
	score := executeLiteral("score", commandBranch{
		flags: cmdNodeArgument | cmdNodeSuggestions, name: "targets", parser: "minecraft:score_holder", properties: []byte{1},
		children: []commandBranch{executeContinueArgument("objective", "minecraft:objective", 0, nil)},
	})
	bossbar := executeLiteral("bossbar", commandBranch{
		flags: cmdNodeArgument | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
			{flags: cmdNodeLiteral | cmdNodeRedirect, name: "value", redirect: "execute"},
			{flags: cmdNodeLiteral | cmdNodeRedirect, name: "max", redirect: "execute"},
		},
	})
	scale := executeContinueArgument("scale", "brigadier:double", 0, []byte{0})
	path := commandBranch{flags: cmdNodeArgument, name: "path", parser: "minecraft:nbt_path"}
	for _, name := range []string{"int", "float", "short", "long", "double", "byte"} {
		path.children = append(path.children, executeLiteral(name, scale))
	}
	return append([]commandBranch{score, bossbar}, dataObjectCommandBranches("target", cmdNodeArgument, path)...)
}

func executeLiteral(name string, children ...commandBranch) commandBranch {
	return commandBranch{flags: cmdNodeLiteral, name: name, children: children}
}

func executeContinueArgument(name, parser string, flags byte, properties []byte) commandBranch {
	return commandBranch{flags: flags | cmdNodeArgument | cmdNodeRedirect, name: name, parser: parser, properties: properties, redirect: "execute"}
}
