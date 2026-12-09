package server

import (
	"strconv"
	"strings"
)

// registerSpawnCommands wires /spawnpoint and /setworldspawn.
func (s *Server) registerSpawnCommands() {
	s.registerComponentCommand("spawnpoint", func(player string, args []string) reply {
		return s.runSpawnpoint(player, args)
	})
	s.registerComponentCommand("setworldspawn", func(player string, args []string) reply {
		return s.runSetWorldSpawn(player, args)
	})
}

func (s *Server) parseBlockPos(sender *Session, args []string, tokBase int) ([3]int, *reply) {
	var base [3]int
	if sender != nil {
		x, y, z, _, _, _ := sender.Pos()
		base = [3]int{floor(x), floor(y), floor(z)}
	}
	return parseBlockPosFrom(args, tokBase, base)
}

// parseBlockPosFrom parses three block-position args (ints or ~relative)
// starting at args[0] of the sub-list, where tokBase is the input token
// index of args[0]. A partial position fails pos3d.incomplete at the
// first position token; a bad int fails parsing.int.expected (bad
// literal) or parsing.int.invalid (overflows int32) at its token.
func parseBlockPosFrom(args []string, tokBase int, base [3]int) ([3]int, *reply) {
	if len(args) < 3 {
		r := errToken("argument.pos3d.incomplete", tokBase)
		return [3]int{}, &r
	}
	var pos [3]int
	for i := 0; i < 3; i++ {
		tok := args[i]
		rel := false
		v := tok
		if strings.HasPrefix(v, "~") {
			rel = true
			v = v[1:]
		}
		n := 0
		if v != "" {
			num, err := strconv.ParseInt(v, 10, 32)
			if err != nil {
				var r reply
				if _, perr := strconv.ParseInt(v, 10, 64); perr == nil {
					// Parsed past int32: invalid with the literal back.
					r = errToken("parsing.int.invalid", tokBase+i, tok)
				} else {
					r = errToken("parsing.int.expected", tokBase+i)
				}
				return [3]int{}, &r
			}
			n = int(num)
		}
		if rel {
			n += base[i]
		}
		pos[i] = n
	}
	return pos, nil
}

// parseRotationFrom parses the yaw+pitch pair, tokens tokBase and
// tokBase+1. One value alone fails rotation.incomplete at it; a
// non-double fails parsing.double.expected at its token.
func parseRotationFrom(args []string, tokBase int, baseYaw, basePitch float32) (float32, float32, *reply) {
	parse := func(tok string, base float32, tokIdx int) (float32, *reply) {
		v := tok
		rel := false
		if strings.HasPrefix(v, "~") {
			rel = true
			v = v[1:]
		}
		f := float64(0)
		if v != "" {
			var err error
			f, err = strconv.ParseFloat(v, 64)
			if err != nil {
				r := errToken("parsing.double.expected", tokIdx)
				return 0, &r
			}
		}
		if rel {
			f += float64(base)
		}
		return float32(f), nil
	}
	yaw, r := parse(args[0], baseYaw, tokBase)
	if r != nil {
		return 0, 0, r
	}
	if len(args) < 2 {
		rr := errToken("argument.rotation.incomplete", tokBase)
		return 0, 0, &rr
	}
	pitch, r := parse(args[1], basePitch, tokBase+1)
	if r != nil {
		return 0, 0, r
	}
	if len(args) > 2 {
		rr := errToken("command.unknown.argument", tokBase+2)
		return 0, 0, &rr
	}
	return yaw, pitch, nil
}

// spawnReply builds the success component both commands share: block
// pos ints, yaw/pitch floats, dimension name — and for spawnpoint the
// decorated target name appended last (the single-target form).
func spawnReply(key string, pos [3]int, yaw, pitch float32, dimName string, with ...any) reply {
	args := []any{
		nestedCompound{key: "", value: int32(pos[0])},
		nestedCompound{key: "", value: int32(pos[1])},
		nestedCompound{key: "", value: int32(pos[2])},
		nestedCompound{key: "", value: yaw},
		nestedCompound{key: "", value: pitch},
		nestedCompound{key: "", value: dimName},
	}
	args = append(args, with...)
	return opsEchoReply(translatable(key, args...))
}

