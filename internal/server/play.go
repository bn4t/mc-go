package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"strings"
	"time"

	"mc-go/api/frontend"
	"mc-go/internal/event"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// playPacketTrailingDataReason describes a Play packet whose body exceeds its codec.
func playPacketTrailingDataReason(packet, class string, extra int) string {
	name := "serverbound/minecraft:" + packet
	return fmt.Sprintf("Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet "+
		"play/%s (%s) was larger than I expected, found %d bytes extra whilst reading packet %s", name, class, extra, name)
}

// rejectTrailingPlayData validates the measured empty-body Play codecs
// before their handlers change session state.
func (s *Server) rejectTrailingPlayData(sess *Session, p protocol.Packet, name, class string) bool {
	if len(p.Data) == 0 || sess.ver.Protocol != ProtocolVersion {
		return false
	}
	reason := playPacketTrailingDataReason(name, class, len(p.Data))
	s.disconnectPlayOwned(sess, translatable("disconnect.genericReason", reason), "trailing "+name+" data")
	return true
}

// handlePlay runs the Play stage: Join Game + Synchronize Player
// Position + spawn chunks, then dispatches packets in the negotiated profile.
func (s *Server) handlePlay(sess *Session) {
	s.loadNativePlayerForJoin(sess)
	for first := true; s.joinPlayPrepared(sess); first = false {
		if first {
			sess.nativeJoinPlayer.Store(nil)
			if s.usesOfflineUUIDAdmission(sess.ver.Protocol) {
				// Admission remembered the profile under simulation ownership.
				// Publish its cache file before accepting this client's Play input.
				s.saveAdminProfiles()
			}
		}
		reentry := s.readPlayPackets(sess)
		if reentry == nil || !s.holdReconfiguration(sess, reentry) {
			return
		}
	}
}

func (s *Server) readPlayPackets(sess *Session) *playReconfiguration {
	stopKA := sess.startKeepAlive(StatePlay)
	defer stopKA()
	for {
		p, err := sess.pr.ReadPacket()
		if err != nil {
			if !sess.closing.Load() && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				log.Printf("%s dropped: read: %v", sess.getName(), err)
			}
			return nil
		}
		if sess.state.Load() == stateAwaitingReconfigurationAck {
			if p.ID != sess.ids().PlayConfigurationAckSB {
				continue
			}
			if len(p.Data) != 0 {
				reason := malformedConfigurationAcknowledgmentReason(len(p.Data))
				sess.sendConfigurationDisconnect(translatable("disconnect.genericReason", reason))
				return nil
			}
			return s.acknowledgeReconfiguration(sess)
		}
		profile, profileErr := sess.javaProfile()
		if profileErr != nil {
			return nil
		}
		h, registered := profile.playHandler(p.ID)
		if !registered {
			if sess.ver.Protocol == ProtocolVersion {
				s.disconnectWithComponent(sess, translatable("disconnect.genericReason", fmt.Sprintf("Unregistered Play packet ID %#x", p.ID)))
				sess.flush(2 * time.Second)
				return nil
			}
			continue
		}
		sess.busy.Add(1)
		if p.ID == IDPlayChatSessionUpdateSB && sess.ver.Protocol == ProtocolVersion && sess.state.Load() == StatePlay {
			h = s.prepareChatSessionUpdate(p)
		}
		s.playPacketAction(sess, p, h)
		sess.noteBufferedKeepAlive()
		sess.busy.Add(-1)
	}
}

// playPacketAction runs a packet now or leaves it to the next player frame.
func (s *Server) playPacketAction(sess *Session, p protocol.Packet, h playHandler) {
	var mover *Session
	if sess.ver.Protocol == ProtocolVersion {
		if !handledBetweenTicks(p.ID) {
			profile, err := sess.javaProfile()
			if err == nil && !malformedPlayBody(p, profile) && s.simulation.packets.submit(sess, p, h) {
				return
			}
		}
		if movementPacket(p.ID) {
			mover = sess
		}
	}
	s.simulationStepPacket(mover, sess, p, h)
}

