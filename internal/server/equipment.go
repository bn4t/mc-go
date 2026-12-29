package server

import (
	"maps"
	"mc-go/internal/protocol"
)

// Equipment slot ids for Set Equipment.
const (
	equipMainHand        = 0
	equipOffHand         = 1
	equipBoots           = 2
	equipLegs            = 3
	equipChest           = 4
	equipHelmet          = 5
	equipBody            = 6
	equipSaddle          = 7
	playerEquipmentCount = equipSaddle + 1
)

// Living entities save all eight slots, even if a player could not
// put the item there through the usual equipment or mount menu.
func (e *Entity) loadLivingEquipment(value any) {
	if !e.Living {
		return
	}
	gear, _ := value.(map[string]any)
	for slot, key := range equipSlotNames {
		e.setMobEquipment(byte(slot), savedEntityStack(gear[key]))
	}
}

// savedEntityStack reads the optional stack format shared by living
// equipment and dropped items. An absent or unknown item is empty.
func savedEntityStack(value any) ItemStack {
	m, _ := value.(map[string]any)
	if len(m) == 0 {
		return ItemStack{}
	}
	it := itemFromNBT(m)
	if it.ID == 0 {
		return ItemStack{}
	}
	// The saved count has a fixed range, independent of max_stack_size.
	if it.Count < 1 || it.Count > 99 {
		it.Count = 1
	}
	return it
}

func (e *Entity) setMobEquipment(slot byte, it ItemStack) {
	if menuRemoteStackEqual(mobSlotStack(e, slot), it) {
		return
	}
	switch slot {
	case 6:
		e.BodyItem = it
	case 7:
		e.SaddleItem = it
	default:
		if it.Empty() {
			delete(e.Equips, int32(slot))
		} else {
			if e.Equips == nil {
				e.Equips = make(map[int32]ItemStack)
			}
			e.Equips[int32(slot)] = it
		}
	}
	e.markEquipDelta(slot)
}

// The first living tick repeats the occupied equipment after spawn.
// Subsequent ticks send just the edited slots, including removals.
// An occupied mount also takes living ticks while the world is frozen.
func (s *Server) flushMobEquipment(e *Entity) {
	if !e.EquipDirty && len(e.EquipDelta) == 0 {
		return
	}
	var slots []struct {
		slot  byte
		stack ItemStack
	}
	if e.EquipDirty {
		slots = armorStandEquipAll(e)
		e.EquipDirty = false
	} else {
		for slot := byte(0); slot <= equipSaddle; slot++ {
			if e.EquipDelta[slot] {
				slots = append(slots, struct {
					slot  byte
					stack ItemStack
				}{slot, mobSlotStack(e, slot)})
			}
		}
	}
	e.EquipDelta = nil
	if len(slots) > 0 {
		s.broadcastToTrackers(e, encodeEquipment(e.ID, slots), func(ids idSet) int32 { return ids.PlaySetEquipment })
	}
}

// The visible slots in protocol order. The caller holds invMu and
// cannot keep any of the pointers after releasing it.
func (sess *Session) visibleEquipmentLocked() [playerEquipmentCount]*ItemStack {
	return sess.visibleEquipmentLockedFor(sess.held.Load())
}

func (sess *Session) visibleEquipmentLockedFor(held int32) [playerEquipmentCount]*ItemStack {
	var main *ItemStack
	if held >= 0 && held < 9 {
		main = &sess.inv[invSlotForHotbar(held)]
	}
	return [playerEquipmentCount]*ItemStack{
		equipMainHand: main,
		equipOffHand:  &sess.inv[slotOffhand],
		equipBoots:    &sess.inv[slotArmorStart+3],
		equipLegs:     &sess.inv[slotArmorStart+2],
		equipChest:    &sess.inv[slotArmorStart+1],
		equipHelmet:   &sess.inv[slotArmorStart],
		equipBody:     &sess.bodyArmor,
		equipSaddle:   &sess.saddle,
	}
}

