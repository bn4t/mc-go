package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestPortalChargeFrame(t *testing.T) {
	source := world.Pos{X: -1, Y: 69, Z: 16}
	for _, delay := range []int{0, 1, 5, 8, 9, 80} {
		var timer portalCharge
		for i := 0; i <= delay; i++ {
			if _, ready := timer.advance(source, true, delay); ready {
				t.Fatalf("delay %d fired at frame %d", delay, i)
			}
		}
		at, ready := timer.advance(world.Pos{}, false, delay)
		if !ready || at != source || timer != (portalCharge{}) {
			t.Fatalf("delay %d at frame %d: ready=%v entry=%v next=%+v", delay, delay+1, ready, at, timer)
		}
	}
}
func TestPortalChargeDecay(t *testing.T) {
	var timer portalCharge
	pos := world.Pos{X: 7, Y: 4, Z: -3}
	for range 8 {
		timer.advance(pos, true, 80)
	}
	timer.advance(pos, false, 80)
	for _, want := range []int{4, 0, 0} {
		if _, ready := timer.advance(pos, false, 80); ready || timer.elapsed != want {
			t.Fatalf("decay to %d: %+v", want, timer)
		}
	}
}
