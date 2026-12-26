package server

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func survivalSession(t *testing.T, s *Server, name string) *Session {
	t.Helper()
	s.GameMode = GameModeSurvival
	sess := placeSession(t, s, name, 0.5, 0.5, 0.5)
	// Look straight down so the block below is the interaction target.
	sess.setPos(0.5, 0.5, 0.5, 0, 90, true)
	sess.initSurvival()
	sess.spawned.Store(true)
	return sess
}

func TestMiningZeroSpeedAndRecovery(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	player := s.entities.Spawn(&Entity{AttrBase: map[string]float64{"block_break_speed": 0}})
	sess.entityID.Store(player.ID)
	pos := world.Pos{X: 1}
	s.world.SetBlock(pos, world.Dirt)
	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digFinish)
	for range 20 {
		s.digTickStep()
	}
	if !sess.digDelayed || sess.digStage != 0 || s.world.GetBlock(pos) != world.Dirt {
		t.Fatal("zero speed must leave a pending break at stage zero")
	}
	player.AttrBase["block_break_speed"] = 1
	s.digTickStep()
	if sess.digDelayed || s.world.GetBlock(pos) != world.Air {
		t.Fatal("pending break did not re-evaluate speed")
	}
}

func TestMiningWaterSurface(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	sess.setPos(0.5, -1, 1.5, 0, 0, true)
	pos := world.Pos{Z: 1}
	player := &Entity{}
	for _, tc := range []struct {
		level int
		wet   bool
	}{{3, false}, {2, true}, {0, true}} {
		s.world.SetBlock(pos, fluidState(fluidWater, tc.level))
		if got := miningEyesInWater(sess, player); got != tc.wet {
			t.Errorf("level %d wet=%v", tc.level, got)
		}
	}
	s.world.SetBlock(pos, fluidState(fluidWater, 3))
	player.Pose = 5
	if !miningEyesInWater(sess, player) {
		t.Fatal("crouching eyes should be below the same surface")
	}
}

func TestMiningEquipmentModifiers(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	player := s.entities.Spawn(&Entity{Type: mustEntityType("player")})
	sess.entityID.Store(player.ID)
	for _, tc := range []struct {
		slot                  int16
		item, ench, attr, key string
		update                func(*Session)
		mod                   attrMod
	}{
		{slotArmorStart, "iron_helmet", "aqua_affinity:1", "submerged_mining_speed", "minecraft:enchantment.aqua_affinity/head", s.updatePlayerArmorAttributes, attrMod{value: 4, op: 2}},
		{slotHotbarStart, "stone_shovel", "efficiency:2", "mining_efficiency", "minecraft:enchantment.efficiency/mainhand", s.updatePlayerEquipmentAttributes, attrMod{value: 5}},
	} {
		st := ItemStack{ID: world.ItemIDs[tc.item], Count: 1, Ench: tc.ench}
		sess.setStack(tc.slot, st)
		tc.update(sess)
		if got := player.AttrMods[tc.attr][tc.key]; got != tc.mod {
			t.Fatalf("%s modifier %+v", tc.item, got)
		}
		delete(player.AttrMods[tc.attr], tc.key)
		tc.update(sess)
		if _, ok := player.AttrMods[tc.attr][tc.key]; ok {
			t.Fatalf("%s restored a removed modifier", tc.item)
		}
		sess.setStack(tc.slot, ItemStack{})
		tc.update(sess)
		sess.setStack(tc.slot, st)
		tc.update(sess)
		if got := player.AttrMods[tc.attr][tc.key]; got != tc.mod {
			t.Fatalf("%s re-equip %+v", tc.item, got)
		}
		st.Ench = ""
		sess.setStack(tc.slot, st)
		tc.update(sess)
		if _, ok := player.AttrMods[tc.attr][tc.key]; ok {
			t.Fatalf("%s retained modifier after enchantment removal", tc.item)
		}
	}
}

