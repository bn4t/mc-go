package worldgen

import (
	"strings"
	"testing"

	"mc-go/internal/world"
)

// TestBlockPropsOrder cross-checks that the oracle's state order matches
// mc-go's protocol 776 mapping and spot-checks well-known facts.
func TestBlockPropsOrder(t *testing.T) {
	m, _ := world.BlockMapping(776)
	for id, name := range vanillaStateNames {
		b, ok := m.FromWire(int32(id))
		if !ok {
			t.Fatalf("state %d missing", id)
		}
		n, _ := world.StateOwner(b)
		if !strings.Contains(name, "minecraft:"+n+"}") {
			t.Errorf("state %d: oracle %s, mc-go %s", id, name, n)
		}
	}
	if !isAir(world.Air) || isAir(blockNamed("stone")) {
		t.Error("air bits")
	}
	if !blocksMotionState(blockNamed("stone")) || blocksMotionState(blockNamed("short_grass")) {
		t.Error("blocksMotion bits")
	}
	if !isLeaves(blockNamed("oak_leaves")) || !hasFluid(blockNamed("water")) || !isReplaceable(blockNamed("short_grass")) {
		t.Error("leaves/fluid/replaceable bits")
	}
}

func TestBlockMapColors(t *testing.T) {
	seen := map[byte]bool{}
	for _, bits := range vanillaStateProps {
		seen[byte(bits>>bpMapColor&63)] = true
	}
	if len(seen) != 62 {
		t.Fatalf("palette size %d", len(seen))
	}
	for name, want := range map[string]byte{"air": 0, "glass": 0, "grass_block": 1, "lava": 4, "snow": 8, "dirt": 10, "stone": 11, "bedrock": 11, "water": 12, "red_wool": 28, "white_terracotta": 36} {
		if got := MapColor(blockNamed(name)); got != want {
			t.Errorf("%s: %d want %d", name, got, want)
		}
	}
	for axis, want := range map[string]byte{"x": 34, "y": 13, "z": 34} {
		b, ok := world.BlockStateOf("oak_log", map[string]string{"axis": axis})
		if !ok || MapColor(b) != want {
			t.Errorf("oak axis %s: %d want %d", axis, MapColor(b), want)
		}
	}
}
