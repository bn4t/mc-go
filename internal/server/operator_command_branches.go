package server

import "mc-go/internal/protocol"

func operatorCommandBranches(name string) (byte, []commandBranch) {
	restricted := byte(cmdNodeLiteral | cmdNodeRestricted)
	literal := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	switch name {
	case "clone", "fill", "fillbiome", "forceload":
		return restricted, blockRegionCommandBranches(name)
	case "damage", "debug", "fetchprofile", "return", "ride", "spreadplayers", "stopwatch", "tellraw", "waypoint":
		return restricted, utilityCommandBranches(name)
	case "test":
		return restricted, testCommandBranches()
	case "version":
		return restricted | cmdNodeExecutable, nil
	case "data":
		return restricted, dataCommandBranches()
	case "execute":
		return restricted, executeCommandBranches()
	case "item":
		return restricted, itemCommandBranches()
	case "loot":
		return restricted, lootCommandBranches()
	case "place":
		return restricted, placeCommandBranches()
	case "datapack", "function", "particle", "rotate", "schedule":
		return restricted, functionAndEffectCommandBranches(name)
	case "reload":
		return restricted | cmdNodeExecutable, nil
	case "advancement":
		return restricted, advancementCommandBranches()
	case "attribute":
		return restricted, attributeCommandBranches()
	case "ban", "ban-ip", "banlist", "deop", "jfr", "kick", "op", "pardon", "pardon-ip", "perf",
		"save-all", "save-off", "save-on", "setidletimeout", "stop", "whitelist":
		return administrationCommandBranches(name)
	case "bossbar":
		return restricted, bossbarCommandBranches()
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
	case "effect":
		return restricted, effectCommandBranches()
	case "enchant":
		var registry protocol.Buffer
		registry.String("minecraft:enchantment")
		return restricted, []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{
				{flags: arg, name: "enchantment", parser: "minecraft:resource", properties: registry.Bytes(), children: []commandBranch{
					integerArgumentWithMinimum("level", 0),
				}},
			}},
		}
	case "clear":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
				{flags: arg, name: "item", parser: "minecraft:item_predicate", children: []commandBranch{
					integerArgumentWithMinimum("maxCount", 0),
				}},
			}},
		}
	case "dialog":
		return restricted, []commandBranch{
			{flags: cmdNodeLiteral, name: "show", children: []commandBranch{
				{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2},
					children: []commandBranch{{flags: arg, name: "dialog", parser: "minecraft:dialog"}}},
			}},
			{flags: cmdNodeLiteral, name: "clear", children: []commandBranch{
				{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}},
			}},
		}
	case "experience":
		return restricted, experienceCommandBranches()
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
	case "playsound":
		return restricted, playSoundCommandBranches()
	case "recipe":
		var registry protocol.Buffer
		registry.String("minecraft:recipe")
		targets := []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
				{flags: arg, name: "recipe", parser: "minecraft:resource_key", properties: registry.Bytes()},
				{flags: literal, name: "*"},
			}},
		}
		return restricted, []commandBranch{
			{flags: cmdNodeLiteral, name: "give", children: targets},
			{flags: cmdNodeLiteral, name: "take", children: targets},
		}
	case "scoreboard":
		return restricted, []commandBranch{
			{flags: cmdNodeLiteral, name: "objectives", children: scoreboardObjectiveBranches()},
			{flags: cmdNodeLiteral, name: "players", children: scoreboardPlayerBranches()},
		}
	case "seed":
		return restricted | cmdNodeExecutable, nil
	case "spectate":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: arg, name: "target", parser: "minecraft:entity", properties: []byte{1}, children: []commandBranch{
				{flags: arg, name: "player", parser: "minecraft:entity", properties: []byte{3}},
			}},
		}
	case "stopsound":
		return restricted, stopSoundCommandBranches()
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
	case "team":
		return restricted, teamCommandBranches()
	case "tag":
		return restricted, []commandBranch{
			{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{
				{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
					{flags: arg, name: "name", parser: "brigadier:string", properties: []byte{0}},
				}},
				{flags: cmdNodeLiteral, name: "remove", children: []commandBranch{
					{flags: arg | cmdNodeSuggestions, name: "name", parser: "brigadier:string", properties: []byte{0}},
				}},
				{flags: literal, name: "list"},
			}},
		}
	case "swing":
		return restricted | cmdNodeExecutable, []commandBranch{
			{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{0}, children: []commandBranch{
				{flags: literal, name: "mainhand"}, {flags: literal, name: "offhand"},
			}},
		}
	case "transfer":
		var ports protocol.Buffer
		ports.Byte(3)
		ports.Int(1)
		ports.Int(65535)
		return restricted, []commandBranch{
			{flags: arg, name: "hostname", parser: "brigadier:string", properties: []byte{1}, children: []commandBranch{
				{flags: arg, name: "port", parser: "brigadier:integer", properties: ports.Bytes(), children: []commandBranch{
					{flags: arg, name: "players", parser: "minecraft:entity", properties: []byte{2}},
				}},
			}},
		}
	}
	return worldCommandBranches(name)
}

