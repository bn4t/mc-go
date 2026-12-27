package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestEquipmentBaselines(t *testing.T) {
	s := simulationTestServer(t)
	p := s.entities.Spawn(&Entity{Type: mustEntityType("player")})
	q := &Session{server: s}
	q.entityID.Store(p.ID)
	stack := func(name string) ItemStack { return ItemStack{ID: world.ItemIDs[name], Count: 1} }
	q.inv[slotHotbarStart] = stack("iron_sword")
	q.inv[slotHotbarStart+1] = stack("stone")
	q.inv[slotArmorStart] = stack("iron_helmet")
	q.inv[slotArmorStart+1] = stack("iron_chestplate")
	q.inv[slotArmorStart+2] = stack("iron_leggings")
	q.inv[slotArmorStart+3] = stack("iron_boots")
	q.inv[slotOffhand] = stack("torch")
	q.bodyArmor = stack("wolf_armor")
	q.saddle = stack("saddle")
	check := func(want bool, what string) {
		t.Helper()
		if q.equipmentSettled(p) != want {
			t.Fatal(what, "settled", !want)
		}
	}
	check(false, "before first delta")
	s.detectEquipmentUpdates(q)
	check(true, "complete")
	// The visible slots and the held and armor modifier inputs can be
	// published at different points in an admission or respawn.
	for i := range q.lastEquip {
		q.lastEquip[i].Count++
		check(false, "stale wire slot")
		q.lastEquip[i].Count--
	}
	for i := range p.playerArmorStacks {
		p.playerArmorStacks[i].Count++
		check(false, "stale armor slot")
		p.playerArmorStacks[i].Count--
	}
	p.playerAttributeStack.Count++
	check(false, "stale hand")
	p.playerAttributeStack.Count--
	check(true, "restored")
	q.held.Store(1)
	check(false, "selection")
	s.detectEquipmentUpdates(q)
	check(true, "switched")
	q.held.Store(0)
	s.publishPlayerEquipment(q, true)
	check(false, "wire leads hand")
	s.detectEquipmentUpdates(q)
	if q.heldAttackDamage() != 6 {
		t.Fatal("sword skipped")
	}
	delete(p.AttrMods["attack_damage"], "minecraft:base_attack_damage")
	s.detectEquipmentUpdates(q)
	if q.heldAttackDamage() != 1 {
		t.Fatal("reapplied removal")
	}
	p.playerEquipmentAttrsInit = false
	check(false, "new hand snapshot")
	s.detectEquipmentUpdates(q)
	if q.heldAttackDamage() != 6 {
		t.Fatal("fresh body missed sword")
	}
	p.playerArmorAttrsInit = false
	check(false, "new armor snapshot")
	s.detectEquipmentUpdates(q)
	q.inv[slotArmorStart].Damage++
	check(false, "damage")
	s.updatePlayerArmorAttributes(q)
	check(false, "wire lags armor")
	s.detectEquipmentUpdates(q)
	check(true, "damage published")
	q.inv[slotArmorStart].patchOrder = "ignored"
	check(true, "same components")
	q.held.Store(-1)
	check(false, "invalid slot")
}

func TestEquipmentNestedComparison(t *testing.T) {
	a := ItemStack{ID: world.ItemIDs["shulker_box"], Count: 1, Contents: new([shulkerSlots]ItemStack)}
	a.Contents[0] = ItemStack{ID: world.ItemIDs["potion"], Count: 1, PotionScaleSet: true}
	b := a
	// A pointer shortcut must not hide a difference that the existing
	// full comparison can detect, even for non-reflexive input.
	for _, scale := range []float32{1, float32(math.NaN())} {
		a.Contents[0].PotionScale = scale
		if got, want := sameEquipmentStack(&a, &b), equipMatch(a, b); got != want {
			t.Fatalf("scale %v got %v want %v", scale, got, want)
		}
	}
}

func TestEquipmentSoulSpeedRefresh(t *testing.T) {
	s := simulationTestServer(t)
	q := survivalSession(t, s, "Walker")
	p := s.entities.Spawn(&Entity{Type: mustEntityType("player")})
	q.setEntityID(p.ID)
	q.inv[slotArmorStart+3] = ItemStack{ID: world.ItemIDs["diamond_boots"], Count: 1, Ench: "soul_speed:1"}
	s.world.SetBlock(world.Pos{X: 1, Y: 10}, world.BlockStateMust("soul_sand"))
	s.world.SetBlock(world.Pos{Y: 10}, world.Stone)
	for i, start := range []int{0, 1, 0, 1} {
		q.setPos(float64(start)+.5, 10.875, .5, 0, 0, true)
		if i > 0 && !q.equipmentSettled(p) {
			t.Fatal("unexpected equipment change")
		}
		s.detectEquipmentUpdates(q)
		_, active := p.AttrMods["movement_speed"][soulSpeedModifier]
		if active != (start == 1) || p.playerSoulSpeed.active != active {
			t.Fatalf("step %d active %t", i, active)
		}
	}
	q.inv[slotArmorStart+3] = ItemStack{}
	s.detectEquipmentUpdates(q)
	if p.playerSoulSpeed.active || p.playerSoulSpeed.level != 0 {
		t.Fatal("boots removed")
	}
}
