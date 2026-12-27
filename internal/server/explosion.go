package server

import (
	"math"
	"math/rand"
	"strings"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func isWindCharge(name string) bool { return name == "wind_charge" || name == "breeze_wind_charge" }

// Keep a saved owner even if its chunk has not loaded yet. Only a
// resolved entity has an ID for the spawn packet and damage event.
func (s *Server) loadWindFlight(e *Entity, save map[string]any) {
	e.ProjOwner, e.HasProjOwner = numericEntityUUID(save["Owner"])
	e.arrowShooter = 0
	s.resolveWindOwner(e)
	// Numeric flags narrow through a floored signed byte.
	e.LeftOwner = int8(itemSavedShort(save["LeftOwner"], 0)) != 0
	e.HasBeenShot = int8(itemSavedShort(save["HasBeenShot"], 0)) != 0
}

func (s *Server) resolveWindOwner(e *Entity) {
	if e.HasProjOwner {
		if owner, ok := s.entities.GetPtr(e.arrowShooter); !ok || owner.UUID != e.ProjOwner {
			e.arrowShooter = s.entityIDByUUID(e.ProjOwner)
		}
	}
	e.Data = e.arrowShooter
}

// A wind charge accelerates without gravity until its first contact.
func (s *Server) windChargeTick(e *Entity, name string) {
	// Entity.tick's tickCount++ — feeds computeMargin's pick
	// ramp on the swept entity scan below.
	e.TicksLived++
	// applyInertia runs ahead of the move-vector raytrace on
	// vanilla's tick — the charge gains accelerationPower along
	// its own direction every tick (inertia 1.0, forever).
	s.applyHurtingInertia(e, name)
	// AbstractHurtingProjectile.tick's ownerless discard: an
	// unowned charge drops the tick its position leaves every
	// player-ticketed chunk.
	s.resolveWindOwner(e)
	if e.arrowShooter == 0 && !s.chunkTicketed(e.Dim, e.X, e.Z) {
		s.entities.Remove(e.ID)
		s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
		return
	}
	nx, ny, nz := e.X+e.MotionX, e.Y+e.MotionY, e.Z+e.MotionZ
	// AbstractHurtingProjectile.tick eases the facing 0.2 of the
	// way toward the post-inertia heading between the delta-add
	// and setPos — the charge's delta is post-applyInertia here
	// like vanilla's getDeltaMovement() read.
	rotateTowardsMovement(e, e.MotionX, e.MotionY, e.MotionZ, 0.2)
	// Test contact with the flag from the start of the frame. Crossing
	// the owner this frame does not authorize a hit until a later return.
	if s.windChargeImpact(e, [3]float64{nx, ny, nz}) {
		return
	}
	e.HasBeenShot = true
	if !e.LeftOwner {
		e.LeftOwner = s.projOutsideOwnerRange(e, nx, ny, nz)
	}
	s.entities.Update(e.ID, nx, ny, nz, e.Yaw, e.Pitch, false)
	// Wind charges ride sendChanges like the other hurting
	// projectiles — the bundled drift emit ships
	// set_entity_motion + projectile_power together.
	s.mobSyncFlush(e)
}

// Test only the segment up to the first blocking shape. Contact is
// the first face entered strictly before the segment ends. Starting
// inside one target still permits a hit on a later one.
func (s *Server) windChargeImpact(e *Entity, to [3]float64) bool {
	d := s.dimensionByName(e.Dim)
	if d == nil {
		return false
	}
	from := [3]float64{e.X, e.Y, e.Z}
	wall := clipLevel(d, from, to, measuredCollisionShapeAt, clipFluidNone)
	if border, hit := s.projectileBorderHit(e.Dim, from, wall.loc); hit {
		wall = border
	}
	if !wall.miss {
		to = wall.loc
	}
	best := 1.0
	var player *Session
	var target *Entity
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || sess.dead || sess.dimName() != e.Dim || sess.mode() == GameModeSpectator || !e.LeftOwner && sess.entityID.Load() == e.arrowShooter {
			return true
		}
		x, y, z, _, _, _ := sess.Pos()
		half, height := s.playerCollisionDims(&sess.playerRecord)
		if fraction, ok := projectileEntryFraction(from, to, e.TicksLived, x, y, z, half*2, height); ok && fraction < best {
			best, player = fraction, sess
		}
		return true
	})
	fireball := mustEntityType("fireball")
	s.entities.mu.RLock()
	for _, other := range s.entities.byID {
		if other.Dim != e.Dim || other.Type == EntityTypePlayer || other.Dying || other.Dormant || other.ID == e.ID || !e.LeftOwner && other.ID == e.arrowShooter {
			continue
		}
		// A large fireball can redirect. The two wind charge types fly
		// through one another.
		if !other.Living && other.Type != fireball {
			continue
		}
		size := entityBBDims(other)
		if fraction, ok := projectileEntryFraction(from, to, e.TicksLived, other.X, other.Y, other.Z, size[0], size[1]); ok && fraction < best {
			best, player, target = fraction, nil, other
		}
	}
	s.entities.mu.RUnlock()
	if player == nil && target == nil {
		if wall.miss {
			return false
		}
		dx, dy, dz := wall.face.step()
		s.windBurst(e, wall.loc[0]+float64(dx)*.25, wall.loc[1]+float64(dy)*.25, wall.loc[2]+float64(dz)*.25)
		return true
	}
	at := from
	for axis := range at {
		at[axis] += (to[axis] - from[axis]) * best
	}
	if player != nil {
		msg := translatable("death.attack.generic", literal(player.getName()))
		if e.arrowShooter != 0 {
			if owner := s.sessionByEntityID(e.arrowShooter); owner != nil {
				msg = translatable("death.attack.mob", literal(player.getName()), literal(owner.getName()))
			}
		}
		s.damageWith(player, 1.0, msg, damageSource{
			typeName: "wind_charge", cause: e.arrowShooter, direct: e.ID,
		})
	} else if target.Type == fireball {
		s.deflectRedirectable(e, target)
	} else {
		s.damageMob(target, 1, "wind_charge", nil, &damageInfo{typeName: "wind_charge", cause: e.arrowShooter, direct: e.ID})
	}
	s.windBurst(e, at[0], at[1], at[2])
	return true
}

