package server

import (
	"bytes"
	"slices"
	"testing"

	"mc-go/internal/protocol"
)

// Exercise both phases of the two-frame rider tracker, as well as
// both orders of the rider and mount in the entity tracker.
func TestCommandSeatTrackerOrder(t *testing.T) {
	for _, test := range []struct {
		name                                 string
		boatFirst, spare, between, listFirst bool
	}{
		{"rider first", false, false, false, false},
		{"boat first", true, false, false, true},
		{"third rider fourth boat", false, true, false, true},
		{"between intervals", false, false, true, true},
		{"boat between intervals", true, false, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := simulationTestServer(t)
			viewer := entityViewer(t, s, 776, "Observer")
			if test.spare {
				s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Dim: dimOverworld, NoGravity: true})
			}
			makeBoat := func() *Entity {
				return s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 12.5, Y: -60, Z: 8.5, Grounded: true})
			}
			var boat *Entity
			if test.boatFirst {
				boat = makeBoat()
			}
			rider := entityViewer(t, s, 776, "Passenger")
			if !test.boatFirst {
				boat = makeBoat()
			}
			s.simulationAction(func() {
				rid := rider.entityID.Load()
				e, _ := s.entities.GetPtr(rid)
				e.javaPlayer = rider
				rider.active.Store(true)
				defer rider.active.Store(false)
				rider.setPos(12.5, -60, 8.5, 0, 0, true)
				s.entities.Update(rid, 12.5, -60, 8.5, 0, 0, true)
				s.latchSyncBaseline(e)
				viewer.setTracked(rid, true)
				viewer.setTracked(boat.ID, true)
				rider.setTracked(boat.ID, true)
				ids := viewer.ids()
				read := func(p *Session, want ...int32) []sendPkt {
					t.Helper()
					var got []int32
					var frames []sendPkt
					for _, pkt := range entityPackets(t, p) {
						switch pkt.id {
						case ids.PlaySetPassengers, ids.PlayEntityTeleportCB, ids.PlaySyncPos:
							got = append(got, pkt.id)
							frames = append(frames, pkt)
						}
					}
					if !slices.Equal(got, want) {
						t.Fatalf("%s frames %x, want %x", p.getName(), got, want)
					}
					return frames
				}
				player := &dataEntity{sess: rider}
				s.runRideMount(viewer, player, "@e[type=minecraft:oak_boat,limit=1]")
				if rider.riding.Load() != boat.ID || e.Riding != boat.ID || !slices.Equal(boat.Passengers, []int32{rid}) {
					t.Fatal("mount relationship")
				}
				checkList := func(p sendPkt) {
					t.Helper()
					if !bytes.Equal(p.data, passengerListBody(boat)) {
						t.Fatalf("passengers %x", p.data)
					}
				}
				checkList(read(rider, ids.PlaySyncPos, ids.PlaySetPassengers)[1])
				read(viewer)
				s.flushSeatChanges()
				read(rider)
				checkList(read(viewer, ids.PlaySetPassengers)[0])
				e.SyncCount = 20
				if test.between {
					e.SyncCount++
				}
				s.runRideDismount(player)
				if rider.riding.Load() != 0 || e.Riding != 0 || len(boat.Passengers) != 0 {
					t.Fatal("stale vehicle link")
				}
				checkList(read(rider, ids.PlaySetPassengers, ids.PlaySyncPos)[0])
				read(viewer)
				step := func() {
					s.flushSeatChanges()
					s.playerHeadTrackingTick(rider)
					s.finishSeatChange(rider)
					read(rider)
				}
				checkPosition := func(p sendPkt, ground bool) {
					t.Helper()
					var body protocol.Buffer
					body.VarInt(rid)
					body.Double(12.5)
					body.Double(-60)
					body.Double(9.772276811962001)
					body.Double(0)
					var vy float64
					if ground || test.between {
						vy = -.08 * float64(float32(.98))
					}
					body.Double(vy)
					body.Double(0)
					body.Float(0)
					body.Float(0)
					body.Bool(ground)
					if !bytes.Equal(body.Bytes(), p.data) {
						t.Fatalf("position %x, want %x", p.data, body.Bytes())
					}
				}
				step()
				switch {
				case test.between:
					checkList(read(viewer, ids.PlaySetPassengers)[0])
					step()
					checkPosition(read(viewer, ids.PlayEntityTeleportCB)[0], false)
				case test.listFirst:
					msgs := read(viewer, ids.PlaySetPassengers, ids.PlayEntityTeleportCB)
					checkList(msgs[0])
					checkPosition(msgs[1], false)
				default:
					msgs := read(viewer, ids.PlayEntityTeleportCB, ids.PlaySetPassengers)
					checkPosition(msgs[0], false)
					checkList(msgs[1])
				}
				step()
				read(viewer)
				step()
				checkPosition(read(viewer, ids.PlayEntityTeleportCB)[0], true)
				if e.dismountPending || rider.seatExit != 0 || len(s.pendingSeatChanges) > 0 {
					t.Fatal("stale exit")
				}
			})
		})
	}
}
