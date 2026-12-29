package server

import (
	"math"
	"math/rand"

	"mc-go/api/registry"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// tntFuseTicks is PrimedTnt's default fuse — the constructor sets
// DATA_FUSE_ID to 80, and TntBlock.prime/wasExploded start from it.
const tntFuseTicks = 80

// primedTntExplosionY is the vertical offset vanilla's PrimedTnt.explode
// applies to its position before handing it to level.explode.
const primedTntExplosionY = float64(float32(.98)) / 16

// The explosion_power field is absent for the default strength.
const primedTntPower float32 = 4.0

// TNT stores a fractional explosion strength. Zero is a real setting.
// Only the fuse and displayed block appear in the entity metadata.
type primedTNTData struct {
	power    float32
	block    world.Block
	owner    [16]byte
	hasOwner bool
}

func defaultPrimedTNTData() primedTNTData {
	return primedTNTData{power: primedTntPower, block: world.BlockStateMust("tnt")}
}

func (e *Entity) loadPrimedTNT(data map[string]any) {
	fields := defaultPrimedTNTData()
	if power, ok := nbtFloat(data["explosion_power"]); ok {
		fields.power = min(max(power, 0), 128)
	}
	if state, ok := readEntityBlockState(data["block_state"]); ok {
		fields.block = state
	}
	fields.owner, fields.hasOwner = numericEntityUUID(data["owner"])
	fuse := int32(itemSavedShort(data["fuse"], tntFuseTicks))
	e.tntFuseDirty = e.tntFuseDirty || e.Fuse != fuse
	e.tntBlockDirty = e.tntBlockDirty || e.tnt.block != fields.block
	e.MetaDirty = e.MetaDirty || e.tntFuseDirty || e.tntBlockDirty
	e.Fuse = fuse
	e.tnt = fields
}

func (e *Entity) savePrimedTNT(data map[string]any) {
	data["fuse"] = int16(e.Fuse)
	data["block_state"] = saveEntityBlockState(e.tnt.block)
	if e.tnt.power != primedTntPower {
		data["explosion_power"] = e.tnt.power
	}
	if e.tnt.hasOwner {
		data["owner"] = uuidInts(e.tnt.owner)
	}
}

// primeTntAt is TntBlock.prime + TntBlock.wasExploded's shared tail:
// spawn a PrimedTnt entity at the position with `fuse` ticks and the
// constructor's random horizontal nudge, announce it with the
// TNT_PRIMED block sound. tnt_explodes=false means no entity.
func (s *Server) primeTntAt(d *dimension, x, y, z float64, fuse int32) *Entity {
	if !s.gameRuleBool("minecraft:tnt_explodes") {
		return nil
	}
	// PrimedTnt's constructor nudges horizontally by
	// (-sin θ · 0.02, 0.2, -cos θ · 0.02), θ uniform over [0,2π).
	theta := rand.Float64() * 2 * math.Pi
	e := s.entities.Spawn(&Entity{
		Type:    mustEntityType("tnt"),
		Dim:     d.name,
		X:       x,
		Y:       y,
		Z:       z,
		MotionX: -math.Sin(theta) * 0.02,
		MotionY: 0.2,
		MotionZ: -math.Cos(theta) * 0.02,
		Fuse:    fuse,
	})
	e.tntFuseDirty = fuse != tntFuseTicks
	e.MetaDirty = e.tntFuseDirty
	s.broadcastEntitySpawn(nil, *e)
	// TNT_PRIMED goes out at SoundSource.BLOCKS (4), volume 1, pitch 1.
	s.playSoundSrc(d.name, x, y, z, 1623, 4, 1, 1, nil)
	// TntBlock.explode posts PRIME_FUSE at the primed entity's spot.
	s.emitGameEvent(d, "prime_fuse", x, y, z, nil, "")
	return e
}

// primeTntBlock is TntBlock.prime for a cell: the entity spawns at
// (x+0.5, y, z+0.5) — not centred vertically.
func (s *Server) primeTntBlock(d *dimension, pos world.Pos, fuse int32) *Entity {
	return s.primeTntAt(d, float64(pos.X)+0.5, float64(pos.Y), float64(pos.Z)+0.5, fuse)
}

// A pairing carries the current non-default entries. The following
// tracker pass still owes each pending change, including resets.
func (e *Entity) primedTNTMetadata(pair bool) []byte {
	fuse, block := e.tntFuseDirty, e.tntBlockDirty
	if pair {
		fuse = e.Fuse != tntFuseTicks
		block = e.tnt.block != world.BlockStateMust("tnt")
	}
	if !fuse && !block {
		return nil
	}
	mapping, _ := world.BlockMapping(776)
	data, err := e.primedTNTMetadataFor(fuse, block, mapping)
	if err != nil {
		panic(err)
	}
	if !pair {
		e.tntFuseDirty, e.tntBlockDirty = false, false
	}
	return data
}

func (e *Entity) primedTNTMetadataFor(fuse, block bool, mapping *registry.BlockMapping) ([]byte, error) {
	var b protocol.Buffer
	if fuse {
		b.Byte(8)
		b.Byte(1) // INT
		b.VarInt(e.Fuse)
	}
	if block {
		wire, err := mapping.Encode(e.tnt.block)
		if err != nil {
			return nil, err
		}
		b.Byte(9)
		b.Byte(14) // BLOCK_STATE
		b.VarInt(wire)
	}
	b.Byte(0xff)
	return b.Bytes(), nil
}

// tntShortFuse is wasExploded's getRandomShortFuse:
// nextInt(max(1, fuse/4)) + fuse/8 → 10..29 for the default 80.
func tntShortFuse(fuse int32) int32 {
	return int32(rand.Intn(int(max(fuse/4, 1)))) + fuse/8
}

// A primed TNT entity counts down in the same ordered pass as its
// potential victims. NoGravity suppresses acceleration before moving.
func (s *Server) tntEntityTick(e *Entity) {
	d := s.dims[e.Dim]
	if d == nil {
		return
	}
	if !e.projectileTracked {
		s.mobSyncFlush(e)
	}
	e.projectileTracked = false
	const gravity = .04
	const drag = float64(float32(.98))
	if !e.NoGravity {
		e.MotionY -= gravity
	}
	// The registered dimensions and air drag are floats. Clip all
	// axes and apply the support block's restitution before the
	// charge's own drag and ground multiplier.
	size := entityBBDims(e)
	half, height := float64(float32(size[0])*.5), float64(float32(size[1]))
	start := e.Y
	s.entityMove(e, d.w, half, height, e.MotionX, e.MotionY, e.MotionZ, gravity, drag, false)
	if e.Grounded {
		e.FallDist = 0
	} else if e.Y < start {
		e.FallDist += float64(float32(start - e.Y))
	}
	e.MotionX *= drag
	e.MotionY *= drag
	e.MotionZ *= drag
	if e.Grounded {
		e.MotionX *= .7
		// The absolute position packet preserves the sign of zero.
		e.MotionY *= -.5
		e.MotionZ *= .7
	}
	e.Fuse--
	if e.Fuse > 0 {
		e.tntFuseDirty, e.MetaDirty = true, true
	} else {
		s.entities.Remove(e.ID)
		s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
		s.tntExplode(e, e.X, e.Y+primedTntExplosionY, e.Z)
	}
}

// A disabled charge expires without an explosion. A stored owner
// contributes only if it resolves to a live body in this dimension.
// The charge remains the direct source, even when an owner is known.
func (s *Server) tntExplode(src *Entity, x, y, z float64) {
	if !s.gameRuleBool("minecraft:tnt_explodes") {
		return
	}
	blast := entityExplosion(src)
	if src.tnt.hasOwner {
		if owner := s.entityByUUID(src.tnt.owner); owner != nil && !owner.Dying && !owner.Dormant && owner.Dim == src.Dim && (owner.Living || owner.Type == EntityTypePlayer) {
			blast.damage.typeName, blast.damage.cause = "player_explosion", owner.ID
		}
	}
	s.explodeWith(blast, x, y, z, src.tnt.power, true, false, true)
}

// explodePower is ServerLevel.explode for a MOB interaction: the block
// sampler runs with the real per-block/fluid explosion resistance,
// hurtEntities damages and knocks back entities in the 2·radius box,
// interactWithBlocks runs onExplosionHit per sampled cell
// (DESTROY_WITH_DECAY semantics — 1/radius drop decay, TNT cells
// chain-prime), and one explode packet per in-range player carries
// that player's knockback inline.
// The packet counts sampled positions even when mob_griefing
// prevents modifying them.
func (s *Server) explodePower(src *Entity, x, y, z float64, radius float32, grief bool) {
	s.explodePowerFire(src, x, y, z, radius, grief, false)
}

// explodePowerFire is explodePower with vanilla's setFire arg: the
// LargeFireball onHit blast passes MOB_GRIEFING there, letting the
// carve light 1-in-3 air-over-solid cells on fire in the finalize
// pass (finalizedExplosion's second loop).
func (s *Server) explodePowerFire(src *Entity, x, y, z float64, radius float32, grief, setFire bool) {
	blast := entityExplosion(src)
	if src.Type == mustEntityType("fireball") || src.Type == mustEntityType("wither_skull") {
		if shooter, owner := s.livingProjectileOwner(src); shooter != nil || owner != nil {
			blast.damage.typeName = "player_explosion"
			blast.damage.cause = src.arrowShooter
		}
	}
	s.explodeWith(blast, x, y, z, radius, grief, setFire, true)
}

// explodeKeepBlocks is a NONE-interaction ServerLevel.explode (the
// respawned dragon's crystals): the exploded positions are still
// sampled - the packet's block count reports them - but nothing breaks.
func (s *Server) explodeKeepBlocks(src *Entity, x, y, z float64, radius float32) {
	s.explodeWith(entityExplosion(src), x, y, z, radius, false, false, true)
}

// An explosion can originate at an entity or directly at a block.
// Block sources carry a position in the damage event and no entity ID.
type explosionSource struct {
	dim    string
	entity *Entity
	damage damageSource
}

func entityExplosion(src *Entity) explosionSource {
	damage := damageSource{typeName: "explosion", cause: src.ID}
	switch src.Type {
	case mustEntityType("fireball"), mustEntityType("wither_skull"):
		// Only a resolved living owner can also be the cause.
		damage.cause, damage.direct = 0, src.ID
	case mustEntityType("tnt"):
		// Unowned primed TNT is the direct source only.
		damage.cause, damage.direct = 0, src.ID
	case mustEntityType("creeper"):
		// The named damage type applies to a living cause, including
		// creepers with no player involvement.
		damage.typeName, damage.direct = "player_explosion", src.ID
	}
	return explosionSource{dim: src.Dim, entity: src, damage: damage}
}

func (src explosionSource) deathMessage(p *Session) component {
	if src.damage.typeName != "bad_respawn_point" {
		return translatable("death.attack.explosion", playerChatComponent(p))
	}
	issue := "MCPE-28723"
	link := translatable("chat.square_brackets", translatable("death.attack.badRespawnPoint.link"))
	link.clickEvent = map[string]any{"action": "open_url", "url": "https://bugs.mojang.com/browse/" + issue}
	link.hover = map[string]any{"action": "show_text", "value": issue}
	return translatable("death.attack.badRespawnPoint.message", playerChatComponent(p), link)
}

func (s *Server) explodeRespawnBlock(d *dimension, pos world.Pos, shielded bool) {
	x, y, z := float64(pos.X)+.5, float64(pos.Y)+.5, float64(pos.Z)+.5
	src := explosionSource{dim: d.name, damage: damageSource{typeName: "bad_respawn_point", hasPos: true, x: x, y: y, z: z}}
	// Water reaching an anchor stops every ray at the origin. The
	// damage, push and explosion packet still apply at full power.
	s.explodeWith(src, x, y, z, 5, true, true, !shielded)
}

func (src explosionSource) writeBlockParticles(b *protocol.Buffer) {
	standard := src.damage.typeName == "bad_respawn_point"
	if src.entity != nil {
		switch src.entity.Type {
		case mustEntityType("tnt"), mustEntityType("creeper"), mustEntityType("fireball"), mustEntityType("wither_skull"):
			standard = true
		}
	}
	if !standard {
		b.VarInt(0)
		return
	}
	b.VarInt(2)
	for _, p := range []struct {
		id    int32
		scale float32
	}{
		{66, .5}, // poof
		{69, 1},  // smoke
	} {
		b.VarInt(p.id)
		b.Float(p.scale)
		b.Float(1)
		b.VarInt(1)
	}
}

// Reach is measured to the feet. The impulse points through the
// eyes, and the exposed fraction samples the entire collision box.
// A covered target is in range even if its resulting push is zero.
type blastForce struct {
	dim               *dimension
	origin            [3]float64
	reach, multiplier float64
}

func (blast blastForce) impulse(feet [3]float64, eyeY, resistance float64, body cellBox) (float64, [3]float64, bool) {
	if blast.reach <= 0 {
		return 0, [3]float64{}, false
	}
	dx, dy, dz := feet[0]-blast.origin[0], feet[1]-blast.origin[1], feet[2]-blast.origin[2]
	dist := math.Sqrt(float64(dx*dx)+float64(dy*dy)+float64(dz*dz)) / blast.reach
	if dist > 1 {
		return 0, [3]float64{}, false
	}
	impact := (1 - dist) * blastExposure(blast.dim, body, blast.origin)
	dy = eyeY - blast.origin[1]
	length := math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz))
	if length < 1e-5 {
		return impact, [3]float64{}, true
	}
	power := impact * blast.multiplier * (1 - resistance)
	return impact, [3]float64{dx / length * power, dy / length * power, dz / length * power}, true
}

