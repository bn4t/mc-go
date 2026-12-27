package server

import (
	"sync"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Hopper menu: 5 container slots then the player rows (41 total).
const (
	menuHopper      = 16 // minecraft:hopper in the menu registry
	hopperSlots     = 5
	hopperMenuSlots = hopperSlots + 36
)

// hopperData is one hopper block entity's state.
//
// cooldown starts at -1, which is what the real server's own fresh
// hopper carries: it is the value a hopper that has never ticked saves
// and reads back, and the first tick it takes turns it into the 0 an
// idle hopper keeps.
type hopperData struct {
	tickOrder uint64
	slots     [hopperSlots]ItemStack
	cooldown  int32
	lootTable string
	lootSeed  int64
}

// hopperStore keeps hopper state by position.
type hopperStore struct {
	mu      sync.Mutex
	hoppers map[world.Pos]*hopperData
}

func hopperSignalState(blk world.Block, powered bool) world.Block {
	if next, ok := world.WithProperty(blk, "enabled", boolStr(!powered)); ok {
		return next
	}
	return blk
}

// isHopperBlock reports whether a block state is a hopper.
func isHopperBlock(b world.Block) bool {
	name, ok := world.StateOwner(b)
	return ok && name == "hopper"
}

func (s *Server) ensureHopper(d *dimension, pos world.Pos) {
	d.hoppers.mu.Lock()
	if d.hoppers.hoppers == nil {
		d.hoppers.hoppers = make(map[world.Pos]*hopperData)
	}
	if _, ok := d.hoppers.hoppers[pos]; !ok {
		d.hoppers.hoppers[pos] = &hopperData{cooldown: hopperFreshCooldown, tickOrder: d.storageTicks.revision.Add(1)}
	}
	d.hoppers.mu.Unlock()
}

// hopperAt returns the live hopper state, creating it if needed.
func (s *Server) hopperAt(d *dimension, pos world.Pos) *hopperData {
	s.ensureHopper(d, pos)
	d.hoppers.mu.Lock()
	defer d.hoppers.mu.Unlock()
	return d.hoppers.hoppers[pos]
}

// Opening the menu credits a player. Transfers and command access have
// no player. An NBT query or a creative pick only reads the sealed table.
func (s *Server) unpackHopperLoot(d *dimension, pos world.Pos, h *hopperData, player *Session) {
	s.unpackBlockContainerLoot(d, pos, h.slots[:], &h.lootTable, &h.lootSeed, player)
}

// removeHopper drops a hopper's contents when its block goes away.
func (s *Server) removeHopper(d *dimension, pos world.Pos) {
	d.hoppers.mu.Lock()
	data, ok := d.hoppers.hoppers[pos]
	delete(d.hoppers.hoppers, pos)
	if ok {
		d.storageTicks.revision.Add(1)
	}
	d.hoppers.mu.Unlock()
	if !ok {
		return
	}
	s.unpackHopperLoot(d, pos, data, nil)
	for i := 0; i < hopperSlots; i++ {
		if data.slots[i].Empty() {
			continue
		}
		e := s.entities.Spawn(&Entity{
			Type:        mustEntityType("item"),
			Dim:         d.name,
			X:           float64(pos.X) + 0.5,
			Y:           float64(pos.Y) + 0.5,
			Z:           float64(pos.Z) + 0.5,
			Item:        data.slots[i],
			PickupDelay: 10,
		})
		data.slots[i] = ItemStack{}
		s.broadcastEntitySpawn(nil, *e)
	}
}

// openHopper shows the hopper window and its five slots.
func (s *Server) openHopper(sess *Session, pos world.Pos) {
	d := sess.dimension()
	if s.containerLocked(sess, d, "container.hopper", pos) {
		return
	}
	h := s.hopperAt(d, pos)
	if h.lootTable != "" && s.denySpectatorLoot(sess) {
		return
	}
	s.unpackHopperLoot(d, pos, h, sess)
	id := sess.beginContainer(false)
	sess.windowMu.Lock()
	sess.initializeWindowLocked(&openWindow{id: id, pos: pos, dim: d, hopper: h, kind: menuHopper}, 0)
	// Hoppers emit no container_open — no ContainerOpenersCounter.
	sess.windowMu.Unlock()

	var b protocol.Buffer
	b.VarInt(id)
	b.VarInt(menuHopper)
	b.Raw(namedMenuTitle("container.hopper", d.beNames[pos]))
	_ = sess.write(sess.ids().PlayOpenScreen, b.Bytes())
	s.sendHopperContent(sess)
}

// sendHopperContent syncs the full hopper menu.
func (s *Server) sendHopperContent(sess *Session) {
	sess.windowMu.Lock()
	w := sess.window
	state := sess.windowState
	sess.windowMu.Unlock()
	if w == nil || w.hopper == nil {
		return
	}
	var b protocol.Buffer
	b.VarInt(w.id)
	b.VarInt(state)
	b.VarInt(hopperMenuSlots)
	for i := 0; i < hopperMenuSlots; i++ {
		sess.writeSlot(&b, sess.hopperMenuStack(w.hopper, i))
	}
	sess.writeSlot(&b, sess.carried)
	_ = sess.write(sess.ids().PlayContainerContent, b.Bytes())
}

// hopperMenuStack reads one hopper-menu slot.
func (sess *Session) hopperMenuStack(h *hopperData, slot int) ItemStack {
	d := sess.dimension()
	switch {
	case slot < hopperSlots:
		d.hoppers.mu.Lock()
		defer d.hoppers.mu.Unlock()
		return h.slots[slot]
	case slot < hopperSlots+27:
		return sess.stackAt(int16(slotMainStart + (slot - hopperSlots)))
	default:
		return sess.stackAt(int16(slotHotbarStart + (slot - hopperSlots - 27)))
	}
}

// setHopperMenuStack writes one hopper-menu slot.
func (sess *Session) setHopperMenuStack(h *hopperData, slot int, it ItemStack) {
	d := sess.dimension()
	switch {
	case slot < hopperSlots:
		d.hoppers.mu.Lock()
		h.slots[slot] = it
		d.hoppers.mu.Unlock()
		sess.windowMu.Lock()
		w := sess.window
		sess.windowMu.Unlock()
		if w != nil {
			sess.server.rsContainerChanged(d, w.pos)
		}
	case slot < hopperSlots+27:
		sess.setStack(int16(slotMainStart+(slot-hopperSlots)), it)
	default:
		sess.setStack(int16(slotHotbarStart+(slot-hopperSlots-27)), it)
	}
}

// handleHopperClick implements click modes 0/1/2/4 for the hopper menu.
func (s *Server) handleHopperClick(sess *Session, w *openWindow, h *hopperData, slot int16, button byte, mode int32) {
	if slot < 0 || int(slot) >= hopperMenuSlots {
		return
	}
	var touched []int
	switch mode {
	case 0:
		cur := sess.carried
		target := sess.hopperMenuStack(h, int(slot))
		if button == 0 {
			if cur.Empty() {
				cur, target = target, ItemStack{}
			} else if target.Empty() {
				target, cur = cur, ItemStack{}
			} else if target.Stackable(cur) {
				room := maxStackOfID(target.ID) - target.Count
				move := cur.Count
				if move > room {
					move = room
				}
				target.Count += move
				cur.Count -= move
				if cur.Count <= 0 {
					cur = ItemStack{}
				}
			} else {
				target, cur = cur, target
			}
		} else if cur.Empty() {
			if !target.Empty() {
				half := (target.Count + 1) / 2
				cur = target.withCount(half)
				target.Count -= half
				if target.Count <= 0 {
					target = ItemStack{}
				}
			}
		} else if target.Empty() {
			target = cur.withCount(1)
			cur.Count--
			if cur.Count <= 0 {
				cur = ItemStack{}
			}
		}
		sess.setHopperMenuStack(h, int(slot), target)
		sess.carriedMuSet(cur)
		touched = append(touched, int(slot))
	case 1:
		moving := sess.hopperMenuStack(h, int(slot))
		if moving.Empty() {
			break
		}
		fromContainer := int(slot) < hopperSlots
		touched = append(touched, int(slot))
		for i := 0; i < hopperMenuSlots && !moving.Empty(); i++ {
			if (i < hopperSlots) == fromContainer {
				continue
			}
			other := sess.hopperMenuStack(h, i)
			if !other.Stackable(moving) {
				continue
			}
			room := maxStackOfID(other.ID) - other.Count
			move := moving.Count
			if move > room {
				move = room
			}
			other.Count += move
			moving.Count -= move
			sess.setHopperMenuStack(h, i, other)
			touched = append(touched, i)
		}
		for i := 0; i < hopperMenuSlots && !moving.Empty(); i++ {
			if (i < hopperSlots) == fromContainer {
				continue
			}
			if !sess.hopperMenuStack(h, i).Empty() {
				continue
			}
			sess.setHopperMenuStack(h, i, moving)
			touched = append(touched, i)
			moving = ItemStack{}
		}
		sess.setHopperMenuStack(h, int(slot), moving)
	case 2:
		if _, ok := inventorySwapSlot(button); !ok {
			return
		}
		if button == 40 {
			s.swapMenuOffhand(sess, int(slot))
			touched = append(touched, int(slot))
			break
		}
		swap := hopperMenuSlots - 9 + int(button)
		a := sess.hopperMenuStack(h, int(slot))
		b := sess.hopperMenuStack(h, swap)
		sess.setHopperMenuStack(h, int(slot), b)
		sess.setHopperMenuStack(h, swap, a)
		touched = append(touched, int(slot), swap)
	case 3:
		// Creative middle-click clone: a full stack onto the cursor,
		// the slot unchanged. A clone carries the slot's update so the
		// client stays live; anything else resyncs like an
		// unsupported mode instead of diverging.
		if out, ok := creativeClone(sess, sess.carriedBuffer(), sess.hopperMenuStack(h, int(slot)), button); ok {
			sess.carriedMuSet(out)
			touched = append(touched, int(slot))
			break
		}
		s.sendHopperContent(sess)
		return
	default:
		s.sendHopperContent(sess)
		return
	}
	s.syncHopperSlots(sess, w, h, touched)
}

// handleHopperClickPacket parses and applies a hopper-menu click.
func (s *Server) handleHopperClickPacket(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	win, err := r.VarInt()
	if err != nil {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w == nil || w.hopper == nil || w.id != win {
		return
	}
	st, err := r.VarInt() // state id
	if err != nil {
		return
	}
	if !s.checkClickState(sess, w, st) {
		return
	}
	slot, err := r.Short()
	if err != nil {
		return
	}
	button, err := r.Byte()
	if err != nil {
		return
	}
	mode, err := r.VarInt()
	if err != nil {
		return
	}
	if _, ok := sess.readChangedSlots(r); !ok {
		return
	}
	prediction, ok := sess.readHashedSlot(r)
	if !ok || r.Remaining() != 0 {
		return
	}
	if s.handleOutsidePickup(sess, slot, button, mode, &prediction) {
		return
	}
	s.handleHopperClick(sess, w, w.hopper, slot, button, mode)
}

// syncHopperSlots sends Container Slot updates for touched slots.
func (s *Server) syncHopperSlots(sess *Session, w *openWindow, h *hopperData, touched []int) {
	sess.windowMu.Lock()
	sess.windowState++
	state := sess.windowState
	sess.windowMu.Unlock()
	seen := map[int]bool{}
	for _, slot := range touched {
		if seen[slot] {
			continue
		}
		seen[slot] = true
		var b protocol.Buffer
		b.VarInt(w.id)
		b.VarInt(state)
		b.Short(int16(slot))
		sess.writeSlot(&b, sess.hopperMenuStack(h, slot))
		_ = sess.write(sess.ids().PlayContainerSlot, b.Bytes())
	}
	_ = s.sendCarriedItem(sess, sess.carriedBuffer())
}

// hopperTransferEvery is the vanilla cooldown a hopper takes on after a
// transfer, in ticks: eight, so a working hopper moves one item per
// eight ticks.
const hopperTransferEvery = 8

// hopperFreshCooldown is what a hopper that has never ticked carries,
// and what the real server saves for one: -1, which is not a countdown
// but the absence of one.
const hopperFreshCooldown = -1

// hopperTick advances one hopper. A hopper
// pushes one item into the container it faces and pulls one item out of
// the container above it.
//
// Every rule here was measured against the real server rather than
// guessed, by freezing its tick loop and stepping a single tick at a
// time (/tick freeze, /tick step 1) with a hopper and two containers in
// every arrangement:
//
//   - the push goes toward the hopper's own facing and not always down:
//     a hopper facing east, with a chest east of it and another below
//     it, fills the eastern one;
//   - the push and the pull both happen in the same tick, pushing
//     first, so a hopper that sent an item on and has room refills
//     itself in that same tick;
//   - transfers between containers move one item per direction. A hopper
//     can take an entire loose stack in one tick;
//   - a hopper facing up does not pull at all: the container above is
//     the one it pushes into;
//   - a transfer takes on a cooldown of eight ticks, and a hopper with
//     nothing to move keeps none at all. An idle hopper is saved as
//     TransferCooldown 0, which is what the real server writes; one that
//     counted its cooldown down regardless would save a number in 1..8
//     that depended on when the save happened;
//   - the countdown runs before the hopper acts, so a transfer every
//     eight ticks means eight ticks between one item and the next;
//   - a hopper that has never ticked carries -1 rather than 0, which is
//     what the real server reads back from its own fresh hopper: the
//     first tick a hopper takes turns that into the 0 of an idle one.
func (s *Server) hopperTick(d *dimension, pos world.Pos, h *hopperData, drops []*Entity) {
	// The cooldown counts down before the hopper acts, and a
	// hopper that never had one starts at -1: the real server's
	// first tick turns that into 0, which is the value an idle
	// hopper keeps and the value it is saved with.
	if h.cooldown > 0 {
		h.cooldown--
		if h.cooldown > 0 {
			return
		}
	} else if h.cooldown < 0 {
		h.cooldown = 0
	}
	s.hopperTransfer(d, pos, h, drops, nil)
}

func (s *Server) hopperTransfer(d *dimension, pos world.Pos, h *hopperData, drops []*Entity, contact *Entity) {
	blk := d.w.GetBlock(pos)
	if !isHopperBlock(blk) {
		return
	}
	// A disabled hopper still counts down, but cannot inspect its
	// neighbors' inventories (and must not unpack their loot).
	if world.BlockProperties(blk)["enabled"] == "false" {
		return
	}
	face := hopperFacing(blk)
	target := world.Pos{X: pos.X + face[0], Y: pos.Y + face[1], Z: pos.Z + face[2]}
	moved := s.hopperPush(d, pos, target, h)
	if contact != nil {
		if s.hopperCollect(d, h, []*Entity{contact}) {
			moved = true
		}
	} else if face != hopperUp && s.hopperPull(d, pos, h, drops) {
		moved = true
	}
	if moved {
		h.cooldown = hopperTransferEvery
		// setChanged on each touched container — the hopper
		// itself plus whichever of the push target or the pull
		// source actually took part.
		s.rsContainerChanged(d, pos)
		s.rsContainerChanged(d, target)
		if face != hopperUp && contact == nil {
			s.rsContainerChanged(d, world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z})
		}
	}

}

// hopperUp is the one facing a hopper does not pull from.
var hopperUp = [3]int{0, 1, 0}

// hopperFacing is the direction a hopper block points: the side it
// pushes into. The block carries it as a property, and a state with
// none to read is the block's own default, which is down.
func hopperFacing(b world.Block) [3]int {
	dir, ok := world.BlockProperties(b)["facing"]
	if !ok {
		return [3]int{0, -1, 0}
	}
	switch dir {
	case "up":
		return hopperUp
	case "north":
		return [3]int{0, 0, -1}
	case "south":
		return [3]int{0, 0, 1}
	case "east":
		return [3]int{1, 0, 0}
	case "west":
		return [3]int{-1, 0, 0}
	}
	return [3]int{0, -1, 0}
}

// hopperPush moves a single item from the hopper into the container at
// target, reporting whether it moved. The hopper's own store is locked
// for the whole transfer, and the destination is locked inside that, so
// the two locks of a hopper-to-hopper transfer are always taken in the
// same order.
func (s *Server) hopperPush(d *dimension, pos, target world.Pos, h *hopperData) bool {
	d.hoppers.mu.Lock()
	defer d.hoppers.mu.Unlock()
	s.unpackHopperLoot(d, pos, h, nil)
	for i := range h.slots {
		if h.slots[i].Empty() {
			continue
		}
		one := h.slots[i]
		one.Count = 1
		if !s.hopperInsert(d, target, pos, one) {
			continue
		}
		removeOne(&h.slots[i])
		return true
	}
	return false
}

// A container takes priority over loose drops, even when it is empty.
func (s *Server) hopperPull(d *dimension, pos world.Pos, h *hopperData, drops []*Entity) bool {
	above := world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z}
	if len(drops) > 0 && !s.crafterHasContainer(d, above) {
		if collisionFullBlockAt(d.w, above) && !blockInTag("does_not_block_hoppers", blockName(d.w.GetBlock(above))) {
			return false
		}
		return s.hopperCollect(d, h, drops)
	}
	d.hoppers.mu.Lock()
	defer d.hoppers.mu.Unlock()
	// Native fullness admission precedes touching the source. Merely
	// refusing its items later would already have consumed latent loot.
	if !h.hasRoom() {
		return false
	}
	// The hopper is the destination, and it is locked before the source
	// is looked into: nothing is taken out of the container above until
	// the hopper has room for it.
	return s.hopperTakeOne(d, above, func(candidate ItemStack) bool {
		one := candidate
		one.Count = 1
		return slotsInsert(h.slots[:], &one)
	})
}

