package server

import (
	"fmt"
	"sync"
	"testing"

	"mc-go/internal/world"
)

func TestSectionFlagsAndInsideEffectTablesMatchOwners(t *testing.T) {
	rules := randRules()
	flagsTable := sectionFlagsTable()
	ruleIdx, ruleList := randRuleTables()
	insideTbl := insideEffectTable()
	n := world.StateCount()
	if len(flagsTable) != n || len(ruleIdx) != n || len(insideTbl) != n {
		t.Fatalf("table lengths (%d, %d, %d) != StateCount %d", len(flagsTable), len(ruleIdx), len(insideTbl), n)
	}
	for id := 0; id < n; id++ {
		b := world.Block(id)
		if b == world.Air {
			if flagsTable[id] != 0 || ruleIdx[id] != 0 || insideTbl[id] != insideNone {
				t.Fatalf("air state %d has non-zero table entry", id)
			}
			continue
		}
		name, ok := world.StateOwner(b)
		if !ok {
			if flagsTable[id] != 0 || ruleIdx[id] != 0 || insideTbl[id] != insideNone {
				t.Fatalf("unknown state %d has non-zero table entry", id)
			}
			continue
		}
		_, hasRule := rules[name]
		var wantFlags uint8
		if hasRule {
			wantFlags |= secTickable
		}
		if !lightPassable[name] {
			wantFlags |= secOpaque
		}
		if flagsTable[id] != wantFlags {
			t.Fatalf("state %d (%s): flags=%d want %d", id, name, flagsTable[id], wantFlags)
		}
		if (ruleIdx[id] != 0) != hasRule {
			t.Fatalf("state %d (%s): ruleIdx=%d hasRule=%t", id, name, ruleIdx[id], hasRule)
		}
		if ruleIdx[id] != 0 && ruleList[ruleIdx[id]] == nil {
			t.Fatalf("state %d (%s): nil rule at index %d", id, name, ruleIdx[id])
		}
		var wantInside uint8
		switch name {
		case "tripwire":
			wantInside = insideTripwire
		case "powder_snow":
			wantInside = insidePowderSnow
		case "cactus":
			wantInside = insideCactus
		case "fire":
			wantInside = insideFire
		case "soul_fire":
			wantInside = insideSoulFire
		case "frogspawn":
			wantInside = insideFrogspawn
		case "lava":
			wantInside = insideLava
		case "lava_cauldron":
			wantInside = insideLavaCauldron
		case "water":
			wantInside = insideWater
		case "bubble_column":
			wantInside = insideBubbleColumn
		case "water_cauldron":
			wantInside = insideWaterCauldron
		case "powder_snow_cauldron":
			wantInside = insidePowderSnowCauldron
		}
		if insideTbl[id] != wantInside {
			t.Fatalf("state %d (%s): inside=%d want %d", id, name, insideTbl[id], wantInside)
		}
	}
}

