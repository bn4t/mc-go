package server

func scoreboardObjectiveBranches() []commandBranch {
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	displayName := []commandBranch{{flags: arg, name: "displayName", parser: "minecraft:component"}}
	return []commandBranch{
		{flags: literal, name: "list"},
		{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
			{flags: cmdNodeArgument, name: "objective", parser: "brigadier:string", properties: []byte{0}, children: []commandBranch{
				{flags: arg, name: "criteria", parser: "minecraft:objective_criteria", children: displayName},
			}},
		}},
		{flags: cmdNodeLiteral, name: "modify", children: []commandBranch{
			{flags: cmdNodeArgument, name: "objective", parser: "minecraft:objective", children: []commandBranch{
				{flags: cmdNodeLiteral, name: "displayname", children: displayName},
				{flags: cmdNodeLiteral, name: "rendertype", children: []commandBranch{
					{flags: literal, name: "integer"}, {flags: literal, name: "hearts"},
				}},
				{flags: cmdNodeLiteral, name: "displayautoupdate", children: []commandBranch{
					{flags: arg, name: "value", parser: "brigadier:bool"},
				}},
				{flags: literal, name: "numberformat", children: scoreNumberFormatBranches()},
			}},
		}},
		{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{
			{flags: arg, name: "objective", parser: "minecraft:objective"},
		}},
		{flags: cmdNodeLiteral, name: "setdisplay", children: []commandBranch{
			{flags: arg, name: "slot", parser: "minecraft:scoreboard_slot", children: []commandBranch{
				{flags: arg, name: "objective", parser: "minecraft:objective"},
			}},
		}},
	}
}

func scoreboardPlayerBranches() []commandBranch {
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	objective := commandBranch{flags: arg, name: "objective", parser: "minecraft:objective"}
	withScore := func(score commandBranch) []commandBranch {
		return []commandBranch{scoreHolderArgument(cmdNodeArgument, "targets", 1,
			commandBranch{flags: cmdNodeArgument, name: "objective", parser: "minecraft:objective", children: []commandBranch{score}})}
	}
	enable := objective
	enable.flags |= cmdNodeSuggestions
	displayName := objective
	displayName.children = []commandBranch{{flags: arg, name: "name", parser: "minecraft:component"}}
	numberFormat := objective
	numberFormat.children = scoreNumberFormatBranches()
	return []commandBranch{
		{flags: literal, name: "list", children: []commandBranch{scoreHolderArgument(arg, "target", 0)}},
		{flags: cmdNodeLiteral, name: "set", children: withScore(commandBranch{
			flags: arg, name: "score", parser: "brigadier:integer", properties: []byte{0},
		})},
		{flags: cmdNodeLiteral, name: "get", children: []commandBranch{
			scoreHolderArgument(cmdNodeArgument, "target", 0, objective),
		}},
		{flags: cmdNodeLiteral, name: "add", children: withScore(integerArgumentWithMinimum("score", 0))},
		{flags: cmdNodeLiteral, name: "remove", children: withScore(integerArgumentWithMinimum("score", 0))},
		{flags: cmdNodeLiteral, name: "reset", children: []commandBranch{scoreHolderArgument(arg, "targets", 1, objective)}},
		{flags: cmdNodeLiteral, name: "enable", children: []commandBranch{
			scoreHolderArgument(cmdNodeArgument, "targets", 1, enable),
		}},
		{flags: cmdNodeLiteral, name: "display", children: []commandBranch{
			{flags: cmdNodeLiteral, name: "name", children: []commandBranch{
				scoreHolderArgument(cmdNodeArgument, "targets", 1, displayName),
			}},
			{flags: cmdNodeLiteral, name: "numberformat", children: []commandBranch{
				scoreHolderArgument(cmdNodeArgument, "targets", 1, numberFormat),
			}},
		}},
		{flags: cmdNodeLiteral, name: "operation", children: []commandBranch{
			scoreHolderArgument(cmdNodeArgument, "targets", 1, commandBranch{
				flags: cmdNodeArgument, name: "targetObjective", parser: "minecraft:objective", children: []commandBranch{
					{flags: cmdNodeArgument, name: "operation", parser: "minecraft:operation", children: []commandBranch{
						scoreHolderArgument(cmdNodeArgument, "source", 1,
							commandBranch{flags: arg, name: "sourceObjective", parser: "minecraft:objective"}),
					}},
				},
			}),
		}},
	}
}

