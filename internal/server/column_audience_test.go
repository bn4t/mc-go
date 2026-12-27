package server

import (
	"fmt"
	"mc-go/internal/world"
	"slices"
	"sync"
	"testing"
)

func TestColumnTileBoundaries(t *testing.T) {
	for tx := -4; tx <= 4; tx++ {
		for tz := -3; tz <= 3; tz++ {
			var found uint64
			for i := range 64 {
				tile, bit := columnTile([2]int{tx*8 + i/8, tz*8 + i%8})
				if tile != [2]int{tx, tz} || bit == 0 || found&bit != 0 {
					t.Fatalf("tile=%v bit=%x i=%d", tile, bit, i)
				}
				found |= bit
			}
			if ^found != 0 {
				t.Fatalf("missing bit %x", ^found)
			}
		}
	}
}

func publishAudienceWindow(q *Session, keys ...[2]int) {
	q.sentMu.Lock()
	defer q.sentMu.Unlock()
	q.queuePreparedColumnsLocked(keys)
}

func TestColumnAudienceLifetime(t *testing.T) {
	s := simulationTestServer(t)
	q := entityViewer(t, s, 776, "WindowLife")
	a := &s.sessions.columns
	check := func(x, z int, viewers ...*Session) {
		t.Helper()
		if got, indexed := a.candidates(x, z, nil); !indexed || !slices.Equal(got, viewers) {
			t.Fatalf("column %d,%d got %d viewers, want %d", x, z, len(got), len(viewers))
		}
	}
	check(8, -2, q)
	// Registration can precede a partially populated window.
	q.sent = map[[2]int]bool{{-8, -1}: true}
	publishAudienceWindow(q, [2]int{7, -1})
	check(-8, -1, q)
	publishAudienceWindow(q, [2]int{-8, -1}, [2]int{6, -1}, [2]int{-9, 1})
	check(-8, -1, q)
	check(7, -1, q)
	check(6, -1, q)
	check(-9, 1, q)
	check(5, -1)
	check(8, -2)
	// The old window remains authoritative after a position change and
	// before the owner has finished the replacement.
	q.setPos(1024, -60, 1024, 0, 0, true)
	check(-8, -1, q)
	if err := s.finishWindowOwned(q, 64, 64, 2, nil); err != nil {
		t.Fatal(err)
	}
	check(-8, -1)
	check(7, -1)
	if len(a.tiles) != 0 {
		t.Fatal("forgotten tile retained")
	}
	publishAudienceWindow(q, [2]int{63, 64})
	check(63, 64, q)
	q.resetChunks()
	if len(a.tiles) != 0 || q.hasChunk(63, 64) {
		t.Fatal("reset retained old tile")
	}
	publishAudienceWindow(q, [2]int{5, 7})
	check(5, 7, q)
	check(63, 64)
	next := &Session{}
	s.sessions.Store(q.id, next)
	check(5, 7, next)
	publishAudienceWindow(next, [2]int{-3, 2})
	publishAudienceWindow(q, [2]int{-3, 2})
	check(-3, 2, next)
	check(5, 7)
	s.sessions.Delete(q.id)
	if len(a.tiles) != 0 || len(a.unpublished) != 0 || q.audience != nil || next.audience != nil {
		t.Fatal("leaked window after disconnect")
	}
}

func TestColumnAudienceConcurrent(t *testing.T) {
	var d sessionDirectory
	q := &Session{}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 600 {
			publishAudienceWindow(q, [2]int{i%33 - 15, -i % 17})
			if i%11 == 0 {
				q.resetChunks()
			}
		}
	})
	wg.Go(func() {
		for range 300 {
			d.Store(1, q)
			d.Delete(1)
		}
	})
	wg.Go(func() {
		for i := range 1800 {
			d.visitColumn(i%33-15, -i%17, func(p *Session) {
				if p != q {
					t.Error("foreign session")
				}
				p.hasChunk(0, 0)
			})
		}
	})
	wg.Wait()
	if d.columns.members != 0 || len(d.columns.tiles) != 0 || len(d.columns.unpublished) != 0 || q.audience != nil {
		t.Fatal("leaked audience")
	}
}