func TestRandomTickPrecipitationAndRNGParity(t *testing.T) {
	// 1. Dry plains: skipPrecip must produce bit-for-bit identical RNG seed
	// as running the explicit 1/48 roll + 2 draws (x, z) across the active 5x5 chunks.
	t.Run("DryPlainsExactRNG", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationDistance = 2
		d := s.dims[dimOverworld]
		d.biome = "minecraft:plains"
		s.weatherRaining.Store(false)
		// Clear grass in all 5x5 chunks around (0,0) so zero random-tick rules
		// fire and RNG draws come strictly from the precipitation rolls.
		stone, _ := world.BlockStateOf("stone", nil)
		for cx := -2; cx <= 2; cx++ {
			for cz := -2; cz <= 2; cz++ {
				for lx := 0; lx < 16; lx++ {
					for lz := 0; lz < 16; lz++ {
						d.w.SetBlock(world.Pos{X: cx*16 + lx, Y: -61, Z: cz*16 + lz}, stone)
					}
				}
			}
		}
		s.simulationAction(func() {
			q := entityViewer(t, s, 776, "DryRNG")
			q.setPos(8.5, -60, 8.5, 0, 0, true)
			for cx := -2; cx <= 2; cx++ {
				for cz := -2; cz <= 2; cz++ {
					s.warmSectionFlags(d, cx, cz)
				}
			}
			const seed uint64 = 0x123456789abcdef0
			s.rng = newRandState(seed)
			ref := newRandState(seed)
			const speed = 3
			const numChunks = 25
			for range 64 {
				s.randomTickStep()
				for range numChunks {
					for range speed {
						if ref.intn(48) == 0 {
							_ = ref.intn(16)
							_ = ref.intn(16)
						}
					}
				}
			}
			if got, want := s.rng.seed.Load(), ref.seed.Load(); got != want {
				t.Fatalf("RNG seed diverged in dry plains: got %#x want %#x", got, want)
			}
		})
	})

	// 2. Rainy desert: no precipitation in desert, so cauldron double must NOT
	// be drawn (still exactly 2 draws per 1/48 hit).
	t.Run("RainyDesertExactRNG", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationDistance = 2
		d := s.dims[dimOverworld]
		d.biome = "minecraft:desert"
		s.weatherRaining.Store(true)
		stone, _ := world.BlockStateOf("stone", nil)
		for cx := -2; cx <= 2; cx++ {
			for cz := -2; cz <= 2; cz++ {
				for lx := 0; lx < 16; lx++ {
					for lz := 0; lz < 16; lz++ {
						d.w.SetBlock(world.Pos{X: cx*16 + lx, Y: -61, Z: cz*16 + lz}, stone)
					}
				}
			}
		}
		s.simulationAction(func() {
			q := entityViewer(t, s, 776, "DesertRNG")
			q.setPos(8.5, -60, 8.5, 0, 0, true)
			for cx := -2; cx <= 2; cx++ {
				for cz := -2; cz <= 2; cz++ {
					s.warmSectionFlags(d, cx, cz)
				}
			}
			const seed uint64 = 0xfeedfacecafebeef
			s.rng = newRandState(seed)
			ref := newRandState(seed)
			const numChunks = 25
			for range 64 {
				s.randomTickStep()
				for range numChunks {
					for range 3 {
						if ref.intn(48) == 0 {
							_ = ref.intn(16)
							_ = ref.intn(16)
						}
					}
				}
			}
			if got, want := s.rng.seed.Load(), ref.seed.Load(); got != want {
				t.Fatalf("RNG seed diverged in rainy desert: got %#x want %#x", got, want)
			}
		})
	})

	// 3. Uniform rainy snowy_plains: compare tickPrecipitationUniform against
	// tickPrecipitation for identical seed, ice freezing, snow piling, and cauldron.
	t.Run("UniformVsGeneralPrecipitation", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			biome   string
			raining bool
		}{
			{"SnowyDry", "minecraft:snowy_plains", false},
			{"SnowyRain", "minecraft:snowy_plains", true},
			{"PlainsRain", "minecraft:plains", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setup := func() (*Server, *dimension) {
					s := simulationTestServer(t)
					d := s.dims[dimOverworld]
					d.biome = tc.biome
					s.weatherRaining.Store(tc.raining)
					water, _ := world.BlockStateOf("water", map[string]string{"level": "0"})
					cauldron, _ := world.BlockStateOf("cauldron", nil)
					for x := 0; x < 16; x++ {
						for z := 0; z < 16; z++ {
							switch (x + z) % 3 {
							case 0:
								d.w.SetBlock(world.Pos{X: x, Y: -61, Z: z}, water)
							case 1:
								d.w.SetBlock(world.Pos{X: x, Y: -61, Z: z}, cauldron)
							}
						}
					}
					return s, d
				}
				sGen, dGen := setup()
				sUni, dUni := setup()
				const seed uint64 = 0x55aa55aa11223344
				sGen.rng = newRandState(seed)
				sUni.rng = newRandState(seed)
				clim := biomeClimates[tc.biome]
				sea := int(dUni.seaLevel)
				canFreeze := clim.precip && adjustedTemp(clim.temp, dUni.minY+dUni.height-1, sea) < 0.15
				canSnow := clim.precip && adjustedTemp(clim.temp, dUni.minY+dUni.height, sea) < 0.15
				maxAcc := sUni.gameRuleInt("minecraft:max_snow_accumulation_height")
				sGen.simulationAction(func() {
					for range 400 {
						sGen.tickPrecipitation(dGen, 0, 0)
					}
				})
				sUni.simulationAction(func() {
					for range 400 {
						sUni.tickPrecipitationUniform(dUni, 0, 0, clim, tc.raining, canFreeze, canSnow, maxAcc)
					}
				})
				if sGen.rng.seed.Load() != sUni.rng.seed.Load() {
					t.Fatalf("seed mismatch: general=%#x uniform=%#x", sGen.rng.seed.Load(), sUni.rng.seed.Load())
				}
				for x := 0; x < 16; x++ {
					for z := 0; z < 16; z++ {
						for y := -61; y <= -59; y++ {
							p := world.Pos{X: x, Y: y, Z: z}
							if g, u := dGen.w.GetBlock(p), dUni.w.GetBlock(p); g != u {
								t.Fatalf("block mismatch at %v: general=%d uniform=%d", p, g, u)
							}
						}
					}
				}
			})
		}
	})

	// 4. /fillbiome override inside plains must still freeze water when not raining.
	t.Run("FillbiomeOverrideFreezesInDryPlains", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationDistance = 2
		d := s.dims[dimOverworld]
		d.biome = "minecraft:plains"
		s.weatherRaining.Store(false)
		water, _ := world.BlockStateOf("water", map[string]string{"level": "0"})
		d.biomesMu.Lock()
		if d.biomes == nil {
			d.biomes = map[[3]int]string{}
		}
		for x := 0; x < 16; x++ {
			for z := 0; z < 16; z++ {
				d.w.SetBlock(world.Pos{X: x, Y: -61, Z: z}, water)
				d.biomes[[3]int{x >> 2, (-61) >> 2, z >> 2}] = "minecraft:snowy_plains"
			}
		}
		d.biomesRev++
		d.biomesMu.Unlock()
		s.simulationAction(func() {
			q := entityViewer(t, s, 776, "FillFreeze")
			q.setPos(8.5, -60, 8.5, 0, 0, true)
			s.rng = newRandState(42)
			for range 200 {
				s.randomTickStep()
			}
		})
		frozen := 0
		for x := 0; x < 16; x++ {
			for z := 0; z < 16; z++ {
				if name, _ := world.StateOwner(d.w.GetBlock(world.Pos{X: x, Y: -61, Z: z})); name == "ice" {
					frozen++
				}
			}
		}
		if frozen == 0 {
			t.Fatal("expected /fillbiome snowy_plains override to freeze water even when not raining")
		}
	})

	// 5. Turf rule + cropLit parity (spread to dirt + snowy grass under snow + shade decay).
	t.Run("TurfSpreadAndCropLit", func(t *testing.T) {
		s := simulationTestServer(t)
		d := s.dims[dimOverworld]
		d.skylight = true
		grass, _ := world.BlockStateOf("grass_block", map[string]string{"snowy": "false"})
		dirt, _ := world.BlockStateOf("dirt", nil)
		stone, _ := world.BlockStateOf("stone", nil)
		snow, _ := world.BlockStateOf("snow", map[string]string{"layers": "1"})
		src := world.Pos{X: 4, Y: -61, Z: 4}
		dstNormal := world.Pos{X: 5, Y: -61, Z: 4}
		dstSnowy := world.Pos{X: 3, Y: -61, Z: 4}
		shaded := world.Pos{X: 10, Y: -61, Z: 10}
		d.w.SetBlock(src, grass)
		d.w.SetBlock(dstNormal, dirt)
		d.w.SetBlock(dstSnowy, dirt)
		d.w.SetBlock(posAbove(dstSnowy, 1), snow)
		d.w.SetBlock(shaded, grass)
		d.w.SetBlock(posAbove(shaded, 1), stone)
		s.simulationAction(func() {
			s.rng = newRandState(99)
			for range 64 {
				s.randomTickBlock(d, src)
			}
			s.randomTickBlock(d, shaded)
		})
		if name, _ := world.StateOwner(d.w.GetBlock(dstNormal)); name != "grass_block" {
			t.Fatalf("dstNormal=%s want grass_block", name)
		}
		sb := d.w.GetBlock(dstSnowy)
		if name, _ := world.StateOwner(sb); name != "grass_block" {
			t.Fatalf("dstSnowy=%s want grass_block", name)
		}
		if snowy, _ := world.StateProperty(sb, "snowy"); snowy != "true" {
			t.Fatalf("dstSnowy snowy=%q want true", snowy)
		}
		if name, _ := world.StateOwner(d.w.GetBlock(shaded)); name != "dirt" {
			t.Fatalf("shaded=%s want dirt", name)
		}
	})
}

