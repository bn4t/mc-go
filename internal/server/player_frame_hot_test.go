package server

import (
	"math"
	"reflect"
	"sync"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestCustomStatFastPathParity(t *testing.T) {
	// Verify every fast-switched hot stat name resolves identically to CustomStatIDs.
	hotNames := []string{
		"play_time", "total_world_time", "time_since_death", "time_since_rest", "sneak_time",
		"walk_one_cm", "sprint_one_cm", "crouch_one_cm", "fly_one_cm", "fall_one_cm",
		"swim_one_cm", "walk_on_water_one_cm", "walk_under_water_one_cm", "climb_one_cm",
		"aviate_one_cm", "jump", "drop", "open_chest",
	}
	for _, name := range hotNames {
		got, ok := customStatIDFast(name)
		want, wantOK := CustomStatID(name)
		if got != want || ok != wantOK {
			t.Fatalf("customStatIDFast(%q) = (%d, %v), want (%d, %v)", name, got, ok, want, wantOK)
		}
	}
	if _, ok := customStatIDFast("nonexistent_custom_stat"); ok {
		t.Fatal("unknown stat resolved")
	}

	// Verify stat increments, clamping, zero awards, emit order, save/load, and scoreboard sync.
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := menuProjectionSession(t, s, ProtocolVersion, "StatParity")
	sess.state.Store(StatePlay)
	sess.active.Store(true)
	sess.spawned.Store(true)
	s.sessions.Store(sess.id, sess)
	defer s.sessions.Delete(sess.id)

	// Unrelated dummy objective must not trigger stat criteria writes.
	if out := s.runScoreboard("RCON", []string{"objectives", "add", "dummy_obj", "dummy"}); out.outcome != commandSucceeded {
		t.Fatalf("add dummy: %v", out)
	}
	if !s.board.hasObjectives() {
		t.Fatal("expected hasObjectives=true")
	}
	if s.board.watchesStat(statCustom, customStatPlayTime) {
		t.Fatal("dummy objective should not watch play_time")
	}

	// Add a custom stat objective and a non-custom mined objective.
	if out := s.runScoreboard("RCON", []string{"objectives", "add", "pt", "minecraft.custom:minecraft.play_time"}); out.outcome != commandSucceeded {
		t.Fatalf("add pt: %v", out)
	}
	if out := s.runScoreboard("RCON", []string{"objectives", "add", "mine_stone", "minecraft.mined:minecraft.stone"}); out.outcome != commandSucceeded {
		t.Fatalf("add mine_stone: %v", out)
	}
	if !s.board.watchesStat(statCustom, customStatPlayTime) {
		t.Fatal("expected play_time watched")
	}
	if s.board.watchesStat(statCustom, customStatWalkOneCm) {
		t.Fatal("walk_one_cm should not be watched")
	}

	sess.addCustomStat("play_time", 5)
	sess.addCustomStat("total_world_time", 5)
	sess.addCustomStat("time_since_death", 5)
	sess.addCustomStat("time_since_rest", 5)
	sess.addCustomStat("walk_one_cm", 250)
	stoneID, _ := BlockID("stone")
	sess.addStat(statMined, stoneID, 3)

	scoreOf := func(obj string) (int32, bool) {
		s.board.mu.Lock()
		defer s.board.mu.Unlock()
		sc := s.board.scores["StatParity"][obj]
		if sc == nil {
			return 0, false
		}
		return sc.value, true
	}
	if v, ok := scoreOf("pt"); !ok || v != 5 {
		t.Fatalf("pt score = (%d, %v), want (5, true)", v, ok)
	}
	if v, ok := scoreOf("mine_stone"); !ok || v != 3 {
		t.Fatalf("mine_stone score = (%d, %v), want (3, true)", v, ok)
	}

	// Clamp check on custom stat: feed raw delta to scoreboard even when store clamps.
	sess.setStat(statCustom, customStatPlayTime, math.MaxInt32-2)
	sess.addCustomStat("play_time", 10)
	if got := sess.stats.value(statKey{statCustom, customStatPlayTime}); got != math.MaxInt32 {
		t.Fatalf("clamped play_time = %d, want MaxInt32", got)
	}
	if v, ok := scoreOf("pt"); !ok || v != 15 {
		t.Fatalf("pt score after clamp = (%d, %v), want (15, true)", v, ok)
	}

	// Reset custom stat zeroes watched objective.
	sess.setStat(statCustom, customStatPlayTime, 0)
	if v, ok := scoreOf("pt"); !ok || v != 0 {
		t.Fatalf("pt score after reset = (%d, %v), want (0, true)", v, ok)
	}

	// Remove objectives clears watcher flags.
	s.runScoreboard("RCON", []string{"objectives", "remove", "pt"})
	s.runScoreboard("RCON", []string{"objectives", "remove", "mine_stone"})
	s.runScoreboard("RCON", []string{"objectives", "remove", "dummy_obj"})
	if s.board.hasObjectives() || s.board.watchesStat(statCustom, customStatPlayTime) || s.board.watchesStat(statMined, stoneID) {
		t.Fatal("watcher flags not cleared after objective removal")
	}

	// Award Statistics packet must emit exact dirty entries and clear dirty flags.
	if err := s.sendStatistics(sess); err != nil {
		t.Fatal(err)
	}
	pkt := materializeOutboundPacket(t, sess, <-sess.sendCh)
	r := protocol.NewPacketReader(pkt.data)
	n, err := r.VarInt()
	if err != nil || n != 6 {
		t.Fatalf("stats packet count = (%d, %v), want 6", n, err)
	}
	gotWire := map[statKey]int32{}
	for range n {
		cat, _ := r.VarInt()
		id, _ := r.VarInt()
		val, _ := r.VarInt()
		gotWire[statKey{cat, id}] = val
	}
	wantWire := map[statKey]int32{
		{statCustom, customStatPlayTime}:       0,
		{statCustom, customStatTotalWorldTime}: 5,
		{statCustom, customStatTimeSinceDeath}: 5,
		{statCustom, customStatTimeSinceRest}:  5,
		{statCustom, customStatWalkOneCm}:      250,
		{statMined, stoneID}:                   3,
	}
	if !reflect.DeepEqual(gotWire, wantWire) {
		t.Fatalf("wire stats = %v, want %v", gotWire, wantWire)
	}
	if sess.stats.isDirty(statKey{statCustom, customStatWalkOneCm}) || len(sess.stats.dirtyOrder) != 0 {
		t.Fatal("dirty state remained after sendStatistics")
	}

	// markAllStatsDirty must re-mark both custom and sparse stats in exact descending fastutil order.
	sess.markAllStatsDirty()
	if len(sess.stats.dirtyOrder) != 6 {
		t.Fatalf("markAllStatsDirty len = %d, want 6", len(sess.stats.dirtyOrder))
	}

	// Save & restore round-trip must preserve exact values and insertion order.
	saved := snapshotPlayer(sess)
	if len(saved.Stats) != 6 || len(saved.StatsOrder) != 6 {
		t.Fatalf("saved stats = %v order = %v", saved.Stats, saved.StatsOrder)
	}
	var restored statStore
	restored.restoreSavedStats(saved)
	if !reflect.DeepEqual(restored.snapshot(), wantWire) {
		t.Fatalf("restored snapshot = %v, want %v", restored.snapshot(), wantWire)
	}
	// Legacy unordered save (empty StatsOrder) must also restore custom + sparse stats.
	legacy := saved
	legacy.StatsOrder = nil
	var restoredLegacy statStore
	restoredLegacy.restoreSavedStats(legacy)
	if !reflect.DeepEqual(restoredLegacy.snapshot(), wantWire) {
		t.Fatalf("legacy restored snapshot = %v, want %v", restoredLegacy.snapshot(), wantWire)
	}
}

func TestAwardMoveStatsTerrainFastPathParity(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, 0.5, 0.5)
	q.dim.Store(s.dims[dimOverworld])
	w := q.world()
	const y = poseScanFixtureY
	q.terrain.prepare(w, 0.5, y, 0.5)

	// Grounded walk on open air uses airColumnPair fast path.
	s.awardMoveStats(q, 0.5, y, 0.5, 1.5, y, 0.5, true)
	if got := q.ensureStats().value(statKey{statCustom, customStatWalkOneCm}); got != 100 {
		t.Fatalf("walk_one_cm = %d, want 100", got)
	}
	// Sprint on open air.
	q.sprinting = true
	s.awardMoveStats(q, 1.5, y, 0.5, 2.5, y, 0.5, true)
	if got := q.ensureStats().value(statKey{statCustom, customStatSprintOneCm}); got != 100 {
		t.Fatalf("sprint_one_cm = %d, want 100", got)
	}
	q.sprinting = false

	// Place water at feet and eyes AFTER prepare: column stamp invalidates airColumnPair.
	water := world.BlockStateMust("water")
	w.SetBlock(world.Pos{X: 1, Y: y, Z: 0}, water)
	w.SetBlock(world.Pos{X: 1, Y: y + 1, Z: 0}, water)
	q.sprinting = true
	s.awardMoveStats(q, 0.5, y, 0.5, 1.5, y, 0.5, false)
	if !q.swimming {
		t.Fatal("failed to enter swimming after water placement invalidated terrain cache")
	}
	if got := q.ensureStats().value(statKey{statCustom, customStatSwimOneCm}); got != 100 {
		t.Fatalf("swim_one_cm = %d, want 100", got)
	}

	// Ladder climb after removing water.
	q.sprinting = false
	q.swimming = false
	ladder := world.BlockStateMust("ladder")
	w.SetBlock(world.Pos{X: 1, Y: y, Z: 0}, ladder)
	w.SetBlock(world.Pos{X: 1, Y: y + 1, Z: 0}, world.Air)
	q.terrain.prepare(w, 1.5, y, 0.5)
	s.awardMoveStats(q, 1.5, y, 0.5, 1.5, y+0.5, 0.5, false)
	if got := q.ensureStats().value(statKey{statCustom, customStatClimbOneCm}); got != 50 {
		t.Fatalf("climb_one_cm = %d, want 50", got)
	}
}

