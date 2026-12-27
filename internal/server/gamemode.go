package server

var gameModeNames = [...]string{
	GameModeSurvival:  "survival",
	GameModeCreative:  "creative",
	GameModeAdventure: "adventure",
	GameModeSpectator: "spectator",
}

// Game mode names are exact and case sensitive.
func parseGameMode(tok string) (byte, bool) {
	for mode, name := range gameModeNames {
		if tok == name {
			return byte(mode), true
		}
	}
	return 0, false
}

// applyGameModeFlight updates flight when a server chooses the player's mode.
// Creative preserves ordinary flight and clears the forced spectator flight.
func (sess *Session) applyGameModeFlight(previous, mode byte) {
	switch mode {
	case GameModeSpectator:
		sess.flying = true
	case GameModeSurvival, GameModeAdventure:
		sess.flying = false
	case GameModeCreative:
		if previous == GameModeSpectator {
			sess.flying = false
		}
	}
}

// changePlayerGameModeOwned applies a server-driven mode change and publishes
// the player's new abilities and roster entry before its mode event.
func (s *Server) changePlayerGameModeOwned(sess *Session, mode byte) bool {
	old := sess.mode()
	if old == mode {
		return false
	}
	sess.setMode(mode)
	if mode == GameModeSpectator && sess.sleeping.Load() {
		// The count changes with eligibility. The next player update
		// wakes the sleeper after the mode packet and command reply.
		s.announceSleepChange(sess)
	}
	sess.applyGameModeFlight(old, mode)
	_ = s.sendAbilities(sess)
	s.broadcastPlayerInfoGamemode(sess)
	_ = s.sendGameEvent(sess, 3, float32(mode))
	_ = s.sendAbilities(sess)
	if old == GameModeSpectator {
		s.resetSpectatorCameraOwned(sess)
	}
	if old == GameModeCreative || mode == GameModeCreative {
		if e, ok := s.entities.GetPtr(sess.entityID.Load()); ok && sess.ver.Protocol == ProtocolVersion {
			// Publish both reach entries with the next tracked metadata
			// changes. Use the final mode and preserve any custom base.
			sess.respawnReachPending = false
			e.markAttrDirty("block_interaction_range")
			e.markAttrDirty("entity_interaction_range")
		} else {
			_ = sess.writeAttributes776(updateAttributesMode(sess.entityID.Load(), mode))
		}
	}
	return true
}

// runGamemode implements /gamemode, measured against vanilla 26.2. A
// mode change sends the target GameEvent reason 3 with the mode, a
// commands.gamemode.success.self chat to the issuer (or
// .success.other naming the target), gameMode.changed to a remote
// target plus a gray-italic chat.type.admin broadcast to the other
// operators (which also fires on self switches), refreshed abilities,
// reach updates to the player and current trackers on Creative transitions,
// and a gamemode-only Player Info Update to every player,
// target included. Repeating the current mode is silent. A missing or
// unknown mode, unknown target or trailing argument is rejected.
func (s *Server) runGamemode(player string, args []string) reply {
	sender := s.findSessionByName(player)
	source := s.commandFrame(player)
	if sender == nil && source == nil || s.permissionLevel(player) < 2 {
		// Hidden command, exactly as an unknown one reads.
		return reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 1)
	}
	mode, ok := parseGameMode(args[0])
	if !ok {
		// Vanilla reads the token and rejects the value, so the
		// cursor stops at the end of the token rather than its start.
		return errTokenEnd("argument.gamemode.invalid", 1, args[0])
	}
	if len(args) > 2 {
		return errToken("command.unknown.argument", 3)
	}
	self := sender
	if source != nil && source.executor != nil {
		self = source.executor.sess
	}
	var targets []*Session
	if len(args) == 1 {
		if self == nil {
			return componentReply(commandError("permissions.requires.player"))
		}
		targets = []*Session{self}
	} else {
		var failure *reply
		targets, failure = s.gamemodeTargets(sender, args[1])
		if failure != nil {
			return *failure
		}
	}

	modeName := translatable("gameMode." + args[0])
	messages := make([]component, 0, len(targets))
	for _, target := range targets {
		if !s.changePlayerGameModeOwned(target, mode) {
			continue
		}
		if target == self {
			messages = append(messages, translatable("commands.gamemode.success.self", modeName))
		} else {
			if s.gameRuleBool("minecraft:send_command_feedback") {
				s.sendSystemChatComponent(target, translatable("gameMode.changed", modeName))
			}
			messages = append(messages, translatable("commands.gamemode.success.other", s.entityTargetComponent(target), modeName))
		}
	}
	if len(messages) == 0 {
		return reply{hasResult: true, outcome: commandSucceeded}
	}
	r := opsEchoReplyWith(messages[0], messages[1:]...)
	r.result, r.hasResult = len(messages), true
	return r
}

func (s *Server) gamemodeTargets(sender *Session, token string) ([]*Session, *reply) {
	var entities []*dataEntity
	var failure *reply
	if len(token) == 0 || token[0] != '@' {
		entities, failure = s.selectDataEntities(sender, token, 2, false, nil)
	} else {
		entities, failure = s.selectPlayersBySelector(sender, token, 2)
	}
	if failure != nil {
		return nil, failure
	}
	return playerArgumentSessions(entities)
}

func (spec selectorSpec) playersOnly() bool {
	if spec.variable != 'e' && spec.variable != 'n' {
		return true
	}
	playersOnly := spec.level != nil || len(spec.modes) != 0 || len(spec.advs) != 0
	for _, entityType := range spec.types {
		playersOnly = playersOnly || !entityType.neg && !entityType.tag && entityType.val == "player"
	}
	return playersOnly
}

func (s *Server) selectPlayersBySelector(sender *Session, token string, tokIdx int) ([]*dataEntity, *reply) {
	spec, failure := parseSelector(token, tokIdx)
	if failure != nil {
		return nil, failure
	}
	if spec.variable == 'e' || spec.variable == 'n' {
		if !spec.playersOnly() {
			return nil, errp(errToken("argument.player.entities", 0))
		}
		// A players-only entity selector searches the player roster.
		if spec.variable == 'e' {
			spec.variable = 'a'
		} else {
			spec.variable = 'p'
		}
	}
	return s.matchDataEntities(sender, spec, false, nil, true)
}

func playerArgumentSessions(entities []*dataEntity) ([]*Session, *reply) {
	players := make([]*Session, 0, len(entities))
	for _, entity := range entities {
		if entity.sess != nil {
			players = append(players, entity.sess)
		}
	}
	if len(players) == 0 {
		r := componentReply(commandError("argument.entity.notfound.player"))
		return nil, &r
	}
	return players, nil
}
