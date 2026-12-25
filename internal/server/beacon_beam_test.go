package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestBeaconBeamWindow(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: -9, Y: 4, Z: 17}
	containerPlace(t, s, "beacon", pos)
	be := d.beacons[pos]
	put := func(dy int, block string) {
		t.Helper()
		state, ok := world.BlockState(block)
		if !ok {
			t.Fatal(block)
		}
		cell := pos
		cell.Y += dy
		d.w.SetBlock(cell, state)
	}
	check := func(done, visible bool, offset int) {
		t.Helper()
		if got := s.scanBeaconBeam(d, pos, be); got != done || be.beamVisible != visible || be.scanOffset != offset {
			t.Fatalf("completed %t beam %t offset %d want %t %t %d", got, be.beamVisible, be.scanOffset, done, visible, offset)
		}
	}
	put(28, "glass")
	check(false, false, 10)
	check(false, false, 20)
	check(true, true, 0)
	put(29, "red_stained_glass")
	check(false, true, 10)
	// The next segment picks up a new blocker and ends the scan.
	put(18, "stone")
	check(true, false, 0)
	put(18, "bedrock")
	check(false, false, 10)
	check(false, false, 20)
	check(false, false, 30)
	// Shrinking the heightmap below the next segment still finishes.
	put(29, "air")
	put(28, "air")
	check(true, true, 0)
	put(1, "tinted_glass")
	check(true, false, 0)
	put(1, "glass_pane")
	check(false, false, 10)
	check(true, true, 0)
}

func TestBeaconRefreshUsesSavedAge(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	containerPlace(t, s, "beacon", pos)
	be := d.beacons[pos]
	iron, _ := world.BlockState("iron_block")
	for x := 7; x <= 9; x++ {
		for z := 7; z <= 9; z++ {
			d.w.SetBlock(world.Pos{X: x, Y: 3, Z: z}, iron)
		}
	}
	s.setGameTimeBase(159)
	check := func(run int64, visible bool, level int) {
		t.Helper()
		s.clock.count = run
		s.beaconTickStep()
		if be.beamVisible != visible || be.levels != level {
			t.Fatalf("age %d beacon %+v want visible %t level %d", s.gameTime(), be, visible, level)
		}
	}
	check(0, true, 0)
	check(1, true, 1)
	cover := world.Pos{X: 8, Y: 5, Z: 8}
	stone, _ := world.BlockState("stone")
	d.w.SetBlock(cover, stone)
	check(2, false, 1)
	d.w.SetBlock(world.Pos{X: 7, Y: 3, Z: 7}, world.Air)
	check(81, false, 1)
	d.w.SetBlock(cover, world.Air)
	// The refresh uses the previously completed scan, even when
	// the current tick uncovers the beam.
	check(161, true, 1)
	check(162, true, 1)
	check(240, true, 1)
	check(241, true, 0)
}