// explodeProfile bundles the per-charge-type explode constants: blast
// radius, the SimpleExplosionDamageCalculator knockback multiplier
// (1.22 for the player's wind_charge, empty -> 1.0 for the breeze's),
// and the burst sound id. Radius and strength are single-precision
// values before they enter the double-precision impulse calculation.
func explodeProfile(src *Entity) (radius, kbMult float64, soundID int32) {
	if src.Type == mustEntityType("breeze_wind_charge") {
		return 3.0, 1.0, 210 // entity.breeze.wind_burst
	}
	return float64(float32(1.2)), float64(float32(1.22)), 1772 // entity.wind_charge.wind_burst
}

// windBurst uses the same exposure and direction as a damaging
// explosion. The charge pushes without blast damage. A direct hit
// has already applied its separate point of damage.
func (s *Server) windBurst(src *Entity, x, y, z float64) {
	d := s.dims[src.Dim]
	if d == nil {
		return
	}
	radius, kbMult, soundID := explodeProfile(src)
	playerCharge := src.Type == mustEntityType("wind_charge")
	// isSmall: radius < 2.0 picks the small emitter particle; the
	// breeze's 3.0 blast gets gust_emitter_large.
	particleID := int32(34) // gust_emitter_small
	if radius >= 2.0 {
		particleID = 33 // gust_emitter_large
	}
	positions := s.explodeBlockPositions(src.Dim, x, y, z, float32(radius))
	blockCount := len(positions)

	blast := blastForce{dim: d, origin: [3]float64{x, y, z}, reach: 2 * radius, multiplier: kbMult}
	hitPlayers := map[int32][3]float64{}
	s.entities.mu.RLock()
	var mobs []*Entity
	for _, e := range s.entities.byID {
		if (e.Living || e.Type == mustEntityType("fireball")) && !e.Dying && !e.Dormant && e.Type != EntityTypePlayer && e.Dim == src.Dim && e.ID != src.ID {
			if math.Abs(e.X-x) <= blast.reach && math.Abs(e.Y-y) <= blast.reach && math.Abs(e.Z-z) <= blast.reach {
				mobs = append(mobs, e)
			}
		}
	}
	s.entities.mu.RUnlock()
	for _, e := range mobs {
		_, kb, inRange := s.mobBlastImpulse(blast, e)
		if !inRange {
			continue
		}
		// Let the normal tracker publish a changed velocity after the
		// explosion and removal. A stationary, shielded mob stays silent.
		if _, ok := s.entities.addMobMotion(e.ID, kb); ok {
			e.NeedsSync = true
		}
	}
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay || sess.dimName() != src.Dim {
			return true
		}
		mode := sess.mode()
		if mode == GameModeSpectator {
			return true
		}
		px, py, pz, _, _, _ := sess.Pos()
		eid := sess.entityID.Load()
		_, kb, ok := s.playerBlastImpulse(blast, sess, px, py, pz)
		if !ok {
			return true
		}
		s.entities.applyWindImpulse(eid, kb)
		// The advancement witness and fall-damage context have separate
		// lifetimes, even when they start at the same position.
		impact := &[3]float64{px, py, pz}
		sess.explodeImpact = impact
		sess.explodeCause = src.Type
		if playerCharge {
			sess.impulseImpact = impact
			sess.impulseGraceTicks = max(sess.impulseGraceTicks, 40)
		} else {
			sess.impulseGraceTicks = 0
		}
		if mode != GameModeCreative || !sess.flying {
			hitPlayers[eid] = kb
		}
		return true
	})

	// interactWithBlocks: the block flips run inside explode(), ahead of
	// the packets ServerLevel sends after it returns.
	s.explodeTriggerBlocks(src, positions)

	// One explode packet per player within 64 blocks; the victim's own
	// packet carries the knockback vector, everyone else's omits it.
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay || sess.dimName() != src.Dim {
			return true
		}
		px, py, pz, _, _, _ := sess.Pos()
		if (px-x)*(px-x)+(py-y)*(py-y)+(pz-z)*(pz-z) >= 4096 {
			return true
		}
		var b protocol.Buffer
		b.Double(x)
		b.Double(y)
		b.Double(z)
		b.Float(float32(radius))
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
		b.VarInt(soundID + 1) // sound holder ids are one-based
		b.VarInt(0)           // empty block-particles weighted list
		_ = sess.write(sess.ids().PlayExplode, b.Bytes())
		return true
	})
	// The victim already received its impulse inside the explosion.
	sendMotion := func(eid int32, velocity [3]float64, skipEID int32) {
		body := encodeEntityMotion(eid, velocity[0], velocity[1], velocity[2])
		s.sessions.Range(func(_, v any) bool {
			sess := v.(*Session)
			if sess.state.Load() != StatePlay || sess.dimName() != src.Dim || sess.entityID.Load() == skipEID {
				return true
			}
			_ = sess.write(sess.ids().PlaySetEntityMotion, body)
			return true
		})
	}
	for eid, kb := range hitPlayers {
		sendMotion(eid, kb, eid)
	}

	s.entities.Remove(src.ID)
	s.broadcastEntityRemoveIn(src.Dim, nil, []int32{src.ID})
}

