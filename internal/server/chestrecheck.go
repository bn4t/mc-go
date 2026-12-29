package server

import (
	"math"
	"strings"

	"mc-go/internal/world"
)

// Block interaction uses the effective attribute, including the creative
// mode modifier.
func playerBlockInteractionRange(sess *Session) float64 {
	base := 4.5
	mods := map[string]attrMod{}
	if entity, ok := sess.server.entities.Get(sess.entityID.Load()); ok {
		if value, ok := entity.AttrBase["block_interaction_range"]; ok {
			base = value
		}
		for name, modifier := range entity.AttrMods["block_interaction_range"] {
			mods[name] = modifier
		}
	}
	if sess.mode() == GameModeCreative {
		if _, ok := mods[attrModCreativeBlockRange]; !ok {
			mods[attrModCreativeBlockRange] = attrMod{value: 0.5}
		}
	}
	value := attrValue(base, mods)
	if math.IsNaN(value) {
		return 0
	}
	return min(64, max(0, value))
}

type chestPlayerBounds struct{ x, y, z, eyeY, half, height float64 }

func chestBoundsOf(sess *Session) chestPlayerBounds {
	x, y, z, _, _, _ := sess.Pos()
	pose := int32(0)
	scale := 1.0
	if entity, ok := sess.server.entities.Get(sess.entityID.Load()); ok {
		pose = entity.Pose
		if value, ok := entity.AttrBase["scale"]; ok {
			scale = value
		}
		scale = attrValue(scale, entity.AttrMods["scale"])
	}
	if math.IsNaN(scale) {
		scale = 0.0625
	}
	narrow := float32(min(16, max(0.0625, scale)))
	half, height := playerPoseDimsAtScale(pose, narrow)
	eyeScale := narrow
	if pose == 2 || pose == 7 {
		eyeScale = 1
	}
	return chestPlayerBounds{x, y, z, y + float64(float32(playerPoseEyeHeight(pose))*eyeScale), half, height}
}

func chestMenuInRange(sess *Session, pos world.Pos) bool {
	return withinPlayerBlockInteractionRange(sess, pos, 4)
}

// Block use, picking and mining allow one extra block of reach.
func (sess *Session) withinBlockActionRange(pos world.Pos) bool {
	if sess.ver.Protocol == ProtocolVersion {
		return withinPlayerBlockInteractionRange(sess, pos, 1)
	}
	return withinReach(sess, pos, reachSurvival+1)
}

func withinPlayerBlockInteractionRange(sess *Session, pos world.Pos, extra float64) bool {
	bounds := chestBoundsOf(sess)
	dx := bounds.x - min(max(bounds.x, float64(pos.X)), float64(pos.X+1))
	dy := bounds.eyeY - min(max(bounds.eyeY, float64(pos.Y)), float64(pos.Y+1))
	dz := bounds.z - min(max(bounds.z, float64(pos.Z)), float64(pos.Z+1))
	reach := playerBlockInteractionRange(sess) + extra
	return float64(dx*dx)+float64(dy*dy)+float64(dz*dz) < reach*reach
}

func (s *Server) scheduleChestRecheck(d *dimension, pos world.Pos) {
	if s.ticks == nil {
		return
	}
	name, _ := world.StateOwner(d.w.GetBlock(pos))
	kind := tickChestRecheck
	if name == "trapped_chest" {
		kind = tickTrappedChestRecheck
	} else if name != "chest" {
		return
	}
	s.ticks.schedule(schedKey{dim: d.name, pos: pos, kind: kind}, s.TickCount()+5)
}

// Delta callbacks distinguish an actual first increment/last decrement.
// Recounts compare positive occupancy, including recovery from negatives.
func (s *Server) chestOpenerEffects(sess *Session, d *dimension, pos world.Pos, before, after int, recount bool) {
	block := d.w.GetBlock(pos)
	if !isChestBlock(block) {
		return
	}
	s.queueChestBlockEvent(d, pos, block, after)
	opens := before == 0 && after > 0
	closes := before > 0 && after == 0
	if recount {
		opens = before <= 0 && after > 0
		closes = before > 0 && after <= 0
	}
	event, sound := "", ""
	if opens {
		event = "container_open"
		sound = chestHingeSound(block, true)
	}
	if closes {
		event = "container_close"
		sound = chestHingeSound(block, false)
	}
	if event != "" {
		s.chestLidSound(d, pos, block, sound)
		s.emitGameEvent(d, event, float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5, sess, "")
	}
	if opens && !recount {
		s.scheduleChestRecheck(d, pos)
	}
	name, _ := world.StateOwner(block)
	if name == "trapped_chest" && before != after {
		s.rsNeighborFanOut(d, pos)
		s.rsNeighborFanOut(d, world.Pos{X: pos.X, Y: pos.Y - 1, Z: pos.Z})
	}
}