func (s *Server) mobBlastImpulse(blast blastForce, e *Entity) (float64, [3]float64, bool) {
	name, _ := EntityTypeName(e.Type)
	const attr = "explosion_knockback_resistance"
	resistance := attrRange(attr, s.mobAttr(e, name, attr, 0))
	eye := mobEyeOffset(e)
	if scale := e.mobCollisionScale; scale != 0 {
		eye = float64(float32(eye) * scale)
	}
	return blast.impulse([3]float64{e.X, e.Y, e.Z}, e.Y+eye, resistance, mobBlastBox(e))
}

func (s *Server) playerBlastImpulse(blast blastForce, sess *Session, px, py, pz float64) (float64, [3]float64, bool) {
	eye := py + s.playerEyeHeight(sess)
	resistance := sess.sessAttr("explosion_knockback_resistance", nil)
	return blast.impulse([3]float64{px, py, pz}, eye, resistance, s.playerBodyBox(sess, px, py, pz))
}

// explodeWith is explodePowerFire with the block sampling separate from
// the destruction (sample without grief keeps every block).
func (s *Server) explodeWith(src explosionSource, x, y, z float64, radius float32, grief, setFire, sample bool) {
	d := s.dims[src.dim]
	if d == nil {
		return
	}
	// ServerExplosion.explode posts EXPLODE at the blast centre.
	s.emitGameEvent(d, "explode", x, y, z, nil, "")
	var positions []world.Pos
	if sample {
		positions = s.explodeBlockPositionsRes(src.dim, x, y, z, radius, explosionResistFor)
	}
	blockCount := len(positions)

	// Reach is measured from the feet. The push points toward the
	// eyes. Both damage and impulse use the pre-destruction exposure.
	doubleR := 2 * float64(radius)
	hitPlayers := map[int32][3]float64{}
	s.entities.mu.RLock()
	var mobs []*Entity
	var blastItems []*Entity
	var blastOrbs []*Entity
	orbType := mustEntityType("experience_orb")
	itemType := mustEntityType("item")
	for _, e := range s.entities.byID {
		if e.Type == itemType && e.Dim == src.dim && (src.entity == nil || e.ID != src.entity.ID) {
			blastItems = append(blastItems, e)
		}
		if e.Type == orbType && !e.Dormant && e.Dim == src.dim && (src.entity == nil || e.ID != src.entity.ID) {
			blastOrbs = append(blastOrbs, e)
		}
		if e.Living && !e.Dying && !e.Dormant && e.Type != EntityTypePlayer && e.Dim == src.dim && (src.entity == nil || e.ID != src.entity.ID) {
			if math.Abs(e.X-x) <= doubleR && math.Abs(e.Y-y) <= doubleR && math.Abs(e.Z-z) <= doubleR {
				mobs = append(mobs, e)
			}
		}
	}
	s.entities.mu.RUnlock()
	orderBlastVictims(mobs)
	blast := blastForce{dim: d, origin: [3]float64{x, y, z}, reach: doubleR, multiplier: 1}
	// The radial impulse replaces ordinary melee knockback. Record the
	// damage event and use normal immunity, death and tracker handling.
	info := damageInfo{typeName: src.damage.typeName, cause: src.damage.cause, direct: src.damage.direct,
		attackPush: true, hasPos: src.damage.hasPos, x: src.damage.x, y: src.damage.y, z: src.damage.z}
	for _, e := range mobs {
		impact, kb, ok := s.mobBlastImpulse(blast, e)
		if !ok {
			continue
		}
		dmg := float32(float64((float64(impact*impact)+impact)/2*7*doubleR) + 1)
		_, _, died := s.damageMob(e, dmg, info.typeName, nil, &info)
		if died && src.entity != nil {
			s.chargedCreeperSkull(src.entity, e)
		}
		if _, ok := s.entities.addMobMotion(e.ID, kb); ok {
			e.NeedsSync = true
		}
	}
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay || sess.dimName() != src.dim {
			return true
		}
		px, py, pz, _, _, _ := sess.Pos()
		impact, kb, ok := s.playerBlastImpulse(blast, sess, px, py, pz)
		if !ok {
			return true
		}
		// The explosion packet conveys only the impulse. A subsequent hurt
		// update carries the full velocity, including ordinary vertical drift.
		eid := sess.entityID.Load()
		velocity, _ := s.entities.playerTravelMotion(eid)
		for i := range velocity {
			velocity[i] += kb[i]
		}
		if s.entities.resumePlayerTravelMotion(eid, velocity) {
			// Publish the impulse like takeoff, before travel applies drag.
			sess.supportMotionPending = supportMotionOnTakeoff
		} else {
			s.entities.SetMotion(eid, velocity[0], velocity[1], velocity[2])
		}
		sess.explodeImpact = &[3]float64{px, py, pz}
		sess.explodeCause = -1
		if src.entity != nil {
			sess.explodeCause = src.entity.Type
		}
		if sess.mode() != GameModeSpectator && !(sess.mode() == GameModeCreative && sess.flying) {
			hitPlayers[sess.entityID.Load()] = kb
			dmg := float32(float64((float64(impact*impact)+impact)/2*7*doubleR) + 1)
			s.damageWith(sess, dmg, src.deathMessage(sess), src.damage)
		}
		return true
	})

	s.blastItemEntities(src, blastItems, x, y, z, radius, grief)
	s.blastExperienceOrbs(src, blast, blastOrbs)

	// End crystals in range take explosion damage too (removed, no
	// chain blast).
	if radius > 0 {
		s.explodeHurtEndCrystals(src, x, y, z, radius)
	}

	// interactWithBlocks, DESTROY_WITH_DECAY — the vanilla order is
	// shuffle → per-cell onExplosionHit → popResource per dropped stack.
	if grief {
		dropRadius := radius
		if src.entity == nil && !s.gameRuleBool("minecraft:block_explosion_drop_decay") {
			dropRadius = 0
		}
		s.explodeDestroyBlocks(src, positions, dropRadius)
	}

	// finalizeExplosion's fire pass (setFire): for every destroyed
	// cell a 1-in-3 roll puts base fire where the cell is now air
	// and the block below renders solid.
	if setFire && grief {
		for _, pos := range positions {
			if rand.Intn(3) != 0 {
				continue
			}
			cur := d.w.GetBlock(pos)
			if cur != world.Air {
				continue
			}
			below := pos
			below.Y--
			if bn, ok := blockNameAt(d, below); ok && bn != "air" {
				s.setNaturalBlock(d, pos, plainFire)
			}
		}
	}

	// One explode packet per player within 64 blocks; the victim's own
	// packet carries the knockback vector, everyone else's omits it.
	// Keeping the blocks selects the single puff at any radius.
	// The hit count and both block particle entries are still present.
	particleID := int32(30) // explosion
	if radius >= 2.0 && grief {
		particleID = 29 // explosion_emitter
	}
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay || sess.dimName() != src.dim {
			return true
		}
		px, py, pz, _, _, _ := sess.Pos()
		if float64((px-x)*(px-x))+float64((py-y)*(py-y))+float64((pz-z)*(pz-z)) >= 4096 {
			return true
		}
		var b protocol.Buffer
		b.Double(x)
		b.Double(y)
		b.Double(z)
		b.Float(radius)
		b.Int(int32(blockCount))
		if kb, ok := hitPlayers[sess.entityID.Load()]; ok {
			b.Bool(true)
			b.Double(kb[0])
			b.Double(kb[1])
			b.Double(kb[2])
		} else {
			b.Bool(false)
		}
		b.VarInt(particleID)
		b.VarInt(699 + 1) // entity.generic.explode holder
		src.writeBlockParticles(&b)
		_ = sess.write(sess.ids().PlayExplode, b.Bytes())
		return true
	})
	sendMotion := func(eid int32, kb [3]float64, skipEID int32) {
		body := encodeEntityMotion(eid, kb[0], kb[1], kb[2])
		s.sessions.Range(func(_, v any) bool {
			sess := v.(*Session)
			if sess.state.Load() != StatePlay || sess.dimName() != src.dim || sess.entityID.Load() == skipEID {
				return true
			}
			_ = sess.write(sess.ids().PlaySetEntityMotion, body)
			return true
		})
	}
	for eid, kb := range hitPlayers {
		sendMotion(eid, kb, eid)
	}
}

