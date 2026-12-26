package server

// Command tags and saved compounds share the same field defaults.
// Convert only the keys needed by this species.
type animalFields func(string) any

func summonFields(tag *snbtTag) animalFields {
	return func(key string) any {
		if v := tag.vals[key]; v != nil {
			return snbtToValue(v)
		}
		return nil
	}
}

func (fields animalFields) number(key string) int32 {
	v, _ := nbtInt32(fields(key))
	return v
}

// The default goat has two horns, including when a tagged summon
// sets a negative Age. Losing a horn is independent of aging.
type goatTraits struct {
	Screaming, MissingLeft, MissingRight bool
}

func (fields animalFields) flag(key string, fallback bool) bool {
	// Numeric flag tags floor a floating point operand before
	// narrowing it to a byte.
	value := fields(key)
	v, ok := nbtCodecInt(value)
	switch n := value.(type) {
	case float64:
		if n < float64(v) {
			v--
		}
	case float32:
		if n < float32(v) {
			v--
		}
	}
	if !ok {
		return fallback
	}
	return int8(v) != 0
}

func loadLlamaTraits(e *Entity, fields animalFields) {
	strength := max(1, min(5, fields.number("Strength")))
	skin := max(0, min(3, fields.number("Variant")))
	if strength != e.Strength || skin != e.LlamaVariant {
		e.Strength, e.LlamaVariant = strength, skin
		e.MetaDirty = true
	}
}

func (fields animalFields) gene(key string) string {
	v, _ := fields(key).(string)
	if pandaGeneOrdinal(v) == 0 {
		return "normal"
	}
	return v
}

func loadAnimalTraits(e *Entity, name string, fields animalFields) {
	loadAnimalHolders(e, name, fields)
	if name == "axolotl" || abstractFishTypes[name] {
		bucket := nbtTruth(fields("FromBucket"))
		if bucket != e.FromBucket {
			e.FromBucket = bucket
			e.MetaDirty = true
		}
	}
	var variant int32
	switch name {
	case "bat":
		flags, _ := numericNBTElement[byte](fields("BatFlags"))
		if flags != e.BatFlags {
			e.BatFlags = flags
			e.MetaDirty = true
		}
		return
	case "goat":
		goat := goatTraits{
			Screaming:    fields.flag("IsScreamingGoat", false),
			MissingLeft:  !fields.flag("HasLeftHorn", true),
			MissingRight: !fields.flag("HasRightHorn", true),
		}
		if goat != e.Goat {
			e.Goat = goat
			e.MetaDirty = true
		}
		return
	case "pufferfish":
		// Negative values survive. Only the upper limit is enforced.
		if puff := min(2, fields.number("PuffState")); puff != e.PuffState {
			e.PuffState = puff
			e.MetaDirty = true
		}
		return
	case "panda":
		main, hidden := fields.gene("MainGene"), fields.gene("HiddenGene")
		if main != e.GeneMain || hidden != e.GeneHidden {
			e.GeneMain, e.GeneHidden = main, hidden
			e.MetaDirty = true
		}
		return
	case "salmon":
		size, _ := fields("type").(string)
		size = salmonVariantName(salmonVariantID(size))
		if size != e.VariantName {
			e.VariantName = size
			e.MetaDirty = true
		}
		return
	case "horse":
		variant = fields.number("Variant")
	case "axolotl":
		variant = fields.number("Variant")
		if variant < 0 || variant > 4 {
			variant = 0
		}
	case "parrot":
		variant = max(0, min(4, fields.number("Variant")))
	case "tropical_fish":
		variant = repackTropicalVariant(fields.number("Variant"))
	case "rabbit":
		e.MoreCarrotTicks = fields.number("MoreCarrotTicks")
		variant = fields.number("RabbitType")
		if variant == 99 {
			e.CustomName = `{"translate":"entity.minecraft.killer_bunny"}`
			e.CustomNameComp = true
		} else if variant < 0 || variant > 5 {
			variant = 0
		}
	default:
		return
	}
	if variant != e.Variant {
		e.Variant = variant
		e.MetaDirty = true
	}
}
