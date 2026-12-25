package worldgen

// UnplacedStructureStarts builds the native starts for a remote search
// without creating neighbour references or exposing cached piece state to
// a concurrent decorator. The caller owns the result.
func (g *Generator) UnplacedStructureStarts(cx, cz int32) map[string]any {
	starts := make(map[string]any)
	if g.Structures {
		for _, s := range g.createStructures(cx, cz) {
			starts["minecraft:"+s.Structure] = StartTag(s)
		}
	}
	return starts
}

// RestoreStructureUse maps the physical saved column back to locate
// positions. A structure may be listed in more than one placement set.
func (g *Generator) RestoreStructureUse(used map[StructureLocation]bool, id string, cx, cz int32) {
	name := trimNS(id)
	for _, set := range g.structureState().sets {
		for _, e := range set.entries {
			if e.Structure == name {
				off := set.placement.locateOffset
				used[StructureLocation{Name: name, At: BlockPos{cx*16 + off[0], off[1], cz*16 + off[2]}}] = true
				break
			}
		}
	}
}
