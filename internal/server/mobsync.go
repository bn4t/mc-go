package server

import (
	"math"
	"sort"

	"mc-go/internal/protocol"
)

// Vanilla's ServerEntity pairing + sendChanges wire model, measured on
// the 26.2 jar:
//
//   - sendPairingData (tracker attach) = spawn, set_entity_data
//     (every non-default entry — effect particles are always absent
//     since updateDirtyEffects hasn't run yet), update_attributes (only
//     when the mob's attribute map is materialized pre-attach — zombie
//     family yes, villager no), set_equipment, set_passengers.
//   - Dirty flags are NOT cleared by pairing, so the next tick's
//     sendChanges re-emits the full data set plus newly-dirtied entries
//     (effect particles land at index 10 then), the syncable attributes
//     again, and — because summon snapTo marks the position dirty —
//     a zero-delta move_entity_pos.
//   - sendChanges also forces a position resend at tickCount%60.
//
// attrSyncable is Attributes' client-syncable set — the attributes
// registered with setSyncable(true). It is the filter vanilla's
// AttributeMap.getSyncableAttributes applies over the instantiated
// (touched) attribute set when sendPairingData builds update_attributes.
// The rest (follow_range, attack_damage, spawn_reinforcements, ...) are
// never client-syncable.
// Membership comes from the reproducible generated registry metadata.
var attrSyncable = func() map[string]bool {
	syncable := make(map[string]bool)
	for name, info := range attributeInfo {
		if info.clientSync {
			syncable[name] = true
		}
	}
	return syncable
}()

