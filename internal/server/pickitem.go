package server

import "mc-go/internal/world"

func (sess *Session) canPickBlock(pos world.Pos) bool {
	if sess.ver.Protocol == ProtocolVersion {
		return withinPlayerBlockInteractionRange(sess, pos, 1)
	}
	return withinReach(sess, pos, reachSurvival+1)
}

func (s *Server) addPickedBlockData(d *dimension, pos world.Pos, block world.Block, stack *ItemStack) {
	if spec, ok := signSpecOf(block); ok {
		text, _ := s.signAt(d, pos)
		stack.BlockEntityData, _ = newItemBlockEntityData(spec.name, signData(text))
		return
	}
	var contents [shulkerSlots]ItemStack
	name, _ := world.StateOwner(block)
	switch {
	case isChestBlock(block):
		d.chests.mu.Lock()
		if chest := d.chests.chests[pos]; chest != nil {
			copy(contents[:], chest.slots[:])
		}
		d.chests.mu.Unlock()
	case isShulkerBoxBlock(block) || name == "minecraft:barrel":
		d.containers.mu.Lock()
		if container := d.containers.containers[pos]; container != nil {
			copy(contents[:], container.slots)
		}
		d.containers.mu.Unlock()
	default:
		return
	}
	setItemCustomName(stack, d.beNames[pos])
	for _, item := range contents {
		if !item.Empty() {
			stack.Contents = &contents
			break
		}
	}
}

// pickItem selects a plain item of the given type.
func (sess *Session) pickItem(itemID int32) {
	sess.pickStack(ItemStack{ID: itemID, Count: 1})
}

// pickStack selects an existing identical stack, moves a main-inventory
// stack to a suitable hotbar slot, or creates it for creative players. Measured
// on 26.2 ServerGamePacketListenerImpl.tryPickItem and Inventory's pick helpers:
// selection searches hotbar before main inventory, empty hotbar slots wrap from
// the current selection, then unenchanted slots are preferred. The cursor is
// independent of this operation.
func (sess *Session) pickStack(target ItemStack) {
	if target.Empty() {
		return
	}
	sess.invMu.Lock()
	selected := sess.held.Load()
	found := int16(-1)
	for i := int16(0); i < 36; i++ {
		slot := i
		if i < 9 {
			slot = slotHotbarStart + i
		}
		if target.Stackable(sess.inv[slot]) {
			found = slot
			break
		}
	}
	changed := map[int16]ItemStack{}
	if found >= slotHotbarStart {
		selected = int32(found - slotHotbarStart)
	} else if found >= 0 || sess.mode() == GameModeCreative {
		suitable := selected
		emptyFound := false
		for i := int32(0); i < 9; i++ {
			h := (selected + i) % 9
			if sess.inv[slotHotbarStart+h].Empty() {
				suitable = h
				emptyFound = true
				break
			}
		}
		if !emptyFound {
			for i := int32(0); i < 9; i++ {
				h := (selected + i) % 9
				if sess.inv[slotHotbarStart+h].Ench == "" {
					suitable = h
					break
				}
			}
		}
		selected = suitable
		dest := int16(slotHotbarStart + selected)
		old := sess.inv[dest]
		if found >= 0 {
			sess.inv[dest], sess.inv[found] = sess.inv[found], old
			changed[found] = old
		} else {
			if !old.Empty() {
				for i := int16(slotMainStart); i < slotHotbarStart; i++ {
					if sess.inv[i].Empty() {
						sess.inv[i] = old
						changed[i] = old
						break
					}
				}
			}
			sess.inv[dest] = target
		}
		changed[dest] = sess.inv[dest]
	}
	sess.invMu.Unlock()
	sess.selectHotbar(selected)
	// Stable player-window order keeps the updates deterministic.
	for slot := int16(slotMainStart); slot < slotOffhand; slot++ {
		if it, ok := changed[slot]; ok {
			if sess.ver.Protocol == ProtocolVersion {
				sess.invState.Add(1)
			}
			_ = sess.server.sendContainerSlot(sess, slot, it)
		}
	}
}
