package server

import "mc-go/internal/protocol"

func utilityCommandBranches(name string) []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	const literal = cmdNodeLiteral | cmdNodeExecutable
	singleEntity := func(flags byte, name string, children ...commandBranch) commandBranch {
		return commandBranch{flags: flags, name: name, parser: "minecraft:entity", properties: []byte{1}, children: children}
	}
	floatMinimum := func(flags byte, name string, min float32, children ...commandBranch) commandBranch {
		var bounds protocol.Buffer
		bounds.Byte(1)
		bounds.Float(min)
		return commandBranch{flags: flags, name: name, parser: "brigadier:float", properties: bounds.Bytes(), children: children}
	}
	switch name {
	case "damage":
		var registry protocol.Buffer
		registry.String("minecraft:damage_type")
		damageType := commandBranch{flags: arg, name: "damageType", parser: "minecraft:resource", properties: registry.Bytes(), children: []commandBranch{
			{flags: cmdNodeLiteral, name: "at", children: []commandBranch{{flags: arg, name: "location", parser: "minecraft:vec3"}}},
			{flags: cmdNodeLiteral, name: "by", children: []commandBranch{singleEntity(arg, "entity",
				commandBranch{flags: cmdNodeLiteral, name: "from", children: []commandBranch{singleEntity(arg, "cause")}})}},
		}}
		return []commandBranch{singleEntity(cmdNodeArgument, "target", floatMinimum(arg, "amount", 0, damageType))}
	case "debug":
		return []commandBranch{
			{flags: literal, name: "start"},
			{flags: literal, name: "stop"},
			{flags: cmdNodeLiteral | cmdNodeRestricted, name: "function", children: []commandBranch{
				{flags: arg | cmdNodeSuggestions, name: "name", parser: "minecraft:function"},
			}},
		}
	case "fetchprofile":
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "name", children: []commandBranch{{flags: arg, name: "name", parser: "brigadier:string", properties: []byte{2}}}},
			{flags: cmdNodeLiteral, name: "id", children: []commandBranch{{flags: arg, name: "id", parser: "minecraft:uuid"}}},
			{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{singleEntity(arg, "entity")}},
		}
	case "return":
		return []commandBranch{
			{flags: arg, name: "value", parser: "brigadier:integer", properties: []byte{0}},
			{flags: literal, name: "fail"},
			{flags: cmdNodeLiteral | cmdNodeRedirect, name: "run"},
		}
	case "ride":
		return []commandBranch{singleEntity(cmdNodeArgument, "target",
			commandBranch{flags: cmdNodeLiteral, name: "mount", children: []commandBranch{singleEntity(arg, "vehicle")}},
			commandBranch{flags: literal, name: "dismount"},
		)}
	case "spreadplayers":
		teams := commandBranch{flags: cmdNodeArgument, name: "respectTeams", parser: "brigadier:bool", children: []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{0}},
		}}
		under := commandBranch{flags: cmdNodeLiteral, name: "under", children: []commandBranch{
			{flags: cmdNodeArgument, name: "maxHeight", parser: "brigadier:integer", properties: []byte{0}, children: []commandBranch{teams}},
		}}
		distance := floatMinimum(cmdNodeArgument, "spreadDistance", 0, floatMinimum(cmdNodeArgument, "maxRange", 1, teams, under))
		return []commandBranch{{flags: cmdNodeArgument, name: "center", parser: "minecraft:vec2", children: []commandBranch{distance}}}
	case "stopwatch":
		id := commandBranch{flags: arg, name: "id", parser: "minecraft:resource_location"}
		existing := id
		existing.flags |= cmdNodeSuggestions
		query := existing
		query.children = []commandBranch{{flags: arg, name: "scale", parser: "brigadier:double", properties: []byte{0}}}
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "create", children: []commandBranch{id}},
			{flags: cmdNodeLiteral, name: "query", children: []commandBranch{query}},
			{flags: cmdNodeLiteral, name: "restart", children: []commandBranch{existing}},
			{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{existing}},
		}
	case "tellraw":
		return []commandBranch{{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
			{flags: arg, name: "message", parser: "minecraft:component"},
		}}}
	case "waypoint":
		color := commandBranch{flags: cmdNodeLiteral, name: "color", children: []commandBranch{
			{flags: arg, name: "color", parser: "minecraft:team_color"},
			{flags: cmdNodeLiteral, name: "hex", children: []commandBranch{{flags: arg, name: "color", parser: "minecraft:hex_color"}}},
			{flags: literal, name: "reset"},
		}}
		style := commandBranch{flags: cmdNodeLiteral, name: "style", children: []commandBranch{
			{flags: literal, name: "reset"},
			{flags: cmdNodeLiteral, name: "set", children: []commandBranch{{flags: arg, name: "style", parser: "minecraft:resource_location"}}},
		}}
		return []commandBranch{
			{flags: literal, name: "list"},
			{flags: cmdNodeLiteral, name: "modify", children: []commandBranch{singleEntity(cmdNodeArgument, "waypoint", color, style)}},
		}
	}
	return nil
}
