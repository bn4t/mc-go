//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type seatEvent struct {
	kind     string
	position [3]float64
	flags    int32
}

// Decode only changes to this rider's seat and the chosen vehicle.
// Validate all relative rotation and velocity components, even when zero.
func captureSeat(t *testing.T, p *mobAirProbe, id int32, events *[]seatEvent) func(conformance.Packet) {
	t.Helper()
	return func(q conformance.Packet) {
		switch q.ID {
		case server.LatestVersion().IDs.PlaySetPassengers:
			seats, ok := teleportPassengerList(t, q, id)
			if !ok {
				return
			}
			switch {
			case len(seats) == 0:
				*events = append(*events, seatEvent{kind: "unlink"})
			case len(seats) == 1 && seats[0] == p.client.EntityID:
				*events = append(*events, seatEvent{kind: "rider"})
			default:
				t.Fatalf("%d passengers %v", id, seats)
			}
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(q.Data)
			if _, err := r.VarInt(); err != nil || r.Remaining() != 60 {
				t.Fatalf("seat position %x", q.Data)
			}
			ev := seatEvent{kind: "pos"}
			for i := range ev.position {
				ev.position[i], _ = r.Double()
			}
			var zero [32]byte
			motionAndRotation, _ := r.Read(32)
			if !slices.Equal(motionAndRotation, zero[:]) {
				t.Fatalf("seat changed velocity or rotation %x", motionAndRotation)
			}
			ev.flags, _ = r.Int()
			*events = append(*events, ev)
		case server.LatestVersion().IDs.PlayMountScreenOpen:
			t.Fatalf("unexpected menu opening while moving rider")
		}
	}
}

func expectDismount(t *testing.T, p *mobAirProbe, id int32, tag string, landing [3]float64) {
	t.Helper()
	var events []seatEvent
	watch := captureSeat(t, p, id, &events)
	notePowerCommand(t, p.ctx, p.client, "ride @s dismount", "commands.ride.dismount.success", tag+"Off", watch)
	p.stepWatching(1, watch)
	want := []seatEvent{{kind: "unlink"}, {kind: "pos", position: landing, flags: 0x1f8}}
	if !slices.Equal(events, want) {
		t.Fatalf("%s dismount %v, expected %v", tag, events, want)
	}
}

