package server

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// registerUtilCommands wires the utility command surface measured
// against the real server: /difficulty, /seed, /list, the
// /whitelist + /banlist + /setidletimeout admin trio, and the
// /say + /me + /msg chat family.
func (s *Server) registerUtilCommands() {
	s.registerComponentCommand("difficulty", func(player string, args []string) reply {
		return s.runDifficulty(args)
	})
	s.registerComponentCommand("seed", func(player string, args []string) reply {
		return s.runSeed(args)
	})
	s.registerComponentCommand("list", func(player string, args []string) reply {
		return s.runList(args)
	})
	s.registerComponentCommand("whitelist", func(player string, args []string) reply {
		return s.runWhitelist(player, args)
	})
	s.registerComponentCommand("banlist", func(player string, args []string) reply {
		return s.runBanlist(args)
	})
	s.registerComponentCommand("setidletimeout", func(player string, args []string) reply {
		return s.runSetIdleTimeout(args)
	})
	s.registerComponentCommand("say", func(player string, args []string) reply {
		return s.runSay(player, args)
	})
	s.registerComponentCommand("me", func(player string, args []string) reply {
		return s.runMe(player, args)
	})
	for _, name := range []string{"msg", "tell", "w"} {
		s.registerComponentCommand(name, func(player string, args []string) reply {
			return s.runMsg(player, args)
		})
	}
	// experience is xp's long name; they are the same node.
	s.registerComponentCommand("experience", func(player string, args []string) reply {
		return s.runXp(player, args)
	})
}

// runDifficulty implements /difficulty: bare queries the current
// level, a name switches it and fans Change Difficulty out, anything
// else is the unknown-argument error at the bad token.
func (s *Server) runDifficulty(args []string) reply {
	if len(args) == 0 {
		s.rulesMu.Lock()
		name := difficultyName(s.difficulty)
		s.rulesMu.Unlock()
		return componentReply(translatable("commands.difficulty.query", translatable("options.difficulty."+name)))
	}
	var d byte
	switch args[0] {
	case "peaceful":
		d = 0
	case "easy":
		d = 1
	case "normal":
		d = 2
	case "hard":
		d = 3
	default:
		return errToken("command.unknown.argument", 1)
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	// setDifficulty throws ERROR_ALREADY_SAME_DIFFICULTY when the
	// world's level data already holds the requested value.
	s.rulesMu.Lock()
	same := s.difficulty == d
	s.rulesMu.Unlock()
	if same {
		return componentReply(commandError("commands.difficulty.failure",
			translatable("options.difficulty."+args[0])))
	}
	s.setDifficulty(d)
	return opsEchoReply(translatable("commands.difficulty.success", translatable("options.difficulty."+args[0])))
}

// worldSeed is the configured or restored generator seed, including zero.
func (s *Server) worldSeed() int64 { return s.WorldSeed }

// runSeed implements /seed: the world seed as a green bracketed
// component that copies itself on click, wrapped in
// chat.square_brackets.
func (s *Server) runSeed(args []string) reply {
	if len(args) > 0 {
		return errToken("command.unknown.argument", 1)
	}
	seed := strconv.FormatInt(s.worldSeed(), 10)
	inner := component{
		text:      seed,
		copyTo:    seed,
		insertion: seed,
		color:     "green",
		hover: map[string]any{
			"action": "show_text",
			"value":  component{translate: "chat.copy.click"}.nested(),
		},
	}
	return componentReply(translatable("commands.seed.success", translatable("chat.square_brackets", inner)))
}

// runList implements /list: players.joined names, or
// commands.list.nameAndId pairs under `list uuids`.
func (s *Server) runList(args []string) reply {
	uuids := false
	if len(args) > 0 {
		if args[0] != "uuids" {
			return errToken("command.unknown.argument", 1)
		}
		uuids = true
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	var sess []*Session
	s.sessions.Range(func(_, v any) bool {
		se := v.(*Session)
		if se.state.Load() != StatePlay || se.getName() == "" {
			return true
		}
		sess = append(sess, se)
		return true
	})
	sort.Slice(sess, func(i, j int) bool { return sess[i].getName() < sess[j].getName() })
	var names []component
	for _, se := range sess {
		if uuids {
			u := se.getUUID()
			names = append(names, translatable("commands.list.nameAndId",
				se.getName(),
				fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])))
		} else {
			names = append(names, playerChatName(se))
		}
	}
	var list component
	switch len(names) {
	case 0:
		list = component{text: ""}
	case 1:
		list = names[0]
	default:
		extra := make([]component, 0, 2*len(names)-1)
		for i, n := range names {
			if i > 0 {
				extra = append(extra, component{text: ", "})
			}
			extra = append(extra, n)
		}
		list = component{text: "", extra: extra}
	}
	return componentReply(translatable("commands.list.players",
		int32(len(sess)), int32(s.MaxPlayers), list))
}

