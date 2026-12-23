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

// All boat and raft entries in the 26.2 entity registry, plus a cart and
// a living mount. Being the front passenger alone does not grant paddles.
func TestBoatPaddleFamiliesWireParity(t *testing.T) {
	const driver, observer = "FleetDriver", "FleetViewer"
	var kinds []string
	for _, wood := range []string{"acacia", "birch", "cherry", "dark_oak", "jungle", "mangrove", "oak", "pale_oak", "spruce"} {
		kinds = append(kinds, wood+"_boat", wood+"_chest_boat")
	}
	kinds = append(kinds, "bamboo_raft", "bamboo_chest_raft", "minecart", "pig")
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(driver, observer)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, driver, .5)
			w := joinBoatViewer(t, ctx, host.addr, observer, 4.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			a.command("scoreboard objectives add fleet minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar fleet")
			for i, kind := range kinds {
				tag := fmt.Sprintf("Fleet%d", i)
				id := w.spawnAt(kind, 1.5+float64(i%6)*1.75, -60, fmt.Sprintf(`["%s"]`, tag))
				movingBorderReply(t, a.command("ride @s mount @e[tag="+tag+",limit=1]"), "commands.ride.mount.success")
				seat := []int32{a.client.EntityID}
				waitTeleportPassengers(t, ctx, w.client, id, seat, nil)
				var frame int32
				var changes []string
				read := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayUpdateScore:
						name, x := r.String()
						objective, y := r.String()
						value, z := r.VarInt()
						if x != nil || y != nil || z != nil {
							t.Fatal("malformed score")
						}
						if name == driver && objective == "fleet" {
							if frame != 0 && value != frame+1 {
								t.Fatalf("%s score %d after %d", kind, value, frame)
							}
							frame = value
						}
					case server.IDPlayEntityMetadata:
						entity, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if entity == id {
							changes = append(changes, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
						}
					case server.LatestVersion().IDs.PlaySetPassengers:
						if seats, ok := teleportPassengerList(t, p, id); ok && !slices.Equal(seats, seat) {
							t.Fatalf("%s lost driver %v", kind, seats)
						}
					}
				}
				settle := func() {
					w.query(id, read)
					first := frame
					waitNoteUsePacket(t, ctx, w.client, kind, func(p conformance.Packet) bool {
						read(p)
						if first == 0 {
							first = frame
						}
						return first > 0 && frame >= first+3
					})
				}
				settle()
				input := func(left, right byte, expected string) {
					t.Helper()
					changes = nil
					sendChatWirePacket(t, a.client, server.IDPlayPaddleBoatSB, []byte{left, right})
					a.query(a.client.EntityID, nil)
					settle()
					var want []string
					if kind != "minecart" && kind != "pig" && expected != "" {
						want = []string{expected}
					}
					t.Logf("%s %d/%d at %d got %v", kind, left, right, frame, changes)
					if !slices.Equal(changes, want) {
						t.Errorf("%s %d/%d changes %v want %v", kind, left, right, changes, want)
					}
				}
				input(2, 255, "0b08010c0801ff")
				input(1, 1, "")
				input(0, 0, "0b08000c0800ff")
				movingBorderReply(t, a.command("ride @s dismount"), "commands.ride.dismount.success")
				waitTeleportPassengers(t, ctx, w.client, id, nil, seat)
				a.expectAge(age)
			}
		})
	}
}
