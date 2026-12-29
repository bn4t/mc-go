package server

import "sync"

type columnBlockPacket struct {
	body []byte
	err  error
}

// columnBlockCache avoids map allocations on the common single-profile path
// while still caching distinct projected bodies for mixed-protocol crowds.
type columnBlockCache struct {
	p0    *javaProfile
	v0    columnBlockPacket
	extra map[*javaProfile]columnBlockPacket
}

func (c *columnBlockCache) get(p *javaProfile, project func(*javaProfile) ([]byte, error)) columnBlockPacket {
	if c.p0 == p {
		return c.v0
	}
	if c.p0 == nil {
		var v columnBlockPacket
		v.body, v.err = project(p)
		c.p0, c.v0 = p, v
		return v
	}
	if v, ok := c.extra[p]; ok {
		return v
	}
	if c.extra == nil {
		c.extra = make(map[*javaProfile]columnBlockPacket)
	}
	var v columnBlockPacket
	v.body, v.err = project(p)
	c.extra[p] = v
	return v
}

// The owner has already captured the cell or section. Only project its
// immutable values. A failed profile retires its viewers independently.
func publishColumnBlock(q *Session, d *dimension, cx, cz int, section bool, cache *columnBlockCache, project func(*javaProfile) ([]byte, error)) {
	if q.state.Load() != StatePlay || q.dimName() != d.name || !q.hasChunk(cx, cz) {
		return
	}
	p, err := q.javaProfile()
	if err != nil {
		q.closeQueue()
		return
	}
	data := cache.get(p, project)
	if data.err != nil {
		q.closeQueue()
		return
	}
	id := q.ids().PlayBlockUpdateCB
	if section {
		id = q.ids().PlaySectionBlocksUpdate
	}
	_ = q.write(id, data.body)
}

// Share one encoding per actual profile, including failures. Each lane
// consults the shared table at most once per profile. No projection lock
// spans a queue operation. Finish before block entities and later edits.
func (s *Server) publishBlockCrowd(viewers []*Session, d *dimension, cx, cz int, section bool, encode func(*javaProfile) ([]byte, error)) {
	var mu sync.Mutex
	var shared columnBlockCache
	project := func(p *javaProfile) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		v := shared.get(p, encode)
		return v.body, v.err
	}
	s.simulationRanges(len(viewers), columnLaneSize, func(first, last int) {
		var local columnBlockCache
		for _, q := range viewers[first:last] {
			publishColumnBlock(q, d, cx, cz, section, &local, project)
		}
	})
}

// collectLightCrowdEligible filters large viewer crowds in parallel without
// reading dimension light state, so interior updates with zero border viewers
// avoid serial owner scans and skip lightUpdateBody completely.
func (s *Server) collectLightCrowdEligible(viewers []*Session, d *dimension, cx, cz int) []*Session {
	var mu sync.Mutex
	var eligible []*Session
	s.simulationRanges(len(viewers), columnLaneSize, func(first, last int) {
		var local []*Session
		for _, q := range viewers[first:last] {
			if receivesColumnLight(q, d, cx, cz) {
				local = append(local, q)
			}
		}
		if len(local) == 0 {
			return
		}
		mu.Lock()
		eligible = append(eligible, local...)
		mu.Unlock()
	})
	return eligible
}

// Light arrays may need world reads, so the owner builds the packet
// only after finding an eligible border. Remaining lanes see a frozen
// body and recheck each viewer's actual window.
func (s *Server) publishLightCrowd(viewers []*Session, d *dimension, cx, cz int, packet []byte) {
	s.simulationRanges(len(viewers), columnLaneSize, func(first, last int) {
		for _, q := range viewers[first:last] {
			if receivesColumnLight(q, d, cx, cz) {
				_ = q.write(q.ids().PlayUpdateLight, packet)
			}
		}
	})
}

func receivesColumnLight(q *Session, d *dimension, cx, cz int) bool {
	return q.state.Load() == StatePlay && q.dimName() == d.name && q.observesLightEdge(cx, cz)
}
