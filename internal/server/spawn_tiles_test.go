package server

import (
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"testing"

	"mc-go/internal/world"
)

// Direct scalar specification. Keep the tracked ticket, simulation
// distance and block distance checks independent of the tile layout.
func referenceSpawnArea(c *spawnTickContext) (int, [][2]int) {
	seen := map[[2]int]bool{}
	for _, p := range c.players {
		if p.tracked {
			for x := p.cx - 8; x <= p.cx+8; x++ {
				for z := p.cz - 8; z <= p.cz+8; z++ {
					seen[[2]int{x, z}] = true
				}
			}
		}
	}
	var candidates [][2]int
	for k := range seen {
		if !c.entityTicking(k[0], k[1]) || !chunkSpawnReady(c.d, k[0], k[1]) {
			continue
		}
		close := false
		for _, p := range c.players {
			if p.tracked && math.Abs(float64(k[0]-p.cx)) <= 5 && math.Abs(float64(k[1]-p.cz)) <= 5 {
				close = true
				break
			}
			if !p.spectator {
				dx, dz := p.x-float64(k[0]*16+8), p.z-float64(k[1]*16+8)
				if dx*dx+dz*dz < 128*128 {
					close = true
					break
				}
			}
		}
		if close {
			candidates = append(candidates, k)
		}
	}
	return len(seen), candidates
}

func spawnAreaPlayer(index int, x, z float64) spawnPlayer {
	return spawnPlayer{key: index, x: x, y: 72, z: z, cx: int(math.Floor(x / 16)), cz: int(math.Floor(z / 16)), tracked: true}
}

func checkSpawnArea(t *testing.T, d *dimension, players []spawnPlayer, sim int) {
	t.Helper()
	s := &Server{}
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	c := &spawnTickContext{players: players, sim: sim, d: d}
	wantTotal, want := referenceSpawnArea(c)
	asSet := func(cells [][2]int) map[[2]int]bool {
		out := map[[2]int]bool{}
		for _, k := range cells {
			if out[k] {
				t.Fatalf("duplicate chunk %v", k)
			}
			out[k] = true
		}
		return out
	}
	wantSet := asSet(want)
	var first [][2]int
	for trial, workers := range []int{1, 4, 2, 0} {
		s.SimulationWorkers = workers
		got := s.collectSpawnCandidates(c)
		if c.chunkCount != wantTotal || !maps.Equal(wantSet, asSet(got)) {
			t.Fatalf("sim %d workers %d candidates %d/%d want %d/%d", sim, workers, len(got), c.chunkCount, len(want), wantTotal)
		}
		if trial == 0 {
			first = got
		} else if !slices.Equal(first, got) {
			t.Fatal("worker count changed pre-shuffle order")
		}
	}
	for _, p := range players {
		for _, offset := range [][2]int{{0, 0}, {-8, 0}, {8, 0}, {0, -8}, {5, 5}, {8, 8}, {9, 0}, {-6, 4}, {12, -12}} {
			x, z := p.cx+offset[0], p.cz+offset[1]
			var want []int
			for _, q := range players {
				dx, dz := q.x-float64(x*16+8), q.z-float64(z*16+8)
				if !q.spectator && dx*dx+dz*dz < 16384 {
					want = append(want, q.key)
				}
			}
			if got := slices.Collect(c.localSpawnPlayers(x, z)); !slices.Equal(got, want) {
				t.Fatalf("near %d %d: got %v want %v", x, z, got, want)
			}
		}
	}
}

func TestSpawnTileCoverage(t *testing.T) {
	w := world.New(nil, 1)
	t.Cleanup(w.Stop)
	d := &dimension{w: w}
	checkSpawnArea(t, d, nil, 10)
	rand := rand.New(rand.NewSource(19264))
	var players []spawnPlayer
	for i := range 72 {
		x, z := float64(rand.Intn(3600)-1800)+.5, float64(rand.Intn(2400)-1200)-.25
		if i < 15 {
			x, z = float64((i-8)*16), float64((8-i)*256)
		}
		if i >= 62 {
			x, z = -.001, -256.001
		}
		p := spawnAreaPlayer(71-i, x, z)
		p.spectator = i%4 == 0
		p.tracked = !p.spectator || i%8 == 0
		players = append(players, p)
	}
	for _, sim := range []int{0, 2, 5, 6, 8, 10, 32} {
		checkSpawnArea(t, d, players, sim)
	}
}

