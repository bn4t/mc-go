package server

import (
	"math"
	"math/rand"

	"mc-go/internal/world"
)

// Only the fuse settings are persistent. Pursuit and the current route
// belong to this instance of the mob in this world.
type creeperPursuit struct {
	target     int32
	nextSearch int64
	path       []world.Pos
	goal       world.Pos
}

func (e *Entity) setCreeperMode(chase bool, dir int32) {
	if e.Aggressive != chase || e.SwellDir != dir {
		e.Aggressive, e.SwellDir = chase, dir
		e.MetaDirty = true
	}
}

// World travel continues while the fuse is running. Starting to swell
// releases the forward control. It does not cancel existing velocity.
func (s *Server) mobSwellStep(e *Entity) bool {
	dim := s.dims[e.Dim]
	if dim == nil {
		return false
	}
	if e.creeper == nil {
		e.creeper = &creeperPursuit{nextSearch: 20}
	}
	hunt := e.creeper
	decide := e.TickCount <= 1 || (e.TickCount+e.ID)%2 == 0
	aim, tracked := s.creeperTarget(e, dim, decide)
	hunt.target = aim.id
	if e.Ignited || e.SwellDir > 0 || (decide && tracked && aim.distanceSquared < 9) {
		hunt.path = nil
		direction := int32(-1)
		if e.Ignited || aim.visible && aim.distanceSquared <= 49 {
			direction = 1
		}
		e.Pitch = 0
		if e.Aggressive && tracked {
			e.Pitch = aim.pitch
		}
		e.setCreeperMode(false, direction)
		s.mobTravelStep(e, dim.w, 0)
		return true
	}
	// Navigation checks for a new melee path at twenty-tick intervals.
	// A running path still steers and drives the feet on intervening ticks.
	if !tracked {
		hunt.path = nil
		e.setCreeperMode(false, -1)
	}
	if now := s.gameTime(); decide && !e.Aggressive && now >= hunt.nextSearch {
		hunt.nextSearch = now + 20
		if tracked {
			hunt.path = s.groundRoute(e, dim.w, aim.goal)
			hunt.goal = aim.goal
			if len(hunt.path) > 0 {
				e.setCreeperMode(true, -1)
			}
		}
	}
	if !tracked {
		return false
	}
	if e.Aggressive {
		if decide && aim.goal != hunt.goal {
			hunt.path = s.groundRoute(e, dim.w, aim.goal)
			hunt.goal = aim.goal
		}
		if len(hunt.path) == 0 {
			e.setCreeperMode(false, -1)
		}
	}
	if !e.Aggressive {
		s.mobTravelStep(e, dim.w, 0)
		return true
	}
	e.Pitch = aim.pitch
	hunt.path = s.walkGroundPath(e, dim.w, hunt.path, 1)
	return true
}

// Acquisition tests the eye-to-eye ray. Keep a previously acquired
// player through a short obstruction so the fuse can react independently.
func (s *Server) creeperTarget(e *Entity, dim *dimension, decide bool) (creeperAim, bool) {
	hunt := e.creeper
	target := s.sessionByEntityID(hunt.target)
	if target != nil && (!target.spawned.Load() || target.dead || target.dimName() != e.Dim || target.mode() == GameModeSpectator || target.mode() == GameModeCreative) {
		target = nil
	}
	// A new target gets one chance in five per full selector pass.
	if decide && target == nil && (e.LastHurtByPlayerTicks > 0 || rand.Intn(5) == 0) {
		target = s.nearestMobTarget(e, "creeper")
	}
	if target == nil {
		return creeperAim{}, false
	}
	px, py, pz, _, _, _ := target.Pos()
	dx, dy, dz := px-e.X, py-e.Y, pz-e.Z
	distance := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	reach := s.mobAttr(e, "creeper", "follow_range", 16)
	if distance > reach*reach {
		return creeperAim{}, false
	}
	eyes := [3]float64{e.X, e.Y + s.commandSourceEyeHeight(&dataEntity{mob: e}), e.Z}
	player := [3]float64{px, py + s.commandSourceEyeHeight(&dataEntity{sess: target}), pz}
	visible := clipLevel(dim, eyes, player, measuredCollisionShapeAt, clipFluidNone).miss
	if !visible && hunt.target == 0 {
		return creeperAim{}, false
	}
	return creeperAim{
		id: target.entityID.Load(), visible: visible, distanceSquared: distance,
		goal:  world.Pos{X: int(math.Floor(px)), Y: int(math.Floor(py)), Z: int(math.Floor(pz))},
		pitch: -float32(commandFacingRadians(player[1]-eyes[1], math.Sqrt(float64(dx*dx)+float64(dz*dz))) * float64(commandDegreesPerRadian)),
	}, true
}

type creeperAim struct {
	id              int32
	visible         bool
	distanceSquared float64
	goal            world.Pos
	pitch           float32
}
