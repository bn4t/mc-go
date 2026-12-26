package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

// The new viewer must be able to consume the same next movement as a
// viewer who stayed in range. Only the movement pass advances that base.
func TestLateLivingPairKeepsPendingMove(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		name := "relative"
		if absolute {
			name = "absolute"
		}
		t.Run(name, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			viewer := func(name string) *Session {
				c := entityViewer(t, s, 776, name)
				c.sent = map[[2]int]bool{{0, 0}: true}
				return c
			}
			first, next, last := viewer("StayInRange"), viewer("EnterLate"), viewer("AfterMove")
			e := s.entities.Spawn(&Entity{
				Type: mustEntityType("armor_stand"), Dim: dimOverworld, Living: true, NoGravity: true,
				X: .50006, Y: -60, Z: .50009, Yaw: 45, Pitch: -15, HeadYaw: 45, Health: 20, AirSupply: 300,
			})
			pair := func(v *Session) []byte {
				t.Helper()
				s.pairEnt(v, e)
				return entityPacketOf(t, entityPackets(t, v), v.ids().PlaySpawnEntity)
			}
			start := pair(first)
			e.SyncCount, e.teleportDelay = 13, 35
			e.X += 2
			e.Z += .125
			e.PosDirty = true
			var want protocol.Buffer
			moveID := first.ids().PlayMoveEntityPos
			if absolute {
				e.Grounded = true
				e.Yaw, e.Pitch, e.HeadYaw = 90, 30, 90
				e.teleportDelay = 401
				moveID = first.ids().PlayEntityTeleportCB
				want.Raw(encodeEntityTeleport(e.ID, e.X, e.Y, e.Z, e.Yaw, e.Pitch, true))
			} else {
				want.VarInt(e.ID)
				want.Short(8192)
				want.Short(0)
				want.Short(512)
				want.Bool(false)
			}
			delay := e.teleportDelay
			if got := pair(next); !bytes.Equal(got, start) {
				t.Errorf("late spawn %x, original %x", got, start)
			}
			if !e.PosDirty || e.teleportDelay != delay || e.SyncCount != 13 || e.wasOnGround {
				t.Fatal("pairing consumed the pending frame")
			}
			if got := entityPackets(t, first); len(got) != 0 {
				t.Fatalf("pairing sent %d packets to first viewer", len(got))
			}
			s.mobMoveSync(e)
			for _, v := range []*Session{first, next} {
				packets := entityPackets(t, v)
				if len(packets) == 0 || packets[0].id != moveID || !bytes.Equal(packets[0].data, want.Bytes()) {
					t.Fatalf("%s next movement %v expected %#x %x", v.getName(), packets, moveID, want.Bytes())
				}
				if absolute {
					var head protocol.Buffer
					head.VarInt(e.ID)
					head.Byte(64)
					if len(packets) != 2 || packets[1].id != v.ids().PlayRotateHead || !bytes.Equal(packets[1].data, head.Bytes()) {
						t.Fatalf("%s head correction %v", v.getName(), packets)
					}
				} else if len(packets) != 1 {
					t.Fatal("relative move repeated")
				}
			}
			// Take the new body's current raw position as an independent
			// expectation for the first spawn after the pending movement.
			current := *e
			current.syncInit = false
			if got := pair(last); !bytes.Equal(got, encodeSpawn(&current)) {
				t.Fatalf("post-correction spawn %x, want %x", got, encodeSpawn(&current))
			}
			s.mobMoveSync(e)
			for _, v := range []*Session{first, next, last} {
				if got := entityPackets(t, v); len(got) != 0 {
					t.Fatalf("repeated movement to %s: %v", v.getName(), got)
				}
			}
		})
	}
}

