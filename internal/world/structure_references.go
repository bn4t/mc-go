package world

import "mc-go/internal/nbt"

// A located structure can exist well before its base chunk. The simulation
// owner keeps these records apart from the terrain cache. Reading an explorer
// destination must never install the placeholder sections as playable air.
type referencedChunk struct {
	counts map[string]int32
	// A loaded partial chunk is kept intact until real terrain replaces it.
	partial map[string]any
	// A newly located chunk has starts but no terrain or neighbouring references.
	starts  map[string]any
	updated int64
}

func (w *World) referencedChunkAt(key chunkKey) *referencedChunk {
	if w.referencedStarts == nil {
		w.referencedStarts = make(map[chunkKey]*referencedChunk)
	}
	r := w.referencedStarts[key]
	if r == nil {
		r = &referencedChunk{counts: make(map[string]int32)}
		w.referencedStarts[key] = r
	}
	return r
}

func (w *World) readStructureReferences(cx, cz int, root map[string]any) {
	key := chunkKey{int32(cx), int32(cz)}
	status, _ := root["Status"].(string)
	if status == "" || status == "minecraft:empty" {
		return
	}
	structures, _ := root["structures"].(map[string]any)
	starts, _ := structures["starts"].(map[string]any)
	for id, v := range starts {
		rec, _ := v.(map[string]any)
		count, _ := rec["references"].(int32)
		if count <= 0 || rec["id"] != id || rec["ChunkX"] != key.X || rec["ChunkZ"] != key.Z {
			continue
		}
		r := w.referencedChunkAt(key)
		r.counts[id] = count
		if status != "minecraft:full" {
			r.partial = root
		}
	}
}

// ForEachReferencedStructure visits positive native reference counts on
// the owner before map offers can be generated. IDs are namespaced.
func (w *World) ForEachReferencedStructure(visit func(cx, cz int32, id string)) {
	for key, r := range w.referencedStarts {
		for id := range r.counts {
			visit(key.X, key.Z, id)
		}
	}
}

// ReferenceStructure takes ownership of a fresh starts compound generated
// for this column. It need not materialize or mutate any published chunk.
func (w *World) ReferenceStructure(cx, cz int32, id string, starts map[string]any, now int64) {
	r := w.referencedChunkAt(chunkKey{cx, cz})
	if r.starts == nil {
		r.starts = starts
	}
	r.updated = now
	r.counts[id] = max(1, r.counts[id])
}

// Patch detached starts only. A resident chunk has the most recent piece
// state, including placement flags. Never replace it with a pristine start.
func (r *referencedChunk) apply(structures map[string]any) error {
	starts, _ := structures["starts"].(map[string]any)
	if starts == nil {
		starts = make(map[string]any)
		structures["starts"] = starts
	}
	for id, count := range r.counts {
		rec, _ := starts[id].(map[string]any)
		if rec == nil {
			src := r.starts[id]
			if src == nil && r.partial != nil {
				st, _ := r.partial["structures"].(map[string]any)
				loaded, _ := st["starts"].(map[string]any)
				src = loaded[id]
			}
			if src == nil {
				continue
			}
			raw, err := copyDimensionNBT(src)
			if err != nil {
				return err
			}
			rec, _ = raw.(map[string]any)
			if rec == nil {
				continue
			}
			starts[id] = rec
		}
		before, _ := rec["references"].(int32)
		rec["references"] = max(count, before)
	}
	return nil
}

func (s *DimensionSaveSnapshot) captureUnloadedStarts(w *World) {
	for key, r := range w.referencedStarts {
		if _, resident := s.chunks[key]; resident {
			continue
		}
		root := r.partial
		if root == nil {
			root = structureStartChunk(key, s.minY, s.height, r.starts, r.updated)
		}
		raw, err := copyDimensionNBT(root)
		if err != nil {
			s.err = err
			return
		}
		partial := raw.(map[string]any)
		if err := r.apply(partial["structures"].(map[string]any)); err != nil {
			s.err = err
			return
		}
		s.includeChunk(key)
		s.chunks[key] = dimensionSaveChunk{partial: partial}
	}
}

func structureStartChunk(key chunkKey, minY, height int, starts map[string]any, now int64) map[string]any {
	sections := nbt.List{Elem: nbt.TagCompound}
	post := nbt.List{Elem: nbt.TagList}
	for i := range height / 16 {
		sections.Items = append(sections.Items, map[string]any{
			"Y":            int8(minY/16 + i),
			"biomes":       map[string]any{"palette": nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:plains"}}},
			"block_states": map[string]any{"palette": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"Name": "minecraft:air"}}}},
		})
		post.Items = append(post.Items, nbt.List{})
	}
	return map[string]any{
		"DataVersion": int32(DataVersion26_2), "Status": "minecraft:structure_starts",
		"xPos": key.X, "zPos": key.Z, "yPos": int32(minY / 16),
		"InhabitedTime": int64(0), "LastUpdate": now, "Heightmaps": map[string]any{},
		"sections": sections, "PostProcessing": post,
		"block_entities": nbt.List{}, "entities": nbt.List{}, "block_ticks": nbt.List{}, "fluid_ticks": nbt.List{},
		"structures": map[string]any{"starts": starts, "References": map[string]any{}},
	}
}
