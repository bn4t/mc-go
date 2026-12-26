//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

type countCase struct{ stack, modifier string }

func runCountModifiers(t *testing.T, actor string, cases []countCase, digest string, setup ...func(*entityReachProbe)) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		for _, prepare := range setup {
			prepare(m)
		}
		var rows []string
		for i, tc := range cases {
			m.command("clear @s")
			if tc.stack != "" {
				movingBorderReply(m.t, m.command("item replace entity @s weapon.mainhand with "+tc.stack), "commands.item.entity.set.success.single")
			}
			// Keep the ordered slot packets, typed command feedback (including
			// the cursor on rejection) and the owner's inventory after the edit.
			row := hiveItemReply(m, i, "item modify entity @s weapon.mainhand "+tc.modifier)
			if reference != nil && reference[i] != row {
				m.t.Fatalf("%s case %d: %s %s\nvanilla %s\nmc-go %s", actor, i, tc.stack, tc.modifier, reference[i], row)
			}
			rows = append(rows, row)
		}
		checkHiveRows(m.t, actor, rows, digest)
		if reference == nil {
			reference = rows
		}
	})
}

func TestItemCountModifierParity(t *testing.T) {
	var cases []countCase

	// Absolute counts, stack caps, signed widths, fractions and booleans.
	for _, value := range []string{
		`0`, `1`, `5`, `7`, `8`, `14`, `16`, `32`, `63`, `64`, `65`, `99`, `100`, `127`, `128`, `1000`,
		`2147483647`, `-2147483648`, `0b1001`, `0xffub`, `-1`, `-14`, `1b`, `7s`, `12L`, `13.9`,
		`0.9f`, `-0.1f`, `-2.7d`, `true`, `false`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s}`, value)})
	}

	// Provider forms, including invalid fields.
	for _, value := range []string{
		`{}`, `[]`, `null`, `'17'`, `'one'`, `{type:'constant',value:5}`,
		`{type:'minecraft:constant',value:6.73f}`, `{type:'uniform',min:5,max:5}`, `{min:10,max:10}`,
		`{type:'constant'}`, `{type:'bogus',value:6}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s}`, value)})
	}

	// Add to the old count. Overflow and nonpositive totals empty the slot.
	for _, value := range []string{
		`0`, `1`, `-1`, `-6`, `-7`, `-8`, `-99`, `5.9f`, `-0.1f`, `-2.1`, `0b1`, `2147483647`,
		`{type:'constant',value:5}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"minecraft:set_count",count:%s,add:true}`, value)})
	}

	// The optional flag accepts numeric values.
	for _, value := range []string{
		`1`, `0`, `2`, `-1`, `0.25f`, `1.1`, `256`, `true`, `false`, `"true"`, `"bad"`, `[]`, `{}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:3,add:%s}`, value)})
	}

	// Effective stack limits, preserved templates, equality and an empty hand.
	for _, stack := range []string{
		`stone[max_stack_size=12,custom_name='Small'] 4`,
		`egg 4`,
		`diamond_sword[damage=10]`,
		`stone[!max_stack_size]`,
		`bundle[bundle_contents=['gold_ingot']]`,
		`paper[max_stack_size=99,custom_data={q:2,a:1}] 11`,
		``,
	} {
		for _, quantity := range []int{100, 0, 4} {
			cases = append(cases, countCase{stack, fmt.Sprintf(`{function:"set_count",count:%d}`, quantity)})
		}
	}
	// Conditions, sequences, intermediate counts and parse errors.
	for _, value := range []string{
		`[]`, `{function:"set_count"}`, `{function:"set_count",count:3,conditions:[]}`,
		`{function:"set_count",count:3,conditions:[{condition:"random_chance",chance:0.0}]}`,
		`{function:"set_count",count:3,conditions:[{condition:"random_chance",chance:1.0}]}`,
		`[{function:"set_count",count:2},{function:"set_count",count:3,add:true}]`,
		`[{function:"set_count",count:0},{function:"set_count",count:4}]`,
		`[{function:"set_count",count:-1},{function:"set_count",count:10,add:true}]`,
		`[{function:"set_count",count:96},{function:"set_count",count:-34,add:true}]`,
		`[{function:"set_count",count:9},{function:"set_count",count:10}]`,
		`[{function:"set_count",count:8}]`, `[{function:"set_count",count:"bad"}]`,
		`[{function:"set_count",count:3,add:"x"}]`,
		`[{function:"set_count",count:5},{function:"limit_count",limit:4}]`,
		`{function:"limit_count",limit:{min:9,max:20}}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "Counted", cases, "ad4169cb87278a0a5e70fa7067702253c5392fbf42c163892cc607a22d9559b7")
}

