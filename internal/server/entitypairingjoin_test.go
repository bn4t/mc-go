package server

import (
	"bytes"
	"testing"

	"mc-go/api/frontend"
	"mc-go/internal/protocol"
)

// Initial chunk delivery may pair an entity before the join burst runs.
// A later newly eligible chunk still needs its first pairing.
func TestJoinBurstPreservesExistingAndNewPairings(t *testing.T) {
	s, observer := trackingFixture(3, 1)
	first, _ := s.entities.GetPtr(2)
	later, _ := s.entities.GetPtr(3)
	first.X, first.Z = 1, 1
	observer.trackedEnts = map[int32]struct{}{}
	observer.sent = map[[2]int]bool{{0, 0}: true}
	spawns := func() []int32 {
		var ids []int32
		for _, p := range entityPackets(t, observer) {
			if p.id == observer.ids().PlaySpawnEntity {
				id, err := protocol.NewPacketReader(p.data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
		}
		return ids
	}
	s.evalPair(observer, first)
	if ids := spawns(); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("initial chunk pairing%v", ids)
	}
	if err := s.sendEntitySpawnsTo(observer); err != nil {
		t.Fatal(err)
	}
	if ids := spawns(); len(ids) != 0 {
		t.Fatalf("join duplicated pairings%v", ids)
	}
	if observer.tracksEntity(later.ID) {
		t.Fatal("entity in unseen chunk marked paired")
	}
	observer.sent[[2]int{2, 0}] = true
	if err := s.sendEntitySpawnsTo(observer); err != nil {
		t.Fatal(err)
	}
	if ids := spawns(); len(ids) != 1 || ids[0] != later.ID {
		t.Fatalf("newly eligible pairing%v", ids)
	}
	if err := s.sendEntitySpawnsTo(observer); err != nil {
		t.Fatal(err)
	}
	if ids := spawns(); len(ids) != 0 {
		t.Fatalf("repeat join duplicated%v", ids)
	}
}

func TestPendingGroundedMovementSharesPairingBase(t *testing.T) {
	s, first := trackingFixture(3, 3)
	var owner, later *Session
	s.sessions.Range(func(_, value any) bool {
		viewer := value.(*Session)
		switch viewer.entityID.Load() {
		case 2:
			owner = viewer
		case 3:
			later = viewer
		}
		return true
	})
	if owner == nil || later == nil {
		t.Fatal("missing moving player or second observer")
	}
	e, _ := s.entities.GetPtr(owner.entityID.Load())
	owner.playerRecord.java = owner
	e.javaPlayer, e.Dim = owner, dimOverworld
	first.spawned.Store(true)
	first.setTracked(e.ID, true)
	later.spawned.Store(true)

	start := frontend.Movement{X: .5 + 1.0/16384, Y: 65, Z: .5, OnGround: true}
	s.commitPlayerPoseWithEffectsOwned(&owner.playerRecord, start, true, false, playerTakeoff{}, nil)
	entityPacketOf(t, entityPackets(t, first), first.ids().PlayEntityTeleportCB)
	move := start
	move.X += .125
	move.Yaw, move.Pitch = 22.6, -11.3
	s.commitPlayerPoseWithEffectsOwned(&owner.playerRecord, move, true, false, playerTakeoff{}, nil)
	if packets := entityPackets(t, first); len(packets) != 0 {
		t.Fatalf("grounded movement was published before the tracker pass: %v", packets)
	}

	s.pairEnt(later, e)
	spawn := protocol.NewPacketReader(entityPacketOf(t, entityPackets(t, later), later.ids().PlaySpawnEntity))
	entityID, idErr := spawn.VarInt()
	_, uuidErr := spawn.Read(16)
	_, typeErr := spawn.VarInt()
	x, xErr := spawn.Double()
	y, yErr := spawn.Double()
	z, zErr := spawn.Double()
	if idErr != nil || uuidErr != nil || typeErr != nil || xErr != nil || yErr != nil || zErr != nil {
		t.Fatalf("invalid pairing spawn: %v %v %v %v %v %v", idErr, uuidErr, typeErr, xErr, yErr, zErr)
	}
	if entityID != e.ID || x != start.X || y != start.Y || z != start.Z {
		t.Fatalf("pairing sent entity %d at (%g,%g,%g), want %d at (%g,%g,%g)", entityID, x, y, z, e.ID, start.X, start.Y, start.Z)
	}

	e.SyncCount = s.entitySyncInterval(e)
	s.playerHeadTrackingTick(owner)
	var wantMove, wantHead protocol.Buffer
	wantMove.VarInt(e.ID)
	wantMove.Raw([]byte{2, 0, 0, 0, 0, 0, 16, 247, 1})
	wantHead.VarInt(e.ID)
	wantHead.Byte(16)
	for _, viewer := range []*Session{first, later} {
		packets := entityPackets(t, viewer)
		if len(packets) != 2 || packets[0].id != viewer.ids().PlayMoveEntityPosRot || packets[1].id != viewer.ids().PlayRotateHead ||
			!bytes.Equal(packets[0].data, wantMove.Bytes()) || !bytes.Equal(packets[1].data, wantHead.Bytes()) {
			t.Fatalf("observer %d got %v, want position/rotation %x and head %x", viewer.entityID.Load(), packets, wantMove.Bytes(), wantHead.Bytes())
		}
	}
}

func TestDeferredViewerSectionTracking(t *testing.T) {
	s := simulationTestServer(t)
	s.SetFrozen(true)
	viewer := entityViewer(t, s, 776, "Watching")
	viewer.sent = map[[2]int]bool{{0, 0}: true}
	viewer.deferChunkPairing = true
	viewer.lastTrackSect = sectOf(.5, -60, .5)
	anchor := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 2.5, Y: -60, Z: .5})
	s.evalChunkPairs(viewer, [][2]int{{0, 0}})
	s.entityTrackStep()
	viewer.setPos(1.5, -60, .5, 0, 0, true)
	s.playerHeadTrackingTick(viewer)
	if viewer.tracksEntity(anchor.ID) {
		t.Fatal("column or same-section teleport paired the boat")
	}
	fresh := s.entities.Spawn(&Entity{Type: anchor.Type, Dim: dimOverworld, X: 3.5, Y: -60, Z: .5})
	s.broadcastEntitySpawn(nil, *fresh)
	if !viewer.tracksEntity(fresh.ID) || viewer.tracksEntity(anchor.ID) {
		t.Fatal("new spawn disturbed deferred pairing")
	}
	viewer.setPos(-1.5, -60, .5, 0, 0, true)
	s.playerHeadTrackingTick(viewer)
	if !viewer.tracksEntity(anchor.ID) {
		t.Fatal("crossing the section missed the boat")
	}
	s.playerHeadTrackingTick(viewer)
	s.retrackSession(viewer)
	counts := map[int32]int{}
	for _, p := range entityPackets(t, viewer) {
		if p.id == viewer.ids().PlaySpawnEntity {
			id, err := protocol.NewPacketReader(p.data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			counts[id]++
		}
	}
	if counts[anchor.ID] != 1 || counts[fresh.ID] != 1 {
		t.Fatalf("spawn counts %v", counts)
	}
}

