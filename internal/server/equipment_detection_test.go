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

func TestEquipmentRevisionCache(t *testing.T) {
	s := simulationTestServer(t)
	p := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld})
	q := survivalSession(t, s, "Holder")
	q.setEntityID(p.ID)
	q.setSlot(slotHotbarStart, world.ItemIDs["iron_sword"], 1)
	q.setSlot(slotHotbarStart+1, world.ItemIDs["stone"], 64)
	s.detectEquipmentUpdates(q)
	if q.equipSettledOK {
		t.Fatal("settled before first stable pass")
	}
	s.detectEquipmentUpdates(q)
	if !q.equipSettledOK || q.equipSettledRev == 0 || q.equipSettledBody != p.ID || q.equipSettledHeld != 0 {
		t.Fatalf("cache not populated: ok=%v rev=%d body=%d held=%d", q.equipSettledOK, q.equipSettledRev, q.equipSettledBody, q.equipSettledHeld)
	}
	if q.heldAttackDamage() != 6 {
		t.Fatalf("sword damage = %g, want 6", q.heldAttackDamage())
	}
	// An unrelated dirty attribute still flushes while equipment is cached.
	p.markAttrDirty("movement_speed")
	s.detectEquipmentUpdates(q)
	if len(p.AttrsDirty) != 0 {
		t.Fatal("dirty attribute skipped while equipment cached")
	}
	// Switching held slot invalidates the cached settled state immediately.
	q.held.Store(1)
	s.detectEquipmentUpdates(q)
	if q.heldAttackDamage() != 1 {
		t.Fatalf("switched hand damage = %g, want 1", q.heldAttackDamage())
	}
	s.detectEquipmentUpdates(q)
	if !q.equipSettledOK || q.equipSettledHeld != 1 {
		t.Fatal("cache did not re-settle after hand switch")
	}
	// A locked inventory mutation advances invMu.revision and invalidates cache.
	q.setSlot(slotHotbarStart+1, world.ItemIDs["diamond_sword"], 1)
	s.detectEquipmentUpdates(q)
	if q.heldAttackDamage() != 7 {
		t.Fatalf("updated stack damage = %g, want 7", q.heldAttackDamage())
	}
	s.detectEquipmentUpdates(q)
	if !q.equipSettledOK {
		t.Fatal("cache did not re-settle after locked write")
	}
	// Replacing the player entity (respawn) invalidates the cached body ID.
	p2 := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld})
	q.setEntityID(p2.ID)
	s.detectEquipmentUpdates(q)
	if !p2.playerEquipmentAttrsInit || !p2.playerArmorAttrsInit {
		t.Fatal("respawned body skipped equipment attribute init")
	}
	if q.heldAttackDamage() != 7 {
		t.Fatalf("respawned body damage = %g, want 7", q.heldAttackDamage())
	}
	// A concurrent locked writer must stay race-free with detectEquipmentUpdates.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := int32(1); i <= 64; i++ {
			q.invMu.Lock()
			q.inv[slotHotbarStart+1].Count = i
			q.invMu.Unlock()
		}
	}()
	for range 64 {
		s.detectEquipmentUpdates(q)
	}
	<-done
	s.detectEquipmentUpdates(q)
	if q.lastEquip[equipMainHand].Count != 64 {
		t.Fatalf("final count = %d, want 64", q.lastEquip[equipMainHand].Count)
	}
}

func BenchmarkDetectEquipmentUpdates(b *testing.B) {
	const n = 1000
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	players := make([]*Session, n)
	for i := range n {
		q := &Session{server: s, ver: LatestVersion(), done: make(chan struct{})}
		q.initOutbound()
		q.setSlot(slotHotbarStart, world.ItemIDs["stone"], 64)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: q})
		q.entityID.Store(e.ID)
		s.detectEquipmentUpdates(q)
		s.detectEquipmentUpdates(q)
		players[i] = q
	}
	for _, mode := range []string{"compare", "cached"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, q := range players {
					if mode == "compare" {
						q.equipSettledOK = false
					}
					s.detectEquipmentUpdates(q)
				}
			}
		})
	}
}

