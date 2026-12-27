package server

import (
	"bytes"
	"math"
	"testing"
)

func TestWaypointAdjacentBlockBounds(t *testing.T) {
	for _, a := range [][3]int32{{0, 0, 0}, {-4, -61, 15}, {math.MaxInt32, 0, 0}, {0, math.MinInt32, 0}} {
		for x := int32(-2); x <= 2; x++ {
			for y := int32(-2); y <= 2; y++ {
				for z := int32(-2); z <= 2; z++ {
					b := [3]int32{a[0] + x, a[1] + y, a[2] + z}
					want := math.Abs(float64(a[0])-float64(b[0]))+math.Abs(float64(a[1])-float64(b[1]))+math.Abs(float64(a[2])-float64(b[2])) == 1
					if got := wpAdjacentBlocks(a, b); got != want {
						t.Fatalf("%v to %v got %v", a, b, got)
					}
				}
			}
		}
	}
}

func TestWaypointBlockSharing(t *testing.T) {
	s := simulationTestServer(t)
	q := entityViewer(t, s, 776, "StepMarker")
	src := wpSource{uuid: offlineUUID("Walker"), blockPos: [3]int32{-13, -60, 5}}
	before := [3]int32{-13, -61, 5}
	var u wpBlockUpdate
	var previous []byte
	var prior wpMarker
	for _, icon := range []wpMarker{
		{style: "minecraft:default"}, {style: "minecraft:default"},
		{style: "test:point", hasColor: true, color: 0xabc123}, {style: "test:point", hasColor: true, color: 0xabc123},
		{style: "test:point", hasColor: true, color: 0xabc124}, {style: "test:point"}, {style: "minecraft:default"},
	} {
		c := wpConn{kind: wpKindVec3i, uuid: src.uuid, lastPos: before, style: icon.style, hasColor: icon.hasColor, color: icon.color}
		if !u.send(s, q, &c, &src, before) || c.lastPos != src.blockPos {
			t.Fatal("not updated")
		}
		packets := entityPackets(t, q)
		if len(packets) != 1 || packets[0].id != q.ids().PlayWaypoint || !bytes.Equal(packets[0].data, wpEncodeOp(2, &c)) {
			t.Fatal("changed marker fields", icon)
		}
		if previous != nil && (icon == prior) != (&u.body[0] == &previous[0]) {
			t.Fatal("incorrect sharing", icon, prior)
		}
		previous = u.body
		prior = icon
	}
	for _, c := range []*wpConn{nil, {kind: wpKindChunk, uuid: src.uuid, lastPos: before}, {kind: wpKindVec3i, lastPos: before}, {kind: wpKindVec3i, uuid: src.uuid, lastPos: src.blockPos}} {
		if u.send(s, q, c, &src, before) || len(q.sendCh) != 0 {
			t.Fatal("stale vector used")
		}
	}
}

func BenchmarkWaypointBlockUpdates(b *testing.B) {
	s := New("unused")
	b.Cleanup(s.Stop)
	receivers := make([]*Session, 48)
	conn := make([]wpConn, len(receivers))
	src := wpSource{uuid: offlineUUID("Walker"), blockPos: [3]int32{-13, -60, 5}}
	before := [3]int32{-13, -61, 5}
	for i := range receivers {
		q := &Session{server: s, ver: LatestVersion(), sendCh: make(chan sendPkt, 2), done: make(chan struct{})}
		q.state.Store(StatePlay)
		q.spawned.Store(true)
		receivers[i] = q
		conn[i] = wpConn{kind: wpKindVec3i, uuid: src.uuid, lastPos: before, style: "minecraft:default"}
	}
	for _, mode := range []string{"individual", "shared"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var u wpBlockUpdate
				for i, q := range receivers {
					c := &conn[i]
					c.lastPos = before
					if mode == "individual" {
						s.wpConnUpdate(c, src, &wpView{session: q})
					} else if !u.send(s, q, c, &src, before) {
						b.Fatal("lost update")
					}
					if len(q.sendCh) != 1 {
						b.Fatal("wrong count")
					}
					q.retireOutbound(<-q.sendCh)
				}
			}
		})
	}
}
