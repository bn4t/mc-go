package server

import (
	"encoding/binary"
	"math"
	"time"

	"mc-go/api/frontend"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

type movementTerrainPrep struct {
	sess    *Session
	w       *world.World
	x, y, z float64
}

// simulationStepPacket runs one packet handler under simulation ownership
// without allocating a per-packet closure.
func (s *Server) simulationStepPacket(mover, sess *Session, p protocol.Packet, h playHandler) {
	s.simulation.mu.Lock()
	defer s.simulation.mu.Unlock()
	s.simulationStepPacketOwned(mover, sess, p, h)
}

// simulationStepPacketOwned mirrors simulationStepOwned for packet dispatch
// while avoiding a closure allocation per movement or tick-end frame.
func (s *Server) simulationStepPacketOwned(mover, sess *Session, p protocol.Packet, h playHandler) {
	// Only its own setting changes a view without marking the player.
	touched := mover == nil && s.wpMotion != nil && !s.wpMotion.recheck &&
		sess.ver.Protocol == ProtocolVersion && p.ID != IDPlayClientInfoSB
	if mover != nil {
		s.wpValidateMotion()
		s.wpMover = mover
	} else if s.wpMotion != nil && !touched {
		s.wpMotion.recheck = true
	}
	if sess.state.Load() == StatePlay {
		h(s, sess, p)
	}
	s.wpMover = nil
	s.drainSimulationActionsOwned()
	if mover == nil && s.wpMotion != nil {
		if touched {
			s.wpCheckTouched(sess)
		} else {
			s.wpMotion.recheck = true
		}
	}
	s.flushWorldUpdatesOwned()
	s.flushPlayerUpdatesOwned()
	if s.EnableStatus && s.statusRefreshAt.IsZero() {
		s.refreshStatusPlayersOwned(time.Now())
	}
}

// prepareMovementGroup populates missing or stale playerTerrain neighborhoods
// for pending position moves in parallel across simulation workers before the
// sequential owner commit loop runs. Only static block neighborhoods are read;
// no gameplay state, tracking, or plugin hooks are touched. Any later block
// mutation in the group automatically invalidates the affected column stamp.
func (s *Server) prepareMovementGroup(group []queuedPacket) {
	if len(group) == 0 {
		return
	}
	var seen [packetGroupSize]*Session
	prep := &s.simulation.packets.prep
	seenCount, prepCount := 0, 0
	for i := range group {
		r := &group[i]
		q := r.session
		if q == nil || q.ver.Protocol != ProtocolVersion || q.state.Load() != StatePlay ||
			!q.spawned.Load() || q.dead || q.riding.Load() != 0 ||
			!q.clientTerrainReady() || teleportPending(q) {
			continue
		}
		if len(group) > 1 {
			dup := false
			for i := range seenCount {
				if seen[i] == q {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			seen[seenCount] = q
			seenCount++
		}

		nx, ny, nz, ok := decodeMovementPacketPosition(r.packet)
		if !ok {
			continue
		}
		d := q.dim.Load()
		if d == nil || d.w == nil {
			continue
		}
		ox, oy, oz, _, _, _ := q.Pos()
		minY := min(oy, ny)
		if q.terrain.stamp.Current(d.w) {
			targetCenter := world.Pos{
				X: int(math.Floor(nx)),
				Y: int(math.Floor(minY)),
				Z: int(math.Floor(nz)),
			}
			if q.terrain.center == targetCenter {
				continue
			}
			scale := q.collisionScale
			if scale == 0 {
				scale = 1
			}
			half := max(0.3*float64(scale), 0.3)
			height := max(1.8*float64(scale), 1.8)
			if q.terrain.coversMove(ox, oy, oz, nx, ny, nz, half, height) {
				continue
			}
		}
		prep[prepCount] = movementTerrainPrep{sess: q, w: d.w, x: nx, y: minY, z: nz}
		prepCount++
	}
	if prepCount == 0 {
		return
	}
	if prepCount >= 4 {
		s.simulationRanges(prepCount, 2, func(first, last int) {
			for i := first; i < last; i++ {
				item := prep[i]
				item.sess.terrain.prepare(item.w, item.x, item.y, item.z)
			}
		})
	} else {
		for i := range prepCount {
			item := prep[i]
			item.sess.terrain.prepare(item.w, item.x, item.y, item.z)
		}
	}
	clear(prep[:prepCount])
}

func decodeMovementPacketPosition(p protocol.Packet) (x, y, z float64, ok bool) {
	if !(p.ID == IDPlayMovePosSB && len(p.Data) == 25 || p.ID == IDPlayMovePosRotSB && len(p.Data) == 33) {
		return 0, 0, 0, false
	}
	x = math.Float64frombits(binary.BigEndian.Uint64(p.Data[0:8]))
	y = math.Float64frombits(binary.BigEndian.Uint64(p.Data[8:16]))
	z = math.Float64frombits(binary.BigEndian.Uint64(p.Data[16:24]))
	if !(math.Abs(x) < 1.5e7 && math.Abs(y) < 2048 && math.Abs(z) < 1.5e7) {
		return 0, 0, 0, false
	}
	return x, y, z, true
}

// coversMove reports whether an already-current playerTerrain neighborhood
// covers both clear() at (nx,ny,nz) and airSweep() along (ox,oy,oz)->(nx,ny,nz).
func (c *playerTerrain) coversMove(ox, oy, oz, nx, ny, nz, half, height float64) bool {
	if c.count < 0 {
		return false
	}
	p := c.center
	y := float64(p.Y)
	if !(nx-half >= float64(p.X-1) && nx+half < float64(p.X+2) &&
		nz-half >= float64(p.Z-1) && nz+half < float64(p.Z+2) &&
		ny >= y && ny+height < y+3) {
		return false
	}
	x0, x1 := min(ox, nx)-half, max(ox, nx)+half
	z0, z1 := min(oz, nz)-half, max(oz, nz)+half
	lowX, lowZ := float64(p.X-2), float64(p.Z-2)
	return min(oy, ny) >= y && max(oy, ny)+height < y+4 &&
		x0 >= lowX && x1 < lowX+5 && z0 >= lowZ && z1 < lowZ+5
}

// airCell reports whether the single cell containing (x,y,z) is proven to be
// world.Air by this prepared terrain neighborhood.
func (c *playerTerrain) airCell(w *world.World, x, y, z float64) bool {
	if c.airBits == 0 || c.count < 0 || !(math.Abs(x) < 32e6 && math.Abs(y) < 32e6 && math.Abs(z) < 32e6) {
		return false
	}
	bx, by, bz := int(math.Floor(x)), int(math.Floor(y)), int(math.Floor(z))
	dx, dy, dz := bx-(c.center.X-2), by-c.center.Y, bz-(c.center.Z-2)
	if dx < 0 || dx >= 5 || dy < 0 || dy >= 4 || dz < 0 || dz >= 5 {
		return false
	}
	if c.airBits != allPlayerAir && c.airBits&(1<<(5*dx+dz)) == 0 {
		return false
	}
	return c.stamp.Current(w)
}

// playerEntityAndDims fetches the player's entity pointer and collision box
// dimensions under a single Manager read lock.
func (s *Server) playerEntityAndDims(p *playerRecord) (*Entity, float64, float64) {
	pose := int32(0)
	var entity *Entity
	if eid := p.entityID.Load(); eid != 0 {
		m := s.entities
		m.mu.RLock()
		entity = m.byID[eid]
		if entity != nil {
			pose = entity.Pose
		}
		m.mu.RUnlock()
	}
	scale := p.collisionScale
	if scale == 0 {
		scale = 1
	}
	half, height := playerPoseDimsAtScale(pose, scale)
	return entity, half, height
}

// updatePlayerPosePtr updates an authoritative player entity pose and returns
// its pointer under a single Manager lock acquisition.
func (m *Manager) updatePlayerPosePtr(id int32, x, y, z float64, yaw, pitch float32, trackBody, onGround, retainMotion bool, impulse [3]float64) (*Entity, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.byID[id]
	if !ok {
		return nil, false
	}
	e.X, e.Y, e.Z = x, y, z
	m.noteMobSection(e)
	e.Yaw, e.Pitch, e.HeadYaw = yaw, pitch, yaw
	if owner := e.javaPlayer; owner != nil {
		keepMotion := trackBody && (!onGround || e.Grounded || retainMotion)
		e.updatePlayerTakeoffMotion(&owner.travelMotion, impulse, keepMotion)
	}
	if trackBody {
		e.Grounded = onGround
	} else if owner := e.javaPlayer; owner != nil && owner.trackedBodyEntityID == e.ID {
		owner.trackedBodyEntityID = 0
		e.Grounded = false
	}
	return e, true
}

func (s *Server) refreshMovementTrackingWithEntity(sess *Session, e *Entity) {
	sess.deferChunkPairing = false
	sess.beforeTeleportColumns = nil
	eid := sess.entityID.Load()
	if e == nil || e.ID != eid {
		e, _ = s.entities.GetPtr(eid)
	}
	s.refreshPlayerPairs(sess, e)
}

// syncPlayerChunkWindowAfterMoveOwned combines sendWindow + sendCenterChunk on
// the common steady-state path where the player stays in the same chunk with
// an idle preparation target and empty pending queue, avoiding chunkPumpMu and
// redundant sentMu locks.
func (s *Server) syncPlayerChunkWindowAfterMoveOwned(sess *Session, d *dimension, x, z float64) {
	cx, cz := chunkCenterAt(x, z)
	if sess.spawned.Load() && d != nil && !s.ShuttingDown() && !sess.gone() && !sess.left {
		radius := sess.viewRadius(s.currentViewDistance())
		if radius >= 1 && radius <= maxJoinPreparationRadius && sess.livePreparation == nil && sess.liveTargetSet {
			target := joinPreparationTarget{
				dimension:   d,
				cx:          cx,
				cz:          cz,
				radius:      radius,
				skylight:    d.skylight,
				incarnation: sess.ID(),
			}
			if sess.liveTarget == target {
				sess.sentMu.Lock()
				noPending := len(sess.pending) == 0
				sameCenter := sess.centerSet && sess.centerX == cx && sess.centerZ == cz
				sess.sentMu.Unlock()
				if noPending && sameCenter {
					return
				}
				s.completeMovementRunOwned()
				if !noPending {
					_ = s.pumpChunks(sess)
				}
				if !sameCenter {
					s.sendCenterChunk(sess, cx, cz)
				}
				return
			}
		}
	}
	s.completeMovementRunOwned()
	_ = s.sendWindow(sess, cx, cz)
	s.sendCenterChunk(sess, cx, cz)
}

// commitPlayerMoveEffectsOwned runs the post-position movement commit without
// allocating an afterPosition closure and reuses the already-resolved entity,
// dimension, and collision dimensions across the movement contact checks.
func (s *Server) commitPlayerMoveEffectsOwned(p *playerRecord, from, pose frontend.Movement, at time.Time, trackBody, settleSupport, correct bool, takeoff playerTakeoff, d *dimension, entity *Entity, half, height float64) {
	continueDescent := false
	if trackBody && p.java != nil && (p.java.supportMotionPending == supportMotionOnDescent || !pose.OnGround && settleSupport) {
		stationary := from.X == pose.X && from.Y == pose.Y && from.Z == pose.Z
		if stationary || p.java.supportMotionPending == supportMotionOnDescent && keepsPlayerDescent(from, pose) {
			motion, ok := s.entities.playerTravelMotion(p.entityID.Load())
			continueDescent = ok && motion[1] < 0
		}
	}
	deferGround := continueDescent || trackBody && p.java != nil && p.java.pendingTeleportAt(pose)
	if p.java == nil || correct {
		s.completeMovementRunOwned()
	} else {
		s.beginMovementStepOwned(p.java, [3]float64{from.X, from.Y, from.Z}, [3]float64{pose.X, pose.Y, pose.Z})
	}
	p.setPosition(pose)
	if correct {
		s.correctPlayerOwned(p, pose)
	}
	if p.java != nil {
		s.finishJavaPlayerMoveFastOwned(p.java, from, pose, at, d, entity, half, height)
	}
	continuedTakeoff := false
	if p.java != nil {
		if p.java.dead || p.java.riding.Load() != 0 {
			trackBody, takeoff, continueDescent = false, playerTakeoff{}, false
		}
		continuedTakeoff = trackBody && !settleSupport && p.java.supportMotionPending == supportMotionOnTakeoff
		p.java.supportMotionPending = supportMotionNone
		if continueDescent {
			p.java.supportMotionPending = supportMotionOnDescent
		} else if trackBody && settleSupport {
			p.java.supportMotionPending = supportMotionNextFrame
		}
	}
	if eid := p.entityID.Load(); eid != 0 {
		retainMotion := settleSupport || continueDescent || continuedTakeoff
		e, ok := s.entities.updatePlayerPosePtr(eid, pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch, trackBody, pose.OnGround, retainMotion, takeoff.impulse)
		if p.java == nil && ok {
			s.sessions.Range(func(_, v any) bool { s.evalPair(v.(*Session), e); return true })
		}
		tracked := trackBody && ok && e.playerBodyTracker() != nil
		if tracked && (takeoff.impulse[1] > 0 || continuedTakeoff) {
			p.java.supportMotionPending = supportMotionOnTakeoff
		} else if !tracked || (!deferGround && e.wasOnGround != pose.OnGround) {
			s.completeMovementRunOwned()
			var motion [3]float64
			if trackBody {
				motion, _ = s.entities.playerTravelMotion(eid)
			}
			s.broadcastEntityPositionSync(p.java, eid, pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch, pose.OnGround, motion, takeoff.impulse[1] > 0)
			if ok {
				lastHead := e.lastYHeadB
				s.latchSyncBaseline(e)
				e.lastYHeadB = lastHead
				if trackBody {
					p.java.trackedBodyEntityID = eid
					p.java.trackedBodyPosition = [3]float64{pose.X, pose.Y, pose.Z}
				}
			}
		}
	}
}
