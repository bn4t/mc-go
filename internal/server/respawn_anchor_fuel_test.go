package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestRespawnAnchorChargeComparator(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimNether]
	pos := world.Pos{X: 7, Y: 132, Z: 7}
	comparator := world.Pos{X: 8, Y: 132, Z: 7}
	d.w.SetBlock(posBelow(comparator, 1), world.Stone)
	d.w.SetBlock(comparator, mkBlockState(t, "comparator", map[string]string{"facing": "west", "powered": "false"}))
	d.w.SetBlock(pos, world.BlockStateMust("respawn_anchor"))
	d.comparatorOut = map[world.Pos]int{}
	s.simulationAction(func() {
		for i, signal := range []int{3, 7, 11, 15, 15} {
			prev := d.w.GetBlock(pos)
			if charged := s.chargeRespawnAnchor(nil, d, pos, prev); charged != (i < 4) {
				t.Errorf("charge from %d got %t", i, charged)
			}
			if got := respawnAnchorCharges(d.w.GetBlock(pos)); got != min(4, i+1) {
				t.Errorf("charge from %d reached %d", i, got)
			}
			if got := rsCompInput(d, comparator, rsWest); got != signal {
				t.Errorf("charge from %d signal %d want %d", i, got, signal)
			}
			if i == 0 && !s.ticks.hasScheduled(schedKey{dim: d.name, pos: comparator, kind: tickBlock}) {
				t.Error("first charge missed comparator")
			}
		}
	})
}
