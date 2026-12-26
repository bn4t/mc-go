//go:build blackbox

package blackbox

import "testing"

func bannerFormsInputs() []string {
	return []string{
		`white_banner{CustomName:"Flag",patterns:[{pattern:"minecraft:stripe_bottom",color:"red"},{pattern:"minecraft:cross",color:"blue"}]}`,
		`blue_wall_banner{patterns:[{pattern:"minecraft:circle",color:"white"}]}`,
		`red_banner{CustomName:{text:"Red",italic:1b}}`,
		`white_banner{CustomName:"Flag",patterns:[{pattern:"minecraft:cross",color:"blue"}]}`,
		`white_banner`,
		`red_wall_banner`,
		`blue_banner{patterns:[]}`,
		`white_banner{CustomName:"Old",custom_name:"Alt",base_color:"yellow",Patterns:[{Pattern:"cross",Color:3}]}`,
		`light_blue_banner{patterns:[{pattern:"stripe_left",color:"magenta"}]}`,
		`cyan_banner{patterns:[{pattern:"unknown",color:"red"}]}`,
		`gray_banner{patterns:[{pattern:"cross",color:"bad"}]}`,
		`orange_banner{patterns:[{pattern:"border",color:"pink"},{pattern:"bad",color:"blue"},{pattern:"stripe_bottom",color:"gray"}]}`,
		`lime_wall_banner{CustomName:{text:"Nice",color:"gold"},patterns:[{pattern:"minecraft:stripe_bottom",color:"light_blue"}]}`,
		`magenta_banner{patterns:[{pattern:"gradient",color:"light_gray"},{pattern:"circle",color:"cyan"},{pattern:"flower",color:"black"},{pattern:"creeper",color:"lime"},{pattern:"mojang",color:"magenta"},{pattern:"flow",color:"blue"},{pattern:"guster",color:"red"}]}`,
		`black_banner{components:{"minecraft:custom_name":"Tag","minecraft:banner_patterns":[{pattern:"cross",color:"red"}]}}`,
		`brown_banner{patterns:[{pattern:"cross",color:"red"}],CustomName:"Custom",components:{"minecraft:custom_name":"Other","minecraft:banner_patterns":[{pattern:"border",color:"cyan"}]}}`,
		`yellow_banner{CustomName:"",patterns:[{pattern:"minecraft:small_stripes",color:"black"}]}`,
		`pink_banner{CustomName:{text:"Label",italic:0b,bold:1b},patterns:[{pattern:"base",color:"green"}]}`,
		`purple_banner{CustomName:{text:"Flag",extra:[{text:" two",bold:1b}]},patterns:[{pattern:"globe",color:"gray"}]}`,
		`green_banner{custom_name:"Ignored",foo:1b,patterns:[{pattern:"half_vertical"}]}`,
	}
}

func TestPickBannerParity(t *testing.T) {
	runTaggedBlockPicks(t, "BannerForms", bannerFormsInputs(), 0, "6434b34db8aafded0e92b0572cf86e55a8893ba2f33653185381e2d3f4802ea9")
}

func TestPickBannerWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "BannerFormsData", bannerFormsInputs(), 1, "6434b34db8aafded0e92b0572cf86e55a8893ba2f33653185381e2d3f4802ea9")
}

func bannerTagsInputs() []string {
	return []string{
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"One",components:{"minecraft:custom_name":"Separate"}}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"Two",components:{"minecraft:banner_patterns":[{pattern:"cross",color:"blue"}]}}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"Three",components:{"minecraft:banner_patterns":[{pattern:"cross",color:"blue"}],"minecraft:custom_name":"Other"}}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"Four",components:{"minecraft:custom_name":"Other","minecraft:banner_patterns":[{pattern:"cross",color:"blue"}]}}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"Five",components:{"minecraft:custom_data":{a:1},"minecraft:repair_cost":3}}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],components:{"minecraft:custom_name":"Tag"}}`,
		`white_banner{CustomName:"Seven",components:{"minecraft:banner_patterns":[{pattern:"cross",color:"blue"}]}}`,
		`white_banner{components:{"minecraft:custom_data":{a:2},"minecraft:repair_cost":3,"minecraft:custom_name":"Tag"}}`,
		`white_banner{CustomName:{text:"Flat"},patterns:[{pattern:"minecraft:cross",color:"minecraft:blue"}]}`,
		`white_banner{CustomName:'{"text":"Literal"}',patterns:[{pattern:"minecraft:circle",color:"blue"}]}`,
		`white_banner{CustomName:{text:"",color:"red"}}`,
		`white_banner{CustomName:{color:"gold"}}`,
		`white_banner{CustomName:22,patterns:[{pattern:"bad",color:"black"},{pattern:"flower",color:"yellow"}]}`,
		`white_banner{CustomName:"Name",foo:5b,patterns:[{pattern:"cross",color:"blue",extra:3b}]}`,
	}
}

func TestPickBannerFieldsParity(t *testing.T) {
	runTaggedBlockPicks(t, "BannerTags", bannerTagsInputs(), 0, "6eef06ec86fb4df5043d1f43e6ceef83714b26b0e7ef40bfd94513ed80e2df12")
}

func TestPickBannerFieldsWithDataParity(t *testing.T) {
	runTaggedBlockPicks(t, "BannerTagsData", bannerTagsInputs(), 1, "6eef06ec86fb4df5043d1f43e6ceef83714b26b0e7ef40bfd94513ed80e2df12")
}

func TestPlaceAndPickBannerParity(t *testing.T) {
	inputs := []string{
		`white_banner`,
		`blue_banner[banner_patterns=[{pattern:"cross",color:"blue"},{pattern:"stripe_top",color:"yellow"}]]`,
		`white_banner[custom_name="Shown",banner_patterns=[{pattern:"cross",color:"blue"},{pattern:"stripe_top",color:"yellow"}]]`,
		`yellow_banner[block_entity_data={id:"banner",patterns:[{pattern:"circle",color:"white"}],CustomName:"Inner"}]`,
		`pink_banner[block_entity_data={id:"banner",patterns:[{pattern:"circle",color:"white"}],CustomName:"Inner"},banner_patterns=[{pattern:"cross",color:"blue"},{pattern:"stripe_top",color:"yellow"}],custom_name="Outer"]`,
		`blue_banner[block_entity_data={id:"shelf",CustomName:"Inner"}]`,
		`red_banner[custom_name={text:"Red",color:"gold"},custom_data={a:1}]`,
		`magenta_banner[custom_name="",banner_patterns=[{pattern:"cross",color:"blue"},{pattern:"stripe_top",color:"yellow"}]]`,
		`green_banner[container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:{id:"bread",count:4}}],container_loot={loot_table:"demo:table",seed:-4L}]`,
		`black_banner[banner_patterns=[]]`,
	}
	runPlacedBlockRepicks(t, "BannerPlace", inputs, "e55fdab0dd67328fcc377f7322a5534b1081fb535ba0be9e4166d4e1f293fdb8")
}