// joinPlayOwned initializes and publishes a player atomically with respect to
// gameplay actions and ticks. The packet reader begins only after this completes.
func (s *Server) joinPlayOwned(sess *Session) bool {
	if s.ShuttingDown() {
		return false
	}
	// Packets queued before a reconfiguration belong to the previous stage.
	sess.inputEpoch.Add(1)
	// Each admission begins a fresh terrain-load grace period.
	sess.terrainGraceFrames = 0
	sess.creativeDropThrottle = 0
	sess.pendingBookSlots = nil
	reentry := sess.reconfiguration.Load()
	var restoredPosition bool
	var ticksFrozen int32
	var noGravity bool
	if reentry == nil {
		sess.initSurvival()
		restoredPosition, ticksFrozen, noGravity = s.applySavedPlayer(sess)
		if !restoredPosition {
			d, yaw, pitch := s.worldSpawnLevel()
			x, y, z := s.playerSpawn(d)
			sess.setDimension(d)
			sess.setPos(x, y, z, yaw, pitch, false)
		}
	} else {
		s.restoreReconfiguredPlayer(sess, reentry)
		ticksFrozen = reentry.saved.TicksFrozen
		noGravity = reentry.saved.NoGravity
	}
	if s.forceGameMode {
		sess.modeMu.Lock()
		sess.gameMode = s.GameMode
		sess.modeMu.Unlock()
	}
	if reentry == nil || s.forceGameMode {
		// Admission applies the selected mode to the restored flight state.
		mode := sess.mode()
		sess.applyGameModeFlight(mode, mode)
	}
	x, y, z, yaw, pitch, _ := sess.Pos()
	player := s.entities.Spawn(&Entity{
		UUID: sess.getUUID(), Type: mustEntityType("player"),
		javaPlayer: sess,
		Dim:        sess.dimName(),
		X:          x, Y: y, Z: z,
		Yaw: yaw, Pitch: pitch, HeadYaw: yaw,
		TicksFrozen: ticksFrozen,
		NoGravity:   noGravity,
	})
	player.AirSupply = int16(sess.airSupply)
	sess.setEntityID(player.ID)
	sess.appearanceDirty = sess.clientInfoSnapshot().appearanceChanges(defaultClientAppearance)
	if reentry == nil {
		s.applySavedPlayerAttributes(sess)
	} else {
		s.applyPlayerAttributes(sess, reentry.saved)
	}
	if err := s.sendJoinGame(sess); err != nil {
		return false
	}
	// Publish broadcast eligibility only after Join Game occupies its FIFO
	// position. Configuration completion can wait behind another owned action;
	// advertising Play before this point lets a time/chat broadcast precede
	// the packet that establishes the client's play state.
	sess.state.Store(StatePlay)
	// Stateless join sync in vanilla's order.
	if err := s.sendDifficulty(sess); err != nil {
		return false
	}
	if err := s.sendAbilities(sess); err != nil {
		return false
	}
	if err := s.sendSetHeldSlot(sess, sess.held.Load()); err != nil {
		return false
	}
	if err := s.sendUpdateRecipes(sess); err != nil {
		return false
	}
	// sendPlayerPermissionLevel on join: vanilla reports the joining
	// player's own op level, never a flat byte.
	if err := s.sendEntityEvent(sess, sess.entityID.Load(), opStatus(sess.opLevel())); err != nil {
		return false
	}
	if err := s.sendCommands(sess); err != nil {
		return false
	}
	if err := s.sendRecipeBookSettings(sess); err != nil {
		return false
	}
	if err := s.sendRecipeBookAdd(sess); err != nil {
		return false
	}
	// The visible scoreboard precedes the position correction on 776.
	native := sess.ver.Protocol == ProtocolVersion
	if native {
		if err := s.sendScoreboardSnapshot(sess); err != nil {
			return false
		}
	}
	if err := s.sendSyncPos(sess, x, y, z); err != nil {
		return false
	}
	if err := s.sendServerData(sess); err != nil {
		return false
	}
	// The first all-actions packet contains previously admitted profiles.
	// An empty packet is correct only when there are no other players.
	if native {
		if err := s.sendPlayerInfoTo(sess); err != nil {
			return false
		}
	} else if err := sess.write(sess.ids().PlayPlayerInfoUpd, encodePlayerInfoAdd(nil)); err != nil {
		return false
	}
	mine := selfEntry(sess)
	if err := sess.write(sess.ids().PlayPlayerInfoUpd, encodePlayerInfoAdd([]playerEntry{mine})); err != nil {
		return false
	}
	if !native {
		if err := s.sendPlayerInfoTo(sess); err != nil {
			return false
		}
		if err := s.sendScoreboardSnapshot(sess); err != nil {
			return false
		}
	}
	if reentry == nil {
		if err := s.sendBossbarSnapshot(sess); err != nil {
			return false
		}
	}
	s.refreshDefaultSpawnNearOwned(sess)
	if err := s.sendLevelInfo(sess); err != nil {
		return false
	}
	// The chunk-cache center the client culls render distance around,
	// then the player window state and inventory.
	scx, scz := chunkCenterAt(x, z)
	s.sendCenterChunk(sess, scx, scz)
	if native {
		// The receiver sees current transmitters before the opening
		// inventory, including when the simulation is frozen.
		s.waypointUpdatePlayer(sess)
	}
	syncAbsorptionCap := player.AttrsDirty["max_absorption"]
	s.sendSavedPlayerEffects(sess)
	if err := s.sendInventorySnapshot(sess); err != nil {
		return false
	}
	if err := s.sendJoinPlayerMetadata(sess, player); err != nil {
		return false
	}
	if syncAbsorptionCap {
		// Cold absorption restores an attribute instance before the first
		// player tick. Flush it with the other saved dirty attributes
		// after metadata and before the opening health and chunk sync.
		if err := sess.writeAttributes776(mobSyncAttrs(player, s.clock.count)); err != nil {
			return false
		}
	}
	if err := s.sendRecipeBookUnlock(sess); err != nil {
		return false
	}
	if err := s.sendUpdateAdvancements(sess); err != nil {
		return false
	}
	if err := s.sendHealth(sess); err != nil {
		return false
	}
	// Experience rides right behind health, then the opening chunk
	// batch, then the attribute sync - vanilla's order.
	if err := s.sendSetExperience(sess, sess.xpProgress, sess.xpLevel, sess.xpTotal); err != nil {
		return false
	}
	// Every 776 Play login starts a new tracking window, including
	// saved positions and returns from Configuration. Keep existing
	// entities pending until movement or a section change. A new spawn
	// can still pair immediately in a delivered column.
	sess.deferChunkPairing = sess.ver.Protocol == ProtocolVersion
	if sess.deferChunkPairing {
		sess.lastTrackSect = sectOf(x, y, z)
	}
	// Spawn columns around the player so a real client has ground
	// underneath it; further columns stream in as it moves.
	if err := s.sendJoinWindow(sess, scx, scz); err != nil {
		return false
	}
	if syncAbsorptionCap {
		s.markJoined(sess.getName())
		// The saved attribute sync carries the restored bases. Creative
		// joins still need their runtime reach modifiers.
		if sess.mode() == GameModeCreative {
			if err := sess.writeAttributes776(updateAttributesMods(player.ID)); err != nil {
				return false
			}
		}
	} else if err := s.sendUpdateAttributes(sess); err != nil {
		return false
	}
	if !sess.deferChunkPairing {
		if err := s.sendEntitySpawnsTo(sess); err != nil {
			return false
		}
		if err := s.sendEquipmentTo(sess); err != nil {
			return false
		}
	}
	// Preserve the older incarnation until every required initial packet
	// has successfully entered this connection's bounded FIFO.
	s.replacePlayersOwned(&sess.playerRecord)
	if reentry == nil && restoredPosition {
		s.restoreSavedNativeBoatOwned(sess, player)
	}
	sess.reconfiguration.Store(nil)
	s.commitPlayerAdmissionOwned(&sess.playerRecord)
	s.broadcastSystemChatComponentExcept(sess, component{
		color:     "yellow",
		translate: "multiplayer.player.joined",
		with:      []any{playerChatComponent(sess)},
	})
	s.broadcastPlayerInfoAdd(sess, []playerEntry{mine})
	// ...and the joiner spawns for everyone already online.
	if e, ok := playerEntity(sess); ok {
		s.broadcastEntitySpawn(sess, e)
	}
	if native {
		// Only a committed player may be advertised to other receivers.
		s.wpRemakeConnections(player)
	}
	if syncAbsorptionCap {
		// The owner has its opening update. Flush the same dirty attributes
		// to trackers before marking the owner eligible for broadcasts.
		s.broadcastMobAttrs(player)
		player.AttrDirty = false
	}
	if restoredPosition && sess.riding.Load() == 0 && s.startPlayerTravelMotionOwned(sess, player, true) {
		s.latchSyncBaseline(player)
	}
	// The burst is complete: leave fan-out may now reference us.
	sess.spawned.Store(true)
	s.publishPlayerEquipment(sess, true)
	// Vanilla marks every stat dirty when the player is added; the
	// first stats request then dumps the whole table.
	sess.markAllStatsDirty()
	sess.teleportAck.Store(-1)
	return true
}