// explodeBlockPositions runs the vanilla blast sampler: 16x16x16 rays
// cast from the cube shell, each carrying power radius*(0.7+rand*0.6)
// that drains 0.225 per 0.3 step plus (resistance+0.3)*0.3 when the
// stepped block resists. Every in-bounds position stepped while power
// lasts joins the set — wind charges explode every block, air included.
// The explode packet's blockCount is the set's size; the same set feeds
// interactWithBlocks.
func (s *Server) explodeBlockPositions(dim string, cx, cy, cz float64, radius float32) []world.Pos {
	return s.explodeBlockPositionsRes(dim, cx, cy, cz, radius, func(w *world.World, pos world.Pos) (float32, bool) {
		return explosionResistance(w.GetBlock(pos))
	})
}

// explodeBlockPositionsRes is the sampler with the caller's
// ExplosionDamageCalculator resistance lookup — wind charges pass the
// barrier/bedrock-only calculator, TNT the real per-block table.
func (s *Server) explodeBlockPositionsRes(dim string, cx, cy, cz float64, radius float32, resFn func(*world.World, world.Pos) (float32, bool)) []world.Pos {
	w := s.dimWorld(dim)
	if w == nil {
		return nil
	}
	set := map[world.Pos]struct{}{}
	for xx := 0; xx < 16; xx++ {
		for yy := 0; yy < 16; yy++ {
		ray:
			for zz := 0; zz < 16; zz++ {
				if xx != 0 && xx != 15 && yy != 0 && yy != 15 && zz != 0 && zz != 15 {
					continue
				}
				xd := float64(xx)/15*2 - 1
				yd := float64(yy)/15*2 - 1
				zd := float64(zz)/15*2 - 1
				d := math.Sqrt(xd*xd + yd*yd + zd*zd)
				xd, yd, zd = xd/d, yd/d, zd/d
				xp, yp, zp := cx, cy, cz
				for power := float64(radius) * (0.7 + rand.Float64()*0.6); power > 0; power -= 0.22500001 {
					pos := world.Pos{X: int(math.Floor(xp)), Y: int(math.Floor(yp)), Z: int(math.Floor(zp))}
					if pos.Y < -64 || pos.Y > 319 {
						continue ray
					}
					if res, ok := resFn(w, pos); ok {
						power -= float64((res + 0.3) * 0.3)
					}
					if power > 0 {
						set[pos] = struct{}{}
					}
					xp += xd * 0.3
					yp += yd * 0.3
					zp += zd * 0.3
				}
			}
		}
	}
	positions := make([]world.Pos, 0, len(set))
	for pos := range set {
		positions = append(positions, pos)
	}
	return positions
}

