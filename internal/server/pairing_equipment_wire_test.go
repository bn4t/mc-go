package server

import (
	"bytes"
	"mc-go/internal/world"
	"testing"
)

// Use the full delta encoder with a filtered snapshot as the reference.
func referencePairingEquipment(q *Session) []byte {
	slots := playerEquipment(q)
	occupied := slots[:0]
	for _, item := range slots {
		if !item.stack.Empty() {
			occupied = append(occupied, item)
		}
	}
	if len(occupied) == 0 {
		return nil
	}
	return encodeEquipment(q.entityID.Load(), occupied)
}

func TestPairingEquipmentSubsets(t *testing.T) {
	q := &Session{}
	q.entityID.Store(4352)
	names := [playerEquipmentCount]string{"stone", "torch", "iron_boots", "iron_leggings", "iron_chestplate", "iron_helmet", "wolf_armor", "saddle"}
	for mask := range 1 << playerEquipmentCount {
		q.invMu.Lock()
		q.held.Store(3)
		for i, p := range q.visibleEquipmentLocked() {
			*p = ItemStack{ID: world.ItemIDs[names[i]], Count: int32(i + 1)}
			if p.ID == 0 {
				t.Fatal("missing item", i)
			}
			if mask&(1<<i) == 0 {
				if i&1 == 0 {
					p.ID = 0
				} else {
					p.Count = 0
				}
			}
		}
		q.invMu.Unlock()
		for _, hand := range []int32{3, 7, -1, 9} {
			q.held.Store(hand)
			want := referencePairingEquipment(q)
			got := playerPairingEquipment(q)
			if (want == nil) != (got == nil) || !bytes.Equal(got, want) {
				t.Fatalf("mask %#x hand %d got %x want %x", mask, hand, got, want)
			}
		}
	}
	q.held.Store(3)
	want := referencePairingEquipment(q)
	saved := playerPairingEquipment(q)
	q.setStack(slotHotbarStart+3, ItemStack{})
	clear(playerPairingEquipment(q))
	if !bytes.Equal(saved, want) {
		t.Fatal("packet aliases live inventory or later bytes")
	}
}

func BenchmarkPairingEquipmentWire(b *testing.B) {
	q := &Session{}
	q.entityID.Store(244)
	for _, kind := range []string{"empty", "hand", "all"} {
		if kind == "hand" {
			q.setStack(slotHotbarStart, ItemStack{ID: world.ItemIDs["stone"], Count: 64})
		}
		if kind == "all" {
			q.invMu.Lock()
			for i, p := range q.visibleEquipmentLocked() {
				*p = ItemStack{ID: world.ItemIDs["stone"], Count: int32(i + 1)}
			}
			q.invMu.Unlock()
		}
		want := referencePairingEquipment(q)
		for _, f := range []struct {
			name   string
			encode func(*Session) []byte
		}{{"snapshot", referencePairingEquipment}, {"direct", playerPairingEquipment}} {
			b.Run(kind+"/"+f.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if !bytes.Equal(f.encode(q), want) {
						b.Fatal("changed equipment bytes")
					}
				}
			})
		}
	}
}
