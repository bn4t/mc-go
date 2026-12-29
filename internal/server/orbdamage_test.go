package server

import (
	"math"
	"path/filepath"
	"testing"

	"mc-go/internal/world"
)

func TestXPOrbDamageCounterAndInvulnerability(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)

	spawn := func() *Entity {
		return s.entities.Spawn(&Entity{
			Type:      mustEntityType("experience_orb"),
			Dim:       dimOverworld,
			X:         0.5,
			Y:         72,
			Z:         0.5,
			OrbValue:  7,
			OrbCount:  2,
			NoGravity: true,
		})
	}

	e := spawn()
	if e.OrbHP != 5 {
		t.Fatalf("default orb health = %d, want 5", e.OrbHP)
	}
	for _, want := range []int32{4, 3} {
		if !s.damageExperienceOrb(e, 0.25, "generic", 0) || e.OrbHP != want {
			t.Fatalf("after 0.25 hit: health=%d want=%d", e.OrbHP, want)
		}
	}
	if !s.damageExperienceOrb(e, 0, "generic", 0) || e.OrbHP != 3 {
		t.Fatalf("zero damage on health 3: health=%d want=3", e.OrbHP)
	}

	e.Invulnerable = true
	if s.damageExperienceOrb(e, 1, "generic", 0) || e.OrbHP != 3 {
		t.Fatalf("invulnerable orb accepted generic damage: health=%d", e.OrbHP)
	}
	if s.damageExperienceOrb(e, 1, "cactus", 0) || e.OrbHP != 3 {
		t.Fatalf("invulnerable orb accepted cactus damage: health=%d", e.OrbHP)
	}
	if !s.damageExperienceOrb(e, 1, "out_of_world", 0) || e.OrbHP != 2 {
		t.Fatalf("invulnerable orb rejected out_of_world: health=%d", e.OrbHP)
	}
	creative := &Session{server: s, sendCh: make(chan sendPkt, 8), done: make(chan struct{})}
	creative.entityID.Store(901)
	creative.setMode(GameModeSurvival)
	s.track(creative)
	t.Cleanup(func() { s.untrack(creative) })
	if s.damageExperienceOrb(e, 1, "generic", 901) || e.OrbHP != 2 {
		t.Fatalf("invulnerable orb accepted survival player damage: health=%d", e.OrbHP)
	}
	creative.setMode(GameModeCreative)
	if !s.damageExperienceOrb(e, 1, "generic", 901) || e.OrbHP != 1 {
		t.Fatalf("invulnerable orb rejected creative player damage: health=%d", e.OrbHP)
	}

	e.Invulnerable = false
	if !s.damageExperienceOrb(e, 1, "cactus", 0) {
		t.Fatal("lethal cactus hit rejected")
	}
	if _, ok := s.entities.GetPtr(e.ID); ok {
		t.Fatal("lethal orb survived")
	}
	if s.damageExperienceOrb(e, 0, "generic", 0) {
		t.Fatal("removed orb accepted damage")
	}

	// ExperienceOrb.hurtServer does not check mob_griefing (unlike ItemEntity).
	victim := spawn()
	mob := s.entities.Spawn(&Entity{Type: mustEntityType("zombie"), Dim: dimOverworld, Living: true})
	s.gameRules["minecraft:mob_griefing"] = "false"
	if !s.damageExperienceOrb(victim, 1, "mob_attack", mob.ID) || victim.OrbHP != 4 {
		t.Fatalf("mob_griefing=false blocked orb damage: health=%d", victim.OrbHP)
	}

	// Explicit Health:0 survives spawn and discards on 0 damage.
	zero := &Entity{Type: mustEntityType("experience_orb"), Dim: dimOverworld, X: 0.5, Y: 72, Z: 0.5, NoGravity: true}
	loadOrbSavedFields(zero, map[string]any{"Health": int16(0), "Value": int16(5), "Count": int32(1)})
	s.entities.Spawn(zero)
	if zero.OrbHP != 0 {
		t.Fatalf("loaded zero health became %d", zero.OrbHP)
	}
	if !s.damageExperienceOrb(zero, 0, "generic", 0) {
		t.Fatal("zero damage on zero-health orb rejected")
	}
	if _, ok := s.entities.GetPtr(zero.ID); ok {
		t.Fatal("zero-health orb survived zero damage")
	}
}

