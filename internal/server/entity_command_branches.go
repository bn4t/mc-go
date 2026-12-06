package server

import "mc-go/internal/protocol"

func advancementCommandBranches() []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	var registry protocol.Buffer
	registry.String("minecraft:advancement")
	advancement := commandBranch{flags: arg, name: "advancement", parser: "minecraft:resource_key", properties: registry.Bytes()}
	only := advancement
	only.children = []commandBranch{
		{flags: arg | cmdNodeSuggestions, name: "criterion", parser: "brigadier:string", properties: []byte{2}},
	}
	targets := []commandBranch{
		{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
			{flags: cmdNodeLiteral, name: "only", children: []commandBranch{only}},
			{flags: cmdNodeLiteral, name: "from", children: []commandBranch{advancement}},
			{flags: cmdNodeLiteral, name: "until", children: []commandBranch{advancement}},
			{flags: cmdNodeLiteral, name: "through", children: []commandBranch{advancement}},
			{flags: cmdNodeLiteral | cmdNodeExecutable, name: "everything"},
		}},
	}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "grant", children: targets},
		{flags: cmdNodeLiteral, name: "revoke", children: targets},
	}
}

func attributeCommandBranches() []commandBranch {
	const literal = cmdNodeLiteral | cmdNodeExecutable
	const arg = cmdNodeArgument | cmdNodeExecutable
	var registry protocol.Buffer
	registry.String("minecraft:attribute")
	scale := []commandBranch{{flags: arg, name: "scale", parser: "brigadier:double", properties: []byte{0}}}
	get := commandBranch{flags: literal, name: "get", children: scale}
	modifierID := commandBranch{flags: arg | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location"}
	modifierWithScale := modifierID
	modifierWithScale.children = scale
	return []commandBranch{
		{flags: cmdNodeArgument, name: "target", parser: "minecraft:entity", properties: []byte{1}, children: []commandBranch{
			{flags: cmdNodeArgument, name: "attribute", parser: "minecraft:resource", properties: registry.Bytes(), children: []commandBranch{
				get,
				{flags: cmdNodeLiteral, name: "base", children: []commandBranch{
					{flags: cmdNodeLiteral, name: "set", children: []commandBranch{
						{flags: arg, name: "value", parser: "brigadier:double", properties: []byte{0}},
					}},
					get,
					{flags: literal, name: "reset"},
				}},
				{flags: cmdNodeLiteral, name: "modifier", children: []commandBranch{
					{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
						{flags: cmdNodeArgument, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
							{flags: cmdNodeArgument, name: "value", parser: "brigadier:double", properties: []byte{0}, children: []commandBranch{
								{flags: literal, name: "add_value"},
								{flags: literal, name: "add_multiplied_base"},
								{flags: literal, name: "add_multiplied_total"},
							}},
						}},
					}},
					{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{modifierID}},
					{flags: cmdNodeLiteral, name: "value", children: []commandBranch{
						{flags: cmdNodeLiteral, name: "get", children: []commandBranch{modifierWithScale}},
					}},
				}},
			}},
		}},
	}
}

func effectCommandBranches() []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	var registry protocol.Buffer
	registry.String("minecraft:mob_effect")
	effect := commandBranch{flags: arg, name: "effect", parser: "minecraft:resource", properties: registry.Bytes()}
	var amplifierBounds, secondsBounds protocol.Buffer
	amplifierBounds.Byte(3)
	amplifierBounds.Int(0)
	amplifierBounds.Int(255)
	secondsBounds.Byte(3)
	secondsBounds.Int(1)
	secondsBounds.Int(1000000)
	amplifier := []commandBranch{
		{flags: arg, name: "amplifier", parser: "brigadier:integer", properties: amplifierBounds.Bytes(), children: []commandBranch{
			{flags: arg, name: "hideParticles", parser: "brigadier:bool"},
		}},
	}
	given := effect
	given.children = []commandBranch{
		{flags: arg, name: "seconds", parser: "brigadier:integer", properties: secondsBounds.Bytes(), children: amplifier},
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "infinite", children: amplifier},
	}
	return []commandBranch{
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "clear", children: []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{effect}},
		}},
		{flags: cmdNodeLiteral, name: "give", children: []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{given}},
		}},
	}
}
