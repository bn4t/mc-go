package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestNearbySensorDelivery(t *testing.T) {
	s, d := randSim(t)
	d.sculk = make(map[world.Pos]*sculkSensor)
	plain, cal := world.BlockStateMust("sculk_sensor"), world.BlockStateMust("calibrated_sculk_sensor")
	emit := func() {
		clear(d.sculk)
		s.emitGameEvent(d, "block_place", -.05, 33.5, -.05, nil, "stone")
	}
	emit()
	p := world.Pos{X: 7, Y: 33, Z: -1}
	q := world.Pos{X: -1, Y: 33, Z: 15}
	own := world.Pos{X: -1, Y: 33, Z: -1}
	out := world.Pos{X: 7, Y: 33, Z: 0}
	d.w.SetBlock(p, plain)
	d.w.SetBlock(q, cal)
	d.w.SetBlock(own, plain)
	d.w.SetBlock(out, plain)
	emit()
	if len(d.sculk) != 2 {
		t.Fatalf("listeners %v", d.sculk)
	}
	for _, pos := range []world.Pos{p, q} {
		if v := d.sculk[pos]; v == nil || v.sel == nil || v.sel.freq != 13 {
			t.Fatalf("missed %v: %+v", pos, v)
		}
	}
	d.w.SetBlock(q, plain) // same membership, different radius
	d.w.SetBlock(p, world.Air)
	emit()
	if len(d.sculk) != 0 {
		t.Fatalf("stale after edits: %v", d.sculk)
	}
	d.w.Restore(map[world.Pos]world.Block{out: cal})
	emit()
	if len(d.sculk) != 1 || d.sculk[out] == nil {
		t.Fatalf("lost restored sensor %v", d.sculk)
	}
}

func TestNearbySensorSneaking(t *testing.T) {
	s, d := randSim(t)
	d.sculk = make(map[world.Pos]*sculkSensor)
	sess := placeSession(t, s, "SensorSource", 16.5, 20, 15.5)
	p := world.Pos{X: 15, Y: 20, Z: 14}
	d.w.SetBlock(p, world.BlockStateMust("sculk_sensor"))
	step := func() { s.emitGameEvent(d, "step", 16.5, 20.5, 15.5, sess, "") }
	sess.sneaking = true
	step()
	if d.sculk[p] != nil {
		t.Fatal("sneaking player selected a vibration")
	}
	sess.sneaking = false
	step()
	if v := d.sculk[p]; v == nil || v.sel == nil || v.sel.event != "step" {
		t.Fatalf("missing step at %v", p)
	}
}

func BenchmarkSensorFreeBlockEvent(b *testing.B) {
	s := New("127.0.0.1:0")
	b.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	p := world.Pos{X: 15, Y: -60, Z: 14}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		block := world.Air
		if i&1 == 0 {
			block = world.Stone
		}
		d.w.SetBlock(p, block)
		s.emitGameEvent(d, "block_change", 15.5, -59.5, 14.5, nil, "stone")
	}
}
