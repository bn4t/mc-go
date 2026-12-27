package server

import "sync"

type columnBlockPacket struct {
	body []byte
	err  error
}

// The owner has already captured the cell or section. Only project its
// immutable values. A failed profile retires its viewers independently.
func publishColumnBlock(q *Session, d *dimension, cx, cz int, section bool, packets map[*javaProfile]columnBlockPacket, project func(*javaProfile) ([]byte, error)) {
	if q.state.Load() != StatePlay || q.dimName() != d.name || !q.hasChunk(cx, cz) {
		return
	}
	p, err := q.javaProfile()
	if err != nil {
		q.closeQueue()
		return
	}
	data, ok := packets[p]
	if !ok {
		data.body, data.err = project(p)
		packets[p] = data
	}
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
	shared := map[*javaProfile]columnBlockPacket{}
	project := func(p *javaProfile) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		v, ok := shared[p]
		if !ok {
			v.body, v.err = encode(p)
			shared[p] = v
		}
		return v.body, v.err
	}
	s.simulationRanges(len(viewers), columnLaneSize, func(first, last int) {
		local := map[*javaProfile]columnBlockPacket{}
		for _, q := range viewers[first:last] {
			publishColumnBlock(q, d, cx, cz, section, local, project)
		}
	})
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