// explodeTriggerBlocks runs vanilla's interactWithBlocks for a
// TRIGGER_BLOCK explosion (wind charges): the sampled positions are
// shuffled and each block's onExplosionHit fires — doors, trapdoors
// and fence gates toggle open when unpowered, buttons press and
// schedule their release, levers flip, lit candles extinguish. Breeze
// wind charges are gated on mobGriefing; the redstone neighbourhood
// update a manual flip produces is not simulated.
func (s *Server) explodeTriggerBlocks(src *Entity, positions []world.Pos) {
	if src.Type == mustEntityType("breeze_wind_charge") && !s.gameRuleBool("minecraft:mob_griefing") {
		return
	}
	d := s.dims[src.Dim]
	if d == nil || s.ticks == nil {
		return
	}
	// Util.shuffle: order across distinct blocks is unspecified.
	for i := len(positions) - 1; i > 0; i-- {
		j := rand.Intn(i + 1)
		positions[i], positions[j] = positions[j], positions[i]
	}
	for _, pos := range positions {
		blk := d.w.GetBlock(pos)
		name, ok := world.StateOwner(blk)
		if !ok {
			continue
		}
		s.explodeTriggerBlock(d, pos, strings.TrimPrefix(name, "minecraft:"), blk)
	}
}

// explodeTriggerBlock is one position's onExplosionHit dispatch.
func (s *Server) explodeTriggerBlock(d *dimension, pos world.Pos, name string, blk world.Block) {
	prop := func(p string) string {
		v, _ := world.StateProperty(blk, p)
		return v
	}
	switch {
	case strings.HasSuffix(name, "_door"):
		fam := windSoundFamily(name)
		// canOpenByWindCharge: every door but the iron one.
		if fam == "iron" || prop("powered") == "true" || prop("half") != "lower" {
			return
		}
		s.explodeToggleOpen(d, pos, blk, fam+"_door")
	case strings.HasSuffix(name, "_trapdoor"):
		fam := windSoundFamily(name)
		if fam == "iron" || prop("powered") == "true" {
			return
		}
		s.explodeToggleOpen(d, pos, blk, fam+"_trapdoor")
	case strings.HasSuffix(name, "_fence_gate"):
		if prop("powered") == "true" {
			return
		}
		s.explodeToggleOpen(d, pos, blk, windGateSoundFam(name))
	case strings.HasSuffix(name, "_button"):
		if prop("powered") == "true" {
			return
		}
		s.rsButtonPress(d, pos, name, blk)
	case name == "lever":
		s.rsLeverPull(d, pos, blk)
	case name == "candle" || strings.HasSuffix(name, "_candle"):
		if prop("lit") != "true" {
			return
		}
		nb, ok := world.WithProperty(blk, "lit", "false")
		if !ok {
			return
		}
		d.w.SetBlock(pos, nb)
		s.broadcastBlockState(d, pos, nb)
		s.broadcastParticles(d.name, 69, float64(pos.X)+0.5, float64(pos.Y)+0.6, float64(pos.Z)+0.5, 0, 0.1, 0, 0, 1)
		s.explodeBlockSound(d, pos, "candle.extinguish", 1, 1)
	}
}

