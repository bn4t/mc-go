package server

import (
	"cmp"
	"slices"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const debugRaids = 11

// debugRaidValues holds the last raid center list sent for each tracked
// chunk. Only the simulation owner accesses it.
type debugRaidValues struct {
	dim    *dimension
	values map[[2]int][]world.Pos
	chunks [][2]int
}

func (s *Server) syncDebugRaidValues(sess *Session) {
	state := &sess.debugRaidValues
	subs := sess.debugSubs.Load()
	if sess.ver.Protocol != ProtocolVersion || subs == nil {
		*state = debugRaidValues{}
		return
	}
	if _, subscribed := (*subs)[debugRaids]; !subscribed || !s.canReceiveDebugSubscription(sess) {
		*state = debugRaidValues{}
		return
	}
	d := sess.dimension()
	if d == nil {
		return
	}
	if d != state.dim {
		*state = debugRaidValues{dim: d, values: make(map[[2]int][]world.Pos)}
	}
	x, _, z, _, _, _ := sess.Pos()
	cx, cz := int(x)>>4, int(z)>>4
	radius := sess.viewRadius(s.currentViewDistance())
	state.chunks = state.chunks[:0]
	sess.sentMu.Lock()
	for chunk := range state.values {
		if !sess.sent[chunk] || !chunkInTrackingView(cx, cz, radius, chunk[0], chunk[1]) {
			delete(state.values, chunk)
		}
	}
	for chunk := range sess.sent {
		if chunkInTrackingView(cx, cz, radius, chunk[0], chunk[1]) {
			state.chunks = append(state.chunks, chunk)
		}
	}
	sess.sentMu.Unlock()

	var centers map[[2]int][]world.Pos
	if len(d.raids) > 0 {
		centers = make(map[[2]int][]world.Pos)
		for _, raid := range d.raids {
			pos := raid.center
			chunk := [2]int{pos.X >> 4, pos.Z >> 4}
			centers[chunk] = append(centers[chunk], pos)
		}
		for _, list := range centers {
			slices.SortFunc(list, func(a, b world.Pos) int {
				return cmp.Or(cmp.Compare(a.X, b.X), cmp.Compare(a.Y, b.Y), cmp.Compare(a.Z, b.Z))
			})
		}
	}
	for _, chunk := range state.chunks {
		list := centers[chunk]
		if previous, sent := state.values[chunk]; sent && slices.Equal(previous, list) {
			continue
		}
		var b protocol.Buffer
		b.Int(int32(chunk[1])) // Packed ChunkPos stores Z in the high 32 bits.
		b.Int(int32(chunk[0]))
		b.VarInt(debugRaids)
		b.Bool(true)
		b.VarInt(int32(len(list)))
		for _, pos := range list {
			b.Position(int32(pos.X), int32(pos.Y), int32(pos.Z))
		}
		_ = sess.write(sess.ids().PlayDebugChunkValue, b.Bytes())
		state.values[chunk] = list
	}
}
