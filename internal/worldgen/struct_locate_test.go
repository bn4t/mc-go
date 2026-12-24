package worldgen

import "testing"

func explorerGenerator(t *testing.T) *Generator {
	t.Helper()
	g, err := NewGenerator(Vanilla(), "overworld", "overworld", 12345)
	if err != nil {
		t.Fatal(err)
	}
	g.RS.SetLevelBounds(-64, 384)
	g.Structures = true
	return g
}

// Destinations from nine vanilla cartographers at (10.5,240,0.5).
// Repeating three offer seeds allocates four different targets.
func TestExplorerStructureLocations(t *testing.T) {
	g := explorerGenerator(t)
	at := BlockPos{10, 240, 0}
	used := map[StructureLocation]bool{}
	cases := []struct {
		tag, key string
		x, z     int32
	}{
		{"savanna_village", "village_savanna", -1056, -1568},
		{"ocean_explorer", "monument", 1760, -1360},
		{"trial_chambers", "trial_chambers", 0, 224},
		{"woodland_explorer", "mansion", 4656, 7056},
		{"snowy_village", "village_snowy", 1456, 1200},
		{"taiga_village", "village_taiga", 1200, -368},
		{"desert_village", "village_desert", -2336, 592},
		{"jungle_explorer", "jungle_pyramid", -1520, 32},
		{"plains_village", "village_plains", 160, 880},
		{"swamp_explorer", "swamp_hut", -2016, -1696},
		{"savanna_village", "village_savanna", -2560, 16},
		{"ocean_explorer", "monument", 608, -1840},
		{"trial_chambers", "trial_chambers", -480, -304},
		{"woodland_explorer", "mansion", 4224, 8272},
	}
	for i, tt := range cases {
		names, ok := g.StructureTag("on_" + tt.tag + "_maps")
		if !ok {
			t.Fatal(tt.tag)
		}
		pos, key, found := g.FindUnreferencedStructure(names, at, 100, used)
		if !found || pos != (BlockPos{tt.x, 0, tt.z}) || key != tt.key {
			t.Fatalf("map %d: %s at %v (%t), want %+v", i, key, pos, found, tt)
		}
		if len(used) != i {
			t.Fatalf("search mutated map history: %v", used)
		}
		used[StructureLocation{key, pos}] = true
	}
	names, _ := g.StructureTag("on_savanna_village_maps")
	pos, key, ok := g.FindNearestMapStructure(names, at, 100)
	if !ok || key != "village_savanna" || pos != (BlockPos{-1056, 0, -1568}) {
		t.Fatalf("ordinary locate after maps: %s %v %t", key, pos, ok)
	}
}

func TestLocateUsesSavedStarts(t *testing.T) {
	g := explorerGenerator(t)
	at := BlockPos{-144, 0, -832}
	names := []string{"village_plains"}
	check := func(ordinary, explorer bool) {
		t.Helper()
		pos, key, found := g.FindNearestMapStructure(names, at, 0)
		if found != ordinary || found && (pos != at || key != names[0]) {
			t.Fatalf("ordinary locate: %s %v %t, want found=%t", key, pos, found, ordinary)
		}
		pos, key, found = g.FindUnreferencedStructure(names, at, 0, nil)
		if found != explorer || found && (pos != at || key != names[0]) {
			t.Fatalf("unused locate: %s %v %t, want found=%t", key, pos, found, explorer)
		}
	}
	check(true, true)
	if g.structureState().starts[[2]int32{-9, -52}] != nil {
		t.Fatal("location query retained a partial village")
	}
	starts := g.StructureStarts(-9, -52)
	if len(starts) != 1 || starts[0].Structure != "village_plains" || len(starts[0].Pieces) != 99 {
		t.Fatalf("full village after locate: %v", starts)
	}
	check(true, true)
	// Avoid copying the cached start's synchronization state.
	saved := &StructureStart{Structure: "village_plains", ChunkX: -9, ChunkZ: -52, References: 1, Pieces: starts[0].Pieces}
	g.SetStructureStarts(-9, -52, []*StructureStart{saved})
	check(true, false)
	g.SetStructureStarts(-9, -52, nil)
	check(false, false)
	g.SetStructureStarts(-9, -52, starts)
	check(true, true)
	g.Structures = false
	check(false, false)
}

func TestIndependentPlacements(t *testing.T) {
	set := func(p *structPlacement, names ...string) *structureSet {
		s := &structureSet{placement: p}
		for _, name := range names {
			s.entries = append(s.entries, StructureSetEntry{Structure: name, Weight: 1})
		}
		return s
	}
	a := set(&structPlacement{}, "one", "two")
	b := set(&structPlacement{}, "two", "three")
	c := set(&structPlacement{}, "four")
	d := set(c.placement, "five")
	e := set(&structPlacement{}, "six", "seven")
	single := independentPlacements([]*structureSet{a, b, c, d, e})
	if len(single) != 1 || single[e.placement] != e {
		t.Fatalf("shared placements and shared structures must use full starts: %v", single)
	}
}
