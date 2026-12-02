package world

import "testing"

const providedFillBoxHeight = 256

type providedFillBoxTerrain struct{ stone Block }

func (p providedFillBoxTerrain) ProvideChunk(cx, cz int) *BaseChunk {
	sections := make([][]Block, providedFillBoxHeight/16)
	section := make([]Block, 4096)
	for i := range section {
		section[i] = p.stone
	}
	// Distinct section heights expose reads from the wrong base chunk.
	sections[2+(cx&1)+2*(cz&1)] = section
	return &BaseChunk{Height: providedFillBoxHeight, Sections: sections}
}

// BenchmarkProvidedFillBox measures bulk block reads after the immutable base
// chunks have loaded. The world has sparse edits and eight live shard workers.
func BenchmarkProvidedFillBox(b *testing.B) {
	for _, fixture := range []struct {
		name string
		size int
	}{
		{"one-chunk", 16},
		{"four-chunks", 32},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			size := fixture.size
			min := Pos{X: 16 - size, Z: 16 - size}
			max := Pos{15, providedFillBoxHeight - 1, 15}
			w := NewProvided(nil, 8, providedFillBoxTerrain{stone: BlockStateMust("end_stone")})
			b.Cleanup(w.Stop)
			bases := make(map[[2]int]*BaseChunk)
			for cz := min.Z >> 4; cz <= max.Z>>4; cz++ {
				for cx := min.X >> 4; cx <= max.X>>4; cx++ {
					bases[[2]int{cx, cz}] = w.BaseChunk(cx, cz)
				}
			}
			edits := map[Pos]Block{min: Dirt, {X: 15, Y: 32, Z: 15}: Air}
			for pos, state := range edits {
				w.SetBlock(pos, state)
			}
			out := make([]Block, size*size*providedFillBoxHeight)
			b.ReportAllocs()
			b.SetBytes(int64(len(out)) * 4)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.FillBox(min, max, out)
			}
			b.StopTimer()
			for i, got := range out {
				pos := Pos{min.X + i%size, i / (size * size), min.Z + i/size%size}
				want, edited := edits[pos]
				if !edited {
					base := bases[[2]int{pos.X >> 4, pos.Z >> 4}]
					want = base.At(pos.X&15, pos.Y, pos.Z&15)
				}
				if got != want {
					b.Fatalf("block at %+v = %d, want %d", pos, got, want)
				}
			}
		})
	}
}
