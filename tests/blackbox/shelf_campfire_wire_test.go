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

func shelfAndCampfireCases() []string {
	return []string{
		`chiseled_bookshelf{CustomName:"Holder15",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`oak_shelf{CustomName:"Holder16",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`campfire{CustomName:"Holder19",Items:[{Slot:0b,id:"minecraft:stone",count:3},{Slot:2b,id:"minecraft:diamond",count:1}]}`,
		`chiseled_bookshelf{last_interacted_slot:4,Items:[{Slot:4b,id:"minecraft:book",count:1}]}`,
		`oak_shelf{Items:[{Slot:2b,id:"minecraft:iron_sword",count:1}]}`,
		`campfire{Items:[{id:"minecraft:beef",Slot:1b,count:1}],CookingTimes:[I;0,2,0,0],CookingTotalTimes:[I;0,300,0,0]}`,
		`chiseled_bookshelf{last_interacted_slot:5,Items:[{Slot:5b,id:"minecraft:written_book",count:3},{Slot:6b,id:"minecraft:stone",count:2}]}`,
		`chiseled_bookshelf{last_interacted_slot:99,Items:[{Slot:-1b,id:"minecraft:diamond",count:1}]}`,
		`chiseled_bookshelf{last_interacted_slot:-47}`,
		`chiseled_bookshelf{last_interacted_slot:1b,Items:[{Slot:2b,id:"minecraft:paper",count:4,components:{"minecraft:custom_name":"Data"}}]}`,
		`oak_shelf{align_items_to_bottom:1b,Items:[{Slot:0b,id:"minecraft:emerald",count:32},{Slot:3b,id:"minecraft:stick",count:2}]}`,
		`birch_shelf{align_items_to_bottom:1,Items:[{Slot:1b,id:"minecraft:torch",count:16}]}`,
		`pale_oak_shelf{align_items_to_bottom:2b}`,
		`spruce_shelf{align_items_to_bottom:0b,CustomName:"Shown"}`,
		`campfire{CookingTimes:[I;7,9],CookingTotalTimes:[I;1,2,3,4,5,6],Items:[{Slot:0b,id:"minecraft:beef",count:5},{Slot:4b,id:"minecraft:potato",count:3}]}`,
		`campfire{CookingTimes:[I;4,6,1,9],CookingTotalTimes:[I;400,200,40,300]}`,
		`soul_campfire{CookingTimes:[I;-1,7,9,20,23],CookingTotalTimes:[I;300],Items:[{Slot:3b,id:"minecraft:potato",count:3}]}`,
		`soul_campfire{CookingTimes:[1,2,3,4],CookingTotalTimes:[4,5,6,7]}`,
		`campfire{CookingTimes:[I;],CookingTotalTimes:[I;],Items:[{Slot:0b,id:"minecraft:chicken",count:4}]}`,
		`oak_shelf{LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:23L,lock:{items:"minecraft:stick"}}`,
	}
}

func TestPickShelfAndFireParity(t *testing.T) {
	inputs := shelfAndCampfireCases()
	runTaggedBlockPicks(t, "PickSettings", inputs, 255, "310baccbe922fed1d5e8f8ed01a5f0d8dc7337bf2b6cf8ead9aa81683358b6da")
}

func TestPickPlaceShelfAndFireParity(t *testing.T) {
	inputs := shelfAndCampfireCases()
	runPickedPlacements(t, "PlaceCases", inputs, "310baccbe922fed1d5e8f8ed01a5f0d8dc7337bf2b6cf8ead9aa81683358b6da")
}

func TestShelfAndFireOverridesParity(t *testing.T) {
	inputs := []string{
		`oak_shelf`,
		`oak_shelf[block_entity_data={id:"shelf",align_items_to_bottom:1b,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"}]`,
		`oak_shelf[block_entity_data={id:"shelf",align_items_to_bottom:1b,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},container=[{slot:2,item:{id:"paper",count:3}},{slot:3,item:{id:"stick",count:4}}]]`,
		`oak_shelf[block_entity_data={id:"shelf",align_items_to_bottom:1b,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},!container]`,
		`oak_shelf[container=[{slot:2,item:{id:"paper",count:3}},{slot:3,item:{id:"stick",count:4}}],custom_name="Outer"]`,
		`oak_shelf[block_entity_data={id:"furnace",align_items_to_bottom:1b}]`,
		`oak_shelf[lock={items:"stick"},container_loot={loot_table:"demo:box",seed:8L}]`,
		`chiseled_bookshelf`,
		`chiseled_bookshelf[block_entity_data={id:"chiseled_bookshelf",last_interacted_slot:3,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"}]`,
		`chiseled_bookshelf[block_entity_data={id:"chiseled_bookshelf",last_interacted_slot:3,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},container=[{slot:5,item:{id:"paper",count:3}},{slot:6,item:{id:"stick",count:4}}]]`,
		`chiseled_bookshelf[block_entity_data={id:"chiseled_bookshelf",last_interacted_slot:3,Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},!container]`,
		`chiseled_bookshelf[container=[{slot:5,item:{id:"paper",count:3}},{slot:6,item:{id:"stick",count:4}}],custom_name="Outer"]`,
		`chiseled_bookshelf[block_entity_data={id:"furnace",last_interacted_slot:3}]`,
		`chiseled_bookshelf[lock={items:"stick"},container_loot={loot_table:"demo:box",seed:8L}]`,
		`campfire`,
		`campfire[block_entity_data={id:"campfire",CookingTimes:[I;1,3],CookingTotalTimes:[I;10,12,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"}]`,
		`campfire[block_entity_data={id:"campfire",CookingTimes:[I;1,3],CookingTotalTimes:[I;10,12,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},container=[{slot:3,item:{id:"paper",count:3}},{slot:4,item:{id:"stick",count:4}}]]`,
		`campfire[block_entity_data={id:"campfire",CookingTimes:[I;1,3],CookingTotalTimes:[I;10,12,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},!container]`,
		`campfire[container=[{slot:3,item:{id:"paper",count:3}},{slot:4,item:{id:"stick",count:4}}],custom_name="Outer"]`,
		`campfire[block_entity_data={id:"furnace",CookingTimes:[I;1,3],CookingTotalTimes:[I;10,12,3]}]`,
		`campfire[lock={items:"stick"},container_loot={loot_table:"demo:box",seed:8L}]`,
		`soul_campfire`,
		`soul_campfire[block_entity_data={id:"campfire",CookingTimes:[I;-1,4],CookingTotalTimes:[I;220,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"}]`,
		`soul_campfire[block_entity_data={id:"campfire",CookingTimes:[I;-1,4],CookingTotalTimes:[I;220,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},container=[{slot:3,item:{id:"paper",count:3}},{slot:4,item:{id:"stick",count:4}}]]`,
		`soul_campfire[block_entity_data={id:"campfire",CookingTimes:[I;-1,4],CookingTotalTimes:[I;220,3],Items:[{Slot:0b,id:"minecraft:apple",count:4}],CustomName:"Inner"},!container]`,
		`soul_campfire[container=[{slot:3,item:{id:"paper",count:3}},{slot:4,item:{id:"stick",count:4}}],custom_name="Outer"]`,
		`soul_campfire[block_entity_data={id:"furnace",CookingTimes:[I;-1,4],CookingTotalTimes:[I;220,3]}]`,
		`soul_campfire[lock={items:"stick"},container_loot={loot_table:"demo:box",seed:8L}]`,
	}
	runEntityReach(t, "ShelfHands", func(m *entityReachProbe) {
		t := m.t
		m.command("setblock 1 -61 0 stone strict")
		noteUseCondition(t, m.movingBorderDriver, "if block 1 -61 0 stone")
		sum := sha256.New()
		for i, input := range inputs {
			m.command("clear @s")
			m.command("setblock 1 -60 0 air strict")
			movingBorderReply(t, m.command("item replace entity @s weapon.mainhand with "+input), "commands.item.entity.set.success.single")
			kind := strings.Split(input, "[")[0]
			before := m.query(m.client.EntityID, nil)
			if inv, ok := before["Inventory"].(nbt.List); !ok || len(inv.Items) != 1 || before["SelectedItemSlot"] != int32(0) {
				t.Fatalf("%s inventory %v", input, inv)
			}
			sendHeldNoteHeadUse(t, m.ctx, m.client, [3]int32{1, -61, 0}, 1, [3]float32{.5, 1, .5}, int32(i+1), func(conformance.Packet) {})
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 "+kind)
			placed := editorBlockTag(m, [3]int32{1, -60, 0}, nil)
			if after := m.query(m.client.EntityID, nil); !reflect.DeepEqual(before["Inventory"], after["Inventory"]) {
				t.Fatalf("%s changed the creative stack", input)
			}
			fmt.Fprintf(sum, "%s\t%v\t%v\n", input, before["Inventory"], placed)
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "6ce9dc59e5e49beae240965345b119eb44c411741adefbe547c45fae50b45186" {
			t.Fatalf("shelf and campfire placement digest %s", got)
		}
	})
}
