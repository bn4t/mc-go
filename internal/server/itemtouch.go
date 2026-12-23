package server

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

// playerItemTouchTick dispatches Player.aiStep touches for items and XP orbs.
// It keeps running while entity age, physics and pickup delays are frozen.
func (s *Server) playerItemTouchTick(sess *Session) {
	if !sess.gameplayTickReady() || !sess.spawned.Load() || sess.dead || sess.health <= 0 || sess.mode() == GameModeSpectator {
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	half, height := s.playerCollisionDims(&sess.playerRecord)
	minX, maxX, minY, maxY, minZ, maxZ := x-half-1, x+half+1, y-.5, y+height+.5, z-half-1, z+half+1
	if id := sess.riding.Load(); id != 0 {
		if vehicle, ok := s.entities.GetPtr(id); ok {
			dims := entityBBDims(vehicle)
			minX = math.Min(x-half, vehicle.X-dims[0]/2) - 1
			maxX = math.Max(x+half, vehicle.X+dims[0]/2) + 1
			minY = math.Min(y, vehicle.Y)
			maxY = math.Max(y+height, vehicle.Y+dims[1])
			minZ = math.Min(z-half, vehicle.Z-dims[0]/2) - 1
			maxZ = math.Max(z+half, vehicle.Z+dims[0]/2) + 1
		}
	}
	itemType := mustEntityType("item")
	orbType := mustEntityType("experience_orb")
	var nearby, nearbyOrbs []*Entity
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if e.Dim != sess.dimName() {
			continue
		}
		if e.Type == itemType && !e.FakeItem && e.X+.125 > minX && e.X-.125 < maxX && e.Y+.25 > minY && e.Y < maxY && e.Z+.125 > minZ && e.Z-.125 < maxZ {
			nearby = append(nearby, e)
		} else if e.Type == orbType && e.X+.25 > minX && e.X-.25 < maxX && e.Y+.5 > minY && e.Y < maxY && e.Z+.25 > minZ && e.Z-.25 < maxZ {
			nearbyOrbs = append(nearbyOrbs, e)
		}
	}
	s.entities.mu.RUnlock()
	// Within one section the first spawned item gets first use of
	// inventory space. Map iteration can otherwise reverse two takes.
	if sess.ver.Protocol == ProtocolVersion && len(nearby) > 1 {
		slices.SortFunc(nearby, func(a, b *Entity) int { return cmp.Compare(a.ID, b.ID) })
	}
	for _, e := range nearby {
		s.touchItemEntity(sess, e)
	}
	s.touchNearbyExperienceOrb(sess, nearbyOrbs)
}

// Inventory.add may transfer part of a stack and still return false. The
// successful-take callbacks and animation run only once it consumes the rest.
func (s *Server) touchItemEntity(sess *Session, e *Entity) {
	if current, ok := s.entities.GetPtr(e.ID); !ok || current != e || e.Item.Empty() || e.FakeItem || e.PickupDelay != 0 {
		return
	}
	if e.HasOwner && e.Owner != sess.getUUID() {
		return
	}
	original := e.Item
	var remainder ItemStack
	if sess.ver.Protocol == ProtocolVersion {
		remainder = s.queuePickupStack(sess, original)
	} else {
		var changed bool
		remainder, changed = sess.insertPickupStack(original)
		if changed {
			s.fireInventoryChanged(sess)
		}
	}
	if sess.mode() == GameModeCreative {
		remainder = ItemStack{}
	}
	if !remainder.Empty() {
		// ItemStack mutates in place in vanilla's Inventory.add. Its synced
		// data entry is not marked dirty merely by a partial pickup.
		e.Item = remainder
		return
	}
	s.broadcastTakeItem(e.Dim, e.ID, sess.entityID.Load(), original.Count)
	// Each take broadcasts its own intermediate counts before removal.
	s.flushPickupSlots(sess)
	s.entities.Remove(e.ID)
	s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
	sess.addItemStat(statPickedUp, original.ID, original.Count)
	if thrower := s.itemThrowerID(e); thrower != 0 {
		if owner, ok := s.entities.GetPtr(thrower); ok {
			if name, ok := EntityTypeName(owner.Type); ok {
				s.fireThrownItemPickedUpByPlayer(sess, original, name)
			}
		} else if s.sessionByEntityID(thrower) != nil {
			s.fireThrownItemPickedUpByPlayer(sess, original, "player")
		}
	}
}

// itemThrowerID resolves saved throwers on pickup, after entities and players
// have received their runtime IDs. Live drops usually retain a valid ID.
func (s *Server) itemThrowerID(item *Entity) int32 {
	if !item.HasThrowerUUID {
		return item.Thrower
	}
	if thrower, ok := s.entities.GetPtr(item.Thrower); ok && thrower.UUID == item.ThrowerUUID {
		return thrower.ID
	}
	return s.entityIDByUUID(item.ThrowerUUID)
}

// Grants and physical pickups share insertion order. A successful grant
// flushes after its sound, while a ground pickup first sends Take Item.
func (s *Server) queuePickupStack(sess *Session, stack ItemStack) ItemStack {
	remainder, updates := sess.mergePickupStack(stack)
	if len(updates) > 0 {
		var changed uint64
		for _, u := range updates {
			changed |= 1 << u.slot
		}
		sess.pendingPickupSlots.Or(changed)
		s.fireInventoryChanged(sess)
	}
	return remainder
}