func TestXPOrbFireLavaCactusVoidAndAgeExpiry(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	w := s.dimWorld(dimOverworld)

	// Cactus contact above the 15/16 collision top.
	w.SetBlock(world.Pos{X: 4, Y: 72, Z: 0}, mkBlockState(t, "cactus", nil))
	cactusOrb := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 4.5, Y: 72.95, Z: 0.5, NoGravity: true, OrbValue: 3, OrbCount: 1,
	})
	for _, want := range []int32{4, 3, 2, 1} {
		s.entityInsideStep()
		if cactusOrb.OrbHP != want {
			t.Fatalf("cactus health=%d want=%d", cactusOrb.OrbHP, want)
		}
	}
	s.entityInsideStep()
	if _, ok := s.entities.GetPtr(cactusOrb.ID); ok {
		t.Fatal("orb survived 5th cactus tick")
	}

	// Fire block: tick 1 in_fire(1) + ignite(160) -> 4; tick 2 baseTick on_fire(1) + in_fire(1) -> 2.
	w.SetBlock(world.Pos{X: 2, Y: 71, Z: 0}, mkBlockState(t, "netherrack", nil))
	w.SetBlock(world.Pos{X: 2, Y: 72, Z: 0}, mkBlockState(t, "fire", nil))
	fireOrb := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 2.5, Y: 72.25, Z: 0.5, NoGravity: true, OrbValue: 3, OrbCount: 1,
	})
	s.itemTickStep()
	s.entityInsideStep()
	if fireOrb.OrbHP != 4 || fireOrb.FireTicks != 160 {
		t.Fatalf("fire tick 1: hp=%d fire=%d want 4/160", fireOrb.OrbHP, fireOrb.FireTicks)
	}
	s.itemTickStep()
	s.entityInsideStep()
	if fireOrb.OrbHP != 2 || fireOrb.FireTicks != 160 {
		t.Fatalf("fire tick 2: hp=%d fire=%d want 2/160", fireOrb.OrbHP, fireOrb.FireTicks)
	}
	s.entities.Remove(fireOrb.ID)

	// Soul fire: tick 1 in_fire(2) -> 3.
	w.SetBlock(world.Pos{X: 3, Y: 71, Z: 0}, mkBlockState(t, "soul_soil", nil))
	w.SetBlock(world.Pos{X: 3, Y: 72, Z: 0}, mkBlockState(t, "soul_fire", nil))
	soulOrb := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 3.5, Y: 72.25, Z: 0.5, NoGravity: true, OrbValue: 3, OrbCount: 1,
	})
	s.itemTickStep()
	s.entityInsideStep()
	if soulOrb.OrbHP != 3 {
		t.Fatalf("soul fire tick 1: hp=%d want 3", soulOrb.OrbHP)
	}
	s.entities.Remove(soulOrb.ID)

	// Lava: tick 1 lava(4) + ignite(300) -> 1; tick 2 skips on_fire in lava, lava(4) kills.
	w.SetBlock(world.Pos{X: 6, Y: 72, Z: 0}, mkBlockState(t, "lava", nil))
	lavaOrb := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 6.5, Y: 72.25, Z: 0.5, NoGravity: true, OrbValue: 3, OrbCount: 1,
	})
	s.itemTickStep()
	s.entityInsideStep()
	if lavaOrb.OrbHP != 1 || lavaOrb.FireTicks != 300 {
		t.Fatalf("lava tick 1: hp=%d fire=%d want 1/300", lavaOrb.OrbHP, lavaOrb.FireTicks)
	}
	// Reset position inside lava (orbLavaBounce hops upward) to verify tick 2 lethality.
	lavaOrb.Y = 72.25
	lavaOrb.MotionX, lavaOrb.MotionY, lavaOrb.MotionZ = 0, 0, 0
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(lavaOrb.ID); !ok || lavaOrb.OrbHP != 1 {
		t.Fatalf("baseTick should skip on_fire inside lava: ok=%v hp=%d", ok, lavaOrb.OrbHP)
	}
	lavaOrb.Y = 72.25
	s.entityInsideStep()
	if _, ok := s.entities.GetPtr(lavaOrb.ID); ok {
		t.Fatal("orb survived 2nd lava tick")
	}

	// Below-world void discard: Overworld minY=-64 -> threshold -128.
	safeVoid := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 10.5, Y: -128.0, Z: 0.5, NoGravity: true, OrbValue: 1, OrbCount: 1,
	})
	belowVoid := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 11.5, Y: -128.1, Z: 0.5, NoGravity: true, OrbValue: 1, OrbCount: 1,
	})
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(safeVoid.ID); !ok {
		t.Fatal("orb at exact minY-64 was discarded")
	}
	if _, ok := s.entities.GetPtr(belowVoid.ID); ok {
		t.Fatal("orb below minY-64 survived void")
	}

	// Age expiry at 6000 ticks.
	oldOrb := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 12.5, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 1, OrbCount: 1, ItemAge: 5998,
	})
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(oldOrb.ID); !ok || oldOrb.ItemAge != 5999 {
		t.Fatalf("age 5998->5999: ok=%v age=%d", ok, oldOrb.ItemAge)
	}
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(oldOrb.ID); ok {
		t.Fatal("orb at age 6000 survived")
	}
}