func TestPlayerFluidAndEntityInsideParity(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	s.simulationAction(func() {
		q := entityViewer(t, s, 776, "InsideTest")
		q.gameMode = GameModeSurvival
		q.spawned.Store(true)
		q.active.Store(true)
		q.setPos(8.5, -60, 8.5, 0, 0, true)
		pe, _ := s.entities.GetPtr(q.entityID.Load())
		pe.X, pe.Y, pe.Z = 8.5, -60, 8.5

		// Warm playerTerrain on clean flat ground: verify zero spurious effects.
		q.terrain.prepare(d.w, 8.5, -60, 8.5)
		if q.terrain.count < 0 || !q.terrain.dry {
			t.Fatalf("expected warm dry terrain, got count=%d dry=%t", q.terrain.count, q.terrain.dry)
		}
		startHP := q.health
		s.playerFluidTickStep()
		s.entityInsideStep()
		if q.health != startHP || q.inWater || q.inLava || q.fireTicks > 0 || q.airSupply != defaultAirSupply || pe.TicksFrozen != 0 {
			t.Fatalf("unexpected clean-air effect: hp=%v water=%t lava=%t fire=%d air=%d frozen=%d",
				q.health, q.inWater, q.inLava, q.fireTicks, q.airSupply, pe.TicksFrozen)
		}

		// 1. Place stone at eye level -> stamp invalidates, suffocation hits.
		stone, _ := world.BlockStateOf("stone", nil)
		eyePos := world.Pos{X: 8, Y: -59, Z: 8}
		d.w.SetBlock(eyePos, stone)
		s.playerFluidTickStep()
		if q.health >= startHP {
			t.Fatalf("expected suffocation damage after placing stone at eyes (hp=%v)", q.health)
		}
		d.w.SetBlock(eyePos, world.Air)
		q.health = startHP
		q.invulnTicks = 0

		// 2. Place water at eyes -> drains airSupply.
		water, _ := world.BlockStateOf("water", map[string]string{"level": "0"})
		d.w.SetBlock(eyePos, water)
		s.playerFluidTickStep()
		if q.airSupply >= defaultAirSupply {
			t.Fatalf("expected eye water to drain airSupply, got %d", q.airSupply)
		}
		d.w.SetBlock(eyePos, world.Air)
		q.airSupply = defaultAirSupply

		// 3. Place powder_snow at feet -> accrues TicksFrozen + frost modifier.
		powder, _ := world.BlockStateOf("powder_snow", nil)
		feetPos := world.Pos{X: 8, Y: -60, Z: 8}
		d.w.SetBlock(feetPos, powder)
		s.playerFluidTickStep()
		s.entityInsideStep()
		if !pe.IsInPowderSnow || pe.TicksFrozen <= 0 {
			t.Fatalf("expected powder snow freezing, got inPowder=%t ticks=%d", pe.IsInPowderSnow, pe.TicksFrozen)
		}
		if _, hasFrost := pe.AttrMods["movement_speed"]["minecraft:powder_snow"]; !hasFrost {
			t.Fatal("expected frost movement_speed modifier while frozen")
		}
		d.w.SetBlock(feetPos, world.Air)
		q.terrain.prepare(d.w, 8.5, -60, 8.5)
		// Thaw back to zero and verify frost modifier clears cleanly.
		for range 10 {
			s.playerFluidTickStep()
		}
		if pe.TicksFrozen != 0 {
			t.Fatalf("expected player to thaw to 0, got %d", pe.TicksFrozen)
		}
		if _, hasFrost := pe.AttrMods["movement_speed"]["minecraft:powder_snow"]; hasFrost {
			t.Fatal("expected frost modifier to clear after thawing")
		}

		// 4. Place cobweb at feet -> resets fallDistance even after clean terrain was previously warm.
		cobweb, _ := world.BlockStateOf("cobweb", nil)
		d.w.SetBlock(feetPos, cobweb)
		q.fallDistance = 12
		s.playerFluidTickStep()
		if q.fallDistance != 0 {
			t.Fatalf("expected cobweb to reset fallDistance, got %v", q.fallDistance)
		}
		d.w.SetBlock(feetPos, world.Air)

		// 5. Place fire at feet -> warms/ignites player.
		fire, _ := world.BlockStateOf("fire", nil)
		d.w.SetBlock(feetPos, fire)
		q.fireTicks = 0
		s.playerFluidTickStep()
		if q.fireTicks <= 0 {
			t.Fatalf("expected fire at feet to ignite player, got fireTicks=%d", q.fireTicks)
		}
		d.w.SetBlock(feetPos, world.Air)
		q.fireTicks = 0

		// 6. Place tripwire at feet -> powers tripwire during entityInsideStep.
		wire, _ := world.BlockStateOf("tripwire", map[string]string{"powered": "false", "attached": "false"})
		d.w.SetBlock(feetPos, wire)
		s.entityInsideStep()
		if p, _ := world.StateProperty(d.w.GetBlock(feetPos), "powered"); p != "true" {
			t.Fatalf("expected tripwire powered=true, got %q", p)
		}
		d.w.SetBlock(feetPos, world.Air)

		// 7. Place turtle_egg under feet -> floorBits must NOT suppress stepOn check.
		eggPos := world.Pos{X: 8, Y: -61, Z: 8}
		egg, ok := world.BlockStateOf("turtle_egg", map[string]string{"eggs": "1", "hatch": "0"})
		if !ok {
			t.Fatal("failed to resolve turtle_egg block state")
		}
		d.w.SetBlock(eggPos, egg)
		q.setPos(8.5, -60, 8.5, 0, 0, true)
		q.terrain.prepare(d.w, 8.5, -60, 8.5)
		if terrainNonTurtleEggVerified(&q.terrain, eggPos) {
			t.Fatalf("terrainNonTurtleEggVerified falsely suppressed turtle_egg (floorBits=%#x)", q.terrain.floorBits)
		}
		q.sneaking = false
		q.health = startHP
		q.dead = false
		destroyed := false
		for range 2000 {
			s.playerFluidTickStep()
			if d.w.GetBlock(eggPos) != egg {
				destroyed = true
				break
			}
		}
		if !destroyed {
			px, py, pz, _, _, og := q.Pos()
			onName, _ := blockNameAt(d, eggPos)
			t.Fatalf("expected turtle_egg under grounded player to crack/break (dead=%t state=%d spawned=%t pos=(%v,%v,%v) onGround=%t sneaking=%t block=%v name=%q)",
				q.dead, q.state.Load(), q.spawned.Load(), px, py, pz, og, q.sneaking, d.w.GetBlock(eggPos), onName)
		}

		// 8. Non-player mob inside powder_snow & fire & lava.
		pig := s.entities.Spawn(&Entity{
			Type: mustEntityType("pig"), Dim: dimOverworld,
			X: 20.5, Y: -60, Z: 20.5, Living: true, Health: 10, MaxHealth: 10,
			livingEffectTickSerial: 1,
		})
		d.w.SetBlock(world.Pos{X: 20, Y: -60, Z: 20}, powder)
		s.entityInsideStep()
		if !pig.IsInPowderSnow || pig.TicksFrozen != 1 {
			t.Fatalf("expected pig in powder snow to freeze (+1), got inPowder=%t ticks=%d", pig.IsInPowderSnow, pig.TicksFrozen)
		}
		d.w.SetBlock(world.Pos{X: 20, Y: -60, Z: 20}, fire)
		s.entityInsideStep()
		if pig.TicksFrozen != 0 || pig.FireTicks <= 0 {
			t.Fatalf("expected fire to clear pig freeze and ignite, got frozen=%d fire=%d", pig.TicksFrozen, pig.FireTicks)
		}
	})
}

