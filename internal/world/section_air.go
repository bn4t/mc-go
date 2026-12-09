package world

import "sync"

var (
	caveAirBlock = blockStates["cave_air"]
	voidAirBlock = blockStates["void_air"]
)

// IsAir checks the three air block states.
func IsAir(block Block) bool {
	return block == Air || block == caveAirBlock || block == voidAirBlock
}

type sectionOccupancy struct {
	once   sync.Once
	nonAir bool
}

func sectionOrigin(p Pos) Pos {
	return Pos{X: p.X &^ 15, Y: p.Y &^ 15, Z: p.Z &^ 15}
}

// The saved palette retains air variants even while point reads see air.
// Compute occupancy lazily from stored states. Mutations discard the entry
// after changing storage so a read starting afterward sees a fresh section.
func (w *World) sectionHasNonAir(p Pos) bool {
	sections := w.airSections.Load()
	if sections == nil {
		w.airSections.CompareAndSwap(nil, &sync.Map{})
		sections = w.airSections.Load()
	}
	min := sectionOrigin(p)
	value, ok := sections.Load(min)
	if !ok {
		value, _ = sections.LoadOrStore(min, &sectionOccupancy{})
	}
	section := value.(*sectionOccupancy)
	section.once.Do(func() {
		var blocks [4096]Block
		max := Pos{X: min.X + 15, Y: min.Y + 15, Z: min.Z + 15}
		w.fillBox(min, max, blocks[:], true)
		for _, block := range blocks {
			if !IsAir(block) {
				section.nonAir = true
				break
			}
		}
	})
	return section.nonAir
}