// Compare in place before constructing an equipment packet snapshot.
// Match empty slots without moving component records onto the stack.
func (sess *Session) visibleEquipmentUnchanged() bool {
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	return sess.visibleEquipmentMatches(sess.visibleEquipmentLocked())
}

func (sess *Session) visibleEquipmentMatches(slots [playerEquipmentCount]*ItemStack) bool {
	for i, current := range slots {
		if !sameEquipmentStack(&sess.lastEquip[i], current) {
			return false
		}
	}
	return true
}

func sameEquipmentStack(last, current *ItemStack) bool {
	if current == nil || current.ID == 0 || current.Count <= 0 {
		return last.ID == 0 || last.Count <= 0
	}
	// Nested contents use value comparisons even when pointers agree.
	if last.Contents == nil && last.ExtraContents == nil && *last == *current {
		return true
	}
	return equipMatch(*last, *current)
}

// The wire snapshot and each attribute snapshot have separate lifetimes.
// A full broadcast can update just the first, and a respawn can replace
// the body without changing any of the visible slots.
func (sess *Session) equipmentSettled(player *Entity) bool {
	if !sess.equipInit || !player.playerEquipmentAttrsInit || !player.playerArmorAttrsInit {
		return false
	}
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	return sess.equipmentSettledLocked(player, sess.held.Load())
}

func (sess *Session) equipmentSettledLocked(player *Entity, held int32) bool {
	slots := sess.visibleEquipmentLockedFor(held)
	if slots[equipMainHand] == nil || !sameEquipmentStack(&player.playerAttributeStack, slots[equipMainHand]) {
		return false
	}
	for i, slot := range [...]int{equipHelmet, equipChest, equipLegs, equipBoots, equipBody} {
		if !sameEquipmentStack(&player.playerArmorStacks[i], slots[slot]) {
			return false
		}
	}
	return sess.visibleEquipmentMatches(slots)
}

// Reuse a verified settled state when no locked inventory writer ran, the
// selected hotbar slot is unchanged and the player body is the same entity.
// A zero revision always performs the full comparison so direct unlocked
// test fixtures continue to be detected.
func (sess *Session) equipmentSettledChecked(player *Entity) bool {
	if !sess.equipInit || !player.playerEquipmentAttrsInit || !player.playerArmorAttrsInit {
		return false
	}
	held := sess.held.Load()
	sess.invMu.RLock()
	rev := sess.invMu.revision
	if sess.equipSettledOK && rev != 0 && rev == sess.equipSettledRev &&
		held == sess.equipSettledHeld && player.ID == sess.equipSettledBody {
		sess.invMu.RUnlock()
		return true
	}
	settled := sess.equipmentSettledLocked(player, held)
	sess.invMu.RUnlock()
	if settled && rev != 0 && held >= 0 && held < 9 {
		sess.equipSettledRev = rev
		sess.equipSettledHeld = held
		sess.equipSettledBody = player.ID
		sess.equipSettledOK = true
	}
	return settled
}

type equipmentSlotEntry struct {
	slot  byte
	stack ItemStack
}

// playerEquipmentArray snapshots a player's visible equipment without heap allocation.
func playerEquipmentArray(sess *Session) (slots [playerEquipmentCount]ItemStack) {
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	for i, current := range sess.visibleEquipmentLocked() {
		if current != nil {
			slots[i] = *current
		}
	}
	return slots
}

// playerEquipment snapshots a player's visible equipment: main hand,
// off hand, the four armor slots and both command-only slots.
func playerEquipment(sess *Session) []struct {
	slot  byte
	stack ItemStack
} {
	arr := playerEquipmentArray(sess)
	slots := make([]struct {
		slot  byte
		stack ItemStack
	}, playerEquipmentCount)
	for i := range arr {
		slots[i].slot = byte(i)
		slots[i].stack = arr[i]
	}
	return slots
}

