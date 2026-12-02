package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestBlockedRespawnAnchorKeepsCharge(t *testing.T) {
	w := world.New(nil, 1)
	t.Cleanup(w.Stop)
	s := &Server{borders: make(map[string]*border)}
	d := &dimension{name: dimNether, w: w}
	pos := world.Pos{X: 7, Y: 20, Z: 7}
	anchor := mkBlockState(t, "respawn_anchor", map[string]string{"charges": "1"})
	w.SetBlock(pos, anchor)
	w.SetBlock(posAbove(pos, 1), world.Stone)

	for _, forced := range []bool{false, true} {
		if _, ok := s.anchorDeathRespawn(d, pos, anchor, forced); ok {
			t.Errorf("fully blocked anchor was selected with forced=%t", forced)
		}
		if got := w.GetBlock(pos); got != anchor {
			t.Errorf("failed anchor arrival changed its state to %v", got)
		}
	}
}

func TestAnchorChargeDecrementNotifiesComparator(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimNether]
	pos := world.Pos{X: 7, Y: 132, Z: 7}
	comparator := world.Pos{X: 8, Y: 132, Z: 7}
	anchor := mkBlockState(t, "respawn_anchor", map[string]string{"charges": "1"})
	powered := mkBlockState(t, "comparator", map[string]string{"facing": "west", "powered": "true"})
	d.w.SetBlock(pos, anchor)
	d.w.SetBlock(posBelow(comparator, 1), world.Stone)
	d.w.SetBlock(comparator, powered)
	d.w.SetBlock(world.Pos{X: 7, Y: 131, Z: 6}, world.Stone)
	d.comparatorOut = map[world.Pos]int{comparator: 3}
	if got := rsCompInput(d, comparator, rsWest); got != 3 {
		t.Fatalf("initial comparator signal = %d, want 3", got)
	}
	var arrived bool
	s.simulationAction(func() {
		_, arrived = s.anchorDeathRespawn(d, pos, anchor, false)
	})
	if got := rsCompInput(d, comparator, rsWest); !arrived || got != 0 {
		t.Fatalf("anchor arrival=%t, comparator signal=%d, want true and 0", arrived, got)
	}
	if !s.ticks.hasScheduled(schedKey{dim: d.name, pos: comparator, kind: tickBlock}) {
		t.Fatal("charge decrement did not schedule the comparator")
	}
}

func BenchmarkAnchorStandUp(b *testing.B) {
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{"FirstCandidate", true},
		{"AllBlocked", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.NewProvided(nil, 8, &scheduledPolicyProvider{})
			b.Cleanup(w.Stop)
			w.BaseChunk(0, 0)
			s := &Server{borders: make(map[string]*border)}
			d := &dimension{name: dimNether, w: w}
			pos := world.Pos{X: 7, Y: 20, Z: 7}
			w.SetBlock(pos, world.BlockStateMust("respawn_anchor"))
			w.SetBlock(posAbove(pos, 1), world.Stone)
			if tc.valid {
				w.SetBlock(world.Pos{X: pos.X, Y: pos.Y - 1, Z: pos.Z - 1}, world.Stone)
			}
			stand, ok := s.anchorStandUpPosition(d, pos)
			want := [3]float64{7.5, 20, 6.5}
			if ok != tc.valid || ok && stand != want {
				b.Fatalf("stand=%v valid=%t, want %v if valid=%t", stand, ok, want, tc.valid)
			}
			b.ReportAllocs()
			for b.Loop() {
				s.anchorStandUpPosition(d, pos)
			}
		})
	}
}