// runWhitelist implements /whitelist on|off|add <name>|remove <name>|
// list|reload. on/off and the name ops each have their own
// already/failed keys; none of them broadcast to the other operators.
func (s *Server) runWhitelist(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	switch args[0] {
	case "on", "off":
		if len(args) > 1 {
			return errToken("command.unknown.argument", 2)
		}
		on := args[0] == "on"
		if !s.setWhitelistEnabled(on) {
			if on {
				return componentReply(commandError("commands.whitelist.alreadyOn"))
			}
			return componentReply(commandError("commands.whitelist.alreadyOff"))
		}
		if on {
			return s.enforceActiveWhitelistOwned(player, opsEchoReply(translatable("commands.whitelist.enabled")))
		}
		return opsEchoReply(translatable("commands.whitelist.disabled"))
	case "list":
		s.banMu.Lock()
		rows := append([]adminWLEntry(nil), s.whitelistList...)
		s.banMu.Unlock()
		if len(rows) == 0 {
			return componentReply(translatable("commands.whitelist.none"))
		}
		adminFilesOrder(rows, func(row adminWLEntry) string { return row.UUID })
		names := make([]string, 0, len(rows))
		seen := make(map[string]bool, len(rows))
		for _, row := range rows {
			if !seen[row.Name] {
				names = append(names, row.Name)
				seen[row.Name] = true
			}
		}
		// The names arg rides the with list as a compound so the int
		// count serializes as the {"":n} form vanilla's NBT codec
		// produces for mixed lists.
		return componentReply(translatable("commands.whitelist.list",
			int32(len(names)), nestedCompound{key: "", value: strings.Join(names, ", ")}))
	case "add", "remove":
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 2)
		}
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		if args[0] == "add" {
			issuer := s.findSessionByName(player)
			if player != rconCommandActor && issuer != nil && issuer.ver.Protocol == 776 &&
				issuer.state.Load() == StatePlay && issuer.active.Load() {
				switch {
				case args[1] == "@s":
					return errTokenEnd("argument.player.entities", 2)
				case args[1] == "@a" || strings.HasPrefix(args[1], "@a["):
					return s.whitelistAddSelectedProfiles(issuer, args[1])
				}
			}
			profile, resolved := s.resolveOfflineAdminProfile(issuer, args[1])
			if !resolved {
				profile = offlineAdminProfile(s.opName(args[1]))
			}
			s.banMu.Lock()
			has := s.whitelisted[profile.Name]
			if resolved {
				_, has = s.whitelistedUUIDs[profile.UUID]
			}
			if !has {
				s.whitelistAdd(profile)
			}
			s.banMu.Unlock()
			if has {
				return componentReply(commandError("commands.whitelist.add.failed"))
			}
			return opsEchoReply(translatable("commands.whitelist.add.success", profile.Name))
		}
		profile, resolved := s.resolveOfflineAdminProfile(s.findSessionByName(player), args[1])
		if !resolved {
			profile = adminProfile{Name: s.opName(args[1])}
		}
		s.banMu.Lock()
		removed := s.whitelistRemove(profile)
		s.banMu.Unlock()
		if !removed {
			return componentReply(commandError("commands.whitelist.remove.failed"))
		}
		return s.enforceActiveWhitelistOwned(player, opsEchoReply(translatable("commands.whitelist.remove.success", profile.Name)))
	case "reload":
		if len(args) > 1 {
			return errToken("command.unknown.argument", 2)
		}
		s.reloadWhitelist()
		return s.enforceActiveWhitelistOwned(player, opsEchoReply(translatable("commands.whitelist.reloaded")))
	default:
		return errToken("command.unknown.argument", 1)
	}
}

func (s *Server) whitelistAddSelectedProfiles(issuer *Session, target string) reply {
	spec, parseErr := parseSelector(target, 2)
	if parseErr != nil {
		return *parseErr
	}
	matches, selectionErr := s.matchDataEntities(issuer, spec, false, nil, true)
	if selectionErr != nil {
		return *selectionErr
	}
	if len(matches) == 0 {
		return componentReply(commandError("argument.entity.notfound.player"))
	}

	added := make([]adminProfile, 0, len(matches))
	s.banMu.Lock()
	for _, match := range matches {
		identity := match.sess.playerRecord.profile()
		uuid := DashUUID(identity.UUID)
		if _, exists := s.whitelistedUUIDs[uuid]; !exists {
			added = append(added, adminProfile{UUID: uuid, Name: identity.Name})
		}
	}
	if len(added) != 0 {
		s.whitelistAdd(added...)
	}
	s.banMu.Unlock()
	if len(added) == 0 {
		return componentReply(commandError("commands.whitelist.add.failed"))
	}
	responses := make([]component, len(added))
	for i, profile := range added {
		responses[i] = translatable("commands.whitelist.add.success", profile.Name)
	}
	return opsEchoReplyWith(responses[0], responses[1:]...)
}

