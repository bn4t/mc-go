//go:build blackbox

package blackbox

import "testing"

func TestNestedBundleTemplatesParity(t *testing.T) {
	var inputs []string
	for _, depth := range []int{1, 2, 6, 9, 12, 14, 15, 16, 17, 18, 20, 28, 30, 31, 32, 33, 40, 48, 56, 64} {
		v := `{id:"stone",components:{custom_data:{q:1,a:2}}}`
		for range depth - 1 {
			v = `{id:"bundle",components:{bundle_contents:[` + v + `]}}`
		}
		inputs = append(inputs, "bundle[bundle_contents=["+v+"]]")
	}
	runStorageCommandCases(t, "TallBundles", inputs, "38ae5ac47b112de4ecfe8875e1053ed059b474d1f772979df96b86592cec0600")
}

func TestRejectedMixedBundleComponentsParity(t *testing.T) {
	inputs := []string{
		`bundle[bundle_contents=[{id:"bundle",components:{dummy:1,custom_data:{q:1}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{custom_data:{q:1},bad:2,foo:1}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{max_stack_size:500,custom_data:{q:1}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{max_stack_size:500,repair_cost:-1}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{"a:1":4,"a:2":5}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{"a?":1}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{"!max_stack_size":true,custom_name:"ab"}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{custom_data:"bad",bees:2,custom_name:"Another"}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{block_state:1,custom_data:{q:1},foo:1}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{bundle_contents:true,custom_name:"Q"}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{bundle_contents:[{id:"stone",count:-2}],custom_data:{a:1}}}]]`,
	}
	runRejectedStorageCommands(t, "BadMixPacks", inputs, "1fb8c2a5b051174e4665ead4fbdd2a99952b76f8e6d49b42b781ac3ae03c6a6b")
}

func runItemTemplateReplies(t *testing.T, actor string, inputs []string, digest string) {
	t.Helper()
	runEntityReach(t, actor, func(m *entityReachProbe) {
		var rows []string
		for i, input := range inputs {
			m.command("clear @s")
			rows = append(rows, hiveItemReply(m, i, "item replace entity @s weapon.mainhand with "+input))
		}
		checkHiveRows(m.t, "item templates", rows, digest)
	})
}

func TestBundleTemplatesParity(t *testing.T) {
	inputs := []string{
		`bundle[bundle_contents=[{id:"light",components:{"minecraft:block_state":{level:"15"}}}]]`,
		`bundle[bundle_contents=[{id:"beehive",components:{"minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"!minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=["stone"]]`,
		`bundle[bundle_contents=["dirt","coal"]]`,
		`bundle[bundle_contents=["stone",{id:"gold_nugget",count:3}]]`,
		`bundle[bundle_contents=[{id:"stone"}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1}]]`,
		`bundle[bundle_contents=[{id:"stone",count:2}]]`,
		`bundle[bundle_contents=[{id:"stone",count:64}]]`,
		`bundle[bundle_contents=[{id:"diamond_axe",count:1}]]`,
		`bundle[bundle_contents=[{id:"stone",count:true}]]`,
		`bundle[bundle_contents=[{id:"stone",count:2.5}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"!minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"!minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"minecraft:bees":[]}}]]`,
		`bundle[bundle_contents=[{id:"beehive",count:1,components:{"!minecraft:bees":{}}}]]`,
		`bundle[bundle_contents=[{id:"decorated_pot",count:1,components:{"minecraft:pot_decorations":["brick"]}}]]`,
		`bundle[bundle_contents=[{id:"barrel",count:1,components:{"minecraft:container":[]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:block_state":{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",count:1,components:{"minecraft:bundle_contents":[{id:"bee_nest",components:{"minecraft:block_state":{honey_level:"0"}}}]}}]]`,
		`bundle[bundle_contents=[{id:"chest",count:1,components:{"minecraft:container":[{slot:7,item:"stone"}]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:70,components:{"minecraft:max_stack_size":85}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:custom_name":"Tag","minecraft:custom_data":{a:1}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"minecraft:custom_name":"Tag","minecraft:block_state":{honey_level:"3"},"minecraft:bees":[]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:bundle_contents":[]}}]]`,
		`bundle[bundle_contents=[{id:"bundle"}]]`,
		`bundle[bundle_contents=[{id:"shulker_box",count:1}]]`,
		`bundle[bundle_contents=[{id:"honeycomb",count:64},{id:"stone",count:2}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1},{id:"stone",count:3}]]`,
		`bundle[bundle_contents=[{id:"white_bundle",count:1,components:{"minecraft:bundle_contents":["stone","sand"]}}]]`,
		`bundle[bundle_contents=[]]`,
		`bundle[!bundle_contents]`,
		`stone[!bundle_contents]`,
		`stone[bundle_contents=[]]`,
		`chest[container=[{slot:1,item:{id:"bundle",components:{"minecraft:bundle_contents":[]}}}]]`,
	}
	runItemTemplateReplies(t, "BundleProps", inputs, "8e0e90bf3b09dc08294f9fa387b581bde77354fc03a44f5081db495e38e7dcbd")
}

