package server

import (
	"math"
	"slices"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// WanderingTrader keeps the forced age and lock from AgeableMob but
// clamps the loaded age. This also applies to a live /data merge.
func loadedMobAge(name string, age int32) int32 {
	if name == "wandering_trader" {
		return max(0, age)
	}
	return age
}

// AgeableMob.mobInteract checks baby state and the entity type tag
// cannot_be_age_locked. Tadpoles have their own age counter and no
// AgeableMob baby flag.
func (e *Entity) toggleAgeLock(name string) bool {
	if e.ageLockTicks != 0 {
		return false
	}
	if name == "tadpole" {
		e.Age = 0
	} else {
		if !ageableTypes[name] || !e.Baby || slices.Contains(data.EntityTypeTags["cannot_be_age_locked"], name) {
			return false
		}
		e.Age = -24000
		if name == "sniffer" {
			e.Age = -48000
		}
	}
	e.AgeLocked = !e.AgeLocked
	if e.AgeLocked {
		e.PersistenceRequired = true
	}
	e.ageLockTicks = 40
	e.MetaDirty = true
	return true
}

func (s *Server) goldenDandelion(sess *Session, id, hand int32) bool {
	held, slot := sess.stackForHand(hand)
	if held.Empty() || held.ID != world.ItemIDs["golden_dandelion"] || sess.mode() == GameModeSpectator {
		return false
	}
	e, ok := s.entities.GetPtr(id)
	if !ok || !e.Living || e.Dying || e.Dormant || e.Dim != sess.dimName() {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	if !e.toggleAgeLock(name) {
		return false
	}
	if sess.mode() != GameModeCreative {
		sess.consumeSlot(slot, 1)
	}
	// Both viewers hear the same block-centered player sound, even on
	// a silent mob. The age-lock particles are client-side.
	key := "item.golden_dandelion.use"
	if !e.AgeLocked {
		key = "item.golden_dandelion.unuse"
	}
	if sound, ok := SoundEventID(key); ok {
		s.playSoundSrc(e.Dim, math.Floor(e.X)+.5, math.Floor(e.Y)+.5, math.Floor(e.Z)+.5, sound, srcPlayers, 1, 1, nil)
	}
	s.firePlayerInteractedEntity(sess, name, "golden_dandelion")
	return true
}