func experienceCommandBranches() []commandBranch {
	units := []commandBranch{
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "points"},
		{flags: cmdNodeLiteral | cmdNodeExecutable, name: "levels"},
	}
	add := commandBranch{flags: cmdNodeArgument | cmdNodeExecutable, name: "amount",
		parser: "brigadier:integer", properties: []byte{0}, children: units}
	set := integerArgumentWithMinimum("amount", 0)
	set.children = units
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
			{flags: cmdNodeArgument, name: "target", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{add}},
		}},
		{flags: cmdNodeLiteral, name: "set", children: []commandBranch{
			{flags: cmdNodeArgument, name: "target", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{set}},
		}},
		{flags: cmdNodeLiteral, name: "query", children: []commandBranch{
			{flags: cmdNodeArgument, name: "target", parser: "minecraft:entity", properties: []byte{3}, children: units},
		}},
	}
}

var commandSoundSources = []string{"master", "music", "record", "weather", "block", "hostile", "neutral", "player", "ambient", "voice", "ui"}

func playSoundCommandBranches() []commandBranch {
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	var volume, pitch, minimumVolume protocol.Buffer
	volume.Byte(1)
	volume.Float(0)
	pitch.Byte(3)
	pitch.Float(0)
	pitch.Float(2)
	minimumVolume.Byte(3)
	minimumVolume.Float(0)
	minimumVolume.Float(1)
	targets := []commandBranch{
		{flags: arg, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{
			{flags: arg, name: "pos", parser: "minecraft:vec3", children: []commandBranch{
				{flags: arg, name: "volume", parser: "brigadier:float", properties: volume.Bytes(), children: []commandBranch{
					{flags: arg, name: "pitch", parser: "brigadier:float", properties: pitch.Bytes(), children: []commandBranch{
						{flags: arg, name: "minVolume", parser: "brigadier:float", properties: minimumVolume.Bytes()},
					}},
				}},
			}},
		}},
	}
	sources := make([]commandBranch, 0, len(commandSoundSources))
	for _, name := range commandSoundSources {
		sources = append(sources, commandBranch{flags: cmdNodeLiteral | cmdNodeExecutable, name: name, children: targets})
	}
	return []commandBranch{{flags: arg | cmdNodeSuggestions, name: "sound", parser: "minecraft:resource_location",
		suggestion: "minecraft:available_sounds", children: sources}}
}

func stopSoundCommandBranches() []commandBranch {
	sound := []commandBranch{
		{flags: cmdNodeArgument | cmdNodeExecutable | cmdNodeSuggestions, name: "sound",
			parser: "minecraft:resource_location", suggestion: "minecraft:available_sounds"},
	}
	sources := []commandBranch{{flags: cmdNodeLiteral, name: "*", children: sound}}
	for _, name := range commandSoundSources {
		sources = append(sources, commandBranch{flags: cmdNodeLiteral | cmdNodeExecutable, name: name, children: sound})
	}
	return []commandBranch{
		{flags: cmdNodeArgument | cmdNodeExecutable, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: sources},
	}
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
