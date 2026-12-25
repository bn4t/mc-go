package server

import "testing"

func TestBeaconBodyOverlap(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "Beam", 0, 0, 0)
	sess.spawned.Store(true)
	dim := sess.dimension()
	area := cellBox{-12, -60, -12, 29, 345, 29}
	for _, q := range []struct {
		x, y, z           float64
		scale             float32
		spectator, inside bool
	}{
		{29.3, -60, 29.3, 1, false, true},
		{29.30000005, -60, 29.3, 1, false, false},
		{-12.30000005, -60, 8, 1, false, false},
		{29.6, -60, 8, 2, false, true},
		{29.6000001, -60, 8, 2, false, false},
		{8, -61.8, 8, 1, false, false},
		{8, -61.7999999, 8, 1, false, true},
		{8, 345, 8, 1, false, false},
		{8, 344.99, 8, 1, false, true},
		{8, -40, 8, 1, true, false},
	} {
		sess.setMode(GameModeSurvival)
		if q.spectator {
			sess.setMode(GameModeSpectator)
		}
		sess.setPos(q.x, q.y, q.z, 0, 0, true)
		sess.collisionScale = q.scale
		count := 0
		s.forEachBeaconPlayer(dim, area, func(p *Session) {
			if p != sess {
				t.Fatalf("unexpected session %p", p)
			}
			count++
		})
		if (count == 1) != q.inside || count > 1 {
			t.Errorf("%+v visits %d", q, count)
		}
	}
}

func TestCellBoxTouchingFaces(t *testing.T) {
	a := cellBox{0, 0, 0, 1, 1, 1}
	for i := range 3 {
		b := a
		b[i] = 1
		b[i+3] = 2
		if a.intersects(b) || b.intersects(a) {
			t.Errorf("touch on axis %d", i)
		}
		b[i] = .99999999
		if !a.intersects(b) || !b.intersects(a) {
			t.Errorf("overlap on axis %d", i)
		}
	}
}