func TestPortalTickStepFastPathParity(t *testing.T) {
	// Exhaustively verify isEndPortal and isNetherPortal match world.StateOwner for every block state.
	for i := range world.StateCount() {
		b := world.Block(i)
		name, ok := world.StateOwner(b)
		if got, want := isEndPortal(b), ok && name == "end_portal"; got != want {
			t.Fatalf("isEndPortal(%d %q) = %v, want %v", b, name, got, want)
		}
		if got, want := isNetherPortal(b), ok && name == "nether_portal"; got != want {
			t.Fatalf("isNetherPortal(%d %q) = %v, want %v", b, name, got, want)
		}
	}

	s := simulationTestServer(t)
	q := placeSession(t, s, "PortalFast", 8.5, -60, 8.5)
	q.state.Store(StatePlay)
	q.active.Store(true)
	q.spawned.Store(true)
	w := q.world()
	q.terrain.prepare(w, 8.5, -60, 8.5)
	if !q.terrain.portalFreeAt(w, 8.5, -60, 8.5, 0.3, 1.8) {
		t.Fatal("open flat ground should be portalFree")
	}

	// Cooldown decrements and elapsed charge decays by 4/tick while outside portal.
	q.portalCooldownTicks = 5
	q.portalCharge = portalCharge{elapsed: 10, pending: false}
	s.portalTickStep()
	if q.portalCooldownTicks != 4 || q.portalCharge.elapsed != 6 {
		t.Fatalf("outside portal cooldown=%d elapsed=%d, want 4, 6", q.portalCooldownTicks, q.portalCharge.elapsed)
	}

	// Placing a nether_portal at player feet invalidates portalFreeAt and re-arms cooldown.
	netherPortal := world.BlockStateMust("nether_portal")
	w.SetBlock(world.Pos{X: 8, Y: -60, Z: 8}, netherPortal)
	if q.terrain.portalFreeAt(w, 8.5, -60, 8.5, 0.3, 1.8) {
		t.Fatal("stale portalFreeAt after placing nether_portal")
	}
	s.portalTickStep()
	if q.portalCooldownTicks != playerPortalCooldown {
		t.Fatalf("inside nether_portal cooldown=%d, want %d", q.portalCooldownTicks, playerPortalCooldown)
	}

	// Preparing with a nether_portal nearby marks portalFree=false.
	q.terrain.prepare(w, 8.5, -60, 8.5)
	if q.terrain.portalFree {
		t.Fatal("terrain prepared next to nether_portal must not set portalFree")
	}

	// Clear portal, re-prepare, verify crossing flag still works even when destination is portal-free.
	w.SetBlock(world.Pos{X: 8, Y: -60, Z: 8}, world.Air)
	q.terrain.prepare(w, 8.5, -60, 8.5)
	if !q.terrain.portalFreeAt(w, 8.5, -60, 8.5, 0.3, 1.8) {
		t.Fatal("cleared terrain should be portalFree again")
	}
	q.portalCooldownTicks = 3
	q.portalCharge.crossed = true
	q.portalCharge.crossing = world.Pos{X: 7, Y: -60, Z: 8}
	s.portalTickStep()
	if q.portalCooldownTicks != playerPortalCooldown {
		t.Fatalf("crossed nether_portal did not re-arm cooldown: got %d", q.portalCooldownTicks)
	}

	// End portal placed after prepare invalidates portalFreeAt and re-arms cooldown when cooling.
	endPortal := world.BlockStateMust("end_portal")
	w.SetBlock(world.Pos{X: 8, Y: -60, Z: 8}, endPortal)
	if q.terrain.portalFreeAt(w, 8.5, -60, 8.5, 0.3, 1.8) {
		t.Fatal("stale portalFreeAt after placing end_portal")
	}
	q.portalCooldownTicks = 2
	s.portalTickStep()
	if q.portalCooldownTicks != playerPortalCooldown {
		t.Fatalf("inside end_portal cooldown=%d, want %d", q.portalCooldownTicks, playerPortalCooldown)
	}
}

