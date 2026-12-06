package server

func administrationCommandBranches(name string) (byte, []commandBranch) {
	const restricted = cmdNodeLiteral | cmdNodeRestricted
	const literal = cmdNodeLiteral | cmdNodeExecutable
	const arg = cmdNodeArgument | cmdNodeExecutable
	profiles := commandBranch{flags: arg | cmdNodeSuggestions, name: "targets", parser: "minecraft:game_profile"}
	reason := []commandBranch{{flags: arg, name: "reason", parser: "minecraft:message"}}
	switch name {
	case "ban":
		return restricted, []commandBranch{{flags: arg, name: "targets", parser: "minecraft:game_profile", children: reason}}
	case "ban-ip":
		return restricted, []commandBranch{{flags: arg, name: "target", parser: "brigadier:string", properties: []byte{0}, children: reason}}
	case "banlist":
		return restricted | cmdNodeExecutable, []commandBranch{{flags: literal, name: "ips"}, {flags: literal, name: "players"}}
	case "deop", "op", "pardon":
		return restricted, []commandBranch{profiles}
	case "jfr", "perf":
		return restricted, []commandBranch{{flags: literal, name: "start"}, {flags: literal, name: "stop"}}
	case "kick":
		return restricted, []commandBranch{{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: reason}}
	case "pardon-ip":
		return restricted, []commandBranch{
			{flags: arg | cmdNodeSuggestions, name: "target", parser: "brigadier:string", properties: []byte{0}},
		}
	case "save-all":
		return restricted | cmdNodeExecutable, []commandBranch{{flags: literal, name: "flush"}}
	case "save-off", "save-on", "stop":
		return restricted | cmdNodeExecutable, nil
	case "setidletimeout":
		return restricted, []commandBranch{integerArgumentWithMinimum("minutes", 0)}
	case "whitelist":
		return restricted, []commandBranch{
			{flags: literal, name: "on"}, {flags: literal, name: "off"}, {flags: literal, name: "list"},
			{flags: cmdNodeLiteral, name: "add", children: []commandBranch{profiles}},
			{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{profiles}},
			{flags: literal, name: "reload"},
		}
	}
	return 0, nil
}