func TestMiningEffectsAndAttributes(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	player := s.entities.Spawn(&Entity{
		AttrBase: map[string]float64{"mining_efficiency": 2},
		AttrMods: map[string]map[string]attrMod{
			"mining_efficiency": {"half": {op: 2, value: -0.5}},
			"block_break_speed": {"double": {op: 2, value: 1}},
		},
	})
	sess.entityID.Store(player.ID)
	tool := ItemStack{ID: world.ItemIDs["stone_shovel"], Count: 1, Ench: "efficiency:2"}
	sess.setStack(invSlotForHotbar(0), tool)
	s.updatePlayerEquipmentAttributes(sess)
	info := hardnessOf(world.Dirt)
	check := func(want float32) {
		t.Helper()
		if got := s.digProgress(info, "dirt", sess, 0); got != want {
			t.Fatalf("first frame progress %g, want %g", got, want)
		}
	}
	check(1)
	sess.effects = map[int32]mobEffectInst{
		effectHaste:         {expiry: -1, amplifier: 2},
		effectConduitPower:  {expiry: -1, amplifier: 1},
		effectMiningFatigue: {expiry: -1, amplifier: 0},
	}
	check(float32(7.5) * 1.6 * 0.3 * 2 / 0.5 / 30)
	sess.effects[effectHaste] = mobEffectInst{expiry: sess.effectNow(), amplifier: 2}
	check(float32(7.5) * 1.4 * 0.3 * 2 / 0.5 / 30)
}

func TestSurvivalDigDropsItemAfterBreakTime(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Dirt)

	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digFinish)
	// Dirt is hardness 0.5 and bare hands harvest it, so vanilla's
	// formula gives 15 ticks of progress; the immediate stop arms the
	// delayed destroy, which fires when the count crosses 15 — the
	// tick the start ran on counts toward it, so that is tick 14.
	for i := 0; i < 13; i++ {
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != world.Dirt {
		t.Fatalf("block broke after 13 of 15 ticks: %d", got)
	}
	s.digTickStep()

	if got := s.world.GetBlock(pos); got != world.Air {
		t.Fatalf("block = %d, want air", got)
	}
	// The dirt drop is now an item entity.
	s.entities.mu.RLock()
	var found *Entity
	for _, e := range s.entities.byID {
		if e.Item.ID == world.ItemIDs["dirt"] {
			found = e
		}
	}
	s.entities.mu.RUnlock()
	if found == nil {
		t.Fatal("no dirt item entity spawned")
	}
	if found.PickupDelay != 10 {
		t.Fatalf("pickup delay = %d, want 10", found.PickupDelay)
	}
}

func TestSurvivalFinishBreaksTrackedStart(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Dirt)

	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digFinish)
	for i := 0; i < 15; i++ {
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != world.Air {
		t.Fatal("tracked dig did not break on finish")
	}
}

// A dig that is never committed by a finish is not destroyed, however
// long the player stares at it (verified against the real server).
func TestSurvivalStartAloneNeverBreaks(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Starr")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Dirt)

	s.handleDigSurvival(sess, pos, digStart)
	for i := 0; i < 600; i++ {
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != world.Dirt {
		t.Fatal("an uncommitted dig broke the block")
	}
}

// An abort discards the dig entirely, and the finish that follows has
// nothing to commit (the real server ignores a stop with no start).
func TestSurvivalFinishAfterCancel(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Fickle")
	pos := world.Pos{X: 1}
	s.world.SetBlock(pos, world.Dirt)
	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digCancel)
	for range 200 {
		s.digTickStep()
	}
	if sess.digActive || sess.digDelayed || s.world.GetBlock(pos) != world.Dirt {
		t.Fatal("cancel alone must stop the dig and leave dirt intact")
	}
	s.handleDigSurvival(sess, pos, digFinish)
	if s.world.GetBlock(pos) != world.Air {
		t.Fatal("late finish forgot the canceled target")
	}
}

