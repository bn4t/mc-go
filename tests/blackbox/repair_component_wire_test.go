//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Check the entire owner packet and live data, including unchanged
// items and state IDs when a replacement is rejected or redundant.
func TestRepairCostComponentParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot)
		var slots []string
		p.observe = func(q conformance.Packet) {
			if q.ID == server.IDPlayContainerSlot {
				slots = append(slots, fmt.Sprintf("%x", q.Data))
			}
		}
		for _, tc := range []struct{ input, slot, value, failure string }{
			{`stone`, "0002002401010000", `{count: 1, id: "minecraft:stone"}`, ``},
			{`stone[!repair_cost]`, "000300240101000113", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost=0]`, "0004002401010000", `{count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost=1]`, "00050024010101001301", `{components: {"minecraft:repair_cost": 1}, count: 1, id: "minecraft:stone"}`, ``},
			{`diamond_sword[!repair_cost]`, "0006002401c407000113", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:diamond_sword"}`, ``},
			{`diamond_sword[repair_cost=0]`, "0007002401c4070000", `{count: 1, id: "minecraft:diamond_sword"}`, ``},
			{`diamond_sword[repair_cost=10]`, "0008002401c4070100130a", `{components: {"minecraft:repair_cost": 10}, count: 1, id: "minecraft:diamond_sword"}`, ``},
			{`paper[!repair_cost]`, "0009002401a108000113", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:paper"}`, ``},
			{`paper[repair_cost=2147483647]`, "000a002401a108010013ffffffff07", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:paper"}`, ``},
			{`paper[repair_cost=-1]`, "", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:paper"}`, `arguments.item.component.malformed Value must be non-negative: -1`},
			{`paper[repair_cost=2147483648L]`, "", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:paper"}`, `arguments.item.component.malformed Value must be non-negative: -2147483648`},
			{`paper[repair_cost=1.9f]`, "000b002401a10801001301", `{components: {"minecraft:repair_cost": 1}, count: 1, id: "minecraft:paper"}`, ``},
			{`stone[repair_cost=0.0d]`, "000c002401010000", `{count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost="4"]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.malformed Not a number`},
			{`stick[repair_cost=2,repair_cost=3]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.repeated minecraft:repair_cost`},
			{`stick[repair_cost=4,!repair_cost]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.repeated minecraft:repair_cost`},
			{`stick[!repair_cost,repair_cost=4]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.repeated minecraft:repair_cost`},
			{`stick[!repair_cost,!repair_cost]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.repeated minecraft:repair_cost`},
			{`elytra[!repair_cost,!equippable]`, "000d002401fa0600021320", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:elytra"}`, ``},
			{`elytra[!equippable,!repair_cost]`, "", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:elytra"}`, ``},
			{`writable_book[!repair_cost,!writable_book_content]`, "000e002401e20900021336", `{components: {"!minecraft:writable_book_content": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:writable_book"}`, ``},
			{`stone[repair_cost=127,custom_data={left:1b}]`, "000f002401010200137f000a0100046c6566740100", `{components: {"minecraft:custom_data": {left: 1b}, "minecraft:repair_cost": 127}, count: 1, id: "minecraft:stone"}`, ``},
			{`stone[!repair_cost,custom_data={left:1b}]`, "0010002401010101000a0100046c656674010013", `{components: {"minecraft:custom_data": {left: 1b}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:stone"}`, ``},
			{`saddle[!equippable,!repair_cost]`, "0011002401e10600022013", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:saddle"}`, ``},
			{`stone[repair_cost=1b]`, "00120024010101001301", `{components: {"minecraft:repair_cost": 1}, count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost=17s]`, "00130024010101001311", `{components: {"minecraft:repair_cost": 17}, count: 1, id: "minecraft:stone"}`, ``},
			{`elytra[!repair_cost,!equippable]`, "0014002401fa0600021320", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:elytra"}`, ``},
			{`paper`, "0015002401a1080000", `{count: 1, id: "minecraft:paper"}`, ``},
			{`elytra[!equippable,!repair_cost]`, "0016002401fa0600022013", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:elytra"}`, ``},
			{`paper`, "0017002401a1080000", `{count: 1, id: "minecraft:paper"}`, ``},
			{`saddle[!repair_cost,!equippable]`, "0018002401e10600021320", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:saddle"}`, ``},
			{`paper`, "0019002401a1080000", `{count: 1, id: "minecraft:paper"}`, ``},
			{`saddle[!equippable,!repair_cost]`, "001a002401e10600022013", `{components: {"!minecraft:equippable": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:saddle"}`, ``},
			{`stick`, "001b002401ce070000", `{count: 1, id: "minecraft:stick"}`, ``},
			{`writable_book[!writable_book_content,!repair_cost]`, "001c002401e20900023613", `{components: {"!minecraft:writable_book_content": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:writable_book"}`, ``},
			{`stick`, "001d002401ce070000", `{count: 1, id: "minecraft:stick"}`, ``},
			{`writable_book[!repair_cost,!writable_book_content]`, "001e002401e20900021336", `{components: {"!minecraft:writable_book_content": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:writable_book"}`, ``},
			{`stone[repair_cost=-0.8f]`, "001f002401010000", `{count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost=-1.8d]`, "", `{count: 1, id: "minecraft:stone"}`, `arguments.item.component.malformed Value must be non-negative: -1`},
			{`stone[repair_cost=4294967298L]`, "00200024010101001302", `{components: {"minecraft:repair_cost": 2}, count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost=9e12d]`, "002100240101010013ffffffff07", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:stone"}`, ``},
			{`stone[repair_cost={}]`, "", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:stone"}`, `arguments.item.component.malformed Not a number`},
			{`stone[repair_cost=0,repair_cost=2]`, "", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:stone"}`, `arguments.item.component.repeated minecraft:repair_cost`},
			{`stone[repair_cost=true]`, "00220024010101001301", `{components: {"minecraft:repair_cost": 1}, count: 1, id: "minecraft:stone"}`, ``},
			{`paper[!minecraft:repair_cost]`, "0023002401a108000113", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:paper"}`, ``},
			{`stick[repair_cost=16]`, "0024002401ce0701001310", `{components: {"minecraft:repair_cost": 16}, count: 1, id: "minecraft:stick"}`, ``},
		} {
			slots = nil
			key, reason, _ := strings.Cut(tc.failure, " ")
			if key == "" {
				key = "commands.item.entity.set.success.single"
			}
			args := p.command("item replace entity @s hotbar.0 with "+tc.input, key)
			if reason != "" && (len(args) == 0 || mobKBComponentTextBB(args[len(args)-1]) != reason) {
				t.Fatalf("%s arguments %v, want %q", tc.input, args, reason)
			}
			p.waitPlayerFrames("MenuTicks", 2)
			args = p.command("data get entity @s SelectedItem", "commands.data.entity.query")
			if len(args) != 2 || mobKBComponentTextBB(args[1]) != tc.value {
				t.Fatalf("%s item %v, want %s", tc.input, args, tc.value)
			}
			var want []string
			if tc.slot != "" {
				want = []string{tc.slot}
			}
			if !slices.Equal(slots, want) {
				t.Fatalf("%s slot frames %v, want %v", tc.input, slots, want)
			}
		}
	})
}
