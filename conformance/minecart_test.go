package conformance

import (
	"encoding/hex"
	"testing"
)

func TestDecodeOfficialMinecartMovement(t *testing.T) {
	// The official 26.2 server's first frame for a powered-rail cart with
	// the minecart_improvements feature enabled. See GOAL.md for the capture.
	body, err := hex.DecodeString("02014012000000000000c04e00000000000040040000000000003fd00000000000000000000000000000000000000000000000003f800000")
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeMinecartMovement(body)
	want := MinecartStep{Position: [3]float64{4.5, -60, 2.5}, Velocity: [3]float64{0.25, 0, 0}, Weight: 1}
	if err != nil || got.EntityID != 2 || len(got.Steps) != 1 || got.Steps[0] != want {
		t.Fatalf("first minecart frame %+v, want entity 2 and %+v: %v", got, want, err)
	}
	for _, bad := range [][]byte{body[:len(body)-1], append(body, 0), {2, 0xff, 0xff, 0xff, 0xff, 0x07}} {
		if _, err := DecodeMinecartMovement(bad); err == nil {
			t.Fatalf("accepted malformed movement body %x", bad)
		}
	}
}
