//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type vehicleTrial struct {
	pilot, other *entityReachProbe
	boat         int32
	rows         []string
}

func (v *vehicleTrial) sample(label string) {
	a, w := v.pilot, v.other
	t := a.t
	t.Helper()
	var corrections []string
	record := func(p conformance.Packet) {
		if p.ID == 0x39 {
			corrections = append(corrections, fmt.Sprintf("%x", p.Data))
		}
	}
	waitInventoryFrames(a, record)
	state := a.query(v.boat, record)
	seen := w.query(v.boat, func(p conformance.Packet) {
		if p.ID == 0x39 {
			t.Fatalf("%s correction sent to observer: %x", label, p.Data)
		}
	})
	for _, key := range []string{"Pos", "Rotation", "OnGround"} {
		if state[key] == nil || !reflect.DeepEqual(state[key], seen[key]) {
			t.Fatalf("%s %s pilot=%v observer=%v", label, key, state[key], seen[key])
		}
	}
	v.rows = append(v.rows, fmt.Sprintf("%s %v %v %v driver=%v other=[]", label, state["Pos"], state["Rotation"], state["OnGround"], corrections))
}

func (v *vehicleTrial) move(p *entityReachProbe, label string, x, y, z float64, yaw, pitch float32, ground bool) {
	p.t.Helper()
	var b protocol.Buffer
	b.Double(x)
	b.Double(y)
	b.Double(z)
	b.Float(yaw)
	b.Float(pitch)
	b.Bool(ground)
	sendChatWirePacket(p.t, p.client, server.IDPlayMoveVehicleSB, b.Bytes())
	v.sample(label)
}

// Queries on both connections fence each move, including silent ones.
// Freeze game time so the boat cannot drift between the two reads.
func runVehicleTrial(t *testing.T, observerX float64, digest string, trial func(*testing.T, *vehicleTrial)) {
	t.Helper()
	const driver, observer = "MovePilot", "MoveOther"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(driver, observer)}, nil)
	defer hosts.cleanup()
	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, driver, .5)
			w := joinBoatViewer(t, ctx, host.addr, observer, observerX)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			enableInventoryClock(a)
			id := w.spawnAt("oak_boat", 1.5, -60, `["Correction"]`)
			v := &vehicleTrial{pilot: a, other: w, boat: id}
			v.move(a, "no-seat", 40, -60, .5, 15, -2, true)
			movingBorderReply(t, a.command("ride @s mount @e[tag=Correction,limit=1]"), "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, w.client, id, []int32{a.client.EntityID}, nil)
			v.sample("riding")
			trial(t, v)
			a.expectAge(age)
			if reference != nil {
				if len(v.rows) != len(reference) {
					t.Fatalf("got %d rows want %d", len(v.rows), len(reference))
				}
				for i, row := range v.rows {
					if row != reference[i] {
						t.Fatalf("got %s\nwant %s", row, reference[i])
					}
				}
			}
			checkHiveRows(t, t.Name(), v.rows, digest)
			reference = v.rows
		})
	}
}

func TestVehicleCorrectionWireParity(t *testing.T) {
	runVehicleTrial(t, 4.5, "12efc439cb20099454c8d8753ed72660f766b426dd2bbd226b5421d8ff71c4ae", func(t *testing.T, v *vehicleTrial) {
		a := v.pilot
		w := v.other
		v.move(a, "oversize", 40, -60, .5, 15, -2, true)
		v.move(a, "step", 2.125, -60, .25, 432.25, -372.5, true)
		v.move(a, "rise", 2.125, -49, .25, 0, 0, false)
		v.move(a, "exact", 12.125, -60, .25, -103.125, 28.75, false)
		v.move(a, "over", math.Nextafter(22.125, math.Inf(1)), -60, .25, 0, 0, true)
		v.move(a, "sky", 12.125, math.Inf(1), .25, 0, 0, true)
		movingBorderReply(t, w.command("ride @s mount @e[tag=Correction,limit=1]"), "commands.ride.mount.success")
		v.sample("both")
		v.move(w, "rear", 60, -60, .25, 1, -2, true)
		v.move(a, "reverse", -40, -61, .5, 123, -87, false)
		v.move(a, "negative", 6.125, -56, -5.75, -540, 540, false)
		v.move(a, "outside", 60, -62, .25, -30, 40, false)
	})
}