// mobSyncAttrs builds update_attributes' body for a mob: every dirty
// syncable attribute instance, at its current base and modifiers.
// Emitted names are sorted for determinism —
// vanilla's emit order is fastutil hash order.
func mobSyncAttrs(e *Entity, now int64) []byte {
	name, ok := EntityTypeName(e.Type)
	if !ok {
		return nil
	}
	bases := entityAttrBases[name]
	if len(bases) == 0 || len(e.AttrsDirty) == 0 {
		return nil
	}
	names := make([]string, 0, len(e.AttrsDirty))
	for a := range e.AttrsDirty {
		if attrSyncable[a] {
			if _, ok := attrIDByName[a]; ok {
				names = append(names, a)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	var b protocol.Buffer
	b.VarInt(e.ID)
	b.VarInt(int32(len(names)))
	for _, a := range names {
		var mods []attrModifier
		// Every live modifier on the instance syncs (vanilla emits
		// getSyncableAttributes' full modifier sets — summon/attribute-
		// command permanents and transients like strider suffocating
		// alike); ids sorted for determinism.
		if m := e.AttrMods[a]; len(m) > 0 {
			ids := make([]string, 0, len(m))
			for id := range m {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				mods = append(mods, attrModifier{id, m[id].value, int32(m[id].op)})
			}
		}

		// Creative reach is a transient modifier. It affects packets for
		// the owner and tracking viewers but never the native save.
		// After death the new body's base values go first. The tracker
		// restores both reach modifiers at its next regular interval.
		if p := e.javaPlayer; p != nil && !p.respawnReachPending && p.mode() == GameModeCreative {
			var extra attrModifier
			switch a {
			case "block_interaction_range":
				extra = attrBlockMod()
			case "entity_interaction_range":
				extra = attrEntityMod()
			}
			if _, present := e.AttrMods[a][extra.key]; extra.key != "" && !present {
				mods = append(mods, extra)
			}
		}
		base, has := e.AttrBase[a]
		if !has {
			base = bases[a]
		}
		writeAttrEntry(&b, attrIDByName[a], base, mods...)
	}
	return b.Bytes()
}

func (s *Server) broadcastMobAttrs(e *Entity) {
	body := mobSyncAttrs(e, s.clock.count)
	if body == nil {
		return
	}
	// The dirty set is consumed by the broadcast.
	e.AttrsDirty = nil
	s.flushTrackedPlayerBatch()
	s.broadcastAttributeBody(e, body)
}

func (s *Server) broadcastAttributeBody(e *Entity, body []byte) {
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != e.Dim {
			return true
		}
		// A player receives dirty attributes for its own entity, too.
		if other.entityID.Load() != e.ID && !other.tracksEntity(e.ID) {
			return true
		}
		_ = cache.writeAttributes(other, body)
		return true
	})
}

// mobEffectColors maps a mob_effect name to its ARGB color — the
// register() call's color argument, extracted from MobEffects bytecode.
var mobEffectColors = map[string]int32{
	"speed":                  3402751,
	"slowness":               9154528,
	"haste":                  14270531,
	"mining_fatigue":         4866583,
	"strength":               16762624,
	"instant_health":         16262179,
	"instant_damage":         11101546,
	"jump_boost":             16646020,
	"nausea":                 5578058,
	"regeneration":           13458603,
	"resistance":             9520880,
	"fire_resistance":        16750848,
	"water_breathing":        10017472,
	"invisibility":           16185078,
	"blindness":              2039587,
	"night_vision":           12779366,
	"hunger":                 5797459,
	"weakness":               4738376,
	"poison":                 8889187,
	"wither":                 7561558,
	"health_boost":           16284963,
	"absorption":             2445989,
	"saturation":             16262179,
	"glowing":                9740385,
	"levitation":             13565951,
	"luck":                   5882118,
	"unluck":                 12624973,
	"slow_falling":           15978425,
	"conduit_power":          1950417,
	"dolphins_grace":         8954814,
	"bad_omen":               745784,
	"hero_of_the_village":    4521796,
	"darkness":               2696993,
	"trial_omen":             1484454,
	"raid_omen":              14565464,
	"wind_charged":           12438015,
	"weaving":                7891290,
	"oozing":                 10092451,
	"infested":               9214860,
	"breath_of_the_nautilus": 65518,
}

// With effects present, field 11 stays set until a visible,
// non-ambient instance contributes a particle.
func effectsAmbient(effects map[int32]mobEffectInst) bool {
	for _, inst := range effects {
		if !inst.hide && potionStoredFlags(inst)&1 == 0 {
			return false
		}
	}
	return len(effects) > 0
}

// effectParticlesValue encodes DATA_EFFECT_PARTICLES' value (metadata
// index 10, serializer 17): a VarInt count plus one entity_effect
// particle per live effect — VarInt particle id + Int32-BE ARGB color.
// An instance stays visible for the tick where its duration runs out:
// vanilla computes the particle list in updateDataBeforeSync before the
// entity's own tickEffects sweeps the expired entry.
func (s *Server) effectParticlesValue(e *Entity) []byte {
	return effectParticleList(e.Effects, s.clock.count)
}
func effectParticleList(effects map[int32]mobEffectInst, now int64) []byte {
	ids := make([]int32, 0, len(effects))
	for id, inst := range effects {
		if inst.hide || inst.expiry >= 0 && inst.expiry+1 < now {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	entityEffect, _ := ParticleTypeID("entity_effect")
	var b protocol.Buffer
	b.VarInt(int32(len(ids)))
	for _, id := range ids {
		color := int32(0)
		if name, ok := MobEffectName(id); ok {
			color = mobEffectColors[name]
		}
		b.VarInt(entityEffect)
		b.Int(int32(uint32(0xFF000000) | uint32(color)))
	}
	return b.Bytes()
}

// encodeParticlesEntry wraps a DATA_EFFECT_PARTICLES value as a lone
// metadata entry — the dirty pack vanilla emits when the live-effect
// set shrinks.
func encodeParticlesEntry(value []byte) []byte {
	var b protocol.Buffer
	appendEffectParticles(&b, value)
	b.Byte(0xFF)
	return b.Bytes()
}

func appendEffectParticles(b *protocol.Buffer, value []byte) {
	b.Byte(10)
	b.Byte(17)
	if len(value) == 0 {
		b.VarInt(0)
	} else {
		b.Raw(value)
	}
}

// encodeCloudMeta packs AreaEffectCloud's non-default synced entries —
// DATA_RADIUS (index 8, float serializer 3) when the radius differs
// from the 3.0 defineSynchedData default, and DATA_PARTICLE (index 10,
// particle serializer 16) as an entity_effect holder carrying the
// mixed potion ARGB when the cloud carries effects. A bare cloud's
// packDirty is empty and vanilla sends no set_entity_data at all.
func encodeCloudMeta(e *Entity) []byte {
	var b protocol.Buffer
	if e.CloudRadius != 3.0 {
		b.Byte(8)
		b.Byte(3)
		b.Float(e.CloudRadius)
	}
	if len(e.Effects) > 0 || e.Item.PotionExtra != "" {
		entityEffect, _ := ParticleTypeID("entity_effect")
		b.Byte(10)
		b.Byte(16)
		b.VarInt(entityEffect)
		if e.Item.PotionExtra != "" {
			b.Int(potionStackColor(e.Item))
		} else {
			b.Int(cloudParticleARGB(e.Effects))
		}
	}
	if b.Len() == 0 {
		return nil
	}
	b.Byte(0xFF)
	return b.Bytes()
}

// encodeCloudWaiting packs the single-entry dirty pack for
// DATA_WAITING (index 9, bool serializer 8) flipping at a wait-phase
// boundary.
func encodeCloudWaiting(w bool) []byte {
	var b protocol.Buffer
	b.Byte(9)
	b.Byte(8)
	if w {
		b.Byte(1)
	} else {
		b.Byte(0)
	}
	b.Byte(0xFF)
	return b.Bytes()
}

// cloudParticleARGB mixes the cloud's effect colors the way
// PotionContents.getColor does — a per-channel integer average over
// the visible effects, weighted by amplifier+1, with a fully-opaque alpha.
func cloudParticleARGB(effects map[int32]mobEffectInst) int32 {
	ids := make([]int32, 0, len(effects))
	for id := range effects {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var r, g, b, n int32
	for _, id := range ids {
		inst := effects[id]
		if inst.hide {
			continue
		}
		weight := inst.amplifier + 1
		color := int32(0)
		if name, ok := MobEffectName(id); ok {
			color = mobEffectColors[name]
		}
		r += ((color >> 16) & 0xFF) * weight
		g += ((color >> 8) & 0xFF) * weight
		b += (color & 0xFF) * weight
		n += weight
	}
	if n > 0 {
		r, g, b = r/n, g/n, b/n
	}
	return int32(uint32(0xFF000000) | uint32(r<<16) | uint32(g<<8) | uint32(b))
}

// latchSyncBaseline establishes the entity's send baseline the way
// vanilla's ServerEntity.broadcast does at pairing: the spawn packet
// carried position and rotation, so deltas measure from there.
// sendEntityTo latches at pair time so entities nobody ticks (boats,
// orbs between ticks) still measure their first flush against the
// spawned position, not the already-moved one.
func (s *Server) latchSyncBaseline(e *Entity) {
	e.syncInit = true
	e.syncPos = [3]float64{e.X, e.Y, e.Z}
	e.lastYRotB = angleByte(e.Yaw)
	e.lastXRotB = angleByte(e.Pitch)
	e.lastYHeadB = angleByte(e.HeadYaw)
	e.wasOnGround = e.Grounded
	// ServerEntity's constructor also latches lastSentMovement =
	// getDeltaMovement() — the drift baseline is the attach-time
	// delta, so a hurting projectile summoned already moving emits
	// its power bundle at the first gate-open.
	e.SentMotionSet = true
	e.SentMotionX, e.SentMotionY, e.SentMotionZ = e.MotionX, e.MotionY, e.MotionZ
}

// mobSyncFlush is the per-mob sendChanges pass: position/rotation
// through the vanilla packet selection, the full metadata resend while
// entries are dirty (effect particles included — vanilla computes them
// lazily), then the attribute dirty resend.
func (s *Server) mobSyncFlush(e *Entity) {
	if e.Living && e.Type != EntityTypePlayer {
		e.syncMobGlow()
	}
	if !e.syncInit {
		// Entities that never paired still latch on first flush —
		// latching here (not at first gate-fire) keeps an interval-20
		// item's first emit carrying the fall since spawn.
		s.latchSyncBaseline(e)
	}
	// A change of section refreshes the audience before the movement
	// packet. This also runs while the simulation is frozen.
	if e.Living && e.Type != EntityTypePlayer {
		if sec := sectOf(e.X, e.Y, e.Z); sec != e.lastSect {
			e.lastSect = sec
			s.entities.noteMobSection(e)
			s.sessions.Range(func(_, v any) bool { s.evalPair(v.(*Session), e); return true })
		}
	}
	// An explicit full sync restarts the interval phase.
	if e.teleportDelay == 401 {
		iv := s.entitySyncInterval(e)
		e.SyncCount = (e.SyncCount/iv)*iv + iv
	}
	// Vanilla's gate reads the entity's own tickCount BEFORE this tick's
	// increment: a fresh tracker emits on its first sendChanges
	// (0 % interval == 0) — e.g. an item's first fall tick rides a
	// move_entity_pos one tick after the spawn packet. needsSync is in
	// the same gate in ServerEntity.sendChanges, so a latched
	// sync (deflect, summon load) emits on the next tracker tick,
	// not the next interval boundary.
	baseDirty := e.hasBaseMetadataChange()
	shaftDirty := shaftType(e.Type) && e.shaftFields() != e.arrowSent
	bedChanged := e.javaPlayer != nil && e.javaPlayer.pendingBed != nil
	if e.SyncCount%s.entitySyncInterval(e) == 0 || e.PosDirty || e.MetaDirty || e.NeedsSync || baseDirty || shaftDirty || bedChanged {
		s.mobMoveSync(e)
	}
	e.SyncCount++
	prepareMinecartMetadata(e)
	if len(e.dataSync) > 0 && s.gameTime() >= e.dataSyncTick {
		data := withEntityBaseMetadata(e.dataSync, e, true)
		e.rocketAngleDirty = false
		e.dataSync = nil
		s.flushTrackedPlayerBatch()
		s.broadcastEntityMetadata(e.ID, data)
	} else if e.MetaDirty || baseDirty || shaftDirty {
		familyDirty := e.MetaDirty
		e.MetaDirty = false
		// packDirty sends only the changed entries — an empty diff
		// (a stale latch, or a merge that already dataSynced the
		// change) means no packet at all, like vanilla's sendChanges.
		var meta []byte
		if shaftType(e.Type) {
			meta = e.shaftMetadata(true)
		} else if !familyDirty && !e.Living {
			// A base-only non-living update has no living health fields.
		} else if e.Type == mustEntityType("tnt") {
			meta = e.primedTNTMetadata(false)
		} else if name, ok := EntityTypeName(e.Type); ok && name == "wither_skull" {
			// A reset to false must clear the client's previous value.
			meta = []byte{8, 8, byte(boolByte(e.Dangerous)), 0xff}
		} else {
			meta = encodeLivingMetadataDirty(e, s.effectParticlesValue(e))
		}
		meta = withEntityBaseMetadata(meta, e, true)
		if len(meta) > 0 {
			s.flushTrackedPlayerBatch()
			s.broadcastEntityMetadata(e.ID, meta)
		}
		e.refreshParticles = false
		e.ParticlesSent = s.effectParticlesValue(e)
	} else if p := s.effectParticlesValue(e); !bytesEq(p, e.ParticlesSent) {
		e.ParticlesSent = p
		s.flushTrackedPlayerBatch()
		s.broadcastEntityMetadata(e.ID, encodeParticlesEntry(p))
	}
	if owner := e.javaPlayer; owner != nil && owner.respawnHealthDirty {
		// First publish the zero movement against the new spawn, then
		// health and the bare attribute instances. The next interval
		// reports the head turn from the constructor angle.
		s.flushTrackedPlayerBatch()
		s.poseFlush(owner)
		e.HeadYaw = e.Yaw
	} else if owner != nil && owner.ver.Protocol == ProtocolVersion && owner.sharedFlagsDirty &&
		(e.AttrsDirty["block_interaction_range"] || e.AttrsDirty["entity_interaction_range"]) {
		// A mode change can queue both Spectator visibility and Creative
		// reach. Emit the pending metadata before the range attributes.
		s.flushTrackedPlayerBatch()
		s.poseFlush(owner)
	}
	if e.dataSyncAttrs && s.gameTime() >= e.dataSyncTick {
		e.dataSyncAttrs = false
		s.broadcastMobAttrs(e)
		e.AttrDirty = len(e.AttrsDirty) > 0
	} else if e.AttrDirty && !(e.dataSyncAttrs && s.gameTime() < e.dataSyncTick) {
		// A pending dataSyncAttrs resend holds the attr emit for the
		// same boundary as the meta pack — vanilla's sendChanges
		// flushes the dirty set and the attribute table together,
		// meta first.
		s.broadcastMobAttrs(e)
		e.AttrDirty = len(e.AttrsDirty) > 0
	}
	// ServerEntity.sendChanges' last block: a hurt-marked entity
	// flushes set_entity_motion unconditionally — the drift gate and
	// the updateInterval cadence are both bypassed, and the emit is
	// self-inclusive (sendToTrackingPlayersAndSelf) so a player
	// victim's own session receives it too.
	if e.HurtMarked {
		e.HurtMarked = false
		e.SentMotionX, e.SentMotionY, e.SentMotionZ = e.MotionX, e.MotionY, e.MotionZ
		s.flushTrackedPlayerBatch()
		s.broadcastEntityMotion(e.Dim, e.ID, e.MotionX, e.MotionY, e.MotionZ)
	}
}

// mobFixed is the measured VecDeltaCodec position quantizer: 4096 units
// per block, nearest integer with signed half ties toward positive infinity.
// Compare the fractional part instead of adding .5, which can round a value
// immediately below a half step onto the tie before integer conversion.
func mobFixed(v float64) int64 {
	scaled := v * 4096
	if math.IsNaN(scaled) {
		return 0
	}
	if scaled >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	if scaled <= float64(math.MinInt64) {
		return math.MinInt64
	}
	lower := math.Floor(scaled)
	if scaled-lower >= .5 {
		lower++
	}
	return int64(lower)
}

func mobByteDiff(a, b byte) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

// mobMoveSync is vanilla ServerEntity.sendChanges' position branch:
// the delta against the last sent base picks move_entity_pos,
// move_entity_pos_rot, or move_entity_rot, while an out-of-range delta,
// a long silence, an onGround flip, or a ride boundary promotes to
// entity_position_sync. The head's packed yaw rides rotate_head on its
// own slot. Runs only on sendChanges-eligible ticks.
func (s *Server) mobMoveSync(e *Entity) {
	typeName, _ := EntityTypeName(e.Type)
	experimentalMinecart := s.MinecartImprovements && isMinecartName(typeName)
	forcedTeleport := e.teleportDelay == 401
	move := func(body []byte, id func(idSet) int32) {
		s.flushTrackedPlayerBatch()
		if experimentalMinecart {
			s.forEachEntityTracker(e, func(sess *Session) {
				if sess.ver.Protocol != ProtocolVersion {
					_ = sess.write(id(&sess.ver.IDs), body)
				}
			})
		} else {
			s.broadcastToTrackers(e, body, id)
		}
	}
	// TrackedDeltaMovement (ServerEntity.sendChanges): the motion
	// branch itself is gated — it runs when needsSync is flagged, when
	// the entity's type is NOT one of EntityType.trackDeltas' ten
	// exclusions (the bytecode returns false only for those — every
	// other type runs the drift check every gate-open), or a living
	// entity is fall-flying. needsSync is latched only at the measured
	// sparse sites (knockback, jumpFromGround, startSleeping, Entity's
	// push/load), so the interval cadence alone opens a resting mob's
	// gate. Inside it, emit set_entity_motion when the current delta
	// drifts farther than 1e-7 squared from the last sent one, or when
	// it just turned exactly zero — a walking mob
	// emits on accel/decel and stop, not per tick at cruise.
	motionGate := e.NeedsSync || (e.Living && e.FallFlying)
	if !motionGate {
		if tn, ok := EntityTypeName(e.Type); ok {
			motionGate = !trackDeltaTypes[tn]
		}
	}
	var motionChanged bool
	if !e.SentMotionSet {
		e.SentMotionSet = true
		e.SentMotionX, e.SentMotionY, e.SentMotionZ = e.MotionX, e.MotionY, e.MotionZ
	} else if motionGate {
		dx, dy, dz := e.MotionX-e.SentMotionX, e.MotionY-e.SentMotionY, e.MotionZ-e.SentMotionZ
		drift := float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
		curLen := float64(e.MotionX*e.MotionX) + float64(e.MotionY*e.MotionY) + float64(e.MotionZ*e.MotionZ)
		if drift > 1e-7 || (drift > 0 && curLen == 0) {
			motionChanged = true
			e.SentMotionX, e.SentMotionY, e.SentMotionZ = e.MotionX, e.MotionY, e.MotionZ
			s.flushTrackedPlayerBatch()
			// ServerEntity wraps the motion emit in a bundle with
			// projectile_power for AbstractHurtingProjectile; every
			// other type ships the bare set_entity_motion.
			if experimentalMinecart {
				move(encodeEntityMotion(e.ID, e.MotionX, e.MotionY, e.MotionZ), func(ids idSet) int32 { return ids.PlaySetEntityMotion })
			} else if hurtingProjectileTypes[typeName] {
				s.broadcastHurtingMotion(e)
			} else if e.javaPlayer != nil && (e.HurtMarked || e.javaPlayer.supportMotionPending == supportMotionOnTakeoff) {
				// The hurt tail sends its own delta to the victim. A jumping
				// client already applied its impulse locally.
				s.broadcastEntityMotionExcept(e.Dim, e.ID, e.javaPlayer, e.MotionX, e.MotionY, e.MotionZ)
			} else {
				s.broadcastEntityMotion(e.Dim, e.ID, e.MotionX, e.MotionY, e.MotionZ)
			}
		}
	}
	yRotB := angleByte(e.Yaw)
	xRotB := angleByte(e.Pitch)
	rotChanged := mobByteDiff(yRotB, e.lastYRotB) >= 1 || mobByteDiff(xRotB, e.lastXRotB) >= 1
	e.teleportDelay++
	sx, sy, sz := mobFixed(e.X), mobFixed(e.Y), mobFixed(e.Z)
	dx, dy, dz := sx-mobFixed(e.syncPos[0]), sy-mobFixed(e.syncPos[1]), sz-mobFixed(e.syncPos[2])
	// TrackedPosition.delta().lengthSqr() threshold, block space.
	posChanged := float64(dx*dx+dy*dy+dz*dz)/(4096.0*4096.0) >= 7.62939453125e-6
	// Vanilla's periodic-resync (ServerEntity.sendChanges bytecode offsets
	// 531-538) reads the tracker's OWN tickCount — the same pre-increment
	// counter the interval gate reads off `this` — so a fresh tracker's
	// first sendChanges (tickCount 0) forces the position branch too.
	// PosDirty (vanilla's syncPosition needsSync, latched at pairing)
	// keeps a summoned entity's pairing answer from depending on it.
	pos := posChanged || e.PosDirty || e.SyncCount%60 == 0
	if experimentalMinecart && forcedTeleport {
		e.minecartTrackSteps = e.minecartTrackSteps[:0]
		s.sendMinecartTrack(e, true)
	} else if experimentalMinecart && e.SyncCount%s.entitySyncInterval(e) == 0 {
		s.sendMinecartTrack(e, pos || rotChanged || motionChanged || e.SyncCount%60 == 0)
	}
	deltaTooBig := dx < -32768 || dx > 32767 || dy < -32768 || dy > 32767 || dz < -32768 || dz > 32767
	// AbstractArrow (arrow, spectral_arrow, trident) always emits
	// PosRot on a gate-open tick — vanilla's instanceof check skips
	// the Pos/Rot selection entirely, so even a zero-delta gate ships
	// a PosRot. For other types PosRot needs pos && rot, Pos needs
	// pos, Rot needs rot.
	isArrow := typeName == "arrow" || typeName == "spectral_arrow" || typeName == "trident"
	// A bed transition can publish metadata between movement and
	// head rotation. It must keep the separate observer visits.
	var update trackedPlayerUpdate
	paired := e.Type == EntityTypePlayer && e.javaPlayer != nil && e.javaPlayer.pendingBed == nil
	relative := func(body []byte, id func(idSet) int32) {
		if paired {
			update.relative, update.id = body, id
			return
		}
		move(body, id)
	}
	var sentPos, sentRot bool
	switch {
	case deltaTooBig || e.teleportDelay > 400 || e.wasOnGround != e.Grounded || e.dismountPending:
		e.dismountPending = false
		e.teleportDelay = 0
		if experimentalMinecart {
			move(encodeEntityTeleport(e.ID, e.X, e.Y, e.Z, e.Yaw, e.Pitch, e.Grounded), func(ids idSet) int32 {
				return ids.PlayEntityTeleportCB
			})
		} else {
			var motion [3]float64
			if e.playerBodyTracker() != nil {
				motion, _ = s.entities.playerTravelMotion(e.ID)
			} else if isArrow || typeName == "firework_rocket" || typeName == "tnt" || typeName == "item" || (e.Living && e.Type != EntityTypePlayer) {
				motion = [3]float64{e.MotionX, e.MotionY, e.MotionZ}
			}
			s.flushTrackedPlayerBatch()
			s.broadcastEntityPositionSync(nil, e.ID, e.X, e.Y, e.Z, e.Yaw, e.Pitch, e.Grounded, motion, false)
		}
		sentPos, sentRot = true, true
	case (pos && rotChanged) || isArrow:
		var b protocol.Buffer
		b.VarInt(e.ID)
		b.Short(int16(dx))
		b.Short(int16(dy))
		b.Short(int16(dz))
		b.Byte(yRotB)
		b.Byte(xRotB)
		b.Bool(e.Grounded)
		relative(b.Bytes(), func(ids idSet) int32 { return ids.PlayMoveEntityPosRot })
		sentPos, sentRot = true, true
	case pos:
		var b protocol.Buffer
		b.VarInt(e.ID)
		b.Short(int16(dx))
		b.Short(int16(dy))
		b.Short(int16(dz))
		b.Bool(e.Grounded)
		relative(b.Bytes(), func(ids idSet) int32 { return ids.PlayMoveEntityPos })
		sentPos = true
	case rotChanged:
		var b protocol.Buffer
		b.VarInt(e.ID)
		b.Byte(yRotB)
		b.Byte(xRotB)
		b.Bool(e.Grounded)
		relative(b.Bytes(), func(ids idSet) int32 { return ids.PlayMoveEntityRot })
		sentRot = true
	}
	if sentPos {
		e.syncPos = [3]float64{e.X, e.Y, e.Z}
		if owner := e.playerBodyTracker(); owner != nil {
			owner.trackedBodyPosition = [3]float64{e.X, e.Y, e.Z}
		}
	}
	if sentRot {
		e.lastYRotB, e.lastXRotB = yRotB, xRotB
	}
	e.wasOnGround = e.Grounded
	e.PosDirty = false
	// ServerEntity.sendChanges' tail clears needsSync. The latch sites are
	// sparse by measurement: LivingEntity.knockback, jumpFromGround and
	// startSleeping, plus Entity.push (collision) and Entity.load (NBT) —
	// not every living tick, so a stationary body stays gate-closed
	// between interval boundaries.
	e.NeedsSync = false
	// Occupancy, movement, pose and head rotation are visible in that
	// order. A folded use and wake need no synthetic zero movement.
	if p := e.javaPlayer; p != nil && p.pendingBed != nil {
		s.flushTrackedPlayerBatch()
		s.poseFlush(p)
	}
	yHeadB := angleByte(e.HeadYaw)
	if mobByteDiff(yHeadB, e.lastYHeadB) >= 1 {
		e.lastYHeadB = yHeadB
		var b protocol.Buffer
		b.VarInt(e.ID)
		b.Byte(yHeadB)
		if paired {
			update.head = b.Bytes()
		} else {
			move(b.Bytes(), func(ids idSet) int32 { return ids.PlayRotateHead })
		}
	}
	if update.relative != nil || update.head != nil {
		if s.simulation.playerTrack.active {
			s.queueTrackedPlayerUpdate(e.ID, e.Dim, update)
		} else {
			s.sendTrackedPlayerUpdate(e.ID, e.Dim, update)
		}
	}
}

// idSet is the per-version packet-id table on a session.
type idSet = *ProtoIDs

// broadcastToTrackers writes a mob-tracking packet to every spawned
// play-stage session in the entity's dimension.
func (s *Server) broadcastToTrackers(e *Entity, body []byte, id func(idSet) int32) {
	s.forEachEntityTracker(e, func(sess *Session) {
		_ = sess.write(id(&sess.ver.IDs), body)
	})
}

func (s *Server) forEachEntityTracker(e *Entity, send func(*Session)) {
	var local [16]*Session
	for _, other := range s.sessions.viewersOf(e.ID, local[:0]) {
		if other.state.Load() == StatePlay && other.spawned.Load() && other.dimName() == e.Dim && other.tracksEntity(e.ID) && s.canSendTrackedMove(other, e) {
			send(other)
		}
	}
}

func bytesEq(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hurtingProjectileTypes is AbstractHurtingProjectile's live
// subclasses: Fireball's two concrete types, DragonFireball,
// WitherSkull, and AbstractWindCharge's pair. Only these carry
// accelerationPower and bundle it with their motion emits.
var hurtingProjectileTypes = map[string]bool{
	"fireball": true, "small_fireball": true, "dragon_fireball": true,
	"wither_skull": true, "wind_charge": true, "breeze_wind_charge": true,
}

// broadcastHurtingMotion ships a hurting projectile's delta sync the
// way ServerEntity.sendChanges does: one ClientboundBundlePacket
// holding set_entity_motion(id, delta) + projectile_power(id,
// accelerationPower), delimiters around it.
func (s *Server) broadcastHurtingMotion(e *Entity) {
	motion := encodeEntityMotion(e.ID, e.MotionX, e.MotionY, e.MotionZ)
	var pb protocol.Buffer
	pb.VarInt(e.ID)
	pb.Double(e.AccelPower)
	power := pb.Bytes()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != e.Dim {
			return true
		}
		if !other.tracksEntity(e.ID) && other.entityID.Load() != e.ID {
			return true
		}
		ids := other.ids()
		_ = other.write(ids.PlayBundleDelimiter, nil)
		_ = other.write(ids.PlaySetEntityMotion, motion)
		_ = other.write(ids.PlayProjectilePower, power)
		_ = other.write(ids.PlayBundleDelimiter, nil)
		return true
	})
}
