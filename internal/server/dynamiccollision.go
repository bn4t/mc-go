package server

import (
	"math"

	"mc-go/internal/world"
)

// worldCollisionShapeAt supplies block-entity-dependent shapes when that
// block has live animation state, then falls back to the static report.
func (s *Server) worldCollisionShapeAt(d *dimension, state world.Block, pos world.Pos) []cellBox {
	if isShulkerBoxBlock(state) {
		return shulkerWorldCollisionShapeAt(d, state, pos)
	}
	if isBlockNamed(state, "moving_piston") {
		for _, mp := range s.movingPistons {
			if mp.dim == d.name && mp.pos == pos {
				return movingPistonCollisionShape(mp, movingPistonProgress(mp))
			}
		}
		return nil // An orphan moving block has no block-entity collision.
	}
	return measuredCollisionShapeAt(state, pos)
}

// Check the positioned shapes, including live pistons and open lids.
func (s *Server) intersectsWorldCollision(d *dimension, box cellBox) bool {
	for cx := int(math.Floor(box[0])) - 1; cx <= int(math.Floor(box[3]))+1; cx++ {
		for cy := int(math.Floor(box[1])) - 1; cy <= int(math.Floor(box[4]))+1; cy++ {
			for cz := int(math.Floor(box[2])) - 1; cz <= int(math.Floor(box[5]))+1; cz++ {
				p := world.Pos{X: cx, Y: cy, Z: cz}
				for _, b := range s.worldCollisionShapeAt(d, d.w.GetBlock(p), p) {
					if box[0] < float64(cx)+b[3] && box[3] > float64(cx)+b[0] && box[1] < float64(cy)+b[4] && box[4] > float64(cy)+b[1] && box[2] < float64(cz)+b[5] && box[5] > float64(cz)+b[2] {
						return true
					}
				}
			}
		}
	}
	return false
}

// Only a closed lid needs free space to open. The opening test uses
// the outer half-block along its facing, inset to exclude face contact.
func (s *Server) shulkerLidBlocked(d *dimension, pos world.Pos, c *containerData) bool {
	d.containers.mu.Lock()
	closed := c.shulkerOpeners == 0 && c.shulkerProgress == 0
	d.containers.mu.Unlock()
	if !closed {
		return false
	}
	slab, _, _ := shulkerOpeningSweep(d.w.GetBlock(pos), 0, .5)
	for axis, base := range []int{pos.X, pos.Y, pos.Z} {
		slab[axis] = float64(base) + slab[axis] + 1e-6
		slab[axis+3] = float64(base) + slab[axis+3] - 1e-6
	}
	return s.intersectsWorldCollision(d, slab)
}

// A shulker lid adds half its current progress along its facing direction.
// Progress is a float in the block entity, widened before scaling by 1/2.
func shulkerCollisionShape(state world.Block, progress float32) []cellBox {
	box := cellBox{0, 0, 0, 1, 1, 1}
	amount := float64(progress) / 2
	facing, _ := world.StateProperty(state, "facing")
	switch facing {
	case "down":
		box[1] -= amount
	case "up":
		box[4] += amount
	case "north":
		box[2] -= amount
	case "south":
		box[5] += amount
	case "west":
		box[0] -= amount
	case "east":
		box[3] += amount
	}
	return []cellBox{box}
}

func (s *Server) shulkerViewerChange(d *dimension, c *containerData, change int) {
	d.containers.mu.Lock()
	c.shulkerOpeners += change
	if c.shulkerOpeners < 0 {
		c.shulkerOpeners = 0
	}
	d.containers.mu.Unlock()
}

func advanceShulkerAnimation(c *containerData) {
	if c.shulkerOpeners > 0 {
		c.shulkerProgress += float32(.1)
		if c.shulkerProgress > 1 {
			c.shulkerProgress = 1
		}
	} else {
		c.shulkerProgress -= float32(.1)
		if c.shulkerProgress < 0 {
			c.shulkerProgress = 0
		}
	}
}

func shulkerWorldCollisionShapeAt(d *dimension, state world.Block, pos world.Pos) []cellBox {
	d.containers.mu.Lock()
	var progress float32
	if c := d.containers.containers[pos]; c != nil && c.spec.shulker {
		progress = c.shulkerProgress
	}
	d.containers.mu.Unlock()
	return shulkerCollisionShape(state, progress)
}
