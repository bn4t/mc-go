//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Repeating the pick must select the existing item. Observe the entire
// response through a second inventory query, including any duplicate slot.
func (p *blockPickProbe) repeat(input string, flag byte, first map[string]any) {
	t := p.t
	t.Helper()
	var b protocol.Buffer
	b.Position(2, -60, 0)
	b.Byte(flag)
	sendChatWirePacket(t, p.client, server.IDPlayPickItemFromBlockSB, b.Bytes())
	var packets []conformance.Packet
	after := p.query(p.client.EntityID, func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlaySetHeldItemCB, server.IDPlaySetPlayerInventory, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlayDisconnect:
			packets = append(packets, q)
		}
	})
	inv, ok := after["Inventory"].(nbt.List)
	if !ok || len(inv.Items) != 1 || after["SelectedItemSlot"] != int32(0) || !reflect.DeepEqual(first, inv.Items[0]) || len(packets) != 1 || packets[0].ID != server.IDPlaySetHeldItemCB || !bytes.Equal(packets[0].Data, []byte{0}) {
		t.Fatalf("repeated %s with flag %d got %v packets %v", input, flag, inv, packets)
	}
}

func runTaggedBlockPicks(t *testing.T, player string, inputs []string, flag byte, digest string) {
	runTaggedBlockSequence(t, false, player, inputs, flag, digest)
}
func runTaggedBlockSequence(t *testing.T, reuse bool, player string, inputs []string, flag byte, digest string) {
	var first []string
	runEntityReach(t, player, func(m *entityReachProbe) {
		t := m.t
		p := blockPickProbe{entityReachProbe: m, state: 1}
		h := sha256.New()
		var rows []string
		for i, input := range inputs {
			// By default each case starts with a fresh block entity.
			// Reusing the source tests replacement of previous fields.
			if !reuse || i == 0 {
				p.prepare("stone")
			} else {
				// The clear command can be processed after a following entity
				// query. Observe its success before reading the next initial state.
				movingBorderReply(t, p.command("clear @s"), "commands.clear.success.single")
				p.expectEmptyHand(input)
			}
			if err := p.client.Command("setblock 2 -60 0 " + input + " strict"); err != nil {
				t.Fatal(err)
			}
			name, _, _ := strings.Cut(input, "{")
			noteUseCondition(t, p.movingBorderDriver, "if block 2 -60 0 "+name)
			source := editorBlockTag(m, [3]int32{2, -60, 0}, nil)
			item, body, fields := p.pickPrepared(input, flag)
			if item == "air" {
				t.Fatalf("%s gave no item", input)
			}
			p.repeat(input, flag, fields)
			if after := editorBlockTag(m, [3]int32{2, -60, 0}, nil); !reflect.DeepEqual(source, after) {
				t.Fatalf("%s changed source from %#v to %#v", input, source, after)
			}
			// Empty inventories may use an empty list or omit Items. All
			// populated slots, names, counters and other fields must match.
			if items, ok := source["Items"].(nbt.List); ok && len(items.Items) == 0 {
				delete(source, "Items")
			}
			row := fmt.Sprintf("%v\t%s\t%s\t%x\t%v\n", source, input, item, body, fields)
			if first != nil && first[i] != row {
				t.Errorf("%s got %s, first server sent %s", input, row, first[i])
			}
			rows = append(rows, row)
			fmt.Fprint(h, row)
		}
		if first == nil {
			first = rows
		}
		got := fmt.Sprintf("%x", h.Sum(nil))
		t.Logf("%d first and repeated picks, SHA-256 %s", len(rows), got)
		if got != digest {
			t.Errorf("tagged pick digest %s, want %s", got, digest)
		}
	})
}

