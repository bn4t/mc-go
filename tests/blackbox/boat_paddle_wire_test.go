//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe the ordered seats and the exact dirty entries from an unmounted
// player. A gameplay query acknowledges each sender's input, and subsequent
// play_time receipts on the observer stream bound silent cases.
func TestBoatPaddleControlWireParity(t *testing.T) {
	const first, second, watch = "PaddleFirst", "PaddleSecond", "PaddleWatch"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(first, second, watch)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			join := func(name string, x float64) *entityReachProbe {
				c := compactSaveOpen(t, ctx, host.addr, 776, name)
				placeNoteUsePlayer(t, ctx, c, [3]float64{x, -60, .5})
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			}
			a, b, w := join(first, .5), join(second, 2.5), join(watch, 4.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			a.command("scoreboard objectives add oars minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar oars")
			cow := w.spawnAt("cow", 6.5, -60, `["PaddleMob"]`)
			// Keep the boat at its defaults. The generic spawn helper also
			// requests silent, no-gravity and no-AI metadata.
			if err := w.client.Command(`summon oak_boat 1.5 -60 0.5 {Tags:["PaddleBoat"]}`); err != nil {
				t.Fatal(err)
			}
			kind := mustEType(t, "oak_boat")
			var boat int32
			waitNoteUsePacket(t, ctx, w.client, "boat spawn", func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, x := r.VarInt()
				_, y := r.UUID()
				typ, z := r.VarInt()
				if x != nil || y != nil || z != nil {
					t.Fatal("malformed spawn")
				}
				if typ != kind {
					return false
				}
				boat = id
				return true
			})
			w.query(boat, nil)
			frames := map[string]int32{}
			var events []string
			read := func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayUpdateScore:
					who, x := r.String()
					obj, y := r.String()
					n, z := r.VarInt()
					if x != nil || y != nil || z != nil {
						t.Fatal("invalid score")
					}
					if obj == "oars" {
						if prev, ok := frames[who]; ok && n != prev+1 {
							t.Fatalf("%s frame %d after %d", who, n, prev)
						}
						frames[who] = n
					}
				case server.LatestVersion().IDs.PlaySetPassengers, server.IDPlayEntityMetadata:
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if eid != boat {
						return
					}
					if p.ID == server.IDPlayEntityMetadata {
						events = append(events, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
						return
					}
					count, err := r.VarInt()
					if err != nil || count < 0 || count > 2 {
						t.Fatal("invalid seat count")
					}
					seats := make([]int32, count)
					for i := range seats {
						seats[i], err = r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing seat data")
					}
					events = append(events, fmt.Sprint(seats))
				}
			}
			check := func(label string, want ...string) {
				t.Helper()
				w.query(boat, read)
				fa, fb, fw := frames[first], frames[second], frames[watch]
				waitNoteUsePacket(t, ctx, w.client, label, func(p conformance.Packet) bool {
					read(p)
					return frames[first] >= fa+5 && frames[second] >= fb+5 && frames[watch] >= fw+5
				})
				t.Logf("%s frames %v events %v", label, frames, events)
				if !slices.Equal(events, want) {
					t.Errorf("%s events %v want %v", label, events, want)
				}
				events = nil
			}
			input := func(m *entityReachProbe, left, right byte, label string, want ...string) {
				t.Helper()
				sendChatWirePacket(t, m.client, server.IDPlayPaddleBoatSB, []byte{left, right})
				m.query(m.client.EntityID, nil)
				check(label, want...)
			}
			ride := func(m *entityReachProbe, mount bool, seats ...int32) {
				t.Helper()
				action := "dismount"
				if mount {
					action = "mount @e[tag=PaddleBoat,limit=1]"
				}
				m.command("ride @s " + action)
				check(m.client.Username()+" "+action, fmt.Sprint(seats))
			}
			aid, bid := a.client.EntityID, b.client.EntityID
			input(a, 1, 1, "unmounted")
			ride(a, true, aid)
			ride(b, true, aid, bid)
			input(b, 1, 1, "rear passenger")
			input(a, 255, 0, "left", "0b0801ff")
			input(a, 2, 0, "repeat")
			input(a, 1, 128, "both", "0c0801ff")
			input(a, 0, 1, "right", "0b0800ff")
			input(a, 1, 0, "swap", "0b08010c0800ff")
			ride(a, false, bid)
			input(a, 0, 1, "former driver")
			input(b, 0, 1, "promoted driver", "0b08000c0801ff")
			ride(b, false)
			input(b, 1, 1, "empty boat")
			a.expectAge(age)
			a.step(age, 1)
			check("first empty tick", "0c0800ff")
			a.step(age+1, 4)
			check("settled")
			ride(a, true, aid)
			input(a, 0, 1, "new driver", "0c0801ff")
			input(a, 0, 0, "release", "0c0800ff")
			input(a, 1, 1, "row", "0b08010c0801ff")
			a.step(age+5, 2)
			check("occupied ticks")
			ride(a, false)
			movingBorderReply(t, a.command("ride @e[tag=PaddleMob,limit=1] mount @e[tag=PaddleBoat,limit=1]"), "commands.ride.mount.success")
			check("nonplayer passenger", fmt.Sprint([]int32{cow}))
			a.step(age+7, 1)
			check("first nonplayer tick", "0b08000c0800ff")
			a.expectAge(age + 8)
		})
	}
}