// PlayerMove is published on TopicPlayerMove for plugins (movement
// anticheat is the main consumer). At is the server receipt time, From
// is the pre-packet position for speed math, and Latency is the last
// keep-alive round trip so detectors can excuse laggy clients.
type PlayerMove = event.PlayerMove

// handleMove validates the fixed-size movement frames before dispatch. All
// 776 forms include the same flags byte for on-ground and wall contact.
func (s *Server) handleMove(sess *Session, p protocol.Packet) {
	ids := sess.ids()
	hasPosition := p.ID == ids.PlayMovePosSB || p.ID == ids.PlayMovePosRotSB
	hasRotation := p.ID == ids.PlayMoveRotSB || p.ID == ids.PlayMovePosRotSB
	size := 1
	if hasPosition {
		size += 3 * 8
	}
	if hasRotation {
		size += 2 * 4
	}
	if sess.ver.Protocol == ProtocolVersion {
		if extra := len(p.Data) - size; extra != 0 {
			class := "StatusOnly"
			switch {
			case hasPosition && hasRotation:
				class = "PosRot"
			case hasPosition:
				class = "Pos"
			case hasRotation:
				class = "Rot"
			}
			s.completeMovementRunOwned()
			s.disconnectPlayDecodeError(sess, p.ID, class, extra)
			return
		}
	} else if len(p.Data) < size {
		return
	}
	var x, y, z float64
	var yaw, pitch float32
	if !hasPosition || !hasRotation {
		x, y, z, yaw, pitch, _ = sess.Pos()
	}
	off := 0
	if hasPosition {
		x = math.Float64frombits(binary.BigEndian.Uint64(p.Data[off : off+8]))
		y = math.Float64frombits(binary.BigEndian.Uint64(p.Data[off+8 : off+16]))
		z = math.Float64frombits(binary.BigEndian.Uint64(p.Data[off+16 : off+24]))
		off += 24
	}
	if hasRotation {
		yaw = math.Float32frombits(binary.BigEndian.Uint32(p.Data[off : off+4]))
		pitch = math.Float32frombits(binary.BigEndian.Uint32(p.Data[off+4 : off+8]))
		off += 8
	}
	flags := p.Data[off]
	if invalidPlayerPacketNumbers(hasPosition, hasRotation, x, y, z, yaw, pitch) {
		s.completeMovementRunOwned()
		s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.invalid_player_movement"))
		return
	}
	if !sess.clientTerrainReady() {
		return
	}
	yaw, pitch = javaPlayerRotation(yaw, pitch)
	if s.awaitingPlayerTeleport(sess) {
		if hasRotation {
			// Turning during the wait must not apply travel, collision,
			// exhaustion, statistics or move hooks.
			px, py, pz, _, _, ground := sess.Pos()
			sess.setPos(px, py, pz, yaw, pitch, ground)
			s.entities.setPendingPlayerRotation(sess, yaw, pitch)
		}
		return
	}
	s.applyPlayerMoveOwned(sess, frontend.Movement{
		X: x, Y: y, Z: z, Yaw: yaw, Pitch: pitch, OnGround: flags&0x01 != 0,
	})
}

