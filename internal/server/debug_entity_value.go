package server

import "mc-go/internal/protocol"

const debugBees = 1

type debugBeeValue struct {
	hive, flower       [3]int32
	hasHive, hasFlower bool
}

func (s *Server) syncDebugBeeValues(sess *Session) {
	subs := sess.debugSubs.Load()
	if sess.ver.Protocol != ProtocolVersion || subs == nil {
		sess.debugBeeValues = nil
		return
	}
	if _, subscribed := (*subs)[debugBees]; !subscribed || !s.canReceiveDebugSubscription(sess) {
		sess.debugBeeValues = nil
		return
	}
	for id := range sess.debugBeeValues {
		if !sess.tracksEntity(id) {
			delete(sess.debugBeeValues, id)
		}
	}
	beeType := mustEntityType("bee")
	dim := sess.dimName()
	for _, id := range sess.trackedPairs() {
		e, ok := s.entities.GetPtr(id)
		if !ok || e.Type != beeType || e.Dim != dim || e.Dying || !e.NoAI {
			delete(sess.debugBeeValues, id)
			continue
		}
		value := debugBeeValue{e.BeeHivePos, e.BeeFlowerPos, e.BeeHivePosSet, e.BeeFlowerPosSet}
		if previous, sent := sess.debugBeeValues[id]; sent && previous == value {
			continue
		}
		var b protocol.Buffer
		b.VarInt(id)
		b.VarInt(debugBees)
		b.Bool(true)
		writeDebugBeePosition(&b, value.hive, value.hasHive)
		writeDebugBeePosition(&b, value.flower, value.hasFlower)
		b.VarInt(0) // NoAI bee has no ongoing hive trip.
		b.VarInt(0) // NoAI bee has no hive blacklist.
		_ = sess.write(sess.ids().PlayDebugEntityValue, b.Bytes())
		if sess.debugBeeValues == nil {
			sess.debugBeeValues = make(map[int32]debugBeeValue)
		}
		sess.debugBeeValues[id] = value
	}
}

func writeDebugBeePosition(b *protocol.Buffer, pos [3]int32, present bool) {
	b.Bool(present)
	if present {
		b.Position(pos[0], pos[1], pos[2])
	}
}
