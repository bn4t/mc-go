package server

// The authoritative sets remain sessionDirectory.viewers and
// Session.trackedEnts. This small window mirrors the pairings of a
// currently bound player for viewers registered nearby in time. It
// never scales with the player limit or the number of past connections.
// A bit denotes a viewer of this body, independent of the other direction.
type trackingHints struct {
	slot  uint64
	bound bool
	bits  [32]uint64
}

func (h *trackingHints) unbind() {
	if h.bound {
		h.bound = false
		clear(h.bits[:])
	}
}

// Subtract in increasing order to keep the endpoints of the counter
// far apart even for viewers at the first and last possible slots.
func (h *trackingHints) offset(viewer uint64) (uint64, bool) {
	const half = uint64(32 * len(h.bits))
	if !h.bound || h.slot == 0 || viewer == 0 {
		return 0, false
	}
	if viewer < h.slot {
		delta := h.slot - viewer
		return half - delta, delta <= half
	}
	delta := viewer - h.slot
	return half + delta, delta < half
}

func (h *trackingHints) set(viewer uint64, on bool) {
	if i, ok := h.offset(viewer); ok {
		mask := uint64(1) << (i & 63)
		if on {
			h.bits[i>>6] |= mask
		} else {
			h.bits[i>>6] &^= mask
		}
	}
}

func (h *trackingHints) test(viewer uint64) (on, known bool) {
	if i, ok := h.offset(viewer); ok {
		return h.bits[i>>6]&(uint64(1)<<(i&63)) != 0, true
	}
	return false, false
}