func TestVehicleWallsParity(t *testing.T) {
	runVehicleTrial(t, -4.5, "debde8427aefed8669d568d53b374c55060f6f0f5b3eea52002eaead8be5dbd0", func(t *testing.T, v *vehicleTrial) {
		a := v.pilot
		v.move(a, "straight", 11.5, -60, .5, -35.25, 105.5, true)
		v.move(a, "next", math.Nextafter(21.5, math.Inf(1)), -60, .5, -58.5, 0, false)
		v.move(a, "nextGood", 21.5, -60, .5, 3, -204, true)
		v.move(a, "reverse", 11.5, -60, .5, 372, 95, false)
		v.move(a, "through", 1.5, -60, .5, 341, 84, true)
		v.move(a, "short", 2.75, -60, .5, 12, 9, true)
		movingBorderReply(t, a.command("fill 6 -60 -1 6 -57 1 stone"), "commands.fill.success")
		v.move(a, "shortWall", 5.25, -60, .5, -15, 66, true)
		v.move(a, "wallFace", 5.28125, -60, .5, 42, -90, false)
		v.move(a, "wallInside", 5.282, -60, .5, 39, -80, false)
		v.move(a, "wallEnd", 6.5, -60, .5, 51, 68, false)
		v.move(a, "wallPast", 8.5, -60, .5, 167, -138, false)
		v.move(a, "down", 5, -60.125, .5, -12, 132, false)
		v.move(a, "hardDown", 5, -62, .5, -13, 105, true)
		v.move(a, "up", 5, -55.5, .5, -14, -95, false)
		v.move(a, "overWall", 8.5, -55.5, .5, -22, -90, true)
		v.move(a, "return", 8.5, -60, .5, -24, 100, true)
		v.move(a, "under", 8.5, -63, .5, -26, 80, true)
		v.move(a, "far", 70, -60, .5, -20, 0, false)
	})
}

func TestVehicleContactParity(t *testing.T) {
	runVehicleTrial(t, -4.5, "26f91fba1d5c7f5f19d0686c012a27c5bf84c46f1539cb9eeec48c120085a7e8", func(t *testing.T, v *vehicleTrial) {
		a := v.pilot
		movingBorderReply(t, a.command("fill 6 -60 -1 6 -57 1 stone"), "commands.fill.success")
		v.move(a, "flush", 5.3125, -60, .5, 0, 0, true)
		v.move(a, "epsilon", 5.3125+1e-9, -60, .5, 30, 1, false)
		v.move(a, "tiny", 5.3125+1e-6, -60, .5, 30, 2, false)
		v.move(a, "near", 5.3125+.00001, -60, .5, 30, 3, false)
		v.move(a, "shallow", 5.3125+.001, -60, .5, 30, 4, false)
		v.move(a, "overlap", 5.3125+.1, -60, .5, 30, 5, false)
		v.move(a, "airborne", 5, -59.9, .5, 30, 6, false)
		v.move(a, "land", 5, -60, .5, 30, 7, false)
		v.move(a, "down", 5, -60.125, .5, 30, 8, false)
		v.move(a, "up", 5, -58, .5, 30, 9, false)
		movingBorderReply(t, a.command("fill 4 -56 -1 5 -56 1 stone"), "commands.fill.success")
		v.move(a, "roof", 5, -56.5625, .5, 31, 10, true)
		v.move(a, "inside", 5, -56.546875, .5, 32, 11, true)
		v.move(a, "throughRoof", 5, -54, .5, 33, 12, true)
		v.move(a, "plunge", 5, -62, .5, 34, 13, true)
		v.move(a, "drop", 5, -60, .5, 35, 14, true)
		v.move(a, "diagonalWall", 8, -60, 4.5, 36, 15, true)
		v.move(a, "otherAxis", 8, -60, 6.5, 37, 16, true)
		v.move(a, "throughFloor", 8, -65, 6.5, 38, 17, false)
		v.move(a, "turn", 8, -59, 6.5, 39, 18, false)
		v.move(a, "far", 90, -59, 6.5, 40, 19, false)
	})
}

