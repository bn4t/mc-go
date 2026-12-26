//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/conformance"
)

// The component map in a save follows Java's bucket order. Reverse
// pairs and longer patches to exercise ties, including removals mixed
// with additions. A path may reach the same map via several parents.
func TestDurabilityOrderParity(t *testing.T) {
	parts := []string{"damage=3", "unbreakable={}", "repair_cost=7", "max_damage=20", "weapon={item_damage_per_attack:5}", "!max_stack_size", "glider={}"}
	var patches []string
	for _, a := range parts {
		for _, b := range parts {
			if a != b {
				patches = append(patches, a+","+b)
			}
		}
	}
	patches = append(patches,
		"damage=3,unbreakable={},repair_cost=7,max_damage=20,weapon={item_damage_per_attack:5},!max_stack_size,glider={}",
		"glider={},!max_stack_size,weapon={item_damage_per_attack:5},max_damage=20,repair_cost=7,unbreakable={},damage=3",
		"damage=3,unbreakable={},repair_cost=7",
		"repair_cost=7,unbreakable={},damage=3",
		"!damage,!max_damage,!max_stack_size,!weapon,!repair_cost",
		"!repair_cost,!weapon,!max_stack_size,!max_damage,!damage")
	var reference []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const put = "item replace entity @s weapon.mainhand with "
		const success = "commands.item.entity.set.success.single"
		const query = "data get entity @s "
		var current []any
		for i, patch := range patches {
			relReplies(t, d, put+"iron_sword["+patch+"]", success)
			args := relReplies(t, d, query+"SelectedItem.components", "commands.data.entity.query")[0]
			if len(args) != 2 {
				t.Fatalf("%s component reply %v", patch, args)
			}
			value := mobKBComponentTextBB(args[1])
			if value == "" || value == "{}" {
				t.Fatalf("empty patch %s", patch)
			}
			if reference != nil && !reflect.DeepEqual(reference[i], args[1]) {
				t.Errorf("%s got %s want %s", patch, value, mobKBComponentTextBB(reference[i]))
			}
			current = append(current, args[1])
			relData(t, d, query+"SelectedItem", "{components: "+value+`, count: 1, id: "minecraft:iron_sword"}`)
			relData(t, d, query+"Inventory", "[{components: "+value+`, count: 1, Slot: 0b, id: "minecraft:iron_sword"}]`)
			relData(t, d, query+"Inventory[0].components", value)
			relReplies(t, d, put+"air", success)
		}
		if reference == nil {
			reference = current
		}
	})
}
