package server

import (
	"reflect"
	"slices"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Among the shared container specifications, only persistent storage
// and beacons have native key predicates and custom menu titles.
func (spec *containerSpec) acceptsLock() bool {
	switch spec.menu {
	case menuGeneric9x3, menuGeneric3x3, menuShulkerBox, menuBrewingStand, menuCrafter3x3, menuBeacon:
		return true
	}
	return false
}

// A native lock is an item predicate. Keep its normalized fields so
// that /data, block updates and region saves agree. Missing, empty
// and explicitly empty item lists have different meanings.
type containerLock map[string]any

func (s *Server) restoreContainerLock(d *dimension, pos world.Pos, value any) {
	fields, ok := value.(map[string]any)
	if !ok {
		delete(d.beLocks, pos)
		return
	}
	if d.beLocks == nil {
		d.beLocks = make(map[world.Pos]containerLock)
	}
	d.beLocks[pos] = s.decodeContainerLock(fields)
}

func (s *Server) restoreContainerFields(d *dimension, pos world.Pos, fields map[string]any) {
	restoreContainerName(d, pos, fields["CustomName"])
	s.restoreContainerLock(d, pos, fields["lock"])
}

func (d *dimension) writeContainerFields(pos world.Pos, fields map[string]any) {
	if name := d.beNames[pos]; name != nil {
		fields["CustomName"] = name
	}
	if lock := d.beLocks[pos]; lock != nil {
		// A command can modify the query result in place before applying it.
		fields["lock"] = nbtDeepCopy(map[string]any(lock))
	}
}

func (s *Server) decodeContainerLock(fields map[string]any) containerLock {
	lock := containerLock{}
	if items := s.lockItems(fields["items"]); items != nil {
		lock["items"] = items
	}
	if count := lockNumberRange(fields["count"]); count != nil {
		lock["count"] = count
	}
	for _, group := range []string{"components", "predicates"} {
		source, _ := fields[group].(map[string]any)
		if len(source) == 0 {
			continue
		}
		registry := "minecraft:data_component_type"
		if group == "predicates" {
			registry = "minecraft:data_component_predicate_type"
		}
		domain := builtinDomain(ProtocolVersion, registry)
		normalized := make(map[string]any)
		for k, v := range source {
			name, ok := jigsawIdentifier(k)
			if !ok {
				continue
			}
			if _, known := domain.byName[name]; !known {
				// A predicate without its own codec can name a registered component.
				// Its empty compound tests for presence, regardless of the value.
				if group == "predicates" {
					_, component := builtinDomain(ProtocolVersion, "minecraft:data_component_type").byName[name]
					if _, compound := v.(map[string]any); component && compound {
						normalized[name] = map[string]any{}
					}
				}
				continue
			}
			if value := lockComponent(group, name, v); value != nil {
				normalized[name] = value
			}
		}
		if len(normalized) > 0 {
			lock[group] = normalized
		}
	}
	return lock
}

// Item identifiers in a list are resolved separately. A singleton
// saves as a string. An explicit empty list matches no hand.
func (s *Server) lockItems(value any) any {
	domain := builtinDomain(ProtocolVersion, itemTagRegistry)
	item := func(raw any) (string, bool) {
		str, ok := raw.(string)
		if !ok {
			return "", false
		}
		name, ok := jigsawIdentifier(str)
		if !ok {
			return "", false
		}
		_, known := domain.byName[name]
		return name, known
	}
	switch v := value.(type) {
	case string:
		if tag, ok := strings.CutPrefix(v, "#"); ok {
			name, valid := jigsawIdentifier(tag)
			if valid {
				if _, known := s.lockTagMembers(name); known {
					return "#" + name
				}
			}
		} else if name, ok := item(v); ok {
			return name
		}
	case nbt.List:
		names := make([]any, 0, len(v.Items))
		for _, raw := range v.Items {
			if name, ok := item(raw); ok {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return nbt.List{Elem: nbt.TagEnd, Items: names}
		}
		if len(names) == 1 {
			return names[0]
		}
		return nbt.List{Elem: nbt.TagString, Items: names}
	}
	return nil
}

// Folder packs supply fully qualified names in the Configuration
// registry. The stock item table uses paths without the namespace.
func (s *Server) lockTagMembers(tag string) ([]string, bool) {
	if s.configItemTags != nil {
		names, ok := s.configItemTags[tag]
		return names, ok
	}
	names, ok := data.ItemTags[strings.TrimPrefix(tag, "minecraft:")]
	return names, ok
}

func lockNumberRange(raw any) any {
	if n, ok := nbtCodecInt(raw); ok {
		return n
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	result := make(map[string]any)
	for _, k := range []string{"min", "max"} {
		if val, found := m[k]; found {
			n, ok := nbtCodecInt(val)
			if !ok {
				return nil
			}
			result[k] = n
		}
	}
	lo, a := result["min"].(int32)
	hi, b := result["max"].(int32)
	if a && b {
		if lo > hi {
			return nil
		}
		if lo == hi {
			return lo
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func lockRangeMatches(raw any, n int32) bool {
	if want, ok := raw.(int32); ok {
		return n == want
	}
	m, _ := raw.(map[string]any)
	lo, a := m["min"].(int32)
	hi, b := m["max"].(int32)
	return (!a || lo <= n) && (!b || n <= hi)
}

func lockCustomData(raw any) map[string]any {
	if text, ok := raw.(string); ok {
		tag, end, err := parseSNBTTag(text, 0)
		if err != nil || end != len(text) || tag.kind != snbtCompound {
			return nil
		}
		raw = snbtToValue(tag)
	}
	m, _ := raw.(map[string]any)
	return m
}

func lockComponent(group, name string, value any) any {
	if group == "predicates" {
		switch name {
		case itemCustomDataComponent:
			m := lockCustomData(value)
			if m == nil {
				return nil
			}
			return componentSNBT(m)
		case "minecraft:damage":
			m, ok := value.(map[string]any)
			if !ok {
				return nil
			}
			result := make(map[string]any)
			for _, k := range []string{"damage", "durability"} {
				if r := lockNumberRange(m[k]); r != nil {
					result[k] = r
				}
			}
			return result
		}
	} else {
		switch name {
		case "minecraft:unbreakable":
			if _, ok := value.(map[string]any); ok {
				return map[string]any{}
			}
			return nil
		case "minecraft:custom_name":
			var it ItemStack
			if !setItemCustomName(&it, value) {
				return nil
			}
			return componentNBTValue(it.Name, it.NameComp)
		case "minecraft:damage", "minecraft:max_stack_size", "minecraft:max_damage":
			if n, ok := nbtCodecInt(value); ok {
				return n
			}
			return nil
		case itemCustomDataComponent:
			m := lockCustomData(value)
			if m == nil {
				return nil
			}
			return nbtDeepCopy(m)
		}
	}
	// Keep registered values the runtime does not yet interpret. They
	// must not silently turn a locked container into an unlocked one.
	return nbtDeepCopy(value)
}

func (lock containerLock) matches(s *Server, held ItemStack) bool {
	name := "minecraft:air"
	if held.Empty() {
		held = ItemStack{}
	} else {
		path, ok := world.ItemName(held.ID)
		if !ok {
			return false
		}
		name = "minecraft:" + path
	}
	switch items := lock["items"].(type) {
	case string:
		if tag, ok := strings.CutPrefix(items, "#"); ok {
			members, _ := s.lockTagMembers(tag)
			item := name
			if s.configItemTags == nil {
				item = strings.TrimPrefix(item, "minecraft:")
			}
			if !slices.Contains(members, item) {
				return false
			}
		} else if items != name {
			return false
		}
	case nbt.List:
		if !slices.Contains(items.Items, any(name)) {
			return false
		}
	}
	if !lockRangeMatches(lock["count"], held.Count) {
		return false
	}
	exact, _ := lock["components"].(map[string]any)
	checks, _ := lock["predicates"].(map[string]any)
	if len(exact)+len(checks) == 0 {
		return true
	}
	if held.Empty() {
		return false
	}
	maxDamage := held.damageLimit()
	actual := itemComponentsNBT(held)
	if len(exact) != 0 {
		if held.Limits.MaxStackSize >= 0 {
			actual["minecraft:max_stack_size"] = held.stackLimit()
		}
		if maxDamage > 0 {
			actual["minecraft:max_damage"] = maxDamage
		}
		if held.hasDamage() {
			actual["minecraft:damage"] = held.Damage
		}
		for key, want := range exact {
			if !reflect.DeepEqual(actual[key], want) {
				return false
			}
		}
	}
	for key, want := range checks {
		switch key {
		case itemCustomDataComponent:
			if !nbtPartialEqual(held.CustomData.compound(), lockCustomData(want)) {
				return false
			}
		case "minecraft:damage":
			bounds := want.(map[string]any)
			if !held.hasDamage() || !lockRangeMatches(bounds["damage"], held.Damage) || !lockRangeMatches(bounds["durability"], maxDamage-held.Damage) {
				return false
			}
		default:
			// Other typed predicates need their own value checks. Only a
			// component with no predicate codec uses the presence rule.
			if _, typed := builtinDomain(ProtocolVersion, "minecraft:data_component_predicate_type").byName[key]; typed {
				return false
			}
			if !itemComponentPresent(held.ID, key, actual) {
				return false
			}
		}
	}
	return true
}

// A spectator can inspect a locked container, but must never generate
// loot for it. This refusal also consumes a menu number, without a sound.
func (s *Server) denySpectatorLoot(sess *Session) bool {
	if sess.mode() != GameModeSpectator {
		return false
	}
	sess.beginContainer(false)
	msg := translatable("container.spectatorCantOpen")
	msg.color = "red"
	s.sendActionBar(sess, msg)
	return true
}

// Combined chest titles use the first named half in slot order, even
// when it is the other half's lock that denied the request.
func (d *dimension) containerCustomName(positions ...world.Pos) any {
	for _, pos := range positions {
		if value := d.beNames[pos]; value != nil {
			return value
		}
	}
	return nil
}

// A denial consumes one menu ID, regardless of how many locks fail.
// The actor receives the title and everyone nearby hears one sound,
// centered between both halves for a double chest.
func (s *Server) containerLocked(sess *Session, d *dimension, title string, positions ...world.Pos) bool {
	if sess.mode() == GameModeSpectator {
		return false
	}
	for _, pos := range positions {
		lock := d.beLocks[pos]
		if lock == nil || lock.matches(s, sess.heldStack()) {
			continue
		}
		sess.beginContainer(false)
		name := d.containerCustomName(positions...)
		if name == nil {
			name = translatable(title)
		}
		s.sendActionBar(sess, translatable("container.isLocked", name))
		first, last := positions[0], positions[len(positions)-1]
		x := float64(first.X+last.X+1) / 2
		z := float64(first.Z+last.Z+1) / 2
		s.playSoundSrc(d.name, x, float64(first.Y)+.5, z, soundEventIDs["block.chest.locked"], srcBlocks, 1, 1, nil)
		return true
	}
	return false
}
