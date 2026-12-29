package world

import (
	"math/rand"
	"testing"
)

// Bulk reads take shortcuts for untouched columns, generated sections and air.
// They must agree with point reads for every block, including a reused output
// buffer, removed overrides and box edges inside or beyond the generated layers.
func TestFillBoxMatchesPointReads(t *testing.T) {
	rng := rand.New(rand.NewSource(26))
	provider := func(cx, cz int) *BaseChunk {
		c := &BaseChunk{MinY: -16, Height: 48, Sections: make([][]Block, 3)}
		for i := range c.Sections {
			if (cx+cz+i)%3 == 0 {
				continue // a nil section is air
			}
			section := make([]Block, 4096)
			for j := range section {
				section[j] = Block((j*7 + cx*31 + cz*17 + i) % 5)
			}
			c.Sections[i] = section
		}
		return c
	}
	for _, c := range []struct {
		name string
		w    *World
	}{
		{"flat", NewGen(nil, 4, flat)},
		{"provided", NewProvided(nil, 4, chunkProviderFunc(provider))},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer c.w.Stop()
			for i := range 400 {
				p := Pos{rng.Intn(40) - 20, rng.Intn(60) - 70, rng.Intn(40) - 20}
				if c.name == "provided" {
					p.Y += 60
				}
				c.w.SetBlock(p, Block(rng.Intn(4)))
				if i%5 == 0 {
					c.w.shardFor(p.X, p.Z).delete(p)
				}
			}
			out := make([]Block, 40*70*40)
			for range 40 {
				min := Pos{rng.Intn(30) - 20, rng.Intn(30) - 75, rng.Intn(30) - 20}
				if c.name == "provided" {
					min.Y += 50 // below and above the 48 generated layers
				}
				dx, dy, dz := 1+rng.Intn(20), 1+rng.Intn(65), 1+rng.Intn(20)
				for i := range out {
					out[i] = 9999 // stale scratch contents
				}
				c.w.FillBox(min, Pos{min.X + dx - 1, min.Y + dy - 1, min.Z + dz - 1}, out[:dx*dy*dz])
				i := 0
				for y := range dy {
					for z := range dz {
						for x := range dx {
							p := Pos{min.X + x, min.Y + y, min.Z + z}
							if want := c.w.GetBlock(p); out[i] != want {
								t.Fatalf("%v = %d, want %d", p, out[i], want)
							}
							i++
						}
					}
				}
				if out[i] != 9999 {
					t.Fatal("wrote past its box")
				}
			}
		})
	}
}

type chunkProviderFunc func(cx, cz int) *BaseChunk

func (f chunkProviderFunc) ProvideChunk(cx, cz int) *BaseChunk { return f(cx, cz) }