// A client can acknowledge a command teleport without sending movement.
// Re-check the viewer on a section change even after initial pairing.
func TestFrozenViewerSectionChange(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance = 3
	s.SetFrozen(true)
	v := entityViewer(t, s, 776, "CrossSection")
	v.setPos(9.5, -60, 8.5, 0, 0, true)
	v.info.ViewDistance = 3
	v.sent = map[[2]int]bool{{0, 0}: true}
	v.lastTrackSect = sectOf(9.5, -60, 8.5)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), UUID: offlineUUID("MarkerCow"), Dim: dimOverworld, X: 8.5, Y: -60, Z: 8.5, Living: true, Health: 10, MaxHealth: 10, NoAI: true})
	s.evalPair(v, e)
	if !v.tracksEntity(e.ID) {
		t.Fatal("missing initial cow")
	}
	for _, tc := range []struct {
		x    float64
		want bool
	}{
		{56.5, true}, {56.501, true}, {9.5, true}, {56.501, false}, {56.5, false}, {9.5, true}, {-39.51, false}, {-39.5, false}, {9.5, true},
	} {
		v.setPos(tc.x, -60, 8.5, 0, 0, true)
		s.playerHeadTrackingTick(v)
		if v.tracksEntity(e.ID) != tc.want {
			t.Fatalf("at X %g wanted tracked=%v", tc.x, tc.want)
		}
	}
}

func TestMovingPassengerRefreshesView(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	rider := entityViewer(t, s, 776, "BoatGuest")
	rider.playerRecord.java = rider
	rider.active.Store(true)
	rider.sent = map[[2]int]bool{{0, 0}: true}
	rider.deferChunkPairing = true
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: .5, Y: -60, Z: .5, Passengers: []int32{rider.entityID.Load()}})
	rider.riding.Store(boat.ID)
	s.evalChunkPairs(rider, [][2]int{{0, 0}})
	if rider.tracksEntity(boat.ID) {
		t.Fatal("vehicle paired during column delivery")
	}
	before := rider.position()
	move := before
	move.X, move.Y, move.Z, move.Yaw = 200, 70, -32, 55
	if !s.applyPlayerMoveOwned(rider, move) {
		t.Fatal("movement rejected")
	}
	got := rider.position()
	if got.X != before.X || got.Y != before.Y || got.Z != before.Z || got.Yaw != 55 {
		t.Fatalf("ride pose %+v, started at %+v", got, before)
	}
	if rider.deferChunkPairing || !rider.tracksEntity(boat.ID) {
		t.Fatal("accepted movement left the boat unpaired")
	}
	frames := entityPackets(t, rider)
	entityPacketOf(t, frames, rider.ids().PlaySpawnEntity)
	entityPacketOf(t, frames, rider.ids().PlaySetPassengers)
	if !s.applyPlayerMoveOwned(rider, move) {
		t.Fatal("repeat rejected")
	}
	for _, packet := range entityPackets(t, rider) {
		if packet.id == rider.ids().PlaySpawnEntity || packet.id == rider.ids().PlaySetPassengers {
			t.Fatalf("duplicate pairing %#x", packet.id)
		}
	}
}

