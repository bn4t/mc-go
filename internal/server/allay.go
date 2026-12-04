package server

import (
	"math"
	"math/rand"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Allay constants measured from vanilla 26.2 (Allay/AllayAi/
// GoAndGiveItemsToTarget): noteblock vibrations are selected within
// 16 blocks and remembered for 600 ticks; the deposit target is the noteblock's
// above() while the memory is fresh and the block still stands (within
// 1024 blocks), else the liked player's position; the allay throws one
// inventory item per tick once its eye position is within 3.0 of the
// target. Item pickup reach is a 1-block box (ITEM_PICKUP_REACH).
const (
	allayNoteListenerRadius = 16
	allayNoteblockForget    = 600
	allayNoteblockRange     = 1024.0
	allayThrowDist          = 3.0
	allayPickupReach        = 1.5
	allayEyeHeight          = 0.36
	// allayJukeboxRadius is GameEvent.JUKEBOX_PLAY's notificationRadius
	// — the JukeboxListener only hears plays within 10 blocks.
	allayJukeboxRadius = 10.0
)

// allayThrowPitches is Allay.THROW_SOUND_PITCHES — the pitch pool
// ALLAY_THROW samples from on each throw (Util.getRandom).
var allayThrowPitches = []float32{
	0.5, 0.5625, 0.625, 0.75, 0.9375, 1, 1, 1, 1.125, 1.25,
	1.5, 1.875, 2, 2.25, 2.5, 3, 3.75, 4,
}

func isAllay(e *Entity) bool {
	name, ok := EntityTypeName(e.Type)
	return ok && name == "allay"
}

type allayNoteState struct {
	vibrationState
	pos       world.Pos
	dimension string
	remaining int32
}

const allayNoteEventName = "note_block_play"

// allayNoteEvent selects a playable note while the trigger still owns the world.
func (s *Server) allayNoteEvent(d *dimension, pos world.Pos, source [16]byte) {
	now := s.TickCount()
	x, y, z := float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5
	s.entities.mu.Lock()
	defer s.entities.mu.Unlock()
	for _, e := range s.entities.byID {
		if e.Dim != d.name || !isAllay(e) || e.Dormant || e.Dying || e.NoAI {
			continue
		}
		listener := &e.allayNote
		if listener.cur != nil || listener.remaining > 0 && (listener.dimension != d.name || listener.pos != pos) {
			continue
		}
		// The listener position is the Allay's eye. Dispatch measures
		// integer cells while travel retains the precise distance.
		ey := e.Y + allayEyeHeight
		dx := math.Floor(e.X) - float64(pos.X)
		dy := math.Floor(ey) - float64(pos.Y)
		dz := math.Floor(e.Z) - float64(pos.Z)
		if dx*dx+dy*dy+dz*dz > allayNoteListenerRadius*allayNoteListenerRadius {
			continue
		}
		if s.vibrationOccluded(d, x, y, z, e.X, ey, e.Z) {
			continue
		}
		dx, dy, dz = e.X-x, ey-y, e.Z-z
		listener.selectCandidate(vibration{
			event: allayNoteEventName, freq: gameEventFrequency[allayNoteEventName],
			x: x, y: y, z: z, dist: math.Sqrt(dx*dx + dy*dy + dz*dz),
			selectTick: now, source: source,
		})
	}
}

func (s *Server) allayNoteStep(e *Entity, now int64) {
	timer := &e.allayNote
	if (timer.remaining == 0 && timer.sel == nil && timer.cur == nil) ||
		e.Dormant || e.Dying || e.NoAI || !s.mobInSimulationRange(e) {
		return
	}
	s.entities.mu.Lock()
	defer s.entities.mu.Unlock()
	if timer.remaining > 0 {
		timer.remaining--
	}
	timer.begin(now)
	heard := timer.advance()
	if heard == nil {
		return
	}
	timer.travel = 0
	if heard.event != allayNoteEventName {
		return
	}
	pos := world.Pos{X: int(math.Floor(heard.x)), Y: int(math.Floor(heard.y)), Z: int(math.Floor(heard.z))}
	if timer.remaining > 0 && (timer.dimension != e.Dim || timer.pos != pos) {
		return
	}
	timer.pos, timer.dimension, timer.remaining = pos, e.Dim, allayNoteblockForget
}

const (
	allayLikedNoteMemory    = "minecraft:liked_noteblock"
	allayNoteCooldownMemory = "minecraft:liked_noteblock_cooldown_ticks"
	allayLikedPlayerMemory  = "minecraft:liked_player"
)

func (e *Entity) saveAllayMemory(tag map[string]any) {
	n := e.allayNote
	memories := map[string]any{}
	if e.HasLikedPlayer {
		memories[allayLikedPlayerMemory] = map[string]any{"value": uuidInts(e.LikedPlayer)}
	}
	if n.remaining > 0 {
		memories[allayLikedNoteMemory] = map[string]any{"value": map[string]any{
			"dimension": n.dimension,
			"pos":       []int32{int32(n.pos.X), int32(n.pos.Y), int32(n.pos.Z)},
		}}
		memories[allayNoteCooldownMemory] = map[string]any{"value": n.remaining}
	}
	tag["Brain"] = map[string]any{"memories": memories}
	tag["listener"] = n.vibrationState.saved()
}

func (e *Entity) loadAllaySavedFields(tag map[string]any) {
	n := allayNoteState{vibrationState: vibrationStateFromNBT(tag["listener"])}
	brain, _ := tag["Brain"].(map[string]any)
	memories, _ := brain["memories"].(map[string]any)
	liked, _ := memories[allayLikedNoteMemory].(map[string]any)
	global, _ := liked["value"].(map[string]any)
	dim, _ := global["dimension"].(string)
	pos, valid := nbtIntVec3(global["pos"])
	cooldown, _ := memories[allayNoteCooldownMemory].(map[string]any)
	remaining, _ := cooldown["value"].(int32)
	if valid && dim != "" && remaining > 0 {
		n.pos, n.dimension, n.remaining = pos, dim, remaining
	}
	e.allayNote = n

	playerMemory, _ := memories[allayLikedPlayerMemory].(map[string]any)
	words, _ := playerMemory["value"].([]int32)
	e.LikedPlayer = [16]byte{}
	e.HasLikedPlayer = len(words) == 4
	if e.HasLikedPlayer {
		e.LikedPlayer = uuidFromInts(words)
	}

	equipment, _ := tag["equipment"].(map[string]any)
	mainHand, _ := equipment["mainhand"].(map[string]any)
	sample := itemFromNBT(mainHand)
	if sample.Empty() {
		sample = ItemStack{}
	}
	if sample != e.Equips[equipMainHand] {
		e.setAllaySample(sample)
		if e.syncInit {
			e.markEquipDelta(equipMainHand)
		}
	}
}

func (e *Entity) setAllaySample(sample ItemStack) {
	if sample.Empty() {
		delete(e.Equips, equipMainHand)
		return
	}
	if e.Equips == nil {
		e.Equips = make(map[int32]ItemStack)
	}
	e.Equips[equipMainHand] = sample
}

// allayEquip broadcasts the allay's MAIN_HAND slot.
func (s *Server) allayEquip(e *Entity, it ItemStack) {
	var b protocol.Buffer
	b.VarInt(e.ID)
	b.Byte(equipMainHand)
	writeSlot(&b, it)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != e.Dim {
			return true
		}
		_ = other.write(other.ids().PlaySetEquipment, body)
		return true
	})
}

