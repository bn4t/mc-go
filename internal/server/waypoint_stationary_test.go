package server

import (
	"fmt"
	"slices"
	"testing"
)

func TestWaypointStationaryArrivals(t *testing.T) {
	run := func(reuse bool) []string {
		s, players := motionPlayers(t, 36, false)
		s.SimulationWorkers = 4
		var packets []string
		if len(s.wpStationary) != 36 {
			t.Fatal("opening roster")
		}
		for step := range 54 {
			s.simulationAction(func() {
				if step < 28 {
					q := entityViewer(t, s, 776, fmt.Sprintf("Arrival%d", step))
					s.entities.Remove(q.entityID.Load())
					q.active.Store(true)
					x, z := float64(step*73)+.5, float64(-step*13)+.5
					q.setPos(x, -60, z, 0, 0, true)
					e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: q.getUUID(), javaPlayer: q, Dim: dimOverworld, X: x, Y: -60, Z: z})
					q.setEntityID(e.ID)
					if step%3 != 1 {
						s.waypointUpdatePlayer(q)
					}
					if step%3 != 2 {
						s.wpRemakeConnections(e)
					}
					if reuse && len(s.wpStationary) != len(players) {
						t.Fatalf("arrival %d invalidated old inputs", step)
					}
					players = append(players, q)
				}
				switch step {
				case 28:
					s.wpClearReceiver(players[2])
				case 29:
					s.wpRetireSource(players[1].entityID.Load())
				case 30:
					s.wpDropAll(players[7])
				case 31:
					players[3].setPos(-1000, -60, 1500, 0, 0, true)
				case 32:
					q := players[0]
					e, _ := s.entities.GetPtr(q.entityID.Load())
					at := [3]float64{700, -60, 500}
					s.wpMoveSource(e, &at)
				case 33:
					players[4].setMode(GameModeSpectator)
				case 34:
					players[4].setMode(GameModeSurvival)
				case 35:
					q := players[6]
					s.sendCenterChunk(q, 0, 0)
				case 36:
					s.sendCenterChunk(players[6], 24, 0)
					e, _ := s.entities.GetPtr(players[8].entityID.Load())
					e.Passengers = []int32{players[0].entityID.Load()}
				case 37:
					e, _ := s.entities.GetPtr(players[8].entityID.Load())
					e.Passengers = nil
				case 39:
					// The receiver just sees chunk 2. The marker from chunk
					// 3 can advance once as a chunk before changing kind.
					players[9].setPos(48.25, -60, .5, 0, 0, true)
				case 40:
					players[9].setPos(47.75, -60, .5, 0, 0, true)
				case 45:
					e, _ := s.entities.GetPtr(players[8].entityID.Load())
					s.wpRemakeConnections(e)
				}
				if !reuse {
					s.wpStationary = nil
				}
				s.waypointTickStep()
				if step < 28 && len(s.wpStationary) != len(players) {
					t.Fatalf("no stationary roster at %d", step)
				}
				if step == 35 && s.wpStationary != nil {
					t.Fatal("reused visible azimuth")
				}
				if step == 39 && len(s.wpStationary) != len(players) {
					t.Fatal("initial chunk not stable")
				}
				if step == 40 && s.wpStationary != nil {
					t.Fatal("reused newly visible chunk")
				}
			})
			for index, q := range players {
				var row []string
				for _, p := range entityPackets(t, q) {
					if p.id == q.ids().PlayWaypoint {
						row = append(row, fmt.Sprintf("%d %d %x", step, index, p.data))
					}
				}
				slices.Sort(row)
				packets = append(packets, row...)
			}
		}
		if len(s.wpStationary) != len(players) {
			t.Fatal("did not settle")
		}
		return packets
	}
	want, got := run(false), run(true)
	if len(want) < 2500 || !slices.Equal(want, got) {
		for i := range min(len(want), len(got)) {
			if want[i] != got[i] {
				t.Fatalf("marker %d got %s want %s", i, got[i], want[i])
			}
		}
		t.Fatal("marker counts", len(want), len(got))
	}
	t.Logf("%d packets matched full receiver visits", len(got))
}
