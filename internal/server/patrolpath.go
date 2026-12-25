package server

import (
	"cmp"
	"container/heap"
	"math"
	"slices"

	"mc-go/internal/world"
)

// A patrol shares one destination block but each member plans its own
// walk. The path must reach that block or a cardinal neighbor.
// This search handles level, dry ground with full-block supports.
type patrolNode struct {
	pos             world.Pos
	prev            *patrolNode
	distance, score float32
}

type patrolQueue []*patrolNode

func (q patrolQueue) Len() int           { return len(q) }
func (q patrolQueue) Less(i, j int) bool { return q[i].score < q[j].score }
func (q patrolQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *patrolQueue) Push(v any)        { *q = append(*q, v.(*patrolNode)) }
func (q *patrolQueue) Pop() any {
	i := len(*q) - 1
	v := (*q)[i]
	(*q)[i] = nil
	*q = (*q)[:i]
	return v
}

func patrolGridDistance(a, b world.Pos) float32 {
	x, z := a.X-b.X, a.Z-b.Z
	return float32(math.Sqrt(float64(x*x + z*z)))
}

func patrolRoute(start, goal world.Pos, reach float32, stand func(world.Pos) bool) []world.Pos {
	if goal.Y != start.Y || reach <= 0 {
		return nil
	}
	first := &patrolNode{pos: start}
	pending := patrolQueue{first}
	best := map[world.Pos]*patrolNode{start: first}
	settled := map[world.Pos]bool{}
	steps := [...]struct{ dx, dz int }{{0, -1}, {1, 0}, {0, 1}, {-1, 0}, {1, -1}, {1, 1}, {-1, 1}, {-1, -1}}
	budget := int(reach * 16)
	for pending.Len() > 0 && budget > 0 {
		cur := heap.Pop(&pending).(*patrolNode)
		from := cur.pos
		if best[from] != cur {
			continue
		}
		settled[from] = true
		budget--
		if patrolGridDistance(from, goal) <= 1 {
			var route []world.Pos
			for n := cur; n.prev != nil; n = n.prev {
				route = append(route, n.pos)
			}
			slices.Reverse(route)
			return route
		}
		for _, d := range steps {
			to := world.Pos{X: from.X + d.dx, Y: from.Y, Z: from.Z + d.dz}
			if settled[to] {
				continue
			}
			length := cur.distance + patrolGridDistance(from, to)
			if length >= reach {
				continue
			}
			if old := best[to]; old != nil && old.distance <= length {
				continue
			}
			if !stand(to) {
				continue
			}
			if d.dx != 0 && d.dz != 0 {
				// The two legs must both clear the body. A free diagonal
				// alone would let the mob walk through a wall's corner.
				if !stand(world.Pos{X: to.X, Y: from.Y, Z: from.Z}) || !stand(world.Pos{X: from.X, Y: from.Y, Z: to.Z}) {
					continue
				}
			}
			next := &patrolNode{to, cur, length, length + 1.5*patrolGridDistance(to, goal)}
			best[to] = next
			heap.Push(&pending, next)
		}
	}
	return nil
}

func (s *Server) patrolGroundRoute(e *Entity, w *world.World, goal world.Pos) []world.Pos {
	start := world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y + .5)), Z: int(math.Floor(e.Z))}
	name, _ := EntityTypeName(e.Type)
	reach := float32(sanitizeAttributeValue("follow_range", s.mobAttr(e, name, "follow_range", 16)))
	dims := entityBBDims(e)
	cache := map[world.Pos]bool{}
	return patrolRoute(start, goal, reach, func(p world.Pos) bool {
		if ok, checked := cache[p]; checked {
			return ok
		}
		floor := p
		floor.Y--
		b := w.GetBlock(floor)
		ok := !world.NonSolid(b) && !moveNoCollision(b) && collisionTopOf(b) == 1 &&
			s.entityBoxFree(w, float64(p.X)+.5, float64(p.Y), float64(p.Z)+.5, dims[0]*.5, dims[1])
		cache[p] = ok
		return ok
	})
}