func TestXPOrbExplosionDamageAndImpulse(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	w := s.dimWorld(dimOverworld)
	// Stone wall at x=3 shields x=4.25 from blast at (2.5, 72, 0.5).
	for y := 70; y <= 75; y++ {
		for z := -2; z <= 2; z++ {
			w.SetBlock(world.Pos{X: 3, Y: y, Z: z}, mkBlockState(t, "stone", nil))
		}
	}

	open := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 1.5, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 5, OrbCount: 1,
	})
	shielded := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 4.25, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 5, OrbCount: 1,
	})
	invuln := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 2.5, Y: 73.5, Z: 0.5, NoGravity: true, Invulnerable: true, OrbValue: 5, OrbCount: 1,
	})

	src := s.entities.Spawn(&Entity{Type: mustEntityType("tnt"), Dim: dimOverworld, X: 2.5, Y: 72, Z: 0.5})
	s.gameRules["minecraft:mob_griefing"] = "false"
	s.explodeWith(entityExplosion(src), 2.5, 72, 0.5, 1, false, false, false)

	if _, ok := s.entities.GetPtr(open.ID); ok {
		t.Fatalf("open orb survived explosion with health %d", open.OrbHP)
	}
	if _, ok := s.entities.GetPtr(shielded.ID); !ok || shielded.OrbHP != 4 {
		t.Fatalf("shielded orb: ok=%v health=%d want 4", ok, shielded.OrbHP)
	}
	if _, ok := s.entities.GetPtr(invuln.ID); !ok || invuln.OrbHP != 5 || invuln.MotionY <= 0 {
		t.Fatalf("invulnerable orb: ok=%v hp=%d vy=%v", ok, invuln.OrbHP, invuln.MotionY)
	}
}

func TestXPOrbMergeScanCadenceAndRange(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)

	// Spawn orb A, 39 marker fillers, then orb B (ID diff = 40 -> mergeable),
	// and 39 fillers + orb C at dx=1.0 (touching, not overlapping inflate(0.5)).
	a := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 0.5, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 7, OrbCount: 2, ItemAge: 500, OrbHP: 4,
	})
	for i := 0; i < 39; i++ {
		s.entities.Spawn(&Entity{Type: mustEntityType("marker"), Dim: dimOverworld, X: 0.5, Y: 72, Z: 0.5})
	}
	b := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 1.4, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 7, OrbCount: 3, ItemAge: 120, OrbHP: 5,
	})
	for i := 0; i < 39; i++ {
		s.entities.Spawn(&Entity{Type: mustEntityType("marker"), Dim: dimOverworld, X: 0.5, Y: 72, Z: 0.5})
	}
	far := s.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: dimOverworld,
		X: 1.5, Y: 72, Z: 0.5, NoGravity: true, OrbValue: 7, OrbCount: 1, ItemAge: 10,
	})

	// First tick: TickCount advances 0 -> 1, so TickCount%20 == 1 fires scanForMerges
	// regardless of ItemAge (500).
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(b.ID); ok {
		t.Fatal("orb within inflate(0.5) (dx=0.9 < 1.0) did not merge on first tick")
	}
	if _, ok := s.entities.GetPtr(far.ID); !ok {
		t.Fatal("orb at exact boundary dx=1.0 merged unexpectedly")
	}
	if a.OrbCount != 5 || a.ItemAge != 121 || a.OrbHP != 4 {
		t.Fatalf("merged survivor: count=%d age=%d hp=%d want 5/121/4", a.OrbCount, a.ItemAge, a.OrbHP)
	}
}

