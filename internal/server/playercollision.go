package server

import (
	"math"
	"strings"

	"mc-go/internal/world"
)

// cellShapeAt uses measured empty-context collision facts for static blocks.
// Moving pistons and shulker boxes retain the prior conservative shape until
// the world-dependent block-entity adapter supplies their live geometry.
func cellShapeAt(block world.Block, pos world.Pos) []cellBox {
	name, _ := world.StateOwner(block)
	if name == "moving_piston" || name == "shulker_box" || strings.HasSuffix(name, "_shulker_box") {
		return cellShape(block)
	}
	return measuredCollisionShapeAt(block, pos)
}

// playerBoxCollidesWithDims implements the measured new-collision rule:
// a target box may still overlap a block shape that the old box already
// overlapped, but entering a previously clear shape rejects the move.
// ServerGamePacketListenerImpl shrinks both boxes by a widened float1e-5.
func playerBoxCollidesWithDims(w *world.World, ox, oy, oz, nx, ny, nz, half, height float64) bool {
	return playerBoxCollidesWithShapes(w, ox, oy, oz, nx, ny, nz, half, height, playerContextShapeAt)
}

func playerBoxCollidesWithShapes(w *world.World, ox, oy, oz, nx, ny, nz, half, height float64, shapeAt func(world.Block, world.Pos, playerShapeContext) []cellBox) bool {
	context := playerShapeContext{feet: oy, placement: true}
	old := movementContactBox(ox, oy, oz, half, height)
	next := movementContactBox(nx, ny, nz, half, height)
	return entersBlockShape(w, old, next, func(block world.Block, pos world.Pos) []cellBox { return shapeAt(block, pos, context) })
}

// The server compares boxes inset by a widened float, including the
// starting box so an existing overlap need not trap the mover.
func movementContactBox(x, y, z, half, height float64) aabb {
	const epsilon = float64(float32(1e-5))
	return aabb{x - half + epsilon, y + epsilon, z - half + epsilon, x + half - epsilon, y + height - epsilon, z + half - epsilon}
}

func entersBlockShape(w *world.World, old, next aabb, shapeAt func(world.Block, world.Pos) []cellBox) bool {
	minX, maxX := int(math.Floor(next[0]))-1, int(math.Floor(next[3]))+1
	minY, maxY := int(math.Floor(next[1]))-1, int(math.Floor(next[4]))+1
	minZ, maxZ := int(math.Floor(next[2]))-1, int(math.Floor(next[5]))+1
	ySpan := maxY - minY + 1
	var colBuf [16]world.Block
	var col []world.Block
	if ySpan > 0 && ySpan <= len(colBuf) {
		col = colBuf[:ySpan]
	}
	for x := minX; x <= maxX; x++ {
		for z := minZ; z <= maxZ; z++ {
			if col != nil {
				w.ReadColumn(world.Pos{X: x, Y: minY, Z: z}, col)
				for i, b := range col {
					if b == world.Air {
						continue
					}
					y := minY + i
					position := world.Pos{X: x, Y: y, Z: z}
					oldHit, nextHit := false, false
					for _, shape := range shapeAt(b, position) {
						bounds := aabb{float64(x) + shape[0], float64(y) + shape[1], float64(z) + shape[2], float64(x) + shape[3], float64(y) + shape[4], float64(z) + shape[5]}
						oldHit = oldHit || bounds.intersects(old)
						nextHit = nextHit || bounds.intersects(next)
					}
					if nextHit && !oldHit {
						return true
					}
				}
				continue
			}
			for y := minY; y <= maxY; y++ {
				position := world.Pos{X: x, Y: y, Z: z}
				b := w.GetBlock(position)
				if b == world.Air {
					continue
				}
				oldHit, nextHit := false, false
				for _, shape := range shapeAt(b, position) {
					bounds := aabb{float64(x) + shape[0], float64(y) + shape[1], float64(z) + shape[2], float64(x) + shape[3], float64(y) + shape[4], float64(z) + shape[5]}
					oldHit = oldHit || bounds.intersects(old)
					nextHit = nextHit || bounds.intersects(next)
				}
				if nextHit && !oldHit {
					return true
				}
			}
		}
	}
	return false
}

// playerHasFootSupportAt tests contact with the upper face of a collision
// box. The layer below covers shapes taller than a block, such as fences.
func (s *Server) playerHasFootSupportAt(sess *Session, x, y, z float64) bool {
	_, ok := s.findPlayerFootSupportAt(sess, x, y, z, false)
	return ok
}

func (s *Server) findPlayerFootSupportAt(sess *Session, x, y, z float64, nearest bool) (world.Pos, bool) {
	half, _ := s.playerCollisionDims(&sess.playerRecord)
	d := sess.dimension()
	if !nearest {
		if p, ok := sess.terrain.support(d.w, x, y, z, half); ok {
			return p, true
		}
	}
	return s.findFootSupportAt(d, x, y, z, half, playerPoseContext(sess), nearest)
}

