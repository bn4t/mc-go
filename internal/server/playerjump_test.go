package server

import (
	"mc-go/api/frontend"
	"mc-go/internal/world"
	"testing"
)

func TestSprintJumpSurfaces(t *testing.T) {
	s := simulationTestServer(t)
	sess := survivalSession(t, s, "Runner")
	s.simulationAction(func() {
		sess.setEntityID(s.entities.Spawn(&Entity{}).ID)
		s.world.SetBlock(world.Pos{X: 1, Y: 10}, world.BlockStateMust("honey_block"))
		sess.sprinting = true
		start := frontend.Movement{X: 1.5, Y: 10.9375, Z: .5, Yaw: 0, OnGround: true}
		end := frontend.Movement{X: .5, Y: 11.4375, Z: .5, Yaw: 90}
		if got := s.supportedPlayerTakeoffOwned(sess, start, end).impulse; got != [3]float64{0, .20999999344348907, .2} {
			t.Errorf("turn off honey: got %v", got)
		}
		s.world.SetBlock(world.Pos{Y: 9}, world.Stone)
		start.X, start.Y = .5, 10
		end.X = 1.5
		if got := s.supportedPlayerTakeoffOwned(sess, start, end).impulse; got != [3]float64{0, .41999998688697815, .0800000011920929} {
			t.Errorf("turn over honey: got %v", got)
		}
	})
}

func TestSprintJumpEfficiency(t *testing.T) {
	s := simulationTestServer(t)
	sess := survivalSession(t, s, "Runner")
	s.simulationAction(func() {
		const attr = "movement_efficiency"
		e := s.entities.Spawn(&Entity{AttrMods: map[string]map[string]attrMod{
			attr: {"test:scale": {op: 2, value: -.5}},
		}})
		sess.entityID.Store(e.ID)
		sess.sprinting = true
		s.world.SetBlock(world.Pos{Y: 10}, world.BlockStateMust("soul_sand"))
		start := frontend.Movement{X: .5, Y: 10.875, Z: .5, OnGround: true}
		end := frontend.Movement{X: .5, Y: 11.375, Z: .5}
		check := func(want float64) {
			t.Helper()
			if got := s.supportedPlayerTakeoffOwned(sess, start, end).impulse[2]; got != want {
				t.Errorf("sprint velocity %v, want %v", got, want)
			}
		}
		const slow = .0800000011920929
		check(slow)
		sess.setPos(start.X, start.Y, start.Z, 0, 0, true)
		boots, _ := world.ItemID("diamond_boots")
		sess.inv[slotArmorStart+3] = ItemStack{ID: boots, Ench: "soul_speed:1", Count: 1}
		s.updatePlayerArmorAttributes(sess)
		check(.14000000953674316)
		if mod := e.AttrMods[attr][soulSpeedModifier]; mod.value != 1 || mod.permanent {
			t.Fatal("expected transient movement efficiency on soul sand")
		}
		sess.inv[slotArmorStart+3] = ItemStack{}
		s.updatePlayerArmorAttributes(sess)
		if len(e.AttrMods[attr]) != 1 {
			t.Fatal("removing boots should leave only the total multiplier")
		}
		check(slow)
		e.AttrBase = map[string]float64{attr: 4}
		check(.2)
		e.AttrBase[attr] = -1
		check(slow)
	})
}