func TestSurvivalFinishAfterEarlyCancel(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Fickle")
	pos := world.Pos{X: 1}
	s.world.SetBlock(pos, world.Dirt)
	s.handleDigSurvival(sess, pos, digStart)
	for range 3 {
		s.digTickStep()
	}
	s.handleDigSurvival(sess, pos, digCancel)
	s.handleDigSurvival(sess, pos, digFinish)
	for range 10 {
		s.digTickStep()
	}
	if !sess.digDelayed || s.world.GetBlock(pos) != world.Dirt {
		t.Fatal("expected delayed break at frame 13")
	}
	s.digTickStep()
	if s.world.GetBlock(pos) != world.Air {
		t.Fatal("early finish lost elapsed progress")
	}
}

// A stop that arrives before the progress completes does not cancel
// the dig: vanilla arms hasDelayedDestroy and the block still breaks
// once the tick count crosses the requirement — even across a restart
// on the same pos, since the delayed arm is not touched by a new start.
func TestSurvivalEarlyStopArmsDelayedBreak(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Twitchy")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Dirt)

	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digFinish)
	for i := 0; i < 8; i++ {
		s.digTickStep()
	}
	// The arm survives a fresh start on the same block.
	s.handleDigSurvival(sess, pos, digStart)
	for i := 0; i < 5; i++ {
		s.digTickStep()
		if got := s.world.GetBlock(pos); got != world.Dirt {
			t.Fatalf("delayed break fired early at tick %d", 9+i)
		}
	}
	s.digTickStep()
	if got := s.world.GetBlock(pos); got != world.Air {
		t.Fatal("delayed destroy did not break the block")
	}
}

// A stop that arrives after the progress completed breaks the block
// inside the action handler — no further tick is needed.
func TestSurvivalLateStopBreaksImmediately(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Dirt)

	s.handleDigSurvival(sess, pos, digStart)
	for i := 0; i < 14; i++ {
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != world.Dirt {
		t.Fatal("held dig broke the block on its own")
	}
	s.handleDigSurvival(sess, pos, digFinish)
	if got := s.world.GetBlock(pos); got != world.Air {
		t.Fatal("finish at full progress did not break the block")
	}
	if sess.digDelayed {
		t.Fatal("full dig armed the delayed destroy")
	}
}

// Out-of-reach digs are refused outright.
func TestSurvivalDigBeyondReachIgnored(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Farmer")
	pos := world.Pos{X: 12, Y: 0, Z: 12}
	s.world.SetBlock(pos, world.Dirt)

	var start protocol.Buffer
	start.VarInt(digStart)
	start.Position(12, 0, 12)
	start.Byte(1)
	start.VarInt(42)
	s.handleDig(sess, protocol.Packet{ID: IDPlayPlayerActionSB, Data: start.Bytes()})
	if updates, acks := drainAcks(t, sess); len(updates) != 0 || len(acks) != 1 || acks[0] != 42 {
		t.Fatalf("distant dig updates=%d acks=%v", len(updates), acks)
	}
	if sess.digActive {
		t.Fatal("started a dig twelve blocks away")
	}
}

func TestSurvivalInitialFinishTargetsOrigin(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	other := world.Pos{X: 1}
	origin := world.Pos{}
	s.world.SetBlock(other, world.Dirt)
	s.world.SetBlock(origin, world.Dirt)
	for range 16 {
		s.digTickStep()
	}
	s.handleDigSurvival(sess, other, digFinish)
	if sess.digDelayed || s.world.GetBlock(other) != world.Dirt {
		t.Fatal("unrelated finish changed the target")
	}
	s.handleDigSurvival(sess, origin, digFinish)
	if s.world.GetBlock(origin) != world.Air {
		t.Fatal("initial finish missed the origin")
	}
}

