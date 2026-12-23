//go:build blackbox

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
	"mc-go/internal/world"
)

// A dimension change replaces the client's inventory view. Holding the
// same items on the server cannot by itself populate the new hotbar.
func TestDimensionInventoryParity(t *testing.T) {
	const name = "InvTravel"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "survival"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GameMode = server.GameModeSurvival
			s.SetOpLevel(name, 4)
		})
	defer targets.cleanup()
	emerald, _ := world.ItemID("emerald_block")
	diamond, _ := world.ItemID("diamond")
	slots := map[int]server.ItemStack{36: {ID: emerald, Count: 3}, 37: {ID: diamond, Count: 7}}
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
			defer cancel()
			peer := compactSaveOpen(t, ctx, host.addr, 776, name)
			for i, cmd := range []string{
				"item replace entity @s hotbar.0 with minecraft:emerald_block 3",
				"item replace entity @s hotbar.1 with minecraft:diamond 7",
			} {
				packets := capturePlayCommand(t, peer, cmd, server.IDPlayContainerSlot)
				movingBorderReply(t, packets, "commands.item.entity.set.success.single")
				var inventory [46]server.ItemStack
				for _, p := range packets {
					readGiveInventory(t, p, &inventory)
				}
				if got, want := inventory[36+i], slots[36+i]; got.ID != want.ID || got.Count != want.Count {
					t.Fatalf("%s slot %+v, want %+v", cmd, got, want)
				}
			}
			if err := peer.SendPacket(server.IDPlayHeldChangeSB, []byte{0, 1}); err != nil {
				t.Fatal(err)
			}
			if _, tag := queryPlayerMotionTag(t, ctx, peer, &coldMotionClock{}, 701); tag["SelectedItemSlot"] != int32(1) {
				t.Fatalf("selected slot before travel %v", tag["SelectedItemSlot"])
			}
			ids := []int32{
				server.IDPlayRespawn, server.IDPlaySyncPos, server.IDPlayTickingStep,
				server.IDPlayContainerContent, server.IDPlaySetHeldItemCB, server.IDPlaySetHealth,
				server.IDPlayChunkBatchStart, server.IDPlayChunkBatchDone,
			}
			travel := func(cmd, dim string, state int32) {
				t.Helper()
				packets := capturePlayCommand(t, peer, cmd, ids...)
				movingBorderReply(t, packets, "commands.teleport.success.location.single")
				var order []int32
				inspect := func(p conformance.Packet) bool {
					// The same-dimension control stays within one column. A
					// previous batch can still be draining on this connection.
					if dim == "" && (p.ID == server.IDPlayChunkBatchStart || p.ID == server.IDPlayChunkBatchDone) {
						return false
					}
					if !slices.Contains(ids, p.ID) {
						return false
					}
					if len(order) == 0 && p.ID != server.IDPlayRespawn && p.ID != server.IDPlaySyncPos {
						return false
					}
					order = append(order, p.ID)
					switch p.ID {
					case server.IDPlayRespawn:
						if r := decodeRespawnBlackbox(t, cmd, p.Data); r.dim != dim || r.dataKept != 3 {
							t.Fatalf("%s Respawn %+v", cmd, r)
						}
					case server.IDPlayContainerContent:
						checkTravelInventory(t, p.Data, state, slots)
					case server.IDPlaySetHeldItemCB:
						if !bytes.Equal(p.Data, []byte{1}) {
							t.Fatalf("%s selected slot %x, want 1", cmd, p.Data)
						}
					}
					return p.ID == server.IDPlayChunkBatchDone
				}
				done := false
				for _, p := range packets {
					if inspect(p) {
						done = true
						break
					}
				}
				want := ids
				if dim == "" {
					want = []int32{server.IDPlaySyncPos}
				} else if !done {
					if _, err := peer.WaitPacket(ctx, inspect); err != nil {
						t.Fatal(err)
					}
				}
				if !slices.Equal(order, want) {
					t.Fatalf("%s arrival packets %x, want %x", cmd, order, want)
				}
				if dim != "" {
					if err := peer.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			const nether = "execute in minecraft:the_nether run tp @s 8.5 159 8.5 0 45"
			travel(nether, "minecraft:the_nether", 4)
			travel("execute in minecraft:overworld run tp @s 0.5 -60 0.5 0 0", "minecraft:overworld", 5)
			travel("tp @s 1.5 -60 0.5 0 0", "", 0)
			travel(nether, "minecraft:the_nether", 6)
		})
	}
}

func checkTravelInventory(t *testing.T, data []byte, state int32, slots map[int]server.ItemStack) {
	t.Helper()
	r := protocol.NewPacketReader(data)
	for _, want := range []int32{0, state, 46} {
		if got, err := r.VarInt(); err != nil || got != want {
			t.Fatalf("inventory header got %d, want %d: %v (%x)", got, want, err, data)
		}
	}
	for i := 0; i <= 46; i++ {
		got, err := readSlotBB(r)
		want := slots[i]
		if err != nil || got.ID != want.ID || got.Count != want.Count {
			t.Fatalf("slot or cursor %d: got %+v want %+v: %v", i, got, want, err)
		}
	}
	if r.Remaining() != 0 {
		t.Fatalf("%d extra inventory bytes", r.Remaining())
	}
}
