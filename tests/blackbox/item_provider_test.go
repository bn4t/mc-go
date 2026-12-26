//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func installNumberSources(m *entityReachProbe) {
	m.command("scoreboard objectives add modvalue dummy")
	m.command("scoreboard players set @s modvalue 13")
	m.command("scoreboard players set Fixed modvalue 21")
	m.command("data merge storage demo:stuff {n:12,l:8L,m:6.8f,d:7.9d,nested:{v:14s},str:'9',list:[4,17],a:[I;11],bool:true}")
}

func TestItemFunctionIDParity(t *testing.T) {
	var cases []countCase

	// Quoted and bare function ids in compounds and lists. Unquoted namespaces reach the grammar error first.
	for _, value := range []string{
		`{function:bogus}`, `[{function:bogus}]`, `{function:bogus,count:2}`, `{function:'bogus'}`,
		`[{function:'bogus'}]`, `{function:'bogus',count:2}`, `{function:'minecraft:bogus'}`,
		`[{function:'minecraft:bogus'}]`, `{function:'minecraft:bogus',count:2}`,
		`{function:'other:bogus'}`, `[{function:'other:bogus'}]`, `{function:'other:bogus',count:2}`,
		`{function:'INVALID'}`, `[{function:'INVALID'}]`, `{function:'INVALID',count:2}`,
		`{function:'bad key'}`, `[{function:'bad key'}]`, `{function:'bad key',count:2}`,
		`{function:'minecraft:x'}`, `[{function:'minecraft:x'}]`, `{function:'minecraft:x',count:2}`,
		`{function:minecraft:x}`, `[{function:minecraft:x}]`, `{function:minecraft:x,count:2}`,
		`{function:'x'}`, `[{function:'x'}]`, `{function:'x',count:2}`, `{function:''}`,
		`[{function:''}]`, `{function:'',count:2}`, `{function:'not_real'}`, `[{function:'not_real'}]`,
		`{function:'not_real',count:2}`, `{function:'minecraft:unknown'}`,
		`[{function:'minecraft:unknown'}]`, `{function:'minecraft:unknown',count:2}`,
		`{function:'bad:set_count'}`, `[{function:'bad:set_count'}]`,
		`{function:'bad:set_count',count:2}`, `{function:'bad:sequence'}`,
		`[{function:'bad:sequence'}]`, `{function:'bad:sequence',count:2}`, `{function:1}`,
		`[{function:1}]`, `{function:1,count:2}`, `{function:{}}`, `[{function:{}}]`,
		`{function:{},count:2}`, `{function:'set_count'}`, `[{function:'set_count'}]`,
		`{function:'set_count',count:2}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}

	// Function list types and condition diagnostics.
	for _, value := range []string{
		`{function:'sequence',functions:1}`, `[{function:'sequence',functions:1}]`,
		`{function:'set_count',count:{type:'bad:constant',value:1}}`,
		`{function:'set_count',count:{type:'constant',value:'a',min:3,max:3}}`,
		`{function:'set_count',count:{type:'uniform',min:'1',max:'4'}}`,
		`{function:'set_count',count:{type:'score',target:'this',score:1,scale:'x'}}`,
		`{function:'set_count',count:{type:'storage',storage:'other',path:'p.'}}`,
		`{function:'set_count',count:8,conditions:[{condition:'BAD'}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'random_chance',chance:'bad'}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'inverted',term:{condition:'unknown'}}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'random_chance'}],add:'bad'}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "NameCheck", cases, "12178528acfe0816f4528b78188078dee568d031da61b12975f804ee107aef97")
}