// acceptTransfer is the common machine input path. Filling an empty
// hopper sets its next transfer time, even while it is powered. Longer
// custom delays survive. A hopper that runs before its sender has
// already counted down this tick. All others will decrement after this
// insertion, including targets of scheduled droppers and crafters.
func (h *hopperData) acceptTransfer(moving *ItemStack, sender *hopperData) bool {
	reset := h.cooldown <= hopperTransferEvery
	for i := range h.slots {
		if !h.slots[i].Empty() {
			reset = false
			break
		}
	}
	if !slotsInsert(h.slots[:], moving) {
		return false
	}
	if reset {
		h.cooldown = hopperTransferEvery
		if sender != nil && h.tickOrder < sender.tickOrder {
			h.cooldown--
		}
	}
	return true
}

// hopperInsert puts one item into the container at target, which the
// hopper or dropper at from is facing, using only the slots the real server lets a
// hopper reach from that side. The caller holds the hopper store's
// lock.
func (s *Server) hopperInsert(d *dimension, target, from world.Pos, one ItemStack) bool {
	blk := d.w.GetBlock(target)
	switch {
	case isHopperBlock(blk):
		// Reached through the lock the caller already holds.
		dst := d.hoppers.hoppers[target]
		if dst == nil {
			return false
		}
		s.unpackHopperLoot(d, target, dst, nil)
		return dst.acceptTransfer(&one, d.hoppers.hoppers[from])
	case isChestBlock(blk):
		chest := s.chestAt(d, target)
		d.chests.mu.Lock()
		defer d.chests.mu.Unlock()
		s.unpackBlockContainerLoot(d, target, chest.slots[:], &chest.lootTable, &chest.lootSeed, nil)
		moving := one
		return slotsInsert(chest.slots[:], &moving)
	case isFurnaceBlock(blk):
		return s.insertFurnaceStack(d, target, from.Y > target.Y, &one)
	default:
		c := s.containerAt(d, target)
		if c == nil {
			return false
		}
		d.containers.mu.Lock()
		defer d.containers.mu.Unlock()
		s.unpackBlockContainerLoot(d, target, c.slots, &c.lootTable, &c.lootSeed, nil)
		moving := one
		if c.spec.crafter {
			crafterContainerInsert(c, &moving)
			return moving.Empty()
		}
		return slotsInsert(c.slots, &moving)
	}
}