// giveAllay implements Allay.mobInteract's item hand-off both ways:
// an empty allay hand takes one of the player's held stack into the
// MAINHAND equipment slot (sound ITEM_GIVEN, latches LIKED_PLAYER);
// an empty player hand on an allay holding an item takes it back
// (sound ITEM_TAKEN, allay swing, inventory items thrown out,
// LIKED_PLAYER erased, the hand item addItem'ed). Note the give path
// does NOT fill the allay's inventory — vanilla keeps the two
// separate, and only inventory items are thrown to a deposit target.
func (s *Server) giveAllay(sess *Session, eid int32, hand int32) {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !isAllay(e) {
		return
	}
	held, hslot := sess.stackForHand(hand)
	sample := e.Equips[equipMainHand]
	if sample.Empty() {
		if held.Empty() {
			return
		}
		one := held
		one.Count = 1
		s.entities.mu.Lock()
		e.setAllaySample(one)
		e.LikedPlayer = sess.uuid
		e.HasLikedPlayer = true
		s.entities.mu.Unlock()
		if sess.mode() == GameModeSurvival || sess.mode() == GameModeAdventure {
			sess.consumeSlot(hslot, 1)
		}
		s.allayEquip(e, one)
		// playSound(player, allay, ITEM_GIVEN, NEUTRAL, 2.0, 1.0) —
		// the causer's client plays it locally, everyone else hears
		// the packet.
		s.playSoundEntity(e.Dim, e.ID, 4, 6, 2.0, 1.0, sess)
		s.broadcastEntityAnimation(sess, sess.entityID.Load(), 0)
		return
	}
	// Take-back: player empty hand, MAIN_HAND only, allay holding.
	if !held.Empty() || hand != 0 {
		return
	}
	s.entities.mu.Lock()
	e.setAllaySample(ItemStack{})
	thrown := e.InvItem
	e.InvItem = ItemStack{}
	e.HasLikedPlayer = false
	s.entities.mu.Unlock()
	s.allayEquip(e, ItemStack{})
	s.playSoundEntity(e.Dim, e.ID, 5, 6, 2.0, 1.0, sess)
	// The allay swings MAIN_HAND (vanilla's swing on take-back) —
	// broadcast to every tracker.
	s.broadcastEntityAnimation(nil, e.ID, 0)
	// removeAllItems throws each inventory stack at the allay's own
	// position (BehaviorUtils.throwItem).
	if !thrown.Empty() {
		it := &Entity{
			Type: mustEntityType("item"),
			Dim:  e.Dim,
			X:    e.X, Y: e.Y, Z: e.Z,
			Item:        thrown,
			PickupDelay: 40,
			Thrower:     e.ID,
		}
		s.entities.Spawn(it)
		s.broadcastEntitySpawn(nil, *it)
	}
	// player.addItem(handItem): merge-or-new into the inventory;
	// whatever still doesn't fit drops at the player's feet.
	if rem, _ := sess.addStack(sample); !rem.Empty() {
		px, py, pz, _, _, _ := sess.Pos()
		it := &Entity{
			Type: mustEntityType("item"),
			Dim:  e.Dim,
			X:    px, Y: py, Z: pz,
			Item:        rem,
			PickupDelay: 40,
		}
		s.entities.Spawn(it)
		s.broadcastEntitySpawn(nil, *it)
	}
}