func TestColumnBlockRecipients(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	p := world.Pos{X: -129, Y: -60, Z: 112}
	key := [2]int{-9, 7}
	var players []*Session
	for i, name := range []string{"OldQueued", "SameTile", "Delivered", "OtherDim", "Offline", "Existing"} {
		q := entityViewer(t, s, 776, name)
		players = append(players, q)
		if i == 5 {
			q.queued = map[[2]int]bool{key: true}
			continue
		}
		if i == 1 {
			publishAudienceWindow(q, [2]int{-10, 7})
			continue
		}
		publishAudienceWindow(q, key)
		switch i {
		case 0:
			q.setPos(2048, -60, 2048, 0, 0, true)
		case 2:
			q.sent = map[[2]int]bool{key: true}
		case 3:
			q.dim.Store(s.dims[dimNether])
		case 4:
			q.state.Store(StateLogin)
		}
	}
	s.broadcastBlockStateNow(d, p, world.Stone)
	for i, q := range players {
		got := entityPackets(t, q)
		if i == 0 || i == 2 || i == 5 {
			if len(got) != 1 || got[0].id != q.ids().PlayBlockUpdateCB {
				t.Fatalf("missed queued recipient %d", i)
			}
		} else if len(got) != 0 {
			t.Fatalf("unexpected recipient %d", i)
		}
	}
}

func makeColumnAudience(n, stride int) (*sessionDirectory, []*Session) {
	d := &sessionDirectory{}
	players := make([]*Session, n)
	for i := range n {
		q := &Session{}
		players[i] = q
		d.Store(i, q)
		var keys [][2]int
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				keys = append(keys, [2]int{stride*(i%32-16) + x, stride*(i/32-16) + z})
			}
		}
		publishAudienceWindow(q, keys...)
	}
	return d, players
}

func TestColumnAudienceSparseWindows(t *testing.T) {
	d, players := makeColumnAudience(1000, 2)
	if len(d.columns.unpublished) != 0 {
		t.Fatal("windows never indexed")
	}
	for x := -35; x <= 35; x += 3 {
		for z := -35; z <= 35; z += 5 {
			got, indexed := d.columns.candidates(x, z, nil)
			if !indexed {
				t.Fatalf("missed sparse tile at %d,%d", x, z)
			}
			want := 0
			for _, q := range players {
				if q.hasChunk(x, z) {
					want++
					if !slices.Contains(got, q) {
						t.Fatalf("missed viewer at %d,%d", x, z)
					}
				}
			}
			if len(got) != want || want > 16 {
				t.Fatalf("column %d,%d got %d want %d candidates", x, z, len(got), want)
			}
		}
	}
	for i := range players {
		d.Delete(i)
	}
	if len(d.columns.tiles) != 0 {
		t.Fatal("retained tiles")
	}
}

func TestColumnAudienceCrowd(t *testing.T) {
	d, players := makeColumnAudience(1000, 0)
	if _, indexed := d.columns.candidates(0, 0, nil); indexed {
		t.Fatal("copied a crowded tile")
	}
	// A neighboring column lies in the same dense tile. Every candidate
	// still has to pass the actual per-session window check.
	for _, x := range []int{0, 3, 4} {
		got := map[*Session]int{}
		d.visitColumn(x, 0, func(q *Session) {
			if q.hasChunk(x, 0) {
				got[q]++
			}
		})
		want := 1
		if x == 4 {
			want = 0
		}
		for _, q := range players {
			if got[q] != want {
				t.Fatalf("at x=%d got %d want %d", x, got[q], want)
			}
		}
	}
	for i := range players {
		d.Delete(i)
	}
	if d.columns.members != 0 || len(d.columns.tiles) != 0 {
		t.Fatal("retained crowd")
	}
}

func BenchmarkColumnAudience(b *testing.B) {
	for _, stride := range []int{2, 0} {
		d, _ := makeColumnAudience(1000, stride)
		want := 0
		d.Range(func(_, v any) bool {
			if v.(*Session).hasChunk(0, 0) {
				want++
			}
			return true
		})
		for _, indexed := range []bool{false, true} {
			b.Run(fmt.Sprintf("spacing%d/indexed%t", stride, indexed), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					seen := 0
					visit := func(q *Session) {
						if q.hasChunk(0, 0) {
							seen++
						}
					}
					if indexed {
						d.visitColumn(0, 0, visit)
					} else {
						d.Range(func(_, v any) bool { visit(v.(*Session)); return true })
					}
					if seen != want {
						b.Fatal(seen, want)
					}
				}
			})
		}
	}
}
