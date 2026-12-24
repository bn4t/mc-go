//go:build linux || darwin

package server

import "testing"

func TestLowWorldSpaceBoundary(t *testing.T) {
	const n = 64 << 20
	for _, v := range []struct {
		blocks, size uint64
		low          bool
	}{
		{0, 4096, true}, {n - 1, 1, true}, {n, 1, false}, {n + 1, 1, false},
		{16383, 4096, true}, {16384, 4096, false},
		{n / 3000, 3000, true}, {n/3000 + 1, 3000, false},
		{1 << 62, 4096, false}, {0, 0, false},
	} {
		if low := lowWorldSpace(v.blocks, v.size); low != v.low {
			t.Errorf("%d available blocks of %d bytes: got low=%t", v.blocks, v.size, low)
		}
	}
	if worldDiskSpaceLow(t.TempDir() + "/absent") {
		t.Fatal("failed storage query reported a low disk")
	}
}
