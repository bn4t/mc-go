package server

import (
	"math"
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestPlayerDeathInventoryScatter(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "Scatter", 6.5, 4, 8.5)
	p.setMode(GameModeSurvival)
	p.setPos(6.5, 4, 8.5, 72, -80, true)
	p.collisionScale = 1.5
	var want []ItemStack
	slots := []int16{36, 44, 9, 35, 45, 8, 7, 6, 5}
	for n, slot := range slots {
		stack := ItemStack{ID: world.ItemIDs["stone"], Count: int32(n + 1)}
		if slot == 9 || slot == 7 || slot == 44 {
			stack.Ench = "vanishing_curse:1"
		} else {
			want = append(want, stack)
		}
		p.setStack(slot, stack)
	}
	p.bodyArmor = ItemStack{ID: world.ItemIDs["diamond_horse_armor"], Count: 1}
	p.saddle = ItemStack{ID: world.ItemIDs["saddle"], Count: 1}
	want = append(want, p.bodyArmor, p.saddle)
	cursor := ItemStack{ID: world.ItemIDs["stick"], Count: 5}
	p.carriedMuSet(cursor)
	p.setStack(slotCraftStart, cursor)
	s.killPlayer(p, literal("test"))
	for _, slot := range slots {
		if !p.stackAt(slot).Empty() {
			t.Fatalf("slot %d kept its contents", slot)
		}
	}
	if !p.bodyArmor.Empty() || !p.saddle.Empty() || p.carriedBuffer() != cursor || p.stackAt(slotCraftStart) != cursor {
		t.Fatal("equipment, inventory grid or cursor outside its death phase")
	}
	var ids []int32
	for _, e := range s.entities.All() {
		if !e.Item.Empty() {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	if len(ids) != len(want) {
		t.Fatalf("%d drops want %d", len(ids), len(want))
	}
	for i, id := range ids {
		e, ok := s.entities.Get(id)
		if !ok || e.Item != want[i] || e.PickupDelay != 40 || e.HasThrowerUUID || e.Thrower != 0 || e.ItemAge != 0 || e.X != 6.5 || e.Z != 8.5 || e.Y != 4+float64(float32(1.62)*float32(1.5))-float64(float32(.3)) || e.MotionY != float64(float32(.2)) || !(math.Hypot(e.MotionX, e.MotionZ) <= .500001) || e.Yaw < 0 || e.Yaw >= 360 {
			t.Fatalf("drop %d stack=%+v want=%+v pos=%v/%v/%v motion=%v/%v/%v yaw=%v delay=%d", id, e.Item, want[i], e.X, e.Y, e.Z, e.MotionX, e.MotionY, e.MotionZ, e.Yaw, e.PickupDelay)
		}
	}
}

func TestKeepInventoryPreservesCurses(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.gameRules["minecraft:keep_inventory"] = "true"
	p := placeSession(t, s, "Kept", 6.5, 4, 8.5)
	p.setMode(GameModeSurvival)
	it := ItemStack{ID: world.ItemIDs["leather_helmet"], Count: 1, Ench: "vanishing_curse:1"}
	p.setStack(slotArmorStart, it)
	p.setStack(slotMainStart, it)
	saddle := ItemStack{ID: world.ItemIDs["saddle"], Count: 1, Ench: "vanishing_curse:1"}
	p.saddle = saddle
	s.killPlayer(p, literal("test"))
	if p.stackAt(slotArmorStart) != it || p.stackAt(slotMainStart) != it || p.saddle != saddle {
		t.Fatal("keep_inventory lost a cursed item")
	}
	for _, e := range s.entities.All() {
		if !e.Item.Empty() {
			t.Fatalf("unexpected drop %+v", e.Item)
		}
	}
}
