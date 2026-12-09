package world

import (
	"math/bits"

	"mc-go/internal/nbt"
)

// TakeSavedFlatBiomes transfers the nondefault quart cells from a flat
// dimension load to the server's live biome overrides.
func (w *World) TakeSavedFlatBiomes() map[[3]int]string {
	biomes := w.savedFlatBiomes
	w.savedFlatBiomes = nil
	return biomes
}

func (w *World) loadFlatBiomeOverrides(chunk map[string]any, cx, cz, minY, height int, resolveBiome func(string) string) {
	if chunk["Status"] != "minecraft:full" {
		return
	}
	sections, _ := chunk["sections"].(nbt.List)
	base := w.biomeName()
	for _, item := range sections.Items {
		section, _ := item.(map[string]any)
		sy, valid := section["Y"].(int8)
		if !valid || int(sy)*16 < minY || int(sy)*16 >= minY+height {
			continue
		}
		container, _ := section["biomes"].(map[string]any)
		palette, _ := container["palette"].(nbt.List)
		if len(palette.Items) == 0 || len(palette.Items) == 1 && palette.Items[0] == base {
			continue
		}
		data, _ := container["data"].([]int64)
		var cells [64]string
		decodeBiomeSection(cells[:], palette, data, resolveBiome)
		for i, name := range cells {
			if name == "" || name == base {
				continue
			}
			if w.savedFlatBiomes == nil {
				w.savedFlatBiomes = make(map[[3]int]string)
			}
			w.savedFlatBiomes[[3]int{cx*4 + i%4, int(sy)*4 + i/16, cz*4 + (i/4)%4}] = name
		}
	}
}

func decodeBiomeSection(cells []string, palette nbt.List, data []int64, resolveBiome func(string) string) {
	resolve := func(value any) string {
		name, ok := value.(string)
		if ok && resolveBiome != nil {
			return resolveBiome(name)
		}
		return name
	}
	switch len(palette.Items) {
	case 0:
		return
	case 1:
		if biome := resolve(palette.Items[0]); biome != "" {
			for i := range cells {
				cells[i] = biome
			}
		}
	default:
		names := make([]string, len(palette.Items))
		for i, value := range palette.Items {
			names[i] = resolve(value)
		}
		width := bits.Len(uint(len(names) - 1))
		perWord := 64 / width
		mask := uint64(1)<<width - 1
		for i := range min(len(cells), len(data)*perWord) {
			index := (uint64(data[i/perWord]) >> ((i % perWord) * width)) & mask
			if index < uint64(len(names)) && names[index] != "" {
				cells[i] = names[index]
			}
		}
	}
}

func columnBiomeEdits(edits map[[3]int]string, minY, height int) map[chunkKey]map[int]string {
	if len(edits) == 0 {
		return nil
	}
	columns := make(map[chunkKey]map[int]string)
	for pos, biome := range edits {
		y := pos[1] - (minY >> 2)
		if y < 0 || y >= height/4 {
			continue
		}
		key := chunkKey{int32(pos[0] >> 2), int32(pos[2] >> 2)}
		if columns[key] == nil {
			columns[key] = make(map[int]string)
		}
		columns[key][y*16+(pos[2]&3)*4+(pos[0]&3)] = biome
	}
	return columns
}

func overlayBiomeCells(base []string, edits map[int]string, fallback string, height int) []string {
	cells := make([]string, height/4*16)
	n := copy(cells, base)
	for i := n; i < len(cells); i++ {
		cells[i] = fallback
	}
	for i, biome := range edits {
		cells[i] = biome
	}
	return cells
}
