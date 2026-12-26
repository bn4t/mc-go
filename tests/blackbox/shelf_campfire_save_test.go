//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type storageHandoffBlock struct {
	x                  int32
	block, kind, input string
	fields             map[string]any
}

func TestShelfAndFireNativeHandoff(t *testing.T) {
	item := func(slot int8, id string, count int32) nbt.List {
		return nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"Slot": slot, "id": "minecraft:" + id, "count": count}}}
	}
	named := item(2, "paper", 4)
	named.Items[0].(map[string]any)["components"] = map[string]any{"minecraft:custom_name": "Data"}
	cases := []storageHandoffBlock{
		{4, "oak_shelf", "shelf", `{align_items_to_bottom:1b,Items:[{Slot:0b,id:"minecraft:emerald",count:32},{Slot:3b,id:"minecraft:stick",count:2}]}`, map[string]any{"align_items_to_bottom": int8(1), "Items": item(0, "emerald", 32)}},
		{5, "chiseled_bookshelf", "chiseled_bookshelf", `{last_interacted_slot:4,Items:[{Slot:4b,id:"minecraft:book",count:1}]}`, map[string]any{"last_interacted_slot": int32(4), "Items": item(4, "book", 1)}},
		{6, "campfire", "campfire", `{CookingTimes:[I;0,2,0,0],CookingTotalTimes:[I;0,300,0,0],Items:[{Slot:1b,id:"minecraft:beef",count:1}]}`, map[string]any{"CookingTimes": []int32{0, 2, 0, 0}, "CookingTotalTimes": []int32{0, 300, 0, 0}, "Items": item(1, "beef", 1)}},
		{8, "birch_shelf", "shelf", `{align_items_to_bottom:1,Items:[{Slot:1b,id:"minecraft:torch",count:16}]}`, map[string]any{"align_items_to_bottom": int8(1), "Items": item(1, "torch", 16)}},
		{9, "chiseled_bookshelf", "chiseled_bookshelf", `{last_interacted_slot:1b,Items:[{Slot:2b,id:"minecraft:paper",count:4,components:{"minecraft:custom_name":"Data"}}]}`, map[string]any{"last_interacted_slot": int32(1), "Items": named}},
		{10, "soul_campfire", "campfire", `{CookingTimes:[I;-1,7,9,20,23],CookingTotalTimes:[I;300],Items:[{Slot:3b,id:"minecraft:potato",count:3}]}`, map[string]any{"CookingTimes": []int32{-1, 7, 9, 20}, "CookingTotalTimes": []int32{300, 0, 0, 0}, "Items": item(3, "potato", 3)}},
	}
	runStorageNativeHandoff(t, "ColdShelves", "shelves and campfires", cases, 3)
}

func TestPotAndBannerNativeHandoff(t *testing.T) {
	sides := func(first, last string) nbt.List {
		return nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:" + first, "minecraft:brick", "minecraft:brick", "minecraft:" + last}}
	}
	layer := func(pattern, color string) nbt.List {
		return nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"pattern": "minecraft:" + pattern, "color": color}}}
	}
	cases := []storageHandoffBlock{
		{4, "decorated_pot", "decorated_pot", `{sherds:["archer_pottery_sherd"],item:{id:"paper",count:3,components:{"minecraft:custom_name":"Mail"}}}`, map[string]any{"sherds": sides("archer_pottery_sherd", "brick"), "item": map[string]any{"id": "minecraft:paper", "count": int32(3), "components": map[string]any{"minecraft:custom_name": "Mail"}}}},
		{5, "blue_banner", "banner", `{CustomName:"Sea",patterns:[{pattern:"cross",color:"yellow"}]}`, map[string]any{"CustomName": "Sea", "patterns": layer("cross", "yellow")}},
		{6, "decorated_pot", "decorated_pot", `{LootTable:"demo:one",LootTableSeed:-5L,item:{id:"diamond",count:7}}`, map[string]any{"LootTable": "demo:one", "LootTableSeed": int64(-5)}},
		{7, "white_banner", "banner", `{CustomName:{text:"Label",bold:1b},components:{"minecraft:custom_data":{a:3}}}`, map[string]any{"CustomName": map[string]any{"text": "Label", "bold": int8(1)}, "components": map[string]any{"minecraft:custom_data": map[string]any{"a": int32(3)}}}},
		{8, "decorated_pot", "decorated_pot", `{sherds:["angler_pottery_sherd","brick","brick","mourner_pottery_sherd"],item:{id:"torch",count:7}}`, map[string]any{"sherds": sides("angler_pottery_sherd", "mourner_pottery_sherd"), "item": map[string]any{"id": "minecraft:torch", "count": int32(7)}}},
		{9, "red_banner", "banner", `{CustomName:"Air",patterns:[{pattern:"circle",color:"white"}]}`, map[string]any{"CustomName": "Air", "patterns": layer("circle", "white")}},
		{10, "decorated_pot", "decorated_pot", `{LootTable:"demo:two",LootTableSeed:32L,components:{"minecraft:custom_name":"Sealed"}}`, map[string]any{"LootTable": "demo:two", "LootTableSeed": int64(32), "components": map[string]any{"minecraft:custom_name": "Sealed"}}},
		{11, "purple_banner", "banner", `{patterns:[{pattern:"bad",color:"red"},{pattern:"flower",color:"orange"}]}`, map[string]any{"patterns": layer("flower", "orange")}},
	}
	runStorageNativeHandoff(t, "ColdPot", "pots and banners", cases, 4)
}