// explodeToggleOpen flips a door/trapdoor/gate's open flag and plays
// the wood-family open/close sound at vanilla's random pitch band.
func (s *Server) explodeToggleOpen(d *dimension, pos world.Pos, blk world.Block, soundBase string) {
	open, _ := world.StateProperty(blk, "open")
	nb, ok := world.WithProperty(blk, "open", boolStr(open != "true"))
	if !ok {
		return
	}
	d.w.SetBlock(pos, nb)
	s.broadcastBlockState(d, pos, nb)
	if strings.HasSuffix(soundBase, "_door") {
		s.explodeDoorMirror(d, pos, nb)
	}
	sfx := ".open"
	if open == "true" {
		sfx = ".close"
	}
	s.explodeBlockSound(d, pos, soundBase+sfx, 1, float32(rand.Float64()*0.1+0.9))
}

// explodeDoorMirror writes a door's other half so it mirrors this
// half's new state with the half flag flipped — the sync vanilla gets
// from DoorBlock.updateShape propagating the changed half's state.
func (s *Server) explodeDoorMirror(d *dimension, pos world.Pos, nb world.Block) {
	half, _ := world.StateProperty(nb, "half")
	other := pos
	var otherHalf string
	if half == "lower" {
		other = world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z}
		otherHalf = "upper"
	} else {
		other = world.Pos{X: pos.X, Y: pos.Y - 1, Z: pos.Z}
		otherHalf = "lower"
	}
	ob := d.w.GetBlock(other)
	owner, ok := world.StateOwner(ob)
	if !ok || !strings.HasSuffix(strings.TrimPrefix(owner, "minecraft:"), "_door") {
		return
	}
	if oh, _ := world.StateProperty(ob, "half"); oh != otherHalf {
		return
	}
	mir, ok := world.WithProperty(nb, "half", otherHalf)
	if !ok || mir == ob {
		return
	}
	d.w.SetBlock(other, mir)
	s.broadcastBlockState(d, other, mir)
}

// explodeBlockSound broadcasts a positioned block sound (BLOCKS source)
// at the block's centre; vanilla's playSound reach is vol*16 blocks.
func (s *Server) explodeBlockSound(d *dimension, pos world.Pos, name string, vol, pitch float32) {
	soundID, ok := SoundEventID("block." + name)
	if !ok {
		return
	}
	x, y, z := float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5
	reach := float64(vol) * 16
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay || !sess.spawned.Load() || sess.dimName() != d.name {
			return true
		}
		px, py, pz, _, _, _ := sess.Pos()
		dx, dy, dz := px-x, py-y, pz-z
		if dx*dx+dy*dy+dz*dz > reach*reach {
			return true
		}
		var b protocol.Buffer
		b.VarInt(soundID + 1)
		b.VarInt(4) // SoundSource.BLOCKS
		b.Int(int32(x * 8))
		b.Int(int32(y * 8))
		b.Int(int32(z * 8))
		b.Float(vol)
		b.Float(pitch)
		b.Long(0)
		_ = sess.write(sess.ids().PlaySound, b.Bytes())
		return true
	})
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// windGateSoundFam is windSoundFamily for fence gates: the gate
// sounds drop the "wooden" prefix — oak's family is just
// "fence_gate", while cherry/bamboo/nether keep theirs.
func windGateSoundFam(name string) string {
	if fam := windSoundFamily(name); fam != "wooden" {
		return fam + "_fence_gate"
	}
	return "fence_gate"
}

// windSoundFamily maps a toggleable block's name to the sound-family
// prefix BlockSetType picks for it: wooden for the plain woods,
// nether_wood for crimson/warped, cherry_wood, bamboo_wood, copper for
// the copper variants (waxed included), stone for stone and
// polished_blackstone buttons, iron for the wind-charge-proof door and
// trapdoor.
func windSoundFamily(name string) string {
	switch strings.SplitN(name, "_", 2)[0] {
	case "iron":
		return "iron"
	case "copper", "exposed", "weathered", "oxidized", "waxed":
		return "copper"
	case "crimson", "warped":
		return "nether_wood"
	case "cherry":
		return "cherry_wood"
	case "bamboo":
		return "bamboo_wood"
	case "stone", "polished":
		return "stone"
	default:
		return "wooden"
	}
}

// explosionResistance feeds the blast sampler's per-step drain. Wind
// charges use SimpleExplosionDamageCalculator with the
// blocks_wind_charge_explosions immune tag ({barrier, bedrock}):
// immune blocks report the 3600000 wall, EVERY other block — obsidian
// and water included — returns the empty Optional and drains nothing.
func explosionResistance(state world.Block) (float32, bool) {
	owner, ok := world.StateOwner(state)
	if !ok {
		return 0, false
	}
	switch strings.TrimPrefix(owner, "minecraft:") {
	case "barrier", "bedrock":
		return 3600000, true
	}
	return 0, false
}

