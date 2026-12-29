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

// queueForcedArrivalOwned runs after a dimension reset has reserved a live
// job, before that job builds its plan. In the Nether the resident loading
// area of a forced ticket can stream on the first connection tick. It needs
// no sky preparation. Random-tick flags are filled lazily by the tick pass.
// Keep the FULL-only border and any cold columns in the ordinary scheduler.
func (s *Server) queueForcedArrivalOwned(sess *Session, d *dimension, cx, cz int) {
	forced := s.forcedChunks[d.name]
	if len(forced) == 0 || !forcedLoadingColumn(forced, cx, cz) || !chunkSpawnReady(d, cx, cz) {
		return
	}
	radius := sess.liveTarget.radius
	var ready [][2]int
	for dx := -radius - 1; dx <= radius+1; dx++ {
		for dz := -radius - 1; dz <= radius+1; dz++ {
			x, z := cx+dx, cz+dz
			if chunkInWindow(radius, dx, dz) && forcedLoadingColumn(forced, x, z) && chunkSpawnReady(d, x, z) {
				ready = append(ready, [2]int{x, z})
			}
		}
	}
	queueOrder(ready, cx, cz)
	ready = ready[:min(len(ready), maxChunkBatch)]
	s.activateNativeWindowOwned(d, ready)
	sess.sentMu.Lock()
	sess.queuePreparedColumnsLocked(ready)
	sess.arrivalBatch = len(ready)
	// Even if the rest finishes immediately, preserve the first tick's
	// batch boundary and the connection's existing pacing constraints.
	sess.cool = max(sess.cool, 1)
	s.markChunkTickActive(sess)
	sess.sentMu.Unlock()
}

func forcedLoadingColumn(forced map[int64]bool, x, z int) bool {
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			if forced[chunkLong(x+dx, z+dz)] {
				return true
			}
		}
	}
	return false
}
