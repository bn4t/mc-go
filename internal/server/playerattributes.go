package server

// updatePlayerEquipmentAttributes materializes generated main-hand modifiers.
// Rewriting an identical stack leaves explicit /attribute removals intact;
// changing components or switching away and back applies the modifiers again.
func (s *Server) updatePlayerEquipmentAttributes(sess *Session) {
	player, ok := s.entities.GetPtr(sess.entityID.Load())
	if !ok {
		return
	}
	held := sess.heldStack()
	if player.playerEquipmentAttrsInit && equipMatch(player.playerAttributeStack, held) {
		return
	}
	previous := player.playerAttributeStack
	player.playerAttributeStack = held
	player.playerEquipmentAttrsInit = true
	sess.equipSettledOK = false
	if sess.ver.Protocol == ProtocolVersion {
		const key = "minecraft:enchantment.efficiency/mainhand"
		if level := held.enchLevel("efficiency"); level > 0 {
			player.setEquipmentModifier("mining_efficiency", key, float64(float64(level)*float64(level))+1)
		} else if previous.enchLevel("efficiency") > 0 {
			delete(player.AttrMods["mining_efficiency"], key)
			player.markAttrDirty("mining_efficiency")
		}
	}
	for _, spec := range []struct {
		attr, key string
		values    map[string]float64
	}{
		{"attack_damage", "minecraft:base_attack_damage", itemAttackDamageMod},
		{"attack_speed", "minecraft:base_attack_speed", itemAttackSpeedMod},
	} {
		oldPresent := false
		if !previous.Empty() {
			if name, valid := itemNameOf(previous.ID); valid {
				_, oldPresent = spec.values[name]
			}
		}
		amount, newPresent := 0.0, false
		if !held.Empty() {
			if name, valid := itemNameOf(held.ID); valid {
				amount, newPresent = spec.values[name]
			}
		}
		if !oldPresent && !newPresent {
			continue
		}
		if oldPresent {
			delete(player.AttrMods[spec.attr], spec.key)
		}
		if newPresent {
			player.setEquipmentModifier(spec.attr, spec.key, amount)
		} else {
			player.markAttrDirty(spec.attr)
		}
	}
}

// flushPlayerAttributes includes the owning client as well as trackers. Bases
// and modifiers stay raw on the wire; clients evaluate the ranged result.
func (s *Server) flushPlayerAttributes(sess *Session) {
	player, ok := s.entities.GetPtr(sess.entityID.Load())
	if !ok {
		return
	}
	s.flushPlayerAttributesFor(sess, player)
}

func (s *Server) flushPlayerAttributesFor(sess *Session, player *Entity) {
	if len(player.AttrsDirty) == 0 {
		return
	}
	body := mobSyncAttrs(player, s.clock.count)
	if body == nil {
		return
	}
	player.AttrsDirty = nil
	player.AttrDirty = false
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != player.Dim {
			return true
		}
		if other != sess && !other.tracksEntity(player.ID) {
			return true
		}
		_ = cache.writeAttributes(other, body)
		return true
	})
}

// Equipment modifiers are transient. Rebuild them from the worn or held
// stack after loading instead of writing them to the player's save.
func (player *Entity) setEquipmentModifier(name, key string, value float64) {
	player.setEquipmentAttribute(name, key, attrMod{value: value})
}

func (player *Entity) setEquipmentAttribute(name, key string, mod attrMod) {
	if player.AttrMods == nil {
		player.AttrMods = map[string]map[string]attrMod{}
	}
	if player.AttrMods[name] == nil {
		player.AttrMods[name] = map[string]attrMod{}
	}
	player.AttrMods[name][key] = mod
	player.markAttrDirty(name)
}
