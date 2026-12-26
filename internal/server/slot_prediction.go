package server

import (
	"encoding/binary"
	"hash/crc32"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Protocol 776 computes CRC32C over typed values. Integers are little
// endian and a string starts with its length in UTF-16 code units.
var slotChecksumTable = crc32.MakeTable(crc32.Castagnoli)

func slotNumberChecksum(tag byte, value uint32) uint32 {
	raw := [5]byte{tag}
	binary.LittleEndian.PutUint32(raw[1:], value)
	return crc32.Checksum(raw[:], slotChecksumTable)
}

func slotIntChecksum(value int32) uint32 {
	return slotNumberChecksum(8, uint32(value))
}

func slotStringChecksum(value string) uint32 {
	raw := make([]byte, 5, 5+2*len(value))
	raw[0] = 12
	for _, r := range value {
		if r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			raw = binary.LittleEndian.AppendUint16(raw, uint16(hi))
			r = lo
		}
		raw = binary.LittleEndian.AppendUint16(raw, uint16(r))
	}
	binary.LittleEndian.PutUint32(raw[1:], uint32((len(raw)-5)/2))
	return crc32.Checksum(raw, slotChecksumTable)
}

// An enchantment map uses namespaced keys and integer levels. Order by
// the unsigned key checksum, breaking ties by the level checksum.
func slotEnchantmentChecksum(value string) (uint32, bool) {
	pairs := make([]uint64, 0, 1+strings.Count(value, ","))
	for entry := range strings.SplitSeq(value, ",") {
		name, raw, ok := strings.Cut(entry, ":")
		level, err := strconv.ParseInt(raw, 10, 32)
		if !ok || name == "" || err != nil {
			return 0, false
		}
		key := slotStringChecksum("minecraft:" + name)
		pairs = append(pairs, uint64(key)<<32|uint64(slotIntChecksum(int32(level))))
	}
	return slotMapChecksum(pairs), true
}

// Component maps sort by unsigned key checksum, then value checksum.
func slotMapChecksum(pairs []uint64) uint32 {
	slices.Sort(pairs)
	raw := make([]byte, 1, 2+8*len(pairs))
	raw[0] = 2
	for _, pair := range pairs {
		raw = binary.LittleEndian.AppendUint32(raw, uint32(pair>>32))
		raw = binary.LittleEndian.AppendUint32(raw, uint32(pair))
	}
	return crc32.Checksum(append(raw, 3), slotChecksumTable)
}

func slotDoubleChecksum(n float64) uint32 {
	raw := [9]byte{11}
	binary.LittleEndian.PutUint64(raw[1:], math.Float64bits(n))
	return crc32.Checksum(raw[:], slotChecksumTable)
}

func slotDecorationChecksum(encoded itemCustomData) (uint32, bool) {
	decorations := encoded.compound()
	if decorations == nil {
		return 0, false
	}
	pair := func(key string, sum uint32) uint64 { return uint64(slotStringChecksum(key))<<32 | uint64(sum) }
	pairs := make([]uint64, 0, len(decorations))
	for id, v := range decorations {
		d, _ := v.(map[string]any)
		kind, typeOK := d["type"].(string)
		x, xOK := d["x"].(float64)
		z, zOK := d["z"].(float64)
		rotation, rotationOK := d["rotation"].(float32)
		if !typeOK || !xOK || !zOK || !rotationOK || len(d) != 4 {
			return 0, false
		}
		value := slotMapChecksum([]uint64{
			pair("type", slotStringChecksum(kind)),
			pair("x", slotDoubleChecksum(x)),
			pair("z", slotDoubleChecksum(z)),
			pair("rotation", slotNumberChecksum(10, math.Float32bits(rotation))),
		})
		pairs = append(pairs, pair(id, value))
	}
	return slotMapChecksum(pairs), true
}

// Consume each prediction from a local copy. Leftover fields mean the
// client missed a component. Unknown, duplicate and absent fields cannot
// suppress a correction either.
func (p hashedSlotPrediction) matches(actual ItemStack) bool {
	if !p.present {
		return actual.Empty()
	}
	if actual.Empty() || actual.ID != p.id || actual.Count != p.count {
		return false
	}
	if p.hasPatch && len(p.checksums) == 0 && len(p.removed) == 0 {
		return false
	}
	for _, c := range p.checksums {
		sum, ok := actual.takePredictionChecksum(c.kind)
		if !ok || sum != c.value {
			return false
		}
	}
	for _, kind := range p.removed {
		switch {
		case kind == compMaxStackSize && actual.Limits.MaxStackSize < 0:
			actual.Limits.MaxStackSize = 0
		case kind == compMaxDamage && actual.Limits.MaxDamage < 0:
			actual.Limits.MaxDamage = 0
		case kind == compDamage && actual.Limits.DamageRemoved:
			actual.Limits.DamageRemoved = false
		case kind == compRepairCost && actual.RepairCostRemoved:
			actual.RepairCostRemoved = false
		case kind == compWritableBook && actual.BookWritableRemoved:
			actual.BookWritableRemoved = false
		case kind == compInstrument && actual.InstrumentRemoved:
			actual.InstrumentRemoved = false
		case kind == compGlider && actual.Glider == gliderRemoved:
			actual.Glider = 0
		case kind == compEquippable && actual.Equippable == equipmentRemoved:
			actual.Equippable = ""
		case kind == compWeapon && actual.Weapon.Removed:
			actual.Weapon = WeaponPatch{}
		case kind == compUseCooldown && actual.UseCooldown.Removed:
			actual.UseCooldown = UseCooldownPatch{}
		case kind == compSwingAnimation && actual.SwingRemoved:
			actual.SwingRemoved = false
		default:
			return false
		}
	}
	// A component map's checksum is independent of its wire order.
	actual.patchOrder = ""
	return actual == (ItemStack{ID: p.id, Count: p.count})
}