// encodeEquipmentArray builds a Set Equipment body from all visible slots.
func encodeEquipmentArray(eid int32, slots *[playerEquipmentCount]ItemStack) []byte {
	var b protocol.Buffer
	b.Grow(32)
	b.VarInt(eid)
	for i := range slots {
		slot := byte(i)
		if i < playerEquipmentCount-1 {
			slot |= 0x80
		}
		b.Byte(slot)
		writeSlot(&b, slots[i])
	}
	return b.Bytes()
}

// encodeEquipmentEntries builds a Set Equipment body from a subset of changed slots.
func encodeEquipmentEntries(eid int32, entries []equipmentSlotEntry) []byte {
	var b protocol.Buffer
	b.Grow(16 + len(entries)*8)
	b.VarInt(eid)
	for i := range entries {
		slot := entries[i].slot
		if i < len(entries)-1 {
			slot |= 0x80
		}
		b.Byte(slot)
		writeSlot(&b, entries[i].stack)
	}
	return b.Bytes()
}

// encodeEquipment builds a Set Equipment body; the high bit of each
// slot byte marks that another entry follows.
func encodeEquipment(eid int32, entries []struct {
	slot  byte
	stack ItemStack
}) []byte {
	var b protocol.Buffer
	b.Grow(16 + len(entries)*8)
	b.VarInt(eid)
	for i, e := range entries {
		slot := e.slot
		if i < len(entries)-1 {
			slot |= 0x80
		}
		b.Byte(slot)
		writeSlot(&b, e.stack)
	}
	return b.Bytes()
}

// Equipment updates and hand swaps compare the full stack, including
// the count. Patch serialization order is independent of its value.
func equipMatch(a, b ItemStack) bool {
	if a.Empty() || b.Empty() {
		return a.Empty() && b.Empty()
	}
	a.patchOrder, b.patchOrder = "", ""
	a.beeWire, b.beeWire = "", ""
	a.bundleWire, b.bundleWire = "", ""
	a.customWire, b.customWire = "", ""
	a.stateWire, b.stateWire = "", ""
	if a.ExtraContents != nil && b.ExtraContents != nil {
		if !maps.Equal(*a.ExtraContents, *b.ExtraContents) {
			return false
		}
		a.ExtraContents, b.ExtraContents = nil, nil
	}
	if a.Contents != nil && b.Contents != nil {
		if *a.Contents != *b.Contents {
			return false
		}
		a.Contents, b.Contents = nil, nil
	}
	return a == b
}

// Player pairing uses only occupied slots. Later changes can also
// carry an empty slot to clear previously visible equipment.
func playerPairingEquipment(sess *Session) []byte {
	// The encoded packet owns its bytes. Nothing from this read,
	// including the selected hand, may outlive the inventory lock.
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	slots := sess.visibleEquipmentLocked()
	last := -1
	for i, p := range slots {
		if p != nil && p.ID != 0 && p.Count > 0 {
			last = i
		}
	}
	if last < 0 {
		return nil
	}
	var b protocol.Buffer
	b.VarInt(sess.entityID.Load())
	for i, p := range slots[:last+1] {
		if p == nil || p.ID == 0 || p.Count <= 0 {
			continue
		}
		slot := byte(i)
		if i != last {
			slot |= 0x80
		}
		b.Byte(slot)
		writeSlot(&b, *p)
	}
	return b.Bytes()
}

func (s *Server) broadcastEquipment(sess *Session) {
	s.publishPlayerEquipment(sess, false)
}

// Admission seeds the same delta baseline as a full refresh. A 776
// viewer already received the initial equipment in the spawn bundle.
func (s *Server) publishPlayerEquipment(sess *Session, admission bool) {
	s.criteriaFeed(sess, "armor")
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	cur := playerEquipmentArray(sess)
	sess.lastEquip = cur
	sess.equipInit = true
	sess.equipSettledOK = false
	dim := sess.dimName()
	var scratch [64]*Session
	var body []byte
	for _, other := range s.sessions.viewersOf(eid, scratch[:0]) {
		if other == sess || other.state.Load() != StatePlay || !other.spawned.Load() {
			continue
		}
		if admission && other.ver.Protocol == ProtocolVersion {
			continue
		}
		if other.dimName() != dim || !other.tracksEntity(eid) {
			continue
		}
		if body == nil {
			body = encodeEquipmentArray(eid, &cur)
		}
		_ = other.write(other.ids().PlaySetEquipment, body)
	}
}

