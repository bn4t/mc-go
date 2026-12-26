package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestTestPointLifetime(t *testing.T) {
	s := New("unused")
	d := s.dims[dimOverworld]
	hit := world.Pos{X: -5, Y: 71, Z: 7}
	block, ok := world.BlockState("test_instance_block")
	if !ok {
		t.Fatal("missing test block")
	}
	a, b := world.Pos{X: -6, Y: 69, Z: 5}, world.Pos{X: -7, Y: 69, Z: 6}
	restore := func(pos world.Pos) {
		d.w.SetBlock(pos, block)
		data := testInstanceData{size: [3]int32{4, 4, 5}, test: "minecraft:always_pass"}
		s.restoreGenericBlockEntity(d, pos, testInstanceBlockEntityID, map[string]any{"data": data.native()})
	}
	clear := func(pos world.Pos) {
		d.w.SetBlock(pos, world.Air)
		s.genericBEOnWrite(d, pos, world.Air, block)
	}
	expect := func(pos world.Pos) {
		t.Helper()
		origin, key, yes := s.containingTestInstance(d, hit)
		if !yes || key != "minecraft:always_pass" || origin != (world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z + 1}) {
			t.Fatalf("selected %v %q %v, want controller %v", origin, key, yes, pos)
		}
	}
	// New controllers and restored records enter the same section.
	d.w.SetBlock(a, block)
	if s.testInstanceAt(d, a) == nil {
		t.Fatal("missing new controller")
	}
	restore(b)
	restore(a)
	expect(a)
	restore(a)
	s.testInstanceAt(d, a)
	expect(a)
	section := world.Pos{X: -1, Y: 4, Z: 0}
	group := d.testPoints[section]
	if group == nil || len(group.points) != 2 {
		t.Fatalf("edited section: %+v", group)
	}
	clear(a)
	expect(b)
	restore(a)
	expect(b)
	if _, _, yes := s.containingTestInstance(s.dims[dimNether], hit); yes {
		t.Fatal("leaked to Nether")
	}
	clear(a)
	clear(b)
	if len(d.testPoints) != 0 {
		t.Fatalf("empty section retained: %+v", group)
	}
	if _, _, yes := s.containingTestInstance(d, hit); yes {
		t.Fatal("stale controller")
	}
}
func TestTestPointCapacity(t *testing.T) {
	d := new(dimension)
	for x := 0; x < 13; x++ {
		d.addTestPoint(world.Pos{X: x, Y: 64})
	}
	group := d.testPoints[world.Pos{Y: 4}]
	if group == nil || group.width != 32 {
		t.Fatalf("after insert: %+v", group)
	}
	for x := 0; x < 13; x++ {
		d.removeTestPoint(world.Pos{X: x, Y: 64})
	}
	d.addTestPoint(world.Pos{X: 6, Y: 69, Z: 5})
	if got := d.testPoints[world.Pos{Y: 4}]; got == nil || got.width != 32 || len(got.points) != 1 {
		t.Fatalf("after reuse: %+v", got)
	}
}

func TestTestPointCollisionGrowth(t *testing.T) {
	d := new(dimension)
	for x := 0; x < 9; x++ {
		d.addTestPoint(world.Pos{X: x, Y: 71, Z: (6 - x) & 15})
		want := 16
		if x == 8 {
			want = 32
		}
		if group := d.testPoints[world.Pos{Y: 4}]; group == nil || group.width != want {
			t.Fatalf("%d points: section %+v, want width %d", x+1, group, want)
		}
	}
}
