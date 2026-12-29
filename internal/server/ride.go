package server

import (
	"math"
	"math/rand"
	"sort"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// isBoatEntityName reports whether the entity type is one of
// #minecraft:boat — every boat, raft, and chest variant ends in
// _boat or _raft in the registry.
func isBoatEntityName(name string) bool {
	return strings.HasSuffix(name, "_boat") || strings.HasSuffix(name, "_raft")
}

// isMinecartName covers the whole minecart family — the plain cart
// and every container/special variant share AbstractMinecart's
// bounds and dismount scan.
func isMinecartName(name string) bool {
	return name == "minecart" || strings.HasSuffix(name, "_minecart")
}

// entityTagHas reports whether an entity type name belongs to a
// registry tag (minecraft:<name> without the # in callers).
func entityTypeTagHas(tag, name string) bool {
	switch tag {
	case "boat":
		return isBoatEntityName(name)
	}
	return tag == name
}

// mountCap is vanilla's max passenger count per vehicle type.
func mountCap(name string) int {
	switch {
	case isBoatEntityName(name) && vehicleContainerSize(name) > 0:
		return 1
	case isBoatEntityName(name), name == "camel", name == "camel_husk":
		return 2 // Boat.canAddPassenger; camel seats two
	case name == "minecart":
		return 1 // Minecart.interact -> startRiding; container carts open UI instead
	case isSteerableName(name), isEquineName(name), nautilusMount(name):
		return 1
	}
	return 0
}

// isSteerableName is the saddle-gated steerable set — pig, strider
// and happy_ghast mount only when their saddle/harness is on.
func isSteerableName(name string) bool {
	return name == "pig" || name == "strider" || name == "happy_ghast"
}

// isEquineName is the AbstractHorse family — a tamed adult mounts a
// rider bareback (the saddle gates control, not mounting).
func isEquineName(name string) bool {
	switch name {
	case "horse", "zombie_horse", "skeleton_horse",
		"donkey", "mule", "llama", "trader_llama",
		"camel", "camel_husk":
		return true
	}
	return false
}

// mountAllowed is the per-family interact gate: steerables need the
// saddle (SaddleableEntity.isSaddled); equines need Tamed and an
// adult body (a foal's isSaddleable is false and tame-untamed alike
// refuse).
func (s *Server) mountAllowed(name string, e *Entity) bool {
	switch {
	case isBoatEntityName(name) || name == "minecart":
		return true
	case isSteerableName(name):
		return !e.SaddleItem.Empty()
	case nautilusMount(name):
		// A tame adult accepts any rider, including without a saddle.
		return e.tamed && !e.Baby
	case isEquineName(name):
		// doPlayerRide has no tame gate — an adult mounts bareback
		// either way and the untamed case feeds the RunAroundLikeCrazy
		// buck loop. The skeleton horse alone refuses: its mobInteract
		// returns PASS while untamed, so no arm ever reaches the mount.
		// Camel's isTamed() is unconditionally true — any adult mounts.
		if name == "camel" || name == "camel_husk" {
			return !e.Baby
		}
		// TraderLlama.doPlayerRide refuses while the leash points at a
		// wandering_trader — the caravan-lead link pins the mount.
		if name == "trader_llama" {
			if h, ok := s.entities.GetPtr(e.LeashHolder); ok {
				if hn, _ := EntityTypeName(h.Type); hn == "wandering_trader" {
					return false
				}
			}
		}
		return !e.Baby && (e.Tamed || name != "skeleton_horse")
	}
	return false
}

// A saddled nautilus turns toward its controlling rider even while
// game time is frozen. The rider's pitch is halved immediately. Yaw
// closes half of the remaining distance around the shorter arc.
func turnNautilus(veh *Entity, rider int32, yaw, pitch float32) {
	if veh.Dying || !veh.tamed || veh.Baby || veh.SaddleItem.Empty() || len(veh.Passengers) == 0 || veh.Passengers[0] != rider {
		return
	}
	name, _ := EntityTypeName(veh.Type)
	if !nautilusMount(name) {
		return
	}
	veh.Yaw += .5 * wrapDegreesF(yaw-veh.Yaw)
	veh.Pitch = pitch * .5
	veh.HeadYaw = veh.Yaw
}

// rideVehicle handles an entity Interact on a vehicle (vanilla
// Entity.interact → startRiding): a right-click on a boat with a free
// seat mounts the player and fires started_riding. Sneaking passes
// through without mounting, like vanilla's isSecondaryUseActive gate.
func (s *Server) rideVehicle(sess *Session, eid int32, sneaking bool) {
	if sneaking {
		return
	}
	if sess.riding.Load() != 0 {
		return
	}
	s.entities.mu.RLock()
	veh, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || veh.Dying {
		return
	}
	name, ok := EntityTypeName(veh.Type)
	if !ok {
		return
	}
	cap := mountCap(name)
	if cap == 0 || !s.mountAllowed(name, veh) {
		return
	}
	if len(veh.Passengers) >= cap {
		return
	}
	rider := sess.entityID.Load()
	veh.Passengers = append(veh.Passengers, rider)
	// vehicleFirstGood anchors at the mount position — the driver's
	// first move_vehicle measures its delta from here.
	veh.VehAnchor = [3]float64{veh.X, veh.Y, veh.Z}
	// Mirror command and saved mounts. The frozen graph follows the
	// player entity up to the vehicle and validates the return edge.
	if body, ok := s.entities.GetPtr(rider); ok {
		body.Riding = eid
	}
	sess.riding.Store(eid)
	// positionRider seats the rider on mount: the server's player pos
	// is the seat from the first ride tick, so the seat-follow never
	// counts the mount hop as ridden distance. The own-connection
	// answer (rotation-masked sync + live vehicle effects) precedes
	// the set_passengers broadcast; trackers read the render from the
	// broadcast alone.
	_, _, _, yaw, pitch, og := sess.Pos()
	if isEquineName(name) {
		// AbstractHorse.doPlayerRide: setEating(false) +
		// clearStanding() drop flags 0x10/0x20, then the rider's
		// server-side rot is welded to the mount's.
		if veh.EatingHaystack || veh.HorseStanding {
			veh.EatingHaystack = false
			veh.eatingCounter = 0
			veh.HorseStanding = false
			veh.standCounter = 0
			veh.MetaDirty = true
		}
		yaw = veh.Yaw
		pitch = veh.Pitch
	}
	sx, sy, sz := playerSeatPos(veh, sess.entityID.Load(), sess.collisionScale)
	sess.setPos(sx, sy, sz, yaw, pitch, og)
	if sess.ver.Protocol == ProtocolVersion {
		// A successful mount commits the passenger pose in time for the
		// same metadata update as the interaction's Shift release.
		s.setPlayerPose(sess, playerDesiredPose(sess))
	}
	s.sendStartRidingAnswer(sess, veh, sx, sy, sz)
	s.broadcastSetPassengers(veh)
	s.fireStartedRiding(sess)
}

// sendStartRidingAnswer is ServerPlayer.startRiding's answer to the
// mounting rider's own connection (javap offsets 10-85): the seat
// positionRider welded goes out as the rotation-masked position sync
// (PositionMoveRotation(position, ZERO, 0f, 0f), Set.of(ROTATION)),
// then — for a living vehicle — PlayerList.sendActiveEffects ships
// one update_mob_effect per live vehicle effect. set_passengers
// follows in the caller; the tracker pass never repeats it to the
// rider (ServerEntity.sendChanges' passenger filter skips viewers
// whose own membership changed).
func (s *Server) sendStartRidingAnswer(sess *Session, veh *Entity, sx, sy, sz float64) {
	_ = s.sendSyncPosFlags(sess, sx, sy, sz, 0, 0, syncRelRot)
	s.sendVehicleActiveEffects(sess, veh)
}

// sendVehicleActiveEffects is PlayerList.sendActiveEffects: one
// update_mob_effect per live instance, written only down the
// mounting rider's own connection (trackers keep reading the effect
// through entity data and the periodic attribute resend). The packet
// constructor's blend argument is false on this path, so the blend
// bit (0x08) never survives to the rider. Duration is the instance's
// live remaining, -1 for the infinite form. Vanilla's activeEffects
// map is a plain HashMap (javap: Maps.newHashMap in
// LivingEntity.<init>), so its order is unspecified — mc-go walks
// effect ids ascending.
func (s *Server) sendVehicleActiveEffects(sess *Session, veh *Entity) {
	if len(veh.Effects) == 0 {
		return
	}
	ids := make([]int32, 0, len(veh.Effects))
	for id := range veh.Effects {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		inst := veh.Effects[id]
		remaining := int32(inst.expiry - s.clock.count)
		if inst.expiry < 0 {
			remaining = -1
		}
		flags := inst.flags
		if !inst.flagsSet {
			flags = mobEffectFlags(inst.hide)
		}
		var b protocol.Buffer
		b.VarInt(veh.ID)
		b.VarInt(id)
		b.VarInt(inst.amplifier)
		b.VarInt(remaining)
		b.Byte(flags &^ 0x08)
		_ = sess.writeMobEffect776(b.Bytes(), false)
	}
}

// A conversion releases the old seat and boards the replacement before
// its spawn bundle. The rider alone gets both changes immediately.
// Trackers will also get the replacement's list on the next pass.
func (s *Server) updateConvertedPlayerSeat(old, mount, p *Entity) {
	sess := s.sessionByEntityID(p.ID)
	if sess == nil || !sess.riding.CompareAndSwap(old.ID, p.Riding) {
		return
	}
	s.clearRiddenMobEffects(sess, old)
	_ = sess.write(sess.ids().PlaySetPassengers, passengerListBody(old))
	_, _, _, yaw, pitch, ground := sess.Pos()
	x, y, z := s.dismountPos(sess, old, yaw)
	_ = s.sendSyncPosRelative(sess, x, y, z, 0, 0)
	if p.Riding == mount.ID {
		mount.VehAnchor = [3]float64{mount.X, mount.Y, mount.Z}
		x, y, z = playerSeatPos(mount, p.ID, sess.collisionScale)
		_ = s.sendSyncPosFlags(sess, x, y, z, 0, 0, syncRelRot)
		_ = sess.write(sess.ids().PlaySetPassengers, passengerListBody(mount))
		s.pendingSeatChanges[mount.ID] = append(s.pendingSeatChanges[mount.ID], p.ID)
		s.sendVehicleActiveEffects(sess, mount)
	}
	sess.setPos(x, y, z, yaw, pitch, ground)
	p.X, p.Y, p.Z = x, y, z
	p.WeldedPos = nil
}

// detachPlayerVehicle releases the seat and updates its trackers.
func (s *Server) detachPlayerVehicle(sess *Session) *Entity {
	veh := s.releaseSeat(sess)
	if veh != nil {
		s.broadcastSetPassengers(veh)
	}
	return veh
}

func (s *Server) releaseSeat(sess *Session) *Entity {
	vid := sess.riding.Swap(0)
	if vid == 0 {
		return nil
	}
	rider := sess.entityID.Load()
	if entity, ok := s.entities.GetPtr(rider); ok && entity.Riding == vid {
		entity.Riding = 0
	}
	p, ok := s.entities.GetPtr(vid)
	if !ok {
		return nil
	}
	out := p.Passengers[:0]
	for _, pid := range p.Passengers {
		if pid != rider {
			out = append(out, pid)
		}
	}
	p.Passengers = out
	s.clearRiddenMobEffects(sess, p)
	return p
}

// A held shift releases the seat after the flag update. Only the rider
// gets the list immediately. The next tracker pass publishes the exit
// position with its first travel velocity, before settling on support.
func (s *Server) dismountOnInput(sess *Session, effectFrame int64) {
	s.exitPlayerSeat(sess, effectFrame, true)
}

// The player who changed seats receives the list during the action.
// Other viewers see the final passenger list on the tracking pass.
func (s *Server) notifyRiderSeat(sess *Session, veh *Entity) {
	_ = sess.write(sess.ids().PlaySetPassengers, passengerListBody(veh))
	if s.pendingSeatChanges == nil {
		s.pendingSeatChanges = make(map[int32][]int32)
	}
	s.pendingSeatChanges[veh.ID] = append(s.pendingSeatChanges[veh.ID], sess.entityID.Load())
}

func (s *Server) exitPlayerSeat(sess *Session, effectFrame int64, input bool) {
	veh := s.releaseSeat(sess)
	if veh == nil {
		return
	}
	rider := sess.entityID.Load()
	s.notifyRiderSeat(sess, veh)
	_, _, _, yaw, pitch, _ := sess.Pos()
	x, y, z := s.dismountPos(sess, veh, yaw)
	sess.setPos(x, y, z, yaw, pitch, false)
	s.entities.Update(rider, x, y, z, yaw, pitch, false)
	_ = s.sendSyncPosRelative(sess, x, y, z, 0, 0)
	if e, ok := s.entities.GetPtr(rider); ok {
		e.dismountPending = true
		// Shift is handled after the rider's tracker pass. The next pass
		// must publish the exit. A command uses the normal player interval.
		if input {
			e.PosDirty = true
		} else if s.entities.riderTrackedFirst(rider, veh) {
			sess.seatExit = veh.ID
		}
		if s.startPlayerTravelMotionOwned(sess, e, true) && input {
			s.advanceJavaTravelMotionOwned(sess, e, effectFrame)
		}
	}
}

// dismount handles immediate exits such as commands and disconnects.
func (s *Server) dismount(sess *Session) {
	p := s.detachPlayerVehicle(sess)
	if p == nil {
		return
	}
	rider := sess.entityID.Load()
	// removeVehicle pushes the rider to the vehicle's dismount
	// location and syncs it — the rider gets a position packet and
	// trackers see an entity teleport (probe: 0x23 with absolute
	// coordinates).
	_, _, _, yaw, pitch, og := sess.Pos()
	dx, dy, dz := s.dismountPos(sess, p, yaw)
	sess.setPos(dx, dy, dz, yaw, pitch, og)
	s.entities.Update(rider, dx, dy, dz, yaw, pitch, og)
	s.broadcastEntityTeleport(sess, rider, dx, dy, dz, yaw, pitch, og)
	// Dismount played the tracker's absolute role (vanilla's
	// wasRiding condition in ServerEntity.sendChanges selects the
	// absolute and resets teleportDelay), so latch the fresh record:
	// the per-frame player pass measures zero delta from the dismount
	// spot instead of replaying the hop, and the 401-gate periodic
	// clock restarts with the absolute.
	if re, ok := s.entities.GetPtr(rider); ok {
		s.latchSyncBaseline(re)
		re.teleportDelay = 0
	}
	if sess.ver.Protocol == ProtocolVersion {
		// Dismount restores absolute coordinates but keeps the client's
		// rotation and velocity, including a command-initiated exit.
		_ = s.sendSyncPosRelative(sess, dx, dy, dz, 0, 0)
	} else {
		_ = s.sendSyncPos(sess, dx, dy, dz)
	}
}

// Dismount positions are shared by input and command exits. Animal
// families use different reference directions and floor searches.
func (s *Server) dismountPos(sess *Session, veh *Entity, riderYaw float32) (float64, float64, float64) {
	name, _ := EntityTypeName(veh.Type)
	topY := veh.Y + float64(float32(entityBBDims(veh)[1]))
	d := sess.dimension()
	switch {
	case isMinecartName(name):
		return s.directionalDismountPos(d, veh, topY, horizClockwise(horizDir(veh.Yaw)), 0, 1, -1)
	case isBoatEntityName(name):
		pos := s.boatDismountPosition(d, veh, [2]float64{.6, 1.8}, riderYaw)
		return pos[0], pos[1], pos[2]
	case isEquineName(name):
		return s.equineExit(sess, veh)
	case name == "strider":
		return s.striderExit(sess, veh, riderYaw)
	case animalTypes[name]:
		return s.directionalDismountPos(d, veh, topY, horizDir(veh.Yaw), 0)
	}
	return veh.X, topY, veh.Z
}

// passengerAttachY is the y-only half of the attachment table:
// EntityType.Builder.passengerAttachments(float...) declares a seat
// offset of Vec3(0, f, 0). Measured from EntityTypes' 26.2 static
// bootstrap.
var passengerAttachY = map[string]float64{
	"cat": 0.5125, "ocelot": 0.6375, "parrot": 0.4625,
	"minecart": 0.1875, "chest_minecart": 0.1875, "furnace_minecart": 0.1875,
	"hopper_minecart": 0.1875, "tnt_minecart": 0.1875, "spawner_minecart": 0.1875,
	"command_block_minecart": 0.1875,
	"cow":                    1.36875, "mooshroom": 1.36875, "sheep": 1.2375, "pig": 0.86875,
	"goat": 1.1125, "sniffer": 2.09375,
	"donkey": 1.1125, "mule": 1.2125, "horse": 1.44375,
	"skeleton_horse": 1.31875, "zombie_horse": 1.31875,
	"nautilus": 1.1375, "zombie_nautilus": 1.1375,
	"drowned": 2.0125, "husk": 2.075, "zombie": 2.0125, "zombie_villager": 2.125,
	"zombified_piglin": 2, "piglin": 2.0125, "piglin_brute": 2.0125,
	"evoker": 2, "illusioner": 2, "pillager": 2, "vindicator": 2, "witch": 2.2625,
	"enderman": 2.80625, "endermite": 0.2375, "silverfish": 0.2375,
	"ender_dragon": 3, "ghast": 4.0625, "guardian": 0.975, "elder_guardian": 2.350625,
	"hoglin": 1.49375, "zoglin": 1.49375, "phantom": 0.3375, "spider": 0.765,
	"vex": 0.7375, "warden": 3.15,
}

// passengerAttachVec declares the types whose passengerAttachments
// carry a full Vec3 (the yaw-rotated seat offset), measured from the
// same 26.2 bootstrap. happy_ghast's four seats are yaw-quarter
// rotations — seat index 0 rides the declared first point.
var passengerAttachVec = map[string][3]float64{
	"chicken": {0, 0.7, -0.1}, "fox": {0, 0.6375, -0.25},
	"llama": {0, 1.37, -0.3}, "trader_llama": {0, 1.37, -0.3},
	"ravager": {0, 2.2625, -0.0625}, "turtle": {0, 0.55625, -0.25},
	"wolf": {0, 0.81875, -0.0625}, "happy_ghast": {0, 4, 1.7},
}

// passengerAttach is EntityAttachments.getClamped(PASSENGER, 0, yRot)
// before the rotation: the declared seat Vec3 where the type has one,
// the y-only declaration lifted to (0,y,0), else the AT_HEIGHT
// fallback — a single point at the bounding box's full height.
//
// A baby vehicle's dims replace that table: types whose BABY_DIMENSIONS
// declare their own PASSENGER attach use babyPassAttachVec; types whose
// baby dims are type.getDimensions().scale(s) carry the adult attach
// scaled by s (babyDimsScale); every other baby built from fresh
// EntityDimensions.scalable falls back to AT_HEIGHT on the baby box
// (babyDimsTable), with adult·0.5 as the approximation when the baby
// dims were not measured.
func passengerAttach(veh *Entity) [3]float64 {
	point := passengerBaseAttach(veh)
	scale := entityAttachmentScale(veh)
	if scale != 1 {
		for axis := range point {
			point[axis] *= scale
		}
	}
	return point
}

// entityAttachmentScale uses the dimension scale already consumed by a living
// entity frame. Attachment coordinates stay doubles when the float is widened.
func entityAttachmentScale(e *Entity) float64 {
	if e == nil || !e.Living || e.mobCollisionScale == 0 {
		return 1
	}
	return float64(e.mobCollisionScale)
}

// passengerBaseAttach preserves the existing type/age/class point policies.
func passengerBaseAttach(veh *Entity) [3]float64 {
	name, _ := EntityTypeName(veh.Type)
	if veh.Baby {
		if v, ok := babyPassAttachVec[name]; ok {
			return v
		}
		if sc, ok := babyDimsScale[name]; ok {
			a := passengerAttachAdult(name, veh.Type)
			return [3]float64{a[0] * sc, a[1] * sc, a[2] * sc}
		}
		if d, ok := babyDimsTable[name]; ok {
			return [3]float64{0, d[1], 0}
		}
		return [3]float64{0, entityBaseBBDims(veh)[1] * 0.5, 0}
	}
	return passengerAttachAdult(name, veh.Type)
}

// entityBBDims applies the existing baby and armor-stand variants to the
// type's modeled base box. Babies resolve their declared BABY_DIMENSIONS
// (babyDimsTable), the scaled-dims types scale the adult box
// (babyDimsScale), and every other baby uses LivingEntity's ageScale
// factor (adult·0.5).
func entityBBDims(e *Entity) [2]float64 {
	dims := entityBaseBBDims(e)
	if scale := e.mobCollisionScale; scale != 0 && scale != 1 {
		return [2]float64{float64(float32(dims[0]) * scale), float64(float32(dims[1]) * scale)}
	}
	return dims
}

// entityBaseBBDims computes the size before the cached attribute scale.
func entityBaseBBDims(e *Entity) [2]float64 {
	b := mobBounds(e.Type)
	// Cube dimensions use the runtime size, including for baby sulfur
	// cubes. The age multiplier would shrink the same body twice.
	if e.CubeSize > 0 || e.Baby && e.Type == mustEntityType("sulfur_cube") {
		size := float32(cubeSizeOf(e))
		return [2]float64{float64(float32(b[0]) * size), float64(float32(b[1]) * size)}
	}
	if e.Type == mustEntityType("armor_stand") {
		if e.ArmorStandMarker {
			return [2]float64{}
		}
		if e.Small {
			return [2]float64{float64(float32(b[0]) * .5), float64(float32(b[1]) * .5)}
		}
	}
	if e.Baby {
		name, _ := EntityTypeName(e.Type)
		if d, ok := babyDimsTable[name]; ok {
			return d
		}
		if sc, ok := babyDimsScale[name]; ok {
			return [2]float64{b[0] * sc, b[1] * sc}
		}
		return [2]float64{b[0] * 0.5, b[1] * 0.5}
	}
	return b
}

// passengerAttachAdult is the non-baby half of passengerAttach: the
// declared vec, the declared y lifted to (0,y,0), else AT_HEIGHT.
func passengerAttachAdult(name string, typeID int32) [3]float64 {
	if v, ok := passengerAttachVec[name]; ok {
		if measured, ok := entityTypePassengerAttachments[name]; ok {
			return measured
		}
		return v
	}
	if y, ok := passengerAttachY[name]; ok {
		if measured, ok := entityTypePassengerAttachments[name]; ok {
			return measured
		}
		return [3]float64{0, y, 0}
	}
	if isBoatEntityName(name) {
		// AbstractBoat.rideHeight: the seat sits one third of the
		// boat's box height up — 0.1875, which welds riders 0.4125
		// under the boat's own position.
		return [3]float64{0, mobBounds(typeID)[1] / 3, 0}
	}
	return [3]float64{0, mobBounds(typeID)[1], 0}
}

// babyPassAttachVec is the PASSENGER attach declared on BABY_DIMENSIONS
// built via EntityDimensions.scalable+withAttachments (26.2 clinits).
// Types absent here but present in babyDimsScale inherit the adult
// attach scaled; all others fall back to AT_HEIGHT on the baby box.
var babyPassAttachVec = map[string][3]float64{
	"axolotl": {0, 0.1875, 0}, "chicken": {0, 0.375, 0},
	"cow": {0, 0.75, 0}, "mooshroom": {0, 0.75, 0},
	"cat": {0, 0.3125, 0}, "ocelot": {0, 0.3125, 0},
	"goat": {0, 0.53125, 0},
	"pig":  {0, 0.5, 0}, "polar_bear": {0, 0.625, 0},
	"sheep": {0, 0.5625, 0}, "wolf": {0, 0.4375, 0},
	"strider": {0, 0.65625, 0}, "zoglin": {0, 0.875, 0},
	"hoglin": {0, 0.875, 0},
	// dims built as getDimensions→withAttachments→scale: the declared
	// point itself picks up the trailing scale factor.
	"dolphin": {0, 0.203125, 0}, "fox": {0, 0.225, 0},
	"horse": {0, 0.0875, 0}, "skeleton_horse": {0, 0.175, 0},
	"zombie_horse": {0, 0.175, 0}, "llama": {0, 0.125, -0.15},
	"nautilus": {0, 0.25, 0}, "panda": {0, 0.28125, 0},
	"turtle": {0, 0.12, -0.075},
}

// babyDimsScale marks the types whose baby dims come from
// type.getDimensions().scale(s) *without* a withAttachments call —
// the attachments stay on the dims and scale with them. Types that
// call withAttachments replace the attachment set entirely, so their
// undeclared kinds (VEHICLE especially) fall back instead of scaling.
var babyDimsScale = map[string]float64{
	"armadillo": 0.6, "happy_ghast": 0.2375, "armor_stand": 0.5,
}

// babyDimsTable is the (width,height) of BABY_DIMENSIONS built from
// EntityDimensions.scalable — used for the AT_HEIGHT attach fallback
// when a baby vehicle declares no PASSENGER point.
var babyDimsTable = map[string][2]float64{
	"pig": {0.45, 0.45}, "chicken": {0.3, 0.4}, "cow": {0.45, 0.7},
	"mooshroom": {0.45, 0.7}, "sheep": {0.45, 0.65}, "wolf": {0.3, 0.425},
	"cat": {0.3, 0.35}, "ocelot": {0.3, 0.35}, "goat": {0.45, 0.65},
	"rabbit": {0.24, 0.4}, "squid": {0.5, 0.5}, "polar_bear": {0.7, 0.7},
	"strider": {0.45, 0.85}, "zoglin": {0.75, 0.85}, "hoglin": {0.75, 0.85},
	"zombie": {0.49, 0.98}, "drowned": {0.49, 0.98}, "husk": {0.49, 0.98},
	"zombie_villager": {0.49, 0.98}, "zombified_piglin": {0.49, 0.98},
	"piglin": {0.49, 0.98}, "axolotl": {0.375, 0.21},
}

// vehicleAttachY is the rider's own VEHICLE attachment: the point
// Entity.getVehicleAttachmentPoint returns and positionRider subtracts
// from the seat so the rider sits on the mount rather than at its feet.
// EntityType.Builder.ridingOffset(f) declares it as attach(VEHICLE,
// 0, -f, 0); PLAYER and mannequin use Avatar's
// DEFAULT_VEHICLE_ATTACHMENT (0,0.6,0). Undeclared → AT_FEET (0,0,0).
var vehicleAttachY = map[string]float64{
	"allay": -0.04, "vex": -0.04,
	"bogged": 0.7, "drowned": 0.7, "husk": 0.7, "parched": 0.7,
	"parrot": 0.7, "skeleton": 0.7, "stray": 0.7, "zombie_villager": 0.7,
	// Adult riding heights retain the float attachment when widened.
	"piglin":           float64(float32(0.7)),
	"piglin_brute":     float64(float32(0.7)),
	"zombie":           float64(float32(0.7)),
	"zombified_piglin": float64(float32(0.7)),
	"end_crystal":      0.6, "evoker": 0.6, "illusioner": 0.6,
	"pillager": 0.6, "vindicator": 0.6, "mannequin": 0.6,
	"wither_skeleton": 0.875, "giant": 3.75,
	"ghast": -0.5, "happy_ghast": -0.5, "phantom": 0.125,
}

// babyVehicleAttachY is the VEHICLE attach declared on the zombie
// family's BABY_DIMENSIONS — the one set of baby dims that carries an
// explicit VEHICLE point instead of falling back to AT_FEET.
var babyVehicleAttachY = map[string]float64{
	"zombie": 0.1875, "drowned": 0.1875, "husk": 0.1875,
	"zombified_piglin": 0.1875, "piglin": 0.1875,
	"zombie_villager": 0.125,
}

// riderVehicleAttachY is Entity.getVehicleAttachmentPoint for the
// rider: the y component of its VEHICLE attach. A nil rider is a
// player — Avatar.DEFAULT_VEHICLE_ATTACHMENT is (0,0.6,0). Babies use
// their own dims' attach: an explicit baby override, the scaled adult
// attach for babyDimsScale types, else AT_FEET (0) for every
// fresh-scalable baby dims.
func riderVehicleAttachY(rider *Entity) float64 {
	return riderVehicleBaseAttachY(rider) * entityAttachmentScale(rider)
}

func riderVehicleBaseAttachY(rider *Entity) float64 {
	if rider == nil {
		return 0.6
	}
	name, _ := EntityTypeName(rider.Type)
	if rider.Baby {
		if v, ok := babyVehicleAttachY[name]; ok {
			return v
		}
		if sc, ok := babyDimsScale[name]; ok {
			return vehicleAttachY[name] * sc
		}
		return 0
	}
	return vehicleAttachY[name]
}

// passengerSeatPos is positionRider's welded rider position:
// getPassengerRidingPosition() — vehicle pos + rotated PASSENGER
// attach — minus the rider's own VEHICLE attach (mf.accept(entity,
// ridingPos.subtract(attach))). The seat point runs through
// Vec3.yRot(-yRot*DEG2RAD), which sends (x,z) to (x·cos+z·sin,
// z·cos−x·sin). The operation order matches Vec3.add/subtract so the
// emitted doubles are bit-identical to vanilla's; every measured
// VEHICLE attach is (0,y,0), so its x/z terms vanish.
func passengerSeatPos(veh *Entity, rider *Entity) (float64, float64, float64) {
	att := passengerAttach(veh)
	if name, ok := EntityTypeName(veh.Type); ok && isBoatEntityName(name) {
		// AbstractBoat shifts each extra rider laterally — the animal
		// instanceof test covers the breedable set mc-go models.
		animal := false
		if rname, ok := EntityTypeName(rider.Type); ok {
			_, animal = animalFood[rname]
		}
		att[2] = boatSeatZ(veh, rider.ID, animal)
	}
	a := -float64(veh.Yaw) * math.Pi / 180
	sn, cs := math.Sin(a), math.Cos(a)
	rva := riderVehicleAttachY(rider)
	return veh.X + (float64(att[0]*cs) + float64(att[2]*sn)), (veh.Y + att[1]) - rva, veh.Z + (float64(att[2]*cs) - float64(att[0]*sn))
}

// boatSeatZ is AbstractBoat.getPassengerAttachmentPoint's lateral
// offset: a lone rider takes getSinglePassengerXOffset (0 for a plain
// rowboat), and once two or more ride together the front seat sits
// 0.2 ahead of center and each rear seat 0.6 behind; animal riders
// slide a further 0.2 forward. The rider's own index inside
// Passengers decides which seat it occupies.
func boatSeatZ(veh *Entity, riderID int32, animal bool) float64 {
	if len(veh.Passengers) <= 1 {
		return 0
	}
	z := -0.6
	if veh.Passengers[0] == riderID {
		z = 0.2
	}
	if animal {
		z += 0.2
	}
	return z
}

// playerSeatPos is the session-rider half of passengerSeatPos: the
// vehicle's pos + yaw-rotated PASSENGER attach (per-seat for boats)
// minus the player's cached-scale VEHICLE point (0.6 at scale one).
func playerSeatPos(veh *Entity, pid int32, riderScale float32) (float64, float64, float64) {
	att := passengerAttach(veh)
	if name, ok := EntityTypeName(veh.Type); ok && isBoatEntityName(name) {
		att[2] = boatSeatZ(veh, pid, false)
	}
	a := -float64(veh.Yaw) * math.Pi / 180
	sn, cs := math.Sin(a), math.Cos(a)
	if riderScale == 0 {
		riderScale = 1
	}
	vehiclePointY := float64(0.6 * float64(riderScale))
	return veh.X + (float64(att[0]*cs) + float64(att[2]*sn)), veh.Y + att[1] - vehiclePointY, veh.Z + (float64(att[2]*cs) - float64(att[0]*sn))
}

// passengerSeatY is the vehicle's PASSENGER attachment height: the
// declared passengerAttachments offset where an entity type sets one
// (minecart 0.1875), else the AT_HEIGHT fallback half the bounding
// box.
func passengerSeatY(veh *Entity) float64 {
	return passengerAttach(veh)[1]
}

// Pigs try the right side first. A minecart's search direction is
// rotated clockwise, so the first candidate is behind the cart.
func (s *Server) directionalDismountPos(d *dimension, veh *Entity, topY float64, forward [2]int, heights ...int) (float64, float64, float64) {
	right := horizClockwise(forward)
	left := horizOpposite(right)
	back := horizOpposite(forward)
	offsets := [8][2]int{
		right, left,
		{back[0] + right[0], back[1] + right[1]},
		{back[0] + left[0], back[1] + left[1]},
		{forward[0] + right[0], forward[1] + right[1]},
		{forward[0] + left[0], forward[1] + left[1]},
		back, forward,
	}
	bx, by, bz := int(math.Floor(veh.X)), int(math.Floor(veh.Y)), int(math.Floor(veh.Z))
	for _, prefH := range heights {
		for _, off := range offsets {
			mp := world.Pos{X: bx + off[0], Y: by + prefH, Z: bz + off[1]}
			x, z := float64(mp.X)+.5, float64(mp.Z)+.5
			if y, ok := dismountLanding(d, mp, x, z, [2]float64{.6, 1.8}); ok {
				return x, y, z
			}
		}
	}
	return veh.X, topY, veh.Z
}

// dismountLanding looks for a collision top inside the candidate cell.
// An empty cell can rest on the block below only if its shape reaches
// the cell boundary. Fences can extend above that boundary.
func dismountLanding(d *dimension, pos world.Pos, x, z float64, bounds [2]float64) (float64, bool) {
	base := pos.Y
	shape := cellShapeAt(d.w.GetBlock(pos), pos)
	if len(shape) == 0 {
		pos.Y--
		shape = cellShapeAt(d.w.GetBlock(pos), pos)
	}
	top := 0.0
	for _, box := range shape {
		top = max(top, box[4])
	}
	y := float64(pos.Y) + top
	if y < float64(base) || y >= float64(base+1) {
		return 0, false
	}
	half, height := float64(float32(bounds[0]))/2, float64(float32(bounds[1]))
	box := aabb{x - half, y, z - half, x + half, y + height, z + half}
	return y, !blockCollisionIn(d, box)
}

// horizDir is Direction.fromYRot — yaw quarters map to the
// {SOUTH,WEST,NORTH,EAST} 2D index order, returned as an (x,z) step.
func horizDir(yaw float32) [2]int {
	switch int(math.Floor(float64(yaw)/90+0.5)) & 3 {
	case 1:
		return [2]int{-1, 0} // WEST
	case 2:
		return [2]int{0, -1} // NORTH
	case 3:
		return [2]int{1, 0} // EAST
	}
	return [2]int{0, 1} // SOUTH
}

func horizClockwise(d [2]int) [2]int {
	// N->E->S->W->N
	switch d {
	case [2]int{0, -1}:
		return [2]int{1, 0}
	case [2]int{1, 0}:
		return [2]int{0, 1}
	case [2]int{0, 1}:
		return [2]int{-1, 0}
	}
	return [2]int{0, -1}
}

func horizOpposite(d [2]int) [2]int { return [2]int{-d[0], -d[1]} }

// rideTickStep is the per-player-tick riding work vanilla runs in
// ServerPlayer.tick: the rider's position follows the vehicle, and
// while the vehicle is in lava the ride_entity_in_lava distance
// trigger fires against the latched lava-entry position.
func (s *Server) rideTickStep(sess *Session) {
	vid := sess.riding.Load()
	if vid == 0 {
		sess.lavaRideSet = false
		return
	}
	s.entities.mu.RLock()
	veh, ok := s.entities.byID[vid]
	s.entities.mu.RUnlock()
	if !ok || veh.Dying {
		sess.lavaRideSet = false
		sess.riding.Store(0)
		return
	}
	// positionRider seats the rider at the vehicle's PASSENGER
	// attachment minus the rider's VEHICLE attachment (0.6 for a
	// player — EntityType.PLAYER declares vehicleAttachment(0.6)).
	// The PASSENGER point is the declared passengerAttachments offset
	// or the existing type/instance fallback, with consumed scale. A
	// minecart's declared 0.1875 puts the rider at vehY-0.4125.
	sx, sy, sz := playerSeatPos(veh, sess.entityID.Load(), sess.collisionScale)
	ox, oy, oz, yaw, pitch, og := sess.Pos()
	if sess.ver.Protocol == ProtocolVersion {
		turnNautilus(veh, sess.entityID.Load(), yaw, pitch)
	}
	sess.setPos(sx, sy, sz, yaw, pitch, og)
	// positionRider welds the rider ENTITY's record to the seat every
	// tick, not just the session — selectors, damage geometry and the
	// saved pose all read the welded seat. The tracker's passenger
	// branch (ServerEntity.sendChanges' isPassenger path) rebases the
	// delta codec silently and never ships a position packet for a
	// rider, so the weld latches the sync base with no broadcast; the
	// dismount's wasRiding-absolute is the seam that republishes the
	// record.
	if re, ok := s.entities.GetPtr(sess.entityID.Load()); ok {
		if re.X != sx || re.Y != sy || re.Z != sz {
			re.X, re.Y, re.Z = sx, sy, sz
			re.syncPos = [3]float64{sx, sy, sz}
			re.syncInit = true
		}
	}
	s.rideMoveStats(sess, veh, sx-ox, sy-oy, sz-oz)
	if !s.entityInLava(sess, veh) {
		sess.lavaRideSet = false
		return
	}
	if !sess.lavaRideSet {
		sess.lavaRideSet = true
		sess.lavaRidePos = [3]float64{veh.X, veh.Y, veh.Z}
	}
	s.fireRideInLava(sess)
}

// vehicleMoveStat maps a ridden vehicle's type to its *_one_cm
// stat — vanilla's checkRidingStatistics instanceof chain:
// AbstractMinecart, AbstractBoat, Pig, AbstractHorse, Strider,
// HappyGhast, AbstractNautilus; anything else banks nothing.
func vehicleMoveStat(name string) string {
	switch {
	case strings.HasSuffix(name, "minecart"):
		return "minecart_one_cm"
	case isBoatEntityName(name):
		return "boat_one_cm"
	case name == "pig":
		return "pig_one_cm"
	case name == "strider":
		return "strider_one_cm"
	case name == "happy_ghast":
		return "happy_ghast_one_cm"
	case name == "nautilus" || name == "zombie_nautilus":
		return "nautilus_one_cm"
	}
	switch name {
	case "horse", "donkey", "mule", "llama", "trader_llama",
		"camel", "camel_husk", "skeleton_horse", "zombie_horse":
		return "horse_one_cm"
	}
	return ""
}

// rideMoveStats is ServerPlayer.rideTick's checkRidingStatistics: the
// rider's seat-followed delta banks into the vehicle's own distance
// stat at full 3D magnitude, and nothing else.
func (s *Server) rideMoveStats(sess *Session, veh *Entity, dx, dy, dz float64) {
	if s.GameMode == GameModeSpectator {
		return
	}
	name, ok := EntityTypeName(veh.Type)
	if !ok {
		return
	}
	stat := vehicleMoveStat(name)
	if stat == "" {
		return
	}
	cm := int32(math.Round(math.Sqrt(float64(dx*dx)+float64(dy*dy)+float64(dz*dz)) * 100))
	if cm <= 0 {
		return
	}
	sess.addCustomStat(stat, cm)
}

// foodOnAStickType maps each stick item to the steerable entity it
// boosts — FoodOnAStickItem's canInteractWith ctor arg (PIG for
// carrot, STRIDER for warped fungus) — plus its consumeItemDamage,
// the durability the successful boost spends.
var foodOnAStickType = map[string]struct {
	vehicle string
	damage  int32
}{
	"carrot_on_a_stick":        {"pig", 7},
	"warped_fungus_on_a_stick": {"strider", 1},
}

// useFoodOnAStick is FoodOnAStickItem.use: while the packet's hand
// holds a *_on_a_stick and the player controls a saddled steerable
// of the stick's own type (vanilla's getControlledVehicle means the
// first passenger), steerable.boost() rolls DATA_BOOST_TIME to
// rand(841)+140 and the stick takes consumeItemDamage wear,
// transmuting into a fresh fishing_rod when it would break. A use
// that fails any gate falls through to awardStat(ITEM_USED) + PASS —
// the stat is vanilla's own end-of-use award, which the SUCCESS path
// returns before.
func (s *Server) useFoodOnAStick(sess *Session, hand int32) {
	st, slot := sess.stackForHand(hand)
	// pass returns like vanilla's fall-through: ITEM_USED lands,
	// the result is PASS.
	pass := func() {
		sess.addItemStat(statUsed, st.ID, 1)
	}
	vid := sess.riding.Load()
	if vid == 0 {
		pass()
		return
	}
	name, ok := itemNameOf(st.ID)
	if !ok {
		pass()
		return
	}
	stick, ok := foodOnAStickType[name]
	if !ok {
		pass()
		return
	}
	s.entities.mu.RLock()
	veh, ok := s.entities.byID[vid]
	s.entities.mu.RUnlock()
	if !ok || veh.Dying || veh.SaddleItem.Empty() {
		pass()
		return
	}
	vehName, ok := EntityTypeName(veh.Type)
	if !ok || vehName != stick.vehicle {
		pass()
		return
	}
	// Only the controlling passenger's use boosts —
	// Strider.getControllingPassenger is the first rider.
	if len(veh.Passengers) == 0 || veh.Passengers[0] != sess.entityID.Load() {
		pass()
		return
	}
	if veh.Boosting {
		pass()
		return
	}
	veh.Boosting = true
	veh.BoostElapsed = 0
	veh.BoostTimeTotal = 140 + rand.Intn(841)
	veh.MetaDirty = true
	s.hurtAndConvertOnBreak(sess, slot, stick.damage, "fishing_rod", hand)
}

// hurtAndConvertOnBreak is ItemStack.hurtAndConvertOnBreak: the stack
// wears like hurtAndBreak; when the wear empties it, the slot
// transmutes into a fresh count-1 stack of convertName instead of
// going empty — the food-on-a-stick boost's rod conversion.
func (s *Server) hurtAndConvertOnBreak(sess *Session, slot int16, damage int32, convertName string, hand int32) {
	if damage <= 0 || sess.mode() == GameModeCreative {
		return
	}
	sess.invMu.Lock()
	it := sess.inv[slot]
	name, ok := world.ItemName(it.ID)
	maxDmg, dmgOK := damageableItems[name]
	if !ok || !dmgOK {
		sess.invMu.Unlock()
		return
	}
	it.Damage += unbreakingReduce(it, name, damage)
	var broke bool
	if it.Damage >= maxDmg {
		cid, _ := world.ItemID(convertName)
		sess.inv[slot] = ItemStack{ID: cid, Count: 1}
		broke = true
	} else {
		sess.inv[slot] = it
	}
	cur := sess.inv[slot]
	sess.invState.Add(1)
	sess.invMu.Unlock()
	s.fireItemDurabilityChanged(sess, it)
	if broke {
		ev := byte(entityEventBreakMainhand)
		if hand == 1 {
			ev = 48
		}
		s.broadcastEntityEvent(sess.entityID.Load(), ev)
		sess.addItemStat(statBroken, it.ID, 1)
	}
	_ = s.sendContainerSlot(sess, slot, cur)
	if broke {
		s.fireInventoryChanged(sess)
	}
}

// isVehicleEntityName covers every VehicleEntity type — the
// #minecraft:boat family (boats, rafts, chest variants) plus every
// *minecart. These take VehicleEntity.hurtServer damage, not
// LivingEntity damage.
func isVehicleEntityName(name string) bool {
	return isBoatEntityName(name) || strings.HasSuffix(name, "minecart")
}

// vehicleHurt is VehicleEntity.hurtServer: each melee hit flips the
// wobble direction (DATA_ID_HURTDIR flips sign), resets the wobble
// countdown (DATA_ID_HURT = 10), and banks amount*10 into
// DATA_ID_DAMAGE. A hit lands only when the entity is in reach; the
// caller runs the reach gate. When banked damage passes 40 the
// vehicle breaks and drops its item; a player in instabuild
// (creative) instead discards it with no drop — matching vanilla's
// !canDestroy && damage>40 || canDestroy branch (shouldSourceDestroy
// is false for boats and minecarts). SynchedEntityData.set marks
// only entries whose value actually changed, so the dirty pack
// carries just the entries this hit moved.
func (s *Server) vehicleHurt(sess *Session, ep *Entity, amount float32) {
	if ep.VehHurtDir == 0 {
		// DATA_ID_HURTDIR defaults to +1 (defined with value 1);
		// a fresh entity starts there so the first flip reads -1.
		ep.VehHurtDir = 1
	}
	oldTime, oldDamage := ep.VehHurtTime, ep.VehDamage
	ep.VehHurtDir = -ep.VehHurtDir
	ep.VehHurtTime = 10
	ep.VehDamage += float32(amount * 10)
	fields := vehicleHurtDirection
	if ep.VehHurtTime != oldTime {
		fields |= vehicleHurtTime
	}
	if ep.VehDamage != oldDamage {
		fields |= vehicleDamage
	}
	name, _ := EntityTypeName(ep.Type)
	if isBoatEntityName(name) {
		ep.vehicleDirty |= fields
	} else {
		s.broadcastEntityMetadata(ep.ID, ep.vehicleMetadata(fields))
	}
	creative := sess.mode() == GameModeCreative
	switch {
	case !creative && ep.VehDamage > 40:
		s.vehicleDestroy(ep)
	case creative:
		// Instabuild omits the vehicle item, but container removal still
		// spills cargo independently of entity_drops (26.2 wire).
		s.spillVehicleCargo(ep)
		s.entities.Remove(ep.ID)
		s.broadcastEntityRemove([]int32{ep.ID})
	}
}

// Vehicle destruction spills cargo even when entity_drops disables the
// vehicle item. Creative removal takes the separate no-vehicle-item path.
func (s *Server) vehicleDestroy(ep *Entity) {
	s.spillVehicleCargo(ep)
	s.entities.Remove(ep.ID)
	s.broadcastEntityRemove([]int32{ep.ID})
	if !s.gameRuleBool("minecraft:entity_drops") {
		return
	}
	name, ok := EntityTypeName(ep.Type)
	if !ok {
		return
	}
	if itemID, ok := world.ItemID(name); ok {
		s.spawnItemDrop(ep.Dim, world.Pos{
			X: int(math.Floor(ep.X)),
			Y: int(math.Floor(ep.Y)),
			Z: int(math.Floor(ep.Z)),
		}, ItemStack{ID: itemID, Count: 1})
	}
}

// The tracker sees the preceding tick's changes before the next
// decrement. Hurt time and damage can run out on different ticks.
func (e *Entity) decayVehicleHurt() vehicleMetadataFields {
	var fields vehicleMetadataFields
	if e.VehHurtTime > 0 {
		e.VehHurtTime--
		fields |= vehicleHurtTime
	}
	if e.VehDamage > 0 {
		e.VehDamage = max(0, e.VehDamage-1)
		fields |= vehicleDamage
	}
	return fields
}

// A dismount can promote a second player while the world is frozen.
// Resolve the front seat when the boat next ticks. Any release and
// damage decay become part of the same tracker update.
func (s *Server) boatControlTick(e *Entity) {
	e.vehicleDirty |= e.decayVehicleHurt()
	if !e.PaddleL && !e.PaddleR {
		return
	}
	if len(e.Passengers) > 0 {
		if driver, ok := s.entities.GetPtr(e.Passengers[0]); ok && driver.Type == mustEntityType("player") {
			return
		}
	}
	e.setBoatPaddles(false, false)
}

func (s *Server) vehicleTickStep() {
	// Flush any Java player bodies whose base metadata (e.g. NoGravity on
	// join/respawn) became dirty without scanning all player bodies every tick.
	m := s.sessions.snapshot()
	entSeq := s.entities.nextID.Load()
	if m != s.flushHot.lastVehicleMembers {
		s.flushHot.lastVehicleMembers = m
		s.flushHot.lastVehicleEntitySeq = entSeq
		if m != nil {
			for _, entry := range m.entries {
				if id := entry.player.entityID.Load(); id != 0 {
					if ep, ok := s.entities.GetPtr(id); ok && !ep.presenceOnly && ep.hasBaseMetadataChange() {
						s.broadcastEntityMetadata(ep.ID, withEntityBaseMetadata(nil, ep, true))
					}
				}
			}
		}
	} else if prevSeq := s.flushHot.lastVehicleEntitySeq; entSeq != prevSeq {
		s.flushHot.lastVehicleEntitySeq = entSeq
		// Only newly spawned Java player bodies need checking (unbound
		// entities are already walked below).
		if prevSeq < 1 {
			prevSeq = 1
		}
		for id := prevSeq; id < entSeq; id++ {
			if ep, ok := s.entities.GetPtr(id); ok && ep.javaPlayer != nil && !ep.presenceOnly && ep.hasBaseMetadataChange() {
				s.broadcastEntityMetadata(ep.ID, withEntityBaseMetadata(nil, ep, true))
			}
		}
	}
	s.flushHot.baseMetaMu.Lock()
	var dirtyPlayers []int32
	if len(s.flushHot.dirtyPlayerBase) > 0 {
		dirtyPlayers = make([]int32, 0, len(s.flushHot.dirtyPlayerBase))
		for id := range s.flushHot.dirtyPlayerBase {
			dirtyPlayers = append(dirtyPlayers, id)
		}
		clear(s.flushHot.dirtyPlayerBase)
	}
	s.flushHot.baseMetaMu.Unlock()
	for _, id := range dirtyPlayers {
		if ep, ok := s.entities.GetPtr(id); ok && !ep.presenceOnly && ep.hasBaseMetadataChange() {
			s.broadcastEntityMetadata(ep.ID, withEntityBaseMetadata(nil, ep, true))
		}
	}

	// All vehicles, minecarts, boats, and non-player entities live in m.unbound.
	for _, e := range s.entities.unboundTickMembers(nil) {
		ep, ok := s.entities.GetPtr(e.ID)
		if !ok {
			continue
		}
		if !ep.Dying && !ep.Dormant {
			s.flushVehicleMetadata(ep)
		}
		// This existing all-entity pass also covers static families
		// without a mob tracker; earlier family flushes consume the flag.
		// The rocket tracker combines the base flags and the item.
		if !ep.presenceOnly && ep.hasBaseMetadataChange() && !(ep.Type == mustEntityType("firework_rocket") && len(ep.dataSync) != 0) {
			// Minecarts combine base flags with their display and command.
			if kind, _ := EntityTypeName(ep.Type); !isMinecartName(kind) {
				s.broadcastEntityMetadata(ep.ID, withEntityBaseMetadata(nil, ep, true))
			}
		}
		// The boat's ServerEntity also gets its sendChanges walk every
		// world tick, motion or not: a stationary grounded boat answers
		// pairing (tick-0 %60 zero-delta move_entity_pos), ships
		// zero-delta periodics, promotes the settle's onGround flip to
		// an entity_position_sync at the next interval boundary, and
		// resyncs once teleportDelay passes 400 (401 x interval 3 =
		// 1203 ticks after the last absolute). The flush runs before
		// the grounded latch so the summon tick pairs with the flag
		// still false — vanilla's absolute rides the first boundary
		// after the settle's physics move, not the pairing itself. A
		// hurt boat keeps the eager wobble path below, which owns
		// SyncCount for the countdown.
		name, _ := EntityTypeName(ep.Type)
		if name == "minecart" {
			ep.vehicleDirty |= ep.decayVehicleHurt()
			continue
		}
		if isBoatEntityName(name) {
			if !ep.Dying && !ep.Dormant {
				hurt := ep.VehHurtTime > 0 || ep.VehDamage > 0
				if hurt {
					ep.SyncCount++
				} else {
					s.mobSyncFlush(ep)
				}
				if (hurt || ep.PaddleL || ep.PaddleR) && s.mobInSimulationRange(ep) {
					s.boatControlTick(ep)
				}
			}
			if d := s.dimensionByName(ep.Dim); d != nil && !ep.Dying && !ep.Dormant {
				if ep.Riding == 0 && s.mobInSimulationRange(ep) {
					s.boatServerTravel(d, ep)
				}
				s.positionMobPassengers(ep)
			}
			continue
		}
		if fields := ep.decayVehicleHurt(); fields != 0 {
			ep.SyncCount++
			s.broadcastEntityMetadata(ep.ID, ep.vehicleMetadata(fields))
		}
	}
}

// steerableStick inverts foodOnAStickType: the entity type to the
// stick its controlling rider must hold (Pig.getControllingPassenger
// requires CARROT_ON_A_STICK, Strider's WARPED_FUNGUS_ON_A_STICK).
var steerableStick = map[string]string{
	"pig":     "carrot_on_a_stick",
	"strider": "warped_fungus_on_a_stick",
}

// mobRiddenStep is the server half of LivingEntity.aiStep's ridden
// branch: Pig/Strider.getControllingPassenger requires a saddle and a
// first passenger holding the matching food-on-a-stick, and while a
// controlling rider is aboard travelRidden runs — which on a
// dedicated server only welds the vehicle's rotation to the rider
// (tickRidden) and ticks the boost timer; the speed factors
// (pig 0.225, strider 0.55/0.35 suffocating, +1.15·sin boost) apply
// client-side, since vehicle movement is client-authoritative.
func (s *Server) mobRiddenStep(e *Entity, w *world.World) bool {
	name, _ := EntityTypeName(e.Type)
	stick, ok := steerableStick[name]
	if !ok || e.SaddleItem.Empty() || len(e.Passengers) == 0 || e.Dying {
		return false
	}
	rs := s.sessionByEntityID(e.Passengers[0])
	if rs == nil {
		return false
	}
	// Player.isHolding checks both hands.
	if n, _ := itemNameOf(rs.heldStack().ID); n != stick {
		if n, _ := itemNameOf(rs.stackAt(slotOffhand).ID); n != stick {
			return false
		}
	}
	// baseTick's fluid interaction pushes the current into the delta
	// regardless of who drives the travel input; a strider's own
	// suffocation bookkeeping keeps running while ridden — it flips
	// the 0.55/0.35 client-side speed factor and re-arms the
	// attribute resend.
	bounds := entityBBDims(e)
	_, _, lavaDepth, _ := entityFluidTick(w, s.dims[e.Dim], e, bounds[0]/2, bounds[1])
	if name == "strider" {
		s.mobStriderWarmStep(e, w, lavaDepth > 0)
	}
	// ItemBasedSteering.tickBoost rides tickRidden: while a
	// controlling rider is aboard, boostTime counts up to the
	// synced total and then clears the boosting flag.
	if e.Boosting {
		e.BoostElapsed++
		if e.BoostElapsed > e.BoostTimeTotal {
			e.Boosting = false
		}
	}
	e.NeedsSync = true
	_, _, _, ryaw, rpitch, _ := rs.Pos()
	e.Yaw = ryaw
	e.Pitch = rpitch * 0.5
	e.HeadYaw = e.Yaw
	// canSimulateMovement is false for a player-controlled vehicle:
	// Entity.isLocalInstanceAuthoritative inverts
	// isClientAuthoritative, which a Player passenger makes true —
	// so travelRidden skips setSpeed+travel and zeroes the delta.
	// The ridden steerable freezes mid-air until the driver's
	// serverbound move_vehicle packets carry its position.
	e.MotionX, e.MotionY, e.MotionZ = 0, 0, 0
	return true
}

// boatGroundedAt reports whether a solid top sits directly under the
// boat's bounding-box bottom — the reading vanilla's vertical-collision
// onGround flag settles into once a spawned boat has had a tick to land.
func boatGroundedAt(w *world.World, e *Entity) bool {
	const half = 1.375 / 2
	by := int(math.Floor(e.Y - 1e-4))
	if float64(by+1) < e.Y-1e-4 {
		return false
	}
	for bx := int(math.Floor(e.X - half)); float64(bx) < e.X+half; bx++ {
		for bz := int(math.Floor(e.Z - half)); float64(bz) < e.Z+half; bz++ {
			b := w.GetBlock(world.Pos{X: bx, Y: by, Z: bz})
			if !world.NonSolid(b) && !moveNoCollision(b) {
				return true
			}
		}
	}
	return false
}

// entityInLava reports whether any block under the entity's bounding
// box is lava — vanilla's Entity.isInLava (fluidHeight on lava > 0).
func (s *Server) entityInLava(sess *Session, e *Entity) bool {
	return entityInLavaWorld(sess.world(), e)
}

// railBlockNames is BaseRailBlock.isRail's block set — a minecart on
// any of these takes moveAlongTrack, not comeOffTrack.
var railBlockNames = map[string]bool{
	"rail": true, "powered_rail": true, "detector_rail": true,
	"activator_rail": true,
}

// minecartTickStep is OldMinecartBehavior.tick — the 26.2 default
// (MINECART_IMPROVEMENTS is not in the default flag set): applyGravity
// pulls dy by 0.04 in air or 0.005 in water. The cart takes
// moveAlongTrack when its block pos
// (or the block below) is a rail and comeOffTrack otherwise, the yaw
// tail chases the displacement, and pushAndPickupEntities closes the
// tick.
func (s *Server) minecartTickStep() {
	carts := s.entities.tickMembers(func(e *Entity) bool {
		name, ok := EntityTypeName(e.Type)
		return ok && isMinecartName(name)
	})
	for _, e := range carts {
		name, _ := EntityTypeName(e.Type)
		ep, ok := s.entities.GetPtr(e.ID)
		if !ok || ep.Dying {
			continue
		}
		if name == "command_block_minecart" {
			if ep.Dormant || !s.mobInSimulationRange(ep) {
				continue
			}
			ep.TickCount++
		}
		s.advanceMinecart(ep, name, true)
	}
}

// Frozen player mounts share the same track physics, but their tracker
// has already run on this frame. Leave its next interval intact.
func (s *Server) advanceMinecart(ep *Entity, name string, track bool) {
	if ordinaryVehicle(name) && ep.ExtraNBT != nil {
		ep.ExtraNBT["HasTicked"] = int8(0)
	}
	w := s.dimWorld(ep.Dim)
	ox, oz := ep.X, ep.Z
	var before minecartTrackStep
	if s.MinecartImprovements {
		before = minecartTrackState(ep)
	}
	ep.MotionY -= ep.cartGravity()
	// getCurrentBlockPosOrRailBelow: the rail can sit at the cart's
	// own block pos or one block below.
	fx, fz := int(math.Floor(ep.X)), int(math.Floor(ep.Z))
	fy := int(math.Floor(ep.Y))
	railPos := world.Pos{X: fx, Y: fy, Z: fz}
	rb := w.GetBlock(railPos)
	ron, _ := world.StateOwner(rb)
	if !railBlockNames[ron] {
		railPos.Y--
		rb = w.GetBlock(railPos)
		ron, _ = world.StateOwner(rb)
	}
	if railBlockNames[ron] {
		shape, _ := world.StateProperty(rb, "shape")
		powered, _ := world.StateProperty(rb, "powered")
		s.minecartOnRail(ep, w, railPos, ron, shape, powered)
		if ron == "activator_rail" && powered == "true" {
			if name == "command_block_minecart" {
				s.commandMinecartActivate(ep)
			} else {
				s.minecartActivatorHit(ep)
			}
		}
	} else {
		s.minecartOffRail(ep)
	}
	// An entity-bound command can remove its own cart during activation.
	if _, exists := s.entities.GetPtr(ep.ID); !exists {
		return
	}
	s.minecartYawTail(ep, ox, oz)
	s.minecartPushPickup(ep, name)
	// positionRider: every non-player passenger rides welded to
	// the seat attachment — x/z = the cart's, y = +0.1875
	// (villagers and wandering traders sit at the lowered 0.0).
	for _, pid := range ep.Passengers {
		rp, ok := s.entities.GetPtr(pid)
		if !ok {
			continue
		}
		rname, _ := EntityTypeName(rp.Type)
		if rname == "player" {
			continue
		}
		seat := 0.1875
		if rname == "villager" || rname == "wandering_trader" {
			seat = 0
		}
		if rp.X != ep.X || rp.Z != ep.Z || rp.Y != ep.Y+seat {
			rp.X, rp.Z = ep.X, ep.Z
			rp.Y = ep.Y + seat
			rp.PosDirty = true
			rp.NeedsSync = true
			s.mobSyncFlush(rp)
		}
	}
	if s.MinecartImprovements {
		ep.recordMinecartTrackStep(before)
	}
	if track {
		s.mobSyncFlush(ep)
	}
}

// minecartOffRail moves a cart against the swept block shapes.
// Ground drag applies before the move. Air drag applies after it.
func (s *Server) minecartOffRail(e *Entity) {
	d := s.dimensionByName(e.Dim)
	if d == nil {
		return
	}
	limit := .4
	if e.cartInWater {
		limit = .2
	}
	v := [3]float64{min(limit, max(-limit, e.MotionX)), e.MotionY, min(limit, max(-limit, e.MotionZ))}
	if e.Grounded {
		for i := range v {
			v[i] *= .5
		}
	}
	s.moveServerVehicle(d, e, v, false)
	if !e.Grounded {
		const drag = float64(float32(.95))
		e.MotionX *= drag
		e.MotionY *= drag
		e.MotionZ *= drag
	}
}

// minecartYawTail is tick()'s rotation tail, shared by the on- and
// off-rail branches: pitch zeroed, then the yaw chases
// atan2(zo-z, xo-x)*180/pi — the NEGATED displacement (a +X slide
// gives 180, not 90) — with the flip added only while moving, then
// the 170-degree wrap-flip every tick, then frem-360 normalization.
// ox/oz are the cart's position at tick start (xo/zo).
func (s *Server) minecartYawTail(ep *Entity, ox, oz float64) {
	ep.Pitch = 0
	mx, mz := ox-ep.X, oz-ep.Z
	if float64(mx*mx)+float64(mz*mz) > 0.001 {
		ep.Yaw = float32(mthAtan2(mz, mx) * 180 / math.Pi)
		if ep.CartFlipped {
			ep.Yaw += 180
		}
	}
	delta := ep.Yaw - ep.CartYawO
	for delta > 180 {
		delta -= 360
	}
	for delta < -180 {
		delta += 360
	}
	if delta < -170 || delta >= 170 {
		ep.Yaw += 180
		ep.CartFlipped = !ep.CartFlipped
	}
	ep.Pitch = float32(math.Mod(float64(ep.Pitch), 360))
	ep.Yaw = float32(math.Mod(float64(ep.Yaw), 360))
	ep.CartYawO = ep.Yaw
}

// railVec is AbstractMinecart.EXITS' Vec3i — an exit offset relative
// to the rail block; a nonzero y marks the DOWNHILL exit (the cart
// steps y+=that when it crosses into the exit's block).
type railVec struct{ x, y, z int }

// railExits is AbstractMinecart.EXITS verbatim (javap static init).
func railExits(shape string) (railVec, railVec, bool) {
	switch shape {
	case "north_south":
		return railVec{0, 0, -1}, railVec{0, 0, 1}, true
	case "east_west":
		return railVec{-1, 0, 0}, railVec{1, 0, 0}, true
	case "ascending_east":
		return railVec{-1, -1, 0}, railVec{1, 0, 0}, true
	case "ascending_west":
		return railVec{-1, 0, 0}, railVec{1, -1, 0}, true
	case "ascending_north":
		return railVec{0, 0, -1}, railVec{0, -1, 1}, true
	case "ascending_south":
		return railVec{0, -1, -1}, railVec{0, 0, 1}, true
	case "south_east":
		return railVec{0, 0, 1}, railVec{1, 0, 0}, true
	case "south_west":
		return railVec{0, 0, 1}, railVec{-1, 0, 0}, true
	case "north_west":
		return railVec{0, 0, -1}, railVec{-1, 0, 0}, true
	case "north_east":
		return railVec{0, 0, -1}, railVec{1, 0, 0}, true
	}
	return railVec{}, railVec{}, false
}

// cartTrackPoint is OldMinecartBehavior.getPos(x,y,z): the point on
// the rail's track line under (x,y,z), with the rail surface 0.0625
// above the block bottom and slope interpolation through the
// (a2y-a1y)*2 term. Returns ok=false when no rail sits under the
// position (own block or the one below).
func cartTrackPoint(w *world.World, x, y, z float64) (float64, float64, float64, bool) {
	fx, fy, fz := int(math.Floor(x)), int(math.Floor(y)), int(math.Floor(z))
	if on, _ := world.StateOwner(w.GetBlock(world.Pos{X: fx, Y: fy - 1, Z: fz})); railBlockNames[on] {
		fy--
	}
	rb := w.GetBlock(world.Pos{X: fx, Y: fy, Z: fz})
	ron, _ := world.StateOwner(rb)
	if !railBlockNames[ron] {
		return 0, 0, 0, false
	}
	shape, _ := world.StateProperty(rb, "shape")
	e1, e2, ok := railExits(shape)
	if !ok {
		return 0, 0, 0, false
	}
	// The y anchors ride from the downhill exit's rail surface to the
	// uphill exit's: for a slope the downhill exit (e.y=-1) sits at
	// this block's surface (fy+0.0625) and the uphill exit one block
	// higher (fy+1.0625); flat shapes anchor flat. Vanilla's dip to
	// fy-0.4375 predicted by the raw e.y*0.5 anchors does NOT happen
	// live — a cart climbing an ascending rail banks smoothly from
	// -59.9375 to -58.9375 and never leaves the rail's own floor y.
	slope := e1.y != 0 || e2.y != 0
	a1y := float64(fy) + 0.0625 + float64(e1.y)
	a2y := float64(fy) + 0.0625 + float64(e2.y)
	if slope {
		a1y += 1
		a2y += 1
	}
	a1x := float64(fx) + 0.5 + float64(e1.x)*0.5
	a1z := float64(fz) + 0.5 + float64(e1.z)*0.5
	a2x := float64(fx) + 0.5 + float64(e2.x)*0.5
	a2z := float64(fz) + 0.5 + float64(e2.z)*0.5
	dx, dy, dz := a2x-a1x, a2y-a1y, a2z-a1z
	var t float64
	switch {
	case dx == 0:
		t = z - float64(fz)
	case dz == 0:
		t = x - float64(fx)
	default:
		t = (float64((x-a1x)*dx) + float64((z-a1z)*dz)) * 2
	}
	return a1x + float64(dx*t), a1y + float64(dy*t), a1z + float64(dz*t), true
}

// minecartOnRail is OldMinecartBehavior.moveAlongTrack (javap): the
// cart's velocity is projected onto the rail's exit-to-exit axis, the
// position snapped onto the same line, the move runs axis-clamped to
// getMaxSpeed (0.75x when ridden), the cart steps down onto the
// downhill neighbor when crossing a block edge, applyNaturalSlowdown
// scales (f,0,f), getPos re-reads the track point to bank y and
// convert the height change into speed, the delta re-points along
// the entered block's offset, and a powered powered_rail boosts
// (or a dead one brakes). A player rider's lastClientMoveIntent
// nudges a slow cart (+intent*0.001 when |v|^2<0.01) and suppresses
// the unpowered-rail brake that tick.
// moveIntentVec is Entity.getInputVector((x,0,z), 1.0, yawDeg):
// input axes rotate into world space by the rider's view yaw.
func moveIntentVec(x, z, yawDeg float64) (float64, float64) {
	l := float64(x*x) + float64(z*z)
	if l < 1e-7 {
		return 0, 0
	}
	if l > 1 {
		n := math.Sqrt(l)
		x, z = x/n, z/n
	}
	angle := float64(float32(yawDeg) * float32(math.Pi/180))
	sn, cs := float64(mthSin(angle)), float64(mthCos(angle))
	return float64(x*cs) - float64(z*sn), float64(z*cs) + float64(x*sn)
}

func (s *Server) minecartOnRail(ep *Entity, w *world.World, bp world.Pos, railName, shape, powered string) {
	mx0, my0, mz0 := ep.X, ep.Y, ep.Z
	_, pos0y, _, pos0ok := cartTrackPoint(w, ep.X, ep.Y, ep.Z)
	ty := float64(bp.Y)
	flag := railName == "powered_rail" && powered == "true"
	flag1 := railName == "powered_rail" && powered != "true"
	slope := 0.0078125
	inWater := s.mobInWater(ep)
	if inWater {
		slope *= 0.2
	}
	switch shape {
	case "ascending_east":
		ep.MotionX -= slope
		ty++
	case "ascending_west":
		ep.MotionX += slope
		ty++
	case "ascending_north":
		ep.MotionZ += slope
		ty++
	case "ascending_south":
		ep.MotionZ -= slope
		ty++
	}
	e1, e2, ok := railExits(shape)
	if !ok {
		return
	}
	dx := float64(e2.x - e1.x)
	dz := float64(e2.z - e1.z)
	dl := math.Hypot(dx, dz)
	if dl == 0 {
		dl = 1
	}
	if float64(ep.MotionX*dx)+float64(ep.MotionZ*dz) < 0 {
		dx, dz = -dx, -dz
	}
	spd := math.Min(2, math.Hypot(ep.MotionX, ep.MotionZ))
	ep.MotionX = spd * dx / dl
	ep.MotionZ = spd * dz / dl
	// Player intent kick: first passenger a player with live input
	// and the cart near-stopped -> delta += intent*0.001 and the
	// unpowered brake is skipped this tick.
	brake := flag1
	if len(ep.Passengers) > 0 {
		if rs := s.sessionByEntityID(ep.Passengers[0]); rs != nil {
			_, _, _, ryaw, _, _ := rs.Pos()
			ix, iz := moveIntentVec(float64(rs.moveInputX), float64(rs.moveInputZ), float64(ryaw))
			if float64(ix*ix)+float64(iz*iz) > 0 && float64(ep.MotionX*ep.MotionX)+float64(ep.MotionZ*ep.MotionZ) < 0.01 {
				ep.MotionX += float64(ix * 0.001)
				ep.MotionZ += float64(iz * 0.001)
				brake = false
			}
		}
	}
	// unpowered powered_rail brakes: <0.03 stops dead, else halves.
	if brake {
		if h := math.Hypot(ep.MotionX, ep.MotionZ); h < 0.03 {
			ep.MotionX, ep.MotionY, ep.MotionZ = 0, 0, 0
		} else {
			ep.MotionX *= 0.5
			ep.MotionZ *= 0.5
		}
	}
	// The track snap: position lands on the exit-to-exit line at the
	// parameter t measured along it (raw axis offset for straight
	// rails, dot*2 for curves), y = the rail block's y (+1 when the
	// rail itself ascends).
	a1x := float64(bp.X) + 0.5 + float64(e1.x)*0.5
	a1z := float64(bp.Z) + 0.5 + float64(e1.z)*0.5
	a2x := float64(bp.X) + 0.5 + float64(e2.x)*0.5
	a2z := float64(bp.Z) + 0.5 + float64(e2.z)*0.5
	tdx, tdz := a2x-a1x, a2z-a1z
	var t float64
	switch {
	case tdx == 0:
		t = ep.Z - float64(bp.Z)
	case tdz == 0:
		t = ep.X - float64(bp.X)
	default:
		t = (float64((ep.X-a1x)*tdx) + float64((ep.Z-a1z)*tdz)) * 2
	}
	ep.X = a1x + float64(tdx*t)
	ep.Z = a1z + float64(tdz*t)
	ep.Y = ty
	// move(SELF, (clamp(adj*vx,-ms,ms), 0, clamp(adj*vz,-ms,ms))).
	adj := 1.0
	if len(ep.Passengers) > 0 {
		adj = 0.75
	}
	ms := 0.4
	if inWater {
		ms = 0.2
	}
	mx := math.Max(-ms, math.Min(ms, adj*ep.MotionX))
	mz := math.Max(-ms, math.Min(ms, adj*ep.MotionZ))
	if mx != 0 && !s.entityBoxCollides(w, ep.X+mx, ep.Y, ep.Z, 0.49, 0.7) {
		ep.X += mx
	}
	if mz != 0 && !s.entityBoxCollides(w, ep.X, ep.Y, ep.Z+mz, 0.49, 0.7) {
		ep.Z += mz
	}
	// The downhill-exit step: when the post-move block offset equals
	// a nonzero-y exit, y picks that exit's offset (a descending
	// rail hands the cart to the lower block's rail).
	efx, efz := int(math.Floor(ep.X))-bp.X, int(math.Floor(ep.Z))-bp.Z
	if e1.y != 0 && efx == e1.x && efz == e1.z {
		ep.Y += float64(e1.y)
	} else if e2.y != 0 && efx == e2.x && efz == e2.z {
		ep.Y += float64(e2.y)
	}
	// applyNaturalSlowdown: multiply (f,0,f), 0.96 unridden / 0.997
	// ridden — y is zeroed outright — then water drags x0.95.
	f := 0.96
	if len(ep.Passengers) > 0 {
		f = 0.997
	}
	ep.MotionX *= f
	ep.MotionY = 0
	ep.MotionZ *= f
	if inWater {
		ep.MotionX *= 0.95
		ep.MotionZ *= 0.95
	}
	// The post-move getPos: the track point at the new pos banks the
	// cart's y onto the rail surface; the height delta between the
	// pre- and post-move track points converts to speed at 0.05 per
	// block (downhill accelerates, uphill brakes).
	_, p1y, _, p1ok := cartTrackPoint(w, ep.X, ep.Y, ep.Z)
	if pos0ok && p1ok {
		drop := float64((pos0y - p1y) * 0.05)
		if h := math.Hypot(ep.MotionX, ep.MotionZ); h > 0 {
			k := (h + drop) / h
			ep.MotionX *= k
			ep.MotionZ *= k
		}
		ep.Y = p1y
	}
	// Crossing the rail block's boundary re-points the whole delta at
	// the entered block's offset (curves turn the cart).
	nfx, nfz := int(math.Floor(ep.X)), int(math.Floor(ep.Z))
	if nfx != bp.X || nfz != bp.Z {
		h := math.Hypot(ep.MotionX, ep.MotionZ)
		ep.MotionX = h * float64(nfx-bp.X)
		ep.MotionZ = h * float64(nfz-bp.Z)
	}
	// A powered powered_rail boosts +0.06 along the motion while the
	// cart is moving; stopped carts get a 0.02 kick AWAY from a solid
	// conductor side (the classic stop-block release).
	if flag {
		if h := math.Hypot(ep.MotionX, ep.MotionZ); h > 0.01 {
			ep.MotionX += float64(ep.MotionX / h * 0.06)
			ep.MotionZ += float64(ep.MotionZ / h * 0.06)
		} else {
			ndx, ndz := ep.MotionX, ep.MotionZ
			switch shape {
			case "east_west":
				if !world.NonSolid(w.GetBlock(world.Pos{X: bp.X - 1, Y: bp.Y, Z: bp.Z})) {
					ndx = 0.02
				} else if !world.NonSolid(w.GetBlock(world.Pos{X: bp.X + 1, Y: bp.Y, Z: bp.Z})) {
					ndx = -0.02
				}
			case "north_south":
				if !world.NonSolid(w.GetBlock(world.Pos{X: bp.X, Y: bp.Y, Z: bp.Z - 1})) {
					ndz = 0.02
				} else if !world.NonSolid(w.GetBlock(world.Pos{X: bp.X, Y: bp.Y, Z: bp.Z + 1})) {
					ndz = -0.02
				}
			}
			ep.MotionX, ep.MotionZ = ndx, ndz
		}
	}
	if ep.X != mx0 || ep.Y != my0 || ep.Z != mz0 {
		ep.PosDirty = true
		ep.NeedsSync = true
	}
}

// minecartActivatorHit is Minecart.activateMinecart for a plain cart
// on a powered activator rail: riders eject, and when the hurt
// cooldown is down the cart takes the same hurtDir flip, 10-tick
// hurtTime and 50 damage a hit applies (VehicleEntity.markHurt).
func (s *Server) minecartActivatorHit(ep *Entity) {
	if len(ep.Passengers) > 0 {
		var mobs []int32
		var riders []*Session
		for _, pid := range ep.Passengers {
			if sess := s.sessionByEntityID(pid); sess != nil && sess.riding.Load() == ep.ID {
				riders = append(riders, sess)
				continue
			}
			if rp, ok := s.entities.GetPtr(pid); ok {
				rp.Riding = 0
				// Entity.removePassenger arms a 60-tick
				// boardingCooldown on the departing rider.
				rp.BoardingCooldown = 60
				mobs = append(mobs, pid)
			}
		}
		ep.Passengers = ep.Passengers[:0]
		// An ejected mob dismounts at the vehicle's position — the
		// cart's own Pos, not the welded seat.
		for _, pid := range mobs {
			if rp, ok := s.entities.GetPtr(pid); ok {
				rp.X, rp.Y, rp.Z = ep.X, ep.Y, ep.Z
				rp.PosDirty = true
				rp.NeedsSync = true
				s.mobSyncFlush(rp)
			}
		}
		if len(riders) == 0 {
			s.broadcastSetPassengers(ep)
		}
		for _, sess := range riders {
			// The passenger sees its exit immediately. Other trackers
			// receive one empty seat list before the first hurt update.
			if sess.ver.Protocol == ProtocolVersion {
				s.dismountOnInput(sess, sess.effectNow())
			} else {
				s.dismount(sess)
			}
		}
	}
	if ep.VehHurtTime == 0 {
		if ep.VehHurtDir == 0 {
			ep.VehHurtDir = 1
		}
		ep.VehHurtDir = -ep.VehHurtDir
		ep.VehHurtTime = 10
		ep.VehDamage = 50
		ep.vehicleDirty |= vehicleHurtTime | vehicleHurtDirection | vehicleDamage
	}
}

// minecartPushPickup is pushAndPickupEntities — the tail of
// OldMinecartBehavior.tick running for every cart every tick: the
// sweep box is the cart's bounding box inflated 0.2 on x/z only.
// A rideable (plain) minecart moving at horizontal speed²>=0.01
// pushes players, iron golems, other carts and any passenger aside
// and PICKS UP every other pushable entity (startRiding); a
// stationary or non-rideable cart only answers cart-vs-cart pushes.
func (s *Server) minecartPushPickup(ep *Entity, name string) {
	moving := name == "minecart" &&
		float64(ep.MotionX*ep.MotionX)+float64(ep.MotionZ*ep.MotionZ) >= 0.01
	overlaps := func(ox, oy, oz, ow, oh float64) bool {
		return math.Abs(ox-ep.X) < 0.69+ow/2 &&
			math.Abs(oz-ep.Z) < 0.69+ow/2 &&
			oy < ep.Y+0.7 && ep.Y < oy+oh
	}
	hasPassenger := func(id int32) bool {
		for _, p := range ep.Passengers {
			if p == id {
				return true
			}
		}
		return false
	}
	for _, o := range s.entities.All() {
		if o.ID == ep.ID || o.Dim != ep.Dim || o.Riding == ep.ID ||
			hasPassenger(o.ID) {
			continue
		}
		oname, _ := EntityTypeName(o.Type)
		isCart := isMinecartName(oname)
		if !moving {
			// The stationary branch only does cart-vs-cart.
			if !isCart {
				continue
			}
		} else if !(isCart || (o.Living && o.Health > 0)) {
			// pushableBy: non-pushable entities (items, orbs) skip.
			continue
		}
		ow, oh := entityBBDims(&o)[0], entityBBDims(&o)[1]
		if !overlaps(o.X, o.Y, o.Z, ow, oh) {
			continue
		}
		if moving && !isCart && oname != "iron_golem" &&
			len(ep.Passengers) == 0 && o.Riding == 0 && o.BoardingCooldown <= 0 {
			// startRiding: the moving cart scoops the mob onto its
			// seat (the attachment point at vehY+0.1875).
			if op, ok := s.entities.GetPtr(o.ID); ok {
				op.Riding = ep.ID
				op.X, op.Z = ep.X, ep.Z
				op.Y = ep.Y + 0.1875
				op.WeldedPos = &[3]float64{op.X, op.Y, op.Z}
				ep.Passengers = append(ep.Passengers, o.ID)
				op.PosDirty = true
				op.NeedsSync = true
				s.mobSyncFlush(op)
				s.broadcastSetPassengers(ep)
			}
			continue
		}
		if isCart {
			// e.push(cart) resolves to AbstractMinecart.push: the
			// facing-gated cart-vs-cart momentum exchange.
			if op, ok := s.entities.GetPtr(o.ID); ok {
				minecartPushCart(op, ep)
			}
			continue
		}
		// Generic Entity.push (mobs, golems): both sides repel at the
		// shared 0.05 strength while neither carries a rider.
		dx, dz := ep.X-o.X, ep.Z-o.Z
		m := math.Max(math.Abs(dx), math.Abs(dz))
		if m < 0.01 {
			continue
		}
		m = math.Sqrt(m)
		dx, dz = dx/m, dz/m
		inv := 1.0 / m
		if inv > 1 {
			inv = 1
		}
		dx, dz = float64(dx*inv*0.05), float64(dz*inv*0.05)
		// push(DDD) lands on deltaMovement only — the position moves
		// when each side's own move() integrates it next tick — and
		// flags needsSync on both sides so the velocity emits now.
		if op, ok := s.entities.GetPtr(o.ID); ok && len(op.Passengers) == 0 {
			op.MotionX -= dx
			op.MotionZ -= dz
			op.PosDirty = true
			op.NeedsSync = true
		}
		if len(ep.Passengers) == 0 {
			ep.MotionX += dx
			ep.MotionZ += dz
			ep.PosDirty = true
			ep.NeedsSync = true
		}
	}
	if moving {
		s.sessions.Range(func(_, v any) bool {
			sess := v.(*Session)
			if sess.state.Load() != StatePlay || sess.dimName() != ep.Dim ||
				sess.gameMode == 3 || sess.riding.Load() == ep.ID {
				return true
			}
			px, py, pz, _, _, _ := sess.Pos()
			if !overlaps(px, py, pz, 0.6, 1.8) {
				return true
			}
			// Generic Entity.push against the player: the player gets
			// pushed away (set_entity_motion) and the cart brakes on
			// the player when it carries nobody.
			dx, dz := px-ep.X, pz-ep.Z
			m := math.Max(math.Abs(dx), math.Abs(dz))
			if m < 0.01 {
				return true
			}
			m = math.Sqrt(m)
			dx, dz = dx/m, dz/m
			inv := 1.0 / m
			if inv > 1 {
				inv = 1
			}
			dx, dz = float64(dx*inv*0.05), float64(dz*inv*0.05)
			_ = sess.write(sess.ids().PlaySetEntityMotion,
				encodeEntityMotion(sess.entityID.Load(), dx, 0, dz))
			if len(ep.Passengers) == 0 {
				ep.MotionX -= dx
				ep.MotionZ -= dz
			}
			return true
		})
	}
}

// minecartPushCart is AbstractMinecart.push(pusher) run on the other
// cart: pushOtherMinecart's non-experimental path. The push fires
// only when the pusher faces the target within ~37 degrees —
// |unit(dir-to-target) . unit(cos yRot, sin yRot)| >= 0.8 — then
// both carts shed 80% of their speed and take half the summed
// momentum plus the 0.05-scaled repel along the shared axis.
func minecartPushCart(pusher, target *Entity) {
	dx, dz := target.X-pusher.X, target.Z-pusher.Z
	d6 := float64(dx*dx) + float64(dz*dz)
	if d6 < 1e-4 {
		return
	}
	l := math.Sqrt(d6)
	dx, dz = dx/l, dz/l
	inv := 1.0 / l
	if inv > 1 {
		inv = 1
	}
	px, pz := float64(dx*inv*0.05), float64(dz*inv*0.05)
	fx, fz := math.Cos(float64(pusher.Yaw)*0.017453292),
		math.Sin(float64(pusher.Yaw)*0.017453292)
	if math.Abs(float64(dx*fx)+float64(dz*fz)) < 0.8 {
		return
	}
	avx, avz := (target.MotionX+pusher.MotionX)/2, (target.MotionZ+pusher.MotionZ)/2
	pusher.MotionX = float64(pusher.MotionX*0.2) + avx - px
	pusher.MotionZ = float64(pusher.MotionZ*0.2) + avz - pz
	target.MotionX = float64(target.MotionX*0.2) + avx + px
	target.MotionZ = float64(target.MotionZ*0.2) + avz + pz
	pusher.PosDirty = true
	pusher.NeedsSync = true
	target.PosDirty = true
	target.NeedsSync = true
}

// entityBoxCollides checks the full-block collision volume for a move.
func (s *Server) entityBoxCollides(w *world.World, x, y, z, half, h float64) bool {
	minY := int(math.Floor(y))
	maxY := int(math.Floor(y + h))
	for bx := int(math.Floor(x - half)); bx <= int(math.Floor(x+half)); bx++ {
		for bz := int(math.Floor(z - half)); bz <= int(math.Floor(z+half)); bz++ {
			for by := minY; by <= maxY; by++ {
				if !world.NonSolid(w.GetBlock(world.Pos{X: bx, Y: by, Z: bz})) {
					return true
				}
			}
		}
	}
	return false
}

// vehicleOpenInventory is handlePlayerCommand's OPEN_INVENTORY arm
// (action 5): a ridden HasCustomInventoryScreen mount runs
// openCustomInventoryScreen — the same menu the sneak-interact opens.
func (s *Server) vehicleOpenInventory(sess *Session) {
	if e, ok := s.entities.GetPtr(sess.riding.Load()); ok && s.vehicleCargoInventory(e) != nil {
		s.openVehicleCargo(sess, e)
		return
	}
	s.sendMountMenu(sess, sess.riding.Load(), true)
}
