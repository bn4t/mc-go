package server

func dataObjectCommandBranches(name string, flags byte, children ...commandBranch) []commandBranch {
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "entity", children: []commandBranch{
			{flags: flags, name: name, parser: "minecraft:entity", properties: []byte{1}, children: children},
		}},
		{flags: cmdNodeLiteral, name: "block", children: []commandBranch{
			{flags: flags, name: name + "Pos", parser: "minecraft:block_pos", children: children},
		}},
		{flags: cmdNodeLiteral, name: "storage", children: []commandBranch{
			{flags: flags | cmdNodeSuggestions, name: name, parser: "minecraft:resource_location", children: children},
		}},
	}
}

func dataCommandBranches() []commandBranch {
	const executable = cmdNodeArgument | cmdNodeExecutable
	path := commandBranch{flags: executable, name: "path", parser: "minecraft:nbt_path"}
	queryPath := path
	queryPath.children = []commandBranch{{flags: executable, name: "scale", parser: "brigadier:double", properties: []byte{0}}}
	sourcePath := commandBranch{flags: executable, name: "sourcePath", parser: "minecraft:nbt_path"}
	stringPath := sourcePath
	stringPath.children = []commandBranch{{flags: executable, name: "start", parser: "brigadier:integer", properties: []byte{0}, children: []commandBranch{
		{flags: executable, name: "end", parser: "brigadier:integer", properties: []byte{0}},
	}}}
	sources := []commandBranch{
		{flags: cmdNodeLiteral, name: "from", children: dataObjectCommandBranches("source", executable, sourcePath)},
		{flags: cmdNodeLiteral, name: "string", children: dataObjectCommandBranches("source", executable, stringPath)},
		{flags: cmdNodeLiteral, name: "value", children: []commandBranch{{flags: executable, name: "value", parser: "minecraft:nbt_tag"}}},
	}
	modifiers := []commandBranch{{flags: cmdNodeLiteral, name: "insert", children: []commandBranch{
		{flags: cmdNodeArgument, name: "index", parser: "brigadier:integer", properties: []byte{0}, children: sources},
	}}}
	for _, name := range []string{"prepend", "append", "set", "merge"} {
		modifiers = append(modifiers, commandBranch{flags: cmdNodeLiteral, name: name, children: sources})
	}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "merge", children: dataObjectCommandBranches("target", cmdNodeArgument,
			commandBranch{flags: executable, name: "nbt", parser: "minecraft:nbt_compound_tag"})},
		{flags: cmdNodeLiteral, name: "get", children: dataObjectCommandBranches("target", executable, queryPath)},
		{flags: cmdNodeLiteral, name: "remove", children: dataObjectCommandBranches("target", cmdNodeArgument, path)},
		{flags: cmdNodeLiteral, name: "modify", children: dataObjectCommandBranches("target", cmdNodeArgument,
			commandBranch{flags: cmdNodeArgument, name: "targetPath", parser: "minecraft:nbt_path", children: modifiers})},
	}
}