func TestItemNumberFormsParity(t *testing.T) {
	var cases []countCase

	// Provider alternatives, required fields and nonrandom endpoints.
	for _, value := range []string{
		`{type:'sum'}`, `{type:'sum',values:[]}`, `{type:'sum',values:[1,2,3]}`,
		`{type:'sum',terms:[2,3]}`, `{type:'sum',summands:[2,3]}`, `{type:'sum',values:[1.5,1.5]}`,
		`{type:'sum',values:[0.4,0.4,0.4]}`, `{type:'sum',values:[{type:'constant',value:3},2]}`,
		`{type:'sum',values:'error'}`, `{type:'storage'}`,
		`{type:'score',target:'this',score:'objective'}`, `{type:'score',target:'this'}`,
		`{type:'score',score:'objective'}`, `{type:'score',target:'foo',score:'objective'}`,
		`{type:'enchantment_level'}`, `{type:'environment_attribute'}`,
		`{type:'uniform',min:2.5f,max:2.5f}`, `{type:'binomial',n:-1,p:1}`,
		`{type:'binomial',n:2.5f,p:1f}`, `{type:'binomial',n:5,p:2}`, `{type:'binomial',n:5,p:-1f}`,
		`{type:'binomial',n:'s',p:'t'}`, `{type:'uniform',min:9,max:4}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s}`, value)})
	}

	// Observe the intermediate signed limit through the next addition.
	for _, value := range []string{
		`{type:'constant',value:6}`, `{type:'uniform',min:8,max:8}`, `{min:2.5}`, `{max:2.5}`, `1.5`,
		`-1.5`, `-0.5`, `0.49999997`, `-2147483649L`, `4294967297L`, `1e80`, `{min:0,max:-3}`,
		`{min:5,max:1}`, `{min:5,max:5}`, `{min:-4,max:-6}`, `{min:'1',max:'3'}`,
	} {
		cases = append(cases, countCase{`stone 4`, fmt.Sprintf(`[{function:"limit_count",limit:%s},{function:"set_count",count:10,add:true}]`, value)})
	}

	// The optional add flag accepts numeric tags, including tiny fractions.
	for _, value := range []string{
		`0`, `0.25f`, `-0.25f`, `2`, `256`, `-256`, `1.0d`, `1e-40d`, `-1e-225d`, `false`, `true`,
		`'true'`,
	} {
		cases = append(cases, countCase{`iron_sword[damage=125]`, fmt.Sprintf(`{function:"set_damage",damage:0.25,add:%s}`, value)})
	}

	// Float-valued providers retain the fractional wear.
	for _, value := range []string{
		`0.25f`, `{min:0.5,max:0.5}`, `{type:'constant',value:0.25}`, `{type:'binomial',n:1,p:1}`,
		`{type:'uniform',min:0.5,max:0.5}`, `{type:'constant'}`, `{type:'unknown'}`,
	} {
		cases = append(cases, countCase{`iron_sword[damage=120]`, fmt.Sprintf(`{function:"set_damage",damage:%s}`, value)})
	}

	// The stack limit applies after all changes, including damage.
	for _, value := range []string{
		`[{function:'set_count',count:0},{function:'set_damage',damage:0.5},{function:'set_count',count:1}]`,
		`[{function:'set_count',count:12},{function:'set_damage',damage:0.5},{function:'set_count',count:-11,add:true}]`,
		`[{function:'set_damage',damage:0.1},{function:'set_count',count:0}]`,
		`[{function:'set_damage',damage:0.3},{function:'set_count',count:2}]`,
		`[{function:'set_damage',damage:0.8},{function:'set_damage',damage:-0.1,add:true}]`,
	} {
		cases = append(cases, countCase{`iron_sword[damage=20]`, value})
	}

	// Condition lists, negation, short-circuiting and nested errors.
	for _, value := range []string{
		`{condition:'random_chance',chance:{type:'constant',value:1}}`,
		`{condition:'random_chance',chance:{type:'uniform',min:0,max:0}}`,
		`{condition:'inverted',term:{condition:'killed_by_player'}}`, `{condition:'alternative'}`,
		`{condition:'all_of',terms:[{condition:'survives_explosion'},{condition:'killed_by_player'}]}`,
		`{condition:'any_of',terms:[{condition:'survives_explosion'},{condition:'killed_by_player'}]}`,
		`{condition:'inverted'}`, `{condition:'any_of'}`, `{condition:'all_of',terms:['foo']}`,
		`{condition:'inverted',term:{condition:'bogus'}}`, `{condition:5}`, `{}`, `1`,
		`'minecraft:killed_by_player'`,
		`{condition:'random_chance',chance:1f},{condition:'random_chance',chance:0f}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:4,conditions:[%s]}`, value)})
	}
	runCountModifiers(t, "MoreCounts", cases, "cc7761e712696e17259c976099d8ba2620c69d2e5b690ca992ece42664219c9c")
}