func TestPlayerPairingEquipment(t *testing.T) {
	s := simulationTestServer(t)
	owner := entityViewer(t, s, 776, "Equipped")
	viewer := entityViewer(t, s, 776, "Current")
	legacy := entityViewer(t, s, 775, "Legacy")
	e, _ := s.entities.GetPtr(owner.entityID.Load())
	e.javaPlayer = owner
	e.Living = false
	if playerPairingEquipment(owner) != nil {
		t.Fatal("empty equipment produced a packet")
	}
	owner.setStack(invSlotForHotbar(0), ItemStack{ID: 1, Count: 3})
	owner.setStack(slotArmorStart, ItemStack{ID: 2, Count: 1})
	for _, v := range []*Session{viewer, legacy} {
		v.setTracked(e.ID, true)
		if err := s.sendEntityTo(v, e); err != nil {
			t.Fatal(err)
		}
	}
	s.publishPlayerEquipment(owner, true)
	for _, v := range []*Session{viewer, legacy} {
		bundled := false
		count := 0
		for _, p := range entityPackets(t, v) {
			switch p.id {
			case v.ids().PlayBundleDelimiter:
				bundled = !bundled
			case v.ids().PlaySetEquipment:
				count++
				if bundled != (v == viewer) {
					t.Fatalf("protocol %d bundled=%t", v.ver.Protocol, bundled)
				}
				if v == viewer {
					want := protocol.AppendVarInt(nil, e.ID)
					want = append(want, 128, 3, 1, 0, 0, 5, 1, 2, 0, 0)
					if !bytes.Equal(p.data, want) {
						t.Fatalf("equipment %x want %x", p.data, want)
					}
				}
			}
		}
		if bundled || count != 1 {
			t.Fatalf("protocol %d open=%t count=%d", v.ver.Protocol, bundled, count)
		}
	}
	if !owner.equipInit || owner.lastEquip[equipHelmet].ID != 2 {
		t.Fatal("missing equipment baseline")
	}
}