func TestSurvivalStoneNeedsTool(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	pos := world.Pos{X: 0, Y: 0, Z: 0}
	s.world.SetBlock(pos, world.Stone)

	s.handleDigSurvival(sess, pos, digStart)
	// Stone needs a pickaxe, so bare hands run at the slow rate: 150
	// ticks, 7.5 seconds.
	for i := 0; i < 103; i++ {
		s.digTickStep()
	}
	s.handleDigSurvival(sess, pos, digFinish)
	// The stop arrives below 70% and arms the delayed destroy. The
	// first tick counts at start, so the delay completes at tick 149.
	for tick := 103; tick < 149; tick++ {
		if got := s.world.GetBlock(pos); got != world.Stone {
			t.Fatalf("stone broke at tick %d without a pickaxe", tick)
		}
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != world.Air {
		t.Fatalf("stone did not break: %d", got)
	}
	s.entities.mu.RLock()
	n := len(s.entities.byID)
	s.entities.mu.RUnlock()
	if n != 0 {
		t.Fatalf("stone dropped %d entities without a pickaxe", n)
	}
}

func TestSurvivalBedrockUnbreakable(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Miner")
	pos := world.Pos{X: 4, Y: -64, Z: 4}
	blk := s.world.GetBlock(pos)
	if name, _ := world.StateOwner(blk); name != "bedrock" {
		t.Fatalf("expected bedrock at floor, got %q", name)
	}
	s.handleDigSurvival(sess, pos, digStart)
	s.handleDigSurvival(sess, pos, digFinish)
	for i := 0; i < 400; i++ {
		s.digTickStep()
	}
	if got := s.world.GetBlock(pos); got != blk {
		t.Fatal("bedrock broke")
	}
}

func TestItemPickup(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Collector")
	e := s.spawnItemDrop(dimOverworld, world.Pos{X: 0, Y: 0, Z: 0}, ItemStack{ID: world.ItemIDs["dirt"], Count: 3})
	if e == nil {
		t.Fatal("no item entity")
	}
	e.PickupDelay = 0
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(e.ID); !ok {
		t.Fatal("world-only tick picked up regular item")
	}
	if got := sess.stackAt(invSlotForHotbar(0)); !got.Empty() {
		t.Fatalf("world-only tick changed inventory: %+v", got)
	}
	// survivalSession uses the admitted placeSession fixture. Pickup is
	// driven by the connection's player tick, independently of world age.
	s.playerTickOwned()
	if _, ok := s.entities.GetPtr(e.ID); ok {
		t.Fatal("player tick did not remove picked-up item")
	}
	if got := sess.stackAt(invSlotForHotbar(0)); got != (ItemStack{ID: world.ItemIDs["dirt"], Count: 3}) {
		t.Fatalf("inventory = %+v", got)
	}
}

func TestSurvivalJoinMode(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	c, pr, _ := joinPlay(t, s, "Survivor")
	defer c.Close()
	join, err := waitPacket(t, pr, IDPlayJoinGame)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(join.Data)
	if _, err := r.Int(); err != nil { // entity id
		t.Fatal(err)
	}
	if _, err := r.Bool(); err != nil { // hardcore
		t.Fatal(err)
	}
	n, _ := r.VarInt()
	for i := int32(0); i < n; i++ {
		if _, err := r.String(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ { // players, view, sim
		if _, err := r.VarInt(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ { // reduced debug, respawn, limited crafting
		if _, err := r.Bool(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.VarInt(); err != nil { // dimension type
		t.Fatal(err)
	}
	if _, err := r.String(); err != nil { // dimension name
		t.Fatal(err)
	}
	if _, err := r.Long(); err != nil { // seed
		t.Fatal(err)
	}
	mode, err := r.Byte()
	if err != nil || mode != GameModeSurvival {
		t.Fatalf("game mode = %d, err %v", mode, err)
	}
}

func TestSurvivalPlaceConsumesItem(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Builder")
	s.world.SetBlock(world.Pos{X: 0, Y: 0, Z: 0}, world.Stone)
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["dirt"], Count: 2})
	sess.held.Store(0)
	// Stand clear of the target cell: an obstructing player refuses
	// the place (Level.isUnobstructed).
	sess.setPos(0.5, 2, 0.5, 0, 90, true)

	seq := int32(9)
	// Click the stone's top face: target (0,1,0).
	s.handleUseItem(sess, useItemPkt(0, 0, 0, 0, 1, &seq))

	if got := s.world.GetBlock(world.Pos{X: 0, Y: 1, Z: 0}); got != world.Dirt {
		t.Fatalf("placed block = %d, want dirt", got)
	}
	if got := sess.stackAt(invSlotForHotbar(0)); got.Count != 1 || got.ID != world.ItemIDs["dirt"] {
		t.Fatalf("held stack = %+v, want 1 dirt", got)
	}
}

func TestCreativePlaceKeepsItem(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Builder", 0.5, 0.5, 0.5)
	s.world.SetBlock(world.Pos{X: 0, Y: 0, Z: 0}, world.Stone)
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["dirt"], Count: 2})
	sess.held.Store(0)

	seq := int32(3)
	s.handleUseItem(sess, useItemPkt(0, 0, 0, 0, 1, &seq))
	if got := sess.stackAt(invSlotForHotbar(0)).Count; got != 2 {
		t.Fatalf("creative consumed item: count %d", got)
	}
}

func TestSummonAndKillMob(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	sess := survivalSession(t, s, "Hunter")
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 0.5, 0, 0.5, false)
	if !ok {
		t.Fatal("summon failed")
	}
	if e.Health != 10 || !e.Living {
		t.Fatalf("pig = %+v", e)
	}
	for i := 0; i < 10; i++ {
		e.invulnTicks = 0 // bypass the post-hit grace window
		s.damageMob(e, 1, "generic", nil, nil)
	}
	// die() leaves a twenty-tick corpse; tick the poof through.
	for i := 0; i < 20; i++ {
		s.mobTickStep()
	}
	if _, ok := s.entities.Get(e.ID); ok {
		t.Fatal("pig survived ten hits")
	}
	_ = sess
}

func TestPigDropsPorkchop(t *testing.T) {
	s := New("unused")
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 4.5, 4, 4.5, false)
	if !ok {
		t.Fatal("summon failed")
	}
	for i := 0; i < 10; i++ {
		e.invulnTicks = 0 // bypass the post-hit grace window
		s.damageMob(e, 1, "generic", nil, nil)
	}
	s.entities.mu.RLock()
	var drop *Entity
	for _, ent := range s.entities.byID {
		if ent.Item.ID == world.ItemIDs["porkchop"] {
			drop = ent
		}
	}
	s.entities.mu.RUnlock()
	if drop == nil {
		t.Fatal("pig dropped no porkchop")
	}
	if drop.Item.Count < 1 || drop.Item.Count > 3 {
		t.Fatalf("porkchop count = %d, want 1..3", drop.Item.Count)
	}
}

func TestSummonRejectsUnknown(t *testing.T) {
	s := New("unused")
	if _, ok := s.summonMob(s.dims[dimOverworld], "ender_dragon_egg", 0, 0, 0, false); ok {
		t.Fatal("summoned an unsupported entity")
	}
}

func TestMobGravity(t *testing.T) {
	s := New("unused")
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 0, 100, 0, false)
	if !ok {
		t.Fatal("summon failed")
	}
	before := e.Y
	s.mobTickStep()
	if e.Y != before || e.MotionY != -0.0784000015258789 || e.Grounded || e.FallDist != 0 {
		t.Fatalf("first gravity frame: y=%g motion=%g grounded=%t distance=%g", e.Y, e.MotionY, e.Grounded, e.FallDist)
	}
	s.mobTickStep()
	if e.Y != before-0.0784000015258789 || e.MotionY != -0.1552320045166016 || e.Grounded || e.FallDist != 0.07840000092983246 {
		t.Fatalf("second gravity frame: y=%g motion=%g grounded=%t distance=%g", e.Y, e.MotionY, e.Grounded, e.FallDist)
	}
}

