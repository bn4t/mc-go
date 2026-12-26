//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

// The same nonzero seed and capacity produce the same five slots on
// every access path. Check the latent fields first so a setup failure
// cannot be mistaken for an empty roll.
func TestHopperLootAccessParity(t *testing.T) {
	runInitiallyFrozen(t, "SlotHopper", func(m *entityReachProbe) {
		t := m.t
		const table = "minecraft:chests/simple_dungeon"
		pos := [3]int32{2, -60, 0}
		age := m.age()
		step := func() { m.step(age, 1); age++ }
		slot := func(i int8, name string, n int32) any {
			return map[string]any{"Slot": i, "count": n, "id": "minecraft:" + name}
		}
		check := func(label string, p [3]int32, cooldown int32, items ...any) {
			t.Helper()
			want := map[string]any{"components": map[string]any{}}
			if p[0] != 3 {
				want["TransferCooldown"] = cooldown
			}
			if len(items) == 0 {
				want["LootTable"], want["LootTableSeed"] = table, int64(92)
			} else {
				want["Items"] = nbt.List{Elem: nbt.TagCompound, Items: items}
			}
			got := editorBlockTag(m, p, nil)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s at %v got %#v, want %#v", label, p, got, want)
			}
		}
		for _, action := range []string{"idle", "disabled", "cooldown", "push", "receive", "read", "write", "extract", "predicate", "data", "loot", "insert"} {
			for _, coord := range []string{"1 -60 0", "2 -60 0", "3 -60 0", "2 -59 0", "2 -61 0"} {
				m.command("setblock " + coord + " stone strict")
			}
			enabled := action != "disabled" && action != "receive" && action != "extract"
			var cooldown int32
			switch action {
			case "disabled":
				m.command("setblock 2 -61 0 redstone_block strict")
			case "cooldown":
				cooldown = 2
			case "push":
				m.command("setblock 3 -60 0 barrel strict")
				noteUseCondition(t, m.movingBorderDriver, "if block 3 -60 0 barrel")
			case "receive":
				m.command("setblock 2 -61 0 redstone_block strict")
				m.command(`setblock 1 -60 0 hopper[facing=east]{TransferCooldown:0,Items:[{Slot:0b,id:"minecraft:stone",count:3}]} strict`)
				noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 hopper[facing=east,enabled=true]")
				check("before receive", [3]int32{1, -60, 0}, 0, slot(0, "stone", 3))
			case "extract":
				cooldown = 9
				m.command("setblock 2 -61 0 hopper[facing=east,enabled=true]{TransferCooldown:0} strict")
				noteUseCondition(t, m.movingBorderDriver, "if block 2 -61 0 hopper[facing=east,enabled=true]")
			case "idle":
			default:
				cooldown = 9
			}
			state := fmt.Sprintf("hopper[enabled=%t,facing=east]", enabled)
			m.command(fmt.Sprintf(`setblock 2 -60 0 %s{TransferCooldown:%d,LootTable:"%s",LootTableSeed:92L} strict`, state, cooldown, table))
			noteUseCondition(t, m.movingBorderDriver, "if block 2 -60 0 "+state)
			check("initial "+action, pos, cooldown)
			items := []any{slot(0, "gunpowder", 3), slot(1, "wheat", 1), slot(2, "wheat", 3), slot(3, "gold_ingot", 2), slot(4, "pumpkin_seeds", 3)}
			switch action {
			case "idle":
				step()
			case "disabled":
				step()
				items = nil
			case "cooldown":
				step()
				check("not ready", pos, 1)
				step()
				cooldown = 0
			case "push":
				step()
				check("pushed", [3]int32{3, -60, 0}, 0, slot(0, "gunpowder", 1))
				items[0] = slot(0, "gunpowder", 2)
				cooldown = 8
			case "receive":
				step()
				check("source still full", [3]int32{1, -60, 0}, 0, slot(0, "stone", 3))
			case "extract":
				step()
				check("extracted", [3]int32{2, -61, 0}, 8, slot(0, "gunpowder", 1))
				items[0] = slot(0, "gunpowder", 2)
				cooldown = 8
			case "read":
				m.command("item replace entity @s weapon.mainhand from block 2 -60 0 container.0")
				noteUseCondition(t, m.movingBorderDriver, "if items entity @s weapon.mainhand minecraft:gunpowder")
			case "write":
				m.command("item replace block 2 -60 0 container.0 with stone 4")
				items[0] = slot(0, "stone", 4)
			case "predicate":
				noteUseCondition(t, m.movingBorderDriver, "if items block 2 -60 0 container.* minecraft:wheat")
			case "data":
				m.command("data get block 2 -60 0 Items")
				items = nil
			case "loot":
				movingBorderReply(t, m.command("loot replace block 2 -60 0 container.0 1 loot minecraft:blocks/dirt"), "commands.drop.success.single")
				items[0] = slot(0, "dirt", 1)
			case "insert":
				// None of the five rolled slots can accept dirt.
				m.command("loot insert 2 -60 0 loot minecraft:blocks/dirt")
			}
			check(action, pos, cooldown, items...)
			m.expectAge(age)
		}
	})
}
