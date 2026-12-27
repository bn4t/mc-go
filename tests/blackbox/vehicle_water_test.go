//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

// These samples include the step of entry into water and later
// steps of the same fall. A boat already in water on its first step
// starts with buoyancy even if it has gravity disabled.
func TestBoatSurfaceEntryParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("fill 0 131 4 13 134 19 water", "commands.fill.success")
		type vec = [3]float64
		for _, kind := range []string{"oak_boat", "bamboo_raft", "oak_chest_boat"} {
			for i, tc := range []struct {
				y            float64
				motion       vec
				noGravity    bool
				steps        int64
				at, velocity vec
			}{
				{135.1, vec{0, 0, 0}, false, 4, vec{4.5, 134.5385, 12.5}, vec{0, 0, 0}},
				{134.9, vec{0, 0, 0}, false, 2, vec{4.5, 134.5385, 12.5}, vec{0, 0, 0}},
				{134.88, vec{0, 0, 0}, false, 1, vec{4.5, 134.8507290665064, 12.5}, vec{0, -0.02927093349358937, 0}},
				{134.8, vec{0, 0, 0}, false, 4, vec{4.5, 134.64472160334293, 12.5}, vec{0, -0.04855625396629684, 0}},
				{134.5, vec{0, 0, 0}, false, 1, vec{4.5, 134.5019085536859, 12.5}, vec{0, 0.0019085536858974364, 0}},
				{134.33, vec{0, 0, 0}, false, 2, vec{4.5, 134.37230638752774, 12.5}, vec{0, 0.026449115893119473, 0}},
				{134.01, vec{0, 0, 0}, false, 1, vec{4.5, 133.9804615384512, 12.5}, vec{0, -0.02953846154877773, 0}},
				{133.5, vec{0, 0, 0}, false, 5, vec{4.5, 133.179576922965, 12.5}, vec{0, -0.09011538464685705, 0}},
				{134.5, vec{0, 0, 0}, true, 1, vec{4.5, 134.5319085536859, 12.5}, vec{0, 0.031908553685897435, 0}},
				{134.5, vec{0.125, -0.0625, 0.25}, false, 3, vec{4.804874984413385, 134.41371772456822, 13.10974996882677}, vec{0.09112499275803586, -0.013189102637362615, 0.18224998551607172}},
				{134.88, vec{0.125, -0.0625, 0.25}, false, 4, vec{4.886887475723029, 134.57959621193316, 13.273774951446057}, vec{0.08201249130964314, -0.06757787164311663, 0.16402498261928627}},
				{133.5, vec{0.125, -0.0625, 0.25}, false, 4, vec{4.598078901970386, 133.14151847948685, 12.696157803940771}, vec{0.005125780706852696, -0.10054462142243911, 0.010251561413705392}},
				{134.5, vec{0, 0.2, 0}, false, 3, vec{4.5, 134.81377814431676, 12.5}, vec{0, 0.0584939132650033, 0}},
				{135.5, vec{0, -0.5, 0}, false, 3, vec{4.5, 134.42738549804687, 12.5}, vec{0, 0, 0}},
			} {
				if kind == "oak_chest_boat" && i >= 6 {
					break
				}
				v := tc.motion
				cmd := fmt.Sprintf("summon %s 4.5 %g 12.5 {Tags:[DryTest],Motion:[%gd,%gd,%gd],NoGravity:%t}", kind, tc.y, v[0], v[1], v[2], tc.noGravity)
				c.command(cmd, "commands.summon.success")
				c.advance(tc.steps)
				dryFieldsBB(t, c, cmd, tc.at, tc.velocity, 0, false)
				c.command("kill "+dryBodyBB, "commands.kill.success.single")
			}
		}
	})
}