// World iteration uses a map. Keep the raiders' relative spawn order
// so a target assigned this step reaches later companions before they
// plan. Other mobs keep their own positions in the tick sequence.
func orderPatrolMembers(mobs []*Entity) {
	var indices []int
	var members []*Entity
	for i, e := range mobs {
		name, _ := EntityTypeName(e.Type)
		if patrollingTypes[name] {
			indices = append(indices, i)
			members = append(members, e)
		}
	}
	slices.SortFunc(members, func(a, b *Entity) int { return cmp.Compare(a.ID, b.ID) })
	for i, idx := range indices {
		mobs[idx] = members[i]
	}
}

// The pillager's nearby-player look goal checks its radius on selector
// frames. It continues aiming between those checks, from the eye heights
// and relative positions before this step's travel.
func (s *Server) patrolPitch(e *Entity) {
	if e.Type != mustEntityType("pillager") {
		return
	}
	if e.TickCount <= 1 || (e.TickCount+e.ID)%2 == 0 {
		best := 15.0 * 15
		e.patrolLook = 0
		s.sessions.Range(func(_, v any) bool {
			p := v.(*Session)
			if !p.gameplayTickReady() || p.dead || p.mode() == GameModeSpectator || p.dimName() != e.Dim {
				return true
			}
			x, y, z, _, _, _ := p.Pos()
			dx, dy, dz := x-e.X, y-e.Y, z-e.Z
			if dist := dx*dx + dy*dy + dz*dz; dist < best {
				best = dist
				e.patrolLook = p.entityID.Load()
			}
			return true
		})
	}
	e.Pitch = 0
	if e.patrolLook == 0 {
		return
	}
	player := s.sessionByEntityID(e.patrolLook)
	if player == nil || player.dimName() != e.Dim {
		return
	}
	x, y, z, _, _, _ := player.Pos()
	dy := y + s.commandSourceEyeHeight(&dataEntity{sess: player}) - (e.Y + float64(commandTypeEyes["pillager"]))
	dx, dz := x-e.X, z-e.Z
	angle := -float32(commandFacingRadians(dy, math.Sqrt(dx*dx+dz*dz)) * float64(commandDegreesPerRadian))
	e.Pitch = min(40, max(-40, angle))
}

// Navigation advances on every world step, including the airborne
// step after a grounded zero-vertical-speed start. A completed path
// coasts until the next goal decision.
func (s *Server) followPatrolPath(e *Entity, w *world.World) {
	if len(e.patrolPath) > 0 {
		p := e.patrolPath[0]
		width := float32(entityBBDims(e)[0])
		tolerance := width / 2
		if width <= .75 {
			tolerance = .75 - width/2
		}
		if math.Abs(e.X-float64(p.X)-.5) < float64(tolerance) && math.Abs(e.Z-float64(p.Z)-.5) < float64(tolerance) && math.Abs(e.Y-float64(p.Y)) < 1 {
			e.patrolPath = e.patrolPath[1:]
		}
	}
	if len(e.patrolPath) == 0 {
		e.patrolPath = nil
		s.mobTravelStep(e, w, 0)
		return
	}
	dest := e.patrolPath[0]
	dx, dz := float64(dest.X)+.5-e.X, float64(dest.Z)+.5-e.Z
	target := float32(commandFacingRadians(dz, dx)*float64(commandDegreesPerRadian)) - 90
	delta := float32(math.Mod(float64(target-e.Yaw), 360))
	if delta >= 180 {
		delta -= 360
	} else if delta < -180 {
		delta += 360
	}
	e.Yaw += min(90, max(-90, delta))
	if e.Yaw < 0 {
		e.Yaw += 360
	} else if e.Yaw >= 360 {
		e.Yaw -= 360
	}
	e.HeadYaw = e.Yaw
	name, _ := EntityTypeName(e.Type)
	scale := .7
	if e.PatrolLeader && s.clock.count >= e.patrolWait {
		scale = .595
	}
	speed := float64(float32(scale * sanitizeAttributeValue("movement_speed", s.mobAttr(e, name, "movement_speed", .25))))
	s.mobTravelInput(e, w, speed, speed, 0, true)
}