func TestFrostWalkerAndEnchLevelParity(t *testing.T) {
	cases := []struct {
		ench string
		name string
		want int32
	}{
		{"", "frost_walker", 0},
		{"frost_walker:2", "frost_walker", 2},
		{"frost_walker:2", "minecraft:frost_walker", 2},
		{"protection:4,feather_falling:4,unbreaking:3", "frost_walker", 0},
		{"protection:4,frost_walker:1,unbreaking:3", "frost_walker", 1},
		{"protection:4,unbreaking:3,frost_walker:3", "minecraft:frost_walker", 3},
		{"malformed,frost_walker:bad,frost_walker:2", "frost_walker", 2},
	}
	for _, tc := range cases {
		st := ItemStack{Ench: tc.ench}
		if got := st.enchLevel(tc.name); got != tc.want {
			t.Fatalf("ItemStack{Ench:%q}.enchLevel(%q) = %d, want %d", tc.ench, tc.name, got, tc.want)
		}
	}
	allocs := testing.AllocsPerRun(100, func() {
		_ = enchLevelInString("protection:4,feather_falling:4,unbreaking:3", "frost_walker")
	})
	if allocs != 0 {
		t.Fatalf("enchLevelInString allocated %.1f times/op, want 0", allocs)
	}

	s := simulationTestServer(t)
	q := placeSession(t, s, "Frosty", 4.5, -59, 4.5)
	d := q.dimension()
	water := world.BlockStateMust("water")
	target := world.Pos{X: 4, Y: -60, Z: 4}
	d.w.SetBlock(target, water)
	d.w.SetBlock(posAbove(target, 1), world.Air)

	// Empty boots and non-frost enchanted boots do not freeze water.
	s.frostWalkerStep(q, 4.5, -59, 4.5, true)
	if name, _ := world.StateOwner(d.w.GetBlock(target)); name != "water" {
		t.Fatalf("empty boots froze water to %q", name)
	}
	q.invMu.Lock()
	q.inv[slotArmorStart+3] = ItemStack{ID: world.ItemIDs["diamond_boots"], Count: 1, Ench: "protection:4,unbreaking:3"}
	q.invMu.Unlock()
	s.frostWalkerStep(q, 4.5, -59, 4.5, true)
	if name, _ := world.StateOwner(d.w.GetBlock(target)); name != "water" {
		t.Fatalf("non-frost boots froze water to %q", name)
	}

	// Frost Walker boots freeze water when grounded, not when airborne or spectator.
	q.invMu.Lock()
	q.inv[slotArmorStart+3] = ItemStack{ID: world.ItemIDs["diamond_boots"], Count: 1, Ench: "protection:4,frost_walker:1"}
	q.invMu.Unlock()
	s.frostWalkerStep(q, 4.5, -59, 4.5, false)
	if name, _ := world.StateOwner(d.w.GetBlock(target)); name != "water" {
		t.Fatalf("airborne frost walker froze water to %q", name)
	}
	q.setMode(GameModeSpectator)
	s.frostWalkerStep(q, 4.5, -59, 4.5, true)
	if name, _ := world.StateOwner(d.w.GetBlock(target)); name != "water" {
		t.Fatalf("spectator frost walker froze water to %q", name)
	}
	q.setMode(GameModeSurvival)
	s.frostWalkerStep(q, 4.5, -59, 4.5, true)
	if name, _ := world.StateOwner(d.w.GetBlock(target)); name != "frosted_ice" {
		t.Fatalf("frost walker boots left block %q, want frosted_ice", name)
	}
}

