package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestSelectedEquipmentCompound(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "GearSelect", 4, 70, 7)
	sess.inv[slotHotbarStart+8] = ItemStack{ID: world.ItemIDs["stick"], Count: 3}
	for _, tc := range []struct {
		slot    int32
		offhand bool
	}{{0, false}, {8, false}, {8, true}, {0, true}, {0, false}} {
		sess.held.Store(tc.slot)
		sess.inv[slotOffhand] = ItemStack{}
		if tc.offhand {
			sess.inv[slotOffhand] = ItemStack{ID: world.ItemIDs["apple"], Count: 2}
		}
		live := playerSaveMap(sess, 0, s.entities)
		saved := playerDatCompound(snapshotPlayer(sess))
		if _, ok := live["SelectedItem"]; ok != (tc.slot == 8) {
			t.Fatalf("live SelectedItem present %t at slot %d", ok, tc.slot)
		}
		if _, ok := saved["SelectedItem"]; ok {
			t.Fatal("duplicated player stack in native file")
		}
		for label, view := range map[string]map[string]any{"live": live, "saved": saved} {
			gear, present := view["equipment"]
			items, isMap := gear.(map[string]any)
			wantSize := 0
			if tc.offhand {
				wantSize = 1
			}
			if present != (tc.slot == 8 || tc.offhand) || present != isMap || len(items) != wantSize || (items["offhand"] != nil) != tc.offhand {
				t.Fatalf("%s slot %d offhand %t got %#v", label, tc.slot, tc.offhand, gear)
			}
		}
	}
}

func TestInvalidStoredSelectionOmitsEquipment(t *testing.T) {
	var p playerPersist
	stick := ItemStack{ID: world.ItemIDs["stick"], Count: 1}
	p.Inv[slotHotbarStart-1], p.Inv[slotHotbarStart] = stick, stick
	for _, slot := range []int32{-1, 9, 65536, 1 << 30} {
		p.Held = slot
		if _, exists := playerDatCompound(p)["equipment"]; exists {
			t.Fatalf("bad selected slot %d produced equipment", p.Held)
		}
	}
}
