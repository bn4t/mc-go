package server

import "mc-go/internal/protocol"

func functionAndEffectCommandBranches(name string) []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	const literal = cmdNodeLiteral | cmdNodeExecutable
	const suggestions = cmdNodeSuggestions
	const askServer = "minecraft:ask_server"
	switch name {
	case "datapack":
		existing := []commandBranch{{flags: arg | suggestions, name: "existing", parser: "brigadier:string", properties: []byte{1}, suggestion: askServer}}
		pack := commandBranch{flags: arg | suggestions, name: "name", parser: "brigadier:string", properties: []byte{1}, suggestion: askServer}
		enable := pack
		enable.children = []commandBranch{
			{flags: cmdNodeLiteral, name: "after", children: existing}, {flags: cmdNodeLiteral, name: "before", children: existing},
			{flags: literal, name: "last"}, {flags: literal, name: "first"},
		}
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "enable", children: []commandBranch{enable}},
			{flags: cmdNodeLiteral, name: "disable", children: []commandBranch{pack}},
			{flags: literal, name: "list", children: []commandBranch{{flags: literal, name: "available"}, {flags: literal, name: "enabled"}}},
			{flags: cmdNodeLiteral | cmdNodeRestricted, name: "create", children: []commandBranch{
				{flags: cmdNodeArgument, name: "id", parser: "brigadier:string", properties: []byte{1}, children: []commandBranch{
					{flags: arg, name: "description", parser: "minecraft:component"},
				}},
			}},
		}
	case "function":
		paths := []commandBranch{{flags: arg, name: "path", parser: "minecraft:nbt_path"}}
		return []commandBranch{{flags: arg | suggestions, name: "name", parser: "minecraft:function", suggestion: askServer, children: []commandBranch{
			{flags: arg, name: "arguments", parser: "minecraft:nbt_compound_tag"},
			{flags: cmdNodeLiteral, name: "with", children: []commandBranch{
				{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
					{flags: arg, name: "source", parser: "minecraft:entity", properties: []byte{1}, children: paths},
				}},
				{flags: cmdNodeLiteral, name: "block", children: []commandBranch{
					{flags: arg, name: "sourcePos", parser: "minecraft:block_pos", children: paths},
				}},
				{flags: cmdNodeLiteral, name: "storage", children: []commandBranch{
					{flags: arg | suggestions, name: "source", parser: "minecraft:resource_location", suggestion: askServer, children: paths},
				}},
			}},
		}}}
	case "particle":
		var speed protocol.Buffer
		speed.Byte(1)
		speed.Float(0)
		viewers := []commandBranch{{flags: arg, name: "viewers", parser: "minecraft:entity", properties: []byte{2}}}
		count := integerArgumentWithMinimum("count", 0)
		count.children = []commandBranch{{flags: literal, name: "force", children: viewers}, {flags: literal, name: "normal", children: viewers}}
		return []commandBranch{{flags: arg, name: "name", parser: "minecraft:particle", children: []commandBranch{
			{flags: arg, name: "pos", parser: "minecraft:vec3", children: []commandBranch{
				{flags: cmdNodeArgument, name: "delta", parser: "minecraft:vec3", children: []commandBranch{
					{flags: cmdNodeArgument, name: "speed", parser: "brigadier:float", properties: speed.Bytes(), children: []commandBranch{count}},
				}},
			}},
		}}}
	case "rotate":
		return []commandBranch{{flags: cmdNodeArgument, name: "target", parser: "minecraft:entity", properties: []byte{1}, children: []commandBranch{
			{flags: arg, name: "rotation", parser: "minecraft:rotation"},
			{flags: cmdNodeLiteral, name: "facing", children: []commandBranch{
				{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
					{flags: arg, name: "facingEntity", parser: "minecraft:entity", properties: []byte{1}, children: []commandBranch{
						{flags: arg, name: "facingAnchor", parser: "minecraft:entity_anchor"},
					}},
				}},
				{flags: arg, name: "facingLocation", parser: "minecraft:vec3"},
			}},
		}}}
	case "schedule":
		delay := timeArgument(arg, "time", 0, commandBranch{flags: literal, name: "append"}, commandBranch{flags: literal, name: "replace"})
		return []commandBranch{
			{flags: cmdNodeLiteral, name: "function", children: []commandBranch{
				{flags: cmdNodeArgument | suggestions, name: "function", parser: "minecraft:function", suggestion: askServer, children: []commandBranch{delay}},
			}},
			{flags: cmdNodeLiteral, name: "clear", children: []commandBranch{
				{flags: arg | suggestions, name: "function", parser: "brigadier:string", properties: []byte{2}, suggestion: askServer},
			}},
		}
	}
	return nil
}
