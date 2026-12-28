package server

// updatePlayerArmorAttributes materializes default armor modifiers per slot.
// Other slot changes leave explicitly removed modifiers alone. Snapshots use
// equipMatch's existing scalar/component-string comparison; mutable nested
// Contents transitions are outside that comparison's current guarantees.
func (s *Server) updatePlayerArmorAttributes(sess *Session) {
	player, ok := s.entities.GetPtr(sess.entityID.Load())
	if !ok {
		return
	}
	current := [5]struct {
		slot  string
		stack ItemStack
	}{
		{"head", sess.stackAt(slotArmorStart)},
		{"chest", sess.stackAt(slotArmorStart + 1)},
		{"legs", sess.stackAt(slotArmorStart + 2)},
		{"feet", sess.stackAt(slotArmorStart + 3)},
		{"body", sess.bodyArmor},
	}
	initialized := player.playerArmorAttrsInit
	for index, part := range current {
		previous := player.playerArmorStacks[index]
		changed := !initialized || !equipMatch(previous, part.stack)
		if part.slot == "feet" {
			player.updateSoulSpeed(sess, part.stack, changed)
		}
		if !changed {
			continue
		}
		player.playerArmorStacks[index] = part.stack
		if part.slot == "head" && sess.ver.Protocol == ProtocolVersion {
			const key = "minecraft:enchantment.aqua_affinity/head"
			if level := part.stack.enchLevel("aqua_affinity"); level > 0 {
				player.setEquipmentAttribute("submerged_mining_speed", key, attrMod{value: 4 * float64(level), op: 2})
			} else if previous.enchLevel("aqua_affinity") > 0 {
				delete(player.AttrMods["submerged_mining_speed"], key)
				player.markAttrDirty("submerged_mining_speed")
			}
		}
		if !previous.Empty() {
			if name, valid := itemNameOf(previous.ID); valid {
				for _, modifier := range itemArmorAttributes[name] {
					if modifier.slot != part.slot {
						continue
					}
					if _, exists := player.AttrMods[modifier.attribute][modifier.key]; exists {
						delete(player.AttrMods[modifier.attribute], modifier.key)
						player.markAttrDirty(modifier.attribute)
					}
				}
			}
		}
		if !part.stack.Empty() {
			if name, valid := itemNameOf(part.stack.ID); valid {
				for _, modifier := range itemArmorAttributes[name] {
					if modifier.slot != part.slot {
						continue
					}
					player.setEquipmentModifier(modifier.attribute, modifier.key, modifier.value)
				}
			}
		}
	}
	player.playerArmorAttrsInit = true
	sess.equipSettledOK = false
}
