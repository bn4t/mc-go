package server

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"

	"mc-go/internal/protocol"
)

func TestChunkPalettePacking(t *testing.T) {
	type paletteCase struct {
		states int
		bits   byte
	}
	var raw []byte
	for _, kind := range []struct {
		name     string
		entries  int
		minBits  int
		idStride int
		cases    []paletteCase
	}{
		{"blocks", 4096, 4, 113, []paletteCase{
			{1, 0}, {2, 4}, {16, 4}, {17, 5}, {32, 5}, {33, 6},
			{64, 6}, {65, 7}, {128, 7}, {129, 8}, {256, 8}, {257, 15},
		}},
		{"biomes", 64, 1, 7, []paletteCase{
			{1, 0}, {2, 1}, {3, 2}, {4, 2}, {5, 3}, {8, 3}, {9, 7},
		}},
	} {
		for _, tc := range kind.cases {
			t.Run(fmt.Sprintf("%s/%d", kind.name, tc.states), func(t *testing.T) {
				vals := make([]int32, kind.entries)
				for i := range vals {
					// Use descending, sparse IDs to distinguish local indices
					// from direct registry IDs and preserve first-seen order.
					vals[i] = int32(7 + (tc.states-1-i%tc.states)*kind.idStride)
				}
				var body protocol.Buffer
				encodePalettedContainer(&body, vals, len(vals), kind.minBits)
				if body.Len() == 0 || body.Bytes()[0] != tc.bits {
					t.Fatalf("palette header = %x, want width %d", body.Bytes(), tc.bits)
				}
				raw = binary.BigEndian.AppendUint32(raw, uint32(body.Len()))
				raw = append(raw, body.Bytes()...)
			})
		}
	}
	const baseline = "4bd0f50ede943249f0072d15f62e681eaa3e24f8c2d30e3f6515d775bc1f464c"
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != baseline {
		t.Fatalf("packed palette bytes hash = %s, want %s", got, baseline)
	}
}
