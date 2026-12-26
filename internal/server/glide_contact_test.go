package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestGlideSampledWater(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "WaterPilot")
	sess.active.Store(true)
	sess.setMode(GameModeSurvival)
	sess.inv[slotArmorStart+1] = ItemStack{ID: world.ItemIDs["elytra"], Count: 1}
	d := sess.dimension()
	pos := world.Pos{X: 9, Y: 150, Z: 8}
	water, _ := world.BlockStateOf("water", nil)
	sample := func(x float64) {
		sess.setPos(x, 150, 8.5, 90, 0, false)
		s.refreshPlayerFallWater(sess, d.w, s.playerFluidBox(sess, x, 150, 8.5), 150)
	}
	check := func(want bool) {
		t.Helper()
		s.tryStartFallFlying(sess)
		if sess.fallFlying != want {
			t.Fatalf("water=%v, glide=%v, want %v", sess.inWater, sess.fallFlying, want)
		}
		if want {
			s.stopFallFlying(sess)
		}
	}
	s.simulationAction(func() {
		sample(8.75)
		s.setSilentBlock(d, pos, water)
		check(true)
		sample(8.7009)
		check(true)
		sample(8.7011)
		check(false)
		s.setSilentBlock(d, pos, 0)
		check(false)
		sample(8.7011)
		check(true)
	})
}
