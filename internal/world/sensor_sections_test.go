package world

import (
	"slices"
	"sync"
	"testing"
)

func TestSensorSections(t *testing.T) {
	a, b := BlockStateMust("sculk_sensor"), BlockStateMust("calibrated_sculk_sensor")
	for i := range maxBlockState {
		name, _ := StateOwner(Block(i))
		want := name == "sculk_sensor" || name == "calibrated_sculk_sensor"
		if sensorState(Block(i)) != want {
			t.Fatalf("state %d %s", i, name)
		}
	}
	low, hi := Pos{-17, -16, -15}, Pos{15, 16, 17}
	natural := Pos{-15, 16, 16}
	w := NewGen(nil, 3, func(p Pos) Block {
		if p == natural {
			return a
		}
		return Air
	})
	t.Cleanup(w.Stop)
	check := func() {
		t.Helper()
		var want []Pos
		for x := low.X; x <= hi.X; x++ {
			for y := low.Y; y <= hi.Y; y++ {
				for z := low.Z; z <= hi.Z; z++ {
					p := Pos{x, y, z}
					name, _ := StateOwner(w.GetBlock(p))
					if name == "sculk_sensor" || name == "calibrated_sculk_sensor" {
						want = append(want, p)
					}
				}
			}
		}
		prefix := Pos{99, 99, 99}
		got := w.SculkSensors([]Pos{prefix}, low, hi)
		if got[0] != prefix || !slices.Equal(got[1:], want) {
			t.Fatalf("sensors %v want %v", got, want)
		}
	}
	check()
	for _, p := range []Pos{low, hi, {-17, -15, -12}, {15, 15, -15}, {-17, -16, 17}, {0, 0, 0}, {15, 16, 18}, {15, 17, 17}, {16, 16, 17}, {-18, -16, -15}} {
		w.SetBlock(p, b)
	}
	check()
	w.SetBlock(natural, Dirt)
	w.SetBlock(low, a)
	w.SetBlock(hi, Air)
	check()
	w.Restore(map[Pos]Block{hi: b})
	check()
	w.Stop()
	w.SetBlock(natural, Air)
	w.SetBlock(low, a)
	check()
}

func TestSensorSectionsRegionReplacement(t *testing.T) {
	p := Pos{1, 32, 1}
	dir := t.TempDir()
	initial := New(nil, 3)
	t.Cleanup(initial.Stop)
	initial.SetBlock(p, BlockStateMust("calibrated_sculk_sensor"))
	if err := initial.SaveRegion(dir, 0, 64); err != nil {
		t.Fatal(err)
	}
	w := NewProvided(nil, 3, providedFillBoxTerrain{stone: Stone})
	t.Cleanup(w.Stop)
	if len(w.SculkSensors(nil, p, p)) != 0 {
		t.Fatal("sensor in stone")
	}
	if err := w.LoadRegion(dir, 0, 64); err != nil {
		t.Fatal(err)
	}
	if got := w.SculkSensors(nil, p, p); !slices.Equal(got, []Pos{p}) {
		t.Fatalf("loaded sensors %v state %d", got, w.GetBlock(p))
	}
	w.SetBlock(p, Air)
	if got := w.SculkSensors(nil, p, p); len(got) != 0 {
		t.Fatalf("masked sensors %v", got)
	}
	w.Restore(nil)
	if got := w.SculkSensors(nil, p, p); !slices.Equal(got, []Pos{p}) {
		t.Fatalf("unmasked sensors %v", got)
	}
}

func TestSensorSectionsConcurrentWrites(t *testing.T) {
	w := New(nil, 4)
	t.Cleanup(w.Stop)
	p := Pos{-1, 1, 15}
	a := BlockStateMust("sculk_sensor")
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() {
			for j := range 200 {
				if i == 0 {
					w.SculkSensors(nil, p, p)
					continue
				}
				if (i+j)&1 == 0 {
					w.SetBlock(p, Air)
				} else {
					w.SetBlock(p, a)
				}
			}
		})
	}
	wg.Wait()
	got := w.SculkSensors(nil, p, p)
	if (w.GetBlock(p) == a) != (len(got) != 0) {
		t.Fatalf("stale %v", got)
	}
}

func TestSensorSectionsBound(t *testing.T) {
	w := New(nil, 1)
	t.Cleanup(w.Stop)
	cache := &sensorCache{sections: make(map[Pos]*sensorMask, maxSensorSections)}
	for i := range maxSensorSections {
		cache.sections[Pos{16 * i, 0, 0}] = nil
	}
	w.sensors.Store(cache)
	p := Pos{-1, 0, 0}
	w.SetBlock(p, BlockStateMust("sculk_sensor"))
	if len(w.SculkSensors(nil, p, p)) != 1 || len(cache.sections) > maxSensorSections {
		t.Fatalf("sections %d", len(cache.sections))
	}
}

func TestSensorSectionsFlatFastPath(t *testing.T) {
	w := New(nil, 4)
	t.Cleanup(w.Stop)
	p := Pos{320, -60, -240}
	w.SetBlock(p, Stone)
	if got := w.SculkSensors(nil, Pos{p.X - 16, p.Y - 16, p.Z - 16}, Pos{p.X + 16, p.Y + 16, p.Z + 16}); len(got) != 0 {
		t.Fatalf("unexpected sensors %v", got)
	}
	if w.sensors.Load() != nil {
		t.Fatal("allocated sensor cache on sensor-free flat world")
	}
	sensor := BlockStateMust("sculk_sensor")
	w.SetBlock(p, sensor)
	if got := w.SculkSensors(nil, Pos{p.X - 16, p.Y - 16, p.Z - 16}, Pos{p.X + 16, p.Y + 16, p.Z + 16}); !slices.Equal(got, []Pos{p}) {
		t.Fatalf("placed sensor missed: got %v want [%v]", got, p)
	}
	w.SetBlock(p, Air)
	if got := w.SculkSensors(nil, Pos{p.X - 16, p.Y - 16, p.Z - 16}, Pos{p.X + 16, p.Y + 16, p.Z + 16}); len(got) != 0 {
		t.Fatalf("removed sensor lingered: %v", got)
	}
}
