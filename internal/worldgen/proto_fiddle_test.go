package worldgen

import (
	"crypto/sha256"
	"fmt"
	"math"
	"testing"
)

func TestBiomeFiddleExact(t *testing.T) {
	// Enumerate every possible residue in both signs and at the int64
	// boundaries. The low 24 bits are discarded before reduction.
	for _, base := range []int64{-(1 << 39), -(1 << 20), -1024, 0, 1024, (1 << 39) - 1024} {
		for offset := int64(0); offset < 1024; offset++ {
			for _, low := range []int64{0, 1, (1 << 24) - 1} {
				input := (base+offset)<<24 | low
				residue := (input >> 24) % 1024
				if residue < 0 {
					residue += 1024
				}
				want := (float64(residue)/1024 - 0.5) * 0.9
				if got := fiddle(input); math.Float64bits(got) != math.Float64bits(want) {
					t.Fatalf("fiddle(%d) = %.17g, want %.17g", input, got, want)
				}
			}
		}
	}
}

func TestZoomBiomeSelectedQuartGolden(t *testing.T) {
	const want = "37db4763bd24cd9edabfabdec96a9d8678fff47c091367f60f3b2cadb5790688"
	if got := zoomBiomeSelectedQuartDigest(); got != want {
		t.Fatalf("selected quart digest %s, want %s", got, want)
	}
}

func zoomBiomeSelectedQuartDigest() string {
	digest := sha256.New()
	quart := func(x, y, z int32) string { return fmt.Sprintf("%d,%d,%d", x, y, z) }
	for _, seed := range []int64{0, 1, -1, 12345, math.MinInt64, math.MaxInt64} {
		zoomSeed := obfuscateSeed(seed)
		for x := int32(-17); x <= 18; x++ {
			for z := int32(-18); z <= 17; z++ {
				for _, y := range []int32{-64, -63, -62, -61, 62, 63, 64, 65, 316, 317, 318, 319} {
					fmt.Fprintln(digest, zoomBiome(zoomSeed, x, y, z, quart))
				}
			}
		}
		for _, p := range [][3]int32{{-29999984, -64, 29999983}, {29999983, 319, -29999984}, {math.MinInt32, 0, math.MaxInt32}} {
			fmt.Fprintln(digest, zoomBiome(zoomSeed, p[0], p[1], p[2], quart))
		}
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}

// The first three raw seeds put a low corner's first X, Y or Z prefix at
// MaxInt64 while the selected corner uses that axis's high neighbor.
func TestZoomBiomePrefixOverflow(t *testing.T) {
	for _, probe := range []struct {
		seed  int64
		block [3]int32
		quart [3]int32
	}{
		{5443002485908598390, [3]int32{8, 8, 9}, [3]int32{2, 1, 2}},
		{-6688128374198443178, [3]int32{6, 7, 8}, [3]int32{1, 2, 2}},
		{-7376217598684142753, [3]int32{6, 6, 7}, [3]int32{1, 1, 2}},
		{math.MinInt64, [3]int32{math.MinInt32, math.MaxInt32, math.MinInt32}, [3]int32{536870911, 536870911, 536870911}},
		{math.MaxInt64, [3]int32{math.MaxInt32, math.MinInt32, math.MaxInt32}, [3]int32{536870912, 536870912, 536870911}},
	} {
		var got [3]int32
		zoomBiome(probe.seed, probe.block[0], probe.block[1], probe.block[2], func(x, y, z int32) string {
			got = [3]int32{x, y, z}
			return ""
		})
		if got != probe.quart {
			t.Errorf("seed %d, block %v: quart = %v, want %v", probe.seed, probe.block, got, probe.quart)
		}
	}
}