func TestFrozenLivingTeleportPairAndRemove(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	viewer := func(name string, x float64) *Session {
		v := entityViewer(t, s, 776, name)
		v.setPos(x, -60, 8.5, 0, 0, true)
		v.sent = map[[2]int]bool{{0, 0}: true, {2, 0}: true}
		v.info.ViewDistance = 3
		return v
	}
	stay, arrive, leave := viewer("Stay", 8.5), viewer("Arrive", 60.5), viewer("Leave", -29.5)
	e := s.entities.Spawn(&Entity{
		Type: mustEntityType("armor_stand"), Dim: dimOverworld, Living: true, NoGravity: true,
		X: .50006, Y: -60, Z: 8.50009, Health: 20, AirSupply: 300,
	})
	s.broadcastEntitySpawn(nil, *e)
	spawn := entityPacketOf(t, entityPackets(t, stay), stay.ids().PlaySpawnEntity)
	if !bytes.Equal(entityPacketOf(t, entityPackets(t, leave), leave.ids().PlaySpawnEntity), spawn) || len(entityPackets(t, arrive)) != 0 {
		t.Fatal("bad initial pairing")
	}
	s.frozenTrackerStep()
	for _, viewer := range []*Session{stay, leave} {
		entityPacketOf(t, entityPackets(t, viewer), viewer.ids().PlayMoveEntityPos)
	}
	rotate := func(yaw, pitch float32) ([2]float32, [2]float32) { return [2]float32{90, 30}, [2]float32{} }
	s.tpMove(&dataEntity{mob: e}, 32.50006, -60, 8.50009, rotate, dimOverworld, 0)
	for _, viewer := range []*Session{stay, arrive, leave} {
		if p := entityPackets(t, viewer); len(p) != 0 {
			t.Fatalf("command sent packets before tracker frame: %v", p)
		}
	}
	s.frozenTrackerStep()
	if leave.tracksEntity(e.ID) || !stay.tracksEntity(e.ID) || !arrive.tracksEntity(e.ID) {
		t.Fatal("wrong viewers after teleport")
	}
	if p := entityPackets(t, leave); len(p) != 1 || p[0].id != leave.ids().PlayRemoveEntity || !bytes.Equal(p[0].data, encodeRemove(e.ID)) {
		t.Fatalf("exiting viewer %v", p)
	}
	var head protocol.Buffer
	head.VarInt(e.ID)
	head.Byte(64)
	want := encodeEntityTeleport(e.ID, 32.50006, -60, 8.50009, 90, 30, true)
	for _, viewer := range []*Session{stay, arrive} {
		p := entityPackets(t, viewer)
		if viewer == arrive {
			if len(p) < 5 || p[0].id != viewer.ids().PlayBundleDelimiter || p[1].id != viewer.ids().PlaySpawnEntity || !bytes.Equal(p[1].data, spawn) || p[len(p)-3].id != viewer.ids().PlayBundleDelimiter {
				t.Fatalf("late viewer spawn did not precede movement: %v", p)
			}
			p = p[len(p)-2:]
		}
		if len(p) != 2 || p[0].id != viewer.ids().PlayEntityTeleportCB || !bytes.Equal(p[0].data, want) || p[1].id != viewer.ids().PlayRotateHead || !bytes.Equal(p[1].data, head.Bytes()) {
			t.Fatalf("viewer %s received %v", viewer.getName(), p)
		}
	}
	if e.TickCount != 0 || e.teleportDelay != 0 || e.lastSect != sectOf(e.X, e.Y, e.Z) {
		t.Fatal("frozen teleport disturbed simulation or pending section")
	}
	s.frozenTrackerStep()
	for _, v := range []*Session{stay, arrive, leave} {
		if p := entityPackets(t, v); len(p) != 0 {
			t.Fatalf("repeated update to %s: %v", v.getName(), p)
		}
	}
}

// The stationary player must lose and regain the moving player at the
// same boundary as the mover. Stored coordinates can lag the session.
func TestFrozenPlayerPairDirections(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 3
	s.SetFrozen(true)
	base := entityViewer(t, s, 776, "Resident")
	guest := entityViewer(t, s, 776, "Visitor")
	s.simulationAction(func() {
		a, b := base.entityID.Load(), guest.entityID.Load()
		base.setPos(2.5, -60, 8.5, 0, 0, true)
		guest.setPos(50.5, -60, 8.5, 0, 0, true)
		for _, v := range []*Session{base, guest} {
			v.info.ViewDistance = 3
			v.sent = map[[2]int]bool{{0, 0}: true, {3, 0}: true}
			x, y, z, _, _, _ := v.Pos()
			v.lastTrackSect = sectOf(x, y, z)
		}
		body, _ := s.entities.GetPtr(b)
		body.X = -1024
		check := func(want bool) {
			t.Helper()
			if base.tracksEntity(b) != want || guest.tracksEntity(a) != want || body.X != -1024 {
				t.Fatalf("stationary=%v moving=%v want both %v, stored X %g", base.tracksEntity(b), guest.tracksEntity(a), want, body.X)
			}
		}
		s.refreshMovementTracking(guest)
		check(true)
		for _, x := range []float64{50.501, 50.5, 50.501, 50.5} {
			guest.setPos(x, -60, 8.5, 0, 0, true)
			s.playerHeadTrackingTick(guest)
			check(x > 50.5) // Same section and no accepted move yet.
			s.refreshMovementTracking(guest)
			check(x == 50.5)
			s.refreshMovementTracking(guest)
			check(x == 50.5)
		}
	})
}

