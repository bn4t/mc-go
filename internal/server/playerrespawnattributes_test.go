package server

import (
	"bytes"
	"math"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestPlayerRespawnAttributeNewBody(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "BodyAttrs")
	s.simulationAction(func() {
		e, _ := s.entities.GetPtr(sess.entityID.Load())
		e.AttrBase = map[string]float64{"movement_speed": .3, "max_health": 30, "luck": 10}
		e.AttrMods = map[string]map[string]attrMod{"luck": {"test:permanent": {value: .25, permanent: true}}}
		e.playerEquipmentAttrsInit, e.playerArmorAttrsInit = true, true
		sess.walkingSpeed, sess.walkingSpeedSet = .3, true
		sess.effects = map[int32]mobEffectInst{effectGlowing: {expiry: 100}, effectAbsorption: {expiry: 100}, effectLevitation: {expiry: 100}}
		sess.absorb = 4
		sess.levitationStart, sess.levitationStartTick = []float64{1, 2, 3}, 50
		sess.raidOmenPos = new(world.Pos)
		if got := s.resetPlayerBodyAttributes(sess); got != 30 {
			t.Fatalf("health %v", got)
		}
		if len(e.AttrMods) != 0 || len(sess.effects) != 0 {
			t.Fatal("old modifiers/effects survived")
		}
		if sess.absorb != 0 || sess.levitationStart != nil || sess.levitationStartTick != 0 || sess.raidOmenPos != nil {
			t.Fatal("old effect-dependent body state survived")
		}
		if e.AttrBase["movement_speed"] != .3 || e.AttrBase["luck"] != 10 {
			t.Fatal("raw bases changed")
		}
		if e.playerEquipmentAttrsInit || e.playerArmorAttrsInit {
			t.Fatal("equipment scan not reset")
		}
		if sess.playerWalkingSpeed() != .1 {
			t.Fatal("ability constructor default not restored")
		}
		if !e.AttrsDirty["luck"] || !e.AttrsDirty["max_health"] || !e.AttrsDirty["movement_speed"] {
			t.Fatal("new-body attribute instances not dirtied")
		}
		for _, tc := range []struct {
			base float64
			want float32
		}{{math.NaN(), 1}, {-4, 1}, {math.Inf(1), 1024}, {2048, 1024}} {
			e.AttrBase["max_health"] = tc.base
			if got := s.resetPlayerBodyAttributes(sess); got != tc.want {
				t.Fatalf("base %v health %v want %v", tc.base, got, tc.want)
			}
		}
	})
}

func TestSpectatorReachMetadataOrder(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	p := entityViewer(t, s, ProtocolVersion, "NewSpectator")
	other := entityViewer(t, s, ProtocolVersion, "Observer")
	p.active.Store(true)
	e, ok := s.entities.GetPtr(p.entityID.Load())
	if !ok {
		t.Fatal("missing player body")
	}
	other.setTracked(e.ID, true)
	s.simulationAction(func() {
		e.Living, e.javaPlayer = false, p
		// A steady tracker has already sent the initial movement packet.
		s.latchSyncBaseline(e)
		e.SyncCount = 1
		p.setMode(GameModeSpectator)
		p.effectSharedFlags = 0x20
		p.queueSharedFlags()
		e.markAttrDirty("block_interaction_range")
		e.markAttrDirty("entity_interaction_range")
		s.mobSyncFlush(e)
		s.poseFlush(p)
	})
	var flags, reach protocol.Buffer
	flags.VarInt(e.ID)
	flags.Raw([]byte{0, 0, 0x20, 255})
	reach.VarInt(e.ID)
	reach.VarInt(2)
	writeAttrEntry(&reach, attrBlockInteractionRange, 4.5)
	writeAttrEntry(&reach, attrEntityInteractionRange, 3)
	for i, viewer := range []*Session{p, other} {
		packets := entityPackets(t, viewer)
		if len(packets) != 2 {
			t.Fatalf("viewer %d got %d packets, want flags then reach", i, len(packets))
		}
		if got := packets[0]; got.id != IDPlayEntityMetadata || !bytes.Equal(got.data, flags.Bytes()) {
			t.Fatalf("viewer %d first packet %x %x, want flags %x", i, got.id, got.data, flags.Bytes())
		}
		if got := packets[1]; got.id != IDPlayUpdateAttributes || !bytes.Equal(got.data, reach.Bytes()) {
			t.Fatalf("viewer %d second packet %x %x, want reach %x", i, got.id, got.data, reach.Bytes())
		}
	}
}

