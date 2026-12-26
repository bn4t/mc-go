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
	if len(args) < 3 {
		r := errToken("argument.pos3d.incomplete", tokBase)
		return [3]int{}, &r
	}
	var base [3]int
	if sender != nil {
		x, y, z, _, _, _ := sender.Pos()
		base = [3]int{floor(x), floor(y), floor(z)}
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

// parseRotationFrom reads a yaw and pitch with optional relative offsets.
func parseRotationFrom(args []string, tokBase int, baseYaw, basePitch float32) (float32, float32, *reply) {
	parse := func(token string, base float32, tokIdx int) (float32, int, *reply) {
		offset := 0
		if strings.HasPrefix(token, "~") {
			offset = 1
		}
		value, end, bad := readCommandDouble(token, tokIdx, offset)
		if offset != 0 {
			value += float64(base)
		}
		return float32(value), end, bad
	}
	yaw, end, bad := parse(args[0], baseYaw, tokBase)
	if bad != nil {
		return 0, 0, bad
	}
	if len(args) < 2 || end != len(args[0]) {
		return 0, 0, errp(errToken("argument.rotation.incomplete", tokBase))
	}
	pitch, end, bad := parse(args[1], basePitch, tokBase+1)
	if bad != nil {
		return 0, 0, bad
	}
	if end != len(args[1]) {
		return 0, 0, errp(errTokenOff("command.expected.separator", tokBase+1, end))
	}
	if len(args) > 2 {
		return 0, 0, errp(errToken("command.unknown.argument", tokBase+2))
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
		targets, bad = s.namedPlayerTargets(player, args[0], 1)
		if bad != nil {
			bad.hasResult = bad.fail == nil
			return *bad
		}
		args = args[1:]
	}
	spawn, bad := s.resolveSpawnLocation(source, args, 2)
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

func (s *Server) namedPlayerTargets(player, token string, index int) ([]*Session, *reply) {
	if strings.HasPrefix(token, "@") {
		entities, bad := s.selectPlayersBySelector(s.findSessionByName(player), token, index)
		if bad != nil {
			return nil, bad
		}
		return playerArgumentSessions(entities)
	}
	name, end, err := readCommandString(token, 0)
	if err != nil {
		return nil, errp(errTokenOff(err.key, index, err.pos, err.with...))
	}
	if _, uuid := commandEntityUUID(name); uuid {
		return nil, errp(errToken("argument.player.entities", 0))
	}
	if name == "" || len(utf16Of(name)) > 16 {
		return nil, errp(errToken("argument.entity.invalid", index))
	}
	if end < len(token) {
		return nil, errp(errTokenOff("command.expected.separator", index, end))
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

func (s *Server) resolveSpawnLocation(source *commandSourceFrame, args []string, tokBase int) (defaultSpawnRecord, *reply) {
	spawn := defaultSpawnRecord{dimension: dimOverworld, pos: [3]int{floor(source.pos[0]), floor(source.pos[1]), floor(source.pos[2])}}
	if source.dim != nil {
		spawn.dimension = source.dim.name
	}
	if len(args) == 0 {
		return spawn, nil
	}
	var bad *reply
	spawn.pos, bad = s.parseSourceBlockPos(source, args, tokBase)
	if bad != nil {
		return defaultSpawnRecord{}, bad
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
	spawn, bad := s.resolveSpawnLocation(s.commandSourceSnapshot(player), args, 1)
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
