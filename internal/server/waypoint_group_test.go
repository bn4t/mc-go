package server

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/internal/protocol"
)

func wpMovementPacket(x, y, z float64) protocol.Packet {
	var data protocol.Buffer
	data.Double(x)
	data.Double(y)
	data.Double(z)
	data.Byte(1)
	return protocol.Packet{ID: IDPlayMovePosSB, Data: data.Bytes()}
}

func TestPlannedMarkerMoves(t *testing.T) {
	run := func(workers int, masks bool) []string {
		s, players := motionPlayers(t, 96, true)
		s.SimulationWorkers = workers
		var trace []string
		planned, trimmed := 0, 0
		for step := range 48 {
			s.simulationAction(s.waypointTickStep)
			// Keep exercising the dense planner even when the new disks
			// allow the real movement visitor to use a sparse row instead.
			if m := s.wpMotion; m != nil && !masks {
				for i := range m.peers {
					m.peers[i].byMove = wpMovementBits{}
				}
			}
			for _, p := range players {
				entityPackets(t, p)
			}
			group := make([]*movementRequest, movementGroupSize)
			var target [movementGroupSize][3]float64
			for i := range group {
				q := players[(step*17+i)%len(players)]
				x, y, z, _, _, _ := q.Pos()
				ang := float64(35*step + i)
				x += .34 * math.Sin(ang)
				z += .23 * math.Cos(ang)
				if i%9 == 0 {
					y += .51
				}
				target[i] = [3]float64{x, y, z}
				packet := wpMovementPacket(x, y, z)
				switch i {
				case 7:
					target[i][0] += 1.75 // accepted pose differs from proposal
				case 10:
					packet = protocol.Packet{ID: IDPlayClientTickEndSB}
				case 17:
					packet = wpMovementPacket(x+16, y, z)
				case 21:
					packet.Data = packet.Data[:12]
				}
				group[i] = &movementRequest{session: q, packet: packet}
			}

			func() {
				s.simulation.mu.Lock()
				defer s.simulation.mu.Unlock()
				var plan *wpMotionIndex
				if workers != 0 {
					plan = s.planMovementMarkers(group)
				}
				for seq, r := range group {
					plan = s.selectMovementMarkers(plan, seq)
					if plan != nil {
						row := plan.group.current
						if row.slot >= 0 {
							planned++
							if len(row.peers) < len(players)/2 {
								trimmed++
							}
							for _, prior := range group[:seq] {
								if !slices.Contains(row.peers, plan.slot[prior.session]) {
									t.Fatal("missing earlier reader")
								}
							}
						}
					}
					q := r.session
					s.simulationStepOwned(q, func() {
						if seq == 10 || seq == 21 {
							return
						}
						x := target[seq]
						q.setPos(x[0], x[1], x[2], 0, 0, true)
						s.refreshMovementWaypoints(q, true)
						if step%4 == 0 && seq == 25 {
							if !s.queueSimulationAction(func() {}) {
								t.Fatal("deferred action rejected")
							}
						}
					})
					if plan != nil {
						plan.group.current = nil
					}
					if step%4 == 0 && seq > 25 && plan != nil {
						t.Fatal("plan survived deferred callback")
					}
					for i, to := range players {
						if len(to.sendCh) == 0 {
							continue
						}
						var row []string
						for _, p := range entityPackets(t, to) {
							row = append(row, fmt.Sprintf("%d %d %d %d %x", step, seq, i, p.id, p.data))
						}
						// The index slot order can differ between independent sessions.
						slices.Sort(row)
						trace = append(trace, row...)
					}
				}
			}()
		}
		t.Logf("workers=%d masks=%t planned=%d narrowed=%d markers=%d", workers, masks, planned, trimmed, len(trace))
		if !masks && workers != 0 && (planned < 1200 || trimmed < 200) {
			t.Fatalf("planned %d narrowed %d", planned, trimmed)
		}
		if len(trace) < 300 {
			t.Fatal("insufficient marker traffic", len(trace))
		}
		return trace
	}
	want := run(0, false)
	for _, masks := range []bool{false, true} {
		for _, workers := range []int{1, 4} {
			got := run(workers, masks)
			if !slices.Equal(got, want) {
				for i := 0; i < min(len(got), len(want)); i++ {
					if got[i] != want[i] {
						t.Fatalf("workers %d trace %d got %s want %s", workers, i, got[i], want[i])
					}
				}
				t.Fatalf("workers %d got %d packets want %d", workers, len(got), len(want))
			}
		}
	}
}