func TestUpdatePlayerPoseFastPathParity(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, 0.5, 0.5)
	q.dim.Store(s.dims[dimOverworld])
	w := q.world()
	const y = poseScanFixtureY
	q.terrain.prepare(w, 0.5, y, 0.5)
	poseOf := func() int32 {
		e, ok := s.entities.Get(q.entityID.Load())
		if !ok {
			t.Fatal("missing player entity")
		}
		return e.Pose
	}

	// Open air: standing -> crouching -> standing.
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("standing pose = %d, want 0", got)
	}
	q.sneaking = true
	s.updatePlayerPose(q)
	if got := poseOf(); got != 5 {
		t.Fatalf("crouching pose = %d, want 5", got)
	}
	q.sneaking = false
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("restored standing pose = %d, want 0", got)
	}

	// Swimming, fall-flying, sleeping transitions.
	q.swimming = true
	s.updatePlayerPose(q)
	if got := poseOf(); got != 3 {
		t.Fatalf("swimming pose = %d, want 3", got)
	}
	q.swimming = false
	q.fallFlying = true
	s.updatePlayerPose(q)
	if got := poseOf(); got != 1 {
		t.Fatalf("fallFlying pose = %d, want 1", got)
	}
	q.fallFlying = false
	q.sleeping.Store(true)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 2 {
		t.Fatalf("sleeping pose = %d, want 2", got)
	}
	q.sleeping.Store(false)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("wake pose = %d, want 0", got)
	}

	// Ceiling at y+1 forces swimming/crawl (pose 3); top slab at y+1 forces crouch (pose 5).
	topSlab, _ := world.BlockStateOf("stone_slab", map[string]string{"type": "top"})
	w.SetBlock(world.Pos{X: 0, Y: y + 1, Z: 0}, topSlab)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 5 {
		t.Fatalf("top slab ceiling pose = %d, want 5", got)
	}
	w.SetBlock(world.Pos{X: 0, Y: y + 1, Z: 0}, world.Stone)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 3 {
		t.Fatalf("solid ceiling pose = %d, want 3", got)
	}
	w.SetBlock(world.Pos{X: 0, Y: y + 1, Z: 0}, world.Air)
	q.terrain.prepare(w, 0.5, y, 0.5)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("cleared ceiling pose = %d, want 0", got)
	}

	// Hard-collidable entity (boat) overlapping standing head forces crouch; non-hard mob (pig) does not.
	pig := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 0.5, Y: y + 1.55, Z: 0.5})
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("pig obstructed standing pose = %d, want 0", got)
	}
	s.entities.Remove(pig.ID)

	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 0.5, Y: y + 1.55, Z: 0.5})
	s.updatePlayerPose(q)
	if got := poseOf(); got != 5 {
		t.Fatalf("boat above head pose = %d, want 5", got)
	}
	s.entities.Remove(boat.ID)
	s.updatePlayerPose(q)
	if got := poseOf(); got != 0 {
		t.Fatalf("after boat removal pose = %d, want 0", got)
	}

	// Concurrent hard-entity churn under -race.
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 200 {
			b := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 64.5 + float64(i&7), Y: y, Z: 64.5})
			s.entities.Remove(b.ID)
		}
	})
	for range 200 {
		s.updatePlayerPose(q)
		if got := poseOf(); got != 0 {
			t.Fatalf("distant boat changed pose to %d", got)
		}
	}
	wg.Wait()
}

