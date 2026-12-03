package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestRandomTickColumnSeesSamePassInvalidation(t *testing.T) {
	const sections = 70
	d := columnFactsDimension(t, dimOverworld, -64, sections*16, func(world.Pos) world.Block { return world.Air })
	s := columnFactsServer(d)
	key := randSectionKey{dim: d.name, x: -2, z: 1}
	for section := 0; section < sections; section++ {
		key.y = section
		var flags uint8
		if section == 0 || section == sections-1 {
			flags = secTickable | secOpaque
		}
		s.cacheSectionFlags(d, key, flags)
	}
	s.randMu.Lock()
	column := s.randColumns[key.column()]
	s.randMu.Unlock()
	section, warm := s.nextRandomTickSection(column, 0, sections, true)
	if section != 0 || !warm {
		t.Fatalf("first tickable section %d warm=%v", section, warm)
	}

	// Model a rule's write to a later section after the first flags read.
	key.y = 1
	pos := world.Pos{X: key.x * 16, Y: d.minY + 16, Z: key.z * 16}
	d.w.SetBlock(pos, world.BlockStateMust("copper_block"))
	s.invalidateRandomTickSection(d, pos)
	section, warm = s.nextRandomTickSection(column, 1, sections, false)
	if section != sections-1 || !warm {
		t.Fatalf("no remaining cold scans yielded section %d warm=%v", section, warm)
	}
	section, warm = s.nextRandomTickSection(column, 1, sections, true)
	if section != 1 || warm {
		t.Fatalf("after invalidation got section %d warm=%v", section, warm)
	}
	if got := s.sectionFlags(d, key); got&secTickable == 0 {
		t.Fatal("cold refill missed the new copper state")
	}
	section, warm = s.nextRandomTickSection(column, 1, sections, false)
	if section != 1 || !warm {
		t.Fatalf("same column slice after refill yielded section %d warm=%v", section, warm)
	}
}