// applyPlayerMoveOwned adapts an admitted Java player's actual record to the
// shared movement action used by neutral avatar connections.
func (s *Server) applyPlayerMoveOwned(sess *Session, move frontend.Movement) bool {
	return s.applyPlayerRecordMoveOwned(&sess.playerRecord, move)
}

// finishJavaPlayerMoveOwned retains Java's existing survival/statistics behavior.
// Neutral presence avatars deliberately participate only in movement/visibility.
func (s *Server) finishJavaPlayerMoveOwned(sess *Session, from, move frontend.Movement, at time.Time) {
	entity, half, height := s.playerEntityAndDims(&sess.playerRecord)
	s.finishJavaPlayerMoveFastOwned(sess, from, move, at, sess.dimension(), entity, half, height)
}

func (s *Server) finishJavaPlayerMoveFastOwned(sess *Session, from, move frontend.Movement, at time.Time, d *dimension, entity *Entity, half, height float64) {
	ox, oy, oz, og := from.X, from.Y, from.Z, from.OnGround
	x, y, z, onGround := move.X, move.Y, move.Z, move.OnGround
	// handleMovePlayer's player.move applies the inside-block scan on
	// every accepted move packet — a same-position resend still scans
	// the occupied cells (measured: a teleport echo into lava lands
	// the ignite and the four-damage hit).
	start, end := [3]float64{ox, oy, oz}, [3]float64{x, y, z}
	movement := [3]float64{x - ox, y - oy, z - oz}
	airSweepAll := d != nil && sess.terrain.airBits != 0 &&
		sess.terrain.airSweep(d.w, start, end, max(half, 0.3), max(height, 1.8))
	if !airSweepAll {
		// Contact with a block can reach other players before the fan-out.
		s.completeMovementRunOwned()
	}
	stuck, tracked := s.playerMoveStuckContactWithAir(sess, start, end, movement, airSweepAll)
	if sess.fallDistance != 0 && !airSweepAll && playerFallResetRayHits(d, start, end) {
		s.resetPlayerFallDistance(sess, oy)
	}
	if airSweepAll {
		if sess.state.Load() == StatePlay && !sess.dead && sess.spawned.Load() {
			if entity != nil {
				entity.IsInPowderSnow = false
			}
			beforeFire := sess.fireTicks
			sess.fireTicks = settledPlayerFire(beforeFire, beforeFire)
		}
	} else {
		s.playerInsideBlocksAlong(sess, start, end)
	}
	// Remember a portal crossed in one movement, even if neither the
	// old nor the new standing box overlaps the block at the next tick.
	if !airSweepAll && start != end && !sess.dead && sess.mode() != GameModeSpectator && sess.riding.Load() == 0 && !sess.portalCharge.crossed {
		sess.portalCharge.crossing, sess.portalCharge.crossed = s.playerNetherPortalContact(sess, start, end)
	}
	// ChunkMap.updatePlayerPos re-evaluates the entity map on accepted
	// movement, including rotation alone after a late death return.
	moved := x != ox || y != oy || z != oz
	if !airSweepAll || !s.joinMovementRunOwned(sess, entity, start, end) {
		s.moveRun.entering = nil
		s.refreshMovementTrackingWithEntity(sess, entity)
		// An echo can refine the receiving player's markers after the
		// new center arrives. Only a real step updates the source position
		// and triggers location changes such as Frost Walker.
		s.refreshMovementWaypoints(sess, moved)
	}
	if moved {
		sess.lastPlayerAction = at
		s.frostWalkerStep(sess, x, y, z, onGround)
	}
	sess.setKnownMovement(movement)
	s.awardMoveStats(sess, ox, oy, oz, x, y, z, onGround)
	// Vanilla's entity tick runs physics between move packets: a
	// resting entity settles onto its support and the onGround flag
	// resolves from that collision — so once a tick has elapsed, the
	// flag the jump check reads is support-derived, not the previous
	// packet's claim.
	if at.Sub(sess.lastMoveAt) >= 50*time.Millisecond && !sess.travelGrounded(from) {
		og = s.supportedBelow(sess, ox, oy, oz)
	}
	sess.lastMoveAt = at
	// handleMovePlayer's jump check: the server-side onGround flag was
	// up, the packet reports airborne, and the move rose — that's the
	// client's jump, so jumpFromGround banks the jump stat.
	if og && !onGround && y > oy {
		sess.addCustomStat("jump", 1)
		if mode := sess.mode(); sess.ver.Protocol == ProtocolVersion && (mode == GameModeSurvival || mode == GameModeAdventure) {
			if sess.sprinting {
				sess.addExhaustion(0.2)
			} else {
				sess.addExhaustion(0.05)
			}
		}
	}
	if onGround && sess.fallDistance > 0 {
		s.completeMovementRunOwned()
	}
	if onGround && sess.fallDistance > 0 && sess.extraFallParticles {
		s.emitExtraFallParticles(sess, x, y, z)
	}
	// A dry player can enter water before this move's fall damage check.
	// A wet player keeps the cached contact until the next living tick.
	if !sess.inWater && !sess.dead {
		if !(airSweepAll && d != nil && sess.terrain.stamp.Current(d.w)) {
			if dm := sess.dimension(); dm != nil {
				s.refreshPlayerFallWater(sess, dm.w, insetPlayerFluidBox(cellBox{x - half, y, z - half, x + half, y + height, z + half}), y)
			}
		}
	}
	if y < oy && !sess.inWater {
		// Round each descent before adding it to the double accumulator.
		sess.fallDistance += float64(float32(oy - y))
	}
	if onGround {
		if sess.fallDistance > 0 {
			// Ground vibrations use the distance including the landing
			// move. The listener handles damping for a sneaking player.
			dm := sess.dimension()
			s.emitGameEvent(dm, "hit_ground", x, y, z, sess, "")

			// checkFallDamage hands the support block to fallOn before
			// causeFallDamage — on farmland the trample roll (rand <
			// fallDist-0.5, bbW²·bbH > 0.512) turns it to dirt first; a
			// player always passes the mobGriefing gate. Pose sets the
			// box height (sneak 1.5, else stand 1.8).
			if dm != nil {
				sup := world.Pos{
					X: int(math.Floor(x)),
					Y: int(math.Floor(y - 1e-5)),
					Z: int(math.Floor(z)),
				}
				switch n, _ := blockNameAt(dm, sup); n {
				case "farmland":
					h := 1.8
					if sess.sneaking {
						h = 1.5
					}
					s.farmlandTrample(dm, sup, x, y, z, true,
						0.6*0.6*h, sess.fallDistance)
				case "turtle_egg":
					// TurtleEggBlock.fallOn — a player is never a
					// Zombie, so the landing always rolls
					// destroyEgg(3).
					s.turtleEggDestroy(dm, sup, nil, sess, 3)
				}
			}
			s.applyFallDamage(sess)
		}
		if sess.fallStart || sess.fallDistance != 0 {
			s.resetPlayerFallDistance(sess, y)
		}
		if sess.impulseGraceTicks == 0 {
			sess.impulseImpact = nil
		}
	} else if y > oy {
		sess.fallDistance = 0
		sess.fallStart = false
	}
	if !airSweepAll {
		s.recordPlayerStuckContact(sess, stuck, y, tracked, movement)
		if stuck.honey && !onGround {
			s.applyPlayerHoneySlide(sess, y)
		}
	}
}

