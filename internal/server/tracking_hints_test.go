package server

import (
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func TestTrackingHintInterval(t *testing.T) {
	const end = ^uint64(0)
	for _, slot := range []uint64{0, 1, 1024, 1025, 2048, end - 1024, end} {
		h := trackingHints{slot: slot, bound: true}
		points := []uint64{0, 1, 2, 1024, 2048, end - 1, end, slot - 1025, slot - 1024, slot - 1, slot, slot + 1, slot + 1023, slot + 1024}
		for _, target := range points {
			h.set(target, true)
			for _, viewer := range points {
				on, known := h.test(viewer)
				want := slot != 0 && viewer != 0 && ((viewer <= slot && slot-viewer <= 1024) || (viewer > slot && viewer-slot < 1024))
				if known != want || on != (want && viewer == target) {
					t.Fatal(slot, target, viewer, on, known)
				}
			}
			h.set(target, false)
			if on, _ := h.test(target); on {
				t.Fatal("did not clear", target)
			}
		}
		h.set(slot, true)
		h.unbind()
		if _, known := h.test(slot); known || h.bits != [32]uint64{} {
			t.Fatal("kept old binding")
		}
	}
}

func TestTrackingHintExhaustion(t *testing.T) {
	var d sessionDirectory
	d.lastPairSlot = ^uint64(0) - 1
	var qs [3]Session
	for i := range qs {
		q := &qs[i]
		q.setEntityID(int32(i + 1))
		d.Store(i, q)
	}
	for i := range qs {
		q := &qs[i]
		if (q.pairHints.slot != 0) != (i == 0) {
			t.Fatal("slot", i, q.pairHints.slot)
		}
		for j := range qs {
			if i != j {
				q.setTracked(int32(j+1), true)
			}
		}
	}
	for i := range qs {
		rows, old := d.trackingNeighbors(&qs[i], 0, 0, 32, int32(i+1), nil, nil)
		if len(old) != 0 || len(rows) != 2 {
			t.Fatal("exhaustion", i)
		}
		for _, r := range rows {
			if !r.seesMover || !r.seenByMover {
				t.Fatal("missing pairing", i)
			}
		}
	}
}

// Compare every row and both directed edges with the original maps.
// Deliberately reassign in-use IDs, move while unregistered, set the
// same pairing repeatedly, and keep stale mob and former player IDs.
func TestTrackingHintChurn(t *testing.T) {
	const count = 37
	var d sessionDirectory
	var qs [count]Session
	var attached [count]bool
	var owners = map[int32]*Session{}
	rng := rand.New(rand.NewSource(112589))
	player := func() *Session { return &qs[rng.Intn(count)] }
	coord := func() float64 { return float64(rng.Intn(19)-9) * 16 }
	bind := func(q *Session, id int32, on bool) {
		if before := q.entityID.Load(); owners[before] == q {
			delete(owners, before)
		}
		if on && id != 0 {
			owners[id] = q
		}
	}
	for i := range qs {
		q := &qs[i]
		q.setPos(coord(), 5, coord(), 0, 0, true)
		id := int32(i + 1)
		q.setEntityID(id)
		bind(q, id, true)
		d.Store(i, q)
		attached[i] = true
	}
	for step := range 6400 {
		i := rng.Intn(count)
		q := &qs[i]
		id := int32(rng.Intn(count + 11))
		switch rng.Intn(12) {
		case 0:
			if attached[i] {
				bind(q, 0, false)
				d.Delete(i)
			} else {
				if step%7 == 0 {
					d.lastPairSlot += 1200
				}
				bind(q, q.entityID.Load(), true)
				d.Store(i, q)
			}
			attached[i] = !attached[i]
		case 1, 2:
			bind(q, id, attached[i])
			q.setEntityID(id)
		case 3:
			q.clearTracked()
		case 4, 5:
			q.setPos(coord(), float64(i), coord(), 0, 0, true)
		default:
			if step%3 != 0 {
				id = player().entityID.Load()
			}
			q.setTracked(id, step%4 != 0)
		}
		mover := player()
		x, _, z, _, _, _ := mover.Pos()
		if step%4 == 0 {
			x, z = coord(), coord()
		}
		if step%5 != 0 {
			id = mover.entityID.Load()
		}
		span := []float64{0, 32, 96, 512}[rng.Intn(4)]
		limit := span * span
		near, old := d.trackingNeighbors(mover, x, z, span, id, nil, nil)
		got := map[*Session]trackingNeighbor{}
		for _, r := range near {
			got[r.q] = r
		}
		if len(got) != len(near) {
			t.Fatal("duplicate", step)
		}
		dist := func(viewer *Session) float64 {
			vx, _, vz, _, _, _ := viewer.Pos()
			return (vx-x)*(vx-x) + (vz-z)*(vz-z)
		}
		for j := range qs {
			other := &qs[j]
			if !attached[j] || other == mover {
				continue
			}
			_, watches := other.trackedEnts[id]
			d2 := dist(other)
			if !watches && d2 > limit {
				continue
			}
			record, found := got[other]
			body := other.entityID.Load()
			_, paired := mover.trackedEnts[body]
			px, py, pz, _, _, _ := other.Pos()
			if !found || record.pos != [3]float64{px, py, pz} || record.body != body || record.distance2 != d2 || record.seesMover != watches || record.seenByMover != paired {
				t.Fatalf("step %d viewer %d id %d expected %v/%v got %+v", step, j, id, watches, paired, record)
			}
			delete(got, other)
		}
		var want []int32
		for body := range mover.trackedEnts {
			if current := owners[body]; current == nil || dist(current) > limit {
				want = append(want, body)
			}
		}
		slices.Sort(want)
		slices.Sort(old)
		if len(got) != 0 || !slices.Equal(old, want) {
			t.Fatalf("step %d extra %d old %v want %v", step, len(got), old, want)
		}
	}
}

func TestTrackingHintConcurrent(t *testing.T) {
	var d sessionDirectory
	var qs [8]Session
	for i := range qs {
		qs[i].setEntityID(int32(i + 1))
		d.Store(i, &qs[i])
	}
	var wg sync.WaitGroup
	for i := range qs {
		q := &qs[i]
		wg.Go(func() {
			for j := range 1200 {
				id := int32((i+j)%8 + 1)
				switch j % 11 {
				case 0:
					d.Delete(i)
				case 1:
					d.Store(i, q)
				case 2:
					q.setEntityID(id)
				case 3:
					q.setPos(float64(j%350), 3, 0, 0, 0, true)
				case 4:
					q.clearTracked()
				default:
					q.setTracked(id, j%3 != 0)
				}
				target := &qs[(i+1)%len(qs)]
				d.trackingNeighbors(target, 0, 0, 64, target.entityID.Load(), nil, nil)
			}
		})
	}
	wg.Wait()
}

func BenchmarkTrackingHintNeighbors(b *testing.B) {
	var d sessionDirectory
	var qs [1000]Session
	for i := range qs {
		q := &qs[i]
		q.setPos(float64(i%32*16), 64, float64(i/32*16), 0, 0, true)
		q.setEntityID(int32(i + 1))
		d.Store(i, q)
	}
	var near []trackingNeighbor
	var old []int32
	for i := range qs {
		q := &qs[i]
		x, _, z, _, _, _ := q.Pos()
		near, _ = d.trackingNeighbors(q, x, z, 32, int32(i+1), near[:0], nil)
		for _, peer := range near {
			q.setTracked(peer.body, true)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		j := (i * 31) % len(qs)
		q := &qs[j]
		near, old = d.trackingNeighbors(q, float64(j%32*16), float64(j/32*16), 32, int32(j+1), near[:0], old[:0])
		if len(near) < 3 || len(old) != 0 {
			b.Fatal(j)
		}
	}
}
