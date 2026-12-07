//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNamedBlockLootPlayerBreakParity(t *testing.T) {
	const actor, table = "BlockBreaker", "minecraft:chests/igloo_chest"
	const tool = "minecraft:netherite_axe[enchantments={efficiency:20}]"
	pos := [3]int32{8, -60, 8}
	_, namedSlots := iglooLoot27SlotFixtures()
	cargo := make(map[namedLootStack]int)
	for _, stack := range namedSlots {
		cargo[stack]++
	}
	withChest := maps.Clone(cargo)
	withChest[namedLootStack{"chest", 1}]++
	armed := []int64{-7272307812414862617, -4125032291549151173}
	unpacked := []int64{710913451339265906, -3607530864580689713}
	resource := map[string]any{"source": []int64{605555672021487579, 8885424015030566940}}

	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)},
		func(s *server.Server) {
			s.WorldDir = goWorld
			s.SetOpLevel(actor, 4)
		})
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr, dir string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 6.5 -60 8.5"), "commands.teleport.success.location.single")
			if err := peer.Move(6.5, -60, 8.5, -90, 15, true); err != nil {
				t.Fatal(err)
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, peer, "item replace entity @s weapon.mainhand with "+tool), "commands.item.entity.set.success.single")
			mode := "creative"
			for i, sample := range []struct {
				name, block, mode string
				blockDrops        bool
				drops             map[namedLootStack]int
				resource          bool
			}{
				{"creative-chest", "chest", "creative", true, cargo, false},
				{"survival-chest", "chest", "survival", true, withChest, true},
				{"survival-barrel-rule-off", "barrel", "survival", false, cargo, true},
			} {
				if !t.Run(sample.name, func(t *testing.T) {
					capturePlayCommand(t, peer, "kill @e[type=item]")
					movingBorderReply(t, capturePlayCommand(t, peer, "random reset * -17 false false"), "commands.random.reset.all.success")
					checkRandomDraw(t, peer, table, -39)
					if sample.mode != mode {
						movingBorderReply(t, capturePlayCommand(t, peer, "gamemode "+sample.mode), "commands.gamemode.success.self")
						mode = sample.mode
					}
					movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("gamerule minecraft:block_drops %t", sample.blockDrops)), "commands.gamerule.set")
					movingBorderReply(t, capturePlayCommand(t, peer,
						fmt.Sprintf(`setblock 8 -60 8 minecraft:%s{LootTable:"%s"}`, sample.block, table)), "commands.setblock.success")
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					checkArmedZeroLoot(t, zeroLootBlockEntities(t, leg.dir)[[3]int{8, -60, 8}], "minecraft:"+sample.block, table)
					if drops := savedNamedBlockLootDrops(t, leg.dir); len(drops) != 0 {
						t.Fatalf("drops before break = %v", drops)
					}
					checkRandomSequenceSave(t, leg.dir, map[string]any{table: map[string]any{"source": armed}})
					checkNamedLootBreakAxe(t, leg.dir, actor)
					breakNamedLootBlock(t, peer, pos, int32(i+1))
					movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
					if be := zeroLootBlockEntities(t, leg.dir)[[3]int{8, -60, 8}]; be != nil {
						t.Fatalf("broken container still saved: %#v", be)
					}
					if drops := savedNamedBlockLootDrops(t, leg.dir); !maps.Equal(drops, sample.drops) {
						t.Errorf("saved drops = %v, want %v", drops, sample.drops)
					}
					want := map[string]any{table: map[string]any{"source": unpacked}}
					if sample.resource {
						want["minecraft:blocks/"+sample.block] = resource
					}
					checkRandomSequenceSave(t, leg.dir, want)
					checkRandomDraw(t, peer, table, 68)
					if sample.resource {
						checkRandomDraw(t, peer, "minecraft:blocks/"+sample.block, -39)
					}
				}) {
					return
				}
			}
		})
	}
}

func checkNamedLootBreakAxe(t *testing.T, dir, actor string) {
	t.Helper()
	player := readPlayerSaveNBT(t, dir, actor)
	inventory, _ := player["Inventory"].(nbt.List)
	for _, raw := range inventory.Items {
		entry, _ := raw.(map[string]any)
		components, _ := entry["components"].(map[string]any)
		enchantments, _ := components["minecraft:enchantments"].(map[string]any)
		if player["SelectedItemSlot"] == int32(0) && entry["Slot"] == int8(0) &&
			entry["id"] == "minecraft:netherite_axe" && enchantments["minecraft:efficiency"] == int32(20) {
			return
		}
	}
	t.Fatalf("selected slot does not contain the Efficiency axe: selected=%#v inventory=%#v", player["SelectedItemSlot"], inventory)
}

func breakNamedLootBlock(t *testing.T, peer *conformance.PlayClient, pos [3]int32, sequence int32) {
	t.Helper()
	var action protocol.Buffer
	action.VarInt(0) // Start Destroy Block
	action.Position(pos[0], pos[1], pos[2])
	action.Byte(4) // west
	action.VarInt(sequence)
	sendChatWirePacket(t, peer, server.IDPlayPlayerActionSB, action.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var ack, air bool
	_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayBlockChangedAck:
			seq, err := r.VarInt()
			ack = ack || err == nil && seq == sequence
		case server.IDPlayBlockUpdateCB:
			x, y, z, posErr := r.Position()
			state, stateErr := r.VarInt()
			air = air || posErr == nil && stateErr == nil && [3]int32{x, y, z} == pos && state == int32(world.Air)
		case 0x54: // section_blocks_update
			for _, change := range decodeSectionBlocksUpdate(t, p.Data) {
				air = air || change.pos == pos && change.state == int32(world.Air)
			}
		}
		return ack && air
	})
	if err != nil {
		t.Fatalf("block break %v sequence %d: ack=%t, air=%t, %v", pos, sequence, ack, air, err)
	}
}
