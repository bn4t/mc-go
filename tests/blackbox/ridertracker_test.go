package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Read both bodies, both passenger lists and the rider's displayed play_time
// from one observer. Wall time is only a liveness bound. A stalled machine
// can deliver several intervals' worth of movement in one read.
func TestStationaryRiderTrackerCadenceParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("RT_Observer")}, nil)
	defer targets.cleanup()
	for _, ep := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(ep.name, func(t *testing.T) {
			const x, y, z = 12.5, -60., 8.5
			const dismountZ = 9.772
			ids := server.LatestVersion().IDs
			oc, opr, opw, _ := joinPlayEid(t, ep.addr, "RT_Observer")
			defer oc.Close()
			awaitPlayReadyBlackbox(t, ep.addr, oc, opr, opw)
			sink := newFtCadenceSink(opr, opw)
			seq := 0
			command := func(cmd string) []string {
				t.Helper()
				seq++
				marker := fmt.Sprintf("RT_DONE_%d", seq)
				sendCommand(t, opw, cmd)
				sendCommand(t, opw, "say "+marker)
				return ftWaitSay(t, sink, marker)
			}
			command("tp @s 8.5 -60 -2.5")
			command("scoreboard objectives add " + stationaryTime + " minecraft.custom:minecraft.play_time")
			command("scoreboard objectives setdisplay sidebar " + stationaryTime)
			rc, rpr, rpw, rid := joinPlayEid(t, ep.addr, stationaryPlayer)
			defer rc.Close()
			awaitPlayReadyBlackbox(t, ep.addr, rc, rpr, rpw)
			// Confirm each teleport, with no input or movement echo while seated.
			newFtCadenceSink(rpr, rpw)
			rider := stationaryPlayerFrames{id: rid}
			boat := stationaryPlayerFrames{id: -1}
			boatType, _ := server.EntityTypeID("oak_boat")
			spawn := fmt.Sprintf("%#x:", ids.PlaySpawnEntity)
			pass := fmt.Sprintf("%#x:", ids.PlaySetPassengers)
			chat := fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)
			var mounts []int32
			var rideStart, rideEnd int
			observe := func(lines []string, want string) {
				t.Helper()
				replies := 0
				for _, line := range lines {
					if body, ok := strings.CutPrefix(line, spawn); ok {
						r := protocol.NewPacketReader([]byte(body))
						id, a := r.VarInt()
						_, b := r.UUID()
						typ, c := r.VarInt()
						if a != nil || b != nil || c != nil {
							t.Fatal("short spawn")
						}
						if typ == boatType {
							if boat.id != -1 {
								t.Fatal("duplicate boat spawn")
							}
							boat.id = id
						}
					}
					if body, ok := strings.CutPrefix(line, pass); ok {
						r := protocol.NewPacketReader([]byte(body))
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == boat.id {
							var expected protocol.Buffer
							expected.VarInt(boat.id)
							switch len(mounts) {
							case 0:
								expected.VarInt(1)
								expected.VarInt(rider.id)
								rideStart = len(rider.body)
							case 1:
								expected.VarInt(0)
								rideEnd = len(rider.body)
							default:
								t.Fatal("extra passenger list")
							}
							if !bytes.Equal(expected.Bytes(), []byte(body)) {
								t.Fatalf("passenger list %x, want %x", body, expected.Bytes())
							}
							mounts = append(mounts, rider.frame)
						}
					}
					if want != "" && strings.HasPrefix(line, chat) {
						if key, _, ok := componentArgs(line); ok && key == want {
							replies++
						}
					}
					rider.read(t, []string{line})
					boat.read(t, []string{line})
				}
				if want != "" && replies != 1 {
					t.Fatalf("got %d replies for %s", replies, want)
				}
			}
			wait := func(target int32) {
				t.Helper()
				deadline := time.Now().Add(3 * time.Minute)
				for rider.frame < target {
					if time.Now().After(deadline) {
						t.Fatalf("rider at %d waiting for %d, %s", rider.frame, target, sink.health())
					}
					if lines := sink.take(); len(lines) > 0 {
						observe(lines, "")
					} else {
						time.Sleep(5 * time.Millisecond)
					}
				}
			}
			wait(12)
			observe(command(fmt.Sprintf("tp %s %g %g %g", stationaryPlayer, x, y, z)), "commands.teleport.success.location.single")
			observe(command(fmt.Sprintf("summon minecraft:oak_boat %g %g %g", x, y, z)), "commands.summon.success")
			wait(rider.frame + 40)
			observe(command("ride "+stationaryPlayer+" mount @e[type=minecraft:oak_boat,limit=1]"), "commands.ride.mount.success")
			wait(rider.frame + 1200)
			observe(command("ride "+stationaryPlayer+" dismount"), "commands.ride.dismount.success")
			wait(rider.frame + 80)

			if len(mounts) != 2 || mounts[1]-mounts[0] < 1200 || rider.frame < mounts[1]+60 {
				t.Fatalf("passenger transitions at %v in %d ticks", mounts, rider.frame)
			}
			if rideStart < 2 || rideStart != rideEnd {
				t.Fatalf("passenger emitted %d body packets while seated, scores %v", rideEnd-rideStart, mounts)
			}

			checkPair := func(c stationaryPlayerFrames) int32 {
				t.Helper()
				if len(c.body) < 2 || c.body[0].packet != ids.PlaySpawnEntity {
					t.Fatalf("no initial spawn for %d", c.id)
				}
				pair := c.body[1]
				var zero protocol.Buffer
				zero.VarInt(c.id)
				for range 3 {
					zero.Short(0)
				}
				zero.Bool(false)
				if pair.packet != ids.PlayMoveEntityPos || !bytes.Equal(pair.raw, zero.Bytes()) || pair.frame()-c.body[0].frame() > 1 {
					t.Fatalf("%d spawn at %d, pairing %#x %x at %d", c.id, c.body[0].frame(), pair.packet, pair.raw, pair.frame())
				}
				return pair.frame()
			}
			boatPair := checkPair(boat)
			riderPair := checkPair(rider)

			// The three-frame boat interval settles the ground flag on the
			// next pass. The forced sync is 401 intervals later. Neither
			// absolute restarts the separate 60-frame position updates.
			var settled, forced int32
			var periodic protocol.Buffer
			periodic.VarInt(boat.id)
			for range 3 {
				periodic.Short(0)
			}
			periodic.Bool(true)
			next := boatPair + 60
			for _, e := range boat.body[2:] {
				at := e.frame()
				if at > boat.frame {
					break
				} // Compare only complete frames.
				switch e.packet {
				case ids.PlayEntityTeleportCB:
					ax, ay, az, ok := ftAbsolutePos(e.raw)
					if !ok || ax != x || ay != y || az != z || e.raw[len(e.raw)-1] != 1 {
						t.Fatalf("boat absolute at %d = %x", at, e.raw)
					}
					switch {
					case settled == 0:
						settled = at
					case forced == 0:
						forced = at
					default:
						t.Fatalf("extra boat absolute at %d", at)
					}
				case ids.PlayMoveEntityPos:
					if at != next || !bytes.Equal(e.raw, periodic.Bytes()) {
						t.Fatalf("boat periodic at %d = %x, want %d = %x", at, e.raw, next, periodic.Bytes())
					}
					next += 60
				default:
					t.Fatalf("boat packet %#x at %d", e.packet, at)
				}
			}
			if settled != boatPair+3 || forced != settled+1203 || settled > mounts[0] || forced > mounts[1] {
				t.Fatalf("boat pairing/settle/correction %d/%d/%d, passenger lists %v", boatPair, settled, forced, mounts)
			}
			if next <= boat.frame || next-60 <= mounts[1] || next-60 < boatPair+21*60 {
				t.Fatalf("boat grid stopped at %d, dismounted at %d, last score %d", next-60, mounts[1], boat.frame)
			}

			// Before the mount a join-landing correction can also occur. Require
			// the requested location itself and a settled interval at that spot.
			var spot int32
			for _, e := range rider.body[:rideStart] {
				if e.packet == ids.PlayEntityTeleportCB {
					ax, ay, az, ok := ftAbsolutePos(e.raw)
					if ok && ax == x && ay == y && az == z {
						spot = e.frame()
					}
				}
			}
			if spot == 0 || spot > mounts[0]-8 {
				t.Fatalf("rider teleport at %d, mount at %d", spot, mounts[0])
			}

			// Pin the exit position and resumption of the rider's own clock.
			// The separate support transition on the official server remains
			// outside these position and cadence checks.
			var first, last, resumed int32
			for _, e := range rider.body[rideEnd:] {
				at := e.frame()
				if at > rider.frame {
					break
				}
				switch e.packet {
				case ids.PlayEntityTeleportCB:
					ax, ay, az, ok := ftAbsolutePos(e.raw)
					if !ok || ax != x || ay != y || math.Abs(az-dismountZ) > .001 || at > mounts[1]+5 || resumed != 0 {
						t.Fatalf("unexpected rider absolute at %d: %x", at, e.raw)
					}
					if first == 0 {
						first = at
					}
					last = at
				case ids.PlayMoveEntityPos:
					if last == 0 || !ftZeroDelta(e.raw) || (at-riderPair)%60 != 0 || resumed != 0 && at != resumed+60 {
						t.Fatalf("rider periodic at %d after pairing %d and exit %d: %x", at, riderPair, last, e.raw)
					}
					if resumed == 0 && at > last+60 {
						t.Fatal("skipped rider periodic after exit")
					}
					resumed = at
				default:
					t.Fatalf("rider packet %#x at %d", e.packet, at)
				}
			}
			if first == 0 || first > mounts[1]+3 || resumed == 0 || resumed+60 <= rider.frame {
				t.Fatalf("dismount at %d, first absolute %d, last periodic %d, last score %d", mounts[1], first, resumed, rider.frame)
			}
			t.Logf("play_time 1..%d, rider paired %d boarded %d exited %d resumed through %d, boat paired %d settled %d corrected %d with %d updates", rider.frame, riderPair, mounts[0], first, resumed, boatPair, settled, forced, (next-boatPair)/60-1)
		})
	}
}
