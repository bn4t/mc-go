package server

import (
	"testing"

	"mc-go/internal/world"
)

func BenchmarkEquipmentDetection(b *testing.B) {
	s := New("unused")
	b.Cleanup(s.Stop)
	const size = 512
	players := make([]*Session, size)
	for i := range players {
		player := s.entities.Spawn(&Entity{Type: mustEntityType("player")})
		q := &Session{server: s}
		q.entityID.Store(player.ID)
		if i%2 == 0 {
			q.inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["stone"], Count: 64}
		}
		if i%4 == 0 {
			q.inv[slotArmorStart] = ItemStack{ID: world.ItemIDs["iron_helmet"], Count: 1}
			q.inv[slotArmorStart+1] = ItemStack{ID: world.ItemIDs["iron_chestplate"], Count: 1}
		}
		players[i] = q
		s.detectEquipmentUpdates(q)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, q := range players {
			s.detectEquipmentUpdates(q)
		}
	}
	for i, q := range players {
		if !q.equipInit || !q.visibleEquipmentUnchanged() {
			b.Fatal(i, "baseline drift")
		}
	}
}