// awardMoveStats buckets the travelled distance into the *_one_cm
// counters the way vanilla's checkMovementStatistics does. The 26.2
// branch order measured on the jar: a passenger returns early (its
// distance lands via checkRidingStatistics), then the swimming flag
// (updateSwimming's enter/stay asymmetry — enter only while
// submerged), eyes under water, feet in water, climbable-up,
// grounded sprint/crouch/walk (sprint wins over crouch), fall-flying —
// and every airborne remainder banks fly_one_cm on a 2D XZ leg
// over 25cm — the fly arm ignores dY, so a pure rise banks nothing
// (fall_one_cm lives in causeFallDamage on the landing edge, not
// here). The water arms and the sprint arm also credit food
// exhaustion.
//
// playerBoxCollides tests the player's current pose box against positioned
// block shapes, retaining vanilla's already-colliding-shape exemption.
func (s *Server) playerBoxCollides(sess *Session, ox, oy, oz, nx, ny, nz float64) bool {
	if sess.mode() == GameModeSpectator {
		return false
	}
	half, height := s.playerCollisionDims(&sess.playerRecord)
	return s.playerBoxCollidesInDimension(sess.dimension(), ox, oy, oz, nx, ny, nz, half, height)
}

// playerBoxCollidesIn is the standing-avatar entry point for callers without
// a player record. It consumes block storage, never a transport or session.
func playerBoxCollidesIn(w *world.World, ox, oy, oz, nx, ny, nz float64) bool {
	half, height := playerPoseDims(0)
	return playerBoxCollidesWithDims(w, ox, oy, oz, nx, ny, nz, half, height)
}

// supportedBelow reports whether a thin slab under the player's box
// bottom overlaps collision — the state vanilla's tick-resolved
// onGround flag settles into once physics has had a tick to land the
// entity on its footing.
func (s *Server) supportedBelow(sess *Session, x, y, z float64) bool {
	const half = 0.3
	by := int(math.Floor(y - 1e-4))
	if float64(by+1) < y-1e-4 {
		return false
	}
	for bx := int(math.Floor(x - half)); float64(bx) < x+half; bx++ {
		for bz := int(math.Floor(z - half)); float64(bz) < z+half; bz++ {
			b := sess.world().GetBlock(world.Pos{X: bx, Y: by, Z: bz})
			if !world.NonSolid(b) && !moveNoCollision(b) {
				return true
			}
		}
	}
	return false
}