// allayTickStep runs the allay's observable AI: pick up a nearby item
// entity matching the held stack (GoToWantedItem's ground truth once
// reached), then throw one inventory item per tick at the deposit
// target once inside GoAndGiveItemsToTarget's 3-block gate.
func (s *Server) allayTickStep() {
	now := s.TickCount()
	s.entities.mu.RLock()
	var allays []*Entity
	for _, e := range s.entities.byID {
		if !isAllay(e) {
			continue
		}
		allays = append(allays, e)
	}
	s.entities.mu.RUnlock()
	for _, e := range allays {
		s.allayNoteStep(e, now)
		s.allayPickUpStep(e)
		s.allayThrowStep(e, now)
		s.allayDanceStep(e, now)
	}
}

// allayJukeboxEvent is Allay$JukeboxListener.handleGameEvent: a
// JUKEBOX_PLAY at pos starts the dance on every allay inside the
// event's 10-block notificationRadius (and remembers that pos); a
// JUKEBOX_STOP_PLAY clears the dance only on allays whose remembered
// pos matches the event's (or who remember none — that arm covers
// the load-from-save allay whose listener never saw a play).
// Jukebox/stop events aren't in the vibrations or warden_can_listen
// tags, so no sculk dispatch rides this — the allay listener is the
// only ear.
func (s *Server) allayJukeboxEvent(d *dimension, pos world.Pos, playing bool) {
	s.entities.mu.Lock()
	defer s.entities.mu.Unlock()
	cx, cy, cz := float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5
	for _, e := range s.entities.byID {
		if e.Dim != d.name || !isAllay(e) {
			continue
		}
		dx, dy, dz := e.X-cx, e.Y-cy, e.Z-cz
		if dx*dx+dy*dy+dz*dz > allayJukeboxRadius*allayJukeboxRadius {
			continue
		}
		if playing {
			// setJukeboxPlaying(pos,true): only an allay that is NOT
			// already dancing takes the new pos — the listener does
			// not re-aim a dancing allay. The pos is stored regardless
			// of the flag write, so a NoAI allay keeps re-aiming.
			if e.Dancing {
				continue
			}
			e.JukeboxPos, e.HasJukeboxPos = pos, true
			// setDancing gates on isEffectiveAi (NoAI blocks the flag
			// write) and isPanicking — a NoAI/panicking allay stores
			// the pos but never flips DATA_DANCING.
			if e.NoAI || e.PanicActive {
				continue
			}
			e.Dancing = true
		} else {
			if e.HasJukeboxPos && e.JukeboxPos != pos {
				continue
			}
			e.HasJukeboxPos = false
			if e.NoAI || e.PanicActive {
				continue
			}
			e.Dancing = false
		}
		e.MetaDirty = true
	}
}