func TestItemNumberSourceParity(t *testing.T) {
	var cases []countCase

	// Sum uses each input's float value and floors the total once.
	for _, value := range []string{
		`[]`, `[1]`, `[1,2,3]`, `[1.8,1.8]`, `[0.75,0.75]`, `[0.8,0.8,0.8]`, `[1.75,2.75]`,
		`[-0.4,2.9]`, `[{type:"constant",value:3.9},{min:2.8,max:2.8}]`,
		`[2,{type:"sum",summands:[1.7,1.7]}]`, `[0.3,0.3,0.3,0.3]`, `17`, `['bad']`, `['a','b']`,
		`[{}]`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:{type:'sum',summands:%s}}`, value)})
	}

	// Context spellings and missing targets.
	for _, value := range []string{
		`{type:"score",score:"modvalue",target:"this"}`,
		`{type:"score",score:"modvalue",target:"attacker"}`,
		`{type:"score",score:"modvalue",target:"direct_attacker"}`,
		`{type:"score",score:"modvalue",target:"attacking_player"}`,
		`{type:"score",score:"modvalue",target:"target"}`,
		`{type:"score",score:"modvalue",target:"killer"}`,
		`{type:"score",score:"modvalue",target:"last_damage_player"}`,
		`{type:"score",score:"modvalue",target:"player"}`,
		`{type:"score",score:"modvalue",target:"origin"}`,
		`{type:"score",score:"modvalue",target:"other"}`,
		`{type:"score",score:"modvalue",target:"@s"}`,
		`{type:"score",score:"modvalue",target:"SlotMath"}`,
		`{type:"score",score:"modvalue",target:"fixed"}`,
		`{type:"score",score:"modvalue",target:"victim"}`,
		`{type:"score",score:"modvalue",target:"no_entity"}`,
		`{type:"score",score:"modvalue",target:""}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:%s}`, value)})
	}

	// Typed targets, executor scores, scale and rounding.
	for _, value := range []string{
		`{type:"score",score:"modvalue"}`,
		`{type:"score",score:"modvalue",target:{type:"fixed",name:"Fixed"}}`,
		`{type:"score",score:"modvalue",target:{type:"minecraft:fixed",name:"Fixed"}}`,
		`{type:"score",score:"modvalue",target:{type:"fixed",name:"SlotMath"}}`,
		`{type:"score",score:"modvalue",target:{type:"context",target:"this"}}`,
		`{type:"score",score:"modvalue",target:{type:"context",target:"attacker"}}`,
		`{type:"score",score:"modvalue",target:{type:"context",target:"killer"}}`,
		`{type:"score",score:"modvalue",target:{type:"fixed"}}`,
		`{type:"score",score:"modvalue",target:{type:"context"}}`,
		`{type:"score",score:"modvalue",target:{type:"not_real"}}`,
		`{type:"score",score:"modvalue",target:1}`, `{type:"score",score:"modvalue",target:[]}`,
		`{type:"score",score:"modvalue",target:{}}`,
		`{type:"score",score:"modvalue",target:"this",scale:0}`,
		`{type:"score",score:"modvalue",target:"this",scale:0.5}`,
		`{type:"score",score:"modvalue",target:"this",scale:1.5}`,
		`{type:"score",score:"modvalue",target:"this",scale:-1}`,
		`{type:"score",score:"modvalue",target:"this",scale:'x'}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:%s}`, value)})
	}

	// Numeric storage tags, selectors, missing and multiple matches.
	for _, value := range []string{
		`"n"`, `"l"`, `"m"`, `"nested.v"`, `"list[0]"`, `"list[1]"`, `"list[]"`, `"list[-1]"`,
		`"list[3]"`, `"str"`, `"bool"`, `"missing"`, `"nested"`, `"d"`, `"a[0]"`, `"a"`, `"a[]"`,
		`"list[*]"`, `"bad["`, `""`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:{type:"storage",storage:"demo:stuff",path:%s}}`, value)})
	}

	// Provider fields and missing storage.
	for _, value := range []string{
		`{}`, `{type:"storage",path:"n"}`, `{type:"storage",storage:"demo:stuff"}`,
		`{type:"storage",storage:"demo:empty",path:"n"}`, `{type:"storage",storage:"BAD",path:"n"}`,
		`{type:"storage",storage:"demo:stuff",path:1}`,
		`{type:"storage",storage:"demo:stuff",path:"m"}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:%s}`, value)})
	}

	// Sequences include typed functions and can contain other sequences.
	for _, value := range []string{
		`{function:'sequence',functions:{}}`, `{function:'sequence',functions:[]}`,
		`{function:'sequence',functions:[{function:'set_count',count:8}]}`,
		`{function:'sequence',functions:[{function:'set_count',count:96},{function:'set_count',count:-34,add:true}]}`,
		`{function:'sequence',functions:[{function:'set_count',count:3},{function:'limit_count',limit:6}]}`,
		`{function:'sequence',functions:[{function:'sequence',functions:[{function:'set_count',count:2}]}]}`,
		`{function:'sequence',functions:[{function:'set_count'}]}`,
		`{function:'sequence',functions:['bad']}`,
		`{function:'sequence',functions:[{function:'bogus'}]}`,
		`{function:'sequence',functions:[1,2]}`, `{function:'sequence'}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "SlotMath", cases, "0e77c3ad7a841e814b016e27a3bf21cf2fed420b5d3a454953d7845afbdd81c6", installNumberSources)
}

func TestItemProviderPathParity(t *testing.T) {
	var cases []countCase

	// Path grammar and exact inner error positions.
	for _, value := range []string{
		`"list[0"`, `"list["`, `"list[bad]"`, `"a[.x]"`, `"list[+]"`, `"list[1.0]"`, `"list[1a]"`,
		`"list[+]"`, `"x."`, `"["`, `".."`, `"*"`, `"list[]"`, `"[0]"`, `"list[-1]"`, `"list.[0]"`,
		`"list[111111111111111111111]"`, `"foo[123xyz]"`, `"foo.bar[-x]"`, `"{x:1}"`, `"nested.v"`,
		`"m"`, `"list.n"`, `"a[0]"`, `"z[0]"`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:{type:'storage',storage:'demo:stuff',path:%s}}`, value)})
	}

	// Context names and typed score targets.
	for _, value := range []string{
		`'attacking_player'`, `'this'`, `'interacting_entity'`, `'target_entity'`, `'direct_attacker'`,
		`'origin'`, `'attacker'`, `'attacking_entity'`, `'killer_player'`, `'last_damage_player'`,
		`'damaging_entity'`, `{type:'fixed',name:42}`, `{type:'context',target:42}`, `{type:'BAD'}`,
		`true`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:{type:'score',score:'modvalue',target:%s}}`, value)})
	}

	// Multiple field failures and fractional inputs to other providers.
	for _, value := range []string{
		`{type:'score',score:3,target:'this'}`, `{type:'score',score:[],target:{}}`,
		`{type:'score',scale:'z'}`, `{type:'storage',storage:2,path:'x'}`,
		`{type:'storage',storage:2,path:1}`, `{type:'sum',summands:[1.9,-1.4]}`,
		`{type:'sum',summands:[0.2,0.2,0.2,0.2,0.2]}`,
		`{type:'sum',summands:[{type:'score',score:'modvalue',target:'this',scale:0.5},0.25]}`,
		`{type:'sum',summands:[{type:'storage',storage:'demo:stuff',path:'m'},0.5]}`,
		`{type:'constant',value:13,min:5,max:7}`,
		`{type:'uniform',min:{type:'storage',storage:'demo:stuff',path:'m'},max:{type:'storage',storage:'demo:stuff',path:'m'}}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s}`, value)})
	}

	// List alternatives differ for functions and conditions.
	for _, value := range []string{
		`{function:'sequence',functions:[{function:'sequence',functions:[{function:'set_count',count:99}]},{function:'set_count',count:-37,add:true}]}`,
		`{function:'sequence',functions:[[{function:'set_count',count:3}]]}`,
		`{function:'sequence',functions:[{function:'set_count',count:3}],conditions:[{condition:'killed_by_player'}]}`,
		`[{function:'sequence',functions:[{function:'set_count',count:5}]},{function:'set_count',count:-2,add:true}]`,
		`{function:'unknown'}`,
		`{function:'set_count',count:8,conditions:[[{condition:'killed_by_player'}]]}`,
		`{function:'set_count',count:8,conditions:[{condition:'inverted',term:'bad'}]}`,
		`{function:'set_count',count:8,conditions:[{condition:'any_of',terms:[{condition:'bad'}]}]}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "ExtraMath", cases, "fe0badf5fc88a82179e9e7ad72ff9133042ca32da8fb326e579d9fdb5e55ac9e", installNumberSources)
}

