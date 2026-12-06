package server

import (
	"strconv"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const debugBeeHives = 7

type debugHiveValue struct {
	block, occupants, honey int32
	sedated                 bool
}

// debugHiveValues holds the last value delivered for each tracked hive.
// Only the simulation owner accesses it.
type debugHiveValues struct {
	dim    *dimension
	values map[world.Pos]debugHiveValue
}

func (s *Server) syncDebugHiveValues(sess *Session) {
	state := &sess.debugHiveValues
	subs := sess.debugSubs.Load()
	if sess.ver.Protocol != ProtocolVersion || subs == nil {
		*state = debugHiveValues{}
		return
	}
	if _, subscribed := (*subs)[debugBeeHives]; !subscribed || !s.canReceiveDebugSubscription(sess) {
		*state = debugHiveValues{}
		return
	}
	d := sess.dimension()
	if d != state.dim {
		*state = debugHiveValues{dim: d, values: make(map[world.Pos]debugHiveValue)}
	}
	for pos := range state.values {
		if !sess.chunkSeen(pos.X>>4, pos.Z>>4) {
			delete(state.values, pos)
			continue
		}
		if !isBeeNestBlock(d.w.GetBlock(pos)) {
			s.sendDebugHiveValue(sess, pos, nil)
			delete(state.values, pos)
		}
	}
	domain := builtinDomain(ProtocolVersion, "minecraft:block")
	for pos, entity := range d.genericBE {
		if entity.id != "minecraft:beehive" || !sess.chunkSeen(pos.X>>4, pos.Z>>4) {
			continue
		}
		block := d.w.GetBlock(pos)
		name, _ := world.StateOwner(block)
		if name != "beehive" && name != "bee_nest" {
			continue
		}
		id, ok := domain.byName["minecraft:"+name]
		if !ok {
			continue
		}
		honeyProperty, _ := world.StateProperty(block, "honey_level")
		honey, _ := strconv.Atoi(honeyProperty)
		value := debugHiveValue{block: id, occupants: d.bees[pos], honey: int32(honey), sedated: s.campfireSedated(d, pos)}
		if previous, sent := state.values[pos]; !sent || previous != value {
			s.sendDebugHiveValue(sess, pos, &value)
			state.values[pos] = value
		}
	}
}

func (s *Server) sendDebugHiveValue(sess *Session, pos world.Pos, value *debugHiveValue) {
	var b protocol.Buffer
	b.Position(int32(pos.X), int32(pos.Y), int32(pos.Z))
	b.VarInt(debugBeeHives)
	b.Bool(value != nil)
	if value != nil {
		b.VarInt(value.block)
		b.VarInt(value.occupants)
		b.VarInt(value.honey)
		b.Bool(value.sedated)
	}
	_ = sess.write(sess.ids().PlayDebugBlockValue, b.Bytes())
}
