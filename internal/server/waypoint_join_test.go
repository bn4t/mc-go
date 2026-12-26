package server

import (
	"bytes"
	"math"
	"testing"

	"mc-go/internal/protocol"
)

// An icon override on the old track never belongs to a removal.
func TestWaypointWithdrawal(t *testing.T) {
	s := simulationTestServer(t)
	a := entityViewer(t, s, 776, "Near")
	b := entityViewer(t, s, 775, "Remote")
	const target int32 = 102
	uuid := offlineUUID("Departed")
	var want protocol.Buffer
	want.VarInt(1)
	want.Bool(true)
	want.UUID(uuid)
	want.String("minecraft:default")
	want.Bool(false)
	want.VarInt(0)
	s.simulationAction(func() {
		for _, p := range []*Session{a, b} {
			p.wpConns = map[int32]*wpConn{
				target:     {uuid: uuid, style: "example:flag", hasColor: true, color: 0xffaa00, kind: wpKindVec3i},
				target + 1: {uuid: offlineUUID("Other"), style: "minecraft:default", kind: wpKindChunk},
			}
		}
		s.wpRetireSource(target)
		s.wpRetireSource(target)
		for _, p := range []*Session{a, b} {
			got := entityPackets(t, p)
			if len(got) != 1 || got[0].id != p.ids().PlayWaypoint || !bytes.Equal(got[0].data, want.Bytes()) {
				t.Fatalf("%d withdrawal %v, want one waypoint %x", p.ver.Protocol, got, want.Bytes())
			}
			if len(p.wpConns) != 1 || p.wpConns[target+1] == nil {
				t.Fatalf("remaining waypoints %v", p.wpConns)
			}
		}
	})
}

func TestWaypointArrivalView(t *testing.T) {
	s := simulationTestServer(t)
	v := entityViewer(t, s, 776, "Traveler")
	s.simulationAction(func() {
		v.changingDimension = true
		v.centerSet = false
		if s.wpChunkVisible([2]int32{}, v) {
			t.Fatal("destination visible before the new view center")
		}
		s.sendCenterChunk(v, 0, 0)
		if !s.wpChunkVisible([2]int32{}, v) || s.wpChunkVisible([2]int32{100, 0}, v) {
			t.Fatal("wrong destination view after center")
		}
		const peer int32 = 257
		v.setTracked(peer, true)
		v.wpConns = map[int32]*wpConn{peer: {uuid: offlineUUID("Left"), style: "example:old", kind: wpKindVec3i}}
		_ = entityPackets(t, v)
		for range 2 {
			s.untrackAll(v)
			s.wpClearReceiver(v)
		}
		packets := entityPackets(t, v)
		if len(packets) != 2 || packets[0].id != v.ids().PlayRemoveEntity || !bytes.Equal(packets[0].data, encodeRemove(peer)) || packets[1].id != v.ids().PlayWaypoint || v.tracksEntity(peer) || len(v.wpConns) != 0 {
			t.Fatalf("old dimension cleanup %v", packets)
		}
	})
}

func TestWaypointHex(t *testing.T) {
	for input, want := range map[string]string{
		"123": "#112233", "1A5": "#11AA55", "000": "#000000",
		"aa44f5": "#AA44F5", "-1CCFF": "#FFCCFF", "00-2CC": "#00FECC", "9900-1": "#9900FF", "+1CCFF": "#01CCFF",
	} {
		got, bad := waypointHex(input)
		if bad != nil || got != want {
			t.Errorf("hex %q got %q with error %t, want %q", input, got, bad != nil, want)
		}
	}
	for input, offset := range map[string]int{
		"#123456": 0, "1122": 4, "g1f": 3, "001Z11": 6, "123@": 3, "00FF_k": 6, "-a0": 3, "--00ff": 6,
	} {
		value, bad := waypointHex(input)
		if value != "" || bad == nil || bad.fail == nil || bad.fail.token != 5 || bad.fail.off != offset {
			t.Errorf("hex %q got %q, want rejection at token 5 offset %d", input, value, offset)
		}
	}
}

func TestWaypointMovementFrames(t *testing.T) {
	s := simulationTestServer(t)
	source := entityViewer(t, s, 776, "Marker")
	viewer := entityViewer(t, s, 776, "Compass")
	s.simulationAction(func() {
		for _, p := range []*Session{source, viewer} {
			p.active.Store(true)
			e, _ := s.entities.GetPtr(p.entityID.Load())
			e.javaPlayer = p
			e.Living = false // as in admission
		}
		id := source.entityID.Load()
		e, _ := s.entities.GetPtr(id)
		check := func(op byte, x, y, z int32) {
			t.Helper()
			pkts := entityPackets(t, viewer)
			if len(pkts) != 1 || pkts[0].id != viewer.ids().PlayWaypoint || len(pkts[0].data) == 0 || pkts[0].data[0] != op {
				t.Fatalf("want waypoint operation %d, got %v", op, pkts)
			}
			if c := viewer.wpConns[id]; c == nil || c.kind != wpKindVec3i || c.lastPos != ([3]int32{x, y, z}) {
				t.Fatalf("source marker %+v, want %d %d %d", c, x, y, z)
			}
		}
		s.waypointUpdatePlayer(viewer)
		check(0, 0, -60, 0)
		source.setPos(-.01, -60, .5, 0, 0, true)
		s.waypointPlayerMoved(source)
		check(2, -1, -60, 0)
		source.setPos(-.9, -60, .1, 0, 0, true)
		s.waypointPlayerMoved(source)
		if got := entityPackets(t, viewer); len(got) != 0 {
			t.Fatalf("same block %v", got)
		}
		source.setPos(1.5, -59, .1, 0, 0, false)
		s.waypointPlayerMoved(source)
		check(0, 1, -59, 0)
		s.wpMoveSource(e, &[3]float64{1.5, -59.08, .1})
		check(2, 1, -60, 0)
		if _, y, _, _, _, _ := source.Pos(); y != -59 {
			t.Fatalf("sample moved player to %g", y)
		}
		s.wpMoveSource(e, nil)
		check(2, 1, -59, 0)
		s.waypointUpdatePlayer(viewer)
		if got := entityPackets(t, viewer); len(got) != 0 {
			t.Fatalf("repeated on next tick %v", got)
		}
	})
}