func TestRefreshIndexedPairsRespawnTeleportAndReusedIDs(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 4
	s.simulationAction(func() {
		a := entityViewer(t, s, 776, "RespA")
		b := entityViewer(t, s, 776, "RespB")
		s.entities.Remove(a.entityID.Load())
		s.entities.Remove(b.entityID.Load())

		for _, q := range []*Session{a, b} {
			q.setPos(8.5, -60, 8.5, 0, 0, true)
			q.info.ViewDistance = 4
			q.sentMu.Lock()
			q.sent = make(map[[2]int]bool)
			for cx := -6; cx <= 6; cx++ {
				for cz := -6; cz <= 6; cz++ {
					q.setDeliveredLocked([2]int{cx, cz}, true)
				}
			}
			q.sentMu.Unlock()
		}
		eA := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: a.getUUID(), javaPlayer: a, X: 8.5, Y: -60, Z: 8.5})
		eB := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: b.getUUID(), javaPlayer: b, X: 8.5, Y: -60, Z: 8.5})
		a.setEntityID(eA.ID)
		b.setEntityID(eB.ID)

		if !s.refreshIndexedPairs(a, eA) {
			t.Fatal("expected indexed path")
		}
		if !a.tracksEntity(eB.ID) || !b.tracksEntity(eA.ID) {
			t.Fatalf("expected mutual pairing, got a->b=%t b->a=%t", a.tracksEntity(eB.ID), b.tracksEntity(eA.ID))
		}

		// Respawn B with a new entity ID; stale boundBody must not match old ID.
		oldBID := eB.ID
		s.entities.Remove(oldBID)
		eB2 := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: b.getUUID(), javaPlayer: b, X: 8.5, Y: -60, Z: 8.5})
		b.setEntityID(eB2.ID)
		if got, ok := s.sessionBody(b, oldBID); ok || got != nil {
			t.Fatalf("stale entity ID %d still resolved to %v", oldBID, got)
		}
		if got, ok := s.sessionBody(b, eB2.ID); !ok || got != eB2 {
			t.Fatalf("new entity ID %d resolved to %v (ok=%t)", eB2.ID, got, ok)
		}
		if !s.refreshIndexedPairs(a, eA) {
			t.Fatal("expected indexed path after respawn")
		}
		if !a.tracksEntity(eB2.ID) {
			t.Fatal("expected A to pair respawned B")
		}

		// Teleport A far away and verify both directions unpair cleanly.
		a.setPos(500.5, -60, 500.5, 0, 0, true)
		if !s.refreshIndexedPairs(a, eA) {
			t.Fatal("expected indexed path on teleport")
		}
		if a.tracksEntity(eB2.ID) || b.tracksEntity(eA.ID) {
			t.Fatalf("expected unpair after far teleport: a->b=%t b->a=%t", a.tracksEntity(eB2.ID), b.tracksEntity(eA.ID))
		}

		// Reset chunks on B (clears deliveredSnap), teleport A back: B must NOT pair A until chunk delivered.
		b.resetChunks()
		a.setPos(8.5, -60, 8.5, 0, 0, true)
		if !s.refreshIndexedPairs(a, eA) {
			t.Fatal("expected indexed path after resetChunks")
		}
		if b.tracksEntity(eA.ID) {
			t.Fatal("B paired A after resetChunks without delivered columns")
		}
		if !a.tracksEntity(eB2.ID) {
			t.Fatal("A should pair B after returning into range")
		}

		// Unbound entity added & removed toggles unboundCount properly.
		pig := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 8.5, Y: -60, Z: 8.5})
		if s.entities.unboundCount.Load() == 0 {
			t.Fatal("expected unboundCount > 0 after spawning pig")
		}
		if !s.refreshIndexedPairs(a, eA) || !a.tracksEntity(pig.ID) {
			t.Fatal("expected A to track newly spawned unbound pig")
		}
		s.entities.Remove(pig.ID)
		if s.entities.unboundCount.Load() != 0 {
			t.Fatalf("expected unboundCount == 0 after removing pig, got %d", s.entities.unboundCount.Load())
		}
	})
}