func TestSummonCommand(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Summoner", 0.5, 0.5, 0.5)
	if out := s.runSummon("Summoner", nil); out.text != "Usage: /summon <entity>" {
		t.Fatalf("usage = %q", out.text)
	}
	if out := s.runSummon("Summoner", []string{"nope"}); out.text != "Unknown entity: nope" {
		t.Fatalf("unknown = %q", out.text)
	}
	if out := s.runSummon("Summoner", []string{"pig"}); out.comp.translate != "commands.summon.success" {
		t.Fatalf("summon = %q", out.comp.translate)
	}
	if s.entities.Count() != 1 {
		t.Fatalf("entities = %d, want 1", s.entities.Count())
	}
	_ = sess
}

func TestDeathDropsInventory(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	sess := survivalSession(t, s, "Mortal")
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["dirt"], Count: 5})
	sess.setStack(slotMainStart, ItemStack{ID: world.ItemIDs["stone"], Count: 12})

	s.killPlayer(sess, literal("test"))
	if !sess.dead {
		t.Fatal("not dead")
	}
	if !sess.stackAt(invSlotForHotbar(0)).Empty() || !sess.stackAt(slotMainStart).Empty() {
		t.Fatal("inventory survived death")
	}
	found := map[int32]int32{}
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if e.Item.ID != 0 {
			found[e.Item.ID] += e.Item.Count
		}
	}
	s.entities.mu.RUnlock()
	if found[world.ItemIDs["dirt"]] != 5 || found[world.ItemIDs["stone"]] != 12 {
		t.Fatalf("drops = %v", found)
	}
}