// blastExposure measures the fraction of a body's sample points that
// see the blast origin through collision shapes. Horizontal samples are
// offset to center the unused fraction. Vertical samples start at the
// feet. Liquid occupancy alone does not shield a body.
func blastExposure(d *dimension, box cellBox, origin [3]float64) float64 {
	var step, offset, span [3]float64
	for axis := range step {
		span[axis] = box[axis+3] - box[axis]
		step[axis] = 1 / (2*span[axis] + 1)
		if step[axis] <= 0 {
			return 0
		}
		if axis != 1 {
			offset[axis] = (1 - float64(math.Floor(1/step[axis])*step[axis])) * .5
		}
	}
	var visible, total int
	for i := 0.; i <= 1; i += step[0] {
		x := box[0] + float64(i*span[0]) + offset[0]
		for j := 0.; j <= 1; j += step[1] {
			y := box[1] + float64(j*span[1])
			for k := 0.; k <= 1; k += step[2] {
				point := [3]float64{x, y, box[2] + float64(k*span[2]) + offset[2]}
				total++
				if clipLevel(d, point, origin, measuredCollisionShapeAt, clipFluidNone).miss {
					visible++
				}
			}
		}
	}
	return float64(float32(visible) / float32(total))
}

func mobBlastBox(e *Entity) cellBox {
	size := entityBBDims(e)
	half, height := float64(float32(size[0])*.5), float64(float32(size[1]))
	return cellBox{e.X - half, e.Y, e.Z - half, e.X + half, e.Y + height, e.Z + half}
}

