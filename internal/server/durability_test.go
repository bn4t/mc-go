package server

import (
	"mc-go/internal/protocol"
	"mc-go/internal/world"
	"testing"
)

func TestArmorWearRevisionWrap(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "ArmorWrap", .5, 70, .5)
	p.setMode(GameModeSurvival)
	p.invState.Store(32766)
	for i, name := range []string{"leather_helmet", "leather_chestplate", "leather_leggings", "leather_boots"} {
		p.inv[slotArmorStart+i] = ItemStack{ID: world.ItemIDs[name], Count: 1}
	}
	s.hurtPlayerArmor(p, damageSource{typeName: "falling_anvil"}, 8)
	n := 0
	for len(p.sendCh) > 0 {
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		if pkt.id != IDPlayContainerSlot {
			continue
		}
		r := protocol.NewPacketReader(pkt.data)
		menu, a := r.VarInt()
		rev, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil || menu != 0 || n >= 4 || rev != []int32{32767, 0, 1, 2}[n] || slot != int16(slotArmorStart+n) {
			t.Fatalf("update %d got %x", n, pkt.data)
		}
		if got := p.inv[slot].Damage; got != []int32{3, 1, 1, 1}[n] {
			t.Errorf("slot %d damage %d", slot, got)
		}
		n++
	}
	if n != 4 || p.invState.Load() != 2 || p.pendingInventoryChanges.Load() != 0 {
		t.Fatalf("%d updates, state %d, pending %x", n, p.invState.Load(), p.pendingInventoryChanges.Load())
	}
}
