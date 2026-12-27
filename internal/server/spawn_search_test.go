package server

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
)

func spawnSearchFixture(n int) []spawnPlayer {
	var players []spawnPlayer
	for i := range n {
		p := spawnAreaPlayer(n-i-1, float64(i%32-16)*160+.25, float64(i/32-16)*160-.5)
		p.y = float64(i%17)*13 - 64
		players = append(players, p)
	}
	return players
}

func checkSpawnSearch(t *testing.T, players []spawnPlayer, queries [][3]float64) {
	t.Helper()
	scalar := &spawnTickContext{players: slices.Clone(players)}
	index := &spawnTickContext{players: players, search: buildSpawnSearch(players)}
	if (index.search != nil) != (len(players) >= 2*spawnLeafSize) {
		t.Fatal("search crossover missed")
	}
	for _, q := range queries {
		want, exists := scalar.nearestSpawnPlayer(q[0], q[1], q[2])
		if got, ok := index.nearestSpawnPlayer(q[0], q[1], q[2]); want != got || ok != exists {
			t.Fatalf("query=%v got %g/%v want %g/%v", q, got, ok, want, exists)
		}
	}
}

func TestNearestSpawnSearch(t *testing.T) {
	r := rand.New(rand.NewSource(127))
	queries := [][3]float64{{}, {1e8, -1000, -1e8}, {-4, 64, -.5}, {0, 320, 0}, {1e200, 20, 8}}
	for range 640 {
		queries = append(queries, [3]float64{r.Float64()*6000 - 3000, r.Float64()*700 - 128, r.Float64()*6000 - 3000})
	}
	for _, n := range []int{0, 1, 31, 32, 33, 63, 64, 65, 100, 255, 256, 257, 511, 997, 1000, 1025} {
		players := spawnSearchFixture(n)
		for i := range players {
			players[i].spectator = i%9 == 0
		}
		before := slices.Clone(players)
		checkSpawnSearch(t, players, queries)
		if !slices.Equal(before, players) {
			t.Fatal("search changed player order")
		}
		for i := range players {
			players[i].x = -161.5
			players[i].z = 3.25
			players[i].y = float64(i%11) * 15
		}
		checkSpawnSearch(t, players, queries[:50])
	}
}

func TestNearestSpawnSearchEdges(t *testing.T) {
	players := spawnSearchFixture(129)
	queries := [][3]float64{{.5, 64, .5}, {0, 0, 0}, {-.5, -4, .5}}
	for i := range players {
		players[i].spectator = true
	}
	checkSpawnSearch(t, players, queries)
	players[0].x, players[0].y, players[0].z = .5, 64, .5 // closest but spectating
	players[1] = spawnAreaPlayer(1, 2000.5, .5)
	players[1].y = 64
	checkSpawnSearch(t, players, queries)
	c := &spawnTickContext{players: players, search: buildSpawnSearch(players)}
	if d, ok := c.nearestSpawnPlayer(.5, 64, .5); !ok || d != 4e6 {
		t.Fatalf("unbounded distance %g/%v", d, ok)
	}
	for i := 2; i < len(players); i++ {
		players[i] = spawnAreaPlayer(i, .5, .5)
		players[i].y = 64 + 2200
	}
	checkSpawnSearch(t, players, queries)
	for i := range players {
		players[i] = spawnAreaPlayer(i, .5, .5)
		players[i].y = 64
	}
	checkSpawnSearch(t, players, queries)
	players[0].x = math.NaN()
	players[1].y = math.Inf(1)
	players[2].z = -math.MaxFloat64
	checkSpawnSearch(t, players, queries)
}

func BenchmarkNearestSpawnPlayer(b *testing.B) {
	for _, n := range []int{32, 128, 1000} {
		for _, index := range []bool{false, true} {
			b.Run(fmt.Sprintf("players%d/index%t", n, index), func(b *testing.B) {
				players := spawnSearchFixture(n)
				c := &spawnTickContext{players: players}
				// Include rebuilding the index for each fresh tick.
				// Use 32 queries per player at varied altitudes.
				b.ReportAllocs()
				for b.Loop() {
					if index {
						c.search = buildSpawnSearch(players)
					}
					for _, p := range players {
						for i := range 32 {
							if _, ok := c.nearestSpawnPlayer(p.x+float64(i%8)*16, float64(i*11-64), p.z-float64(i%5)*16); !ok {
								b.Fatal("no nearest player")
							}
						}
					}
				}
				b.ReportMetric(float64(n*32), "queries/op")
			})
		}
	}
}
