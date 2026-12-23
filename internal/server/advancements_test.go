package server

import (
	"bytes"
	"encoding/binary"
	"testing"

	"mc-go/internal/world"
)

// TestAdvancementSplit pins the timestamp splice in buildAdvancements:
// rebuilding with the capture's own award time must reproduce the
// capture byte for byte, and the spliced field must read back as that
// time. The time is the live server's award instant for the
// crafting_table criterion on the captured fresh join.
func TestAdvancementSplit(t *testing.T) {
	const wantTime = int64(1789306661123)
	got := buildAdvancements(wantTime)
	if !bytes.Equal(got, advancementsBody) {
		t.Fatalf("rebuild with capture time: %d bytes, want %d identical", len(got), len(advancementsBody))
	}
	if v := int64(binary.BigEndian.Uint64(got[advancementTimeAt:])); v != wantTime {
		t.Fatalf("spliced time reads back %d, want %d", v, wantTime)
	}
}

func TestInventoryAdvancementExcludesCraftingMenu(t *testing.T) {
	s, sess := enterBlockAdvancementSession(t)
	const stick = "minecraft:recipes/misc/stick"
	const diamond = "minecraft:story/mine_diamond"
	planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}
	gem := ItemStack{ID: world.ItemIDs["diamond"], Count: 1}
	sess.inv[slotCraftResult] = planks
	sess.inv[slotCraftStart+3] = gem
	s.fireInventoryChanged(sess)
	if sess.advDone[stick] || sess.advDone[diamond] {
		t.Errorf("crafting menu awarded stick=%t diamond=%t", sess.advDone[stick], sess.advDone[diamond])
	}
	sess.inv[slotCraftResult], sess.inv[slotCraftStart+3] = ItemStack{}, ItemStack{}
	sess.inv[slotOffhand], sess.inv[slotMainStart] = planks, gem
	s.fireInventoryChanged(sess)
	if !sess.advDone[stick] || !sess.advDone[diamond] {
		t.Errorf("inventory awarded stick=%t diamond=%t", sess.advDone[stick], sess.advDone[diamond])
	}
}
