//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func installItemScoreTargets(m *entityReachProbe) {
	installNumberSources(m)
	movingBorderReply(m.t, m.command("scoreboard objectives add empty dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(m.t, m.command("summon armor_stand 4.5 -60 9.5 {Tags:[mystand],NoGravity:1b}"), "commands.summon.success")
	movingBorderReply(m.t, m.command("scoreboard players set @e[tag=mystand] modvalue 23"), "commands.scoreboard.players.set.success.single")
}

func installItemScoreZero(m *entityReachProbe) {
	installNumberSources(m)
	movingBorderReply(m.t, m.command("scoreboard objectives add empty dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(m.t, m.command("scoreboard objectives add zero dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(m.t, m.command("scoreboard players set @s zero 0"), "commands.scoreboard.players.set.success.single")
}

// Keep the destination fixed. "at" can move the command without
// changing the executor, while "as" replaces the score holder.
func TestItemScoreBindingParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "CheckMath", func(m *entityReachProbe) {
		installItemScoreTargets(m)
		var rows []string
		for _, prefix := range []string{"", "execute as @e[tag=mystand,limit=1] run ", "execute at @e[tag=mystand,limit=1] run ", "execute as @e[tag=mystand,limit=1] at @s run ", "execute as @e[tag=mystand,limit=1] as CheckMath run "} {
			for _, modifier := range []string{
				`{function:'set_count',count:{type:'score',target:'this',score:'modvalue'}}`,
				`{function:'set_count',count:2,conditions:[{condition:'entity_scores',entity:'this',scores:{modvalue:13}}]}`,
				`{function:'set_count',count:2,conditions:[{condition:'entity_scores',entity:'this',scores:{modvalue:23}}]}`,
				`{function:'set_count',count:{type:'score',score:'modvalue',target:{type:'fixed',name:'Fixed'}}}`,
			} {
				m.command("clear @s")
				movingBorderReply(m.t, m.command("item replace entity @s weapon.mainhand with stone 7"), "commands.item.entity.set.success.single")
				cmd := prefix + "item modify entity CheckMath weapon.mainhand " + modifier
				row := hiveItemReply(m, len(rows), cmd)
				if reference != nil && reference[len(rows)] != row {
					m.t.Fatalf("%s\nvanilla %s\nmc-go %s", cmd, reference[len(rows)], row)
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(m.t, "CheckMath executor", rows, "1731e8d814f2063fa6699870463d9c1eccfe3ff38314b5e18932b2460e1e67e1")
		if reference == nil {
			reference = rows
		}
	})
}

func TestItemScoreConditionParity(t *testing.T) {
	var cases []countCase

	// Exact and compound ranges against a number provider.
	for _, value := range []string{
		`{condition:'value_check',value:6,range:6}`, `{condition:'value_check',value:6,range:5}`,
		`{condition:'value_check',value:6.8,range:7}`, `{condition:'value_check',value:6.8,range:6}`,
		`{condition:'value_check',value:2,range:{min:2,max:2}}`,
		`{condition:'value_check',value:2,range:{min:3}}`,
		`{condition:'value_check',value:2,range:{max:2}}`,
		`{condition:'value_check',value:2,range:{min:3,max:1}}`,
		`{condition:'value_check',value:2,range:{min:2,max:1}}`,
		`{condition:'value_check',value:{type:'score',score:'modvalue',target:'this'},range:13}`,
		`{condition:'value_check',value:1,range:{}}`, `{condition:'value_check',range:5}`,
		`{condition:'value_check',value:1}`, `{condition:'value_check'}`,
		`{condition:'value_check',value:'bad',range:9}`,
		`{condition:'value_check',value:1,range:'bad'}`, `{condition:'value_check',value:6,range:6.8}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:2,conditions:[%s]}`, value)})
	}

	// Entity presence, absent scores, dynamic limits and malformed fields.
	for _, value := range []string{
		`{condition:'entity_scores',entity:'this',scores:{modvalue:13}}`,
		`{condition:'entity_scores',entity:'this',scores:{modvalue:14}}`,
		`{condition:'entity_scores',entity:'this',scores:{modvalue:{min:13,max:15}}}`,
		`{condition:'entity_scores',entity:'this',scores:{modvalue:{min:12,max:12}}}`,
		`{condition:'entity_scores',entity:'attacker',scores:{modvalue:13}}`,
		`{condition:'entity_scores',entity:'attacker',scores:{}}`,
		`{condition:'entity_scores',entity:'this',scores:{}}`,
		`{condition:'entity_scores',entity:'this',scores:{foo:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{modvalue:13,missing:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{empty:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{modvalue:{min:{type:'score',score:'modvalue',target:'this'}}}}`,
		`{condition:'entity_scores',entity:'this'}`, `{condition:'entity_scores',scores:{}}`,
		`{condition:'entity_scores'}`, `{condition:'entity_scores',scores:1,entity:'this'}`,
		`{condition:'entity_scores',scores:{foo:'s'},entity:'this'}`,
		`{condition:'entity_scores',scores:{},entity:'bogus'}`,
		`{condition:'entity_scores',scores:{},entity:2}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:2,conditions:[%s]}`, value)})
	}
	runCountModifiers(t, "CheckMath", cases, "7b4a373e21a86138e0af11ab1f95d265a31e615d141ae023989fcf5a3d3497b2", installItemScoreTargets)
}

