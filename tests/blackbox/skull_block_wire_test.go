//go:build blackbox

package blackbox

import "testing"

func skullPickInputs() []string {
	return []string{
		`player_head{profile:{name:"Player"},custom_name:"Named",note_block_sound:"minecraft:entity.cat.ambient"}`,
		`player_head{profile:{name:"Player"}}`,
		`creeper_head{note_block_sound:"minecraft:block.note_block.harp",custom_name:"Creeper"}`,
		`player_head`,
		`player_wall_head{profile:"Probe"}`,
		`skeleton_skull{profile:{name:"Owner"}}`,
		`player_head{SkullOwner:"Owner",CustomName:"Upper",NoteBlockSound:"demo:sound"}`,
		`player_head{note_block_sound:"block.note_block.harp",custom_name:{text:"Key",bold:1b}}`,
		`dragon_wall_head{custom_name:"Named",note_block_sound:"demo:bass"}`,
		`creeper_head{profile:{name:"Player"},note_block_sound:"bad id"}`,
		`player_head{custom_name:""}`,
		`player_head{profile:{id:[I;1,2,3,4]}}`,
		`player_head{profile:{name:"Profile",id:[I;1,2,3,4]}}`,
		`player_head{profile:{}}`,
		`player_head{profile:{name:"",id:[I;0,0,0,0]}}`,
		`player_head{profile:{name:"a b"}}`,
		`player_head{profile:{name:"MoreThanSixteenCharacters"}}`,
		`player_head{profile:{name:"User",properties:[{name:"label",value:"text"}]}}`,
		`player_head{profile:{name:"User",id:[I;1,2,3,4],properties:[{name:"one",value:"val",signature:"signed"},{name:"two",value:"more"}]}}`,
		`player_head{profile:{properties:[{name:"textures",value:"abc"}]}}`,
		`wither_skeleton_wall_skull{custom_name:{color:"blue"},note_block_sound:"meow"}`,
		`piglin_head{custom_name:"Pick",components:{"minecraft:custom_data":{a:2},"minecraft:repair_cost":3}}`,
		`player_head{components:{"minecraft:profile":{name:"Alt"},"minecraft:custom_name":"Other","minecraft:note_block_sound":"demo:bass"}}`,
		`player_head{profile:{name:"Real"},custom_name:"Actual",note_block_sound:"demo:other",components:{"minecraft:profile":{name:"Alt"},"minecraft:custom_name":"Other","minecraft:note_block_sound":"demo:bass"}}`,
	}
}

func TestPickSkullParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullPick", skullPickInputs(), 0, "16d4588a63b5653ffd3067be3adc65a304595022f74e802f531bcacfe5099483")
}

func TestPickSkullWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullPickData", skullPickInputs(), 1, "7caadbed26c3bb69bd423dce198af3773784ee0d6cd8f5b7992e2e01e8598626")
}

func skullFieldsInputs() []string {
	return []string{
		`player_head{profile:{name:"Probe",texture:"demo:a",model:"wide",cape:"demo:b",elytra:"demo:c"}}`,
		`player_head{profile:{name:"Hero",id:[I;1,-2,3,-4],texture:"demo:a",cape:"demo:b",elytra:"demo:c",model:"slim"}}`,
		`player_head{profile:{name:"Mine",properties:{textures:["abc","def"]}}}`,
		`player_head{profile:{id:[I;1,2,3],name:"Guest"}}`,
		`player_head{profile:{name:"Queue",properties:[{name:"z",value:"Z"},{name:"a",value:"A"},{name:"z",value:"Other"}]}}`,
		`player_head{profile:{name:"Test",model:"old"},custom_name:"Guard"}`,
		`skeleton_skull{custom_name:{text:"Bones",bold:1b,italic:0b}}`,
		`dragon_head{note_block_sound:"",custom_name:{text:""}}`,
		`piglin_head{profile:{name:"Any"},components:{"minecraft:custom_name":"C","minecraft:custom_data":{x:1}}}`,
		`player_head{profile:{name:"A"},custom_name:"B",components:{"minecraft:profile":"C","minecraft:repair_cost":5}}`,
		`player_head{profile:{name:"A"},custom_name:"B",note_block_sound:"note",components:{"minecraft:custom_data":{x:1},"minecraft:profile":{name:"Alt"},"minecraft:note_block_sound":"demo:no"}}`,
		`player_head{profile:"Short",note_block_sound:"bad id",custom_name:123}`,
		`zombie_wall_head{custom_name:{translate:"block.minecraft.zombie_head",color:"red"},note_block_sound:"note"}`,
		`skeleton_wall_skull{profile:{texture:"test:one"},custom_name:"Wall"}`,
		`player_wall_head{custom_name:{text:"Title",extra:[{text:"Bold",bold:1b}]},note_block_sound:"demo:bell",profile:{id:[I;1,2,3,4]}}`,
		`wither_skeleton_skull{profile:{name:"Guest",id:[I;5,2,-1,7]},custom_name:"Full",components:{"minecraft:repair_cost":2}}`,
	}
}

func TestPickSkullFieldsParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullFields", skullFieldsInputs(), 0, "4dffa873567efd2571f172eb1eb3637044042ab91c724e77aa8cd101def866f7")
}

func TestPickSkullFieldsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullFieldsData", skullFieldsInputs(), 1, "699cb0864376c229e5b8093f7a99af9a1ae50b07549d557f1fe6c2b2a580d1ac")
}

