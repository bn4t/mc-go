//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func TestItemLevelValueParity(t *testing.T) {
	var cases []countCase

	// A level-based amount is decoded even when no level is present.
	for _, value := range []string{
		`1`, `{type:'constant',value:2}`, `{type:'constant'}`,
		`{type:'linear',base:1,per_level_above_first:2}`, `{type:'linear'}`, `{type:'linear',base:1}`,
		`{type:'linear',base:1,per_level_above_first:'a'}`, `{type:'clamped',value:2,min:0,max:5}`,
		`{type:'clamped',value:2,min:5,max:0}`, `{type:'clamped'}`, `{type:'levels_squared',added:3}`,
		`{type:'levels_squared'}`, `{type:'fraction',numerator:2,denominator:1}`, `{type:'fraction'}`,
		`{type:'lookup',values:[1,2],fallback:0}`, `{type:'lookup'}`, `{type:'bad'}`, `{type:2}`, `{}`,
		`'bad'`, `[]`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:{type:'enchantment_level',amount:%s}}`, value)})
	}

	// Provider evaluation on stone 7.
	for _, value := range []string{
		`{function:'set_count',count:{type:'enchantment_level',amount:2}}`,
		`{function:'set_damage',damage:{type:'enchantment_level',amount:2}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:2}},{function:'set_count',count:11}]`,
		`[{function:'set_count',count:11},{function:'set_count',count:{type:'enchantment_level',amount:2}}]`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'killed_by_player'}]}`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'survives_explosion'}]}`,
		`{function:'limit_count',limit:{max:{type:'enchantment_level',amount:2}}}`,
		`{function:'set_count',count:{type:'sum',summands:[1,{type:'enchantment_level',amount:2}]}}`,
		`{function:'set_count',count:2,conditions:[{condition:'random_chance',chance:{type:'enchantment_level',amount:2}}]}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}

	// Provider evaluation on iron_sword[damage=35].
	for _, value := range []string{
		`{function:'set_count',count:{type:'enchantment_level',amount:2}}`,
		`{function:'set_damage',damage:{type:'enchantment_level',amount:2}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:2}},{function:'set_count',count:11}]`,
		`[{function:'set_count',count:11},{function:'set_count',count:{type:'enchantment_level',amount:2}}]`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'killed_by_player'}]}`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'survives_explosion'}]}`,
		`{function:'limit_count',limit:{max:{type:'enchantment_level',amount:2}}}`,
		`{function:'set_count',count:{type:'sum',summands:[1,{type:'enchantment_level',amount:2}]}}`,
		`{function:'set_count',count:2,conditions:[{condition:'random_chance',chance:{type:'enchantment_level',amount:2}}]}`,
	} {
		cases = append(cases, countCase{`iron_sword[damage=35]`, value})
	}

	// Provider evaluation on an empty slot.
	for _, value := range []string{
		`{function:'set_count',count:{type:'enchantment_level',amount:2}}`,
		`{function:'set_damage',damage:{type:'enchantment_level',amount:2}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:2}},{function:'set_count',count:11}]`,
		`[{function:'set_count',count:11},{function:'set_count',count:{type:'enchantment_level',amount:2}}]`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'killed_by_player'}]}`,
		`{function:'set_count',count:{type:'enchantment_level',amount:2},conditions:[{condition:'survives_explosion'}]}`,
		`{function:'limit_count',limit:{max:{type:'enchantment_level',amount:2}}}`,
		`{function:'set_count',count:{type:'sum',summands:[1,{type:'enchantment_level',amount:2}]}}`,
		`{function:'set_count',count:2,conditions:[{condition:'random_chance',chance:{type:'enchantment_level',amount:2}}]}`,
	} {
		cases = append(cases, countCase{``, value})
	}
	runCountModifiers(t, "LevelMath", cases, "db9e8716e43a2e36956117561b075a5abafc094891449d683b4f2dd735ddd47e")
}

func TestItemLevelCodecParity(t *testing.T) {
	var cases []countCase

	// A level-based amount is decoded even when no level is present.
	for _, value := range []string{
		`{type:'exponent'}`, `{type:'exponent',base:3,exponent:2}`, `{type:'exponent',base:3,power:2}`,
		`{type:'exponent',base:{type:'linear',base:2,per_level_above_first:1},exponent:2}`,
		`{type:'exponent',base:'x',exponent:'y'}`, `{type:'exponent',base:1,exponent:{}}`,
		`{type:'lookup',values:[],fallback:2}`, `{type:'lookup',values:3,fallback:0}`,
		`{type:'lookup',values:['x'],fallback:0}`,
		`{type:'lookup',values:[1,2,3],fallback:{type:'linear',base:1,per_level_above_first:2}}`,
		`{type:'lookup',values:[],fallback:'bad'}`, `{type:'clamped',value:1,min:2,max:2}`,
		`{type:'clamped',value:{type:'levels_squared',added:1},min:-1,max:3}`,
		`{type:'clamped',value:{},min:2,max:3}`, `{type:'clamped',value:1,min:'a',max:'b'}`,
		`{type:'fraction',numerator:2,denominator:0}`,
		`{type:'fraction',numerator:'bad',denominator:2}`,
		`{type:'fraction',numerator:1,denominator:{type:'levels_squared',added:4}}`,
		`{type:'levels_squared',added:1.5}`, `{type:'levels_squared',added:{}}`,
		`{type:'linear',base:1.2,per_level_above_first:0.3}`,
		`{type:'linear',base:1,per_level_above_first:{}}`, `{type:'BAD'}`,
		`{type:'minecraft:lookup',values:[0.75],fallback:0.75}`,
	} {
		cases = append(cases, countCase{`stone 7`, fmt.Sprintf(`{function:'set_count',count:{type:'enchantment_level',amount:%s}}`, value)})
	}

	// Provider evaluation on iron_sword[damage=12].
	for _, value := range []string{
		`{function:'set_damage',damage:{type:'enchantment_level',amount:1}}`,
		`[{function:'set_count',count:0},{function:'set_damage',damage:{type:'enchantment_level',amount:1}}]`,
		`{function:'set_count',count:3,conditions:[{condition:'inverted',term:{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'any_of',terms:[{condition:'survives_explosion'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'all_of',terms:[{condition:'killed_by_player'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:{min:2,max:{type:'enchantment_level',amount:1}}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:1}},{function:'bad'}]`,
		`{function:'set_count',count:3,conditions:[{condition:'value_check',value:1,range:{min:2,max:{type:'enchantment_level',amount:1}}}]}`,
	} {
		cases = append(cases, countCase{`iron_sword[damage=12]`, value})
	}

	// Provider evaluation on iron_sword[unbreakable={},damage=17].
	for _, value := range []string{
		`{function:'set_damage',damage:{type:'enchantment_level',amount:1}}`,
		`[{function:'set_count',count:0},{function:'set_damage',damage:{type:'enchantment_level',amount:1}}]`,
		`{function:'set_count',count:3,conditions:[{condition:'inverted',term:{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'any_of',terms:[{condition:'survives_explosion'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'all_of',terms:[{condition:'killed_by_player'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:{min:2,max:{type:'enchantment_level',amount:1}}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:1}},{function:'bad'}]`,
		`{function:'set_count',count:3,conditions:[{condition:'value_check',value:1,range:{min:2,max:{type:'enchantment_level',amount:1}}}]}`,
	} {
		cases = append(cases, countCase{`iron_sword[unbreakable={},damage=17]`, value})
	}

	// Provider evaluation on stone 7.
	for _, value := range []string{
		`{function:'set_damage',damage:{type:'enchantment_level',amount:1}}`,
		`[{function:'set_count',count:0},{function:'set_damage',damage:{type:'enchantment_level',amount:1}}]`,
		`{function:'set_count',count:3,conditions:[{condition:'inverted',term:{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'any_of',terms:[{condition:'survives_explosion'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:3,conditions:[{condition:'all_of',terms:[{condition:'killed_by_player'},{condition:'random_chance',chance:{type:'enchantment_level',amount:1}}]}]}`,
		`{function:'set_count',count:{min:2,max:{type:'enchantment_level',amount:1}}}`,
		`[{function:'set_count',count:{type:'enchantment_level',amount:1}},{function:'bad'}]`,
		`{function:'set_count',count:3,conditions:[{condition:'value_check',value:1,range:{min:2,max:{type:'enchantment_level',amount:1}}}]}`,
	} {
		cases = append(cases, countCase{`stone 7`, value})
	}
	runCountModifiers(t, "LevelCodec", cases, "70167cc7228bfb215910ee1939641c40888c9344f5952ddebb0747b9354eef61")
}

// Only an in-place failure can leave intermediate edits in the slot.
func TestItemEnchantmentContextParity(t *testing.T) {
	stacks := []string{"stone 7", "iron_sword[damage=12]", "air"}
	runCountCopies(t, "MissingLevel", stacks, func(input string, check func(string)) {
		const amount = "{type:'enchantment_level',amount:1}"
		const invalid = "{function:'set_count',count:" + amount + "}"
		const partial = " [{function:'set_count',count:9}," + invalid + "]"
		const skipped = " {function:'set_count',count:" + amount + ",conditions:[{condition:'killed_by_player'}]}"
		const reset = " {function:'set_count',count:4}"
		const wear = " {function:'set_damage',damage:" + amount + "}"
		check("item replace " + copySource + " from " + countHand)
		check("item modify " + copySource + partial)
		check("item modify " + copySource + reset)
		check("item modify " + countHand + partial)
		check("item replace " + countHand + " from " + copySource + partial)
		check("item replace " + copyDestination + " from " + countHand + partial)
		check("item replace " + copyDestination + " from " + copySource + skipped)
		check("item modify " + copySource + wear)
		check("item modify " + countHand + wear)
		check("item modify " + copyDestination + " [{function:'set_count',count:0}," + invalid + "]")
		check("item modify " + copyDestination + reset)
		check("item modify " + copySource + " [{function:'set_count',count:100}," + invalid + "]")
		check("item modify " + copySource + " {function:'set_count',count:-37,add:true}")
	}, "0fd74edd07394675969eab1f491af7754d83bfac5fa3c3caebd4bfcb51c6a2a2")
}

// Counts through 99 can be represented in a saved stack. Larger
// intermediate counts remain observable by the next live edit.
func TestItemCountFailureBoundsParity(t *testing.T) {
	runCountCopies(t, "LevelBounds", []string{"stone 7", "iron_sword[damage=12]"}, func(input string, check func(string)) {
		const missing = "{function:'set_count',count:{type:'enchantment_level',amount:1}}"
		for _, count := range []string{"63", "64", "65", "98", "99", "100", "125", "127", "128", "255", "2147483647", "-1"} {
			check("item replace " + copySource + " from " + countHand)
			check("item modify " + copySource + " [{function:'set_count',count:" + count + "}," + missing + "]")
			check("item modify " + copySource + " {function:'set_count',count:-37,add:true}")
		}
	}, "d610ee2f7fb21eaa3099b14a633314b23021fa887e265d906a4bb1604b8af409")
}
