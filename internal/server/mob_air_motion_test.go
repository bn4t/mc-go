package server

import (
	"bytes"
	"testing"
)

// The velocity at pairing and the velocity in a later absolute can
// both fall between the 1/8000 steps used by older packet formats.
func TestLivingMotionAcrossPairing(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	v := entityViewer(t, s, 776, "AirWatcher")
	v.sent = map[[2]int]bool{{0, 0}: true}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, Living: true, Health: 10, MaxHealth: 10, AirSupply: 300, X: 8.5, Y: -57.68838879282739, Z: 12.5, MotionY: -.9054323524772837, VY: -7243})
	first := encodeSpawn(e)
	if !bytes.HasSuffix(first, []byte{0xf9, 0xff, 0x7f, 0xfe, 0x18, 0x35, 0, 0, 0, 0}) {
		t.Fatalf("rounded spawn motion %x", first)
	}
	s.pairEnt(v, e)
	if got := entityPacketOf(t, entityPackets(t, v), v.ids().PlaySpawnEntity); !bytes.Equal(got, first) {
		t.Fatalf("initial spawn %x, want %x", got, first)
	}
	e.X += .125
	e.MotionX = .012345678912345
	e.MotionY = -.0784000015258789
	e.MotionZ = -.000072111
	e.VY = -627
	e.Grounded = true
	if got := encodeSpawn(e); !bytes.Equal(got, first) {
		t.Fatal("late viewer saw movement before its tracking pass")
	}
	s.mobMoveSync(e)
	packets := entityPackets(t, v)
	want := encodeEntityPositionSync(e.ID, e.X, e.Y, e.Z, 0, 0, true, [3]float64{e.MotionX, e.MotionY, e.MotionZ})
	if got := entityPacketOf(t, packets, v.ids().PlayEntityTeleportCB); !bytes.Equal(got, want) {
		t.Fatalf("absolute %x, want %x", got, want)
	}
	fresh := *e
	fresh.syncInit = false
	if got := encodeSpawn(e); !bytes.Equal(got, encodeSpawn(&fresh)) || bytes.Equal(got, first) {
		t.Fatalf("latest pose and velocity not available for next viewer %x", got)
	}
}