func TestXPOrbNativeRegionRoundTripAndColdPark(t *testing.T) {
	original := nativeSaveTestServer(t)
	d := original.dims[dimOverworld]

	// Put a lava block under the cold orb to prove parked orbs do not burn before activation.
	d.w.SetBlock(world.Pos{X: 8, Y: 72, Z: 8}, mkBlockState(t, "lava", nil))

	orbA := original.entities.Spawn(&Entity{
		Type: mustEntityType("experience_orb"), Dim: d.name,
		X: 8.5, Y: 72.25, Z: 8.5,
		MotionX: 0.125, MotionY: -0.05, MotionZ: 0.25,
		NoGravity: true, Silent: true,
		OrbValue: 7, OrbCount: 3, ItemAge: 120, OrbHP: 4, FireTicks: 100,
	})
	orbZero := &Entity{
		Type: mustEntityType("experience_orb"), Dim: d.name,
		X: 9.5, Y: 72.25, Z: 8.5,
		NoGravity: true, Invulnerable: true,
	}
	loadOrbSavedFields(orbZero, map[string]any{"Health": int16(0), "Age": int16(5990), "Value": int16(11), "Count": int32(2)})
	original.entities.Spawn(orbZero)

	if err := original.SaveWorld(); err != nil {
		t.Fatalf("SaveWorld: %v", err)
	}

	rows, err := world.LoadEntityRegions(world.DimensionDir(original.WorldDir, d.name))
	if err != nil {
		t.Fatalf("LoadEntityRegions: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("saved entity rows = %d, want 2", len(rows))
	}

	restored := nativeSaveTestServer(t)
	restored.WorldDir = original.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	restored.parkNativeRootsOwned()

	// While parked, ticking and block-inside passes must leave both orbs untouched.
	restored.itemTickStep()
	restored.entityInsideStep()

	byUUID := map[[16]byte]*Entity{}
	for _, cp := range restored.entities.All() {
		if e, ok := restored.entities.GetPtr(cp.ID); ok {
			byUUID[e.UUID] = e
		}
	}
	gotA, gotZero := byUUID[orbA.UUID], byUUID[orbZero.UUID]
	if gotA == nil || gotZero == nil {
		t.Fatalf("restored orbs missing: gotA=%v gotZero=%v", gotA != nil, gotZero != nil)
	}
	if !gotA.Dormant || !gotA.awaitingColumn || !gotZero.Dormant || !gotZero.awaitingColumn {
		t.Fatalf("restored orbs were not parked dormant: A=%v/%v Z=%v/%v", gotA.Dormant, gotA.awaitingColumn, gotZero.Dormant, gotZero.awaitingColumn)
	}
	if gotA.OrbHP != 4 || gotA.ItemAge != 120 || gotA.OrbValue != 7 || gotA.OrbCount != 3 || gotA.FireTicks != 100 || !gotA.NoGravity || !gotA.Silent || math.Abs(gotA.MotionX-0.125) > 1e-12 {
		t.Fatalf("orbA mismatch after cold restore: hp=%d age=%d val=%d cnt=%d fire=%d ng=%v silent=%v vx=%v",
			gotA.OrbHP, gotA.ItemAge, gotA.OrbValue, gotA.OrbCount, gotA.FireTicks, gotA.NoGravity, gotA.Silent, gotA.MotionX)
	}
	if gotZero.OrbHP != 0 || gotZero.ItemAge != 5990 || gotZero.OrbValue != 11 || gotZero.OrbCount != 2 || !gotZero.Invulnerable {
		t.Fatalf("orbZero mismatch after cold restore: hp=%d age=%d val=%d cnt=%d invuln=%v",
			gotZero.OrbHP, gotZero.ItemAge, gotZero.OrbValue, gotZero.OrbCount, gotZero.Invulnerable)
	}

	// Activate chunk (0, 0), damage orbA, remove orbZero, and verify tombstone on re-save.
	restored.activateNativeWindowOwned(restored.dims[d.name], [][2]int{{0, 0}})
	if gotA.Dormant || gotZero.Dormant {
		t.Fatal("activated orbs remained dormant")
	}
	if !restored.damageExperienceOrb(gotA, 1, "generic", 0) || gotA.OrbHP != 3 {
		t.Fatalf("post-restore damage failed: hp=%d", gotA.OrbHP)
	}
	if !restored.damageExperienceOrb(gotZero, 0, "generic_kill", 0) {
		t.Fatal("generic_kill on invulnerable zero-health orb rejected")
	}
	if _, ok := restored.entities.GetPtr(gotZero.ID); ok {
		t.Fatal("killed zero-health orb survived")
	}
	if err := restored.SaveWorld(); err != nil {
		t.Fatalf("second SaveWorld: %v", err)
	}

	finalSrv := nativeSaveTestServer(t)
	finalSrv.WorldDir = filepath.Clean(original.WorldDir)
	if err := finalSrv.LoadWorld(); err != nil {
		t.Fatalf("second LoadWorld: %v", err)
	}
	finalEnts := finalSrv.entities.All()
	if len(finalEnts) != 1 || finalEnts[0].UUID != orbA.UUID || finalEnts[0].OrbHP != 3 || finalEnts[0].OrbValue != 7 || finalEnts[0].OrbCount != 3 {
		t.Fatalf("unexpected final restored entities: %+v", finalEnts)
	}
}
