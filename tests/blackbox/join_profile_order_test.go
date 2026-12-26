//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJoinProfileOrderParity(t *testing.T) {
	const pilot, mate = "FirstPilot", "FirstMate"
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(pilot, mate)}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()

			// Keep every connection open. The admission order differs from name
			// order and includes existing players with different hat settings.
			var admitted []string
			join := func(name string) *conformance.PlayClient {
				t.Helper()
				p := compactSaveOpen(t, ctx, host.addr, 776, name)
				var got, want []string
				if len(admitted) > 0 {
					want = append(want, "objective", "display", "score")
				}
				want = append(want, "position", "server", "roster", "self")
				for _, packet := range p.InitialPackets() {
					r := protocol.NewPacketReader(packet.Data)
					switch packet.ID {
					case 0x6a:
						got = append(got, "objective")
					case 0x62:
						got = append(got, "display")
					case server.IDPlayUpdateScore:
						holder, _ := r.String()
						key, _ := r.String()
						v, _ := r.VarInt()
						if holder != "sentinel" || key != "Boards" || v != 81 {
							t.Fatalf("unexpected score %x", packet.Data)
						}
						got = append(got, "score")
					case server.IDPlaySyncPos:
						got = append(got, "position")
					case 0x56:
						got = append(got, "server")
					case 0x46:
						mask, e := r.Byte()
						count, f := r.VarInt()
						names := admitted
						if slices.Contains(got, "roster") {
							names = []string{name}
							got = append(got, "self")
						} else {
							got = append(got, "roster")
						}
						if e != nil || f != nil || mask != 0xff || int(count) != len(names) {
							t.Fatalf("%s joined, got profile packet %x want %v", name, packet.Data, names)
						}
						for _, n := range names {
							id, a := r.UUID()
							user, b := r.String()
							prefix, c := r.Read(4) // no properties or chat session, survival, listed
							ping, d := r.VarInt()
							tail, e := r.Read(3) // no display name, default priority, hat
							var hat byte
							if n == mate && name != mate {
								hat = 1
							}
							if a != nil || b != nil || c != nil || d != nil || e != nil || id != server.OfflineUUID(n) || user != n || !slices.Equal(prefix, []byte{0, 0, 0, 1}) || ping < 0 || !slices.Equal(tail, []byte{0, 0, hat}) {
								t.Fatalf("%s expected profile %s in %v, got %x", name, n, names, packet.Data)
							}
						}
						if r.Remaining() != 0 {
							t.Fatalf("trailing profile bytes %x", packet.Data)
						}
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s join order %v, want %v", name, got, want)
				}
				admitted = append(admitted, name)
				return p
			}
			q := join(mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("scoreboard objectives add Boards dummy", "commands.scoreboard.objectives.add.success")
			d.command("scoreboard players set sentinel Boards 81", "commands.scoreboard.players.set.success.single")
			d.command("scoreboard objectives setdisplay sidebar Boards", "commands.scoreboard.objectives.display.set")
			for i, n := range []string{"FirstKeep", "FirstSlow", pilot, "FirstLife", "FirstRest"} {
				if i == 3 {
					d.command("tick unfreeze", "commands.tick.status.running")
				}
				join(n)
			}
		})
	}
}