func TestPickStoredContentsParity(t *testing.T) {
	inputs := []string{
		`barrel{CustomName:"Holder0",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`chest{CustomName:"Holder1",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`trapped_chest{CustomName:"Holder2",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`copper_chest{CustomName:"Holder3",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`waxed_weathered_copper_chest{CustomName:"Holder4",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`shulker_box{CustomName:"Holder5",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`white_shulker_box{CustomName:"Holder6",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`furnace{CustomName:"Holder7",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`blast_furnace{CustomName:"Holder8",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`smoker{CustomName:"Holder9",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`dropper{CustomName:"Holder10",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`dispenser{CustomName:"Holder11",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`brewing_stand{CustomName:"Holder12",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`hopper{CustomName:"Holder13",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`crafter{CustomName:"Holder14",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`barrel{CustomName:"Box"}`,
		`barrel{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`hopper{CustomName:"Box"}`,
		`hopper{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`shulker_box{CustomName:"Box"}`,
		`shulker_box{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`chest{CustomName:"Box"}`,
		`chest{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`dispenser{CustomName:"Box"}`,
		`dispenser{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`furnace{CustomName:"Box"}`,
		`furnace{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`crafter{CustomName:"Box"}`,
		`crafter{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`copper_chest{CustomName:"Box"}`,
		`copper_chest{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`red_shulker_box{CustomName:"Box"}`,
		`red_shulker_box{Items:[{Slot:1b,id:"minecraft:stone",count:2}]}`,
		`furnace{BurnTime:5s,cooking_time_spent:4s,cooking_total_time:40s,lit_time_remaining:5s,lit_total_time:11s}`,
		`hopper{TransferCooldown:12}`,
		`chest{CustomName:{text:"Name",color:"aqua"},Items:[{Slot:23b,id:"minecraft:iron_ingot",count:3}]}`,
		`test_block[mode=log]{mode:"log",message:"noted",powered:1b}`,
		`structure_block[mode=corner]{mode:"CORNER",name:"example:box",author:"Creator",sizeX:3}`,
		`jigsaw{name:"demo:part",target:"demo:port",pool:"demo:pool",joint:"rollable",selection_priority:3,placement_priority:2}`,
		`test_instance_block{data:{test:"demo:missing",size:[I;3,4,5],ignore_entities:1b,rotation:"180",status:"finished",error_message:"Failed"}}`,
		`command_block{Command:"say test",CustomName:"Note",TrackOutput:0b}`,
		`chain_command_block{Command:"say hey",auto:0b,conditionMet:1b,powered:1b}`,
		`enchanting_table{CustomName:"Enchanted"}`,
		`beacon{CustomName:"North",primary_effect:"minecraft:speed"}`,
		`jukebox{RecordItem:{id:"minecraft:diamond",count:1}}`,
		`lectern{Book:{id:"minecraft:writable_book",count:1},Page:2}`,
		`oak_hanging_sign{is_waxed:1b,front_text:{messages:["A","B","C","D"],color:"red",has_glowing_text:1b}}`,
		`dispenser{Items:[{Slot:8b,id:"minecraft:diamond_sword",count:1,components:{"minecraft:custom_name":"Blaze","minecraft:damage":42}}]}`,
		`shulker_box{Items:[{Slot:26b,id:"minecraft:gold_ingot",count:14}]}`,
		`chest{Items:[{Slot:26b,id:"minecraft:emerald",count:3}]}`,
		`furnace{CustomName:"Cook",lit_total_time:50s,cooking_total_time:200s,cooking_time_spent:5s,lit_time_remaining:30s,RecipesUsed:{"minecraft:iron_ingot":3}}`,
		`command_block{Command:"echo hi",CustomName:{text:"Custom",color:"green"},LastExecution:44L,SuccessCount:17,auto:1b,conditionMet:1b,powered:1b}`,
		`barrel{CustomName:"Shape",Items:[{Slot:0b,id:"minecraft:shulker_box",count:1,components:{"minecraft:container":[{slot:1,item:{id:"minecraft:stone",count:3}}]}}]}`,
	}
	runTaggedBlockPicks(t, "PickStacks", inputs, 255, "5699e531e4cb84f58b3c07056ade6691b20c368d7acbc0494c59b6d752d6dc2f")
}

func TestPickLocksAndLootParity(t *testing.T) {
	inputs := []string{
		`barrel{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`shulker_box{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`chest{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`dispenser{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`crafter{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`copper_chest{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`red_shulker_box{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`barrel{lock:{items:"minecraft:stone"}}`,
		`chest{CustomName:"Rare",LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:0L}`,
		`barrel{LootTable:"minecraft:chests/abandoned_mineshaft",LootTableSeed:-7L,CustomName:"Hut"}`,
		`shulker_box{CustomName:"Pack",LootTable:"demo:trial"}`,
		`copper_chest{CustomName:"C",LootTable:"demo:chest",LootTableSeed:50000L}`,
		`trapped_chest{lock:{items:"minecraft:stone"},CustomName:"T",Items:[{Slot:2b,id:"minecraft:emerald",count:17}]}`,
		`barrel{lock:{items:"minecraft:stone"},CustomName:"B",LootTable:"demo:trial",LootTableSeed:8L}`,
		`barrel{lock:{items:"minecraft:stone",components:{"minecraft:custom_name":"K"}}}`,
		`beacon{lock:{items:"minecraft:stick"},CustomName:"Signal"}`,
		`barrel{lock:{items:["minecraft:stone","minecraft:dirt"],count:2}}`,
		`red_shulker_box{lock:{items:"minecraft:stone"},Items:[{Slot:4b,id:"minecraft:stick",count:2}]}`,
	}
	runTaggedBlockPicks(t, "PickLocks", inputs, 255, "fc8d4cea8196758cb831a87c4115c82c354269bcdf5dcb8e2df60659f8252dc4")
}

func TestPickMachineFieldsParity(t *testing.T) {
	inputs := []string{
		`brewing_stand{BrewTime:19s,Fuel:8b,CustomName:"Mix"}`,
		`brewing_stand{BrewTime:-3s,Fuel:-2b}`,
		`brewing_stand{BrewTime:91000,Fuel:260}`,
		`brewing_stand{BrewTime:47,Fuel:31,Items:[{Slot:0b,id:"minecraft:glass_bottle",count:1}]}`,
		`brewing_stand{}`,
		`brewing_stand{BrewTime:200,Fuel:270,Items:[{Slot:0b,id:"minecraft:iron_ingot",count:3}],LootTable:"demo:foo"}`,
		`brewing_stand{BrewTime:4.5f,Fuel:19.3f}`,
		`brewing_stand{CustomName:"Mix",Fuel:8b,BrewTime:19s}`,
		`comparator{OutputSignal:9}`,
		`comparator{OutputSignal:45}`,
		`comparator{OutputSignal:-19}`,
		`comparator{OutputSignal:77777777}`,
		`comparator{OutputSignal:3b}`,
		`comparator{}`,
		`comparator{OutputSignal:4.99f}`,
		`crafter{disabled_slots:[I;1,4,7],triggered:1,crafting_ticks_remaining:3,Items:[{Slot:8b,id:"minecraft:iron_ingot",count:2}]}`,
		`crafter{disabled_slots:[I;2,3,3,-1,4,10,25],triggered:2,crafting_ticks_remaining:-4,Items:[{Slot:2b,id:"minecraft:paper",count:1}]}`,
		`crafter{disabled_slots:[I;],triggered:1b,crafting_ticks_remaining:100}`,
		`crafter{disabled_slots:[1,2,4],triggered:-1,crafting_ticks_remaining:1}`,
		`crafter{disabled_slots:[I;2,4],LootTable:"demo:loot",LootTableSeed:55L}`,
		`crafter{disabled_slots:[I;1,2,3,4,5,6,7,8],triggered:0,crafting_ticks_remaining:0}`,
		`crafter{}`,
		`crafter{disabled_slots:3,triggered:257,crafting_ticks_remaining:41}`,
		`crafter{disabled_slots:[I;0,1],triggered:4,Items:[{Slot:0b,id:"minecraft:stone",count:1}]}`,
		`crafter{disabled_slots:[2b,3b],triggered:200}`,
		`crafter{disabled_slots:[L;1L,2L,3L],triggered:0}`,
		`crafter{disabled_slots:[0,1,4],triggered:-2147483648}`,
		`crafter{disabled_slots:[I;2,3],triggered:2,LootTable:"demo:loot",Items:[{Slot:3b,id:"minecraft:paper",count:3}]}`,
		`crafter{disabled_slots:[I;1,4]}`,
		`crafter{disabled_slots:[I;1,4],CustomName:"C",LootTable:"demo:trial",LootTableSeed:2L}`,
	}
	runTaggedBlockSequence(t, true, "PickSettings", inputs, 255, "5ecf449bf09fa1ab0461ffe655034aec057d10721e899c96bf9afdb64b758725")
}

func TestPickHopperLootParity(t *testing.T) {
	inputs := []string{
		`hopper{LootTable:"demo:chest",LootTableSeed:7L,TransferCooldown:5,CustomName:"Container"}`,
		`hopper{LootTable:"demo:chest",LootTableSeed:7L,TransferCooldown:-9,Items:[{Slot:1b,id:"minecraft:paper",count:3}]}`,
		`hopper{LootTable:"chests/simple_dungeon",LootTableSeed:0L}`,
		`hopper{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:15L}`,
		`hopper{CustomName:"Drop",LootTable:"demo:empty",LootTableSeed:-9L,TransferCooldown:1}`,
	}
	runTaggedBlockPicks(t, "PickLatent", inputs, 255, "8d864f3e1e47a1b518cae0c83c8b53c33817292d96a0278ca58b44a29a8dde28")
}
