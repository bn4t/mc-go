package server

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

func TestWaypointMovementBits(t *testing.T) {
	for _, n := range []int{32, 63, 64, 65, 127, 128, 129, 257, 1000} {
		limit := int64(8*33) * int64(n) * int64(n)
		if !wpBitsFit(n, limit) || wpBitsFit(n, limit-1) {
			t.Fatal("bad bit budget", n)
		}
		b := wpMovementBits{words: make([]wpMovementWord, (n+63)/64)}
		for step := range 9 {
			var any, with []int
			for j := range n {
				k := uint8((j*7 + step*13) % 5)
				b.set(j, k)
				b.set(j, k)
				if k != wpOnChunk {
					if k != wpOnBlock {
						any = append(any, j)
					}
					with = append(with, j)
				}
			}
			if !slices.Equal(any, b.appendTo(nil, false)) || !slices.Equal(with, b.appendTo(nil, true)) || int(b.position) != len(any) || int(b.block) != len(with)-len(any) {
				t.Fatalf("n=%d step=%d incorrect candidate set", n, step)
			}
		}
	}
	if wpBitsFit(0, math.MaxInt64) || wpBitsFit(31, math.MaxInt64) || wpBitsFit(math.MaxInt, math.MaxInt64) {
		t.Fatal("bits admitted outside budget")
	}
}

func TestWaypointSparseMoves(t *testing.T) { waypointReplayMoves(t, 16, 820) }
func TestWaypointDiskReplay(t *testing.T)  { waypointReplayMoves(t, 112, 1720) }
func waypointReplayMoves(t *testing.T, gap float64, steps int) {
	run := func(mask bool) []string {
		s, players := motionPlayers(t, 137, false)
		s.SimulationWorkers = 4
		s.simulationAction(func() {
			for i, q := range players {
				x, z := float64(i%12)*gap+.25, float64(i/12)*gap+.25
				q.setPos(x, -60, z, 0, 0, true)
				q.wpConns = nil
				s.sendCenterChunk(q, int(x)>>4, int(z)>>4)
			}
			s.wpDemand = true
			s.waypointTickStep()
		})
		if s.wpMotion == nil {
			t.Fatal("missing index")
		}
		for _, p := range players {
			entityPackets(t, p)
		}
		var out []string
		sparse, zero, dormant, rebases := 0, 0, 0, 0
		for step := range steps {
			i := (step * 23) % len(players)
			q := players[i]
			x, y, z, _, _, _ := q.Pos()
			switch {
			case gap > 16 && step%6 == 0:
				x -= 1.35
				z += .32
			case step%19 == 0:
				x += .875
				y += 1
			case step >= 280 && step%53 == 0:
				x = 888.5
			case step >= 280 && step%11 == 0:
				z -= 16
			case step%7 == 0:
				x += 1
			default:
				x += .04
				z += .1
			}
			m := s.wpMotion
			if !mask {
				s.wpMotion = nil
			} else if m != nil {
				a := &m.peers[m.slot[q]]
				var next wpSource
				next.setPos([3]float64{x, y, z})
				block := next.blockPos != a.source.blockPos
				if !a.anchor.contains(next.pos) {
					rebases++
				} else if !a.centerChanged && m.centers == 0 && next.chunk == a.source.chunk && a.sparseMovement(block) {
					if gap > 16 {
						for j := range a.limits {
							if a.limits[j].kind == wpInCone && a.byMove.words[j>>6].position&(1<<uint(j&63)) == 0 {
								dormant++
								break
							}
						}
					}
					sparse++
					if len(a.byMove.appendTo(nil, block)) == 0 {
						zero++
					}
				}
			}
			s.simulationStep(q, func() {
				q.setPos(x, y, z, 0, 0, true)
				s.refreshMovementWaypoints(q, true)
				if step%11 == 0 || step%53 == 0 {
					cx, cz := chunkCenterAt(x, z)
					s.sendCenterChunk(q, cx, cz)
				}
			})
			if step%5 == 0 {
				s.simulationAction(s.waypointTickStep)
			}
			for index, p := range players {
				if len(p.sendCh) == 0 {
					continue
				}
				var packets []string
				for _, pkt := range entityPackets(t, p) {
					if pkt.id == p.ids().PlayWaypoint {
						packets = append(packets, fmt.Sprintf("%d %d %x", step, index, pkt.data))
					}
				}
				slices.Sort(packets)
				out = append(out, packets...)
			}
		}
		t.Logf("mask=%t sparse=%d empty=%d disks=%d rebases=%d packets=%d", mask, sparse, zero, dormant, rebases, len(out))
		if gap > 16 && mask && (dormant < 200 || rebases < 100) {
			t.Fatal("insufficient disk coverage")
		}
		if gap == 16 && mask && (sparse < 240 || zero < 30) {
			t.Fatalf("insufficient sparse coverage")
		}
		return out
	}
	a, b := run(false), run(true)
	if len(a) < 100 || !slices.Equal(a, b) {
		for i := 0; i < min(len(a), len(b)); i++ {
			if a[i] != b[i] {
				t.Fatalf("packet %d got %s want %s", i, b[i], a[i])
			}
		}
		t.Fatalf("movement counts %d vs %d", len(a), len(b))
	}
}
