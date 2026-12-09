package server

import (
	"maps"
	"slices"
)

const forcedFullRadius = 2

// retireForcedAreaOwned keeps the materialized FULL columns readable until
// the unload pass. Inactivity-paused removal releases them immediately.
func (s *Server) retireForcedAreaOwned(name string, packed int64) {
	d := s.dims[name]
	if d == nil || s.PausedWhenEmpty() {
		return
	}
	for _, pos := range around(int32(packed), int32(packed>>32), forcedFullRadius) {
		col := scheduledChunk{dim: name, x: int(pos[0]), z: int(pos[1])}
		if chunkLoaded(d, col.x, col.z) {
			if s.retiringForcedTerrain == nil {
				s.retiringForcedTerrain = make(map[scheduledChunk]bool)
			}
			s.retiringForcedTerrain[col] = true
		}
	}
}

// capturePausedForcedEntitiesOwned retains the forced centers that were
// ready when the running server entered inactivity pause.
func (s *Server) capturePausedForcedEntitiesOwned() {
	s.pausedForcedEntities = nil
	for name, chunks := range s.forcedChunks {
		d := s.dims[name]
		if d == nil {
			continue
		}
		for packed, forced := range chunks {
			col := scheduledChunk{dim: name, x: int(int32(packed)), z: int(int32(packed >> 32))}
			if forced && chunkLoaded(d, col.x, col.z) {
				if s.pausedForcedEntities == nil {
					s.pausedForcedEntities = make(map[scheduledChunk]bool)
				}
				s.pausedForcedEntities[col] = true
			}
		}
	}
}

// rebuildForcedTerrainOwned captures the union of missing columns in the
// forced FULL areas. Ticket removal drops pending columns outside that union.
func (s *Server) rebuildForcedTerrainOwned() {
	s.forcedTerrain = nil
	seen := make(map[scheduledChunk]bool)
	for _, name := range slices.Sorted(maps.Keys(s.forcedChunks)) {
		d := s.dims[name]
		if d == nil || !d.w.Provided() {
			continue
		}
		for _, packed := range s.forcedChunkKeys(name) {
			for _, pos := range around(int32(packed), int32(packed>>32), forcedFullRadius) {
				col := scheduledChunk{dim: name, x: int(pos[0]), z: int(pos[1])}
				if !seen[col] && !chunkLoaded(d, col.x, col.z) {
					seen[col] = true
					s.forcedTerrain = append(s.forcedTerrain, col)
				}
			}
		}
	}
}

// prepareForcedTerrainOwned provides up to one cold column per wall pass.
// Player-window preparation may already have supplied a queued column.
func (s *Server) prepareForcedTerrainOwned() {
	for len(s.forcedTerrain) != 0 {
		col := s.forcedTerrain[0]
		s.forcedTerrain = s.forcedTerrain[1:]
		if d := s.dims[col.dim]; d != nil && !chunkLoaded(d, col.x, col.z) {
			d.w.BaseChunk(col.x, col.z)
			break
		}
	}
	if len(s.forcedTerrain) == 0 {
		s.forcedTerrain = nil
	}
}