// allayDanceStep is Allay.aiStep's server arm: heal 1.0 every 10
// ticks while alive, run the %20 shouldStopDancing check (no
// remembered pos, jukebox center beyond notificationRadius, or the
// block no longer a jukebox — the disc itself need not still play),
// and count down duplicationCooldown (DATA_CAN_DUPLICATE flips back
// true at 0).
func (s *Server) allayDanceStep(e *Entity, now int64) {
	if now%10 == 0 && e.Health > 0 {
		s.entities.Heal(e.ID, 1)
	}
	if e.Dancing && now%20 == 0 {
		stop := !e.HasJukeboxPos
		if !stop {
			cx, cy, cz := float64(e.JukeboxPos.X)+0.5, float64(e.JukeboxPos.Y)+0.5, float64(e.JukeboxPos.Z)+0.5
			dx, dy, dz := e.X-cx, e.Y-cy, e.Z-cz
			if dx*dx+dy*dy+dz*dz > allayJukeboxRadius*allayJukeboxRadius {
				stop = true
			}
		}
		if !stop {
			d := s.dims[e.Dim]
			if d == nil {
				stop = true
			} else if n, _ := world.StateOwner(d.w.GetBlock(e.JukeboxPos)); n != "jukebox" {
				stop = true
			}
		}
		if stop {
			s.entities.mu.Lock()
			e.Dancing, e.HasJukeboxPos = false, false
			e.MetaDirty = true
			s.entities.mu.Unlock()
		}
	}
	if e.DupCooldown > 0 {
		s.entities.mu.Lock()
		e.DupCooldown--
		if e.DupCooldown == 0 {
			e.MetaDirty = true
		}
		s.entities.mu.Unlock()
	}
}

// allayDuplicate is Allay.mobInteract's first arm: while the allay
// is dancing and DATA_CAN_DUPLICATE is set, a held #duplicates_allays
// item (amethyst_shard) click spawns a copy at its position —
// snapTo's position and rotation, persistenceRequired on both, the
// 6000-tick duplicationCooldown reset on both — then broadcast
// entity event 18 and the amethyst chime to everyone but the
// interactor, and one shard consumed (creative keeps its stack).
func (s *Server) allayDuplicate(sess *Session, eid int32, hand int32) bool {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !isAllay(e) || !e.Dancing || e.DupCooldown > 0 {
		return false
	}
	held, slot := sess.stackForHand(hand)
	if iname, _ := itemNameOf(held.ID); iname != "amethyst_shard" {
		return false
	}
	d := s.dims[e.Dim]
	if d == nil {
		return false
	}
	ne, nok := s.summonMobInit(d, "allay", e.X, e.Y, e.Z, e.NoAI, true)
	if nok {
		s.entities.mu.Lock()
		ne.Yaw, ne.Pitch, ne.HeadYaw = e.Yaw, e.Pitch, e.HeadYaw
		ne.PersistenceRequired = true
		ne.DupCooldown = 6000
		ne.MetaDirty = true
		e.PersistenceRequired = true
		e.DupCooldown = 6000
		e.MetaDirty = true
		s.entities.mu.Unlock()
	}
	s.broadcastEntityEvent(e.ID, 18)
	s.playSoundSrc(e.Dim, e.X, e.Y, e.Z,
		soundEventIDs["block.amethyst_block.chime"], srcNeutral, 2.0, 1.0, sess)
	if sess.mode() != GameModeCreative {
		sess.consumeSlot(slot, 1)
	}
	return true
}

