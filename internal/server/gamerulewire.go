package server

import (
	"math"
	"strconv"
	"strings"

	"mc-go/internal/protocol"
)

func (s *Server) handleSetGameRule(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol != ProtocolVersion {
		s.handleLegacySetGameRule(sess, p)
		return
	}

	const packetType = "ServerboundSetGameRulePacket"
	r := protocol.NewPacketReader(p.Data)
	count, err := r.VarInt()
	if err != nil || count < 0 || int(count) > r.Remaining()/2 {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return
	}
	type entry struct {
		key, value string
	}
	entries := make([]entry, 0, count)
	for i := int32(0); i < count; i++ {
		key, err := readJavaString(r, protocol.MaxStringLen)
		if err != nil || !validJavaIdentifier(key) {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		value, err := readJavaString(r, protocol.MaxStringLen)
		if err != nil {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		if !strings.ContainsRune(key, ':') || strings.HasPrefix(key, ":") {
			key = "minecraft:" + strings.TrimPrefix(key, ":")
		}
		entries = append(entries, entry{key, value})
	}
	if !s.checkDecodedPlayBody(sess, p, packetType, nil, r.Remaining()) || sess.opLevel() < 2 {
		return
	}
	for _, e := range entries {
		if value, ok := s.applyWireGameRule(e.key, e.value); ok {
			feedback := translatable("commands.gamerule.set", strings.TrimPrefix(e.key, "minecraft:"), value)
			s.sessions.Range(func(_, v any) bool {
				viewer := v.(*Session)
				if viewer.state.Load() == StatePlay && s.isOp(viewer.getName()) {
					s.sendSystemChatComponent(viewer, feedback)
				}
				return true
			})
		}
	}
}

func (s *Server) applyWireGameRule(key, input string) (string, bool) {
	s.rulesMu.Lock()
	current, known := s.gameRules[key]
	if !known {
		s.rulesMu.Unlock()
		return "", false
	}
	value, valid := parseWireGameRule(key, current, input)
	if valid {
		s.gameRules[key] = value
	}
	s.rulesMu.Unlock()
	if valid {
		s.sendGameRuleNotifications(key, value, current != value)
	}
	return value, valid
}

func (s *Server) sendGameRuleNotifications(key, value string, changed bool) {
	var event byte
	switch key {
	case "minecraft:locator_bar":
		if changed {
			s.wpToggleBar(value == "true")
		}
		return
	case "minecraft:advance_time":
		s.worldClockRuleChanged()
		return
	case "minecraft:immediate_respawn":
		event = 11
	case "minecraft:limited_crafting":
		event = 12
	default:
		return
	}
	var param float32
	if value == "true" {
		param = 1
	}
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.ver.Protocol == ProtocolVersion && sess.state.Load() == StatePlay {
			_ = s.sendGameEvent(sess, event, param)
		}
		return true
	})
}

func parseWireGameRule(key, current, input string) (string, bool) {
	if current == "true" || current == "false" {
		switch input {
		case "true", `"true"`, "'true'":
			return "true", true
		case "false", `"false"`, "'false'":
			return "false", true
		default:
			return "", false
		}
	}

	if strings.HasPrefix(input, "+") {
		return "", false
	}
	n, err := strconv.ParseInt(input, 10, 32)
	if err != nil {
		return "", false
	}
	minimum, maximum := gameRuleIntegerBounds(key)
	if n < int64(minimum) || n > int64(maximum) {
		return "", false
	}
	return strconv.FormatInt(n, 10), true
}

func gameRuleIntegerBounds(key string) (minimum, maximum int32) {
	switch key {
	case "minecraft:fire_spread_radius_around_player":
		return -1, math.MaxInt32
	case "minecraft:max_block_modifications":
		return 1, math.MaxInt32
	case "minecraft:max_snow_accumulation_height":
		return 0, 8
	case "minecraft:max_minecart_speed":
		return 1, 1000
	default:
		return 0, math.MaxInt32
	}
}
