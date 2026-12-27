package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestNegativeEnterBlockFeet(t *testing.T) {
	for _, test := range []struct{ block, id, crit string }{
		{"end_gateway", "minecraft:end/enter_end_gateway", "entered_end_gateway"},
		{"water", "minecraft:recipes/transportation/oak_boat", "in_water"},
	} {
		t.Run(test.block, func(t *testing.T) {
			s, q := enterBlockAdvancementSession(t)
			q.world().SetBlock(world.Pos{X: -5, Y: -56, Z: -9}, world.BlockStateMust(test.block))
			for _, pos := range [][3]float64{{-5.5, -56, -9}, {-5, -56.01, -9}, {-5, -56, -9.5}, {-5.5, -56.25, -9.5}, {-4, -56, -9}} {
				q.setPos(pos[0], pos[1], pos[2], 0, 0, false)
				s.fireEnterBlock(q)
				if q.advDone[test.id] || q.advCrits[test.id][test.crit] != 0 {
					t.Fatalf("granted outside at %v", pos)
				}
			}
			q.setPos(-4.5, -55.875, -8.5, 0, 0, false)
			s.fireEnterBlock(q)
			if !q.advDone[test.id] || q.advCrits[test.id][test.crit] == 0 {
				t.Fatal("missing entry criterion")
			}
			if test.block == "water" && !q.unlockedRecipes[recipeIndex["oak_boat"]] {
				t.Fatal("missing boat")
			}
			n := len(q.sendCh)
			q.setPos(-5, -56, -9, 0, 0, false)
			s.fireEnterBlock(q)
			if len(q.sendCh) != n {
				t.Fatal("re-entering repeated a reward")
			}
		})
	}
}
