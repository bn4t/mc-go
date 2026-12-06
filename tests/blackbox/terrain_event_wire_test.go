package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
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
	type respawnTrace struct {
		events    int
		levelInfo []string
		dataKept  byte
	}
	type trace struct {
		initial    int
		same       respawnTrace
		cross      respawnTrace
		crossDeath respawnTrace
	}
	read := func(t *testing.T, addr string) trace {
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
		observeRespawn := func(dimension string) respawnTrace {
			t.Helper()
			body := wait(server.IDPlayRespawn).Data
			r := protocol.NewPacketReader(body)
			_, typeErr := r.VarInt()
			gotDim, dimErr := r.String()
			if typeErr != nil || dimErr != nil || gotDim != dimension {
				t.Fatalf("respawn dimension %q, want %q: %v %v", gotDim, dimension, typeErr, dimErr)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			out := respawnTrace{dataKept: body[len(body)-1]}
			var clockUpdates int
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
					out.events++
				}
				if synced && out.events == 0 {
					switch p.ID {
					case server.IDPlayInitializeBorder, server.IDPlayDefaultSpawn:
						out.levelInfo = append(out.levelInfo, fmt.Sprintf("%#x:%x", p.ID, p.Data))
					case server.IDPlayUpdateTime:
						r := protocol.NewPacketReader(p.Data)
						_, ageErr := r.Long()
						clocks, clocksErr := r.VarInt()
						if ageErr != nil || clocksErr != nil || clocks < 0 {
							t.Fatalf("invalid Update Time header %x: %v %v", p.Data, ageErr, clocksErr)
						}
						if clocks > 0 {
							out.levelInfo = append(out.levelInfo, fmt.Sprintf("%#x:%d clocks", p.ID, clocks))
						}
					}
				}
				if p.ID == server.IDPlaySyncPos {
					synced = true
				}
				if synced && p.ID == server.IDPlayUpdateTime {
					clockUpdates++
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayPlayerLoadedSB, nil)
			return out
		}
		capturePlayCommand(t, peer, "spawnpoint @s 8 -60 3 180 0")
		capturePlayCommand(t, peer, "setworldspawn 3 -60 2 17 0")
		capturePlayCommand(t, peer, "worldborder center 9.5 -8.5")
		deathRespawn := func() respawnTrace {
			t.Helper()
			if err := peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			wait(server.IDPlayCombatDeath)
			sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
			return observeRespawn("minecraft:overworld")
		}
		same := deathRespawn()
		if err := peer.Command("execute in minecraft:the_nether run tp @s 0.5 100 0.5"); err != nil {
			t.Fatal(err)
		}
		cross := observeRespawn("minecraft:the_nether")
		return trace{initial, same, cross, deathRespawn()}
	}
	var want, got trace
	t.Run("vanilla", func(t *testing.T) { want = read(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { got = read(t, targets.mcgo) })
	if counts := []int{want.initial, want.same.events, want.cross.events, want.crossDeath.events}; !slices.Equal(counts, []int{1, 1, 1, 1}) {
		t.Errorf("official terrain-start counts on join, death respawn, dimension transfer and cross-dimension respawn %v, want one each", counts)
	}
	if kept := []byte{want.same.dataKept, want.cross.dataKept, want.crossDeath.dataKept}; !slices.Equal(kept, []byte{0, 3, 0}) {
		t.Errorf("official data-kept flags for same-dimension death, transfer and cross-dimension death %x, want 000300", kept)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("level setup and terrain-start events differ\nvanilla: %+v\nmc-go: %+v", want, got)
	}
}
