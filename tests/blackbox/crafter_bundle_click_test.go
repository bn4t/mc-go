//go:build blackbox

package blackbox

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCrafterBundleClickParity(t *testing.T) {
	const actor = "CrafterBundle"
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
			const crafter = `minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`
			const bundle = `minecraft:bundle[bundle_contents=[{id:"minecraft:quartz",count:3}]]`
			d := newClickDriverOn(t, target.addr, actor, crafter, 7, [][2]string{{"hotbar.0", bundle}}, nil)
			quartz := server.ItemStack{ID: world.ItemIDs["quartz"], Count: 3}
			emeralds := server.ItemStack{ID: world.ItemIDs["emerald"], Count: 2}
			sticks := server.ItemStack{ID: world.ItemIDs["stick"], Count: 4}
			plainBundle := server.ItemStack{ID: world.ItemIDs["bundle"], Count: 1}
			bundleKey := func(items ...server.ItemStack) string {
				t.Helper()
				raw, err := json.Marshal(items)
				if err != nil {
					t.Fatal(err)
				}
				stack := plainBundle
				stack.Bundle = string(raw)
				return stackKey(stack)
			}

			check := func(tag string, cursor, hotbar, input, preview string) {
				t.Helper()
				d.awaitSnapshot(tag, func(s clickSnap) bool {
					return s.carried == cursor && s.menu[36] == hotbar && s.menu[1] == "-" &&
						s.menu[2] == input && s.menu[45] == preview
				})
			}
			empty, quartzKey, preview := "-", stackKey(quartz), stackKey(sticks)
			full, plain := bundleKey(quartz), stackKey(plainBundle)
			check("initial", empty, full, empty, preview)
			var disable protocol.Buffer
			disable.VarInt(1)
			disable.VarInt(d.win)
			disable.Bool(false)
			if err := d.pw.WritePacket(server.IDPlayContainerSlotStateChangedSB, disable.Bytes()); err != nil {
				t.Fatal(err)
			}
			d.awaitSnapshot("input 1 disabled", func(clickSnap) bool { return d.props[1] == 1 })

			d.click("pick up bundle", 36, 0, 0, false, false)
			check("bundle on cursor", full, empty, empty, preview)
			d.click("try to absorb preview", 45, 0, 0, false, false)
			check("preview refuses absorption", full, empty, empty, preview)
			d.click("try to unpack into disabled input", 1, 1, 0, false, false)
			check("disabled input stays empty", full, empty, empty, preview)
			d.click("unpack into enabled input", 2, 1, 0, false, false)
			check("quartz unpacked", plain, empty, quartzKey, empty)
			d.click("absorb input", 2, 0, 0, false, false)
			check("quartz absorbed", full, empty, empty, preview)
			d.click("put bundle in input", 2, 0, 0, false, false)
			check("bundle in the grid", empty, empty, full, empty)
			d.click("extract from bundle in input", 2, 1, 0, false, false)
			check("quartz on cursor", quartzKey, empty, plain, empty)
			d.click("put quartz back in bundle", 2, 0, 0, false, false)
			check("refilled bundle in grid", empty, empty, full, empty)
			d.click("return bundle to hotbar", 2, 0, 2, false, false)
			check("bundle restored to hotbar", empty, full, empty, preview)

			const twoEntries = `minecraft:bundle[bundle_contents=[{id:"minecraft:quartz",count:3},{id:"minecraft:emerald",count:2}]]`
			sendCommand(t, d.pw, fmt.Sprintf("item replace block %d -61 0 container.2 with %s", d.stationX, twoEntries))
			check("two-entry bundle in input", empty, full, bundleKey(quartz, emeralds), empty)
			selectEntry := func(index int32) {
				t.Helper()
				var selectItem protocol.Buffer
				selectItem.VarInt(2)
				selectItem.VarInt(index)
				if err := d.pw.WritePacket(server.IDPlayBundleItemSelectedSB, selectItem.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			emeraldKey := stackKey(emeralds)
			refilled := bundleKey(emeralds, quartz)
			extractEmeralds := func(tag string) {
				t.Helper()
				d.click(tag, 2, 1, 0, false, false)
				check(tag, emeraldKey, full, bundleKey(quartz), empty)
				d.click("put emeralds back", 2, 0, 0, false, false)
				check("emeralds first after refill", empty, full, refilled, empty)
			}
			selectEntry(1)
			extractEmeralds("extract selected second entry")
			selectEntry(1)
			selectEntry(1)
			extractEmeralds("repeat selection restores default entry")
			selectEntry(1)
			selectEntry(99)
			extractEmeralds("invalid selection restores default entry")
			selectEntry(1)
			d.click("return selected bundle to second hotbar slot", 2, 1, 2, false, false)
			check("grid cleared after selection controls", empty, full, empty, preview)
			d.awaitSnapshot("second bundle restored", func(s clickSnap) bool { return s.menu[37] == refilled })

			sendCommand(t, d.pw, "save-all flush")
			if !digSentinel(t, d.pw, d.sink, "CRAFTER_BUNDLE_SAVED", 15*time.Second) {
				t.Fatal("missing save barrier")
			}
			regions := filepath.Join(world.DimensionDir(target.dir, "minecraft:overworld"), "region")
			chunk := readSavedChunk(t, regions, d.stationX/16, 0, -64, 384)
			record := savedBlockEntities(chunk.raw)[[3]int{int(d.stationX), -61, 0}]
			disabled, ok := record["disabled_slots"].([]int32)
			if record["id"] != "minecraft:crafter" || !ok || !reflect.DeepEqual(disabled, []int32{1}) {
				t.Fatalf("saved crafter with input 1 disabled: %#v", record)
			}
			checkSavedLootSlots(t, record["Items"], map[int8]namedLootStack{0: {"oak_planks", 2}, 3: {"oak_planks", 2}})
			wantInventory := nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"Slot": int8(0), "id": "minecraft:bundle", "count": int32(1),
					"components": map[string]any{"minecraft:bundle_contents": nbt.List{Elem: nbt.TagCompound, Items: []any{
						map[string]any{"id": "minecraft:quartz", "count": int32(3)},
					}}}},
				map[string]any{"Slot": int8(1), "id": "minecraft:bundle", "count": int32(1),
					"components": map[string]any{"minecraft:bundle_contents": nbt.List{Elem: nbt.TagCompound, Items: []any{
						map[string]any{"id": "minecraft:emerald", "count": int32(2)},
						map[string]any{"id": "minecraft:quartz", "count": int32(3)},
					}}}},
			}}
			if got := readPlayerSaveNBT(t, target.dir, actor)["Inventory"]; !reflect.DeepEqual(got, wantInventory) {
				t.Fatalf("saved player inventory = %#v, want %#v", got, wantInventory)
			}
		})
	}
}