// hopperTakeOne hands one item from the container at pos to accept,
// which takes it or refuses it; an item refused stays where it is. The
// caller holds the hopper store's lock, and a source that is itself a
// hopper is reached through that same lock, so no transfer ever holds
// two locks at once.
func (s *Server) hopperTakeOne(d *dimension, pos world.Pos, accept func(ItemStack) bool) bool {
	blk := d.w.GetBlock(pos)
	switch {
	case isHopperBlock(blk):
		src := d.hoppers.hoppers[pos]
		if src == nil {
			return false
		}
		s.unpackHopperLoot(d, pos, src, nil)
		return slotsTakeOne(src.slots[:], accept)
	case isChestBlock(blk):
		chest := d.chests.chests[pos]
		if chest == nil {
			return false
		}
		d.chests.mu.Lock()
		defer d.chests.mu.Unlock()
		s.unpackBlockContainerLoot(d, pos, chest.slots[:], &chest.lootTable, &chest.lootSeed, nil)
		return slotsTakeOne(chest.slots[:], accept)
	case isFurnaceBlock(blk):
		return s.pullFurnaceItem(d, pos, accept)
	default:
		c := d.containers.containers[pos]
		if c == nil {
			return false
		}
		d.containers.mu.Lock()
		defer d.containers.mu.Unlock()
		s.unpackBlockContainerLoot(d, pos, c.slots, &c.lootTable, &c.lootSeed, nil)
		return slotsTakeOne(c.slots, accept)
	}
}

