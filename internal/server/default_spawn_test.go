package server

import (
	"testing"

	"mc-go/internal/world"
)

func defaultSpawnProvidedWorld(t testing.TB) (*Server, *dimension, *scheduledPolicyProvider) {
	t.Helper()
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	provider := &scheduledPolicyProvider{}
	d.w.Stop()
	d.w = world.NewProvided(s.bus, 8, provider)
	s.world = d.w
	return s, d, provider
}

func TestDefaultSpawnHeightUsesResidentFullColumn(t *testing.T) {
	s, d, provider := defaultSpawnProvidedWorld(t)
	const x, z = -5, -8
	const cx, cz = x >> 4, z >> 4
	s.simulationAction(func() {
		check := func(stage string, wantY int, wantCalls int32) {
			t.Helper()
			if got := s.defaultSpawnHeightOwned(d, x, z, nil); got != wantY {
				t.Errorf("%s height = %d, want %d", stage, got, wantY)
			}
			if got := provider.calls.Load(); got != wantCalls {
				t.Errorf("%s provider calls = %d, want %d", stage, got, wantCalls)
			}
		}
		check("cold without ticket", d.minY, 0)

		forced := s.forceLoadSet(d.name)
		key := chunkLong(cx, cz)
		forced[key] = true
		check("cold with ticket", d.minY, 0)

		d.w.BaseChunk(cx, cz)
		d.w.SetBlock(world.Pos{X: x, Y: -50, Z: z}, world.Stone)
		water := world.Pos{X: x, Y: -49, Z: z}
		d.w.SetBlock(water, world.BlockStateMust("water"))
		d.w.SetBlock(world.Pos{X: x, Y: -48, Z: z}, world.BlockStateMust("torch"))
		check("resident with water", -48, 1)
		d.w.SetBlock(water, world.Air)
		check("resident after water removal", -49, 1)

		delete(forced, key)
		check("resident without ticket", d.minY, 1)

		// A joining player's prepared columns reach three chunks out.
		joining := &Session{}
		joining.dim.Store(d)
		for _, tc := range []struct {
			chunk, want int
		}{{cx + 3, -49}, {cx + 4, d.minY}} {
			joining.setPos(float64(tc.chunk*16)+8, -60, float64(cz*16)+8, 0, 0, true)
			if got := s.defaultSpawnHeightOwned(d, x, z, joining); got != tc.want {
				t.Errorf("joining in chunk %d height = %d, want %d", tc.chunk, got, tc.want)
			}
		}
	})
}

func TestDefaultSpawnRefreshPrecedesBorderAdvance(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	d := s.dims[dimOverworld]
	raw := defaultSpawnRecord{dimension: d.name, pos: [3]int{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	projected := raw
	projected.pos = [3]int{-5, d.minY, -8}
	s.simulationAction(func() {
		s.setWorldSpawnSettings(raw.dimension, raw.pos, raw.yaw, raw.pitch)
		border := s.borderFor(d.name)
		border.centerX, border.centerZ = -4.25, -7.75
		border.resize(64, 0)
		border.resize(24, 2)
	})

	for step, want := range []struct {
		size  float64
		spawn defaultSpawnRecord
	}{
		{44, raw},
		{24, raw},
		{24, projected},
	} {
		s.StepTicks(1)
		s.simulationAction(func() {
			if got := s.borderFor(d.name).size; got != want.size {
				t.Errorf("step %d border size = %g, want %g", step+1, got, want.size)
			}
			if got := s.effectiveSpawn; got != want.spawn {
				t.Errorf("step %d effective spawn = %+v, want %+v", step+1, got, want.spawn)
			}
		})
	}
}

func BenchmarkDefaultSpawnRefresh(b *testing.B) {
	for _, tc := range []struct {
		name    string
		outside bool
	}{
		{name: "InBorder"},
		{name: "LoadedOutside", outside: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, d, _ := defaultSpawnProvidedWorld(b)
			want := defaultSpawnRecord{dimension: d.name, pos: [3]int{20, -60, 19}}
			s.setWorldSpawnSettings(want.dimension, want.pos, want.yaw, want.pitch)
			if tc.outside {
				border := s.borderFor(d.name)
				border.centerX, border.centerZ = -4.25, -7.75
				border.resize(24, 0)
				s.forceLoadSet(d.name)[chunkLong(-1, -1)] = true
				d.w.BaseChunk(-1, -1)
				d.w.SetBlock(world.Pos{X: -5, Y: -49, Z: -8}, world.BlockStateMust("water"))
				want.pos = [3]int{-5, -48, -8}
			}
			s.refreshDefaultSpawnOwned()
			b.ReportAllocs()
			for b.Loop() {
				s.refreshDefaultSpawnOwned()
			}
			if got := s.effectiveSpawn; got != want {
				b.Fatalf("effective spawn = %+v, want %+v", got, want)
			}
		})
	}
}
