package server

import "testing"

func BenchmarkNativeWorldBordersWrite(b *testing.B) {
	dir := b.TempDir()
	state := *defaultBorder()
	state.centerX, state.centerZ, state.size = -23.25, 31.75, 4096
	dimensions := []string{dimOverworld, dimNether, dimEnd}
	for _, dim := range dimensions {
		if err := writeNativeBorder(dir, dim, state); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, dim := range dimensions {
			if err := writeNativeBorder(dir, dim, state); err != nil {
				b.Fatal(err)
			}
		}
	}
}
