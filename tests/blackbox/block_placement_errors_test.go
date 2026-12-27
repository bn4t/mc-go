//go:build blackbox

package blackbox

import "testing"

// The same argument must underline the same suffix in a direct command,
// a nested leaf and a branch whose condition fails before dispatch.
// In particular, extra spaces before the mode must prevent placement.
func TestBlockPlacementErrorOffsetsParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 225, "f334f5ced9bdd276245cc5d1f4e13b96cf884295122c2d013d74e149e1ec267a", func(d *combatClock) []string {
		positions := []string{
			"^ ~ ^1",
			"^NaN ^ ^",
			"^ ^ ^1e2",
			"^ ^ ^NaN",
			"^ ^1e2 ^",
			"^1e2 ^ ^",
			"^ ^. ^",
			"~ ^ ~",
			"~ ~ ~x",
			"~a ~ ~",
			"1 2 xyz",
			"1.1 2 3",
			"1 2 3.0",
			"2147483648 1 1",
			"~ ~ ~1e2",
			"^2 ^ ~",
			"^ ^1 ^~",
			"^1 ^x ^2",
			"~1.5 ^1 ~",
			"^1 ^2 0",
			"~1.0k 0 1",
			"~2 ~1.2x ~",
			"~ ~0 ~0!",
			"1k 2 3",
			"~ ~-.3 ~x",
		}
		states := []string{
			"stone[",
			"stone[]x",
			"stone{}x",
			"diamond",
			"grass",
			"STONE",
			"Stone",
			"minecraft:Stone",
			"stone!",
			"!stone",
			"1:2:3",
			"a:b:c",
			"minecraft::stone",
			":stoneX",
			"..:stone",
			"minecraft:oak_log[axis=x]extra",
			"stone x",
			"stone    replace",
			"oak_log[]!",
			"oak_log[axis",
			"oak_log[axis=",
			"oak_log[axis=y",
			"oak_log[axis=z,",
			"oak_log[axis=x foo]",
			"oak_log[axis=bad]",
			"oak_log[axis='bad']",
			"oak_log['axis'=bad]",
			"oak_log[Axis=X]",
			"oak_log[axis=X]",
			"oak_log[axis=x,axis=y]",
			"oak_log[axis=x,no=bad]",
			"oak_log[axis=x, axis=y]",
			"oak_log[\"axis\"=y]oops",
			"oak_log[ax",
			"oak_log[]{}extra",
			"oak_log[axis = bad]",
			"stone[ foo = bar ]",
			"stone[foo",
			"stone[foo]",
			"stone[ ]x",
			"stone{",
			"stone{hello",
			"stone{a:",
			"stone{}[x=y]",
			"stone{a:1} x",
			"stone replace now",
			"stone strict now",
			"stone keep now",
			"stone destroy now",
			"stone anything",
		}
		var commands []string
		for _, prefix := range []string{"", "execute run ", "execute if items entity @s weapon.mainhand diamond run "} {
			for _, pos := range positions {
				commands = append(commands, prefix+"setblock "+pos+" stone")
			}
			for _, state := range states {
				commands = append(commands, prefix+"setblock 1 2 3 "+state)
			}
		}
		return commands
	})
}
