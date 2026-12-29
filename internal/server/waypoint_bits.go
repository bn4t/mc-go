package server

import (
	"math/bits"
	"sync/atomic"
)

// A marker that follows a chunk cannot move within it. A block marker
// is unchanged until the source crosses a block face. Bearings and
// unusual links still use the existing exact relative-position checks.
type wpMovementBits struct {
	words           []wpMovementWord
	position, block int64
}

type wpMovementWord struct{ position, block uint64 }

// Optional scratch uses two bits per peer plus rounding, with a small
// list of candidate slots for one mover. Stay within the same budget
// as the pair table, even if the runtime memory limit is lowered.
func wpBitsFit(n int, limit int64) bool {
	return n >= 32 && limit/8/33/int64(n) >= int64(n)
}

func (s *Server) wpClassifyMotion(m *wpMotionIndex) {
	n := len(m.peers)
	m.candidates = make([]int, 0, n/3)
	s.simulationRanges(n, 16, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			a := &m.peers[i]
			a.byMove = wpMovementBits{words: make([]wpMovementWord, (n+63)/64)}
			for j := range a.limits {
				if i != j {
					a.byMove.set(j, a.movementKind(j, &m.peers[j]))
				}
			}
		}
	})
}

// Both directions can change when a receiver publishes a new center.
// The initial parallel pair pass finishes before these words exist.
// All subsequent edits occur under the simulation owner.
func (b *wpMovementBits) set(j int, kind uint8) {
	if len(b.words) == 0 {
		return
	}
	word := &b.words[j>>6]
	bit := uint64(1) << uint(j&63)
	if position := kind != wpOnChunk && kind != wpOnBlock; position != (word.position&bit != 0) {
		word.position ^= bit
		if position {
			b.position++
		} else {
			b.position--
		}
	}
	if block := kind == wpOnBlock; block != (word.block&bit != 0) {
		word.block ^= bit
		if block {
			b.block++
		} else {
			b.block--
		}
	}
}

// setShared is set for workers that change different pairs of one row.
func (b *wpMovementBits) setShared(j int, kind uint8) {
	word, bit := &b.words[j>>6], uint64(1)<<uint(j&63)
	change := func(field *uint64, count *int64, on bool) {
		if on == (atomic.LoadUint64(field)&bit != 0) {
			return
		}
		if on {
			atomic.OrUint64(field, bit)
			atomic.AddInt64(count, 1)
		} else {
			atomic.AndUint64(field, ^bit)
			atomic.AddInt64(count, -1)
		}
	}
	change(&word.position, &b.position, kind != wpOnChunk && kind != wpOnBlock)
	change(&word.block, &b.block, kind == wpOnBlock)
}

// Broad rows stay on the contiguous scan or worker plan. A sparse
// row can be cheaper to enumerate at commit, including for one mover.
func (a *wpMotionPeer) sparseMovement(block bool) bool {
	b := &a.byMove
	if len(b.words) == 0 {
		return false
	}
	count := int(b.position)
	if block {
		count += int(b.block)
	}
	return count <= len(a.limits)/3
}

func (b *wpMovementBits) appendTo(dst []int, block bool) []int {
	for i, word := range b.words {
		set := word.position
		if block {
			set |= word.block
		}
		for ; set != 0; set &= set - 1 {
			dst = append(dst, i*64+bits.TrailingZeros64(set))
		}
	}
	return dst
}