func TestRejectedBundleTemplatesParity(t *testing.T) {
	inputs := []string{
		`bundle[bundle_contents=[{id:"stone",count:65}]]`,
		`bundle[bundle_contents=[{id:"stone",count:99}]]`,
		`bundle[bundle_contents=[{id:"stone",count:100}]]`,
		`bundle[bundle_contents=[{id:"air"}]]`,
		`bundle[bundle_contents=[{id:"cost"}]]`,
		`bundle[bundle_contents=[{id:"stone",count:0}]]`,
		`bundle[bundle_contents=[{id:"stone",count:-1}]]`,
		`bundle[bundle_contents=[{id:"diamond_axe",count:2}]]`,
		`bundle[bundle_contents=[{id:"stone",count:false}]]`,
		`bundle[bundle_contents=[{id:"stone",count:"2"}]]`,
		`bundle[bundle_contents=[{id:"stone",count:5,components:{"minecraft:max_stack_size":4}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:block_state":{wrong:1}}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"fakekey":{v:"v"}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",count:2}]]`,
		`bundle[bundle_contents=[{}]]`,
		`bundle[bundle_contents=[4]]`,
		`bundle[bundle_contents=[{name:"stone"}]]`,
		`bundle[bundle_contents=1]`,
		`bundle[bundle_contents={}]`,
		`bundle[bundle_contents=[],!bundle_contents]`,
		`bundle[bundle_contents=[],bundle_contents=[]]`,
	}
	runRejectedStorageCommands(t, "BadPackValues", inputs, "cc32652cd91b3b2c9106315344ac6f51dd4cdbb27c440a0ed24eaeb76ba63a8c")
}

func TestBundleValuesParity(t *testing.T) {
	inputs := []string{
		`bundle[bundle_contents=[{id:"stone",components:{}}]]`,
		`bundle[bundle_contents=[{id:"dirt",a:1,extra:{}}]]`,
		`bundle[bundle_contents=[{id:"iron_axe",count:1.9f}]]`,
		`bundle[bundle_contents=[{id:"stone",count:3.99d}]]`,
		`bundle[bundle_contents=[{id:"stone",count:4294967297l}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"!max_stack_size":{}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{block_state:{a:"x",b:"y",q:"z"}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",components:{"minecraft:bees":[{entity_data:{id:"bee",q:1,a:9},ticks_in_hive:12,min_ticks_in_hive:15}]}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{"!bundle_contents":{}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{bundle_contents:[{id:"stone",count:65}]}}]]`,
		`bundle[bundle_contents=[{id:"barrel",components:{container:[{slot:255,item:"gold_ingot"}]}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{custom_data:{q:1,a:2},custom_name:"Pack",block_state:{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"minecraft:custom_name":"Pack","minecraft:custom_data":{q:1,a:2},"minecraft:block_state":{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=["gold_ingot",{id:"stone"},"dirt",{id:"granite",count:4}]]`,
	}
	runItemTemplateReplies(t, "CarryCase", inputs, "cd9a5e5115612c04b43d5207b2b40e27cb960339076d6ac71c801f2fd6441b72")
}