// allayPickUpStep collects a nearby item matching the held sample.
func (s *Server) allayPickUpStep(e *Entity) {
	sample := e.Equips[equipMainHand]
	if sample.Empty() || (!e.InvItem.Empty() && e.InvItem.ID != sample.ID) {
		return
	}
	s.entities.mu.RLock()
	var item *Entity
	for _, it := range s.entities.byID {
		if it.Dim != e.Dim || it.Item.Empty() || it.FakeItem {
			continue
		}
		if it.PickupDelay > 0 {
			continue
		}
		name, ok := EntityTypeName(it.Type)
		if !ok || name != "item" {
			continue
		}
		dx, dy, dz := it.X-e.X, it.Y-e.Y, it.Z-e.Z
		if dx*dx+dy*dy+dz*dz > allayPickupReach*allayPickupReach {
			continue
		}
		if it.Item.ID != sample.ID {
			continue
		}
		item = it
		break
	}
	s.entities.mu.RUnlock()
	if item == nil {
		return
	}
	s.entities.mu.Lock()
	if e.InvItem.Empty() {
		e.InvItem = item.Item
	} else {
		e.InvItem.Count += item.Item.Count
	}
	s.entities.mu.Unlock()
	s.broadcastTakeItem(e.Dim, item.ID, e.ID, item.Item.Count)
	s.entities.Remove(item.ID)
	s.broadcastEntityRemoveIn(e.Dim, nil, []int32{item.ID})
	// Picked items land in the inventory only — MAINHAND keeps the
	// liked-give stack, so no equipment emit (InventoryCarrier.
	// pickUpItem writes the container, never the hand).
}

func allayNoteTarget(e *Entity, d *dimension) world.Pos {
	note := &e.allayNote
	if note.remaining <= 0 || note.dimension != e.Dim {
		return world.Pos{}
	}
	dx, dy, dz := e.X-float64(note.pos.X)-0.5, e.Y-float64(note.pos.Y)-0.5, e.Z-float64(note.pos.Z)-0.5
	if dx*dx+dy*dy+dz*dz > allayNoteblockRange*allayNoteblockRange || !isNoteBlock(d.w.GetBlock(note.pos)) {
		return world.Pos{}
	}
	return posAbove(note.pos, 1)
}

func allayInThrowRange(dx, dy, dz float64) bool {
	dy -= 0.6
	return dx*dx+dy*dy+dz*dz < allayThrowDist*allayThrowDist
}

// allayApproachDelivery brings a carried item into range of its deposit target.
func (s *Server) allayApproachDelivery(e *Entity) bool {
	if e.InvItem.Empty() || e.Dancing {
		return false
	}
	d := s.dims[e.Dim]
	if d == nil {
		return false
	}
	note := &e.allayNote
	if note.remaining > 0 && note.dimension == e.Dim && !chunkLoaded(d, note.pos.X>>4, note.pos.Z>>4) {
		return false
	}
	cx, cz := chunkCenterAt(e.X, e.Z)
	if !chunkSpawnReady(d, cx, cz) {
		return false
	}

	var dx, dy, dz, eyeOffset float64
	if target := allayNoteTarget(e, d); target != (world.Pos{}) {
		dx, dy, dz = float64(target.X)+0.5-e.X, float64(target.Y)+0.5-e.Y, float64(target.Z)+0.5-e.Z
	} else {
		if !e.HasLikedPlayer || e.LikedPlayer == ([16]byte{}) {
			return false
		}
		liked := s.sessionByUUID(e.LikedPlayer)
		if liked == nil || liked.state.Load() != StatePlay || !liked.spawned.Load() || liked.dimName() != e.Dim {
			return false
		}
		mode := liked.mode()
		if mode != GameModeSurvival && mode != GameModeCreative {
			return false
		}
		x, y, z, _, _, _ := liked.Pos()
		dx, dy, dz = x-e.X, y-e.Y, z-e.Z
		const playerRange = 64.0
		if dx*dx+dy*dy+dz*dz >= playerRange*playerRange {
			return false
		}
		eyeOffset = s.commandSourceEyeHeight(&dataEntity{sess: liked})
	}
	if allayInThrowRange(dx, dy, dz) {
		return false
	}

	const horizontalSpeed = 0.3
	const verticalSpeed = 0.15
	const steering = 0.25
	scale := horizontalSpeed / max(horizontalSpeed, math.Hypot(dx, dz))
	e.MotionX += steering * (dx*scale - e.MotionX)
	e.MotionY += steering * (clampTo(dy+eyeOffset, -verticalSpeed, verticalSpeed) - e.MotionY)
	e.MotionZ += steering * (dz*scale - e.MotionZ)
	bounds := entityBBDims(e)
	s.entityMove(e, d.w, bounds[0]/2, bounds[1], e.MotionX, e.MotionY, e.MotionZ, 0, 1, true)
	e.FallDist = 0
	e.NeedsSync = true
	return true
}