func (s *Server) chestRecheckTick(d *dimension, pos world.Pos, kind tickKind) {
	expected := "chest"
	if kind == tickTrappedChestRecheck {
		expected = "trapped_chest"
	}
	if !isBlockNamed(d.w.GetBlock(pos), expected) {
		return
	}
	d.chests.mu.Lock()
	storage := d.chests.chests[pos]
	if storage == nil {
		d.chests.mu.Unlock()
		return
	}
	before, rangeBefore := storage.openers, storage.maxOpenRange
	d.chests.mu.Unlock()
	count := 0
	maxRange := 0.0
	radius := rangeBefore + 4
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess.dimension() != d || sess.mode() == GameModeSpectator {
			return true
		}
		sess.windowMu.Lock()
		w := sess.window
		owns := w != nil && w.dim == d && (w.chest == storage || w.chestOther == storage)
		sess.windowMu.Unlock()
		if !owns {
			return true
		}
		body := chestBoundsOf(sess)
		if body.x+body.half <= float64(pos.X)-radius || body.x-body.half >= float64(pos.X+1)+radius || body.y+body.height <= float64(pos.Y)-radius || body.y >= float64(pos.Y+1)+radius || body.z+body.half <= float64(pos.Z)-radius || body.z-body.half >= float64(pos.Z+1)+radius {
			return true
		}
		count++
		maxRange = max(maxRange, playerBlockInteractionRange(sess))
		return true
	})
	d.chests.mu.Lock()
	storage.openers = count
	storage.maxOpenRange = maxRange
	d.chests.mu.Unlock()
	s.chestOpenerEffects(nil, d, pos, before, count, true)
	if count > 0 {
		s.scheduleChestRecheck(d, pos)
	}
}

func chestMenuStillValid(sess *Session, w *openWindow) bool {
	if w.dim != sess.dimension() {
		return false
	}
	for slot := 0; slot < w.containerSize(); slot += chestSlots {
		storage, pos, _ := w.chestSlot(slot)
		name, _ := world.StateOwner(w.dim.w.GetBlock(pos))
		w.dim.chests.mu.Lock()
		same := w.dim.chests.chests[pos] == storage
		w.dim.chests.mu.Unlock()
		if !same || !chestBackingNameCompatible(w.chestBlockName, name) || !chestMenuInRange(sess, pos) {
			return false
		}
	}
	return true
}

// ServerPlayer validates its open menu on player ticks, also while frozen.
// Broadcast queued slot changes first, then retire invalid backing storage.
func (s *Server) validateBlockMenu(sess *Session) {
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w != nil && !blockMenuStillValid(sess, w) {
		s.retireMenu(sess, w)
	}
}

// The packet handlers can run between a block change and the next player
// tick. Reject late input immediately and leave cleanup to the tick.
func blockMenuStillValid(sess *Session, w *openWindow) bool {
	switch {
	case w.chest != nil:
		return chestMenuStillValid(sess, w)
	case w.kind == menuBeacon:
		return beaconMenuStillValid(sess, w)
	case sess.ver.Protocol != ProtocolVersion || !w.isBlockMenu():
		return true
	}
	d := w.dim
	if d == nil || d != sess.dimension() || !withinPlayerBlockInteractionRange(sess, w.pos, 4) {
		return false
	}
	blk := d.w.GetBlock(w.pos)
	if isWorkstationMenu(w.kind) {
		switch w.kind {
		case menuCrafting:
			return isCraftingTableBlock(blk)
		case menuAnvil:
			return blockTagHas("anvil", blockName(blk))
		default:
			return w.container != nil && isBlockNamed(blk, w.container.block)
		}
	}
	// Changing a block state (e.g. facing) preserves storage. Removing and
	// placing the same block in one tick produces a different block entity.
	switch {
	case w.ender != nil:
		return isEnderChestBlock(blk) && w.enderAccess != nil && d.enderAccess[w.pos] == w.enderAccess
	case w.hopper != nil:
		d.hoppers.mu.Lock()
		same := d.hoppers.hoppers[w.pos] == w.hopper
		d.hoppers.mu.Unlock()
		return same && isHopperBlock(blk)
	case w.furnace != nil:
		d.furnaces.mu.Lock()
		same := d.furnaces.furnaces[w.pos] == w.furnace
		d.furnaces.mu.Unlock()
		kind, _, _ := furnaceVariant(blk)
		return same && isFurnaceBlock(blk) && kind == w.kind
	case w.container != nil:
		d.containers.mu.Lock()
		defer d.containers.mu.Unlock()
		if d.containers.containers[w.pos] != w.container || !isBlockNamed(blk, w.container.block) {
			return false
		}
		if w.kind == menuLectern {
			return readableLecternBook(w.container.slots[lecternSlot])
		}
		return true
	}
	return false
}

func (w *openWindow) isBlockMenu() bool {
	return w.vehicle == nil && (w.craft != nil || w.chest != nil || w.ender != nil || w.hopper != nil || w.furnace != nil || w.container != nil)
}

func isWorkstationMenu(kind int32) bool {
	switch kind {
	case menuCrafting, menuAnvil, menuSmithing, menuGrindstone, menuStonecutter, menuCartographyTable, menuLoom, menuEnchantment:
		return true
	}
	return false
}

// Compatible copper tool states retain the same live chest entity. Ordinary
// replacement still fails the storage identity check above.
func chestBackingNameCompatible(initial, current string) bool {
	copper := func(name string) bool { return name == "copper_chest" || strings.HasSuffix(name, "_copper_chest") }
	return initial == current || copper(initial) && copper(current)
}
