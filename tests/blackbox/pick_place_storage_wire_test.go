//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
)

func TestPickPlaceStorageParity(t *testing.T) {
	inputs := []string{
		`barrel{CustomName:"Holder0",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`chest{CustomName:"Holder1",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`trapped_chest{CustomName:"Holder2",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`copper_chest{CustomName:"Holder3",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`shulker_box{CustomName:"Holder5",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`furnace{CustomName:"Holder7",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`blast_furnace{CustomName:"Holder8",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`smoker{CustomName:"Holder9",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`dropper{CustomName:"Holder10",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`dispenser{CustomName:"Holder11",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`brewing_stand{CustomName:"Holder12",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`hopper{CustomName:"Holder13",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`crafter{CustomName:"Holder14",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`hopper{CustomName:"Box"}`,
		`furnace{BurnTime:5s,cooking_time_spent:4s,cooking_total_time:40s,lit_time_remaining:5s,lit_total_time:11s}`,
		`hopper{TransferCooldown:12}`,
		`crafter{disabled_slots:[I;1,4]}`,
		`chest{CustomName:{text:"Name",color:"aqua"},Items:[{Slot:23b,id:"minecraft:iron_ingot",count:3}]}`,
		`beacon{CustomName:"North",primary_effect:"minecraft:speed"}`,
		`comparator{OutputSignal:9}`,
		`chest{CustomName:"Rare",LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:0L}`,
		`barrel{LootTable:"minecraft:chests/abandoned_mineshaft",LootTableSeed:-7L,CustomName:"Hut"}`,
		`shulker_box{CustomName:"Pack",LootTable:"demo:trial"}`,
		`copper_chest{CustomName:"C",LootTable:"demo:chest",LootTableSeed:50000L}`,
		`crafter{disabled_slots:[I;1,4],CustomName:"C",LootTable:"demo:trial",LootTableSeed:2L}`,
		`trapped_chest{lock:{items:"minecraft:stone"},CustomName:"T",Items:[{Slot:2b,id:"minecraft:emerald",count:17}]}`,
		`barrel{lock:{items:"minecraft:stone"},CustomName:"B",LootTable:"demo:trial",LootTableSeed:8L}`,
		`barrel{lock:{items:"minecraft:stone",components:{"minecraft:custom_name":"K"}}}`,
		`beacon{lock:{items:"minecraft:stick"},CustomName:"Signal"}`,
		`barrel{lock:{items:["minecraft:stone","minecraft:dirt"],count:2}}`,
		`dispenser{Items:[{Slot:8b,id:"minecraft:diamond_sword",count:1,components:{"minecraft:custom_name":"Blaze","minecraft:damage":42}}]}`,
		`shulker_box{Items:[{Slot:26b,id:"minecraft:gold_ingot",count:14}]}`,
		`chest{Items:[{Slot:26b,id:"minecraft:emerald",count:3}]}`,
		`furnace{CustomName:"Cook",lit_total_time:50s,cooking_total_time:200s,cooking_time_spent:5s,lit_time_remaining:30s,RecipesUsed:{"minecraft:iron_ingot":3}}`,
		`brewing_stand{CustomName:"Mix",Fuel:8b,BrewTime:19s}`,
		`crafter{disabled_slots:[I;1,4,7],triggered:1,crafting_ticks_remaining:3,Items:[{Slot:8b,id:"minecraft:iron_ingot",count:2}]}`,
		`barrel{CustomName:"Shape",Items:[{Slot:0b,id:"minecraft:shulker_box",count:1,components:{"minecraft:container":[{slot:1,item:{id:"minecraft:stone",count:3}}]}}]}`,
		`red_shulker_box{lock:{items:"minecraft:stone"},Items:[{Slot:4b,id:"minecraft:stick",count:2}]}`,
	}
	runPickedPlacements(t, "PickPlace", inputs, "e6f852e0515b50b4de1f756ef0e6074aa18f32dcbd558d2107f7fa1f180caf3f")
}

// Place the actual picked stack with the source removed. Compare the
// complete live records before reducing empty Items lists for the digest.
func runPickedPlacements(t *testing.T, player string, inputs []string, digest string) {
	runEntityReach(t, player, func(m *entityReachProbe) {
		t := m.t
		p := blockPickProbe{entityReachProbe: m, state: 1}
		h := sha256.New()
		m.command("setblock 1 -61 0 stone strict")
		noteUseCondition(t, m.movingBorderDriver, "if block 1 -61 0 stone")
		for i, input := range inputs {
			m.command("setblock 1 -60 0 air strict")
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 air")
			p.prepare("stone")
			if err := m.client.Command("setblock 2 -60 0 " + input + " strict"); err != nil {
				t.Fatal(err)
			}
			block, _, _ := strings.Cut(input, "{")
			kind, _, _ := strings.Cut(block, "[")
			noteUseCondition(t, m.movingBorderDriver, "if block 2 -60 0 "+block)
			source := editorBlockTag(m, [3]int32{2, -60, 0}, nil)
			if source == nil {
				t.Fatalf("no source block entity for %s", input)
			}
			item, body, fields := p.pickPrepared(input, 255)
			if item == "air" {
				t.Fatalf("no picked item for %s", input)
			}
			m.command("setblock 2 -60 0 stone strict")
			noteUseCondition(t, m.movingBorderDriver, "if block 2 -60 0 stone")
			sendHeldNoteHeadUse(t, m.ctx, m.client, [3]int32{1, -61, 0}, 1, [3]float32{.5, 1, .5}, int32(i+1), func(conformance.Packet) {})
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 "+kind)
			placed := editorBlockTag(m, [3]int32{1, -60, 0}, nil)
			if !reflect.DeepEqual(source, placed) {
				t.Errorf("%s placed %#v, source %#v", input, placed, source)
			}
			after := m.query(m.client.EntityID, nil)
			inv, ok := after["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != 1 || after["SelectedItemSlot"] != int32(0) || !reflect.DeepEqual(fields, inv.Items[0]) {
				t.Fatalf("placing %s changed creative inventory %v", input, after["Inventory"])
			}
			if items, ok := source["Items"].(nbt.List); ok && len(items.Items) == 0 {
				delete(source, "Items")
			}
			fmt.Fprintf(h, "%v\t%s\t%s\t%x\t%v\n", source, input, item, body, fields)
		}
		got := fmt.Sprintf("%x", h.Sum(nil))
		t.Logf("%d picks and hand placements, SHA-256 %s", len(inputs), got)
		if got != digest {
			t.Errorf("source and pick digest %s, want %s", got, digest)
		}
	})
}

// A raw block entity and a component can contain conflicting fields.
// Pin the exact held stacks as well as the accepted destination fields.
func TestStoragePlacementOverridesParity(t *testing.T) {
	cases := []struct{ input, want string }{
		{`barrel[block_entity_data={id:"minecraft:barrel",Items:[{Slot:3b,id:"minecraft:apple",count:4}],CustomName:"Inner",lock:{items:"minecraft:iron_ingot"},LootTable:"demo:stash",LootTableSeed:42L}]`, `map[LootTable:demo:stash LootTableSeed:42 components:map[]]`},
		{`barrel[block_entity_data={id:"barrel",Items:[{Slot:5b,id:"minecraft:apple",count:3}],CustomName:"Inner",lock:{items:"minecraft:stick"}}]`, `map[components:map[]]`},
		{`furnace[block_entity_data={id:"furnace",lit_time_remaining:11s,cooking_time_spent:9s,Items:[{Slot:1b,id:"minecraft:coal",count:7}],CustomName:"Inner"}]`, `map[RecipesUsed:map[] components:map[] cooking_time_spent:9 cooking_total_time:0 lit_time_remaining:11 lit_total_time:0]`},
		{`furnace[block_entity_data={id:"smoker",lit_time_remaining:5s}]`, `map[RecipesUsed:map[] components:map[] cooking_time_spent:0 cooking_total_time:0 lit_time_remaining:0 lit_total_time:0]`},
		{`hopper[container=[{slot:4,item:{id:"minecraft:coal",count:4}},{slot:5,item:{id:"minecraft:stone",count:3}}]]`, `map[Items:{10 [map[Slot:4 count:4 id:minecraft:coal]]} TransferCooldown:-1 components:map[]]`},
		{`hopper[block_entity_data={id:"hopper",x:9,y:-60,z:9,TransferCooldown:21,CustomName:"Inner",Items:[{Slot:0b,id:"minecraft:iron_ingot",count:3}]}]`, `map[TransferCooldown:21 components:map[]]`},
		{`barrel[container_loot={loot_table:"demo:one",seed:21L},container=[{slot:2,item:{id:"minecraft:stone",count:31}}]]`, `map[LootTable:demo:one LootTableSeed:21 components:map[]]`},
		{`crafter[block_entity_data={id:"crafter",disabled_slots:[I;1,2],triggered:3},container=[{slot:1,item:{id:"minecraft:stone",count:3}}]]`, `map[Items:{10 [map[Slot:1 count:3 id:minecraft:stone]]} components:map[] crafting_ticks_remaining:0 disabled_slots:[1 2] triggered:3]`},
		{`brewing_stand[block_entity_data={id:"brewing_stand",BrewTime:9,Fuel:1},container=[{slot:3,item:{id:"minecraft:nether_wart",count:1}}]]`, `map[BrewTime:9 Fuel:1 Items:{10 [map[Slot:3 count:1 id:minecraft:nether_wart]]} components:map[]]`},
		{`beacon[block_entity_data={id:"beacon",primary_effect:"minecraft:speed",CustomName:"Z",Levels:3,lock:{items:"minecraft:stick"}}]`, `map[Levels:0 components:map[] primary_effect:minecraft:speed]`},
		{`comparator[block_entity_data={id:"comparator",OutputSignal:4}]`, `map[OutputSignal:4 components:map[]]`},
		{`barrel[custom_name="Nick",block_entity_data={id:"barrel",CustomName:"Inner",lock:{items:"minecraft:stone"}}]`, `map[CustomName:Nick components:map[]]`},
		{`barrel[block_entity_data={id:"barrel",LootTable:"demo:table",LootTableSeed:1L}]`, `map[LootTable:demo:table LootTableSeed:1 components:map[]]`},
		{`barrel[container=[{slot:1,item:{id:"minecraft:paper",count:3}},{slot:27,item:{id:"minecraft:apple",count:1}}]]`, `map[Items:{10 [map[Slot:1 count:3 id:minecraft:paper]]} components:map[]]`},
		{`barrel[lock={items:"minecraft:stick"},container_loot={loot_table:"demo:table",seed:-123L}]`, `map[LootTable:demo:table LootTableSeed:-123 components:map[] lock:map[items:minecraft:stick]]`},
	}
	runEntityReach(t, "PlaceSettings", func(m *entityReachProbe) {
		t := m.t
		h := sha256.New()
		m.command("setblock 1 -61 0 stone strict")
		noteUseCondition(t, m.movingBorderDriver, "if block 1 -61 0 stone")
		for i, x := range cases {
			m.command("clear @s")
			m.command("setblock 1 -60 0 air strict")
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 air")
			m.command("item replace entity @s weapon.mainhand with " + x.input)
			kind, _, _ := strings.Cut(x.input, "[")
			before := m.query(m.client.EntityID, nil)
			inv, ok := before["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != 1 || before["SelectedItemSlot"] != int32(0) {
				t.Fatalf("%s item setup %v", x.input, inv)
			}
			fmt.Fprintf(h, "%s\t%v\n", x.input, inv)
			sendHeldNoteHeadUse(t, m.ctx, m.client, [3]int32{1, -61, 0}, 1, [3]float32{.5, 1, .5}, int32(i+1), func(conformance.Packet) {})
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 "+kind)
			placed := editorBlockTag(m, [3]int32{1, -60, 0}, nil)
			if items, ok := placed["Items"].(nbt.List); ok && len(items.Items) == 0 {
				delete(placed, "Items")
			}
			if got := fmt.Sprint(placed); got != x.want {
				t.Errorf("%s placed %s, expected %s", x.input, got, x.want)
			}
			if after := m.query(m.client.EntityID, nil); !reflect.DeepEqual(inv, after["Inventory"]) {
				t.Fatalf("%s changed creative inventory", x.input)
			}
		}
		if got := fmt.Sprintf("%x", h.Sum(nil)); got != "b749d92465146214a7dd5ad053f417b5189a1dfb4d9808ebc3629b538984f065" {
			t.Errorf("held input digest %s", got)
		}
	})
}

func TestPlaceHopperLootParity(t *testing.T) {
	inputs := []string{
		`hopper{LootTable:"demo:chest",LootTableSeed:7L,TransferCooldown:5,CustomName:"Container"}`,
		`hopper{LootTable:"demo:chest",LootTableSeed:7L,TransferCooldown:-9,Items:[{Slot:1b,id:"minecraft:paper",count:3}]}`,
		`hopper{LootTable:"chests/simple_dungeon",LootTableSeed:0L}`,
		`hopper{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`hopper{CustomName:"Drop",LootTable:"demo:empty",LootTableSeed:-9L,TransferCooldown:1}`,
	}
	runPickedPlacements(t, "PlaceLatent", inputs, "8d864f3e1e47a1b518cae0c83c8b53c33817292d96a0278ca58b44a29a8dde28")
}