func TestLivingWaypointRangeFrames(t *testing.T) {
	s := simulationTestServer(t)
	viewer := entityViewer(t, s, 776, "Ranger")
	s.simulationAction(func() {
		const key = "waypoint_transmit_range"
		viewer.active.Store(true)
		e, _ := s.entities.GetPtr(viewer.entityID.Load())
		e.javaPlayer = viewer
		cow := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dim: dimOverworld, X: 4.5, Y: -60, Z: .5, Living: true, Health: 10, MaxHealth: 10, NoAI: true, AttrBase: map[string]float64{key: 5}})
		check := func(want ...byte) {
			t.Helper()
			var got []byte
			for _, p := range entityPackets(t, viewer) {
				if p.id == viewer.ids().PlayWaypoint {
					got = append(got, p.data[0])
				}
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("marker actions %v, want %v", got, want)
			}
		}
		s.waypointUpdatePlayer(viewer)
		check()
		s.waypointTickStep()
		check(0)
		s.waypointTickStep()
		check()
		for _, radius := range []float64{0, 4, 9} {
			cow.AttrBase[key] = radius
			cow.markAttrDirty(key)
		}
		check()
		s.waypointTickStep()
		check(0)
		s.waypointTickStep()
		check()
		cow.AttrBase[key] = 4
		cow.markAttrDirty(key)
		s.waypointTickStep()
		check(1)
		cow.X = 3.5
		s.wpMoveSource(cow, nil)
		check(0)
		s.waypointTickStep()
		check()
	})
}

func TestWaypointRangeRefresh(t *testing.T) {
	s := simulationTestServer(t)
	a := entityViewer(t, s, 776, "Watch")
	b := entityViewer(t, s, 776, "Send")
	s.simulationAction(func() {
		for _, p := range []*Session{a, b} {
			p.active.Store(true)
			e, _ := s.entities.GetPtr(p.entityID.Load())
			e.javaPlayer = p
			e.AttrBase = make(map[string]float64)
		}
		b.setPos(6.5, -60, .5, 0, 0, true)
		s.waypointUpdatePlayer(a)
		s.waypointUpdatePlayer(b)
		check := func(p *Session, want ...byte) {
			t.Helper()
			var ops []byte
			for _, pkt := range entityPackets(t, p) {
				if pkt.id == p.ids().PlayWaypoint {
					ops = append(ops, pkt.data[0])
				}
			}
			if !bytes.Equal(ops, want) {
				t.Fatalf("%s marker operations %v, want %v", p.getName(), ops, want)
			}
		}
		edit := func(p *Session, key string, values ...float64) {
			t.Helper()
			e, _ := s.entities.GetPtr(p.entityID.Load())
			for _, v := range values {
				e.AttrBase[key] = v
				e.markAttrDirty(key)
			}
			check(a)
			check(b)
			s.tickPlayerStatsAndHealth(p, false)
		}
		check(a, 0)
		check(b, 0)
		edit(b, "waypoint_transmit_range", 0, 8)
		check(a, 0)
		check(b)
		edit(a, "waypoint_receive_range", 0)
		check(a, 1)
		check(b, 1)
		a.setPos(1.5, -60, .5, 0, 0, true)
		s.waypointPlayerMoved(a)
		s.waypointUpdatePlayer(b)
		check(a)
		check(b)
		edit(a, "waypoint_receive_range", 5)
		check(a)
		check(b, 0)
		edit(a, "waypoint_receive_range", 5.001)
		check(a, 0)
		check(b, 0)
		s.tickPlayerStatsAndHealth(a, false)
		check(a)
		check(b)
	})
}

func TestWaypointBearing(t *testing.T) {
	for _, row := range []struct {
		x, z float64
		bits uint32
	}{
		{-592, 12, 0xbfcba7f7}, {592, -12, 0x3fc677be},
		{-400, 0, 0xbfc90fdb}, {400, 0, 0x3fc90fdb},
		{360, -360, 0x3f490fd8}, {-360, 360, 0xc016cbe5},
		{350, 438, 0x401dea07}, {-350, -438, 0xbf2c9750},
		{-10, -430, 0xbcbe7abf}, {10, 430, 0x404792e5},
		{0, 333, 0x40490fdb}, {0, -333, 0},
	} {
		got := wpAzimuthAngle(wpSource{}, row.x, -60, row.z)
		if math.Float32bits(got) != row.bits {
			t.Fatalf("bearing for (%g, %g) = %08x, want %08x", row.x, row.z, math.Float32bits(got), row.bits)
		}
	}
}
