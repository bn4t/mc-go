package world

import (
	"math/rand/v2"
	"testing"
)

var benchmarkStateOwnerBytes int

func BenchmarkStateOwner(b *testing.B) {
	common := []Block{Air, Stone, Dirt, Grass}
	for _, name := range []string{"water", "spruce_log", "oak_leaves", "wheat"} {
		states := StatesOfBlock(name)
		common = append(common, states[0], states[len(states)/2], states[len(states)-1])
	}

	shuffled := make([]Block, StateCount())
	for id := range shuffled {
		shuffled[id] = Block(id)
	}
	rng := rand.New(rand.NewPCG(17, 43))
	rng.Shuffle(len(shuffled), func(i, j int) {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	})

	for _, input := range []struct {
		name   string
		states []Block
	}{
		{"common", common},
		{"shuffled", shuffled},
	} {
		b.Run(input.name, func(b *testing.B) {
			b.ReportAllocs()
			index, nameBytes := 0, 0
			for b.Loop() {
				name, _ := StateOwner(input.states[index])
				nameBytes += len(name)
				index++
				if index == len(input.states) {
					index = 0
				}
			}
			benchmarkStateOwnerBytes = nameBytes
		})
	}
}