// A partial insertion with a real remainder is visible on the next
// player pass. Read live values in menu order, coalescing repeated writes.
func (s *Server) flushPickupSlots(sess *Session) {
	if sess.pendingPickupSlots.Load() == 0 {
		return
	}
	pending := sess.pendingPickupSlots.Swap(0)
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	var touched []int
	for ; pending != 0; pending &= pending - 1 {
		slot := int16(bits.TrailingZeros64(pending))
		if w != nil {
			if i := menuSlotForInventory(w, slot); i >= 0 && i < w.menuSize() {
				touched = append(touched, i)
			}
			continue
		}
		sess.invState.Store((sess.invState.Load() + 1) & 32767)
		_ = s.sendContainerSlot(sess, slot, sess.stackAt(slot))
	}
	if len(touched) > 0 {
		s.sendContainerMenuSlots(sess, w, touched)
	}
}

type pickupSlotUpdate struct {
	slot  int16
	stack ItemStack
}

func (sess *Session) insertPickupStack(it ItemStack) (ItemStack, bool) {
	remainder, updates := sess.mergePickupStack(it)
	for _, u := range updates {
		_ = sess.server.sendContainerSlot(sess, u.slot, u.stack)
	}
	return remainder, len(updates) > 0
}

// mergePickupStack models Inventory.add's ordering without changing the
// independent insertion policies used by recipes and container callbacks.
// Existing stacks prefer selected hand, then offhand, then hotbar/main;
// fresh stacks use only the 36 main inventory slots.
func (sess *Session) mergePickupStack(it ItemStack) (ItemStack, []pickupSlotUpdate) {
	if it.Empty() {
		return ItemStack{}, nil
	}
	selected := int16(slotHotbarStart) + int16(sess.held.Load())
	order := []int16{selected, slotOffhand}
	for i := int16(slotHotbarStart); i < slotOffhand; i++ {
		if i != selected {
			order = append(order, i)
		}
	}
	for i := int16(slotMainStart); i < slotHotbarStart; i++ {
		order = append(order, i)
	}
	var free []int16
	for i := int16(slotHotbarStart); i < slotOffhand; i++ {
		free = append(free, i)
	}
	for i := int16(slotMainStart); i < slotHotbarStart; i++ {
		free = append(free, i)
	}
	var updates []pickupSlotUpdate
	sess.invMu.Lock()
	for _, slot := range order {
		if it.Empty() {
			break
		}
		cur := sess.inv[slot]
		if !cur.Stackable(it) {
			continue
		}
		n := min(it.Count, maxStackOfID(cur.ID)-cur.Count)
		if n <= 0 {
			continue
		}
		sess.inv[slot].Count += n
		it.Count -= n
		updates = append(updates, pickupSlotUpdate{slot, sess.inv[slot]})
	}
	for _, slot := range free {
		if it.Empty() {
			break
		}
		if !sess.inv[slot].Empty() {
			continue
		}
		n := min(it.Count, maxStackOfID(it.ID))
		sess.inv[slot] = it.withCount(n)
		it.Count -= n
		updates = append(updates, pickupSlotUpdate{slot, sess.inv[slot]})
	}
	sess.invMu.Unlock()
	if it.Count <= 0 {
		it = ItemStack{}
	}
	return it, updates
}

// applyItemTouchSave reads ItemEntity's target and thrower UUIDs and
// short age and pickup-delay counters.
func applyItemTouchSave(e *Entity, save map[string]any) {
	e.Owner = [16]byte{}
	e.HasOwner = false
	if owner, ok := foxTrustedUUID(save["Owner"]); ok {
		e.Owner = owner
		e.HasOwner = true
	}
	thrower, hasThrower := foxTrustedUUID(save["Thrower"])
	if hasThrower != e.HasThrowerUUID || thrower != e.ThrowerUUID {
		e.Thrower = 0
	}
	e.ThrowerUUID, e.HasThrowerUUID = thrower, hasThrower
	e.PickupDelay = int(itemSavedShort(save["PickupDelay"], 0))
	e.ItemAge = int32(itemSavedShort(save["Age"], 0))
}

// itemSavedShort follows NumericTag.shortValue: integer tags keep their low
// bits; floating tags floor to Java's saturated int range before narrowing.
func itemSavedShort(value any, fallback int16) int16 {
	switch n := value.(type) {
	case int8:
		return int16(n)
	case uint8:
		return int16(int8(n))
	case int16:
		return n
	case uint16:
		return int16(n)
	case int32:
		return int16(n)
	case uint32:
		return int16(n)
	case int64:
		return int16(n)
	case uint64:
		return int16(n)
	case int:
		return int16(n)
	case uint:
		return int16(n)
	case float32:
		return itemFloatShort(float64(n))
	case float64:
		return itemFloatShort(n)
	default:
		return fallback
	}
}

func itemFloatShort(value float64) int16 {
	value = math.Floor(value)
	if math.IsNaN(value) || value <= math.MinInt32 {
		return 0
	}
	if value >= math.MaxInt32 {
		return -1
	}
	return int16(int32(value))
}
