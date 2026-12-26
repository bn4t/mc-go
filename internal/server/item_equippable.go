package server

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/nbt"
)

const (
	compEquippable                      = 32
	equipmentRemoved     equipmentPatch = "!"
	genericEquipSound                   = "minecraft:item.armor.equip_generic"
	genericShearingSound                = "minecraft:item.shears.snip"
)

// Keep ItemStack comparable and avoid allocating a list per ordinary
// stack. Only overrides carry the canonical JSON of an equipmentSpec.
// Native saves and the wire use the component's own encodings.
type equipmentPatch string

// The component codec's write order resolves same-bucket ties in
// /data get, such as slot with asset_id and equip_sound with allowed_entities.
var equipmentFieldOrder = []string{"slot", "equip_sound", "asset_id", "camera_overlay",
	"allowed_entities", "dispensable", "swappable", "damage_on_hurt",
	"equip_on_interact", "can_be_sheared", "shearing_sound"}

type equipmentSpec struct {
	Slot           string
	EquipSound     equipmentSound
	Asset, Overlay string
	Tag            string
	// nil is unrestricted unless a tag is present. An empty list denies all.
	Entities                             []string
	Dispensable, Swappable, DamageOnHurt bool
	EquipOnInteract, CanBeSheared        bool
	ShearingSound                        equipmentSound
}
type equipmentSound struct {
	ID     string
	Direct bool
	Range  *float32
}

var equipmentSlots = []string{"mainhand", "feet", "legs", "chest", "head", "offhand", "body", "saddle"}

func (e equipmentSpec) patch() equipmentPatch {
	raw, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	return equipmentPatch(raw)
}

func (p equipmentPatch) override() (equipmentSpec, bool) {
	var e equipmentSpec
	if p == "" || p == equipmentRemoved {
		return e, false
	}
	err := json.Unmarshal([]byte(p), &e)
	return e, err == nil && slices.Contains(equipmentSlots, e.Slot)
}

func (it *ItemStack) normalizeEquippable() {
	if it.Equippable == "" {
		return
	}
	name, _ := itemNameOf(it.ID)
	base, ok := equipmentDefaults[name]
	if !ok && it.Equippable == equipmentRemoved || ok && it.Equippable == base.patch() {
		it.Equippable = ""
		it.rememberPatchOrder(strings.ReplaceAll(it.patchOrder, string(rune(compEquippable)), ""))
	}
}

func (it ItemStack) equipment() (equipmentSpec, bool) {
	if it.Equippable != "" {
		return it.Equippable.override()
	}
	name, _ := itemNameOf(it.ID)
	e, ok := equipmentDefaults[name]
	return e, ok
}

func (e equipmentSpec) allows(kind string) bool {
	if e.Tag != "" {
		return slices.Contains(data.EntityTypeTags[strings.TrimPrefix(e.Tag, "minecraft:")], kind)
	}
	return e.Entities == nil || slices.Contains(e.Entities, normalizeID(kind))
}

func equipIdentifier(raw any) (string, string) {
	if msg := componentIdentifierFailure(raw); msg != "" {
		return "", msg
	}
	return componentResourceID(raw.(string)), ""
}

func equipmentSoundValue(v any, def string) (equipmentSound, string) {
	var s equipmentSound
	if v == nil {
		return s, ""
	}
	if m, ok := v.(map[string]any); ok {
		if _, ok := m["sound_id"]; !ok {
			return s, "No key sound_id in MapLike[" + snbtCompact(m) + "]"
		}
		id, msg := equipIdentifier(m["sound_id"])
		if msg != "" {
			return s, msg
		}
		s.ID, s.Direct = id, true
		if raw, ok := m["range"]; ok {
			n, ok := nbtFloat(raw)
			if !ok || math.IsInf(float64(n), 0) || math.IsNaN(float64(n)) {
				return s, "Not a number"
			}
			s.Range = &n
		}
		return s, ""
	}
	id, msg := equipIdentifier(v)
	if msg != "" {
		return s, msg
	}
	if _, ok := builtinDomain(776, "minecraft:sound_event").byName[id]; !ok {
		return s, "Failed to get element ResourceKey[minecraft:sound_event / " + id + "]"
	}
	if id != def {
		s.ID = id
	}
	return s, ""
}