// moveNoCollision adds the empty-collision-shape blocks the NonSolid
// table doesn't cover: fluids, portals, and the attachables a player
// moves straight through.
func moveNoCollision(b world.Block) bool {
	name, ok := world.StateOwner(b)
	if !ok {
		return false
	}
	switch name {
	case "water", "lava", "bubble_column", "nether_portal", "end_portal",
		"end_gateway", "cobweb", "powder_snow", "light", "structure_void":
		return true
	}
	return strings.HasSuffix(name, "_sign") ||
		strings.HasSuffix(name, "_hanging_sign") ||
		strings.HasSuffix(name, "_banner") ||
		strings.HasSuffix(name, "_button") ||
		strings.HasSuffix(name, "_pressure_plate") ||
		strings.HasSuffix(name, "_sapling") ||
		name == "attached_melon_stem" || name == "attached_pumpkin_stem" ||
		name == "melon_stem" || name == "pumpkin_stem"
}

func (s *Server) awardMoveStats(sess *Session, ox, oy, oz, x, y, z float64, onGround bool) {
	if sess.riding.Load() != 0 {
		return
	}
	dx, dy, dz := x-ox, y-oy, z-oz
	cmXZ := int32(math.Round(math.Sqrt(float64(dx*dx)+float64(dz*dz)) * 100))
	cm3 := int32(math.Round(math.Sqrt(float64(dx*dx)+float64(dy*dy)+float64(dz*dz)) * 100))
	if cmXZ == 0 && cm3 == 0 {
		return
	}
	bx, bz := int(math.Floor(x)), int(math.Floor(z))
	fy, ey := int(math.Floor(y)), int(math.Floor(y+1.62))
	w := sess.world()
	var feetName, eyeName string
	if !sess.terrain.airColumnPair(w, bx, fy, ey, bz) {
		if fb := w.GetBlock(world.Pos{X: bx, Y: fy, Z: bz}); fb != world.Air {
			feetName, _ = world.StateOwner(fb)
		}
		if eb := w.GetBlock(world.Pos{X: bx, Y: ey, Z: bz}); eb != world.Air {
			eyeName, _ = world.StateOwner(eb)
		}
	}
	// Entity.updateSwimming: entering the swim flag needs sprint +
	// eyes under water + water at the feet cell (a shallow sprint
	// stays on the walk_on_water arm); staying in it only needs
	// sprint + water at the feet.
	if sess.swimming {
		sess.swimming = sess.sprinting && feetName == "water"
	} else {
		sess.swimming = sess.sprinting && eyeName == "water" && feetName == "water"
	}
	// Invulnerable players still earn movement stats.
	mode := sess.mode()
	exhaust := mode != GameModeCreative && mode != GameModeSpectator
	switch {
	case sess.swimming:
		sess.addStat(statCustom, customStatSwimOneCm, cm3)
		if exhaust {
			sess.addExhaustion(0.01 * float32(cm3) * 0.01)
		}
	case eyeName == "water":
		sess.addStat(statCustom, customStatWalkUnderWaterOneCm, cm3)
		if exhaust {
			sess.addExhaustion(0.01 * float32(cm3) * 0.01)
		}
	case feetName == "water":
		sess.addStat(statCustom, customStatWalkOnWaterOneCm, cmXZ)
		if exhaust {
			sess.addExhaustion(0.01 * float32(cmXZ) * 0.01)
		}
	case dy > 0 && feetName != "" && blockInTag("climbable", feetName):
		sess.addStat(statCustom, customStatClimbOneCm, int32(math.Round(dy*100)))
	case onGround:
		switch {
		case sess.sprinting:
			sess.addStat(statCustom, customStatSprintOneCm, cmXZ)
			if exhaust {
				sess.addExhaustion(0.1 * float32(cmXZ) * 0.01)
			}
		case sess.sneaking:
			sess.addStat(statCustom, customStatCrouchOneCm, cmXZ)
		default:
			sess.addStat(statCustom, customStatWalkOneCm, cmXZ)
		}
	case sess.fallFlying:
		sess.addStat(statCustom, customStatAviateOneCm, cm3)
	case cmXZ > 25:
		// The fly arm reads only the horizontal leg — a straight
		// rise banks nothing (measured on vanilla).
		sess.addStat(statCustom, customStatFlyOneCm, cmXZ)
	}
}

func badFloat(v float64) bool {
	return v != v || v > 1e308 || v < -1e308
}

const defaultKeepAliveInterval = 15 * time.Second

// startKeepAlive allows one outstanding challenge per connection.
// The returned function stops it before the next protocol phase.
func (sess *Session) startKeepAlive(phase int32) func() {
	stop := sess.runKeepAlive(phase)
	return func() { stop() }
}