// Try the output first. If the destination refuses it, a returned
// bucket can still leave through the bottom face on this transfer.
func (s *Server) pullFurnaceItem(d *dimension, pos world.Pos, accept func(ItemStack) bool) bool {
	d.furnaces.mu.Lock()
	if f := d.furnaces.furnaces[pos]; f != nil {
		for _, slot := range [...]int{furnaceOutput, furnaceFuel} {
			old := f.slots[slot]
			if old.Empty() {
				continue
			}
			if slot == furnaceFuel && !itemNamed(old, "bucket") && !itemNamed(old, "water_bucket") {
				continue
			}
			if accept(old) {
				removeOne(&f.slots[slot])
				d.furnaces.mu.Unlock()
				s.queueMenuBlockSlot(d, pos, slot, old, nil)
				return true
			}
		}
	}
	d.furnaces.mu.Unlock()
	return false
}

// slotsTakeOne finds the first stack a hopper may take out of slots and
// takes one item of it, if accept takes that item.
func slotsTakeOne(slots []ItemStack, accept func(ItemStack) bool) bool {
	for i := range slots {
		if slots[i].Empty() {
			continue
		}
		candidate := slots[i]
		if !accept(candidate) {
			continue
		}
		removeOne(&slots[i])
		return true
	}
	return false
}

