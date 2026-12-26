//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
)

// A zero-damage hit lets the smallest slime and magma cube survive
// for a separate lethal hit. Listen on the same frozen world frame.
func TestCubeDamageVoiceParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("time set 18000", "commands.time.set.absolute")
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		d.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
		d.command("gamerule minecraft:max_entity_cramming 0", "commands.gamerule.set")
		d.extra = []int32{0x74}
		for j, tc := range []struct {
			kind         string
			src          int32
			small, large [2]int32
		}{
			{"sulfur_cube", 6, [2]int32{1964, 1963}, [2]int32{1935, 1933}},
			{"slime", 5, [2]int32{1547, 1546}, [2]int32{1495, 1494}},
			{"magma_cube", 5, [2]int32{964, 949}, [2]int32{963, 962}},
		} {
			for k, size := range []int{-1, 0, 1, 2, 3, 5} {
				x, z := 1.5+float64(k%3)*5, 1.5+float64((k/3+j*2)%3)*5
				tag := fmt.Sprintf("CubeVoice%d%d", j, k)
				sel := "@e[tag=" + tag + ",limit=1]"
				d.command(fmt.Sprintf("summon %s %.1f -60 %.1f {Tags:[%s],NoAI:1b,Size:%d,Health:100f,PersistenceRequired:1b}", tc.kind, x, z, tag, size), "commands.summon.success")
				d.advance(1)
				relData(t, d, "data get entity "+sel+" Size", fmt.Sprint(max(0, size)))
				pair := tc.large
				if size <= 0 {
					pair = tc.small
				}
				for leg, cmd := range []string{"damage " + sel + " 0 minecraft:mob_attack", "kill " + sel} {
					var heard []voiceSound
					d.observe = func(f conformance.Packet) {
						if f.ID == 0x74 || f.ID == 0x75 {
							heard = append(heard, voiceSounds([]string{fmt.Sprintf("%#x:%s", f.ID, f.Data)})...)
						}
					}
					relReplies(t, d, cmd, []string{"commands.damage.success", "commands.kill.success.single"}[leg])
					d.observe = nil
					want := []voiceSound{{"0x75", pair[leg], tc.src, int32(x * 8), -480, int32(z * 8), 0.4 * float32(max(1, size+1))}}
					if !slices.Equal(heard, want) {
						t.Fatalf("%s size %d %s heard %v want %v", tc.kind, size, cmd, heard, want)
					}
					if leg == 0 {
						d.advance(12)
						d.command("execute if entity "+sel, "commands.execute.conditional.pass_count")
					}
				}
			}
		}
	})
}
