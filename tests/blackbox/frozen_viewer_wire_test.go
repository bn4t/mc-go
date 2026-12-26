//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestFrozenViewerTeleportParity(t *testing.T) {
	const actor = "RangeTester"
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, actor)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("difficulty normal", "")
			d.command("scoreboard objectives add seen minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.waitForPlayerClock("seen")
			if err := q.Move(9.5, -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			d.waitPlayerFrames("seen", 4)
			d.extra = []int32{server.IDPlaySyncPos}
			var events []string
			var cow int32
			var uuid [16]byte
			d.observe = func(f conformance.Packet) {
				switch f.ID {
				case server.IDPlaySpawnEntity:
					a, ok := fwDecodeSpawn(fwPkt{id: f.ID, data: f.Data})
					if !ok {
						t.Fatal("bad spawn")
					}
					if name, _ := server.EntityTypeName(a.typ); name == "cow" {
						events = append(events, "spawn")
						r := protocol.NewPacketReader(f.Data)
						_, _ = r.VarInt()
						u, err := r.UUID()
						if err != nil || u == ([16]byte{}) || a.eid <= 0 || a.x != 8.5 || a.y != -60 || a.z != 8.5 || cow != 0 && (cow != a.eid || u != uuid) {
							t.Fatalf("unexpected pairing %d/%x at %g %g %g, prior %d/%x", a.eid, u, a.x, a.y, a.z, cow, uuid)
						}
						cow, uuid = a.eid, u
					}
				case server.IDPlayRemoveEntity:
					r := protocol.NewPacketReader(f.Data)
					n, err := r.VarInt()
					if err != nil || n <= 0 || int(n) > r.Remaining() {
						t.Fatal("bad removal")
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == cow {
							events = append(events, "remove")
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing removal data")
					}
				case server.IDPlaySyncPos:
					events = append(events, "sync")
				case server.IDPlaySystemChatCB:
					if key := chatKey(f.Data); key == "commands.teleport.success.location.single" || key == "commands.summon.success" {
						events = append(events, "reply")
					}
				}
			}
			d.command("summon cow 8.5 -60 8.5 {NoAI:1b,Silent:1b}", "commands.summon.success")
			d.waitPlayerFrames("seen", 4)
			if cow == 0 || strings.Join(events, " ") != "spawn reply" {
				t.Fatalf("initial cow %d %v", cow, events)
			}
			// At three chunks the boundary is 48 blocks. A teleport inside
			// the same section can cross that radius silently. An accepted
			// movement packet reevaluates even at the same position.
			for i, tc := range []struct {
				move bool
				x, z float64
				want string
			}{
				{false, 56.5, 8.5, "sync reply"},
				{false, 56.501, 8.5, "sync reply"},
				{false, 56.5, 8.5, "sync reply"},
				{false, 9.5, 8.5, "sync reply"},
				{false, 56.501, 8.5, "sync reply remove"},
				{false, 56.5, 8.5, "sync reply"},
				{true, 56.5, 8.5, "spawn"},
				{true, 56.51, 8.5, "remove"},
				{false, 55.5, 8.5, "sync reply"},
				{false, 9.5, 8.5, "sync reply spawn"},
				{false, -39.51, 8.5, "sync reply remove"},
				{false, -39.5, 8.5, "sync reply"},
				{true, -39.5, 8.5, "spawn"},
				{false, 9.5, 8.5, "sync reply"},
				{false, 56.5, 8.501, "sync reply remove"},
				{false, 56.499, 8.5, "sync reply"},
				{false, 8.5, 56.5, "sync reply spawn"},
				{false, 8.5, 56.501, "sync reply"},
				{false, 8.5, 8.5, "sync reply"},
				{false, 8.5, 56.501, "sync reply remove"},
				{false, 8.5, 8.5, "sync reply spawn"},
			} {
				events = nil
				if tc.move {
					if err := q.Move(tc.x, -60, tc.z, 0, 0, true); err != nil {
						t.Fatal(err)
					}
				} else {
					d.command(fmt.Sprintf("tp @s %g -60 %g", tc.x, tc.z), "commands.teleport.success.location.single")
				}
				d.waitPlayerFrames("seen", 4)
				requestEntityDataBB(t, q, int32(100+i), q.EntityID)
				pos := entityVectorBB(t, readEntityDataBB(t, ctx, q, int32(100+i), d.observe), "Pos")
				if got := strings.Join(events, " "); got != tc.want || pos != ([3]float64{tc.x, -60, tc.z}) {
					t.Fatalf("case %d at %v, got %q, want %g -60 %g and %q", i, pos, got, tc.x, tc.z, tc.want)
				}
			}
		})
	}
}
