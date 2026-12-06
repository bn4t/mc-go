package server

import "mc-go/internal/protocol"

// broadcastDebugGameEvent reports an event after it visits a listener.
// Debug subscriptions are filtered independently of vibration acceptance.
func (s *Server) broadcastDebugGameEvent(d *dimension, cx, cz int, event string, x, y, z float64) {
	const gameEvents = 15
	var body []byte
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess.ver.Protocol != ProtocolVersion || !sess.gameplayTickReady() || sess.dimension() != d {
			return true
		}
		subs := sess.debugSubs.Load()
		if subs == nil {
			return true
		}
		if _, subscribed := (*subs)[gameEvents]; !subscribed || !sess.hasChunk(cx, cz) {
			return true
		}
		if !s.canReceiveDebugSubscription(sess) {
			return true
		}
		if body == nil {
			domain := builtinDomain(ProtocolVersion, "minecraft:game_event")
			id, ok := domain.byName["minecraft:"+event]
			if !ok {
				return false
			}
			var b protocol.Buffer
			b.VarInt(gameEvents)
			b.VarInt(id)
			b.Double(x)
			b.Double(y)
			b.Double(z)
			body = b.Bytes()
		}
		_ = sess.write(sess.ids().PlayDebugEvent, body)
		return true
	})
}

func (s *Server) canReceiveDebugSubscription(sess *Session) bool {
	if !s.OpsRequired {
		return true
	}
	name := sess.getName()
	s.rulesMu.RLock()
	_, allowed := s.ops[name]
	s.rulesMu.RUnlock()
	return allowed
}
