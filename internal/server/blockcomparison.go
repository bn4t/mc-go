package server

import (
	"reflect"

	"mc-go/internal/world"
)

func (s *Server) compareCommandBlocks(ctx *executeContext, actor string, positions [3]world.Pos, masked bool) (int, bool) {
	d := ctx.dim
	if d == nil {
		return 0, false
	}
	for _, pos := range positions {
		if !s.executePositionReadReady(ctx, pos, actor) {
			return 0, false
		}
	}
	first, last, dest := positions[0], positions[1], positions[2]
	minX, maxX := minmax(first.X, last.X)
	minY, maxY := minmax(first.Y, last.Y)
	minZ, maxZ := minmax(first.Z, last.Z)
	width, height, depth := maxX-minX+1, maxY-minY+1, maxZ-minZ+1
	const limit = 32768
	volume := int64(width) * int64(height) * int64(depth)
	if volume > limit {
		r := componentReply(commandError("commands.execute.blocks.toobig", int32(limit), int32(volume)))
		ctx.condErr = &r
		return 0, false
	}

	full := s.scheduledAdmissionsOwned().full
	visited := make(map[scheduledChunk]bool)
	voidAir, _ := world.BlockState("void_air")
	read := func(pos world.Pos) world.Block {
		if pos.Y < d.minY || pos.Y >= d.minY+d.height {
			return voidAir
		}
		state := d.w.GetBlock(pos)
		column := scheduledChunk{dim: d.name, x: pos.X >> 4, z: pos.Z >> 4}
		if !visited[column] {
			visited[column] = true
			s.retainCommandTerrainOwned(d, column, full)
		}
		return state
	}

	matched := 0
	// Visits advance along X first. A mismatch stops before later reads.
	for z := range depth {
		for y := range height {
			for x := range width {
				from := world.Pos{X: minX + x, Y: minY + y, Z: minZ + z}
				source := read(from)
				if masked && world.IsAir(source) {
					continue
				}
				to := world.Pos{X: dest.X + x, Y: dest.Y + y, Z: dest.Z + z}
				if source != read(to) {
					return 0, false
				}
				if _, hasEntity := blockEntityOf(source); hasEntity && from != to {
					if !reflect.DeepEqual(s.commandBlockComparisonTag(d, from), s.commandBlockComparisonTag(d, to)) {
						return 0, false
					}
				}
				matched++
			}
		}
	}
	return matched, true
}

func (s *Server) commandBlockComparisonTag(d *dimension, pos world.Pos) map[string]any {
	tag, _ := s.blockEntitySaveMap(d, pos)
	delete(tag, "x")
	delete(tag, "y")
	delete(tag, "z")
	delete(tag, "keepPacked")
	return tag
}