// explodeDestroyBlocks shuffles the affected cells, rolls block loot
// with the selected decay radius (zero disables decay), writes air
// with flag 3, and calls wasExploded — TNT cells chain-prime with the
// short fuse.
func (s *Server) explodeDestroyBlocks(src explosionSource, positions []world.Pos, radius float32) {
	d := s.dims[src.dim]
	if d == nil {
		return
	}
	for i := len(positions) - 1; i > 0; i-- {
		j := rand.Intn(i + 1)
		positions[i], positions[j] = positions[j], positions[i]
	}
	var drops []struct {
		pos   world.Pos
		stack ItemStack
	}
	var chains []world.Pos
	for _, pos := range positions {
		cur := d.w.GetBlock(pos)
		name, ok := world.StateOwner(cur)
		if !ok || cur == world.Air {
			continue
		}
		// dropFromExplosion — TNT overrides it false; the cell clears
		// and chains instead of rolling its loot table.
		isTnt := name == "tnt"
		if !isTnt {
			for _, st := range s.rollExplosionLoot(src.entity, "blocks/"+name, cur, pos, d, radius) {
				// addOrAppendStack: the incoming stack pours into the
				// first collectors that still merge (each capped at
				// 16 via ItemEntity.merge); only overflow founds a new
				// collector at this cell.
				for i := range drops {
					dr := &drops[i]
					if !dr.stack.Stackable(st) || dr.stack.Count >= 16 {
						continue
					}
					move := 16 - dr.stack.Count
					if move > st.Count {
						move = st.Count
					}
					dr.stack.Count += move
					st.Count -= move
					if st.Count <= 0 {
						break
					}
				}
				if st.Count > 0 {
					drops = append(drops, struct {
						pos   world.Pos
						stack ItemStack
					}{pos, st})
				}
			}
		}
		s.setNaturalBlock(d, pos, world.Air)
		if isBeeNestBlock(cur) {
			// BeehiveBlock.onExplosionHit tail: the 8x6x8 box sweep
			// runs unconditionally. The occupants themselves vanish
			// with the block entity — BeehiveBlockEntity overrides
			// no preRemoveSideEffects and onExplosionHit never calls
			// emptyAllLivingFromHive — so only free bees in the box
			// get a target.
			s.angerNearbyBees(d, pos)
		}
		if isTnt {
			chains = append(chains, pos)
		}
	}
	// popResource per collected stack — item entities spawn after their
	// block's air write, matching the StackCollector tail.
	if s.gameRuleBool("minecraft:block_drops") {
		for _, dr := range drops {
			s.spawnItemDrop(d.name, dr.pos, dr.stack)
		}
	}
	for _, pos := range chains {
		s.primeTntBlock(d, pos, tntShortFuse(tntFuseTicks))
	}
}