func TestItemCountLimitParity(t *testing.T) {
	var cases []countCase

	cases = append(cases, countCase{`stone 7`, `{function:"limit_count"}`})

	// A bare limit and a range use different conversions.
	for _, value := range []string{
		`0`, `1`, `5`, `7`, `9`, `-1`, `99`, `2147483647`, `2147483648L`, `1.1f`, `2.5d`, `5.9`,
		`true`, `false`, `{}`, `[]`, `'6'`, `{bad:4}`, `{min:8}`, `{max:4}`, `{min:1,max:8}`,
		`{min:9,max:3}`, `{min:11,max:7}`, `{min:0.6,max:2.5}`, `{min:2.9,max:4.9}`, `{min:'x'}`,
		`{min:[],max:'bad'}`, `{min:{},max:9}`, `{max:{type:'constant',value:5.5}}`,
		`{max:{min:1,max:1}}`, `{min:30,max:30}`, `{min:0,max:0}`, `{max:-9}`, `{min:1000}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"limit_count",limit:%s}`, value)})
	}

	// Round a float before adding it to the previous count.
	for _, value := range []string{
		`-6.5`, `-4.51f`, `-4.5f`, `-4.499f`, `-0.5`, `-0.50000001`, `0.49999997f`, `0.5`, `1.5`,
		`1.49999998d`, `-1.5f`, `1e80d`, `-1e80`, `16777217`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s,add:true}`, value)})
	}

	// Explicit and shorthand providers, including fallback and invalid ranges.
	for _, value := range []string{
		`{type:'constant',value:'3'}`, `{type:'constant',value:{}}`, `{value:5}`,
		`{type:'constant',value:3,random:10}`, `{min:5}`, `{max:8}`,
		`{min:{type:'constant',value:5},max:5}`, `{min:5,max:3}`, `{max:1,min:5,type:'uniform'}`,
		`{type:'uniform',min:7}`, `{type:'uniform'}`, `{type:'bogus',min:6,max:6}`,
		`{type:'$',min:6,max:6}`, `{type:7}`, `{type:'INVALID'}`, `{type:'binomial',n:5,p:1f}`,
		`{type:'binomial',n:10,p:0f}`, `{type:'binomial'}`, `{type:'binomial',n:2}`,
		`{type:'binomial',p:1}`, `{type:'score'}`, `{type:'uniform',min:'x',max:'y'}`,
		`{min:4.6,max:5.4}`, `{min:32,max:32,type:'constant'}`,
		`{min:2,max:2,type:'constant',value:8}`, `{min:4,max:4,type:'other'}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:%s}`, value)})
	}

	// Conditions are evaluated in the context of the command.
	for _, value := range []string{
		`true`, `{}`, `[]`, `[{condition:'random_chance',chance:0f}]`,
		`[{condition:'random_chance',chance:1f}]`, `[{condition:'random_chance',chance:-1f}]`,
		`[{condition:'random_chance',chance:2f}]`, `[{condition:'random_chance'}]`,
		`[{condition:'bad'}]`, `[{condition:'random_chance',chance:'oops'}]`,
		`[{condition:'inverted',term:{condition:'random_chance',chance:0f}}]`,
		`[{condition:'survives_explosion'}]`, `[{condition:'killed_by_player'}]`,
		`[{condition:'all_of',terms:[]}]`, `[{condition:'any_of',terms:[]}]`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:"set_count",count:12,conditions:%s}`, value)})
	}

	// Composition and the order of diagnostics.
	for _, value := range []string{
		`[{function:'set_count',count:90},{function:'limit_count',limit:{max:45}}]`,
		`[{function:'set_count',count:-2},{function:'limit_count',limit:{min:5}}]`,
		`[{function:'limit_count',limit:{max:0}},{function:'set_count',count:3,add:true}]`,
		`[{function:'limit_count',limit:84},{function:'set_count',count:-32,add:true}]`,
		`[{function:'limit_count'}]`, `[{function:'limit_count',limit:'12'}]`,
		`[{function:'set_count',count:{},add:'a'}]`, `{function:'set_count',count:'a',add:'b'}`,
		`{function:'set_count',add:'b'}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "Limits", cases, "d99656e64ab70a9d34be9c61beeb19933ca89e1a664854ff72a06ca373a29c2f")
}

// Both snapshots belong to the same command. Reading the chest after
// the player catches an accidental write to the source of a copy.
func runCountCopies(t *testing.T, actor string, stacks []string, commands func(string, func(string)), digest string) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		movingBorderReply(m.t, m.command("setblock 2 -60 10 chest strict"), "commands.setblock.success")
		var rows []string
		check := func(cmd string) {
			n := len(rows)
			reply := hiveItemReply(m, n, cmd)
			items := editorBlockTag(m, [3]int32{2, -60, 10}, nil)["Items"]
			row := fmt.Sprintf("%s |%v", reply, items)
			if reference != nil && reference[n] != row {
				m.t.Fatalf("%s case %d: %s\nvanilla %s\nmc-go %s", actor, n, cmd, reference[n], row)
			}
			rows = append(rows, row)
		}
		for _, stack := range stacks {
			m.command("clear @s")
			for _, slot := range []string{copySource, copyDestination} {
				movingBorderReply(m.t, m.command("item replace "+slot+" with air"), "commands.item.block.set.success")
			}
			movingBorderReply(m.t, m.command("item replace "+countHand+" with "+stack), "commands.item.entity.set.success.single")
			commands(stack, check)
		}
		checkHiveRows(m.t, actor, rows, digest)
		if reference == nil {
			reference = rows
		}
	})
}

const (
	countHand       = "entity @s hotbar.0"
	copySource      = "block 2 -60 10 container.0"
	copyDestination = "block 2 -60 10 container.1"
)

func TestItemCountCopyParity(t *testing.T) {
	stacks := []string{
		"stone 7", "egg 3", "paper[max_stack_size=99,custom_data={z:5,a:1b}] 32", "iron_sword[damage=12]", "bundle[bundle_contents=['stone']]", "stone[max_stack_size=5] 4", "stone[!max_stack_size]", "air",
	}
	runCountCopies(t, "CountCopy", stacks, func(input string, check func(string)) {

		check("item replace " + copySource + " from " + countHand + " {function:'set_count',count:99}")
		check("item replace " + copyDestination + " from " + copySource + " {function:'set_count',count:-2,add:1b}")
		check("item modify " + copySource + " {function:'set_count',count:-1,add:true}")
		check("item replace " + countHand + " from " + copySource + " {function:'limit_count',limit:{min:4,max:18}}")
		check("item modify " + copySource + " {function:'limit_count',limit:3}")
		check("item replace " + countHand + " from " + countHand + " [{function:'set_count',count:0},{function:'set_count',count:8,add:true}]")
		check("item modify " + copySource + " {function:'set_count',count:'5'}")
		check("item replace " + countHand + " from " + copyDestination + " {function:'set_count',count:3,add:'false'}")
		check("item replace " + copyDestination + " from " + countHand + " {function:'set_count',count:0}")
		check("item modify " + copySource + " {function:'set_count',count:0}")
		check("item replace " + countHand + " from " + copySource + " {function:'set_count',count:1}")
		check("item modify " + copySource + " {function:'set_count',count:2}")
	}, "ac70ec75b277507a7ef1816ce918c5b29d395ff86033ac7c510fa481b77dcdc6")
}

func TestItemCountRecoveryParity(t *testing.T) {
	stacks := []string{
		"stone 7", "paper[max_stack_size=99,custom_data={z:5,a:1b}] 32", "iron_sword[damage=12]", "bundle[bundle_contents=['stone']]", "air",
	}
	runCountCopies(t, "CountZero", stacks, func(input string, check func(string)) {

		clear := " {function:'set_count',count:0}"
		raise := " {function:'set_count',count:2,add:true}"
		replace := " {function:'set_count',count:5}"
		check("item modify " + countHand + clear)
		check("item modify " + countHand + raise)
		check("item replace " + copySource + " from " + countHand + replace)
		check("item replace " + countHand + " with " + input)
		check("item replace " + copySource + " from " + countHand + clear)
		check("item modify " + copySource + raise)
		check("item replace " + copySource + " from " + countHand)
		check("item modify " + copySource + " {function:'set_count',count:-23}")
		check("item replace " + copyDestination + " from " + copySource + replace)
		check("item modify " + copyDestination + raise)
		check("item modify " + copySource + raise)
		check("item modify " + copySource + clear)
		check("item replace " + countHand + " from " + copySource + replace)
		check("item modify " + countHand + raise)
		check("item modify " + copySource + " {function:'limit_count',limit:{min:6}}")
		check("item modify " + copySource + clear)
		check("item replace " + copySource + " with air")
		check("item modify " + copySource + raise)
		check("item replace " + copySource + " with " + input)
		check("item replace " + countHand + " from " + copySource + clear)
		check("item modify " + countHand + raise)
		check("item modify " + copySource + clear)
		check("item modify " + copySource + " {function:'set_damage',damage:0.3}")
		check("item modify " + copySource + replace)
	}, "33ce81b8c63acbd92d0f3c482d8291c70560252eebce9b7da40025f1ea52bc47")
}