// runKeepAlive also returns the last unacknowledged probe when stopped.
// Its delivery signal distinguishes probes sent on the wire from skipped work.
func (sess *Session) runKeepAlive(phase int32) func() *keepAliveProbe {
	every, timeout := sess.server.keepAliveDurations()
	stop := make(chan struct{})
	stopped := make(chan struct{})
	packetID := sess.ids().PlayKeepAliveCB
	if phase == StateConfiguration {
		packetID = sess.ids().ConfigKeepAliveCB
	}
	var pending *keepAliveProbe
	go func() {
		defer close(stopped)
		timer := time.NewTimer(every)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-sess.done:
				return
			case <-timer.C:
				probe := sess.queueKeepAlive(packetID)
				if probe == nil || !sess.waitForKeepAlive(probe, phase, timeout, stop) {
					pending = probe
					return
				}
				timer.Reset(max(0, every-time.Since(probe.queued)))
			}
		}
	}()
	return func() *keepAliveProbe {
		close(stop)
		<-stopped
		if pending != nil {
			select {
			case <-pending.answered:
				return nil
			default:
			}
		}
		return pending
	}
}

func (sess *Session) queueKeepAlive(packetID int32) *keepAliveProbe {
	probe := &keepAliveProbe{
		id: sess.kaNext.Add(1), queued: time.Now(),
		delivered: make(chan struct{}), answered: make(chan struct{}),
	}
	if !sess.keepAlive.CompareAndSwap(nil, probe) {
		return nil
	}
	var body protocol.Buffer
	body.Long(probe.id)
	if err := sess.writePacket(sendPkt{id: packetID, data: body.Bytes(), probe: probe, delivered: probe.delivered}); err != nil {
		sess.keepAlive.CompareAndSwap(probe, nil)
		return nil
	}
	return probe
}

// Only the input reader inspects its buffer. Remember a complete echo
// on this particular challenge before dropping the handler's busy flag.
// The normal ordered handler still checks the token, records latency
// and releases the challenge. No other packet can be acknowledged here.
func (sess *Session) noteBufferedKeepAlive() {
	probe := sess.keepAlive.Load()
	if probe != nil && probe.writing.Load() && !probe.buffered.Load() && sess.state.Load() == StatePlay && sess.pr.BufferedLong(sess.ids().PlayKeepAliveSB, probe.id) {
		probe.buffered.Store(true)
	}
}

func (sess *Session) waitForKeepAlive(probe *keepAliveProbe, phase int32, timeout time.Duration, stop <-chan struct{}) bool {
	defer sess.keepAlive.CompareAndSwap(probe, nil)
	select {
	case <-stop:
		return false
	case <-sess.done:
		return false
	case <-probe.answered:
		return true
	case <-probe.delivered:
	}
	// Work queued in front of the heartbeat is server delay, so it does
	// not consume any of the peer's response window.
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return false
		case <-sess.done:
			return false
		case <-probe.answered:
			return true
		case <-timer.C:
			// A synchronous command may still block the read loop, with
			// the response ready in the socket.
			if sess.busy.Load() != 0 || phase == StatePlay && sess.state.Load() == StatePlay && probe.buffered.Load() {
				timer.Reset(min(timeout, 100*time.Millisecond))
				continue
			}
			if !sess.keepAlive.CompareAndSwap(probe, nil) {
				return true
			}
			sess.server.disconnectKeepAlive(sess, phase, translatable("disconnect.timeout"))
			return false
		}
	}
}

// sendDifficulty syncs the server difficulty and its lock state.
func (s *Server) sendDifficulty(sess *Session) error {
	s.rulesMu.RLock()
	d, locked := s.difficulty, s.difficultyLocked
	s.rulesMu.RUnlock()
	return s.sendDifficultyLocked(sess, d, locked)
}

// Player ability bit masks (clientbound flags).
const (
	abilityFlagFlying = 0x02
)

// abilityFlagsCreative advertises creative mode: invulnerable + may
// fly + instant break. The flying bit itself stays clear until takeoff.
const abilityFlagsCreative = 0x01 | 0x04 | 0x08

// abilityFlagsSpectator advertises spectator mode: invulnerable +
// flying + may fly, no instant break. Measured off an
// adventure-to-spectator /gamemode switch, which answers flags 0x07.
const abilityFlagsSpectator = 0x01 | 0x02 | 0x04

// sendAbilities syncs the game mode's ability flags and player speeds.
// The mode is the player's own, not the server default: /gamemode
// resends this on every switch. Per-mode flags measured off those
// switches: creative 0x0D (plus the flying bit while airborne),
// spectator 0x07, anything else 0x00.
func (s *Server) sendAbilities(sess *Session) error {
	flags := byte(0)
	switch sess.mode() {
	case GameModeCreative:
		flags = abilityFlagsCreative
		if sess.flying {
			flags |= abilityFlagFlying
		}
	case GameModeSpectator:
		flags = abilityFlagsSpectator
	}
	var b protocol.Buffer
	b.Byte(flags)
	b.Float(sess.playerFlyingSpeed())
	b.Float(sess.playerWalkingSpeed())
	return sess.write(sess.ids().PlayAbilitiesCB, b.Bytes())
}