// explosionResistFor is ExplosionDamageCalculator.getBlockExplosionResistance:
// absent when the cell is air holding no fluid, otherwise the max of
// the block's and the fluid's resistance (water/lava carry 100).
func explosionResistFor(w *world.World, pos world.Pos) (float32, bool) {
	blk := w.GetBlock(pos)
	kind, _, hasFluid := fluidOf(blk)
	if blk == world.Air && !hasFluid {
		return 0, false
	}
	name, _ := world.StateOwner(blk)
	res := blastResistance[name]
	var fres float32
	if hasFluid && (kind == fluidWater || kind == fluidLava) {
		fres = 100
	}
	if fres > res {
		res = fres
	}
	return res, true
}

// tntOnPlace is TntBlock.onPlace: a TNT written next to a signal primes
// and removes itself inside the write (callers re-read the cell after
// writeOnPlace, so the world shows air).
func (s *Server) tntOnPlace(d *dimension, pos world.Pos, blk world.Block) {
	name, _ := world.StateOwner(blk)
	if name != "tnt" {
		return
	}
	if !rsHasNeighborSignal(d, pos) {
		return
	}
	d.w.SetBlock(pos, world.Air)
	s.primeTntBlock(d, pos, tntFuseTicks)
}

// tntNeighborChanged is TntBlock.neighborChanged: any write next to a
// TNT re-evaluates hasNeighborSignal and primes+removes it.
func (s *Server) tntNeighborChanged(d *dimension, pos world.Pos) {
	cur := d.w.GetBlock(pos)
	name, _ := world.StateOwner(cur)
	if name != "tnt" {
		return
	}
	if !rsHasNeighborSignal(d, pos) {
		return
	}
	s.setNaturalBlock(d, pos, world.Air)
	s.primeTntBlock(d, pos, tntFuseTicks)
}