// allayThrowStep evaluates one allay's deposit target and throws one
// inventory item toward it.
func (s *Server) allayThrowStep(e *Entity, now int64) {
	if e.InvItem.Empty() {
		return
	}
	// GoAndGiveItemsToTarget.tick removes one inventory item per
	// behavior tick — the throw rate is one item per game tick.
	if now == e.LastThrow {
		return
	}
	d := s.dims[e.Dim]
	if d == nil {
		return
	}
	var tx, ty, tz float64
	targetBlock := allayNoteTarget(e, d)
	if targetBlock != (world.Pos{}) {
		tx, ty, tz = float64(targetBlock.X)+0.5, float64(targetBlock.Y)+0.5, float64(targetBlock.Z)+0.5
	} else if e.HasLikedPlayer {
		if sess := s.sessionByUUID(e.LikedPlayer); sess != nil && sess.dimName() == e.Dim {
			px, py, pz, _, _, _ := sess.Pos()
			tx, ty, tz = px, py, pz
			targetBlock = world.Pos{X: int(tx), Y: int(ty), Z: int(tz)}
		}
	}
	if targetBlock == (world.Pos{}) {
		return
	}
	dx, dy, dz := tx-e.X, ty-e.Y, tz-e.Z
	if !allayInThrowRange(dx, dy, dz) {
		return
	}
	s.entities.mu.Lock()
	e.LastThrow = now
	thrown := e.InvItem
	thrown.Count = 1
	e.InvItem.Count--
	if e.InvItem.Count <= 0 {
		e.InvItem = ItemStack{}
	}
	s.entities.mu.Unlock()

	// Aim above the destination to give the item room to arc. The
	// launch starts just below the Allay's eyes.
	aimY := dy + 1
	length := math.Sqrt(dx*dx + aimY*aimY + dz*dz)
	var vx, vy, vz float64
	if length >= 1e-5 {
		vx, vy, vz = 0.2*dx/length, 0.3*aimY/length, 0.2*dz/length
	}
	it := &Entity{
		Type:        mustEntityType("item"),
		Dim:         e.Dim,
		X:           e.X,
		Y:           e.Y + allayEyeHeight - 0.2,
		Z:           e.Z,
		MotionX:     vx,
		MotionY:     vy,
		MotionZ:     vz,
		VX:          int16(vx * 8000),
		VY:          int16(vy * 8000),
		VZ:          int16(vz * 8000),
		Item:        thrown,
		PickupDelay: 60, // ITEM_PICKUP_COOLDOWN on a thrown item
	}
	s.entities.Spawn(it)
	s.broadcastEntitySpawn(nil, *it)

	// AllayAi.onItemThrown: gameTime%7==0 && random<0.9 plays
	// ALLAY_THROW at a pitch drawn from THROW_SOUND_PITCHES.
	if now%7 == 0 && rand.Float64() < 0.9 {
		s.playSoundEntity(e.Dim, e.ID, 6, 6, 1.0, allayThrowPitches[rand.Intn(len(allayThrowPitches))], nil)
	}

	// The trigger's block pos is the target's block position's below:
	// for a noteblock deposit that resolves to the noteblock itself.
	below := world.Pos{X: targetBlock.X, Y: targetBlock.Y - 1, Z: targetBlock.Z}
	if e.HasLikedPlayer {
		if sess := s.sessionByUUID(e.LikedPlayer); sess != nil {
			blkName, _ := world.StateOwner(d.w.GetBlock(below))
			itemName, _ := itemNameOf(thrown.ID)
			s.fireAllayDropOnBlock(sess, blkName, itemName)
		}
	}
}