func TestXPOrbPickup(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.GameMode = GameModeSurvival
	sess := survivalSession(t, s, "Learner")
	e := s.spawnXPOrb(dimOverworld, 0.5, 0.5, 0.5, 5)
	if e == nil {
		t.Fatal("no orb")
	}
	if !sess.gameplayTickReady() || !sess.spawned.Load() {
		t.Fatal("player was not admitted for a gameplay frame")
	}
	s.playerTickOwned()
	if s.entities.Count() != 0 {
		t.Fatalf("orb not collected: %d entities", s.entities.Count())
	}
	if sess.xpTotal != 5 {
		t.Fatalf("xp total = %d, want 5", sess.xpTotal)
	}
	if sess.xpLevel != 0 {
		t.Fatalf("xp level = %d, want 0", sess.xpLevel)
	}
}

func TestExperienceLevelThresholds(t *testing.T) {
	cases := []struct {
		total  int32
		level  int32
		prog   float32
		approx bool
	}{
		{0, 0, 0, false},
		{7, 1, 0, false},
		{8, 1, 1.0 / 9.0, true},
		{16, 2, 0, false},
		{315, 15, 0, false},
		{352, 16, 0, false},
	}
	for _, c := range cases {
		level, prog := xpLevelForTotal(c.total)
		if level != c.level {
			t.Fatalf("xp %d level = %d, want %d", c.total, level, c.level)
		}
		if c.approx {
			continue
		}
		if prog != c.prog {
			t.Fatalf("xp %d progress = %v, want %v", c.total, prog, c.prog)
		}
	}

	// The stateful giveExperiencePoints walk must land on the same
	// level/progress a from-scratch total implies (progress to float32
	// walk tolerance).
	for _, c := range cases {
		s := New("unused")
		sess := placeSession(t, s, "XpWalk", 0.5, 2, 0.5)
		sess.giveExperiencePoints(c.total)
		if sess.xpLevel != c.level {
			t.Fatalf("xp %d walked level = %d, want %d", c.total, sess.xpLevel, c.level)
		}
		if d := sess.xpProgress - c.prog; d < -1e-6 || d > 1e-6 {
			t.Fatalf("xp %d walked progress = %v, want %v", c.total, sess.xpProgress, c.prog)
		}
		if sess.xpTotal != c.total {
			t.Fatalf("xp %d walked total = %d", c.total, sess.xpTotal)
		}
	}
}

// xpLevelForTotal converts a from-scratch XP total to the level/progress
// pair vanilla's giveExperiencePoints arrives at.
func xpLevelForTotal(total int32) (int32, float32) {
	level := int32(0)
	remaining := total
	for {
		need := xpNeededForLevel(level)
		if remaining < need {
			return level, float32(remaining) / float32(need)
		}
		remaining -= need
		level++
	}
}

