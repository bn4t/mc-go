package server

import (
	"slices"

	"mc-go/internal/world"
)

// A boat collides with pushable bodies as well as hard obstacles. Players
// use their current pose and scale, excluding spectators and the boat's
// own passengers. Retain only boxes along this move.
func (s *Server) boatMoveBodies(d *dimension, boat *Entity, area aabb) []aabb {
	var out []aabb
	for _, p := range s.activePlayersOwned() {
		if p.dimension() != d || p.mode() == GameModeSpectator || slices.Contains(boat.Passengers, p.entityID.Load()) {
			continue
		}
		pos := p.position()
		half, height := s.playerCollisionDims(p)
		b := aabb{pos.X - half, pos.Y, pos.Z - half, pos.X + half, pos.Y + height, pos.Z + half}
		if !area.intersects(b) {
			continue
		}
		if p.java != nil && playerClimbableAt(p.java, d.w, pos.X, pos.Y, pos.Z) != "" {
			continue
		}
		out = append(out, b)
	}
	m := s.entities
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, other := range m.byID {
		if other.Type == EntityTypePlayer || other.ID == boat.ID || other.Dim != d.name || other.Dormant || other.Dying || other.Riding == boat.ID {
			continue
		}
		name, _ := EntityTypeName(other.Type)
		if other.Living {
			if other.Health <= 0 || name == "armor_stand" {
				continue
			}
		} else if !isBoatEntityName(name) && !isMinecartName(name) {
			continue
		}
		dims := entityBBDims(other)
		half := dims[0] / 2
		b := aabb{other.X - half, other.Y, other.Z - half, other.X + half, other.Y + dims[1], other.Z + half}
		if area.intersects(b) {
			out = append(out, b)
		}
	}
	return out
}

func clipBodyAxis(box aabb, solid aabb, axis int, delta float64) float64 {
	const eps = 1e-7
	for k := range 3 {
		if k != axis && (solid[k] >= box[k+3]-eps || solid[k+3] <= box[k]+eps) {
			return delta
		}
	}
	if gap := solid[axis] - box[axis+3]; delta > 0 && gap >= -eps {
		return min(delta, max(0, gap))
	}
	if gap := solid[axis+3] - box[axis]; delta < 0 && gap <= eps {
		return max(delta, min(0, gap))
	}
	return delta
}

// Match the measured 26.2 vehicle move checks. First resolve vertical
// motion, then the dominant horizontal axis. A large remaining horizontal
// error from a clear start rejects even a destination beyond the wall.
// Vertical error alone doesn't reject a clear destination.
func (s *Server) boatMoveBlocked(d *dimension, boat *Entity, goal [3]float64) (blocked, grounded bool) {
	dims := entityBBDims(boat)
	half, height := dims[0]/2, dims[1]
	old := aabb{boat.X - half, boat.Y, boat.Z - half, boat.X + half, boat.Y + height, boat.Z + half}
	start := [3]float64{boat.X, boat.Y, boat.Z}
	var requested [3]float64
	area := old
	for i := range 3 {
		requested[i] = goal[i] - start[i]
		area[i] += min(0, requested[i])
		area[i+3] += max(0, requested[i])
	}
	bodies := s.boatMoveBodies(d, boat, area)
	shapeAt := func(block world.Block, pos world.Pos) []cellBox { return s.worldCollisionShapeAt(d, block, pos) }
	_, travel := s.clipBodyTravel(d, cellBox(old), requested, shapeAt, bodies)
	grounded = boat.Grounded
	if requested[1] != 0 {
		grounded = requested[1] < 0 && requested[1] != travel[1]
	}
	rx, rz := requested[0]-travel[0], requested[2]-travel[2]
	if float64(rx*rx)+float64(rz*rz) > .0625 && !s.intersectsWorldCollision(d, cellBox(old)) && !slices.ContainsFunc(bodies, old.intersects) {
		return true, grounded
	}
	// Both endpoint boxes are inset for the new-contact test. Existing
	// intersections don't prevent the driver from moving out of a shape.
	before := movementContactBox(boat.X, boat.Y, boat.Z, half, height)
	after := movementContactBox(goal[0], goal[1], goal[2], half, height)
	for _, solid := range bodies {
		if after.intersects(solid) && !before.intersects(solid) {
			return true, grounded
		}
	}
	return entersBlockShape(d.w, before, after, shapeAt), grounded
}