func TestVehicleAnglesParity(t *testing.T) {
	runVehicleTrial(t, -4.5, "fb8e2e33179565e78e6a3896234158d90c600040f1a41527161bad8b20abc8a5", func(t *testing.T, v *vehicleTrial) {
		a := v.pilot
		for i, turn := range [][2]float32{
			{-0.5, -0.25}, {180, 180}, {-180, -180}, {540, -540}, {270, -270}, {-270, 270}, {math.Nextafter32(180, 0), math.Nextafter32(-180, 0)},
			{float32(math.Copysign(0, -1)), float32(math.Copysign(0, -1))}, {-360, -720}, {720, 360}, {math.MaxFloat32, 1e25}, {1e17, -1e20}, {-1e30, 1e30}, {1e8, 1e9},
		} {
			v.move(a, fmt.Sprintf("turn%d", i), 1.5, -60, .5, turn[0], turn[1], false)
			v.move(a, fmt.Sprintf("read%d", i), -18.5, -60, .5, 0, 0, true)
		}
	})
}

func TestVehicleBarrierParity(t *testing.T) {
	runVehicleTrial(t, 4.5, "189610b2adf216992dd51cc9f80e9bd242c6beed62721976b62d75d080d295e2", func(t *testing.T, v *vehicleTrial) {
		a := v.pilot
		w := v.other
		v.move(a, "at-rest", 1.5, -60, .5, 0, 0, true)
		v.move(a, "player-short", 3.5, -60, .5, -33, 22, false)
		v.move(a, "player-in", 3.75, -60, .5, -23, 12, true)
		v.move(a, "player-through", 6.25, -60, .5, 181, -156, true)
		v.move(a, "player-clear", 1.5, -60, .5, 179, 176, false)
		movingBorderReply(t, w.command("gamemode spectator"), "commands.gamemode.success.self")
		v.move(a, "ghost-in", 4.5, -60, .5, -34, 100, true)
		v.move(a, "ghost-through", 6.25, -60, .5, -35, -100, false)
		v.move(a, "ghost-back", 1.5, -60, .5, 32, 110, true)
		w.spawnAt("cow", 4.5, -60, `["Obstacle"]`)
		v.move(a, "cow-in", 4.25, -60, .5, 92, 11, false)
		v.move(a, "cow-through", 6.25, -60, .5, 93, 12, true)
		v.move(a, "cow-clear", 1.5, -60, .5, 94, 13, false)
		movingBorderReply(t, a.command("tp @e[tag=Obstacle] -8 -60 0"), "commands.teleport.success.location.single")
		w.spawnAt("birch_boat", 4.5, -60, `["Second"]`)
		v.move(a, "boat-in", 4.25, -60, .5, 101, 22, true)
		v.move(a, "boat-through", 6.25, -60, .5, 102, 23, true)
		v.move(a, "boat-clear", 1.5, -60, .5, 103, 24, true)
		v.move(a, "boat-over", 6.25, -59, .5, 104, 25, true)
		v.move(a, "boat-top", 4.5, -59.4375, .5, 105, 26, true)
		v.move(a, "boat-down", 4.5, -60, .5, 106, 27, true)
		v.move(a, "leave", 6.25, -59, .5, 107, 28, false)
	})
}