// slotsInsert merges a single item into the first slot that takes it -
// a matching stack with room, or an empty one - updating moving to the
// remainder.
func slotsInsert(slots []ItemStack, moving *ItemStack) bool {
	moved := false
	for i := range slots {
		if moving.Empty() {
			break
		}
		if insertStack(&slots[i], moving) {
			moved = true
		}
	}
	return moved
}

// removeOne takes a single item off a stack, clearing the slot when it
// was the last.
func removeOne(stack *ItemStack) {
	stack.Count--
	if stack.Count <= 0 {
		*stack = ItemStack{}
	}
}

// isFuelItem reports whether an item burns, which is what a furnace's
// fuel slot accepts from a hopper.
func isFuelItem(id int32) bool {
	name, ok := world.ItemName(id)
	if !ok {
		return false
	}
	_, fuel := fuelTicks[name]
	return fuel
}

// insertStack merges moving into dst (empty or same item with room),
// updating moving to the remainder.
func insertStack(dst *ItemStack, moving *ItemStack) bool {
	if moving.Empty() {
		return false
	}
	if dst.Empty() {
		*dst = *moving
		*moving = ItemStack{}
		return true
	}
	if !dst.Stackable(*moving) || dst.Count >= dst.stackLimit() {
		return false
	}
	room := dst.stackLimit() - dst.Count
	move := moving.Count
	if move > room {
		move = room
	}
	dst.Count += move
	moving.Count -= move
	if moving.Count <= 0 {
		*moving = ItemStack{}
	}
	return true
}
