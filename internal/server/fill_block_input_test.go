package server

import (
	"strings"
	"testing"

	"mc-go/internal/world"
)

func TestFillBlockInputData(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	fill := func(input string, want int) {
		t.Helper()
		got := s.runFill("", strings.Fields("2 132 2 4 132 2 "+input))
		if got.fail != nil || !got.hasResult || got.result != want || (got.outcome == commandSucceeded) != (want != 0) {
			t.Fatalf("fill %s result %#v", input, got)
		}
	}
	pos := func(x int) world.Pos { return world.Pos{X: x, Y: 132, Z: 2} }
	const tagged = `barrel{id:"minecraft:chest",x:99,y:0,z:44,CustomName:"Alpha",Items:[{Slot:0b,id:"minecraft:apple",count:2}]} strict`
	fill(tagged, 3)
	fill(tagged, 0)
	fill("barrel", 0)
	for x := 2; x <= 4; x++ {
		be, ok := s.blockEntitySaveMap(d, pos(x))
		if !ok || be["id"] != "minecraft:barrel" || be["x"] != int32(x) || be["y"] != int32(132) || be["z"] != int32(2) || be["CustomName"] != "Alpha" {
			t.Fatalf("cell %d %#v", x, be)
		}
		it := s.containerAt(d, pos(x)).slots[0]
		if it.ID != world.ItemIDs["apple"] || it.Count != 2 {
			t.Fatal("stack", x, it)
		}
	}
	if _, ok := s.blockEntitySaveMap(d, world.Pos{X: 99, Y: 0, Z: 44}); ok {
		t.Fatal("data followed supplied coordinates")
	}
	s.containerAt(d, pos(3)).slots[0].Count = 1
	if s.containerAt(d, pos(2)).slots[0].Count != 2 || s.containerAt(d, pos(4)).slots[0].Count != 2 {
		t.Fatal("shared inventory")
	}
	fill(tagged, 1)
	fill("barrel{} strict", 3)
	fill("barrel{} strict", 0)
	for x := 2; x <= 4; x++ {
		if !s.containerAt(d, pos(x)).slots[0].Empty() || d.beNames[pos(x)] != nil {
			t.Fatalf("cell %d retained omitted fields", x)
		}
	}
	fill("sculk_sensor{last_vibration_frequency:8} strict", 3)
	s.runSetblock("", []string{"3", "132", "2", "sculk_sensor{last_vibration_frequency:9}", "strict"})
	fill("sculk_sensor{last_vibration_frequency:4} replace sculk_sensor{last_vibration_frequency:8} strict", 2)
	fill("sculk_sensor{last_vibration_frequency:4} replace sculk_sensor{last_vibration_frequency:8}", 0)
	for x, want := range map[int]int32{2: 4, 3: 9, 4: 4} {
		be, ok := s.blockEntitySaveMap(d, pos(x))
		if !ok || be["last_vibration_frequency"] != want {
			t.Errorf("%d saved %#v", x, be)
		}
	}
	fill("sculk_sensor{} keep", 0)
	fill("sculk_sensor{} strict", 3)
	fill("stone{foo:1}", 3)
	fill("stone{foo:2}", 0)
}

func TestFillInputSyntaxBeforePlacement(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	for _, arg := range []string{"oak_log[axis=x,axis=y]", "oak_log[axis=bad]", "barrel[bad=x]", "#wool", "barrel{foo:}", "barrel{} strict extra", "barrel{} replace air strict extra", "barrel{} keep strict"} {
		r := s.runFill("", strings.Fields("2 132 2 4 132 2 "+arg))
		if r.fail == nil || r.hasResult {
			t.Fatalf("accepted %q %#v", arg, r)
		}
		for x := 2; x <= 4; x++ {
			if !world.IsAir(d.w.GetBlock(world.Pos{X: x, Y: 132, Z: 2})) {
				t.Fatalf("wrote %d on %q", x, arg)
			}
		}
	}
}