func TestRejectedBundleValuesParity(t *testing.T) {
	inputs := []string{
		`bundle[bundle_contents=["air"]]`,
		`bundle[bundle_contents=["bogus"]]`,
		`bundle[bundle_contents=[""]]`,
		`bundle[bundle_contents=["XX"]]`,
		`bundle[bundle_contents=["mc:stone"]]`,
		`bundle[bundle_contents=["wo ol"]]`,
		`bundle[bundle_contents=[{id:4}]]`,
		`bundle[bundle_contents=[{id:[]}]]`,
		`bundle[bundle_contents=[{id:{}}]]`,
		`bundle[bundle_contents=[{id:""}]]`,
		`bundle[bundle_contents=[{id:"UP"}]]`,
		`bundle[bundle_contents=[{id:"wo ol"}]]`,
		`bundle[bundle_contents=[{id:"mc:stone"}]]`,
		`bundle[bundle_contents=[{id:"stone",components:5}]]`,
		`bundle[bundle_contents=[{id:"stone",components:[]}]]`,
		`bundle[bundle_contents=[{id:"stone",components:"name"}]]`,
		`bundle[bundle_contents=[{id:"stone",count:-0.5f}]]`,
		`bundle[bundle_contents=[{id:"stone",count:2,components:{"!max_stack_size":{}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{max_stack_size:0}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{max_stack_size:100}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{block_state:1}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{custom_name:"A",fake_key:42}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{fake_key:1,bogus_key:2}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{block_state:{a:1,q:2}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"!block_state":123}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"!bees":1}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{bees:[{}]}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{bundle_contents:[{id:"stone",count:-1}]}}]]`,
		`bundle[bundle_contents=["air","bogus"]]`,
		`bundle[bundle_contents=[{id:"bogus"},{id:"stone",count:0}]]`,
	}
	runRejectedStorageCommands(t, "BadMorePacks", inputs, "47be4a7cae00af21a617c6b6d57d2a2144140b0822fa8421262204ad5672fb0a")
}

func TestCustomDataOrderParity(t *testing.T) {
	inputs := []string{
		`stone[custom_data={}]`,
		`stone[custom_data={a:1,q:2}]`,
		`stone[custom_data={q:2,a:1}]`,
		`stone[custom_data={q:2,a:1,q:7}]`,
		`stone[custom_data={a:1,q:2,a:7}]`,
		`stone[custom_data={q:2,a:1,p:8,y:4}]`,
		`stone[custom_data={z:{q:2,a:1},f:[{a:3,q:4},{q:2,a:1}]}]`,
		`stone[custom_data={z:[{q:2,a:1},{q:3,a:2}]}]`,
		`stone[custom_data={z:[{a:1,q:2},{a:2,q:3}]}]`,
		`stone[custom_data={q:{q:1,a:2},a:{q:3,a:4}}]`,
		`stone[custom_data={tag:{'Aa':1,'BB':2},data:{'BB':3,'Aa':4}}]`,
		`stone[custom_data={Aa:1,BB:2}]`,
		`stone[custom_data={BB:1,Aa:2}]`,
		`stone[custom_data='{q:1,a:2}']`,
		`stone[custom_data='{custom:{q:2,a:1}}']`,
		`stone[custom_data={q:1b,a:2s}]`,
		`stone[custom_data={q:[I;5,2],a:[L;4L,1L]}]`,
		`stone[custom_data={q:[B;2b,-1b],a:{q:7,a:5}}]`,
		`barrel[container=[{slot:0,item:{id:'stone',components:{custom_data:{q:2,a:1}}}}]]`,
		`bee_nest[custom_data={q:8,a:5},block_state={q:"1",a:"2"}]`,
		`stone[custom_data={q:4,a:5},custom_name='Display']`,
		`paper[custom_name='Note',custom_data={q:4,a:3}]`,
	}
	runItemTemplateReplies(t, "CarryOrder", inputs, "079f2efa9548b369cc58b1b3f8660512ec990fb9082202c96fe450e322d2834d")
}