// runSpawnpoint implements /spawnpoint [targets] [pos] [yaw pitch]:
// the targets' per-player respawn point is set and the reply reports
// it. No packet is sent — the point takes effect on respawn.
func (s *Server) runSpawnpoint(player string, args []string) reply {
	source := s.commandSourceSnapshot(player)
	var targets []*Session
	if len(args) == 0 {
		if source.executor == nil || source.executor.sess == nil {
			r := componentReply(commandError("permissions.requires.player"))
			r.hasResult = true
			return r
		}
		targets = []*Session{source.executor.sess}
	} else {
		var bad *reply
		targets, bad = s.spawnpointTargets(player, args[0])
		if bad != nil {
			bad.hasResult = bad.fail == nil
			return *bad
		}
		args = args[1:]
	}
	spawn, bad := s.resolveSpawnLocation(player, source, args, 2)
	if bad != nil {
		return *bad
	}
	point := playerRespawnPoint{Dimension: spawn.dimension, Pos: spawn.pos, Yaw: spawn.yaw, Pitch: spawn.pitch, Forced: true}
	for _, t := range targets {
		t.setRespawnPoint(point)
	}
	key := "commands.spawnpoint.success.multiple"
	var target any = nestedCompound{key: "", value: int32(len(targets))}
	if len(targets) == 1 {
		key = "commands.spawnpoint.success.single"
		target = playerChatName(targets[0])
	}
	r := spawnReply(key, spawn.pos, spawn.yaw, spawn.pitch, spawn.dimension, target)
	r.result, r.hasResult = len(targets), true
	return r
}

func (s *Server) spawnpointTargets(player, token string) ([]*Session, *reply) {
	if strings.HasPrefix(token, "@") {
		entities, bad := s.selectPlayersBySelector(s.findSessionByName(player), token, 1)
		if bad != nil {
			return nil, bad
		}
		return playerArgumentSessions(entities)
	}
	name := unquote(token)
	if _, uuid := commandEntityUUID(name); uuid {
		return nil, errp(errToken("argument.player.entities", 0))
	}
	if target := s.findSessionByName(name); target != nil {
		return []*Session{target}, nil
	}
	for _, target := range s.statusPlayers {
		if target.commandTargetable() && strings.EqualFold(target.getName(), name) {
			return []*Session{target}, nil
		}
	}
	return nil, errp(componentReply(commandError("argument.entity.notfound.player")))
}

func (s *Server) resolveSpawnLocation(player string, source *commandSourceFrame, args []string, tokBase int) (defaultSpawnRecord, *reply) {
	spawn := defaultSpawnRecord{dimension: dimOverworld, pos: [3]int{floor(source.pos[0]), floor(source.pos[1]), floor(source.pos[2])}}
	if source.dim != nil {
		spawn.dimension = source.dim.name
	}
	if len(args) == 0 {
		return spawn, nil
	}
	if len(args) < 3 {
		return defaultSpawnRecord{}, errp(errToken("argument.pos3d.incomplete", tokBase))
	}
	if localPos, bad, local := s.commandLocalBlockPos(player, args, tokBase); local {
		if bad != nil {
			return defaultSpawnRecord{}, bad
		}
		spawn.pos = [3]int{localPos.X, localPos.Y, localPos.Z}
	} else {
		var bad *reply
		spawn.pos, bad = parseBlockPosFrom(args, tokBase, spawn.pos)
		if bad != nil {
			return defaultSpawnRecord{}, bad
		}
	}
	if len(args) > 3 {
		yaw, pitch, bad := parseRotationFrom(args[3:], tokBase+3, source.rotation[0], source.rotation[1])
		if bad != nil {
			return defaultSpawnRecord{}, bad
		}
		spawn.yaw = wrapDegreesF(yaw)
		spawn.pitch = max(-90, min(90, pitch))
	}
	x, y, z := spawn.pos[0], spawn.pos[1], spawn.pos[2]
	if x < -30000000 || x >= 30000000 || y < -20000000 || y >= 20000000 || z < -30000000 || z >= 30000000 {
		r := componentReply(commandError("argument.pos.outofbounds"))
		r.hasResult = true
		return defaultSpawnRecord{}, &r
	}
	return spawn, nil
}

// runSetWorldSpawn implements /setworldspawn [pos] [yaw pitch]: moves
// the world spawn and fans Set Default Spawn Position out.
func (s *Server) runSetWorldSpawn(player string, args []string) reply {
	spawn, bad := s.resolveSpawnLocation(player, s.commandSourceSnapshot(player), args, 1)
	if bad != nil {
		return *bad
	}
	// Vanilla broadcasts when any field of the spawn record changes.
	if s.setWorldSpawnSettings(spawn.dimension, spawn.pos, spawn.yaw, spawn.pitch) {
		body := encodeDefaultSpawn(spawn.dimension, spawn.pos, spawn.yaw, spawn.pitch)
		s.sessions.Range(func(_, v any) bool {
			sess := v.(*Session)
			if sess.state.Load() != StatePlay {
				return true
			}
			_ = sess.write(sess.ids().PlayDefaultSpawn, body)
			return true
		})
		s.refreshDefaultSpawnOwned()
	}
	r := spawnReply("commands.setworldspawn.success", spawn.pos, spawn.yaw, spawn.pitch, spawn.dimension)
	r.result, r.hasResult = 1, true
	return r
}
