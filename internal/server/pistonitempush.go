package server

// Each carried box sweeps its forward face. Items move just beyond that
// face, capped by this half-step, rather than by a whole-cell overlap.
func (s *Server) pistonPushItems(d *dimension, mp movingPiston, step float64) {
	axis, sign := pistonMotionAxis(mp.dir)
	boxes := pistonPositionCarriedBoxes(mp, measuredCollisionShapeAt(mp.state, mp.pos), movingPistonProgress(mp))
	for _, e := range s.entities.All() {
		if e.Type != mustEntityType("item") || e.Dim != d.name || e.Dying || e.presenceOnly {
			continue
		}
		dims := entityBBDims(&e)
		half := dims[0] / 2
		body := cellBox{e.X - half, e.Y, e.Z - half, e.X + half, e.Y + dims[1], e.Z + half}
		amount := pistonForwardContact(body, boxes, axis, sign, step)
		if amount <= 0 {
			continue
		}
		delta := s.clipShulkerItemMove(d, body, axis, sign*(amount+.01))
		s.entities.mu.Lock()
		if live := s.entities.byID[e.ID]; live != nil && !live.presenceOnly {
			switch axis {
			case 0:
				live.X += delta
			case 1:
				live.Y += delta
			case 2:
				live.Z += delta
			}
			live.PosDirty = live.PosDirty || delta != 0
		}
		s.entities.mu.Unlock()
	}
}

// Item and experience-orb overlap gates use positioned collision boxes, including
// live moving blocks. Merely touching a face is not being inside it.
func (s *Server) entityBoxInsideWorldCollision(d *dimension, x, y, z, half, height float64) bool {
	if d == nil {
		return false
	}
	box := cellBox{x - half + 1e-7, y + 1e-7, z - half + 1e-7, x + half - 1e-7, y + height - 1e-7, z + half - 1e-7}
	return s.intersectsWorldCollision(d, box)
}
