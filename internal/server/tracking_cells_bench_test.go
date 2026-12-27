package server

import "testing"

func BenchmarkNearbyViews(b *testing.B) {
	var d sessionDirectory
	const n = 512
	players := make([]*Session, n)
	for i := range players {
		x, z := i%32-16, i/32-8
		q := &Session{sent: make(map[[2]int]bool)}
		q.setEntityID(int32(i + 1))
		q.setPos(float64(16*x)+8.5, 64, float64(16*z)+8.5, 0, 0, true)
		q.sentMu.Lock()
		for dx := -3; dx <= 3; dx++ {
			for dz := -3; dz <= 3; dz++ {
				k := [2]int{x + dx, z + dz}
				q.setDeliveredLocked(k, true)
			}
		}
		q.sentMu.Unlock()
		d.Store(i, q)
		players[i] = q
	}
	for _, q := range players {
		x, _, z, _, _, _ := q.Pos()
		peers, _ := d.trackingNeighbors(q, x, z, 32, q.entityID.Load(), nil, nil)
		for _, p := range peers {
			q.setTracked(p.body, true)
		}
	}
	var local [32]trackingNeighbor
	var old [32]int32
	b.ReportAllocs()
	for b.Loop() {
		count := 0
		for _, q := range players {
			x, _, z, _, _, _ := q.Pos()
			cx, cz := chunkCenterAt(x, z)
			peers, previous := d.trackingNeighbors(q, x, z, 32, q.entityID.Load(), local[:0], old[:0])
			if len(previous) != 0 {
				b.Fatal("far pair")
			}
			for _, p := range peers {
				px, pz := chunkCenterAt(p.pos[0], p.pos[2])
				if p.seesMover && p.seenByMover && q.columnSeenFrom(cx, cz, 2, px, pz) && p.q.columnSeenFrom(px, pz, 2, cx, cz) {
					count++
				}
			}
		}
		if count != 5668 {
			b.Fatalf("directed pairs %d", count)
		}
	}
}