func (e *equipmentSpec) allowedValue(raw any) string {
	if id, ok := raw.(string); ok && strings.HasPrefix(id, "#") {
		tag, msg := equipIdentifier(id[1:])
		if msg != "" {
			return msg
		}
		if _, ok := data.EntityTypeTags[strings.TrimPrefix(tag, "minecraft:")]; !ok {
			return "Missing tag: '" + tag + "' in 'minecraft:entity_type'"
		}
		e.Tag = tag
		return ""
	}
	ids := []any{raw}
	if l, ok := raw.(nbt.List); ok {
		ids = l.Items
	}
	e.Entities = make([]string, 0, len(ids))
	for _, v := range ids {
		id, msg := equipIdentifier(v)
		if msg != "" {
			return msg
		}
		if _, ok := builtinDomain(776, "minecraft:entity_type").byName[id]; !ok {
			if _, list := raw.(nbt.List); list {
				return "Failed to get element " + id
			}
			return fmt.Sprintf("Failed to parse either. First: Not a tag id; Second: Failed to parse either. First: Not a list: %s; Second: Failed to get element %s", snbtCompact(raw), id)
		}
		e.Entities = append(e.Entities, id)
	}
	return ""
}

func (it *ItemStack) setEquippable(value any) string {
	m, ok := value.(map[string]any)
	if !ok {
		return "Not a map: " + snbtCompact(value)
	}
	raw, ok := m["slot"]
	if !ok {
		return "No key slot in MapLike[" + snbtCompact(m) + "]"
	}
	slot, ok := raw.(string)
	if !ok {
		return "Not a string"
	}
	if !slices.Contains(equipmentSlots, slot) {
		return "Unknown element name:" + slot
	}
	e := equipmentSpec{Slot: slot, Dispensable: true, Swappable: true, DamageOnHurt: true}
	var msg string
	if e.EquipSound, msg = equipmentSoundValue(m["equip_sound"], genericEquipSound); msg != "" {
		return msg
	}
	for _, f := range []struct {
		key   string
		field *string
	}{{"asset_id", &e.Asset}, {"camera_overlay", &e.Overlay}} {
		if v, ok := m[f.key]; ok {
			if *f.field, msg = equipIdentifier(v); msg != "" {
				return msg
			}
		}
	}
	if v, ok := m["allowed_entities"]; ok {
		if msg := e.allowedValue(v); msg != "" {
			return msg
		}
	}
	for _, f := range []struct {
		key   string
		field *bool
	}{
		{"dispensable", &e.Dispensable}, {"swappable", &e.Swappable}, {"damage_on_hurt", &e.DamageOnHurt}, {"equip_on_interact", &e.EquipOnInteract}, {"can_be_sheared", &e.CanBeSheared},
	} {
		if v, ok := m[f.key]; ok {
			n, valid := nbtCodecInt(v)
			if !valid {
				return "Not a number"
			}
			*f.field = int8(n) != 0
		}
	}
	if e.ShearingSound, msg = equipmentSoundValue(m["shearing_sound"], genericShearingSound); msg != "" {
		return msg
	}
	it.Equippable = e.patch()
	return ""
}

func (s equipmentSound) nbtValue() any {
	if !s.Direct {
		return s.ID
	}
	out := map[string]any{"sound_id": s.ID}
	if s.Range != nil {
		out["range"] = *s.Range
	}
	return out
}

func (e equipmentSpec) nbtValue() map[string]any {
	m := map[string]any{"slot": e.Slot}
	if e.EquipSound.ID != "" {
		m["equip_sound"] = e.EquipSound.nbtValue()
	}
	if e.Asset != "" {
		m["asset_id"] = e.Asset
	}
	if e.Overlay != "" {
		m["camera_overlay"] = e.Overlay
	}
	switch {
	case e.Tag != "":
		m["allowed_entities"] = "#" + e.Tag
	case len(e.Entities) == 1:
		m["allowed_entities"] = e.Entities[0]
	case e.Entities != nil:
		names := make([]any, len(e.Entities))
		for i, v := range e.Entities {
			names[i] = v
		}
		m["allowed_entities"] = snbtListValue(names)
	}
	if !e.Dispensable {
		m["dispensable"] = int8(0)
	}
	if !e.Swappable {
		m["swappable"] = int8(0)
	}
	if !e.DamageOnHurt {
		m["damage_on_hurt"] = int8(0)
	}
	if e.EquipOnInteract {
		m["equip_on_interact"] = int8(1)
	}
	if e.CanBeSheared {
		m["can_be_sheared"] = int8(1)
	}
	if e.ShearingSound.ID != "" {
		m["shearing_sound"] = e.ShearingSound.nbtValue()
	}
	return m
}
