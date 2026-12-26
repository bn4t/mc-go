//go:build blackbox

package blackbox

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"mc-go/internal/server"
)

// TestExecuteAtSummonParity distinguishes moving the command origin
// from changing the executor. Wait for the remote chunk before summoning.
func TestExecuteAtSummonParity(t *testing.T) {
	runEntityReach(t, "ForkOrigin", func(m *entityReachProbe) {
		t := m.t
		movingBorderReply(t, m.command("forceload add 100 0"), "commands.forceload.added.single")
		for ready := false; !ready; {
			marker := fmt.Sprintf("loaded-anchor-%d", m.serial)
			for _, p := range m.command(fmt.Sprintf("execute if loaded 100 -60 0 run tellraw @s %q", marker)) {
				if compactSaveLiteralToken(p, marker) {
					ready = true
				}
			}
		}
		position := func(target string, want [3]float64) {
			t.Helper()
			replies := m.command("data get entity " + target + " Pos")
			movingBorderReply(t, replies, "commands.data.entity.query")
			for _, p := range replies {
				if p.ID != server.IDPlaySystemChatCB {
					continue
				}
				text := chatTextBlackbox(t, p.Data)
				nums := posNum.FindAllString(text, -1)
				if len(nums) != 3 {
					continue
				}
				for i, num := range nums {
					v, err := strconv.ParseFloat(strings.TrimSuffix(num, "d"), 64)
					if err != nil || v != want[i] {
						t.Fatalf("%s at %s, want %v", target, text, want)
					}
				}
				return
			}
			t.Fatalf("no position for %s", target)
		}
		position("@s", [3]float64{0.5, -60, 0.5})
		for _, kind := range []string{"at", "as"} {
			tag := "exa" + kind
			anchor := "@e[type=minecraft:fox,tag=" + tag + ",limit=1]"
			movingBorderReply(t, m.command(`summon minecraft:fox 100.5 -60 0.5 {NoAI:1b,Tags:["`+tag+`"]}`), "commands.summon.success")
			position(anchor, [3]float64{100.5, -60, 0.5})
			movingBorderReply(t, m.command(`execute `+kind+" "+anchor+` run summon minecraft:wolf ~2 ~ ~ {NoAI:1b,Tags:["`+tag+`"]}`), "commands.summon.success")
			x := 2.5
			if kind == "at" {
				x = 102.5
			}
			position("@e[type=minecraft:wolf,tag="+tag+",limit=1]", [3]float64{x, -60, 0.5})
		}
	})
}