func TestMobDeathSpawnsXPOrb(t *testing.T) {
	s := New("unused")
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 2.5, 2, 2.5, false)
	if !ok {
		t.Fatal("summon failed")
	}
	// Vanilla only drops XP when the last hurt came from a player
	// (lastHurtByPlayerMemoryTime > 0), so the killer session matters.
	killer := &Session{}
	for i := 0; i < 10; i++ {
		e.invulnTicks = 0 // bypass the post-hit grace window
		s.damageMob(e, 1, "generic", killer, nil)
	}
	orbType := mustEntityType("experience_orb")
	found := false
	s.entities.mu.RLock()
	for _, ent := range s.entities.byID {
		if ent.Type == orbType && ent.OrbValue >= 1 && ent.OrbValue <= 3 {
			found = true
		}
	}
	s.entities.mu.RUnlock()
	if !found {
		t.Fatal("no XP orb dropped")
	}
}

func TestMobWanderMovesOnGround(t *testing.T) {
	s := New("unused")
	// Flat grass at y=-61; spawn the pig on top.
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 4.5, -60, 4.5, false)
	if !ok {
		t.Fatal("summon failed")
	}
	startX, startZ := e.X, e.Z
	// Vanilla's RandomStrollGoal idles ~120 ticks between strolls — run
	// past this entity's deterministic interval plus walk time.
	for i := int64(0); i < strollIntervalFor(e.ID)+80; i++ {
		s.mobTickStep()
	}
	if e.X == startX && e.Z == startZ {
		t.Fatal("mob never wandered")
	}
	if e.Y != -60 {
		t.Fatalf("mob left the ground: y=%v", e.Y)
	}
	// It must stay over solid ground.
	below := world.Pos{X: int(e.X), Y: int(e.Y) - 1, Z: int(e.Z)}
	if s.world.GetBlock(below) == world.Air {
		t.Fatalf("mob walked off a ledge at %v,%v", e.X, e.Z)
	}
}

func TestMobFallsBeforeWalking(t *testing.T) {
	s := New("unused")
	e, ok := s.summonMob(s.dims[dimOverworld], "pig", 4.5, 100, 4.5, false)
	if !ok {
		t.Fatal("summon failed")
	}
	beforeX := e.X
	for i := 0; i < 10; i++ {
		s.mobTickStep()
	}
	if e.Y >= 100 {
		t.Fatalf("mob did not fall: y=%v", e.Y)
	}
	if e.X != beforeX {
		t.Fatal("mob walked while falling")
	}
}

func TestHungerExhaustionDrainsFood(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Runner")
	sess.food = 20
	sess.saturation = 0
	sess.exhaustion = 3.9
	// Exhaustion only accumulates; the food tick spends it.
	sess.addExhaustion(0.2)
	s.hungerTickStep()
	if sess.food != 19 {
		t.Fatalf("food = %d, want 19", sess.food)
	}
	// Saturation absorbs exhaustion before food does.
	sess.saturation = 5
	sess.exhaustion = 3.9
	sess.addExhaustion(0.2)
	s.hungerTickStep()
	if sess.saturation != 4 || sess.food != 19 {
		t.Fatalf("saturation = %v food = %d, want 4/19", sess.saturation, sess.food)
	}
}

