//go:build blackbox

package blackbox

import (
	"path/filepath"
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCrafterDragCollectWireParity(t *testing.T) {
	const actor = "CrafterDrag"
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
			s.WorldDir = goWorld
			s.SetOpLevel(actor, 4)
		})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr, dir string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")}, {"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			command("tp @s 8.5 -60 10.5", "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			command(`setblock 8 -60 8 minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`, "commands.setblock.success")
			command("item replace entity @s hotbar.0 with minecraft:quartz 5", "commands.item.entity.set.success.single")
			command("item replace entity @s hotbar.1 with minecraft:stick 2", "commands.item.entity.set.success.single")
			command("item replace entity @s hotbar.2 with minecraft:stick 3", "commands.item.entity.set.success.single")
			empty := namedLootStack{}
			planks := namedLootStack{"oak_planks", 2}
			preview := namedLootStack{"stick", 4}
			quartz := namedLootStack{"quartz", 5}
			twoQuartz := namedLootStack{"quartz", 2}
			twoSticks := namedLootStack{"stick", 2}
			threeSticks := namedLootStack{"stick", 3}
			fiveSticks := namedLootStack{"stick", 5}
			v := openCrafterMenuViewer(t, peer, map[int32]namedLootStack{
				0: planks, 3: planks, 36: quartz, 37: twoSticks, 38: threeSticks, 45: preview,
			})
			var disable protocol.Buffer
			disable.VarInt(1)
			disable.VarInt(v.window)
			disable.Bool(false)
			sendChatWirePacket(t, peer, server.IDPlayContainerSlotStateChangedSB, disable.Bytes())
			v.expectSlotState(t, 1, false)

			checkStorage := func(grid, inventory map[int8]namedLootStack) {
				t.Helper()
				command("save-all flush", "commands.save.success")
				record := zeroLootBlockEntities(t, target.dir)[[3]int{8, -60, 8}]
				disabled, ok := record["disabled_slots"].([]int32)
				if record["id"] != "minecraft:crafter" || !ok || !slices.Equal(disabled, []int32{1}) {
					t.Fatalf("saved crafter with input 1 disabled: %#v", record)
				}
				checkSavedLootSlots(t, record["Items"], grid)
				checkNamedLootInventory(t, target.dir, actor, inventory)
			}

			v.click(t, 36, 0, 0, []crafterSlotDelta{{36, empty}}, quartz)
			v.click(t, -999, 0, 5, nil, quartz)
			for _, slot := range []int16{1, 2, 6} {
				v.click(t, slot, 1, 5, nil, quartz)
			}
			v.click(t, -999, 2, 5, []crafterSlotDelta{{2, twoQuartz}, {6, twoQuartz}, {45, empty}}, namedLootStack{"quartz", 1})
			checkStorage(map[int8]namedLootStack{0: planks, 2: twoQuartz, 3: planks, 6: twoQuartz},
				map[int8]namedLootStack{1: twoSticks, 2: threeSticks})

			v.click(t, 36, 0, 6, []crafterSlotDelta{{2, empty}, {6, empty}, {45, preview}}, quartz)
			v.click(t, 36, 0, 0, []crafterSlotDelta{{36, quartz}}, empty)

			v.click(t, 37, 0, 0, []crafterSlotDelta{{37, empty}}, twoSticks)
			v.click(t, 45, 0, 6, []crafterSlotDelta{{38, empty}}, fiveSticks)
			v.click(t, -999, 0, 5, nil, fiveSticks)
			v.click(t, 45, 1, 5, nil, fiveSticks)
			v.click(t, -999, 2, 5, nil, fiveSticks)
			v.click(t, 37, 0, 0, []crafterSlotDelta{{37, fiveSticks}}, empty)
			checkStorage(map[int8]namedLootStack{0: planks, 3: planks}, map[int8]namedLootStack{0: quartz, 1: fiveSticks})
		})
	}
}
