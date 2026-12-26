//go:build blackbox

package blackbox

import "testing"

func potSidesInputs() []string {
	return []string{
		`decorated_pot{item:{id:"minecraft:torch",count:4}}`,
		`decorated_pot{sherds:["minecraft:angler_pottery_sherd","minecraft:archer_pottery_sherd","minecraft:brick","minecraft:arms_up_pottery_sherd"]}`,
		`decorated_pot{sherds:["minecraft:brick","minecraft:brick","minecraft:brick","minecraft:brick"]}`,
		`decorated_pot{sherds:["minecraft:brick","minecraft:archer_pottery_sherd","minecraft:brick","minecraft:brick"],item:{id:"minecraft:diamond",count:4}}`,
		`decorated_pot{sherds:["minecraft:angler_pottery_sherd","minecraft:brick","minecraft:brick","minecraft:brick"],item:{id:"minecraft:paper",count:2}}`,
		`decorated_pot`,
		`decorated_pot{item:{id:"minecraft:paper",count:1,components:{"minecraft:custom_name":"Note"}}}`,
		`decorated_pot{item:{id:"stone",count:12},LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:-5L}`,
		`decorated_pot{sherds:["minecraft:paper","minecraft:stone","minecraft:brick","minecraft:diamond"]}`,
		`decorated_pot{sherds:["archer_pottery_sherd"]}`,
		`decorated_pot{sherds:["archer_pottery_sherd","brick","brick"]}`,
		`decorated_pot{sherds:["archer_pottery_sherd","brick","brick","brick","angler_pottery_sherd"]}`,
		`decorated_pot{sherds:["archer_pottery_sherd","bad","brick","bad"]}`,
		`decorated_pot{item:{id:"minecraft:iron_sword",count:2},CustomName:"Stored"}`,
		`decorated_pot{LootTable:"demo:box",LootTableSeed:12L,lock:{items:"stick"}}`,
		`decorated_pot{LootTable:"demo:box",sherds:["brick","brick","brick","mourner_pottery_sherd"]}`,
		`decorated_pot{item:{id:"stone",count:0},Items:[{Slot:0b,id:"paper",count:4}]}`,
		`decorated_pot{components:{"minecraft:custom_name":"Label"},item:{id:"apple",count:3}}`,
		`decorated_pot{components:{"minecraft:pot_decorations":["brick","brick","brick","archer_pottery_sherd"],"minecraft:container":[{slot:0,item:"diamond"}]}}`,
	}
}

func TestPickDecoratedPotParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotSides", potSidesInputs(), 0, "66e8e3f5bad361ccdf8d91335861639c788da713037e651855d852774214dc4d")
}

func TestPickDecoratedPotWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotSidesData", potSidesInputs(), 1, "09b41e4c53730baf8f23dc5d5eeffd33b6d9fcb4001c6a2e4d6ff85e6c554262")
}

func potFieldsInputs() []string {
	return []string{
		`decorated_pot{item:{id:"paper",count:-5}}`,
		`decorated_pot{item:{id:"paper",count:0}}`,
		`decorated_pot{item:{id:"paper",count:1}}`,
		`decorated_pot{item:{id:"paper",count:3}}`,
		`decorated_pot{item:{id:"paper",count:64}}`,
		`decorated_pot{item:{id:"paper",count:65}}`,
		`decorated_pot{item:{id:"paper",count:99}}`,
		`decorated_pot{item:{id:"paper",count:100}}`,
		`decorated_pot{item:{id:"paper",count:127}}`,
		`decorated_pot{item:{id:"paper",count:128}}`,
		`decorated_pot{item:{id:"paper"}}`,
		`decorated_pot{item:"stone"}`,
		`decorated_pot{item:{id:"unknown",count:3}}`,
		`decorated_pot{item:{id:"air",count:4}}`,
		`decorated_pot{item:{id:"paper",count:2.5d}}`,
		`decorated_pot{sherds:["bad","archer_pottery_sherd","bad","mourner_pottery_sherd"]}`,
		`decorated_pot{sherds:["air","stone","brick","archer_pottery_sherd"]}`,
		`decorated_pot{sherds:["bad","bad","bad","bad"]}`,
		`decorated_pot{sherds:["archer_pottery_sherd","bad","mourner_pottery_sherd","paper"]}`,
		`decorated_pot{sherds:[1,2,3,4]}`,
		`decorated_pot{LootTable:"demo:box",LootTableSeed:0L,item:{id:"diamond",count:1}}`,
		`decorated_pot{LootTable:"foo",LootTableSeed:-3,item:{id:"diamond",count:1}}`,
		`decorated_pot{LootTable:"bad id",LootTableSeed:3L,item:{id:"diamond",count:1}}`,
		`decorated_pot{LootTableSeed:33L}`,
		`decorated_pot{components:{"minecraft:custom_name":"Shown","minecraft:repair_cost":3},sherds:["archer_pottery_sherd"],item:{id:"torch",count:7}}`,
	}
}

func TestPickPotFieldsParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotFields", potFieldsInputs(), 0, "9249287ecaf9ab3b3b58e9cd19b6373703e6bb1c5b762f4e91be98c148326d3e")
}

func TestPickPotFieldsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotFieldsData", potFieldsInputs(), 1, "59df116572dfac605b5b180ae0a667e04f51e04488269af8aeb5b6f137e6b170")
}

