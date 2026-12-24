package server

import "strings"

// A missing or invalid holder leaves the previous choice intact. A
// fresh entity resolves an empty name to the type's registry default.
func loadAnimalHolders(e *Entity, name string, fields animalFields) {
	load := func(key string, registry map[string]int32, target *string) {
		if registry == nil {
			return
		}
		value, ok := fields(key).(string)
		if !ok {
			return
		}
		value = strings.TrimPrefix(value, "minecraft:")
		if _, known := registry[value]; known && value != *target {
			*target = value
			e.MetaDirty = true
		}
	}
	load("variant", holderVariantIDs[name], &e.VariantName)
	load("sound_variant", holderSoundVariantIDs[name], &e.SoundVariant)
}
