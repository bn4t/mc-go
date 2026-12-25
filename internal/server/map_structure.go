package server

import "mc-go/internal/worldgen"

func (d *dimension) restoreExplorerDestinations() {
	if d.terrain == nil || !d.terrain.g.Structures {
		return
	}
	d.w.ForEachReferencedStructure(func(cx, cz int32, id string) {
		if d.terrain.mapTargets == nil {
			d.terrain.mapTargets = make(map[worldgen.StructureLocation]bool)
		}
		d.terrain.g.RestoreStructureUse(d.terrain.mapTargets, id, cx, cz)
	})
}
