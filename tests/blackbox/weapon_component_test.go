//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/internal/world"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The wire keeps patch insertion order. Serialized component data can
// order the same keys differently. Verify both and the typed item hover.
func TestWeaponComponentParity(t *testing.T) {
	var replies []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "weaponClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		const change = "item replace entity @s weapon.mainhand with "
		const success = "commands.item.entity.set.success.single"
		const query = "data get entity @s SelectedItem"
		var slots []string
		var last int32
		d.extra = []int32{server.IDPlayContainerSlot}
		d.observe = func(p conformance.Packet) {
			if p.ID != server.IDPlayContainerSlot {
				return
			}
			r := protocol.NewPacketReader(p.Data)
			menu, a := r.VarInt()
			state, b := r.VarInt()
			slot, c := r.Short()
			if a != nil || b != nil || c != nil || menu != 0 || state < 0 || state > 32767 || last != 0 && state != (last+1)&32767 || slot != 36 {
				t.Fatalf("unexpected slot %x after %d", p.Data, last)
			}
			last = state
			slots = append(slots, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
		}
		var current []any
		for _, tc := range []struct{ item, wire, saved string }{
			{"iron_sword[!weapon]", "01bf0700011d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_axe[!weapon]", "01c20700011d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_axe"}`},
			{"stick[!weapon]", "01ce070000", `{count: 1, id: "minecraft:stick"}`},
			{"iron_sword[weapon={}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={item_damage_per_attack:1,disable_blocking_for_seconds:0f}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={item_damage_per_attack:0}]", "01bf0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={item_damage_per_attack:2}]", "01bf0701001d0200000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_axe[weapon={}]", "01c20701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:iron_axe"}`},
			{"iron_axe[weapon={item_damage_per_attack:2}]", "01c20701001d0200000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:iron_axe"}`},
			{"iron_axe[weapon={disable_blocking_for_seconds:5f,item_damage_per_attack:2}]", "01c2070000", `{count: 1, id: "minecraft:iron_axe"}`},
			{"stick[weapon={}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:0}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:5,disable_blocking_for_seconds:0.125f}]", "01ce0701001d053e000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 5, disable_blocking_for_seconds: 0.125f}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={disable_blocking_for_seconds:5f,item_damage_per_attack:3}]", "01ce0701001d0340a00000", `{components: {"minecraft:weapon": {item_damage_per_attack: 3, disable_blocking_for_seconds: 5.0f}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={extra:12,foo:false}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
			{"iron_sword[weapon={item_damage_per_attack:7},damage=13]", "01bf0702001d0700000000030d", `{components: {"minecraft:weapon": {item_damage_per_attack: 7}, "minecraft:damage": 13}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[damage=13,weapon={item_damage_per_attack:7}]", "01bf070200030d1d0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 7}, "minecraft:damage": 13}, count: 1, id: "minecraft:iron_sword"}`},
			{"stick[weapon={item_damage_per_attack:1.75d,disable_blocking_for_seconds:1}]", "01ce0701001d013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:2147483647,disable_blocking_for_seconds:3.4028235E38f}]", "01ce0701001dffffffff077f7fffff", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647, disable_blocking_for_seconds: 3.4028235E38f}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:0.9d}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:-0.9d}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:65536}]", "01ce0701001d80800400000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 65536}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={disable_blocking_for_seconds:0.0f}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={disable_blocking_for_seconds:10000000000d}]", "01ce0701001d01501502f9", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0E10f}}, count: 1, id: "minecraft:stick"}`},
			{"iron_axe[weapon={disable_blocking_for_seconds:0.5f},custom_name=\"Chisel\"]", "01c20702001d013f0000000608000643686973656c", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 0.5f}, "minecraft:custom_name": "Chisel"}, count: 1, id: "minecraft:iron_axe"}`},
			{"iron_sword[!weapon,!repair_cost]", "01bf0700021d13", `{components: {"!minecraft:weapon": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[glider={},!weapon]", "01bf070101221d", `{components: {"minecraft:glider": {}, "!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"wooden_sword[weapon={disable_blocking_for_seconds:10f},use_cooldown={seconds:1.0f}]", "01ab0702001d01412000001a3f80000000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 10.0f}, "minecraft:use_cooldown": {seconds: 1.0f}}, count: 1, id: "minecraft:wooden_sword"}`},
			{"stick[weapon={item_damage_per_attack:1.2e20d}]", "01ce0701001dffffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={disable_blocking_for_seconds:-0.0f}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
			{"iron_sword[weapon={disable_blocking_for_seconds:-0.0f}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
			{"stick[weapon={item_damage_per_attack:0b}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={item_damage_per_attack:12s}]", "01ce0701001d0c00000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 12}}, count: 1, id: "minecraft:stick"}`},
			{"iron_sword[weapon={disable_blocking_for_seconds:1},damage=0]", "01bf0701001d013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_axe[weapon={item_damage_per_attack:2,disable_blocking_for_seconds:5.00000001d}]", "01c2070000", `{count: 1, id: "minecraft:iron_axe"}`},
		} {
			slots = nil
			args := relReplies(t, d, change+tc.item, success)[0]
			if len(args) != 2 {
				t.Fatalf("%s reply %v", tc.item, args)
			}
			current = append(current, args[1])
			d.waitPlayerFrames(clock, 2)
			relData(t, d, query, tc.saved)
			relReplies(t, d, change+"air", success)
			d.waitPlayerFrames(clock, 2)
			if !slices.Equal(slots, []string{tc.wire, "00"}) {
				t.Fatalf("%s slots %q want %s and clear", tc.item, slots, tc.wire)
			}
		}
		if replies == nil {
			replies = current
		} else {
			for i, v := range current {
				if !reflect.DeepEqual(v, replies[i]) {
					t.Errorf("item %d hover %v want %v", i, v, replies[i])
				}
			}
		}
		relReplies(t, d, change+"stone", success)
		d.waitPlayerFrames(clock, 2)
		slots = nil
		for _, tc := range []struct{ item, message string }{
			{"stick[weapon={item_damage_per_attack:2147483648L}]", "Value must be non-negative: -2147483648"},
			{"stick[weapon={item_damage_per_attack:-1}]", "Value must be non-negative: -1"},
			{"stick[weapon={disable_blocking_for_seconds:-0.1f}]", "Value must be non-negative: -0.1"},
			{"stick[weapon={disable_blocking_for_seconds:1.0E45d}]", "Value must be non-negative: Infinity"},
			{"stick[weapon={item_damage_per_attack:\"6\"}]", "Not a number"},
			{"stick[weapon={disable_blocking_for_seconds:foo}]", "Not a number"},
			{"stick[weapon=7]", "Not a map: 7"},
			{"stick[weapon=[]]", "Not a map: []"},
			{"stick[weapon=false]", "Not a map: 0b"},
			{"stick[weapon={item_damage_per_attack:3},!weapon]", ""},
			{"stick[weapon={item_damage_per_attack:0},weapon={}]", ""},
			{"stick[weapon={item_damage_per_attack:-7,disable_blocking_for_seconds:-2.5}]", "Value must be non-negative: -2.5; Value must be non-negative: -7"},
			{"stick[weapon={item_damage_per_attack:foo,disable_blocking_for_seconds:bar}]", "Not a number; Not a number"},
			{"stick[weapon={item_damage_per_attack:-1.2e20d}]", "Value must be non-negative: -2147483648"},
			{"stick[!weapon,weapon={}]", ""},
			{"stick[!weapon,!weapon]", ""},
		} {
			keys := []string{"arguments.item.component.repeated"}
			want := []any{"minecraft:weapon"}
			if tc.message != "" {
				keys = []string{"arguments.item.component.malformed", "literal"}
				want = append(want, tc.message)
			}
			if got := relReplies(t, d, change+tc.item, keys...)[0]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s got %v want %v", tc.item, got, want)
			}
			relData(t, d, query, `{count: 1, id: "minecraft:stone"}`)
		}
		d.waitPlayerFrames(clock, 3)
		if len(slots) != 0 {
			t.Fatalf("rejected commands changed inventory %v", slots)
		}
	})
}

func TestWeaponCostParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		readyStandAttack(t, d)
		d.command("gamemode survival", "commands.gamemode.success.self")
		for _, objective := range []string{"sword minecraft.used:minecraft.iron_sword", "rod minecraft.used:minecraft.stick", "broken minecraft.broken:minecraft.iron_sword"} {
			d.command("scoreboard objectives add "+objective, "commands.scoreboard.objectives.add.success")
		}
		d.advance(12)
		var swords, sticks, broken int64
		for i, tc := range []struct{ item, wire, saved string }{
			{"iron_sword[!weapon]", "", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={item_damage_per_attack:4}]", "01bf0702001d04000000000304", `{components: {"minecraft:weapon": {item_damage_per_attack: 4}, "minecraft:damage": 4}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={}]", "01bf0701000301", `{components: {"minecraft:damage": 1}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[weapon={item_damage_per_attack:0}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[damage=248,weapon={item_damage_per_attack:2}]", "00", ``},
			{"stick[weapon={item_damage_per_attack:2}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:stick"}`},
			{"stick[weapon={}]", "", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
			{"iron_sword[damage=2147483647]", "00", ``},
			{"iron_sword[damage=248,weapon={item_damage_per_attack:2147483647}]", "01bf0701001dffffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[damage=20,weapon={item_damage_per_attack:2147483630}]", "01bf0701001deeffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483630}}, count: 1, id: "minecraft:iron_sword"}`},
			{"iron_sword[damage=999]", "00", ``},
			{"iron_sword[damage=999,weapon={item_damage_per_attack:0}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}, "minecraft:damage": 999}, count: 1, id: "minecraft:iron_sword"}`},
		} {
			var revision int32
			d.observe = func(p conformance.Packet) {
				if p.ID != server.IDPlayContainerSlot {
					return
				}
				r := protocol.NewPacketReader(p.Data)
				m, a := r.VarInt()
				v, b := r.VarInt()
				s, c := r.Short()
				count, h := r.VarInt()
				id, k := r.VarInt()
				item, _ := world.ItemName(id)
				if a != nil || b != nil || c != nil || h != nil || k != nil || m != 0 || s != 36 || revision != 0 || v <= 0 || count != 1 || !(tc.item == item || strings.HasPrefix(tc.item, item+"[")) {
					t.Fatalf("%s bad install %x", tc.item, p.Data)
				}
				revision = v
			}
			d.command("item replace entity @s weapon.mainhand with "+tc.item, "commands.item.entity.set.success.single")
			d.waitPlayerFrames("hitClock", 12)
			if revision == 0 {
				t.Fatalf("%s missing install", tc.item)
			}
			a := spawnStandTarget(t, d, i, "")
			want := "wobble strong"
			if strings.HasPrefix(tc.item, "iron_sword") {
				want = "wobble sweep " + standStraightSweep
				if tc.item != "iron_sword[!weapon]" {
					swords++
				}
			} else {
				sticks++
			}
			if tc.saved == "" {
				broken++
				want += fmt.Sprintf(" event%d.47", d.peer.EntityID)
			}
			if tc.wire != "" {
				want += fmt.Sprintf(" slot.00%02x0024%s", revision+1, tc.wire)
			}
			a.attack(d, want)
			d.observe = nil
			if tc.saved == "" {
				relReplies(t, d, "data get entity @s SelectedItem", "arguments.nbtpath.nothing_found")
			} else {
				relData(t, d, "data get entity @s SelectedItem", tc.saved)
			}
			for _, counter := range []struct {
				key   string
				value int64
			}{{"sword", swords}, {"rod", sticks}, {"broken", broken}} {
				if counter.value == 0 {
					relReplies(t, d, "scoreboard players get @s "+counter.key, "commands.scoreboard.players.get.null")
				} else if got := d.playerScore(counter.key); got != counter.value {
					t.Fatalf("%s %s got %d want %d", tc.item, counter.key, got, counter.value)
				}
			}
			d.command("kill @e[tag=Target,limit=1]", "commands.kill.success.single")
		}
	})
}
