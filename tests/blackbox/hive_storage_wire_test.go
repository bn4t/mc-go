//go:build blackbox

package blackbox

import "testing"

func hivePickInputs() []string {
	return []string{
		`beehive`,
		`bee_nest`,
		`beehive[honey_level=0]`,
		`bee_nest[honey_level=2]`,
		`beehive[honey_level=5]`,
		`bee_nest[honey_level=5]{bees:[]}`,
		`beehive{bees:[]}`,
		`bee_nest{flower_pos:[I;4,5,6]}`,
		`beehive{FlowerPos:[I;5,7,9]}`,
		`bee_nest{flower_pos:[I;1,2,3],bees:[{entity_data:{id:"bee"},ticks_in_hive:10,min_ticks_in_hive:32}]}`,
		`beehive{CustomName:"Nest",custom_name:"Hive",FlowerPos:[I;1,2,3],bees:[{entity_data:{id:"bee"},ticks_in_hive:10,min_ticks_in_hive:32}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"minecraft:bee"},ticks_in_hive:9,min_ticks_in_hive:10}]}`,
		`beehive[honey_level=4]{bees:[{entity_data:{id:"minecraft:bee"},ticks_in_hive:0,min_ticks_in_hive:600}]}`,
		`bee_nest[honey_level=3]{bees:[{}]}`,
		`beehive{bees:[{entity_data:{}}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee"}}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:5}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee"},min_ticks_in_hive:6}]}`,
		`beehive{bees:[{ticks_in_hive:5,min_ticks_in_hive:6}]}`,
		`bee_nest{bees:[{entity_data:{},ticks_in_hive:5,min_ticks_in_hive:6}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"minecraft:bee"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"cow"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`bee_nest{bees:[{entity_data:{id:"player"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"item"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"demo:bee"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"bad id"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
	}
}

func TestPickHiveParity(t *testing.T) {
	runTaggedBlockPicks(t, "HivePick", hivePickInputs(), 0, "3746352bbc996a2c120aefd3fa928a780834f6fe5c7655080f331ac435d091cb")
}

func TestPickHiveWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "HivePickData", hivePickInputs(), 1, "4479e2d119e641d66d10bc0cb99bb52f58404d44af3f363a27341ab96dd067a0")
}

func hiveRecordsInputs() []string {
	return []string{
		`bee_nest{bees:[{entity_data:{id:"missing"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"pig"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"armor_stand"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"arrow"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`bee_nest{bees:[{entity_data:{id:"villager"},ticks_in_hive:5,min_ticks_in_hive:10}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee"},ticks_in_hive:-1,min_ticks_in_hive:-2}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:0}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:0}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:3b,min_ticks_in_hive:12s}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee"},ticks_in_hive:3.75f,min_ticks_in_hive:6.5d}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:2147483648L,min_ticks_in_hive:-9223372036854775808L}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee"},ticks_in_hive:"1",min_ticks_in_hive:"2"}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:2147483647,min_ticks_in_hive:2147483647}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee",HasNectar:1b,Age:9,CustomName:"N",foo:{k:15}},ticks_in_hive:42,min_ticks_in_hive:500}]}`,
		`beehive{bees:[{entity_data:{id:"bee",Pos:[0d,1d,2d],UUID:[I;1,2,3,4],Motion:[1d,2d,3d],Health:8f},ticks_in_hive:1,min_ticks_in_hive:10}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:8,min_ticks_in_hive:2}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"cow"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:8,min_ticks_in_hive:2}]}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]}`,
		`beehive{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{},{entity_data:{id:"bee"},ticks_in_hive:2,min_ticks_in_hive:5}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},1,{entity_data:{id:"bee"},ticks_in_hive:2,min_ticks_in_hive:5}]}`,
		`beehive{bees:{}}`,
		`bee_nest[honey_level=3]{bees:false}`,
		`beehive{bees:[1,2]}`,
		`bee_nest{bees:[I;1,2]}`,
		`beehive{components:{"minecraft:bees":[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}],"minecraft:block_state":{honey_level:"4"},"minecraft:custom_name":"Test"}}`,
		`bee_nest[honey_level=3]{bees:[{entity_data:{id:"bee"},ticks_in_hive:2,min_ticks_in_hive:3}],components:{"minecraft:custom_data":{a:2},"minecraft:repair_cost":3}}`,
	}
}

func TestPickHiveRecordsParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveRecords", hiveRecordsInputs(), 0, "335ea2a9311545b974554926c1c62cc2d2f0094e1ecd04c29c8d076a2c9f10de")
}

func TestPickHiveRecordsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveRecordsData", hiveRecordsInputs(), 1, "8416bae1c465f438046c5a1cb3316a89bf9dd4998e3d8c2e6490dbb394b3ab55")
}

func hiveFieldsInputs() []string {
	return []string{
		`beehive[honey_level=1]{flower_pos:[1,2,3]}`,
		`beehive[honey_level=1]{flower_pos:[4b,5b,6b]}`,
		`beehive[honey_level=1]{flower_pos:[L;7L,8L,9L]}`,
		`beehive[honey_level=1]{flower_pos:[1.5d,2.7d,-3.5d]}`,
		`beehive[honey_level=1]{flower_pos:[1,2]}`,
		`beehive[honey_level=1]{flower_pos:[I;1,2,3,4]}`,
		`beehive[honey_level=1]{flower_pos:[I;-1,400,-500]}`,
		`beehive[honey_level=1]{flower_pos:[I;0,0,0]}`,
		`beehive[honey_level=1]{flower_pos:[I;2147483647,0,-2147483648]}`,
		`beehive[honey_level=1]{flower_pos:{x:1,y:2,z:3}}`,
		`beehive[honey_level=1]{flower_pos:["1","2","3"]}`,
		`beehive[honey_level=1]{flower_pos:"abc"}`,
		`beehive{bees:[{entity_data:{id:"bee",q:1,a:2},ticks_in_hive:1,min_ticks_in_hive:7},{entity_data:{id:"bee",Health:4f,Pos:[0d,1d,2d]},ticks_in_hive:10,min_ticks_in_hive:3}]}`,
		`bee_nest{bees:[{entity_data:'{id:"bee",q:2,a:1}',ticks_in_hive:2,min_ticks_in_hive:20}]}`,
		`bee_nest{bees:[{entity_data:{id:"bee",q:1,a:2},ticks_in_hive:1,min_ticks_in_hive:7}],flower_pos:[I;2,4,6],components:{"minecraft:custom_name":"Nest","minecraft:repair_cost":1}}`,
		`bee_nest[honey_level=5]{components:{"minecraft:block_state":{honey_level:"2",facing:"west"}}}`,
		`beehive[honey_level=3]{bees:[{entity_data:{id:"bee",Health:4f,Pos:[0d,1d,2d]},ticks_in_hive:10,min_ticks_in_hive:3}],components:{"minecraft:bees":[{entity_data:{id:"bee",q:1,a:2},ticks_in_hive:1,min_ticks_in_hive:7}],"minecraft:block_state":{honey_level:"4"},"minecraft:repair_cost":3}}`,
		`bee_nest{components:{"minecraft:block_entity_data":{id:"beehive",flower_pos:[I;7,7,7]}}}`,
		`beehive{flower_pos:[I;1,2,3],components:{"minecraft:block_entity_data":{id:"beehive",flower_pos:[I;7,7,7]},"minecraft:custom_name":"Name"}}`,
		`bee_nest{flower_pos:[I;2,4,6],components:{"minecraft:block_state":{honey_level:"3"},"minecraft:custom_data":{k:1},"minecraft:bees":[]}}`,
		`beehive[honey_level=4]{bees:[{entity_data:{id:"bee",q:1,a:2},ticks_in_hive:1,min_ticks_in_hive:7}],flower_pos:[I;3,1,7],components:{"minecraft:custom_name":"Hive","minecraft:bees":[],"minecraft:custom_data":{a:2}}}`,
		`bee_nest[honey_level=1]{bees:[{entity_data:{id:"bee",Health:4f,Pos:[0d,1d,2d]},ticks_in_hive:10,min_ticks_in_hive:3}],components:{"minecraft:block_state":{waterlogged:"true"},"minecraft:custom_name":"Wall"}}`,
	}
}

func TestPickHiveFieldsParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveFields", hiveFieldsInputs(), 0, "2879e374809018de7a67c5d189b9caef0ca4fb56c785aca6c4a4530a47662dd8")
}

func TestPickHiveFieldsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveFieldsData", hiveFieldsInputs(), 1, "a8ae5763e3fb92923e0abd958e12d08296301325782060299294948f0298f57d")
}

func TestPlaceAndPickHiveParity(t *testing.T) {
	inputs := []string{
		`beehive`,
		`bee_nest`,
		`beehive[bees=[]]`,
		`beehive[!bees]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`beehive[bees=[{entity_data:{id:"cow"},ticks_in_hive:23,min_ticks_in_hive:450}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200},{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200},{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200},{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`beehive[block_state={honey_level:"2"}]`,
		`beehive[block_state={honey_level:"2"},bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}],block_state={honey_level:"2"}]`,
		`beehive[block_entity_data={id:"beehive",bees:[{entity_data:{id:"cow"},ticks_in_hive:23,min_ticks_in_hive:450}],flower_pos:[I;2,4,8]}]`,
		`bee_nest[block_entity_data={id:"beehive",bees:[{entity_data:{id:"cow"},ticks_in_hive:23,min_ticks_in_hive:450}],flower_pos:[I;2,4,8]},bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`bee_nest[block_entity_data={id:"beehive",bees:[{entity_data:{id:"cow"},ticks_in_hive:23,min_ticks_in_hive:450}],flower_pos:[I;2,4,8]},bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}],block_state={honey_level:"2"}]`,
		`beehive[block_entity_data={id:"beehive",bees:[{entity_data:{id:"cow"},ticks_in_hive:23,min_ticks_in_hive:450}],flower_pos:[I;2,4,8]},block_state={honey_level:"2"},custom_data={k:1},custom_name="Demo",repair_cost=3]`,
		`beehive[custom_name="Hive",repair_cost=1,bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}],custom_data={demo:3}]`,
		`bee_nest[block_state={honey_level:"5",facing:"west"},custom_name="Five",bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`beehive[block_state={honey_level:"9"},bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Age:-4,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:200}],block_entity_data={id:"skull",flower_pos:[I;1,2,3]}]`,
		`beehive[block_state={honey_level:"0"},bees=[{entity_data:{id:"bee"},ticks_in_hive:11,min_ticks_in_hive:1}]]`,
	}
	runPlacedBlockRepicks(t, "HiveRepick", inputs, "9e590a2f20412946ea5a87cc1b545310443cef33365411764eb6eb89aa7ab7d8")
}

func hiveMergeInputs() []string {
	return []string{
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"0"}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"0"},"minecraft:custom_name":"Honey"}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{}}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{q:"Q",a:"A"}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"1",facing:"east"}}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:0}}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"block_state":{honey_level:"1"}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:bees":[],"minecraft:custom_name":"X","minecraft:block_state":{honey_level:"0"}}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:bees":[{entity_data:{id:"cow"},ticks_in_hive:4,min_ticks_in_hive:0}]}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_entity_data":{id:"skull",note_block_sound:"bell"}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:custom_name":"Named","minecraft:block_entity_data":{id:"beehive",future:1},"minecraft:repair_cost":2}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:custom_data":{x:3},"minecraft:block_state":{honey_level:"0"},"minecraft:block_entity_data":{id:"beehive",flower_pos:[I;8,9,10]}}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_entity_data":{id:"missing",flower_pos:[I;1,2,3]}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"3"},"minecraft:custom_name":"High","minecraft:repair_cost":7}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"1"},"minecraft:bees":[],"minecraft:custom_data":{x:1}}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"0"},"minecraft:bees":[{}]},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:bees":[{entity_data:{id:"missing"},ticks_in_hive:1,min_ticks_in_hive:2}]}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:bees":[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:2},{}]}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:bees":[{}],"minecraft:custom_name":"Name"},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:custom_name":"X","minecraft:repair_cost":0}}`,
		`beehive[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:custom_name":"X","minecraft:level":1}}`,
		`bee_nest[honey_level=5]{flower_pos:[I;3,5,7],components:{"minecraft:block_state":{honey_level:"1"},"minecraft:bees":{}},bees:[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:200}]}`,
	}
}

func TestPickHiveMergeParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveMerge", hiveMergeInputs(), 0, "194473085520417524d9d9e7a82acf945944c0c606f46e7b525b10e97890e57e")
}
func TestPickHiveMergeWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "HiveMergeTag", hiveMergeInputs(), 1, "563fbaafa4b906ef00f85742601730b2386b95270264dedd25cd9221b3070c1d")
}