// useTnt is TntBlock.useItemOn: flint_and_steel and fire_charge prime
// the block — it clears with flag 11 (the |8 bit also runs the
// removeBlock path), the flint wears 1 point, the charge shrinks by
// one (creative keeps the item), and ITEM_USED lands for the held item.
// Returns false when the held item is neither.
func (s *Server) useTnt(sess *Session, d *dimension, pos world.Pos) bool {
	return s.useTntInHand(sess, d, pos, 0)
}

func (s *Server) useTntInHand(sess *Session, d *dimension, pos world.Pos, hand int32) bool {
	held, slot := sess.stackForHand(hand)
	iname, ok := itemNameOf(held.ID)
	if !ok {
		return false
	}
	flint := iname == "flint_and_steel"
	if !flint && iname != "fire_charge" {
		return false
	}
	if s.primeTntBlock(d, pos, tntFuseTicks) == nil {
		// tnt_explodes=false: vanilla shows the disabled overlay and
		// returns InteractionResult.PASS — the use falls through to the
		// item's own useOn, so flint_and_steel still places fire.
		s.sendActionBar(sess, component{translate: "block.minecraft.tnt.disabled"})
		return false
	}
	s.setNaturalBlock(d, pos, world.Air)
	if flint {
		s.wearSlot(sess, slot, 1)
	} else if sess.mode() != GameModeCreative {
		sess.consumeSlot(slot, 1)
	}
	sess.addItemStat(statUsed, held.ID, 1)
	return true
}
