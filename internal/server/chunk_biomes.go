package server

import (
	"fmt"
	"strings"

	"mc-go/internal/protocol"
)

func captureChunkBiomes(d *dimension, cx, cz int, profile *javaProfile) (int32, []int32, error) {
	const registry = "minecraft:worldgen/biome"
	base := profile.registryEntryID(registry, d.biome)
	if base < 0 {
		return 0, nil, fmt.Errorf("Java protocol %d has no biome %q", profile.version.Protocol, d.biome)
	}
	generated := d.w.ChunkBiomes(cx, cz)
	d.biomesMu.RLock()
	defer d.biomesMu.RUnlock()
	includeOverrides := profile.version.Protocol == ProtocolVersion && len(d.biomes) != 0
	if len(generated) == 0 && !includeOverrides {
		return base, nil, nil
	}
	var cells []int32
	ids := map[string]int32{d.biome: base}
	for i := range d.sections() * 64 {
		name := d.biome
		if i < len(generated) {
			name = generated[i]
		}
		if includeOverrides {
			key := [3]int{cx*4 + i%4, (d.minY >> 2) + i/16, cz*4 + (i/4)%4}
			if edit, ok := d.biomes[key]; ok {
				name = edit
				if !strings.Contains(name, ":") {
					name = "minecraft:" + name
				}
			}
		}
		id, ok := ids[name]
		if !ok {
			id = profile.registryEntryID(registry, name)
			if id < 0 {
				return 0, nil, fmt.Errorf("Java protocol %d has no biome %q", profile.version.Protocol, name)
			}
			ids[name] = id
		}
		if cells == nil && id != base {
			cells = make([]int32, d.sections()*64)
			for j := range i {
				cells[j] = base
			}
		}
		if cells != nil {
			cells[i] = id
		}
	}
	return base, cells, nil
}

func writeChunkBiomeSection(b *protocol.Buffer, base int32, cells []int32, section int) {
	if len(cells) >= (section+1)*64 {
		encodePalettedContainer(b, cells[section*64:(section+1)*64], 64, 1)
		return
	}
	b.Byte(0)
	b.VarInt(base)
}

func (s *Server) sendChunkBiomeUpdates(d *dimension, lo, hi [3]int) {
	profile, _ := s.javaProfileFor(ProtocolVersion)
	entries := make(map[[2]int][]byte)
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if !sess.gameplayTickReady() || sess.dimension() != d || sess.ver.Protocol != ProtocolVersion || sess.reconfiguration.Load() != nil {
			return true
		}
		var columns [][2]int
		sess.sentMu.Lock()
		for z := lo[2] >> 4; z <= hi[2]>>4; z++ {
			for x := lo[0] >> 4; x <= hi[0]>>4; x++ {
				column := [2]int{x, z}
				if sess.sent[column] {
					columns = append(columns, column)
				}
			}
		}
		sess.sentMu.Unlock()
		if len(columns) == 0 {
			return true
		}
		var body protocol.Buffer
		body.VarInt(int32(len(columns)))
		for _, column := range columns {
			entry, ok := entries[column]
			if !ok {
				base, cells, err := captureChunkBiomes(d, column[0], column[1], profile)
				if err != nil {
					sess.closeQueue()
					return true
				}
				var payload, encoded protocol.Buffer
				for section := range d.sections() {
					writeChunkBiomeSection(&payload, base, cells, section)
				}
				packed := uint64(uint32(column[0])) | uint64(uint32(column[1]))<<32
				encoded.Long(int64(packed))
				writeByteArray(&encoded, payload.Bytes())
				entry = encoded.Bytes()
				entries[column] = entry
			}
			body.Raw(entry)
		}
		_ = sess.write(sess.ids().PlayChunksBiomes, body.Bytes())
		return true
	})
}