// Choose among the collision surfaces under the foot box. The block at
// its center can be lower than a neighboring surface that stopped the fall.
func (s *Server) findFootSupportAt(d *dimension, x, y, z, half float64, context playerShapeContext, nearest bool) (world.Pos, bool) {
	const epsilon = float64(float32(1e-5))
	feet := aabb{x - half + epsilon, y - epsilon, z - half + epsilon, x + half - epsilon, y + epsilon, z + half - epsilon}
	context.feet = y
	floor := int(math.Floor(feet[1]))
	var support world.Pos
	bestDistance := math.Inf(1)
	for by := floor; by >= floor-1; by-- {
		for bx := int(math.Floor(feet[0])); float64(bx) < feet[3]; bx++ {
			for bz := int(math.Floor(feet[2])); float64(bz) < feet[5]; bz++ {
				pos := world.Pos{X: bx, Y: by, Z: bz}
				for _, shape := range s.playerWorldContextShapeAt(d, d.w.GetBlock(pos), pos, context) {
					top := float64(by) + shape[4]
					if math.Abs(top-y) <= epsilon && feet.intersects(aabb{
						float64(bx) + shape[0], float64(by) + shape[1], float64(bz) + shape[2],
						float64(bx) + shape[3], top, float64(bz) + shape[5],
					}) {
						if !nearest {
							return pos, true
						}
						dx, dy, dz := float64(bx)+.5-x, float64(by)+.5-y, float64(bz)+.5-z
						distance := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
						later := by > support.Y || by == support.Y && (bz > support.Z || bz == support.Z && bx > support.X)
						if distance < bestDistance || distance == bestDistance && later {
							support, bestDistance = pos, distance
						}
						break
					}
				}
			}
		}
	}
	return support, !math.IsInf(bestDistance, 1)
}

// clipPlayerVerticalMove checks the leading face of the player box
// against solid blocks while the accepted position stays fixed.
func (s *Server) clipPlayerVerticalMove(sess *Session, x, y, z, delta float64) float64 {
	half, height := s.playerCollisionDims(&sess.playerRecord)
	face := y
	if delta > 0 {
		face += height
	}
	box := cellBox{x - half, face, z - half, x + half, face, z + half}
	d := sess.dimension()
	context := playerPoseContext(sess)
	context.feet = y
	return s.clipBlockShapeMove(d, box, 1, delta, func(block world.Block, pos world.Pos) []cellBox {
		return s.playerWorldContextShapeAt(d, block, pos, context)
	})
}

// clipPlayerTravelMove predicts the body's block contacts for a travel
// frame. The accepted client position is still the stored player pose.
func (s *Server) clipPlayerTravelMove(sess *Session, d *dimension, box cellBox, motion [3]float64) (cellBox, [3]float64) {
	context := playerPoseContext(sess)
	shapeAt := func(block world.Block, pos world.Pos) []cellBox {
		return s.playerWorldContextShapeAt(d, block, pos, context)
	}
	return s.clipBodyTravel(d, box, motion, shapeAt, nil)
}

// Travel resolves vertical motion first, then the longer horizontal
// component. Boats can meet solid entities along the same sweep.
func (s *Server) clipBodyTravel(d *dimension, box cellBox, motion [3]float64, shapeAt func(world.Block, world.Pos) []cellBox, bodies []aabb) (cellBox, [3]float64) {
	return clipTravelAxes(box, motion, func(box cellBox, axis int, delta float64) float64 {
		delta = s.clipBlockShapeMove(d, box, axis, delta, shapeAt)
		for _, body := range bodies {
			delta = clipBodyAxis(aabb(box), body, axis, delta)
		}
		return delta
	})
}

func clipTravelAxes(box cellBox, motion [3]float64, clip func(cellBox, int, float64) float64) (cellBox, [3]float64) {
	order := [3]int{1, 0, 2}
	if math.Abs(motion[2]) > math.Abs(motion[0]) {
		order[1], order[2] = 2, 0
	}
	for _, axis := range order {
		if motion[axis] == 0 {
			continue
		}
		motion[axis] = clip(box, axis, motion[axis])
		box[axis] += motion[axis]
		box[axis+3] += motion[axis]
	}
	return box, motion
}

func (s *Server) playerCollisionDims(player *playerRecord) (float64, float64) {
	pose := int32(0)
	// The collision path only needs the current pose, not a full
	// copy of the equipment, effects and tracker state.
	m := s.entities
	m.mu.RLock()
	if entity := m.byID[player.entityID.Load()]; entity != nil {
		pose = entity.Pose
	}
	m.mu.RUnlock()
	scale := player.collisionScale
	if scale == 0 {
		scale = 1
	}
	return playerPoseDimsAtScale(pose, scale)
}

// Scale is a ranged attribute (1/16..16); vanilla sanitizes NaN to
// the minimum and narrows the effective double value to float.
func (s *Server) playerRecordPoseDims(player *playerRecord, pose int32) (float64, float64) {
	return playerPoseDimsAtScale(pose, s.playerEffectiveScale(player))
}

func (s *Server) playerEffectiveScale(player *playerRecord) float32 {
	m := s.entities
	m.mu.RLock()
	defer m.mu.RUnlock()
	return effectiveScaleOf(m.byID[player.entityID.Load()])
}

func effectiveScaleOf(entity *Entity) float32 {
	if entity == nil || (len(entity.AttrBase) == 0 && len(entity.AttrMods) == 0) {
		return 1
	}
	scale := 1.0
	if base, ok := entity.AttrBase["scale"]; ok {
		scale = base
	}
	scale = attrValue(scale, entity.AttrMods["scale"])
	if math.IsNaN(scale) {
		scale = .0625
	}
	return float32(math.Max(.0625, math.Min(16, scale)))
}

// Pose changes can refresh dimensions before the dirty-attribute tick pass.
func (s *Server) refreshPlayerCollisionScale(player *playerRecord) {
	player.collisionScale = s.playerEffectiveScale(player)
}