// The previous view extended to column 1. Column 0 remained in
// the sent set while the previous window was being prepared.
// Only accepted motion can make that stale column eligible again.
func TestFrozenTeleportColumnDelivery(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 3
	s.SetFrozen(true)
	v := entityViewer(t, s, 776, "Arrival")
	s.simulationAction(func() {
		v.info.ViewDistance = 3
		cow := func(x float64) *Entity {
			return s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dim: dimOverworld, X: x, Y: -60, Z: 8.5, Living: true, Health: 10, NoAI: true})
		}
		old, fresh := cow(16.5), cow(8.5)
		v.lastTrackSect = sectOf(80.5, -60, 8.5)
		v.sent = map[[2]int]bool{{1, 0}: true, {0, 0}: true}
		s.deferTeleportPairing(v, 80.5, 8.5)
		v.setPos(9.5, -60, 8.5, 0, 0, true)
		// A second teleport in the same player frame retains that limit.
		s.deferTeleportPairing(v, 9.5, 8.5)
		if v.beforeTeleportColumns[[2]int{0, 0}] || !v.beforeTeleportColumns[[2]int{1, 0}] {
			t.Fatalf("old view %v", v.beforeTeleportColumns)
		}
		s.playerHeadTrackingTick(v)
		if v.beforeTeleportColumns != nil || !v.tracksEntity(old.ID) || v.tracksEntity(fresh.ID) {
			t.Fatal("teleport did not respect previous column delivery")
		}
		s.refreshMovementTracking(v)
		if v.deferChunkPairing || !v.tracksEntity(old.ID) || !v.tracksEntity(fresh.ID) {
			t.Fatal("accepted motion did not expose both columns")
		}
		s.refreshMovementTracking(v)
		count := 0
		for _, p := range entityPackets(t, v) {
			if p.id == v.ids().PlaySpawnEntity {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("got %d spawns", count)
		}
	})
}

// Exercise the relative and absolute branches on both protocol profiles.
// An update can cross the radius with the body still in its old section.
func TestLivingRangeCrossingWithinSection(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	a, b := entityViewer(t, s, 776, "Near"), entityViewer(t, s, 775, "Other")
	viewers := []*Session{a, b}
	for _, v := range viewers {
		v.setPos(8.5, -60, 8.5, 0, 0, true)
		v.sent = map[[2]int]bool{{2, 0}: true}
		v.info.ViewDistance = 2
	}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Dim: dimOverworld, Living: true, NoGravity: true, X: 40.5, Y: -60, Z: 8.5, Grounded: true, Health: 20, AirSupply: 300})
	s.broadcastEntitySpawn(nil, *e)
	s.frozenTrackerStep()
	for _, v := range viewers {
		entityPacketOf(t, entityPackets(t, v), v.ids().PlaySpawnEntity)
	}
	move := func(x, y float64) {
		t.Helper()
		s.tpMove(&dataEntity{mob: e}, x, y, 8.5, func(yaw, pitch float32) ([2]float32, [2]float32) { return [2]float32{}, [2]float32{} }, dimOverworld, 0)
		s.frozenTrackerStep()
	}
	move(41.5, -60)
	var delta protocol.Buffer
	delta.VarInt(e.ID)
	delta.Short(4096)
	delta.Short(0)
	delta.Short(0)
	delta.Bool(true)
	for _, v := range viewers {
		if s.pairable(v, e) || !v.tracksEntity(e.ID) {
			t.Fatal("expected retained pairing outside the radius")
		}
		if got := entityPacketOf(t, entityPackets(t, v), v.ids().PlayMoveEntityPos); !bytes.Equal(got, delta.Bytes()) {
			t.Fatalf("relative move %x", got)
		}
	}
	move(32.5, -60)
	for _, v := range viewers {
		entityPacketOf(t, entityPackets(t, v), v.ids().PlayEntityTeleportCB)
	}
	move(41.5, -60)
	for _, v := range viewers {
		if got := entityPacketOf(t, entityPackets(t, v), v.ids().PlayEntityTeleportCB); !bytes.Equal(got, encodeEntityTeleport(e.ID, 41.5, -60, 8.5, 0, 0, true)) {
			t.Fatalf("absolute move %x", got)
		}
	}
	move(41.5, -44)
	for _, v := range viewers {
		packets := entityPackets(t, v)
		if len(packets) != 1 || packets[0].id != v.ids().PlayRemoveEntity || v.tracksEntity(e.ID) {
			t.Fatalf("section change sent %v", packets)
		}
	}
}
