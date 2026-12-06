package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTerrainStartGameEventWireParity(t *testing.T) {
	const name = "TerrainEvent"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	read := func(t *testing.T, addr string) []int {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		defer peer.Close()
		wait := func(id int32) conformance.Packet {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id || p.ID == server.IDPlayDisconnect })
			if err != nil || p.ID != id {
				t.Fatalf("waiting for %#x, got %#x: %v", id, p.ID, err)
			}
			return p
		}
		isTerrainEvent := func(p conformance.Packet) bool {
			if p.ID != server.IDPlayGameEvent || len(p.Data) == 0 || p.Data[0] != 13 {
				return false
			}
			if !bytes.Equal(p.Data, []byte{13, 0, 0, 0, 0}) {
				t.Errorf("Start Waiting for Level Chunks body %x", p.Data)
			}
			return true
		}
		var initial int
		for _, p := range peer.InitialPackets() {
			if isTerrainEvent(p) {
				initial++
			}
		}
		if initial != 1 {
			t.Errorf("fresh join sent %d terrain-start packets, want 1", initial)
		}
		observeRespawn := func(dimension string) int {
			t.Helper()
			r := protocol.NewPacketReader(wait(server.IDPlayRespawn).Data)
			_, typeErr := r.VarInt()
			gotDim, dimErr := r.String()
			if typeErr != nil || dimErr != nil || gotDim != dimension {
				t.Fatalf("respawn dimension %q, want %q: %v %v", gotDim, dimension, typeErr, dimErr)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var events, clockUpdates int
			var synced bool
			for clockUpdates < 2 {
				p, err := peer.ReadPacket(ctx)
				if err != nil || p.ID == server.IDPlayDisconnect {
					t.Fatalf("lost the stream after Respawn to %s: packet %#x, %v", dimension, p.ID, err)
				}
				if isTerrainEvent(p) {
					if !synced {
						t.Error("received the terrain-start event before the respawn position sync")
					}
					events++
				}
				if p.ID == server.IDPlaySyncPos {
					synced = true
				}
				if synced && p.ID == server.IDPlayUpdateTime {
					clockUpdates++
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			return events
		}
		capturePlayCommand(t, peer, "spawnpoint @s 8 -60 3 180 0")
		if err := peer.Command("kill @s"); err != nil {
			t.Fatal(err)
		}
		wait(server.IDPlayCombatDeath)
		sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
		same := observeRespawn("minecraft:overworld")
		if err := peer.Command("execute in minecraft:the_nether run tp @s 0.5 100 0.5"); err != nil {
			t.Fatal(err)
		}
		cross := observeRespawn("minecraft:the_nether")
		return []int{initial, same, cross}
	}
	var want, got []int
	t.Run("vanilla", func(t *testing.T) { want = read(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { got = read(t, targets.mcgo) })
	if !slices.Equal(want, []int{1, 1, 1}) {
		t.Errorf("official terrain-start counts on join, death respawn and dimension transfer %v, want one each", want)
	}
	if !slices.Equal(want, got) {
		t.Errorf("terrain-start counts on join, death respawn and dimension transfer: vanilla %v, mc-go %v", want, got)
	}
}