// The owner has 13 points, the stand has 21 and the fixed holder has 9.
// Compare the item in the typed reply for every source and destination.
func TestItemScoreOwnerParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "SourceTest", func(m *entityReachProbe) {
		var rows []string
		const hand = "entity @s weapon.mainhand"
		const block = "block 2 -60 10 container.0"
		const stand = "entity @e[tag=scorestand,limit=1] weapon.mainhand"
		m.command("setblock 2 -60 10 barrel")
		m.command("summon armor_stand 4.5 -60 9.5 {Tags:[scorestand],NoGravity:1b}")
		m.command("scoreboard objectives add modvalue dummy")
		m.command("scoreboard players set @s modvalue 13")
		m.command("scoreboard players set @e[tag=scorestand] modvalue 21")
		m.command("scoreboard players set Fixed modvalue 9")
		for _, v := range []string{
			"{type:'score',score:'modvalue',target:'this'}",
			"{type:'score',score:'modvalue',target:{type:'fixed',name:'Fixed'}}",
			"{type:'score',score:'modvalue',target:'attacker'}",
			"{type:'score',score:'modvalue',target:'this',scale:0.5}",
		} {
			for _, dst := range []string{hand, block, stand} {
				for _, src := range []string{"", hand, block, stand} {
					for _, slot := range []string{hand, block, stand} {
						movingBorderReply(m.t, m.command("item replace "+slot+" with stone 4"), func() string {
							if slot == block {
								return "commands.item.block.set.success"
							}
							return "commands.item.entity.set.success.single"
						}())
					}
					s := "item modify " + dst
					if src != "" {
						s = "item replace " + dst + " from " + src
					}
					feedback := "commands.item.entity.set.success.single"
					if dst == block {
						feedback = "commands.item.block.set.success"
					}
					args := movingBorderReply(m.t, m.command(s+" {function:'set_count',count:"+v+"}"), feedback)
					row := fmt.Sprint(args[len(args)-1])
					if reference != nil && row != reference[len(rows)] {
						m.t.Fatalf("%s %s got %s want %s", s, v, row, reference[len(rows)])
					}
					rows = append(rows, row)
				}
			}
		}
		checkHiveRows(m.t, "SourceTest", rows, "73fa10defb7068669dd0835a2dad85b4e2a3413a21e611a35e48f69fee35a195")
		if reference == nil {
			reference = rows
		}
	})
}
