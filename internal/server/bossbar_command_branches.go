package server

func bossbarCommandBranches() []commandBranch {
	const literal = cmdNodeLiteral | cmdNodeExecutable
	const arg = cmdNodeArgument | cmdNodeExecutable
	name := []commandBranch{{flags: arg, name: "name", parser: "minecraft:component"}}
	colors := []commandBranch{
		{flags: literal, name: "pink"}, {flags: literal, name: "blue"}, {flags: literal, name: "red"},
		{flags: literal, name: "green"}, {flags: literal, name: "yellow"}, {flags: literal, name: "purple"},
		{flags: literal, name: "white"},
	}
	styles := []commandBranch{
		{flags: literal, name: "progress"}, {flags: literal, name: "notched_6"}, {flags: literal, name: "notched_10"},
		{flags: literal, name: "notched_12"}, {flags: literal, name: "notched_20"},
	}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
			{flags: cmdNodeArgument, name: "id", parser: "minecraft:resource_location", children: name},
		}},
		{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{
			{flags: arg | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location"},
		}},
		{flags: literal, name: "list"},
		{flags: cmdNodeLiteral, name: "set", children: []commandBranch{
			{flags: cmdNodeArgument | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
				{flags: cmdNodeLiteral, name: "name", children: name},
				{flags: cmdNodeLiteral, name: "color", children: colors},
				{flags: cmdNodeLiteral, name: "style", children: styles},
				{flags: cmdNodeLiteral, name: "value", children: []commandBranch{integerArgumentWithMinimum("value", 0)}},
				{flags: cmdNodeLiteral, name: "max", children: []commandBranch{integerArgumentWithMinimum("max", 1)}},
				{flags: cmdNodeLiteral, name: "visible", children: []commandBranch{{flags: arg, name: "visible", parser: "brigadier:bool"}}},
				{flags: literal, name: "players", children: []commandBranch{{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}}}},
			}},
		}},
		{flags: cmdNodeLiteral, name: "get", children: []commandBranch{
			{flags: cmdNodeArgument | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
				{flags: literal, name: "value"}, {flags: literal, name: "max"}, {flags: literal, name: "visible"}, {flags: literal, name: "players"},
			}},
		}},
	}
}
