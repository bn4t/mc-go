package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestBlastExposureCollisionShapes(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	origin := [3]float64{10.5, 132.5, 10.5}
	half, h := playerPoseDims(0)
	player := cellBox{10.5 - half, 132, 6.5 - half, 10.5 + half, 132 + h, 6.5 + half}
	wall := world.Pos{X: 10, Y: 132, Z: 8}
	// The 45 samples distinguish opposite half slabs and two narrow
	// shapes in the same cell. Only collision counts, not liquid volume.
	for _, tc := range []struct {
		name    string
		props   map[string]string
		visible int
	}{
		{"air", nil, 45}, {"bedrock", nil, 0}, {"stone_slab", nil, 27},
		{"stone_slab", map[string]string{"type": "top"}, 18}, {"glass_pane", nil, 32},
		{"oak_fence", nil, 20}, {"water", nil, 45},
	} {
		state, ok := world.BlockStateOf(tc.name, tc.props)
		if !ok {
			t.Fatal(tc.name)
		}
		d.w.SetBlock(wall, state)
		if got, want := blastExposure(d, player, origin), float64(float32(tc.visible)/45); got != want {
			t.Errorf("%s %v exposure %.16g want %.16g", tc.name, tc.props, got, want)
		}
	}
	e := &Entity{Type: mustEntityType("iron_golem"), X: 13.5, Y: 132, Z: 10.5}
	wall = world.Pos{X: 12, Y: 132, Z: 10}
	d.w.SetBlock(wall, world.Stone)
	if got := blastExposure(d, mobBlastBox(e), origin); got != float64(float32(3.0/7.0)) {
		t.Errorf("golem exposure %.16g", got)
	}
	if got := blastExposure(s.dims[dimNether], mobBlastBox(e), origin); got != 1 {
		t.Errorf("wrong dimension %.16g", got)
	}
}

func TestMobBlastDamageAndImpulse(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	spawn := func() *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType("iron_golem"), Dim: d.name, X: 15.5, Y: 132, Z: 10.5, Living: true, NoAI: true, Health: 100, MaxHealth: 100})
	}
	moving, immune, saved, far, absent, dormant, partial := spawn(), spawn(), spawn(), spawn(), spawn(), spawn(), spawn()
	moving.MotionX, moving.MotionY, moving.MotionZ = .1, -.2, .3
	const attr = "explosion_knockback_resistance"
	immune.AttrBase = map[string]float64{attr: 1}
	partial.AttrBase = map[string]float64{attr: .25}
	partial.AttrMods = map[string]map[string]attrMod{attr: {"test:cover": {value: .5}}}
	saved.Invulnerable = true
	far.X = 20.49
	absent.Dim = dimNether
	dormant.Dormant = true
	s.explodeRespawnBlock(d, world.Pos{X: 10, Y: 132, Z: 10}, true)
	for _, e := range []*Entity{absent, far, dormant} {
		if e.Health != 100 || e.HurtTime != 0 || e.MotionX != 0 || e.MotionY != 0 {
			t.Errorf("unrelated victim %d health=%g velocity=%v", e.ID, e.Health, [3]float64{e.MotionX, e.MotionY, e.MotionZ})
		}
	}
	for _, e := range []*Entity{moving, immune, partial} {
		if e.Health != 72.92435 || e.LastDamageType != "bad_respawn_point" || e.HurtTime != 10 || !e.HurtMarked {
			t.Errorf("hit %d health=%g source=%s hurt=%d marked=%t", e.ID, e.Health, e.LastDamageType, e.HurtTime, e.HurtMarked)
		}
	}
	if saved.Health != 100 || saved.HurtMarked {
		t.Errorf("invulnerable victim %g marked=%t", saved.Health, saved.HurtMarked)
	}
	for _, tc := range []struct {
		e      *Entity
		motion [3]float64
	}{
		{moving, [3]float64{.5682463815808784, -.03189954186759192, .3}},
		{immune, [3]float64{}},
		{partial, [3]float64{.1170615953952196, .04202511453310202, 0}},
		{saved, [3]float64{.4682463815808784, .1681004581324081, 0}},
	} {
		e := tc.e
		if got := [3]float64{e.MotionX, e.MotionY, e.MotionZ}; got != tc.motion || !e.NeedsSync {
			t.Errorf("motion %d %v want %v sync=%t", e.ID, got, tc.motion, e.NeedsSync)
		}
	}
}