// Keep the first two cart steps separate. Water changes both its
// maximum speed and gravity on the step after contact.
func TestVehicleWaterTravelParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		// Give each level its own untouched pool so a scheduled update
		// from an earlier level cannot change the launch conditions.
		type vec = [3]float64
		level := -1
		for _, tc := range []struct {
			kind         string
			level        int
			y, dy        float64
			noGravity    bool
			steps        int64
			at, velocity vec
		}{
			{"minecart", 0, 134.5, 0, false, 1, vec{4.625, 134.46, 12.75}, vec{0.11874999850988388, -0.037999999523162846, 0.23749999701976776}},
			{"minecart", 0, 134.5, 0, false, 2, vec{4.743749998509884, 134.41700000047683, 12.95}, vec{0.11281249716877939, -0.04084999903440476, 0.1899999976158142}},
			{"minecart", 0, 135.25, -0.5, false, 2, vec{4.743749998509884, 134.1920000064373, 12.95}, vec{0.11281249716877939, -0.4920999877095224, 0.1899999976158142}},
			{"minecart", 0, 134.2, -0.25, true, 3, vec{4.856562495678663, 133.48687500864267, 13.139999997615813}, vec{0.10717187096551066, -0.21434374193102132, 0.18049999547004703}},
			{"oak_boat", 0, 135.25, -0.5, false, 2, vec{4.7249999940395355, 134.5385, 12.949999988079071}, vec{0.11249999701976776, 0, 0.22499999403953552}},
			{"oak_boat", 0, 135, -0.25, false, 3, vec{4.826249988675118, 134.53724957932693, 13.152499977350235}, vec{0.10124999463558204, -0.0012504206730768498, 0.20249998927116408}},
			{"oak_boat", 0, 134.2, -0.25, true, 2, vec{4.581562497168779, 133.87314423074085, 12.663124994337558}, vec{0.02531249865889551, -0.13981730771036105, 0.05062499731779102}},
			{"oak_boat", 1, 140.5, 0, false, 1, vec{4.612499997019768, 140.49279146634615, 12.724999994039536}, vec{0.11249999701976776, -0.007208533653846155, 0.22499999403953552}},
			{"oak_boat", 1, 140.1, 0, false, 1, vec{4.612499997019768, 140.0993, 12.724999994039536}, vec{0.11249999701976776, -0.0007, 0.22499999403953552}},
			{"oak_boat", 5, 164.1, 0, false, 1, vec{4.612499997019768, 164.08914488181088, 12.724999994039536}, vec{0.11249999701976776, -0.010855118189102099, 0.22499999403953552}},
			{"oak_boat", 5, 164, 0, false, 1, vec{4.612499997019768, 163.99735001001602, 12.724999994039536}, vec{0.11249999701976776, -0.0026499899839743605, 0.22499999403953552}},
			{"oak_boat", 8, 182.1, 0, false, 1, vec{4.612499997019768, 182.0993, 12.724999994039536}, vec{0.11249999701976776, -0.0007, 0.22499999403953552}},
		} {
			if tc.level != level {
				level = tc.level
				top := 134 + 6*level
				c.command(fmt.Sprintf("fill 1 %d 6 10 %d 18 water", top-3, top-1), "commands.fill.success")
				c.command(fmt.Sprintf("fill 1 %d 6 10 %d 18 water[level=%d]", top, top, level), "commands.fill.success")
			}
			c.command(fmt.Sprintf("execute if block 4 %d 12 water[level=%d]", 134+6*level, level), "commands.execute.conditional.pass")
			cmd := fmt.Sprintf("summon %s 4.5 %g 12.5 {Tags:[DryTest],Rotation:[37f,15f],Motion:[0.125d,%gd,0.25d],NoGravity:%t}", tc.kind, tc.y, tc.dy, tc.noGravity)
			c.command(cmd, "commands.summon.success")
			c.advance(tc.steps)
			dryFieldsBB(t, c, cmd, tc.at, tc.velocity, 0, false)
			c.command("kill "+dryBodyBB, "commands.kill.success.single")
		}
	})
}