// One copy travels in each direction. The second set of positions is
// written only by the official server, so the return trip cannot pass
// by reopening the first save.
func runStorageNativeHandoff(t *testing.T, actor, label string, cases []storageHandoffBlock, firstCount int) {
	t.Helper()
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	for _, tc := range cases {
		if tc.fields["components"] == nil {
			tc.fields["components"] = map[string]any{}
		}
	}
	checkSave := func(root string, rows []storageHandoffBlock) {
		t.Helper()
		chunk := readSavedChunk(t, filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region"), 0, 0, -64, 384)
		entries, ok := chunk.raw["block_entities"].(nbt.List)
		if !ok || entries.Elem != nbt.TagCompound {
			t.Fatal("missing block entities")
		}
		for _, tc := range rows {
			block := chunk.blocks[(162+64)*256+7*16+tc.x]
			if !strings.HasPrefix(block, tc.block+"[") {
				t.Fatalf("saved block at %d is %s", tc.x, block)
			}
			found := 0
			for _, entry := range entries.Items {
				native := entry.(map[string]any)
				if native["x"] != tc.x || native["y"] != int32(162) || native["z"] != int32(7) {
					continue
				}
				found++
				payload := map[string]any{}
				for k, v := range native {
					switch k {
					case "x", "y", "z", "id", "keepPacked":
					default:
						payload[k] = v
					}
				}
				if native["id"] != "minecraft:"+tc.kind || !reflect.DeepEqual(payload, tc.fields) {
					t.Fatalf("%s saved %#v, expected %#v", tc.block, native, tc.fields)
				}
			}
			if found != 1 {
				t.Fatalf("%s at %d got %d records", tc.block, tc.x, found)
			}
		}
	}
	live := func(c *conformance.PlayClient, existing, total int) {
		t.Helper()
		d := &movingBorderDriver{t: t, ctx: ctx, client: c}
		p := &entityReachProbe{movingBorderDriver: d}
		if existing == 0 {
			movingBorderReply(t, d.command("fill 3 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
		}
		placeNoteUsePlayer(t, ctx, c, [3]float64{7.5, 162, 9.5})
		for i, tc := range cases[:total] {
			where := fmt.Sprintf("%d 162 7", tc.x)
			if i >= existing {
				movingBorderReply(t, d.command("setblock "+where+" "+tc.block+tc.input+" strict"), "commands.setblock.success")
			}
			noteUseCondition(t, d, "if block "+where+" "+tc.block)
			if got := editorBlockTag(p, [3]int32{tc.x, 162, 7}, nil); !reflect.DeepEqual(got, tc.fields) {
				t.Fatalf("%s at %s live %#v, expected %#v", tc.block, where, got, tc.fields)
			}
		}
	}
	startGo := func(root string) (*server.Server, *conformance.PlayClient) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback unavailable")
		}
		var core *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			core = s
			s.WorldDir = root
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actor, 4)
			s.SetFrozen(true)
		})
		return core, compactSaveOpen(t, ctx, addr, 776, actor)
	}
	first := filepath.Join(t.TempDir(), "world")
	core, client := startGo(first)
	live(client, 0, firstCount)
	if err := core.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSave(first, cases[:firstCount])
	nativeDir := t.TempDir()
	javaWorld := filepath.Join(nativeDir, "world")
	copyVerifiedNormalColdWorld(t, first, javaWorld, "Go to vanilla "+label)
	checkSave(javaWorld, cases[:firstCount])
	_ = client.Close()
	core.Stop()

	port, ok := freePort()
	if !ok {
		t.Fatal("loopback unavailable")
	}
	files := map[string]string{
		"ops.json":                            opsJSONFor(actor),
		"world/datapacks/shelves/pack.mcmeta": `{"pack":{"description":"freeze storage handoff","min_format":107,"max_format":107}}`,
		"world/datapacks/shelves/data/minecraft/tags/function/load.json": `{"values":["shelves:load"]}`,
		"world/datapacks/shelves/data/shelves/function/load.mcfunction":  "tick freeze\n",
	}
	addr, say, wait := vanillaConsole(t, jar, port, map[string]string{"view-distance": "2", "simulation-distance": "2", "function-permission-level": "4"}, files, nativeDir)
	javaClient := compactSaveOpen(t, ctx, addr, 776, actor)
	live(javaClient, firstCount, len(cases))
	driver := movingBorderDriver{t: t, ctx: ctx, client: javaClient}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	checkSave(javaWorld, cases)
	back := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, javaWorld, back, "Vanilla to Go "+label)
	checkSave(back, cases)
	_ = javaClient.Close()
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla exit %d %s", code, vanillaLogTailText(nativeDir))
	}
	_, reloaded := startGo(back)
	defer reloaded.Close()
	live(reloaded, len(cases), len(cases))
}
