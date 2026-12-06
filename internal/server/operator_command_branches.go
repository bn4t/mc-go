package server

import "mc-go/internal/protocol"

func operatorCommandBranches(name string) (byte, []commandBranch) {
	restricted := byte(cmdNodeLiteral | cmdNodeRestricted)
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	switch name {
	case "gamemode":
		return restricted, []commandBranch{
			{flags: arg, name: "gamemode", parser: "minecraft:gamemode", children: []commandBranch{
				{flags: arg, name: "target", parser: "minecraft:entity", properties: []byte{2}},
			}},
		}
	case "defaultgamemode":
		return restricted, []commandBranch{{flags: arg, name: "gamemode", parser: "minecraft:gamemode"}}
	case "difficulty":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: literal, name: "peaceful"}, {flags: literal, name: "easy"},
			{flags: literal, name: "normal"}, {flags: literal, name: "hard"},
		}
	case "clear":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
				{flags: arg, name: "item", parser: "minecraft:item_predicate", children: []commandBranch{
					integerArgumentWithMinimum("maxCount", 0),
				}},
			}},
		}
	case "give":
		return restricted, []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
				{flags: arg, name: "item", parser: "minecraft:item_stack", children: []commandBranch{
					integerArgumentWithMinimum("count", 1),
				}},
			}},
		}
	case "kill":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{0}},
		}
	case "summon":
		var registry protocol.Buffer
		registry.String("minecraft:entity_type")
		return restricted, []commandBranch{
			{flags: arg | cmdNodeSuggestions, name: "entity", parser: "minecraft:resource", properties: registry.Bytes(),
				suggestion: "minecraft:summonable_entities", children: []commandBranch{
					{flags: arg, name: "pos", parser: "minecraft:vec3", children: []commandBranch{
						{flags: arg, name: "nbt", parser: "minecraft:nbt_compound_tag"},
					}},
				}},
		}
	case "teleport":
		return restricted, teleportCommandBranches()
	}
	return worldCommandBranches(name)
}

func integerArgumentWithMinimum(name string, minimum int32) commandBranch {
	var bounds protocol.Buffer
	bounds.Byte(1)
	bounds.Int(minimum)
	return commandBranch{flags: cmdNodeArgument | cmdNodeExecutable, name: name, parser: "brigadier:integer", properties: bounds.Bytes()}
}

func teleportCommandBranches() []commandBranch {
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	location := commandBranch{flags: arg, name: "location", parser: "minecraft:vec3"}
	destination := commandBranch{flags: arg, name: "destination", parser: "minecraft:entity", properties: []byte{1}}
	targetLocation := location
	targetLocation.children = []commandBranch{
		{flags: arg, name: "rotation", parser: "minecraft:rotation"},
		{flags: cmdNodeLiteral, name: "facing", children: []commandBranch{
			{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
				{flags: arg, name: "facingEntity", parser: "minecraft:entity", properties: []byte{1}, children: []commandBranch{
					{flags: arg, name: "facingAnchor", parser: "minecraft:entity_anchor"},
				}},
			}},
			{flags: arg, name: "facingLocation", parser: "minecraft:vec3"},
		}},
	}
	return []commandBranch{
		location, destination,
		{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0},
			children: []commandBranch{targetLocation, destination}},
	}
}
