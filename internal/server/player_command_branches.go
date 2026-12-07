package server

type commandRootEncoding struct {
	flags    byte
	children []int32
}

func knownCommandBranches(name string, level int) (byte, []commandBranch) {
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	switch name {
	case "time":
		return cmdNodeLiteral | cmdNodeRestricted, timeCommandBranches(true)
	case "help":
		return literal, []commandBranch{
			{flags: arg, name: "command", parser: "brigadier:string", properties: []byte{2}},
		}
	case "list":
		return literal, []commandBranch{{flags: literal, name: "uuids"}}
	case "random":
		return cmdNodeLiteral, randomCommandBranches(level)
	case "trigger":
		value := []commandBranch{{flags: arg, name: "value", parser: "brigadier:integer", properties: []byte{0}}}
		return cmdNodeLiteral, []commandBranch{
			{flags: arg | cmdNodeSuggestions, name: "objective", parser: "minecraft:objective",
				children: []commandBranch{
					{flags: cmdNodeLiteral, name: "add", children: value},
					{flags: cmdNodeLiteral, name: "set", children: value},
				}},
		}
	}
	return operatorCommandBranches(name)
}