// runBanlist snapshots the current ban rows without pruning them.
func (s *Server) runBanlist(args []string) reply {
	var filter string
	if len(args) > 0 {
		filter = args[0]
		switch filter {
		case "ips", "players":
		default:
			return errToken("command.unknown.argument", 1)
		}
		if len(args) > 1 {
			return errToken("command.unknown.argument", 2)
		}
	}

	var profiles []adminBanEntry
	var addresses []adminIPBanEntry
	s.banMu.Lock()
	if filter != "ips" {
		profiles = append(profiles, s.bansList...)
	}
	if filter != "players" {
		addresses = append(addresses, s.ipBansList...)
	}
	s.banMu.Unlock()

	count := len(profiles) + len(addresses)
	if count == 0 {
		r := componentReply(translatable("commands.banlist.none"))
		r.hasResult = true
		return r
	}
	adminFilesOrder(profiles, func(entry adminBanEntry) string { return entry.UUID })
	adminFilesOrder(addresses, func(entry adminIPBanEntry) string { return entry.IP })
	entries := make([]component, 0, count)
	for _, entry := range profiles {
		entries = append(entries, banlistEntry(entry.Name, entry.Source, entry.Reason))
	}
	for _, entry := range addresses {
		entries = append(entries, banlistEntry(entry.IP, entry.Source, entry.Reason))
	}
	r := componentReplyWith(translatable("commands.banlist.list", count), entries...)
	r.result, r.hasResult = count, true
	return r
}

func banlistEntry(subject, source string, reason *string) component {
	if reason == nil {
		return translatable("commands.banlist.entry", subject, source, translatable(defaultProfileBanTranslation))
	}
	return translatable("commands.banlist.entry", subject, source, *reason)
}

// runSetIdleTimeout implements /setidletimeout <minutes>.
func (s *Server) runSetIdleTimeout(args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	n, err := strconv.ParseInt(args[0], 10, 32)
	if err != nil {
		return errToken("parsing.int.expected", 1)
	}
	if n < 0 {
		return errToken("argument.integer.low", 1, int32(0), int32(n))
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	s.setPlayerIdleTimeout(int32(n))
	if n == 0 {
		return opsEchoReply(translatable("commands.setidletimeout.success.disabled"))
	}
	return opsEchoReply(translatable("commands.setidletimeout.success", int32(n)))
}

// runSay implements /say <message> — the say_command disguised chat
// broadcast, silent to the command system.
func (s *Server) runSay(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	name := s.commandDisplayName(player)
	s.broadcastDisguisedChat("say_command", name, s.messageText(player, strings.Join(args, " ")))
	return reply{outcome: commandSucceeded}
}

// runMe implements /me <action> — the emote_command disguised chat
// broadcast.
func (s *Server) runMe(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	name := s.commandDisplayName(player)
	s.broadcastDisguisedChat("emote_command", name, s.messageText(player, strings.Join(args, " ")))
	return reply{outcome: commandSucceeded}
}

// runMsg implements /msg|/tell|/w <targets> <message>: player-only
// targeting, incoming/outgoing disguised chat to each side.
func (s *Server) runMsg(player string, args []string) reply {
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args))
	}
	targets, r := s.privateMessageTargets(player, args[0])
	if r != nil {
		return *r
	}
	sender := s.findSessionByName(player)
	name := s.commandDisplayName(player)
	content := s.messageText(player, strings.Join(args[1:], " "))
	incoming, outgoing := privateChatTypes()
	for _, target := range targets {
		if sender != nil && outgoing >= 0 {
			tName := playerChatName(target)
			sendDisguisedChat(sender, outgoing, name, content, &tName)
		}
		if incoming >= 0 {
			sendDisguisedChat(target, incoming, name, content, nil)
		}
	}
	return reply{outcome: commandSucceeded}
}

func privateChatTypes() (incoming, outgoing int32) {
	return registryEntryID("minecraft:chat_type", "minecraft:msg_command_incoming"),
		registryEntryID("minecraft:chat_type", "minecraft:msg_command_outgoing")
}

func (s *Server) privateMessageTargets(sender, target string) ([]*Session, *reply) {
	if strings.HasPrefix(target, "@") {
		if s.permissionLevel(sender) < 2 {
			r := errToken("argument.entity.selector.not_allowed", 1)
			return nil, &r
		}
		return s.playerTargets(sender, []string{target}, 1)
	}
	// A quoted token is a name, even if the name begins with @.
	name := unquote(target)
	for _, player := range s.playSessionsOrdered() {
		if !player.gone() && strings.EqualFold(player.getName(), name) {
			return []*Session{player}, nil
		}
	}
	r := componentReply(commandError("argument.entity.notfound.player"))
	return nil, &r
}
