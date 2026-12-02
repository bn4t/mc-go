package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestForcedDeathRespawnMaterial(t *testing.T) {
	w := world.New(nil, 1)
	t.Cleanup(w.Stop)
	d := dimension{name: dimOverworld, w: w, minY: MinY, height: Height}
	feet := world.Pos{X: 3, Y: 20, Z: -5}
	for _, tc := range []struct {
		name  string
		block world.Block
		allow bool
	}{
		{"air", world.Air, true},
		{"stone", world.Stone, false},
		{"cobweb", mkBlockState(t, "cobweb", nil), false},
		{"bamboo_sapling", mkBlockState(t, "bamboo_sapling", nil), false},
		{"oak_sign", mkBlockState(t, "oak_sign", nil), true},
		{"white_banner", mkBlockState(t, "white_banner", nil), true},
		{"stone_pressure_plate", mkBlockState(t, "stone_pressure_plate", nil), true},
		{"water", mkBlockState(t, "water", nil), false},
		{"bubble_column", mkBlockState(t, "bubble_column", nil), false},
		{"waterlogged_floor_glow_lichen", mkBlockState(t, "glow_lichen", map[string]string{"down": "true", "waterlogged": "true"}), true},
	} {
		for _, cell := range []struct {
			name string
			pos  world.Pos
		}{{"feet", feet}, {"head", posAbove(feet, 1)}} {
			t.Run(tc.name+"/"+cell.name, func(t *testing.T) {
				w.SetBlock(cell.pos, tc.block)
				defer w.SetBlock(cell.pos, world.Air)
				y, allowed := d.forcedDeathRespawnY(feet, d.forcedRespawnBlock(feet))
				if allowed != tc.allow || allowed && y != float64(feet.Y)+0.1 {
					t.Fatalf("forced respawn Y=%g, allowed=%t, want allowed=%t and Y=%g when allowed", y, allowed, tc.allow, float64(feet.Y)+0.1)
				}
			})
		}
	}
}

func TestForcedDeathRespawnOutsideBuildHeight(t *testing.T) {
	provider := &scheduledPolicyProvider{}
	w := world.NewProvided(nil, 1, provider)
	t.Cleanup(w.Stop)
	d := dimension{name: dimOverworld, w: w, minY: MinY, height: Height}
	for _, feet := range []world.Pos{
		{X: 64, Y: d.minY - 2, Z: -32},
		{X: -64, Y: d.minY + d.height, Z: 32},
	} {
		if block := d.forcedRespawnBlock(feet); block != world.Air {
			t.Errorf("out-of-height block at %+v = %v, want air", feet, block)
		}
		if y, allowed := d.forcedDeathRespawnY(feet, d.forcedRespawnBlock(feet)); !allowed || y != float64(feet.Y)+0.1 {
			t.Errorf("out-of-height point %+v yielded Y=%g, allowed=%t, want Y=%g and allowed", feet, y, allowed, float64(feet.Y)+0.1)
		}
	}
	if calls := provider.calls.Load(); calls != 0 {
		t.Fatalf("out-of-height reads called the provider %d times", calls)
	}
	d.forcedRespawnBlock(world.Pos{X: 64, Y: d.minY, Z: -32})
	if calls := provider.calls.Load(); calls != 1 {
		t.Fatalf("in-height control called the provider %d times, want 1", calls)
	}
}

func TestForcedDeathRespawnHorizontalBounds(t *testing.T) {
	provider := &scheduledPolicyProvider{}
	w := world.NewProvided(nil, 1, provider)
	t.Cleanup(w.Stop)
	d := dimension{name: dimOverworld, w: w, minY: MinY, height: Height}
	// Both edge chunks are valid. Their floors make the block bounds asymmetric.
	const firstBlock, lastBlock = -33552976, 33552991
	for _, tc := range []struct {
		name      string
		pos       world.Pos
		wantCalls int32
	}{
		{"west_outside", world.Pos{X: firstBlock - 1}, 0},
		{"west_inside", world.Pos{X: firstBlock}, 1},
		{"east_inside", world.Pos{X: lastBlock}, 1},
		{"east_outside", world.Pos{X: lastBlock + 1}, 0},
		{"north_outside", world.Pos{Z: firstBlock - 1}, 0},
		{"north_inside", world.Pos{Z: firstBlock}, 1},
		{"south_inside", world.Pos{Z: lastBlock}, 1},
		{"south_outside", world.Pos{Z: lastBlock + 1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := provider.calls.Load()
			if block := d.forcedRespawnBlock(tc.pos); block != world.Air {
				t.Errorf("block at %+v = %v, want air", tc.pos, block)
			}
			if calls := provider.calls.Load() - before; calls != tc.wantCalls {
				t.Errorf("read at %+v called the provider %d times, want %d", tc.pos, calls, tc.wantCalls)
			}
		})
	}
}

func BenchmarkForcedDeathRespawnY(b *testing.B) {
	for _, tc := range []struct {
		name  string
		block world.Block
		allow bool
	}{
		{"Permitted", world.Air, true},
		{"BlockedFeet", world.Stone, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.NewProvided(nil, 8, &scheduledPolicyProvider{})
			b.Cleanup(w.Stop)
			d := dimension{name: dimOverworld, w: w, minY: MinY, height: Height}
			feet := world.Pos{X: 3, Y: 20, Z: -5}
			w.BaseChunk(feet.X>>4, feet.Z>>4)
			w.SetBlock(feet, tc.block)
			if _, allowed := d.forcedDeathRespawnY(feet, d.forcedRespawnBlock(feet)); allowed != tc.allow {
				b.Fatalf("warm fixture allowed=%t, want %t", allowed, tc.allow)
			}
			b.ReportAllocs()
			for b.Loop() {
				d.forcedDeathRespawnY(feet, d.forcedRespawnBlock(feet))
			}
		})
	}
}
