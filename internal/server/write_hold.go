package server

import (
	"sync"
	"sync/atomic"
)

// outboundHold groups the small Play packets that one frame sends to each
// connection. Vanilla 26.2 suspends flushing for every player before its levels
// tick and flushes each connection once after chunk sending. Waking a writer
// per packet instead costs a socket write per packet, and the more cores are
// idle the fewer packets each write carries.
//
// Vanilla also handles queued movement only once per tick, right before that
// tick, so its locator updates leave at tick pace. Movement is accepted here as
// soon as it arrives. While the game loop runs, the locator updates it causes
// join the next frame's group instead of a write per mover and receiver.
//
// Held packets sit in the ordinary FIFO tail shared with the optional tracking
// timer. They are charged from admission, and any packet that cannot be held
// releases them first.
type outboundHold struct {
	depth  int // simulation owner
	frame  atomic.Bool
	paced  atomic.Bool // the game loop will complete further frames
	mu     sync.Mutex
	listed []*Session
	spare  []*Session // simulation owner
}

const outboundHoldGrain = 32

func (h *outboundHold) accepts(q *Session, p *sendPkt) bool {
	return h.frame.Load() || h.paced.Load() && p.id == q.ver.IDs.PlayWaypoint
}

// holdOutboundOwned starts a frame. Nested ticks join the outer one. Every
// call is paired with releaseOutboundOwned before ownership is given up.
func (s *Server) holdOutboundOwned() {
	h := &s.outboundHold
	h.depth++
	h.frame.Store(true)
}

func (s *Server) releaseOutboundOwned() {
	h := &s.outboundHold
	if h.depth--; h.depth == 0 {
		h.frame.Store(false)
		s.publishHeldOutboundOwned()
	}
}

func (s *Server) publishHeldOutboundOwned() {
	h := &s.outboundHold
	h.mu.Lock()
	list := h.listed
	h.listed = h.spare
	h.mu.Unlock()
	s.simulationRanges(len(list), outboundHoldGrain, func(first, last int) {
		for _, q := range list[first:last] {
			q.outMu.Lock()
			q.holdListed = false
			q.releaseTrackingLocked()
			q.outMu.Unlock()
		}
	})
	clear(list)
	h.spare = list[:0]
}

// paceHeldOutbound admits locator updates between frames until the returned
// function runs. The game loop calls it so that nothing waits without a frame.
func (s *Server) paceHeldOutbound() func() {
	s.outboundHold.paced.Store(true)
	return func() {
		s.simulation.mu.Lock()
		defer s.simulation.mu.Unlock()
		h := &s.outboundHold
		h.mu.Lock()
		h.paced.Store(false)
		h.mu.Unlock()
		s.publishHeldOutboundOwned()
	}
}

// list records a session once per group. It is called under outMu.
func (h *outboundHold) list(q *Session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.frame.Load() && !h.paced.Load() {
		return false
	}
	h.listed = append(h.listed, q)
	q.holdListed = true
	return true
}