func TestPreparePlayerTerrainBlockKindsAndIncrementalShift(t *testing.T) {
	// Verify every block state's terrainBlockKinds classification matches the reference rules.
	for i := range world.StateCount() {
		b := world.Block(i)
		kind := terrainBlockKind(b)
		name, _ := world.StateOwner(b)
		special := name == "moving_piston" || name == "scaffolding" || name == "powder_snow" || isShulkerBoxBlock(b)
		_, _, wet := fluidOf(b)
		portal := name == "nether_portal" || name == "end_portal"
		switch kind {
		case terrainKindAir:
			if b != world.Air {
				t.Fatalf("block %d (%s) classified as air", b, name)
			}
		case terrainKindSpecial:
			if !special {
				t.Fatalf("block %d (%s) classified as special", b, name)
			}
		case terrainKindSolidCube:
			if special || wet || portal || name == "bubble_column" {
				t.Fatalf("block %d (%s) classified as solid cube", b, name)
			}
			boxes := measuredCollisionShapeAt(b, world.Pos{X: 3, Y: 64, Z: 5})
			if len(boxes) != 1 || boxes[0] != (cellBox{0, 0, 0, 1, 1, 1}) {
				t.Fatalf("block %d (%s) solid cube mismatch: %v", b, name, boxes)
			}
		case terrainKindEmptyDry:
			if special || wet || portal || name == "bubble_column" {
				t.Fatalf("block %d (%s) classified as empty dry", b, name)
			}
			if boxes := measuredCollisionShapeAt(b, world.Pos{X: 3, Y: 64, Z: 5}); len(boxes) != 0 {
				t.Fatalf("block %d (%s) empty dry had boxes %v", b, name, boxes)
			}
		}
	}

	// Verify 1-block horizontal shift produces identical state to a fresh full prepare across edge cases.
	w := world.New(nil, 4)
	defer w.Stop()
	const y = -60
	// Add flowers/tall grass (emptyDry), then walk toward stone, water, portal, and scaffolding.
	shortGrass := world.BlockStateMust("short_grass")
	w.SetBlock(world.Pos{X: 1, Y: y, Z: 0}, shortGrass)
	w.SetBlock(world.Pos{X: 5, Y: y, Z: 0}, world.Stone)
	w.SetBlock(world.Pos{X: 5, Y: y, Z: 3}, world.BlockStateMust("water"))
	w.SetBlock(world.Pos{X: 5, Y: y, Z: -3}, world.BlockStateMust("nether_portal"))
	w.SetBlock(world.Pos{X: 8, Y: y, Z: 0}, world.BlockStateMust("scaffolding"))

	steps := [][2]int{
		{0, 0}, {1, 0}, {2, 0}, {2, 1}, {1, 1}, {2, 0}, {3, 0}, {3, 1}, {3, -1}, {6, 0},
	}
	var inc playerTerrain
	for idx, st := range steps {
		x, z := float64(st[0])+0.5, float64(st[1])+0.5
		inc.prepare(w, x, y, z)
		var full playerTerrain
		full.prepare(w, x, y, z)
		if inc.center != full.center || inc.count != full.count || inc.dry != full.dry ||
			inc.portalFree != full.portalFree || inc.floorBits != full.floorBits || inc.airBits != full.airBits {
			t.Fatalf("step %d (%d,%d): inc={count:%d dry:%v portalFree:%v floor:%x air:%x} != full={count:%d dry:%v portalFree:%v floor:%x air:%x}",
				idx, st[0], st[1],
				inc.count, inc.dry, inc.portalFree, inc.floorBits, inc.airBits,
				full.count, full.dry, full.portalFree, full.floorBits, full.airBits)
		}
		if inc.count > 0 {
			for i := range inc.count {
				if inc.obstacles[i] != full.obstacles[i] {
					t.Fatalf("step %d obstacle[%d] mismatch: %v != %v", idx, i, inc.obstacles[i], full.obstacles[i])
				}
			}
		}
	}

	// Mutating a block in an overlapping column before a 1-block step must force full refresh.
	inc = playerTerrain{}
	inc.prepare(w, 20.5, y, 20.5)
	w.SetBlock(world.Pos{X: 21, Y: y + 1, Z: 20}, world.Stone)
	inc.prepare(w, 21.5, y, 20.5)
	if inc.count != 1 {
		t.Fatalf("mutated overlap before shift missed obstacle: count=%d", inc.count)
	}
}

