package server

import (
	"math"

	"mc-go/internal/world"
)

const hopperFloor = 11.0 / 16

// Match the quarter-block-wide item box against the full width of
// the column, from the top of the bowl floor to two blocks high.
// Only positive overlap counts. An item straddling a face may therefore
// be a candidate for two neighboring hoppers.
func hopperDropRange(e *Entity) (lo, hi world.Pos) {
	return world.Pos{X: int(math.Floor(e.X - .125)), Y: int(math.Floor(e.Y)) - 1, Z: int(math.Floor(e.Z - .125))},
		world.Pos{X: int(math.Ceil(e.X + .125)), Y: int(math.Ceil(e.Y + .25 - hopperFloor)), Z: int(math.Ceil(e.Z + .125))}
}

// Collect candidates once per storage pass instead of scanning the world
// for every hopper. Only keep positions that have a hopper. A second
// hopper sees the first one's removal or the new size of a partial stack.
func (s *Server) hopperDrops(d *dimension) map[world.Pos][]*Entity {
	d.hoppers.mu.Lock()
	active := len(d.hoppers.hoppers) != 0
	d.hoppers.mu.Unlock()
	if !active {
		return nil
	}
	item := mustEntityType("item")
	var candidates []*Entity
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if e.Type == item && e.Dim == d.name && !e.Dormant && !e.Item.Empty() {
			candidates = append(candidates, e)
		}
	}
	s.entities.mu.RUnlock()
	if len(candidates) == 0 {
		return nil
	}
	var result map[world.Pos][]*Entity
	d.hoppers.mu.Lock()
	defer d.hoppers.mu.Unlock()
	for _, e := range candidates {
		lo, hi := hopperDropRange(e)
		for y := lo.Y; y < hi.Y; y++ {
			for z := lo.Z; z < hi.Z; z++ {
				for x := lo.X; x < hi.X; x++ {
					p := world.Pos{X: x, Y: y, Z: z}
					if d.hoppers.hoppers[p] == nil {
						continue
					}
					if result == nil {
						result = make(map[world.Pos][]*Entity)
					}
					result[p] = append(result[p], e)
				}
			}
		}
	}
	for _, items := range result {
		orderEntityTicks(items)
	}
	return result
}

// A contact in the bowl can transfer before the cooldown is decremented.
// Upper-column collection happens later, during the hopper's own tick.
func (s *Server) hopperContact(d *dimension, e *Entity) bool {
	if d == nil {
		return false
	}
	y := math.Floor(e.Y)
	if e.Y-y+.25 <= hopperFloor || e.Y-y >= 1-float64(float32(1e-5)) {
		return false
	}
	p := world.Pos{X: int(math.Floor(e.X)), Y: int(y), Z: int(math.Floor(e.Z))}
	if !isHopperBlock(d.w.GetBlock(p)) {
		return false
	}
	if h := s.peekHopper(d, p); h != nil && h.cooldown <= 0 {
		s.hopperTransfer(d, p, h, nil, e)
	}
	return e.Item.Empty()
}

// The caller holds the hopper store lock.
func (h *hopperData) hasRoom() bool {
	for _, it := range h.slots {
		if it.Empty() || it.Count < it.stackLimit() {
			return true
		}
	}
	return false
}

// A completely full hopper does not inspect drops. Once admitted, each
// surviving stack gets a tracker refresh, including rejected stacks.
// A partial insertion leaves the hopper free to try the next drop.
func (s *Server) hopperCollect(d *dimension, h *hopperData, drops []*Entity) bool {
	d.hoppers.mu.Lock()
	if h.hasRoom() {
		for _, e := range drops {
			if e.Item.Empty() {
				continue
			}
			slotsInsert(h.slots[:], &e.Item)
			if e.Item.Empty() {
				d.hoppers.mu.Unlock()
				s.entities.Remove(e.ID)
				s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
				return true
			}
			e.dataSync = encodeItemMetadata(e.Item)
			e.dataSyncTick = s.gameTime()
		}
	}
	d.hoppers.mu.Unlock()
	return false
}