func TestPlaceAndPickSkullParity(t *testing.T) {
	inputs := []string{
		`player_head`,
		`player_head[profile="Guest"]`,
		`player_head[custom_name="Label"]`,
		`player_head[note_block_sound="demo:note"]`,
		`player_head[profile={name:"Guest"},custom_name="Label",note_block_sound="demo:note"]`,
		`player_head[profile={name:"Guest",id:[I;1,2,3,4]},custom_data={a:1},repair_cost=2]`,
		`skeleton_skull[profile="Guest",custom_name="S",note_block_sound="bass"]`,
		`zombie_head[custom_name="First",note_block_sound="note"]`,
		`creeper_head[block_entity_data={id:"skull",profile:{name:"Guest"},custom_name:"Inner",note_block_sound:"demo:one"}]`,
		`player_head[block_entity_data={id:"skull",profile:{name:"Guest"},custom_name:"Inner",note_block_sound:"demo:one"},profile="Real",custom_name="Outer"]`,
		`player_head[profile={name:"Probe",texture:"demo:one",cape:"demo:cape",elytra:"demo:flight",model:"slim"}]`,
		`piglin_head[profile={id:[I;2,3,4,5]},container=[{slot:1,item:"stone"}]]`,
		`dragon_head[custom_name={text:"Dragon",italic:1b},note_block_sound="block.note_block.harp"]`,
	}
	runPlacedBlockRepicks(t, "HeadPlacement", inputs, "7a08d5f77522b5f957ff33172151078607c75167924b54a2e7c78834d814f15a")
}

func skullInvalidInputs() []string {
	return []string{
		`player_head{profile:{name:3}}`,
		`player_head{profile:{name:"invalid name"}}`,
		`player_head{profile:{name:"Guest",properties:[{name:"a"}]}}`,
		`player_head{profile:{name:"Guest",properties:3}}`,
		`player_head{profile:{name:"Guest",properties:{a:"abc"}}}`,
		`player_head{profile:{name:"Guest",model:1}}`,
		`player_head{profile:{name:"Guest",texture:"bad :"}}`,
		`player_head{profile:{name:"Guest",cape:5}}`,
		`player_head{profile:{name:"Guest",texture:"bad :",model:"slim",cape:"hint"}}`,
		`player_head{profile:{name:"Guest",model:"other",elytra:"demo:wing"}}`,
		`player_head{profile:{name:"Guest",properties:[{name:"a",value:"abc",signature:4}]}}`,
		`player_head{profile:{name:"Guest",id:[I;1,2]}}`,
		`player_head{profile:{name:"invalid name",id:[I;1,2,3,4]}}`,
		`player_head{profile:{name:"",model:"old"}}`,
		`player_head{profile:{name:"Guest",id:42}}`,
		`player_head{profile:{name:"Guest",id:[I;1,2,3,4],model:"old",properties:[{name:"a",value:"ok"}]}}`,
		`player_head{profile:{model:"other"}}`,
		`player_head{profile:{texture:"bad id"}}`,
		`player_head{components:{"minecraft:profile":{name:"Guest",model:"old"}}}`,
		`player_head{components:{"minecraft:custom_data":{a:1},"minecraft:note_block_sound":3}}`,
	}
}

func TestPickSkullInvalidParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullInvalid", skullInvalidInputs(), 0, "69029cf8cf4407f3d22f0f5b333f4afe2f298c182a094359851dada836b0aba8")
}

func TestPickSkullInvalidWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "SkullInvalidData", skullInvalidInputs(), 1, "a53c356dbf06745386045873c72032b118195304d728139eeb2d38c655b48064")
}

func TestSkullUpdatesParity(t *testing.T) {
	inputs := []string{
		`player_head`,
		`player_head{profile:{name:"Player"},custom_name:"Named",note_block_sound:"minecraft:entity.cat.ambient"}`,
		`creeper_head{note_block_sound:"minecraft:block.note_block.harp",custom_name:"Creeper"}`,
		`skeleton_skull{profile:{name:"Owner"}}`,
		`player_head{note_block_sound:"block.note_block.harp",custom_name:{text:"Key",bold:1b}}`,
		`player_head{profile:{id:[I;1,2,3,4]}}`,
		`player_head{profile:{name:"Profile",id:[I;1,2,3,4]}}`,
		`player_head{profile:{}}`,
		`player_head{profile:{name:"User",properties:[{name:"label",value:"text"}]}}`,
		`player_head{profile:{name:"User",id:[I;1,2,3,4],properties:[{name:"one",value:"val",signature:"signed"},{name:"two",value:"more"}]}}`,
		`piglin_head{custom_name:"Pick",components:{"minecraft:custom_data":{a:2},"minecraft:repair_cost":3}}`,
		`player_head{profile:{name:"Real"},custom_name:"Actual",note_block_sound:"demo:other",components:{"minecraft:profile":{name:"Alt"},"minecraft:custom_name":"Other","minecraft:note_block_sound":"demo:bass"}}`,
		`player_head{profile:{name:"Probe",texture:"demo:a",model:"wide",cape:"demo:b",elytra:"demo:c"}}`,
		`player_head{profile:{name:"Hero",id:[I;1,-2,3,-4],texture:"demo:a",cape:"demo:b",elytra:"demo:c",model:"slim"}}`,
		`player_head{profile:{name:"Mine",properties:{textures:["abc","def"]}}}`,
		`player_head{profile:{name:"Queue",properties:[{name:"z",value:"Z"},{name:"a",value:"A"},{name:"z",value:"Other"}]}}`,
		`skeleton_skull{custom_name:{text:"Bones",bold:1b,italic:0b}}`,
		`dragon_head{note_block_sound:"",custom_name:{text:""}}`,
	}
	runStorageUpdates(t, "SkullUpdates", inputs, "7b64736695d7d5627bc13275659ce1bcd51a66742ac8aedcaa5405078a25cfcf")
}