func TestSpawnTileSpectatorsAndCaps(t *testing.T) {
	w := world.New(nil, 1)
	defer w.Stop()
	c := &spawnTickContext{d: &dimension{w: w}, sim: 10, local: make([]map[mobCategory]int, 3)}
	s := &Server{}
	spectator := spawnAreaPlayer(0, 8, 8)
	spectator.spectator = true
	c.players = []spawnPlayer{spectator}
	if got := s.collectSpawnCandidates(c); len(got) != 121 || c.chunkCount != 289 || c.canSpawnLocal(catMonster, 0, 0) {
		t.Fatal("spectator tickets must preserve certain range without contributing to local caps")
	}
	c.players[0].tracked = false
	if got := s.collectSpawnCandidates(c); len(got) != 0 || c.chunkCount != 0 {
		t.Fatal("untracked spectator retained a ticket")
	}
	c.players = append(c.players, spawnAreaPlayer(1, 8, 8), spawnAreaPlayer(2, 8.0001, 8))
	s.collectSpawnCandidates(c)
	// At x=8 the chunk center is 136, exactly 128 blocks from player 1.
	if got := slices.Collect(c.localSpawnPlayers(8, 0)); !slices.Equal(got, []int{2}) {
		t.Fatal("strict radius", got)
	}
	if !c.canSpawnLocal(catMonster, 8, 0) {
		t.Fatal("unfilled local cap")
	}
	c.local[2] = map[mobCategory]int{catMonster: mobCategoryInfo[catMonster].max}
	if c.canSpawnLocal(catMonster, 8, 0) || !c.canSpawnLocal(catMonster, 7, 0) {
		t.Fatal("local caps crossed the block boundary")
	}
}

func TestSpawnTileLoadedNeighbors(t *testing.T) {
	p := &scheduledPolicyProvider{}
	w := world.NewProvided(nil, 2, p)
	t.Cleanup(w.Stop)
	d := &dimension{w: w}
	var players []spawnPlayer
	for i := range 18 {
		x, z := i*48-256, -17-i*32
		players = append(players, spawnAreaPlayer(i, float64(x*16+8), float64(z*16+8)))
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 1 && dz == 1 && i%2 == 0 {
					continue
				}
				w.BaseChunk(x+dx, z+dz)
			}
		}
	}
	calls := p.calls.Load()
	checkSpawnArea(t, d, players, 8)
	s := &Server{}
	c := &spawnTickContext{d: d, sim: 2, players: players}
	got := s.collectSpawnCandidates(c)
	if len(got) != 9 || p.calls.Load() != calls {
		t.Fatalf("got %d candidates, generated %d chunks", len(got), p.calls.Load()-calls)
	}
	w.BaseChunk(-255, -16)
	if len(s.collectSpawnCandidates(c)) != 10 || p.calls.Load() != calls+1 {
		t.Fatal("loaded neighbor not observed on next pass")
	}
}

func BenchmarkSpawnCandidateTiles(b *testing.B) {
	w := world.New(nil, 1)
	defer w.Stop()
	s := &Server{}
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	for _, layout := range []struct {
		name           string
		n, stride, sim int
	}{{"crowd", 256, 1, 10}, {"outposts", 256, 20, 2}, {"wide", 1000, 20, 10}} {
		c := &spawnTickContext{d: &dimension{w: w}, sim: layout.sim}
		for i := range layout.n {
			x, z := (i%32-16)*layout.stride, (i/32-16)*layout.stride
			c.players = append(c.players, spawnAreaPlayer(i, float64(x*16+8), float64(z*16+8)))
		}
		for _, workers := range []int{-1, 1, 0} {
			b.Run(fmt.Sprintf("%s/workers%d", layout.name, workers), func(b *testing.B) {
				s.SimulationWorkers = workers
				b.ReportAllocs()
				var total, n int
				for b.Loop() {
					if workers < 0 {
						size, list := referenceSpawnArea(c)
						total, n = size, len(list)
					} else {
						n = len(s.collectSpawnCandidates(c))
						total = c.chunkCount
					}
				}
				if n == 0 || total < n {
					b.Fatal("empty or impossible selection")
				}
				b.ReportMetric(float64(total), "covered/op")
				b.ReportMetric(float64(n), "ready/op")
			})
		}
	}
}