func potComponentsInputs() []string {
	return []string{
		`decorated_pot{item:{id:"apple",count:7,components:{"minecraft:repair_cost":2,"minecraft:custom_name":"Snack"}}}`,
		`decorated_pot{item:{id:"paper",count:1,components:{"minecraft:custom_data":{code:5},"minecraft:custom_name":"Card"}}}`,
		`decorated_pot{item:{id:"stone",count:4},components:{"minecraft:container":[{slot:0,item:"apple"}],"minecraft:custom_name":"Keep"}}`,
		`decorated_pot{sherds:["brick","brick","paper","brick"],components:{"minecraft:pot_decorations":["stone"],"minecraft:repair_cost":3}}`,
		`decorated_pot{item:{id:"stone",count:7,components:{"minecraft:pot_decorations":["paper"]}}}`,
		`decorated_pot{item:{id:"bad",count:3},sherds:["minecraft:missing","minecraft:air","minecraft:brick","minecraft:stick","paper","book"]}`,
		`decorated_pot{item:{id:"stone",count:"4"},sherds:["bad","bad","bad","bad","paper"]}`,
		`decorated_pot{item:{id:"stone",count:3},LootTable:"",LootTableSeed:4L}`,
		`decorated_pot{LootTable:"example:loot",LootTableSeed:5.5d,components:{"minecraft:custom_name":"Kept"}}`,
		`decorated_pot{components:{"minecraft:pot_decorations":["diamond"],"minecraft:custom_data":{x:1}},item:{id:"torch",count:3}}`,
		`decorated_pot{components:{"minecraft:container":[{slot:0,item:"torch"}],"minecraft:pot_decorations":["diamond"]},item:{id:"paper",count:2},sherds:["emerald"]}`,
		`decorated_pot{sherds:["paper"],components:{"minecraft:container":[{slot:0,item:"torch"}],"minecraft:pot_decorations":["diamond"],"minecraft:custom_data":{x:1}},item:{id:"paper",count:2}}`,
		`decorated_pot{item:{id:"decorated_pot",components:{"minecraft:pot_decorations":["brick","brick","brick","brick"]}}}`,
		`decorated_pot{item:{id:"decorated_pot",components:{"!minecraft:pot_decorations":{}}}}`,
	}
}

func TestPickPotComponentsParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotComponents", potComponentsInputs(), 0, "d3c8cf13fffa7d7c55e431df92689c48641a6571f168f8e0da27d2b1080e1927")
}

func TestPickPotComponentsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "PotCompData", potComponentsInputs(), 1, "e271471232a17826ffdbe67afed81a33e7466344ef6025291fd45cf1950df87c")
}

func TestPlaceAndPickPotParity(t *testing.T) {
	inputs := []string{
		`decorated_pot`,
		`decorated_pot[pot_decorations=["archer_pottery_sherd","brick","brick","mourner_pottery_sherd"]]`,
		`decorated_pot[block_entity_data={id:"decorated_pot",sherds:["brick","brick","angler_pottery_sherd","brick"],item:{id:"diamond",count:6}}]`,
		`decorated_pot[container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[container_loot={loot_table:"demo:table",seed:-4L}]`,
		`decorated_pot[pot_decorations=["archer_pottery_sherd","brick","brick","mourner_pottery_sherd"],container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[block_entity_data={id:"decorated_pot",sherds:["brick","brick","angler_pottery_sherd","brick"],item:{id:"diamond",count:6}},container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[block_entity_data={id:"decorated_pot",sherds:["brick","brick","angler_pottery_sherd","brick"],item:{id:"diamond",count:6}},pot_decorations=["archer_pottery_sherd","brick","brick","mourner_pottery_sherd"],container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[custom_name="Outer",pot_decorations=["archer_pottery_sherd","brick","brick","mourner_pottery_sherd"],container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[pot_decorations=["archer_pottery_sherd","brick","brick","mourner_pottery_sherd"],container_loot={loot_table:"demo:table",seed:-4L}]`,
		`decorated_pot[container_loot={loot_table:"demo:table",seed:-4L},container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[block_entity_data={id:"decorated_pot",LootTable:"demo:load",LootTableSeed:28L},container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}]]`,
		`decorated_pot[container=[{slot:1,item:"paper"}]]`,
		`decorated_pot[pot_decorations=["brick","brick","brick","brick"]]`,
		`decorated_pot[pot_decorations=["diamond","stone","torch","paper"]]`,
		`decorated_pot[container=[{slot:0,item:{id:"paper",count:3,components:{"minecraft:custom_name":"Held"}}}]]`,
	}
	runPlacedBlockRepicks(t, "PotPlace", inputs, "738a44203b51b9ad0759efd55418614a954717cca6ef19254d1d0d952ffc5dd5")
}

func TestPlaceAndPickPotLootParity(t *testing.T) {
	inputs := []string{
		`decorated_pot[pot_decorations=[paper],block_entity_data={id:"decorated_pot",LootTable:"demo:pot",LootTableSeed:28L},custom_name="One",container=[{slot:0,item:"stick"}]]`,
		`decorated_pot[custom_data={x:2},pot_decorations=[paper],repair_cost=4,custom_name="Two",container=[{slot:0,item:"stick"}]]`,
		`decorated_pot[!container,!pot_decorations]`,
		`decorated_pot[container_loot={loot_table:"demo:one"},block_entity_data={id:"decorated_pot",LootTable:"demo:armed"},container=[{slot:0,item:"paper"}]]`,
		`decorated_pot[block_entity_data={id:"decorated_pot",LootTable:"demo:old"},pot_decorations=[paper],repair_cost=5,custom_name="Three"]`,
		`decorated_pot[block_entity_data={id:"shelf",LootTable:"demo:wrong"},custom_name="Four"]`,
	}
	runPlacedBlockRepicks(t, "PotPlaceLoot", inputs, "3a1e932a527487a7371bde4dcfce41cceb220772a990af8d5958205160aaafb6")
}