// --- powered-neighbour propagation -----------------------------------
//
// When a button or lever toggles it fires updateNeighbours: every
// neighbour of the control and every neighbour of the block it is
// attached to runs neighborChanged. Doors, trapdoors and fence gates
// answer by syncing their powered (and, when it differs, open) flag to
// the signal they sense — the mechanism vanilla wind-charge bursts lean
// on when a pressed button ends up reclosing a flipped door.

// explodeNeighborOffsets lists the six face directions.
var explodeNeighborOffsets = [6][3]int{
	{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1},
}

// explodeUpdateNeighboursAttached mirrors the shared updateNeighbours
// of FaceAttachedHorizontalDirectionalBlock (buttons, levers): every
// neighbour of pos runs neighborChanged, then every neighbour of the
// attached block — the block below for face=floor, above for ceiling,
// behind for wall — runs it too.
func (s *Server) explodeUpdateNeighboursAttached(d *dimension, pos world.Pos, blk world.Block) {
	for _, o := range explodeNeighborOffsets {
		s.rsNeighborChanged(d, world.Pos{X: pos.X + o[0], Y: pos.Y + o[1], Z: pos.Z + o[2]})
	}
	attached := world.Pos{X: pos.X, Y: pos.Y - 1, Z: pos.Z}
	switch face, _ := world.StateProperty(blk, "face"); face {
	case "ceiling":
		attached.Y = pos.Y + 1
	case "wall":
		// facing points the way the control faces; the mount sits
		// behind it.
		attached.Y = pos.Y
		switch f, _ := world.StateProperty(blk, "facing"); f {
		case "north":
			attached.Z = pos.Z + 1
		case "south":
			attached.Z = pos.Z - 1
		case "west":
			attached.X = pos.X + 1
		case "east":
			attached.X = pos.X - 1
		}
	}
	for _, o := range explodeNeighborOffsets {
		s.rsNeighborChanged(d, world.Pos{X: attached.X + o[0], Y: attached.Y + o[1], Z: attached.Z + o[2]})
	}
}

// explodeNeighborChanged is the powered/open sync vanilla's
// neighborChanged drives on doors, trapdoors and fence gates: when the
// sensed signal differs from the powered flag, powered is written (and
// open is forced to match, playing the open/close sound when it flips).
// Doors additionally sense through their other half.
func (s *Server) explodeNeighborChanged(d *dimension, pos world.Pos) {
	blk := d.w.GetBlock(pos)
	owner, ok := world.StateOwner(blk)
	if !ok {
		return
	}
	name := strings.TrimPrefix(owner, "minecraft:")
	var signal bool
	var base string
	switch {
	case strings.HasSuffix(name, "_door"):
		half, _ := world.StateProperty(blk, "half")
		other := pos
		if half == "lower" {
			other = world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z}
		} else if half == "upper" {
			other = world.Pos{X: pos.X, Y: pos.Y - 1, Z: pos.Z}
		}
		signal = rsHasNeighborSignal(d, pos) || rsHasNeighborSignal(d, other)
		base = windSoundFamily(name) + "_door"
	case strings.HasSuffix(name, "_trapdoor"):
		signal = rsHasNeighborSignal(d, pos)
		base = windSoundFamily(name) + "_trapdoor"
	case strings.HasSuffix(name, "_fence_gate"):
		signal = rsHasNeighborSignal(d, pos)
		base = windGateSoundFam(name)
	default:
		return
	}
	if cur, _ := world.StateProperty(blk, "powered"); cur == boolStr(signal) {
		return
	}
	nb := blk
	if cur, _ := world.StateProperty(blk, "open"); cur != boolStr(signal) {
		if nb2, ok := world.WithProperty(nb, "open", boolStr(signal)); ok {
			nb = nb2
		}
		sfx := ".close"
		if signal {
			sfx = ".open"
		}
		s.explodeBlockSound(d, pos, base+sfx, 1, float32(rand.Float64()*0.1+0.9))
	}
	if nb2, ok := world.WithProperty(nb, "powered", boolStr(signal)); ok {
		d.w.SetBlock(pos, nb2)
		s.broadcastBlockState(d, pos, nb2)
		if strings.HasSuffix(name, "_door") {
			s.explodeDoorMirror(d, pos, nb2)
		}
	}
}