func TestRespawnTrackerStartsFromNewBody(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "NewTracker", .5, 160, .5)
	e := s.entities.Spawn(&Entity{
		Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess,
		X: .5, Y: 160, Z: .5, HeadYaw: 120, Grounded: true,
		AttrBase: map[string]float64{"movement_speed": .3, "block_interaction_range": 6},
	})
	sess.setEntityID(e.ID)
	s.simulationAction(func() {
		sess.setMode(GameModeCreative)
		s.latchSyncBaseline(e)
		e.SyncCount, e.teleportDelay = 53, 401
		e.PosDirty, e.NeedsSync, e.dismountPending = true, true, true
		sess.dead = true
		s.respawnPlayer(sess)
		x, y, z, yaw, pitch, _ := sess.Pos()
		if !e.syncInit || e.syncPos != [3]float64{x, y, z} ||
			e.lastYRotB != angleByte(yaw) || e.lastXRotB != angleByte(pitch) ||
			e.HeadYaw < 0 || e.HeadYaw > 2*math.Pi || e.lastYHeadB != angleByte(e.HeadYaw) {
			t.Fatal("tracker did not start at the replacement position and angles")
		}
		if e.SyncCount != 0 || e.teleportDelay != 0 || e.Grounded || e.wasOnGround || e.PosDirty || e.NeedsSync || e.dismountPending {
			t.Fatal("old movement state survived death")
		}
		for _, name := range []string{"movement_speed", "block_interaction_range", "entity_interaction_range"} {
			if !e.AttrTouched[name] || !e.AttrsDirty[name] {
				t.Errorf("missing initial %s instance", name)
			}
		}
		if !sess.respawnHealthDirty || !sess.healthDirty.Load() || !sess.respawnReachPending {
			t.Fatal("missing pending replacement updates")
		}
		// The first dirty packet goes to the owner and all tracking
		// viewers. Setting Creative mode alone must not add either
		// range modifier to this new body's base instances.
		var bases protocol.Buffer
		bases.VarInt(e.ID)
		bases.VarInt(3)
		writeAttrEntry(&bases, attrBlockInteractionRange, 6)
		writeAttrEntry(&bases, attrEntityInteractionRange, 3)
		writeAttrEntry(&bases, attrMovementSpeed, .3)
		first := mobSyncAttrs(e, s.clock.count)
		if !bytes.Equal(first, bases.Bytes()) {
			t.Fatalf("replacement attributes %x, want %x", first, bases.Bytes())
		}
		s.playerTickOwned()
		if e.SyncCount != 1 || e.HeadYaw != yaw || e.AttrDirty || sess.respawnHealthDirty || sess.healthDirty.Load() || !sess.respawnReachPending {
			t.Fatal("first frame did not flush health and bare attributes before reach")
		}
		s.playerTickOwned()
		if !sess.respawnReachPending {
			t.Fatal("reach sent before the next tracker interval")
		}
		s.playerTickOwned()
		if sess.respawnReachPending || e.lastYHeadB != angleByte(yaw) {
			t.Fatal("reach and head did not settle at the next tracker interval")
		}
		e.markAttrDirty("block_interaction_range")
		e.markAttrDirty("entity_interaction_range")
		var regular protocol.Buffer
		regular.VarInt(e.ID)
		regular.VarInt(2)
		writeAttrEntry(&regular, attrBlockInteractionRange, 6, attrBlockMod())
		writeAttrEntry(&regular, attrEntityInteractionRange, 3, attrEntityMod())
		if got := mobSyncAttrs(e, s.clock.count); !bytes.Equal(got, regular.Bytes()) {
			t.Fatalf("settled attributes %x, want %x", got, regular.Bytes())
		}
	})
}