func TestHungerRegeneration(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	c, pr, _ := joinPlay(t, s, "Healer")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)
	sess := s.findSessionByName("Healer")
	sess.health = 10
	sess.food = 20
	sess.saturation = 5
	// Vanilla's fed regen heals min(saturation,6)/6 every ten ticks;
	// eighty ticks at saturation five lands eight heals.
	for i := 0; i < 80; i++ {
		s.playerTick()
	}
	if sess.health <= 10 || sess.health >= 20 {
		t.Fatalf("health = %v, want a partial heal", sess.health)
	}
	// The regeneration syncs a Set Health per heal; the last one reports
	// the final health.
	var last float32
	deadline := time.Now().Add(2 * time.Second)
	for {
		p, err := waitPacket(t, pr, IDPlaySetHealth)
		if err != nil {
			break
		}
		if h, _ := protocol.NewPacketReader(p.Data).Float(); h > 0 {
			last = h
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if last != sess.health {
		t.Fatalf("last set health = %v, want %v", last, sess.health)
	}
}

func TestStarvationDamages(t *testing.T) {
	s := New("unused")
	sess := survivalSession(t, s, "Starver")
	sess.food = 0
	sess.health = 5
	for i := 0; i < 80; i++ {
		s.hungerTickStep()
	}
	if sess.health != 4 {
		t.Fatalf("health = %v, want 4", sess.health)
	}
	// Never starves below 1.
	sess.health = 1
	for i := 0; i < 160; i++ {
		s.hungerTickStep()
	}
	if sess.health != 1 {
		t.Fatalf("health = %v, want 1 (floor)", sess.health)
	}
}

func TestSprintDrainsHungerOverMovement(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	c, pr, pw := joinPlay(t, s, "Sprinter")
	defer c.Close()
	confirmSpawnTeleport(t, pr, pw)
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)
	sess := s.findSessionByName("Sprinter")
	s.simulationAction(func() {
		sess.sprinting = true
		sess.saturation = 0
		sess.food = 20
		sess.exhaustion = 3.5
	})

	// Sprint far enough to drain one food point (0.1 per block); the
	// spend happens on the food tick, not inside the move handler.
	for i := 0; i < 6; i++ {
		sendPosRot(t, pw, float64(10+i), -60, 0.5, 0, 0, true)
	}
	waitForHungerActions(t, pr, pw)
	s.playerTick()
	if sess.food != 19 {
		t.Fatalf("food = %d, want 19 after sprinting", sess.food)
	}
}

func sendUseItem(t *testing.T, pw *protocol.Writer) {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(0) // hand
	b.VarInt(1) // sequence
	b.Float(0)
	b.Float(0)
	if err := pw.WritePacket(IDPlayUseItemSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// A matching pong shows that the reader has finished all prior movement
// or use handlers before the test advances the next player frame.
func waitForHungerActions(t *testing.T, pr *protocol.Reader, pw *protocol.Writer) {
	t.Helper()
	const request = 0x4561746572
	var b protocol.Buffer
	b.Long(request)
	if err := pw.WritePacket(IDPlayPingRequestSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	p, err := waitPacket(t, pr, IDPlayPongResponseCB)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(p.Data)
	if got, err := r.Long(); err != nil || got != request || r.Remaining() != 0 {
		t.Fatalf("pong %x", p.Data)
	}
}

func TestEatingRestoresHunger(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	c, pr, pw := joinPlay(t, s, "Eater")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)
	sess := s.findSessionByName("Eater")
	s.simulationAction(func() {
		sess.health = 20
		sess.food = 10
		sess.saturation = 0
		sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["bread"], Count: 1})
	})
	sendUseItem(t, pw)
	waitForHungerActions(t, pr, pw)
	s.simulationAction(func() {
		if sess.eatingTicks != 32 || sess.usingItemID != world.ItemIDs["bread"] {
			t.Fatalf("bread use did not start: item %d ticks %d", sess.usingItemID, sess.eatingTicks)
		}
		for i := 0; i < 32; i++ {
			s.tickConsume(sess)
		}
		if sess.food != 15 {
			t.Fatalf("food = %d, want 15", sess.food)
		}
		if sess.saturation != 6 {
			t.Fatalf("saturation = %v, want 6", sess.saturation)
		}
		if !sess.stackAt(invSlotForHotbar(0)).Empty() {
			t.Fatal("bread not consumed")
		}
	})
	// The health sync lands on the player tick after the flag is set.
	s.playerTick()
	if _, err := waitPacket(t, pr, IDPlaySetHealth); err != nil {
		t.Fatalf("health sync: %v", err)
	}
}

func TestGoldenAppleAlwaysEdible(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	c, pr, pw := joinPlay(t, s, "Eater")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)
	sess := s.findSessionByName("Eater")
	s.simulationAction(func() {
		sess.food = 20
		sess.saturation = 5
		sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["golden_apple"], Count: 1})
	})
	sendUseItem(t, pw)
	waitForHungerActions(t, pr, pw)
	s.simulationAction(func() {
		if sess.eatingTicks != 32 || sess.usingItemID != world.ItemIDs["golden_apple"] {
			t.Fatalf("golden_apple use did not start: item %d ticks %d", sess.usingItemID, sess.eatingTicks)
		}
	})
}
