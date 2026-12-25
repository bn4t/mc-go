//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

// Exercise every accepted ordered pair at every level, including the
// empty selection and regeneration with no primary. The expected menu
// values are independent of the server-side pair validator.
func TestBeaconValidChoicesParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		v := p.a
		v.prepare(map[int]string{1: "32"}, "inventory.0 with iron_ingot 32")
		p.open(v, 1, 0)
		p.open(p.b, 2, 0)
		sendStaleCollectClick(v.t, v.peer, v.window, v.state, 1, 0)
		p.expect("take all payments", []string{"s1=0", "cursor=32"}, nil)
		codes := map[string]int{"": 0, "speed": 1, "haste": 3, "resistance": 11, "jump_boost": 8, "strength": 5, "regeneration": 10}
		primary := []string{"speed", "haste", "resistance", "jump_boost", "strength"}
		var previous [2]string
		left := 32
		for level, count := range []int{0, 2, 4, 5, 5} {
			if level > 0 {
				y := -60 - level
				v.command(fmt.Sprintf("fill 4 %d 4 12 %d 12 iron_block", y, y), "commands.fill.success")
				sounds := []string{"sound=154"}
				if level == 1 {
					sounds = append(sounds, "sound=153")
				}
				p.cycle(append(sounds, fmt.Sprintf("p0=%d", level))...)
			}
			selectPair := func(first, second string) {
				v.t.Helper()
				left--
				p.pay(left)
				current := [2]string{first, second}
				var changed []string
				for i, name := range current {
					if name != previous[i] {
						changed = append(changed, fmt.Sprintf("p%d=%d", i+1, codes[name]))
					}
				}
				p.choose(level, first, second, changed...)
				previous = current
			}
			start := left
			for _, name := range primary[:count] {
				selectPair(name, "")
				if level == 4 {
					selectPair(name, name)
					selectPair(name, "regeneration")
				}
			}
			if level == 4 {
				selectPair("", "regeneration")
			}
			selectPair("", "")
			if want := [...]int{1, 3, 5, 6, 17}[level]; start-left != want {
				v.t.Fatalf("level %d spent %d want %d", level, start-left, want)
			}
		}
		if left != 0 {
			v.t.Fatalf("remaining payments %d", left)
		}
		p.close(v)
		p.close(p.b)
	})
}
