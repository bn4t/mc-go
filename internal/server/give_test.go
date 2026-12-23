package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestGiveSlotOrderAndStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "Grant", .5, 70, .5)
	p.setMode(GameModeSurvival)
	p.held.Store(2)
	p.invState.Store(32766)
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 60}
	p.inv[36], p.inv[38], p.inv[45] = stone, stone, stone
	s.giveStack(p, stone.withCount(10))
	if p.inv[36].Count != 62 || p.inv[38].Count != 64 || p.inv[45].Count != 64 {
		t.Fatal("selected hand and offhand should fill first")
	}
	var n int
	for len(p.sendCh) > 0 {
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		if pkt.id != IDPlayContainerSlot {
			continue
		}
		r := protocol.NewPacketReader(pkt.data)
		w, _ := r.VarInt()
		state, _ := r.VarInt()
		slot, err := r.Short()
		if err != nil || w != 0 || n >= 3 || slot != []int16{36, 38, 45}[n] || state != []int32{32767, 0, 1}[n] {
			t.Fatalf("slot update %d: %x", n, pkt.data)
		}
		n++
	}
	if n != 3 || p.invState.Load() != 1 || p.pendingInventoryChanges.Load() != 0 {
		t.Fatalf("received %d slots, final state %d", n, p.invState.Load())
	}
}