// detectEquipmentUpdates is LivingEntity.detectEquipmentUpdates for a
// session player: each slot's stack is diffed against lastEquip and
// only the changed slots pack into one set_equipment. When both hands
// changed and each now matches the other's previous stack, vanilla
// emits SWAP_HANDS (entity_event 55) instead of equipment entries.
func (s *Server) detectEquipmentUpdates(sess *Session) {
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	if player, ok := s.entities.GetPtr(eid); ok {
		if sess.equipmentSettledChecked(player) {
			// Standing on another block can activate or remove Soul Speed
			// independently of changing boots. Other attribute changes still
			// reach the owner and current observers on this frame.
			if state := &player.playerSoulSpeed; state.level > 0 || state.active {
				player.updateSoulSpeed(sess, player.playerArmorStacks[3], false)
			}
			if len(player.AttrsDirty) > 0 {
				s.flushPlayerAttributesFor(sess, player)
			}
			return
		}
		sess.equipSettledOK = false
	}
	s.updatePlayerEquipmentAttributes(sess)
	s.updatePlayerArmorAttributes(sess)
	defer s.flushPlayerAttributes(sess)
	if sess.equipInit && sess.visibleEquipmentUnchanged() {
		return
	}
	cur := playerEquipmentArray(sess)
	if !sess.equipInit {
		sess.lastEquip = cur
		sess.equipInit = true
		return
	}
	var changed [playerEquipmentCount]bool
	nchg := 0
	for i := range cur {
		if !equipMatch(sess.lastEquip[i], cur[i]) {
			changed[i] = true
			nchg++
		}
	}
	if nchg == 0 {
		return
	}
	s.criteriaFeed(sess, "armor")
	dim := sess.dimName()
	if changed[equipMainHand] && changed[equipOffHand] &&
		equipMatch(cur[equipMainHand], sess.lastEquip[equipOffHand]) &&
		equipMatch(cur[equipOffHand], sess.lastEquip[equipMainHand]) {
		// The owner is excluded — sendToTrackingPlayers only.
		s.broadcastEntityEventTo(sess, dim, eid, 55)
		changed[equipMainHand], changed[equipOffHand] = false, false
		sess.lastEquip[equipMainHand] = cur[equipMainHand]
		sess.lastEquip[equipOffHand] = cur[equipOffHand]
	}
	var slotBuf [playerEquipmentCount]equipmentSlotEntry
	nSlots := 0
	for i := range cur {
		if !changed[i] {
			continue
		}
		slotBuf[nSlots] = equipmentSlotEntry{slot: byte(i), stack: cur[i]}
		nSlots++
		sess.lastEquip[i] = cur[i]
	}
	if nSlots == 0 {
		return
	}
	body := encodeEquipmentEntries(eid, slotBuf[:nSlots])
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other == sess || other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != dim || !other.tracksEntity(eid) {
			return true
		}
		_ = other.write(other.ids().PlaySetEquipment, body)
		return true
	})
}

// sendEquipmentTo sends every other online player's equipment to one
// joining session, limited to the joiner's dimension.
func (s *Server) sendEquipmentTo(joiner *Session) error {
	var first error
	dim := joiner.dimName()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other == joiner || other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != dim {
			return true
		}
		eid := other.entityID.Load()
		if eid == 0 {
			return true
		}
		cur := playerEquipmentArray(other)
		if err := joiner.write(joiner.ids().PlaySetEquipment, encodeEquipmentArray(eid, &cur)); err != nil && first == nil {
			first = err
		}
		return true
	})
	return first
}
