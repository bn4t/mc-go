package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEndCreditsGameEventWireParity(t *testing.T) {
	const name = "EndCreditsWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative @s")
			capturePlayCommand(t, peer, "spawnpoint @s 8 -60 3 0 0")
			capturePlayCommand(t, peer, "execute in minecraft:the_end run forceload add 8 8")
			placed := false
			deadline := time.Now().Add(10 * time.Second)
			for !placed && time.Now().Before(deadline) {
				for _, p := range capturePlayCommand(t, peer, "execute in minecraft:the_end run setblock 8 100 8 minecraft:obsidian") {
					if p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.setblock.success" {
						placed = true
						break
					}
				}
				if !placed {
					time.Sleep(100 * time.Millisecond)
				}
			}
			if !placed {
				t.Fatal("no support block placement receipt in the End")
			}
			if err := peer.Command("execute in minecraft:the_end run tp @s 8.5 101 8.5 0 0"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			assertRespawn := func(dimension string, kept byte) {
				t.Helper()
				p := waitReconfigurationPacket(t, ctx, peer, server.IDPlayRespawn)
				r := protocol.NewPacketReader(p.Data)
				_, typeErr := r.VarInt()
				got, err := r.String()
				if typeErr != nil || err != nil || got != dimension || p.Data[len(p.Data)-1] != kept {
					t.Fatalf("Respawn to %s with flags %#x: got %x, %v %v", dimension, kept, p.Data, typeErr, err)
				}
			}
			assertRespawn("minecraft:the_end", 3)
			waitReconfigurationPosition(t, ctx, peer, [3]float64{8.5, 101, 8.5}, 0, 0)
			waitReconfigurationPacket(t, ctx, peer, server.IDPlayChunkData)
			waitReconfigurationPacket(t, ctx, peer, server.IDPlayChunkBatchDone)
			sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			if err := peer.Command("setblock 8 101 8 minecraft:end_portal"); err != nil {
				t.Fatal(err)
			}
			credits, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayRespawn || p.ID == server.IDPlayDisconnect ||
					p.ID == server.IDPlayGameEvent && len(p.Data) != 0 && p.Data[0] == 4
			})
			if err != nil || credits.ID != server.IDPlayGameEvent || !bytes.Equal(credits.Data, []byte{4, 0, 0, 0, 0}) {
				t.Fatalf("Win Game event: got %#x %x, %v", credits.ID, credits.Data, err)
			}
			sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
			assertRespawn("minecraft:overworld", 1)
			waitReconfigurationPacket(t, ctx, peer, server.IDPlaySyncPos)
		})
	}
}
