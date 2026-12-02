package server

import "mc-go/internal/worldgen"

type defaultSpawnRecord struct {
	dimension  string
	pos        [3]int
	yaw, pitch float32
}

func (s *Server) rawDefaultSpawn() defaultSpawnRecord {
	dim, pos, yaw, pitch, have := s.worldSpawnSettings()
	if !have {
		x, y, z := s.world.Spawn()
		pos = [3]int{floor(x), floor(y), floor(z)}
	}
	return defaultSpawnRecord{dimension: dim, pos: pos, yaw: yaw, pitch: pitch}
}

func (s *Server) defaultSpawnDimension(name string) *dimension {
	if d := s.dimensionByName(name); d != nil {
		return d
	}
	return s.dims[dimOverworld]
}

func (s *Server) effectiveDefaultSpawnOwned() defaultSpawnRecord {
	if s.effectiveSpawn.dimension == "" {
		s.refreshDefaultSpawnOwned()
	}
	return s.effectiveSpawn
}

// refreshDefaultSpawnOwned resolves the global record sent by join and respawn.
// A border change affects this record without rewriting the stored spawn.
func (s *Server) refreshDefaultSpawnOwned() {
	spawn := s.rawDefaultSpawn()
	d := s.defaultSpawnDimension(spawn.dimension)
	b := s.borderFor(d.name)
	minX, maxX, minZ, maxZ := b.bounds()
	x, z := float64(spawn.pos[0]), float64(spawn.pos[2])
	if x < minX || x >= maxX || z < minZ || z >= maxZ {
		bx, bz := floor(b.centerX), floor(b.centerZ)
		spawn.pos = [3]int{bx, s.defaultSpawnHeightOwned(d, bx, bz), bz}
	}
	s.effectiveSpawn = spawn
}

// A missing FULL column contributes the dimension floor. Check the owning
// level's admissions and existing base before reading terrain.
func (s *Server) defaultSpawnHeightOwned(d *dimension, x, z int) int {
	chunk := scheduledChunk{dim: d.name, x: x >> 4, z: z >> 4}
	if (d.w.Provided() && d.w.PeekBaseChunk(chunk.x, chunk.z) == nil) ||
		!scheduledContains(s.scheduledAdmissionsOwned().full, chunk) {
		return d.minY
	}
	return heightmapTop(d, x, z, worldgen.MotionBlocking)
}
