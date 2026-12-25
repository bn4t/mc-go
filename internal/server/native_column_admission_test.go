package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestNativeColumnFirstAdmission(t *testing.T) {
	s := nativeSaveTestServer(t)
	gold, _ := world.ItemID("gold_ingot")
	seed := func(x float64) *Entity {
		return s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("item"), X: x, Y: 2, Z: -.5, Item: ItemStack{ID: gold, Count: 1}, ItemAge: 39, PickupDelay: 1, ItemHP: 5})
	}
	m := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("piglin"), Living: true, Health: 16, NoAI: true, PersistenceRequired: true, CanPickUpLoot: true, X: -.5, Y: 2, Z: -.5,
		Effects: map[int32]mobEffectInst{effectSpeed: {expiry: 17, amplifier: 1, hidden: &mobEffectInst{expiry: 58}}}})
	a, b, f := seed(-.5), seed(16.5), seed(-48.5)
	if err := s.saveEntityRegions(s.dims[dimOverworld]); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	d := cold.dims[dimOverworld]
	cold.forceLoadSet(dimOverworld)[chunkLong(-4, -1)] = true
	if err := cold.restoreEntities(d); err != nil {
		t.Fatal(err)
	}
	cold.parkNativeRootsOwned()
	byUUID := func(src *Entity) *Entity {
		t.Helper()
		for _, e := range cold.entities.Live() {
			if e.UUID == src.UUID {
				return e
			}
		}
		t.Fatalf("lost %x", src.UUID)
		return nil
	}
	m, a, b, f = byUUID(m), byUUID(a), byUUID(b), byUUID(f)
	if f.Dormant || f.awaitingColumn || !m.Dormant || !a.Dormant || !b.Dormant {
		t.Fatalf("bad initial visibility for forced %t, collector %t, items %t and %t", f.Dormant, m.Dormant, a.Dormant, b.Dormant)
	}
	cold.difficulty = DifficultyNormal
	cold.gameRules["minecraft:mob_griefing"] = "true"
	tick := func() {
		cold.clock.count++
		cold.mobTickWithItems(cold.itemTickBeforeMobs(true))
		cold.mobEffectTickStep()
	}
	for range 24 {
		tick()
	}
	cold.wakeDormant(dimOverworld)
	cold.activateNativeWindowOwned(d, [][2]int{{0, 0}, {-1, 0}})
	if !m.Dormant || !a.Dormant || !b.Dormant || a.ItemAge != 39 || a.PickupDelay != 1 || b.ItemAge != 39 || m.TickCount != 0 || f.ItemAge != 63 || f.PickupDelay != 0 {
		t.Fatalf("cold item %d/%d, neighbor %d, mob ticks %d, forced %d/%d", a.ItemAge, a.PickupDelay, b.ItemAge, m.TickCount, f.ItemAge, f.PickupDelay)
	}
	if err := cold.saveEntityRegions(d); err != nil {
		t.Fatal(err)
	}
	regions, err := world.LoadEntityRegionChunks(world.DimensionDir(cold.WorldDir, dimOverworld))
	if err != nil {
		t.Fatal(err)
	}
	rows := regions[[2]int32{-1, -1}]
	if len(rows) != 2 || rows[0]["id"] != "minecraft:piglin" || rows[1]["id"] != "minecraft:item" || rows[1]["Age"] != int16(39) || rows[1]["PickupDelay"] != int16(1) {
		t.Fatalf("parked native save %v", rows)
	}
	effect := mobEffectsFromNBT(rows[0]["active_effects"], 0)[effectSpeed]
	if effect.expiry != 17 || effect.hidden == nil || effect.hidden.expiry != 58 {
		t.Fatalf("parked effect %+v", effect)
	}
	cold.activateNativeWindowOwned(d, [][2]int{{-1, -1}})
	check := func() {
		t.Helper()
		effect := m.Effects[effectSpeed]
		if m.Dormant || a.Dormant || !b.Dormant || effect.expiry != 41 || effect.hidden == nil || effect.hidden.expiry != 82 {
			t.Fatalf("activation changed deadlines or neighboring state: %+v", effect)
		}
	}
	check()
	tick()
	cold.activateNativeWindowOwned(d, [][2]int{{-1, -1}})
	check()
	if a.ItemAge != 40 || a.PickupDelay != 0 || !mobSlotStack(m, equipOffHand).Empty() {
		t.Fatalf("first frame %d/%d", a.ItemAge, a.PickupDelay)
	}
	tick()
	if _, remaining := cold.entities.GetPtr(a.ID); remaining || mobSlotStack(m, equipOffHand) != (ItemStack{ID: gold, Count: 1}) {
		t.Fatal("expected pickup on second admitted tick")
	}
	cold.runForceLoad("", []string{"add", "16", "-1"})
	if b.Dormant || b.awaitingColumn || b.ItemAge != 39 {
		t.Fatal("new forced column failed to admit the neighbor at its saved age")
	}
	tick()
	if b.ItemAge != 40 || b.PickupDelay != 0 {
		t.Fatal("forced item did not resume")
	}
}