// sendJoinGame captures authoritative fields; the selected profile owns layout.
func (s *Server) sendJoinGame(sess *Session) error {
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	d := sess.dimension()
	dimensionType, err := profile.projectRegistryID("minecraft:dimension_type", d.typeID)
	if err != nil {
		return err
	}
	s.rulesMu.RLock()
	hardcore := s.hardcore
	s.rulesMu.RUnlock()
	sess.modeMu.RLock()
	mode, previousMode := sess.gameMode, sess.prevGameMode
	sess.modeMu.RUnlock()
	if profile.version.Protocol != ProtocolVersion || previousMode < GameModeSurvival || previousMode > GameModeSpectator {
		previousMode = -1
	}
	join := javaJoinGame{
		EntityID:      sess.entityID.Load(),
		Hardcore:      hardcore,
		Dimensions:    []string{dimOverworld, dimEnd, dimNether},
		MaxPlayers:    int32(s.MaxPlayers),
		RespawnScreen: true, DimensionType: dimensionType, Dimension: d.name,
		HashedSeed: hashedSeed(s.worldSeed()), GameMode: mode, PreviousGameMode: byte(previousMode), Flat: d.flat,
		LastDeath:      sess.lastDeathLocation(),
		PortalCooldown: int32(sess.portalCooldownTicks), SeaLevel: d.seaLevel,
		OnlineMode: s.OnlineMode,
		SecureChat: s.secureProfilesRequired(sess.ver.Protocol),
	}
	if sess.ver.Protocol == ProtocolVersion {
		join.ViewDistance = s.advertisedViewDistance()
		join.SimulationDistance = s.advertisedSimulationDistance()
		join.RespawnScreen = !s.gameRuleBool("minecraft:immediate_respawn")
		join.LimitedCrafting = s.gameRuleBool("minecraft:limited_crafting")
	} else {
		join.ViewDistance = int32(s.currentViewDistance())
		join.SimulationDistance = int32(s.currentSimulationDistance())
	}
	return sess.write(sess.ids().PlayJoinGame, profile.encodeJoinGame(join))
}

// sendSyncPos teleports the player to x,y,z. Teleport flags 0 means
// absolute coordinates; each call issues a fresh teleport id (the spawn
// teleport is 1) for the client to confirm.
// syncRelRot are the Relative.ROTATION flags a mount answers with
// (Y_ROT | X_ROT): ServerPlayer.startRiding teleports the rider's own
// connection to the welded seat with zero yaw/pitch masked relative,
// so the client keeps its look while taking the absolute seat.
const syncRelRot = 1<<3 | 1<<4

// syncRelRotDelta are the Relative flags a portal transition sends
// (Relative.ROTATION + Relative.DELTA: Y_ROT, X_ROT, DELTA_X/Y/Z,
// ROTATE_DELTA): the client keeps its rotation (turned by the yaw
// field) and its motion.
const syncRelRotDelta = 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1<<7 | 1<<8

// syncRelPitchDelta are an end portal arrival's Relative flags
// (Relative.DELTA + X_ROT): an absolute yaw, the client's own pitch
// and motion.
const syncRelPitchDelta = 1<<4 | 1<<5 | 1<<6 | 1<<7 | 1<<8

// sendSyncPosRelative sends an absolute position with relative
// rotation (yaw/pitch deltas) and kept motion.
func (s *Server) sendSyncPosRelative(sess *Session, x, y, z float64, dyaw, dpitch float32) error {
	return s.sendSyncPosFlags(sess, x, y, z, dyaw, dpitch, syncRelRotDelta)
}

// sendSyncPosFlags sends a position sync with explicit Relative flags.
func (s *Server) sendSyncPosFlags(sess *Session, x, y, z float64, yaw, pitch float32, flags int32) error {
	id := sess.teleportNext.Add(1) - 1
	if sess.ver.Protocol == ProtocolVersion {
		sess.teleportFrame = sess.locTicks
		sess.teleportTarget = [3]float64{x, y, z}
		// Command teleports have already committed the absolute pose.
		if flags&7 != 0 {
			ax, ay, az, _, _, _ := sess.Pos()
			sess.teleportTarget = [3]float64{ax, ay, az}
		}
	}
	var b protocol.Buffer
	b.VarInt(id)
	b.Double(x)
	b.Double(y)
	b.Double(z)
	b.Double(0)
	b.Double(0)
	b.Double(0)
	b.Float(yaw)
	b.Float(pitch)
	b.Int(flags)
	return sess.write(sess.ids().PlaySyncPos, b.Bytes())
}

func (s *Server) sendSyncPos(sess *Session, x, y, z float64) error {
	_, _, _, yaw, pitch, _ := sess.Pos()
	return s.sendSyncPosFlags(sess, x, y, z, yaw, pitch, 0)
}

// A pending teleport suppresses position and ground claims, including
// the last pre-teleport position still in flight from the client. Retry
// only on a movement packet, using the look before that packet.
func (s *Server) awaitingPlayerTeleport(sess *Session) bool {
	if sess.ver.Protocol != ProtocolVersion || !teleportPending(sess) {
		return false
	}
	if sess.locTicks-sess.teleportFrame > 20 {
		dest := sess.teleportTarget
		_ = s.sendSyncPos(sess, dest[0], dest[1], dest[2])
	}
	return true
}

// SendPlayDisconnect kicks a play-stage session with a plain-text reason.
// The play disconnect payload is an NBT text component; a JSON string
// there fails the client's decode and hides the reason.
func (s *Server) SendPlayDisconnect(sess *Session, reason string) {
	sess.closing.Store(true)
	_ = sess.write(sess.ids().PlayDisconnect, literal(reason).content())
}