func TestItemScoreRangesParity(t *testing.T) {
	var cases []countCase

	// Stored zero and a constant zero through the same interval checks.
	for _, value := range []string{
		`{condition:'entity_scores',entity:'this',scores:{zero:0}}`,
		`{condition:'value_check',value:0,range:0}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:1}}`,
		`{condition:'value_check',value:0,range:1}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{}}}`,
		`{condition:'value_check',value:0,range:{}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:0}}}`,
		`{condition:'value_check',value:0,range:{min:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{max:0}}}`,
		`{condition:'value_check',value:0,range:{max:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:1}}}`,
		`{condition:'value_check',value:0,range:{min:1}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{max:-1}}}`,
		`{condition:'value_check',value:0,range:{max:-1}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:-1,max:1}}}`,
		`{condition:'value_check',value:0,range:{min:-1,max:1}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:0,max:-1}}}`,
		`{condition:'value_check',value:0,range:{min:0,max:-1}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:1,max:0}}}`,
		`{condition:'value_check',value:0,range:{min:1,max:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:'bad'}}}`,
		`{condition:'value_check',value:0,range:{min:'bad'}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{max:'xyz'}}}`,
		`{condition:'value_check',value:0,range:{max:'xyz'}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:{min:'bad',max:'bad'}}}`,
		`{condition:'value_check',value:0,range:{min:'bad',max:'bad'}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:'abc'}}`,
		`{condition:'value_check',value:0,range:'abc'}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:[]}}`,
		`{condition:'value_check',value:0,range:[]}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:4,conditions:[%s]}`, value)})
	}

	// An empty score map still requires a context entity.
	for _, value := range []string{
		`{condition:'entity_scores',entity:'this',scores:{}}`,
		`{condition:'entity_scores',entity:'attacking_player',scores:{}}`,
		`{condition:'entity_scores',entity:'attacker',scores:{}}`,
		`{condition:'entity_scores',entity:'direct_attacker',scores:{}}`,
		`{condition:'entity_scores',entity:'interacting_entity',scores:{}}`,
		`{condition:'entity_scores',entity:'target_entity',scores:{}}`,
		`{condition:'entity_scores',entity:'killer',scores:{}}`,
		`{condition:'entity_scores',entity:'fixed',scores:{}}`,
		`{condition:'entity_scores',entity:'target',scores:{}}`,
		`{condition:'entity_scores',entity:'player',scores:{}}`,
		`{condition:'entity_scores',entity:'origin',scores:{}}`,
		`{condition:'entity_scores',entity:'attacking_entity',scores:{}}`,
		`{condition:'entity_scores',entity:'last_damage_player',scores:{}}`,
		`{condition:'entity_scores',entity:'no_entity',scores:{}}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:4,conditions:[%s]}`, value)})
	}

	// A scoreboard objective without an entry differs from a stored zero.
	for _, value := range []string{
		`{condition:'entity_scores',entity:'this',scores:{zero:0,modvalue:13}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:1,modvalue:13}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:0,empty:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{absent:0}}`,
		`{condition:'entity_scores',entity:'this',scores:{absent:{}}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:'bad',empty:{min:'x'}}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:2,empty:'x'}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:0,modvalue:'x'}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:0,modvalue:{min:2,max:19}}}`,
		`{condition:'entity_scores',entity:'this',scores:{zero:0,modvalue:{min:2,max:12}}}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:4,conditions:[%s]}`, value)})
	}

	// Nested providers, exact integer decoding and rounded bounds.
	for _, value := range []string{
		`{condition:'value_check',value:{type:'storage',storage:'demo:stuff',path:'m'},range:6}`,
		`{condition:'value_check',value:{type:'storage',storage:'demo:stuff',path:'m'},range:7}`,
		`{condition:'value_check',value:{type:'sum',summands:[6.55,0.1]},range:6}`,
		`{condition:'value_check',value:{type:'sum',summands:[6.55,0.1]},range:7}`,
		`{condition:'value_check',value:{type:'score',score:'modvalue',target:'this',scale:0.5},range:6}`,
		`{condition:'value_check',value:{type:'score',score:'modvalue',target:'this',scale:0.5},range:7}`,
		`{condition:'inverted',term:{condition:'entity_scores',entity:'this',scores:{empty:0}}}`,
		`{condition:'entity_scores',scores:{zero:0},entity:'this'}`,
		`{condition:'value_check',value:8,range:{min:8.49,max:8.49}}`,
		`{condition:'value_check',value:8,range:8.99}`,
		`{condition:'value_check',value:8,range:{min:8.5}}`,
		`{condition:'value_check',value:8,range:{max:7.5}}`,
		`{condition:'value_check',value:8,range:{max:7.499}}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:4,conditions:[%s]}`, value)})
	}
	runCountModifiers(t, "RangeMath", cases, "33c612c52230425ab0efb913123d6adc142b07a5b9272be7ff8dc30c31b8b2e2", installItemScoreZero)
}
