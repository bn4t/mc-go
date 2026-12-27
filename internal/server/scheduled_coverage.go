package server

// One 32x32 tile per occupied region. Normal loading and simulation
// radii are at most 33 chunks, so a ticket can touch at most 16 tiles.
// Rows include both ends of each ticket's square, including negative
// coordinates. Scratch lives for one dispatch only.
type scheduledCoverage map[scheduledChunk]*[32]uint32

func buildScheduledCoverage(areas []scheduledArea) scheduledCoverage {
	cover := make(scheduledCoverage)
	for _, a := range areas {
		x0, x1 := a.x-a.radius, a.x+a.radius
		z0, z1 := a.z-a.radius, a.z+a.radius
		for tx := x0 >> 5; tx <= x1>>5; tx++ {
			lo, hi := max(0, x0-tx*32), min(31, x1-tx*32)
			mask := (^uint32(0) << lo) & (^uint32(0) >> (31 - hi))
			for tz := z0 >> 5; tz <= z1>>5; tz++ {
				k := scheduledChunk{dim: a.dim, x: tx, z: tz}
				rows := cover[k]
				if rows == nil {
					rows = &[32]uint32{}
					cover[k] = rows
				}
				for z := max(0, z0-tz*32); z <= min(31, z1-tz*32); z++ {
					rows[z] |= mask
				}
			}
		}
	}
	return cover
}

func (c scheduledCoverage) contains(p scheduledChunk) bool {
	rows := c[scheduledChunk{dim: p.dim, x: p.x >> 5, z: p.z >> 5}]
	return rows != nil && rows[p.z&31]&(1<<(p.x&31)) != 0
}

// For a large batch, form the two independent ticket unions before
// intersecting them. Different players may supply the two tickets.
// Only the owner touches terrain and the pending callback map.
func (s *Server) coverScheduledChunks(chunks map[scheduledChunk]bool, a scheduledAdmissions) {
	if len(chunks) < 256 || len(a.loading) < 32 {
		for c := range chunks {
			chunks[c] = scheduledContains(a.loading, c) && scheduledContains(a.simulation, c)
		}
		return
	}
	var cover [2]scheduledCoverage
	areas := [2][]scheduledArea{a.loading, a.simulation}
	s.simulationRanges(2, 1, func(first, last int) {
		for i := first; i < last; i++ {
			cover[i] = buildScheduledCoverage(areas[i])
		}
	})
	for c := range chunks {
		chunks[c] = cover[0].contains(c) && cover[1].contains(c)
	}
}
