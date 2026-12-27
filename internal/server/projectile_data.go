package server

import (
	"math"
	"mc-go/internal/world"
)

// The owner and flight flags also apply to shafts. Fireworks load
// them together with their attachment state.
func usesProjectileFlight(name string) bool {
	return summonThrownNames[name] || hurtingProjectileTypes[name] || name == "shulker_bullet" || name == "arrow" || name == "spectral_arrow" || name == "trident"
}

// Keep a saved owner even if its chunk has not loaded yet. Only a
// resolved entity has an ID for the spawn packet and damage event.
func (s *Server) loadProjectileFlight(e *Entity, save map[string]any) {
	e.ProjOwner, e.HasProjOwner = numericEntityUUID(save["Owner"])
	e.arrowShooter = 0
	s.resolveProjectileOwner(e)
	kind, _ := EntityTypeName(e.Type)
	e.loadProjectileItem(kind, save["Item"])
	if kind == "spectral_arrow" {
		e.arrowGlow = nil
		if ticks, ok := savedSpectralDuration(save["Duration"]); ok {
			e.arrowGlow = &ticks
		}
	}
	if kind == "trident" {
		e.tridentDealt = int8(itemSavedShort(save["DealtDamage"], 0)) != 0
	}
	if shaftType(e.Type) {
		e.arrowDamage, e.arrowDamageSet = nbtDouble(save["damage"])
		e.arrowPierce = int32(int8(itemSavedShort(save["PierceLevel"], 0)))
	}
	// Numeric flags narrow through a floored signed byte.
	e.LeftOwner = int8(itemSavedShort(save["LeftOwner"], 0)) != 0
	e.HasBeenShot = int8(itemSavedShort(save["HasBeenShot"], 0)) != 0
	if e.Type == mustEntityType("wither_skull") {
		if danger := int8(itemSavedShort(save["dangerous"], 0)) != 0; danger != e.Dangerous {
			e.Dangerous = danger
			e.MetaDirty = true
		}
	}
}

// Duration is a signed int. Integer tags narrow directly, whereas
// floating tags round down before conversion.
func savedSpectralDuration(value any) (int32, bool) {
	switch n := value.(type) {
	case float32:
		return nbtFloatInt(math.Floor(float64(n))), true
	case float64:
		return nbtFloatInt(math.Floor(n)), true
	}
	return nbtInt32(value)
}

func (e *Entity) spectralDuration() int32 {
	if e.arrowGlow != nil {
		return *e.arrowGlow
	}
	return 200
}

func (s *Server) resolveProjectileOwner(e *Entity) {
	if e.HasProjOwner {
		if owner, ok := s.entities.GetPtr(e.arrowShooter); !ok || owner.UUID != e.ProjOwner {
			e.arrowShooter = s.entityIDByUUID(e.ProjOwner)
		}
	}
	e.Data = e.arrowShooter
}

// A minecart or another nonliving entity may appear in the spawn
// packet. Only a living owner can supply damage credit for a blast,
// wither skull, shulker bullet or llama spit.
func (s *Server) livingProjectileOwner(e *Entity) (*Session, *Entity) {
	if e.arrowShooter <= 0 {
		return nil, nil
	}
	if p := s.sessionByEntityID(e.arrowShooter); p != nil && p.dimName() == e.Dim {
		return p, nil
	}
	if m, ok := s.entities.GetPtr(e.arrowShooter); ok && m.Living && m.Dim == e.Dim && !m.Dormant {
		return nil, m
	}
	return nil, nil
}

// Only the item-bearing families synchronize slot 8 as an item.
// The two fireball sizes share the same default stack.
func projectileItemName(kind string) string {
	switch kind {
	case "small_fireball", "fireball":
		return "fire_charge"
	case "egg", "snowball", "ender_pearl", "experience_bottle", "splash_potion", "lingering_potion":
		return kind
	}
	return ""
}

func projectileItemStack(kind string, raw any) ItemStack {
	name := projectileItemName(kind)
	if name == "" {
		return ItemStack{}
	}
	it := savedEntityStack(raw)
	if it.Empty() {
		it.ID, _ = world.ItemID(name)
	}
	it.Count = 1
	return it
}

// An entity load replaces the carried stack even for an unrelated
// edit. Reset any earlier potion when changing the item.
func (e *Entity) loadProjectileItem(kind string, raw any) {
	it := projectileItemStack(kind, raw)
	if it.Empty() {
		return
	}
	e.Item = it
	if kind == "splash_potion" || kind == "lingering_potion" {
		e.splashPotion = it.Potion
	}
}