func TestFireLocationAndBiomeFastPathParity(t *testing.T) {
	// Built-in advancement pack should prune pure never-true unmodeled location criteria.
	if len(builtinAdvancementEvents.liveContextual) >= len(builtinAdvancementEvents.contextual) && len(builtinAdvancementEvents.contextual) > 0 {
		t.Fatalf("expected liveContextual (%d) < contextual (%d)", len(builtinAdvancementEvents.liveContextual), len(builtinAdvancementEvents.contextual))
	}

	// Verify three-valued logic edge cases:
	// - Inverted(All(Dynamic, ConstUnknown)) MUST NOT be pruned (fires when Dynamic is false).
	// - Inverted(ConstUnknown) IS pruned (always Unknown).
	// - All(Dynamic, ConstUnknown) IS pruned (never True).
	// - random_chance MUST NOT be pruned (impure).
	s := simulationTestServer(t)
	q := placeSession(t, s, "LocLogic", 0.5, -60, 0.5)
	loc := func(crit, raw string) locCond {
		return locCond{crit: crit, conditions: advancementPredicateJSON(t, raw)}
	}
	conds := []locCond{
		// Dynamic (is_sprinting=true -> false) AND Unknown (structures) -> False, Inverted -> True!
		loc("inv_all_dyn_unk", `{"player":[{"condition":"minecraft:inverted","term":{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:flags":{"is_sprinting":true},"minecraft:location":{"structures":"minecraft:fortress"}}}}]}`),
		// Inverted(Unknown) -> Unknown -> neverTrue
		loc("inv_unk", `{"player":[{"condition":"minecraft:inverted","term":{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:location":{"structures":"minecraft:fortress"}}}}]}`),
		// All(Dynamic, Unknown) -> neverTrue
		loc("all_dyn_unk", `{"player":{"minecraft:flags":{"is_sprinting":false},"minecraft:location":{"structures":"minecraft:fortress"}}}`),
		// random_chance 1.0 -> impure, must run and grant
		loc("rand_one", `{"player":[{"condition":"minecraft:random_chance","chance":1.0}]}`),
	}
	meta := &advMeta{id: "test:logic", locs: conds, reqs: [][]string{{"never"}}}
	entries := map[string]*advMeta{meta.id: meta}
	events := indexAdvancementEvents(entries)
	if len(events.contextual) != 4 || len(events.liveContextual) != 2 {
		t.Fatalf("contextual=%d liveContextual=%d, want 4, 2", len(events.contextual), len(events.liveContextual))
	}
	s.advancementPack = &advancementRegistry{entries: entries, events: events}
	s.fireLocation(q)
	for _, tc := range []struct {
		crit string
		want bool
	}{
		{"inv_all_dyn_unk", true},
		{"inv_unk", false},
		{"all_dyn_unk", false},
		{"rand_one", true},
	} {
		_, got := q.advCrits[meta.id][tc.crit]
		if got != tc.want {
			t.Fatalf("criterion %s granted=%v, want %v", tc.crit, got, tc.want)
		}
	}

	// Verify spawnBiomeAt fast path matches default biome and honors /fillbiome overrides immediately.
	d := q.dimension()
	wantDefault := d.w.BiomeAt(0, -60, 0)
	if got := s.spawnBiomeAt(d, world.Pos{X: 0, Y: -60, Z: 0}); got != wantDefault {
		t.Fatalf("default flat biome = %q, want %q", got, wantDefault)
	}
	d.biomesMu.Lock()
	d.biomes = map[[3]int]string{}
	for bx := -2; bx <= 2; bx++ {
		for by := -17; by <= -13; by++ {
			for bz := -2; bz <= 2; bz++ {
				d.biomes[[3]int{bx, by, bz}] = "minecraft:desert"
			}
		}
	}
	d.biomesMu.Unlock()
	if got := s.spawnBiomeAt(d, world.Pos{X: 0, Y: -60, Z: 0}); got != "minecraft:desert" {
		t.Fatalf("overridden biome = %q, want minecraft:desert", got)
	}
}