func scoreNumberFormatBranches() []commandBranch {
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	return []commandBranch{
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "blank"},
		{flags: cmdNodeLiteral, name: "fixed", children: []commandBranch{
			{flags: arg, name: "contents", parser: "minecraft:component"},
		}},
		{flags: cmdNodeLiteral, name: "styled", children: []commandBranch{
			{flags: arg, name: "style", parser: "minecraft:style"},
		}},
	}
}

func scoreHolderArgument(flags byte, name string, selector byte, children ...commandBranch) commandBranch {
	return commandBranch{flags: flags | cmdNodeSuggestions, name: name, parser: "minecraft:score_holder",
		properties: []byte{selector}, children: children}
}

func teamCommandBranches() []commandBranch {
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	team := commandBranch{flags: arg, name: "team", parser: "minecraft:team"}
	join := team
	join.children = []commandBranch{scoreHolderArgument(arg, "members", 1)}
	return []commandBranch{
		{flags: literal, name: "list", children: []commandBranch{team}},
		{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
			{flags: arg, name: "team", parser: "brigadier:string", properties: []byte{0}, children: []commandBranch{
				{flags: arg, name: "displayName", parser: "minecraft:component"},
			}},
		}},
		{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{team}},
		{flags: cmdNodeLiteral, name: "empty", children: []commandBranch{team}},
		{flags: cmdNodeLiteral, name: "join", children: []commandBranch{join}},
		{flags: cmdNodeLiteral, name: "leave", children: []commandBranch{scoreHolderArgument(arg, "members", 1)}},
		{flags: cmdNodeLiteral, name: "modify", children: []commandBranch{
			{flags: cmdNodeArgument, name: "team", parser: "minecraft:team", children: teamModificationBranches()},
		}},
	}
}

func teamModificationBranches() []commandBranch {
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	visibility := []commandBranch{
		{flags: literal, name: "never"}, {flags: literal, name: "hideForOtherTeams"},
		{flags: literal, name: "hideForOwnTeam"}, {flags: literal, name: "always"},
	}
	allowed := []commandBranch{{flags: arg, name: "allowed", parser: "brigadier:bool"}}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "displayName", children: []commandBranch{
			{flags: arg, name: "displayName", parser: "minecraft:component"},
		}},
		{flags: cmdNodeLiteral, name: "color", children: []commandBranch{
			{flags: literal, name: "reset"}, {flags: arg, name: "value", parser: "minecraft:team_color"},
		}},
		{flags: cmdNodeLiteral, name: "friendlyFire", children: allowed},
		{flags: cmdNodeLiteral, name: "seeFriendlyInvisibles", children: allowed},
		{flags: cmdNodeLiteral, name: "nametagVisibility", children: visibility},
		{flags: cmdNodeLiteral, name: "deathMessageVisibility", children: visibility},
		{flags: cmdNodeLiteral, name: "collisionRule", children: []commandBranch{
			{flags: literal, name: "never"}, {flags: literal, name: "pushOwnTeam"},
			{flags: literal, name: "pushOtherTeams"}, {flags: literal, name: "always"},
		}},
		{flags: cmdNodeLiteral, name: "prefix", children: []commandBranch{
			{flags: arg, name: "prefix", parser: "minecraft:component"},
		}},
		{flags: cmdNodeLiteral, name: "suffix", children: []commandBranch{
			{flags: arg, name: "suffix", parser: "minecraft:component"},
		}},
	}
}
