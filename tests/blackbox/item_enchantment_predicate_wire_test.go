//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/world"
)

func TestItemEnchantmentPredicateWireParity(t *testing.T) {
	const player = "EnchantCheck"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, player)
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			for _, tc := range []struct {
				item, components, ench, stored string
				yes, no                        []string
			}{
				{
					"stone_shovel", "", "", "",
					[]string{"enchantments", "enchantments={}", "!stored_enchantments"},
					[]string{"!enchantments", "stored_enchantments={}", "enchantments={efficiency:2}"},
				},
				{
					"stone_shovel", "[enchantments={efficiency:2}]", "8:2", "",
					[]string{
						"enchantments={efficiency:2}", `minecraft:enchantments={"minecraft:efficiency":2}`,
						"!enchantments={efficiency:1}", "count=1,enchantments={efficiency:2}",
					},
					[]string{
						"enchantments={}", "enchantments={efficiency:3}",
						"stored_enchantments={efficiency:2}", "!enchantments={efficiency:2}",
					},
				},
				{
					"stone_shovel", "[enchantments={efficiency:2,unbreaking:1}]", "40:1,8:2", "",
					[]string{"enchantments={unbreaking:1,efficiency:2}"},
					[]string{"enchantments={efficiency:2}"},
				},
				{
					"enchanted_book", "", "", "",
					[]string{"stored_enchantments", "stored_enchantments={}"},
					[]string{"!stored_enchantments"},
				},
				{
					"enchanted_book", "[stored_enchantments={efficiency:2}]", "", "8:2",
					[]string{"minecraft:stored_enchantments={efficiency:2}", "enchantments={}"},
					[]string{"enchantments={efficiency:2}", "stored_enchantments={}"},
				},
			} {
				stack := tc.item + tc.components
				if err := c.Command("item replace entity @s weapon.mainhand with minecraft:" + stack); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, ctx, c, stack, func(p conformance.Packet) bool {
					st, _, ok := openBookHeldSlot(t, p, 0)
					if !ok || st.ID != world.ItemIDs[tc.item] || st.Count != 1 {
						return false
					}
					if st.Ench != tc.ench || st.StoredEnch != tc.stored {
						t.Fatalf("%s active=%q stored=%q", stack, st.Ench, st.StoredEnch)
					}
					return true
				})
				for group, tests := range [][]string{tc.yes, tc.no} {
					for _, test := range tests {
						// Both branches must parse. An invalid predicate can't pass a negative case by staying silent.
						for branch, cond := range []string{"if", "unless"} {
							marker := fmt.Sprintf("predicate-%d", d.serial)
							cmd := fmt.Sprintf("execute %s items entity @s weapon.mainhand minecraft:%s[%s] run tellraw @s %q", cond, tc.item, test, marker)
							got := slices.ContainsFunc(d.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, marker) })
							if got != (group == branch) {
								t.Errorf("%s: %s marker=%v", stack, cmd, got)
							}
						}
					}
				}
			}
		})
	}
}