func (it *ItemStack) takePredictionChecksum(kind int32) (uint32, bool) {
	switch kind {
	case compMaxStackSize:
		n := it.Limits.MaxStackSize
		if n <= 0 {
			return 0, false
		}
		it.Limits.MaxStackSize = 0
		return slotIntChecksum(n), true
	case compMaxDamage:
		n := it.Limits.MaxDamage
		if n <= 0 {
			return 0, false
		}
		it.Limits.MaxDamage = 0
		return slotIntChecksum(n), true
	case compDamage:
		n, set := it.Damage, it.addsDamage()
		it.Damage = 0
		it.Limits.ZeroDamage = false
		return slotIntChecksum(n), set
	case compUnbreakable:
		set := it.Limits.Unbreakable
		it.Limits.Unbreakable = false
		return slotMapChecksum(nil), set
	case compGlider:
		added := it.Glider == gliderAdded
		it.Glider = 0
		return slotMapChecksum(nil), added
	case compRepairCost:
		n := it.RepairCost
		it.RepairCost = 0
		return slotIntChecksum(n), n != 0
	case compMapColor:
		color, set := it.MapPatch.Color, it.MapPatch.ColorSet
		it.MapPatch.Color, it.MapPatch.ColorSet = 0, false
		return slotIntChecksum(color), set
	case compMapDecorations:
		encoded := it.MapPatch.Decorations
		it.MapPatch.Decorations = ""
		return slotDecorationChecksum(encoded)
	case compItemName:
		name := it.MapPatch.Translation
		it.MapPatch.Translation = ""
		if name == "" {
			return 0, false
		}
		return slotMapChecksum([]uint64{uint64(slotStringChecksum("translate"))<<32 | uint64(slotStringChecksum(name))}), true
	case compMapID:
		n := it.MapID
		it.MapID = 0
		return slotIntChecksum(n - 1), n != 0
	case compDyedColor:
		n, set := it.DyedColor, it.hasDyedColor()
		it.DyedColor, it.DyedColorZero = 0, false
		return slotIntChecksum(n), set
	case compOminousBottleAmplifier:
		n, set := it.BottleAmp, it.BottleAmpSet
		it.BottleAmp, it.BottleAmpSet = 0, false
		return slotIntChecksum(n), set
	case compWeapon:
		w := it.Weapon
		if !w.Set {
			return 0, false
		}
		var pairs []uint64
		if w.Damage != 1 {
			pairs = append(pairs, uint64(slotStringChecksum("item_damage_per_attack"))<<32|uint64(slotIntChecksum(w.Damage)))
		}
		if math.Float32bits(w.DisableSeconds) != 0 {
			pairs = append(pairs, uint64(slotStringChecksum("disable_blocking_for_seconds"))<<32|uint64(slotNumberChecksum(10, math.Float32bits(w.DisableSeconds))))
		}
		it.Weapon = WeaponPatch{}
		return slotMapChecksum(pairs), true
	case compUseCooldown:
		p := it.UseCooldown
		if p.Seconds <= 0 {
			return 0, false
		}
		pairs := []uint64{uint64(slotStringChecksum("seconds"))<<32 | uint64(slotNumberChecksum(10, math.Float32bits(p.Seconds)))}
		if p.Group != "" {
			pairs = append(pairs, uint64(slotStringChecksum("cooldown_group"))<<32|uint64(slotStringChecksum(p.Group)))
		}
		it.UseCooldown = UseCooldownPatch{}
		return slotMapChecksum(pairs), true
	case compPotionDurationScale:
		n, set := it.PotionScale, it.PotionScaleSet
		it.PotionScale, it.PotionScaleSet = 0, false
		return slotNumberChecksum(10, math.Float32bits(n)), set
	case compDye:
		n := it.Dye
		if n <= 0 || int(n) > len(loomDyeNames) {
			return 0, false
		}
		it.Dye = 0
		return slotStringChecksum(loomDyeNames[n-1]), true
	case compCustomName:
		if it.NameComp {
			if it.Name != emptyStoredComponent {
				return 0, false
			}
			it.Name, it.NameComp = "", false
			return slotStringChecksum(""), true
		}
		return takeSlotString(&it.Name)
	case compInstrument:
		if it.Instrument == "" {
			return 0, false
		}
		name := it.Instrument
		it.Instrument = ""
		return slotStringChecksum("minecraft:" + name), true
	case compNoteBlockSound:
		return takeSlotString(&it.NoteBlockSound)
	case compAxolotlVariant:
		return takeSlotString(&it.AxolotlVariant)
	case compSalmonSize:
		return takeSlotString(&it.SalmonSize)
	case compTropicalPattern:
		return takeSlotString(&it.TropicalPattern)
	case compTropicalBaseColor:
		return takeSlotString(&it.TropicalBaseColor)
	case compTropicalPatternColor:
		return takeSlotString(&it.TropicalPatternColor)
	case compEnchantments, compStoredEnch:
		field := &it.Ench
		if kind == compStoredEnch {
			field = &it.StoredEnch
		}
		value := *field
		*field = ""
		return slotEnchantmentChecksum(value)
	}
	return 0, false
}

func takeSlotString(field *string) (uint32, bool) {
	value := *field
	*field = ""
	return slotStringChecksum(value), value != ""
}
