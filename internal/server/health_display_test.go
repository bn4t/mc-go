package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestHealthDisplayTransitions(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Vitals")
	check := func(want bool) {
		t.Helper()
		packets := entityPackets(t, p)
		if !want {
			if len(packets) > 0 {
				t.Fatalf("unexpected packet %#x %x", packets[0].id, packets[0].data)
			}
			return
		}
		var wire protocol.Buffer
		wire.Float(p.health)
		wire.VarInt(p.food)
		wire.Float(p.saturation)
		if len(packets) != 1 || packets[0].id != p.ids().PlaySetHealth || !bytes.Equal(packets[0].data, wire.Bytes()) {
			t.Fatalf("got %v want one health update %x", packets, wire.Bytes())
		}
	}
	s.simulationAction(func() {
		update := func(hp float32, food int32, sat float32, want bool) {
			t.Helper()
			p.health, p.food, p.saturation = hp, food, sat
			p.healthDirty.Store(true)
			s.flushHealth(p)
			check(want)
			if p.healthDirty.Load() {
				t.Fatal("health change still pending")
			}
		}
		update(20, 20, 5, true)
		update(20, 20, 4, false)
		update(20, 20, 0, true)
		update(20, 20, 0, false)
		update(20, 20, .25, true)
		update(20, 20, 3.5, false)
		update(20, 19, 3.5, true)
		update(19.75, 19, 2.5, true)
		update(19.75, 19, 2.5, false)
		// A dimension refresh forces a full value even after silent changes.
		p.saturation = 2
		if err := s.sendHealth(p); err != nil {
			t.Fatal(err)
		}
		check(true)
		update(19.75, 19, 2, false)
	})
}
