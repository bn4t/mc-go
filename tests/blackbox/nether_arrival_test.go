//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// The client requests 64 columns per batch. After a dimension change the
// resident loading area of each forced ticket arrives on the first player
// frame. A second ticket expands the area without duplicating the overlap.
func TestForcedNetherArrivalParity(t *testing.T) {
	const name = "NetherArrival"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3", "gamemode": "survival"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 3, 3
			s.GameMode = server.GameModeSurvival
			s.SetOpLevel(name, 4)
		})
	defer targets.cleanup()
	shape := liveWindowShape(t, 776)
	shape.Sections = 16
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
			defer cancel()
			peer := compactSaveOpen(t, ctx, host.addr, 776, name)
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			command("scoreboard objectives add arrival minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			command("scoreboard objectives setdisplay sidebar arrival", "commands.scoreboard.objectives.display.set")
			wait := func(id int32) {
				t.Helper()
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id }); err != nil {
					t.Fatal(err)
				}
			}
			const inNether = "execute in minecraft:the_nether run "
			for ticket := 0; ticket < 2; ticket++ {
				if ticket > 0 {
					if err := peer.Command("execute in minecraft:overworld run tp @s 0.5 -60 0.5 0 0"); err != nil {
						t.Fatal(err)
					}
					wait(server.IDPlayRespawn)
					wait(server.IDPlayChunkBatchDone)
					if err := peer.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
						t.Fatal(err)
					}
				}
				command(fmt.Sprintf("%sforceload add %d 0", inNether, 16*ticket), "commands.forceload.added.single")
				// There is one player and one displayed play_time objective.
				// Allow ticket generation to settle before editing the platform.
				for range 70 {
					wait(server.IDPlayUpdateScore)
				}
				command(fmt.Sprintf("%sfill %d 158 0 %d 158 15 minecraft:gold_block", inNether, 16*ticket, 16*ticket+15), "commands.fill.success")
				wait(server.IDPlayUpdateScore)
				if err := peer.Command(inNether + "tp @s 8.5 159 8.5 0 45"); err != nil {
					t.Fatal(err)
				}
				wait(server.IDPlayRespawn)
				var batch liveWindowTrace
				frames, syncs := 0, 0
				for batch.batches == 0 {
					p, err := peer.ReadPacket(ctx)
					if err != nil {
						t.Fatal(err)
					}
					switch p.ID {
					case server.IDPlaySyncPos:
						syncs++
					case server.IDPlayUpdateScore:
						frames++
					case server.IDPlayChunkBatchStart, server.IDPlayChunkData, server.IDPlayChunkBatchDone, server.IDPlayDisconnect:
						if err := batch.apply(peer, shape, p); err != nil {
							t.Fatal(err)
						}
					}
				}
				if syncs != 1 || frames != 1 || batch.count != 3*(3+ticket) {
					t.Fatalf("%d tickets: syncs=%d frames=%d columns=%d", ticket+1, syncs, frames, batch.count)
				}
				for x := -1; x <= ticket+1; x++ {
					for z := -1; z <= 1; z++ {
						raw, ok := batch.loaded[[2]int32{int32(x), int32(z)}]
						if !ok {
							t.Fatalf("first batch omitted (%d,%d)", x, z)
						}
						if z == 0 && x >= 0 && x <= ticket {
							column, err := conformance.DecodeChunk(776, raw, shape)
							if err != nil {
								t.Fatal(err)
							}
							if got := column.Blocks[158*256+8*16+8]; got != int32(world.BlockStateMust("gold_block")) {
								t.Fatalf("platform in column %d has state %d", x, got)
							}
						}
					}
				}
				t.Logf("forced tickets=%d, %d columns on player frame %d", ticket+1, batch.count, frames)
				if err := peer.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