// Empty-hand attachment must deliver the mounted player's new position
// and then the single seat. Keep the command dismount in the same trace.
func TestNautilusInteractWireParity(t *testing.T) {

	runMobAirProbe(t, "ShellRider", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		p.command("clear @s")
		u, ok := p.query(c.EntityID, nil)["UUID"].([]int32)
		if !ok || len(u) != 4 {
			t.Fatal("missing player UUID")
		}
		owner := fmt.Sprintf(",Owner:[I;%d,%d,%d,%d]", u[0], u[1], u[2], u[3])
		var dismounts int
		var window int32
		for a, kind := range []string{"nautilus", "zombie_nautilus"} {
			for index, tc := range []struct {
				fields  string
				allowed bool
				sit     int8
			}{
				{"", false, 0},
				{owner, true, 0},
				{",Owner:[I;1,2,3,4]", true, 0},
				{owner + ",Sitting:1b", true, 1},
				{owner + ",Age:-800", false, 0},
			} {
				if index == 4 && a == 1 {
					continue
				}
				for gear := 0; gear <= 1; gear++ {
					tag := fmt.Sprintf("seat%dX%dX%d", a, index, gear)
					p.command("tp @s 8.5 -60 0.5 121 32")
					target := "@e[tag=" + tag + ",limit=1]"
					fields := tc.fields
					cells := packCells{}
					if gear == 1 {
						fields += `,equipment:{saddle:{id:"minecraft:saddle",count:1}}`
						cells[0] = packStack{"saddle", 1, 0}
					}
					cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Silent:1b,Rotation:[0f,0f],Tags:[%q]%s}", kind, tag, fields)
					if err := c.Command(cmd); err != nil {
						t.Fatal(err)
					}
					id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
					before := p.query(id, nil)
					if before["Sitting"] != tc.sit {
						t.Fatalf("%s initial Sitting=%v", tag, before["Sitting"])
					}
					var win int32
					if tc.allowed {
						window++
						win = window
					}
					side := cells.open(p.entityReachProbe, id, win, 0, false, tag+"Side")
					if side["Sitting"] != tc.sit {
						t.Fatalf("%s secondary interaction toggled Sitting", tag)
					}
					if win != 0 {
						closePlacedBookMenu(t, c, win)
					}
					sendChatWirePacket(t, c, server.IDPlayPlayerInputSB, []byte{0})
					p.query(c.EntityID, nil)
					var events []seatEvent
					watch := captureSeat(t, p, id, &events)
					sendShiftInteraction(t, c, id, 0)
					data := p.query(id, watch)
					p.stepWatching(3, watch)
					checkAim := func(wantPitch, lo, hi float32) {
						t.Helper()
						rot, ok := p.query(id, watch)["Rotation"].(nbt.List)
						if !ok || len(rot.Items) != 2 || rot.Items[1] != wantPitch {
							t.Fatalf("%s rotation %v, expected pitch %g", tag, rot, wantPitch)
						}
						yaw, ok := rot.Items[0].(float32)
						if yaw < 0 {
							yaw += 360
						}
						if !ok || yaw < lo || yaw > hi {
							t.Fatalf("%s rotation %v, expected yaw [%g,%g]", tag, rot, lo, hi)
						}
					}
					steering := tc.allowed && gear != 0
					if steering {
						checkAim(16, 95, 121)
					} else {
						checkAim(0, 0, 0)
					}
					var turn protocol.Buffer
					turn.Float(-102)
					turn.Float(-20)
					turn.Byte(1)
					sendChatWirePacket(t, c, server.IDPlayMoveRotSB, turn.Bytes())
					p.query(c.EntityID, watch)
					p.stepWatching(5, watch)
					if steering {
						checkAim(-10, 246, 258)
					} else {
						checkAim(0, 0, 0)
					}
					noteUseFence(t, p.ctx, c, tag+"Attached", watch)
					if !reflect.DeepEqual(data["Owner"], before["Owner"]) || data["Sitting"] != tc.sit {
						t.Fatalf("%s primary interaction changed owner %v or sitting %v", tag, data["Owner"], data["Sitting"])
					}
					var want []seatEvent
					if tc.allowed {
						want = []seatEvent{{kind: "pos", position: [3]float64{10.5, -59.462499952316286, .5}, flags: 0x18}, {kind: "rider"}}
					}
					if !slices.Equal(events, want) {
						t.Fatalf("%s attachment %v, expected %v", tag, events, want)
					}
					if tc.allowed {
						window++
						data = cells.open(p.entityReachProbe, id, window, 0, true, tag+"Mounted")
						cells.checkGear(t, data)
						closePlacedBookMenu(t, c, window)
						landing := [3]float64{9.5, -60, .5}
						if steering {
							landing = [3]float64{10.5, -60, 1.5}
						}
						expectDismount(t, p, id, tag, landing)
						dismounts++
						p.command("tp @s 8.5 -60 0.5 180 0")
					}
					p.command("tp " + target + " 30.5 -60 20.5")
				}
			}
		}
		if window != 24 || dismounts != 12 {
			t.Fatalf("got %d openings and %d dismounts", window, dismounts)
		}
	})
}

func TestDirectionalDismountWireParity(t *testing.T) {
	runMobAirProbe(t, "LeaveSeat", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		for i, kind := range []string{"nautilus", "zombie_nautilus", "pig", "cow"} {
			for k, tc := range []struct {
				yaw     int
				wall    string
				landing [3]float64
			}{
				{0, "", [3]float64{9.5, -60, .5}},
				{90, "", [3]float64{10.5, -60, -.5}},
				{180, "", [3]float64{11.5, -60, .5}},
				{-90, "", [3]float64{10.5, -60, 1.5}},
				{0, "slab", [3]float64{9.5, -59.5, .5}},
				{0, "west", [3]float64{11.5, -60, .5}},
				{0, "sides", [3]float64{9.5, -60, -.5}},
				{0, "ring", [3]float64{10.5, -59.05000001192093, .5}},
			} {
				if i >= 2 && tc.wall != "" {
					continue
				}
				p.command(fmt.Sprintf("tp @s 8.5 -60 .5 %d 12", 30*k))
				p.command("fill 9 -60 -1 11 -58 1 air")
				switch tc.wall {
				case "slab":
					p.command("setblock 9 -60 0 stone_slab")
				case "ring":
					p.command("fill 9 -60 1 11 -58 1 stone")
					p.command("fill 9 -60 -1 11 -58 -1 stone")
					fallthrough
				case "sides":
					p.command("fill 11 -60 0 11 -58 0 stone")
					fallthrough
				case "west":
					p.command("fill 9 -60 0 9 -58 0 stone")
				}
				tag := fmt.Sprintf("exit%dX%d", i, k)
				target := "@e[tag=" + tag + ",limit=1]"
				cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Silent:1b,Tags:[%q],Rotation:[%df,0f]}", kind, tag, tc.yaw)
				if err := c.Command(cmd); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
				movingBorderReply(t, p.command("ride @s mount "+target), "commands.ride.mount.success")
				p.stepWatching(1, func(conformance.Packet) {})
				expectDismount(t, p, id, tag, tc.landing)
				p.command("tp " + target + " 20.5 -60 20.5")
			}
		}
	})
}