func TestSessionBodyAndDeliveredSnapConcurrent(t *testing.T) {
	s := simulationTestServer(t)
	const workers = 4
	sessions := make([]*Session, workers)
	for i := range sessions {
		q := &Session{
			server: s,
			id:     s.nextID.Add(1),
			sent:   make(map[[2]int]bool),
		}
		sessions[i] = q
	}
	var wg sync.WaitGroup
	for i, q := range sessions {
		wg.Go(func() {
			for step := range 256 {
				e := s.entities.Spawn(&Entity{
					Type:       EntityTypePlayer,
					Dim:        dimOverworld,
					javaPlayer: q,
					X:          float64(i * 16),
					Y:          -60,
				})
				q.setEntityID(e.ID)
				if got, ok := s.sessionBody(q, e.ID); !ok || got != e {
					t.Errorf("worker %d step %d: sessionBody mismatch", i, step)
					return
				}
				k := [2]int{i*8 + step%4, step % 4}
				q.sentMu.Lock()
				q.setDeliveredLocked(k, true)
				q.sentMu.Unlock()
				if !q.deliveredFast(k) {
					t.Errorf("worker %d step %d: deliveredFast missed %v", i, step, k)
					return
				}
				q.sentMu.Lock()
				q.setDeliveredLocked(k, false)
				q.sentMu.Unlock()
				if q.deliveredFast(k) {
					t.Errorf("worker %d step %d: deliveredFast saw cleared %v", i, step, k)
					return
				}
				s.entities.Remove(e.ID)
				if got, ok := s.sessionBody(q, e.ID); ok || got != nil {
					t.Errorf("worker %d step %d: removed entity %d still resolved", i, step, e.ID)
					return
				}
			}
		})
	}
	// Concurrent readers across all sessions while writers spawn/remove/toggle.
	wg.Go(func() {
		for step := range 512 {
			q := sessions[step%workers]
			id := q.entityID.Load()
			if e, ok := s.sessionBody(q, id); ok && e.ID != id {
				t.Errorf("concurrent sessionBody ID mismatch: got %d want %d", e.ID, id)
				return
			}
			_ = q.deliveredFast([2]int{(step % workers) * 8, step % 4})
			_ = fmt.Sprintf("%d", id)
		}
	})
	wg.Wait()
}
