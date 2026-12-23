//go:build blackbox

package blackbox

import "testing"

// A targeted Attack is distinct from the Player Action spear jab.
// Each packet addresses a new, full-health target at ordinary melee range.
func TestSpearTargetedAttackWireParity(t *testing.T) {
	runEntityReach(t, "JabTarget", func(m *entityReachProbe) {
		t := m.t
		for _, mode := range []string{"creative", "survival"} {
			if mode == "survival" {
				movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
			}
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			for i, item := range []string{"wooden_sword", "wooden_spear", "stone_spear", "copper_spear", "iron_spear", "golden_spear", "diamond_spear", "netherite_spear", "iron_sword"} {
				movingBorderReply(t, m.command("item replace entity @s weapon.mainhand with "+item), "commands.item.entity.set.success.single")
				if got := queryNoteUseHands(t, m.ctx, m.client, int32(521+i)); got != [2]noteUseStack{{"minecraft:" + item, 1}, {}} {
					t.Fatalf("wanted %s, got %v", item, got)
				}
				want := item == "wooden_sword" || item == "iron_sword"
				if hit := m.attackGolem(2.5, false); hit != want {
					t.Errorf("%s %s targeted attack hit=%t, want %t", mode, item, hit, want)
				}
			}
		}
	})
}
