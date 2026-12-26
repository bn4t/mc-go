package server

import (
	"fmt"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

// readCanonicalSlot converts only the fields represented by ItemStack. The
// preceding shape projector has already bounded all data. Unsupported semantic
// payloads reject instead of silently losing custom data during creative ingress.
func readCanonicalSlot(r *protocol.PacketReader, depth int) (ItemStack, error) {
	count, err := slotWireCount(r, 1<<31-1)
	if err != nil || count == 0 {
		return ItemStack{}, err
	}
	id, err := r.VarInt()
	if err != nil {
		return ItemStack{}, err
	}
	// The projector has already checked the nonempty count limit.
	// A positive count with air still carries a complete patch and clears
	// the target, even when the original count exceeds the byte range.
	if id == 0 {
		count = 0
	} else if count > 127 {
		return ItemStack{}, fmt.Errorf("slot: count %d exceeds 127", count)
	}
	return readCanonicalStackTail(r, ItemStack{ID: id, Count: count}, depth, false)
}
func readCanonicalStackTail(r *protocol.PacketReader, it ItemStack, depth int, containerTemplate bool) (ItemStack, error) {
	if depth > 16 {
		return ItemStack{}, fmt.Errorf("slot: semantic nesting exceeded")
	}
	added, err := slotWireCount(r, 256)
	if err != nil {
		return ItemStack{}, err
	}
	removed, err := slotWireCount(r, 256)
	if err != nil {
		return ItemStack{}, err
	}
	var itemName, tooltip, rarity bool
	var order []byte
	for i := int32(0); i < added; i++ {
		typ, err := r.VarInt()
		if err != nil {
			return ItemStack{}, err
		}
		if (added+removed > 1 || typ == compGlider || typ == compWeapon || typ == compEquippable || typ == compMaxDamage || typ == compRepairCost) && typ >= 0 && typ <= 255 {
			order = append(order, byte(typ))
		}
		switch typ {
		case compInstrument:
			id, err := r.VarInt()
			if err != nil || id <= 0 {
				return ItemStack{}, fmt.Errorf("slot: inline instrument unsupported")
			}
			name := strings.TrimPrefix(registryEntryName("minecraft:instrument", id-1), "minecraft:")
			if _, ok := instrumentIDs[name]; !ok {
				return ItemStack{}, fmt.Errorf("slot: unmodeled instrument %q", name)
			}
			it.Instrument = name
		case compPotDeco:
			n, err := slotWireCount(r, 4)
			if err != nil || n != 4 {
				return ItemStack{}, fmt.Errorf("slot: partial pot decorations are outside the current four-side model")
			}
			parts := make([]string, 0, 4)
			for range 4 {
				id, err := r.VarInt()
				if err != nil {
					return ItemStack{}, err
				}
				name, ok := itemNameOf(id)
				if !ok {
					return ItemStack{}, fmt.Errorf("slot: unknown pot decoration")
				}
				parts = append(parts, name)
			}
			it.PotDeco = strings.Join(parts, ",")
		case compPotionDurationScale:
			if err := readPotionScale(r, &it); err != nil {
				return ItemStack{}, err
			}
		case compPotionContents:
			if err := readPotionContents(r, &it); err != nil {
				return ItemStack{}, err
			}
		case compBees:
			n, err := slotWireCount(r, 1024)
			if err != nil {
				return ItemStack{}, err
			}
			beeID, _ := EntityTypeID("bee")
			for j := int32(0); j < n; j++ {
				holder, err := r.VarInt()
				if err != nil || holder != beeID {
					return ItemStack{}, fmt.Errorf("slot: hive occupant type unmodeled")
				}
				value, err := (&slotProjector{}).readNBT(r, false, 0)
				if err != nil {
					return ItemStack{}, err
				}
				compound, ok := value.(map[string]any)
				if !ok || len(compound) != 0 {
					return ItemStack{}, fmt.Errorf("slot: custom hive entity data unmodeled")
				}
				ticks, err := r.VarInt()
				if err != nil {
					return ItemStack{}, err
				}
				minimum, err := r.VarInt()
				if err != nil {
					return ItemStack{}, err
				}
				if ticks != 0 || minimum != 600 {
					return ItemStack{}, fmt.Errorf("slot: custom hive timers unmodeled")
				}
			}
			it.Bees = n
		case compBundleContents:
			var err error
			it.Bundle, err = readBundleContents(r, depth)
			if err != nil {
				return ItemStack{}, err
			}
		case compContainer:
			n, err := slotWireCount(r, itemContainerSize)
			if err != nil {
				return ItemStack{}, err
			}
			it.Contents, it.ExtraContents = new([shulkerSlots]ItemStack), nil
			for j := int32(0); j < n; j++ {
				present, err := slotBool(r)
				if err != nil {
					return ItemStack{}, err
				}
				if !present {
					continue
				}
				id, err := r.VarInt()
				if err != nil {
					return ItemStack{}, err
				}
				count, err := slotWireCount(r, 127)
				if err != nil || count == 0 {
					return ItemStack{}, fmt.Errorf("slot: invalid contained count")
				}
				inner, err := readCanonicalStackTail(r, ItemStack{ID: id, Count: count}, depth+1, true)
				if err != nil {
					return ItemStack{}, err
				}
				it.putContained(int(j), inner)
			}
			it.rememberContainerWidth(n)
		case compBannerPatterns:
			n, err := slotWireCount(r, 1024)
			if err != nil {
				return ItemStack{}, err
			}
			parts := make([]string, 0, n)
			for j := int32(0); j < n; j++ {
				holder, err := r.VarInt()
				if err != nil || holder <= 0 {
					return ItemStack{}, fmt.Errorf("slot: inline banner pattern unmodeled")
				}
				name := strings.TrimPrefix(registryEntryName("minecraft:banner_pattern", holder-1), "minecraft:")
				if name == "" {
					return ItemStack{}, fmt.Errorf("slot: unknown banner pattern")
				}
				color, err := slotWireCount(r, 15)
				if err != nil {
					return ItemStack{}, err
				}
				parts = append(parts, name+":"+loomDyeNames[color])
			}
			it.BannerPatterns = strings.Join(parts, ",")
		case compTooltipDisplay:
			hidden, err := slotBool(r)
			if err != nil || hidden {
				return ItemStack{}, fmt.Errorf("slot: custom tooltip visibility unmodeled")
			}
			n, err := slotWireCount(r, 256)
			if err != nil || n != 1 {
				return ItemStack{}, fmt.Errorf("slot: custom tooltip hidden set unmodeled")
			}
			typ, err := r.VarInt()
			if err != nil || typ != compBannerPatterns {
				return ItemStack{}, fmt.Errorf("slot: custom tooltip component unmodeled")
			}
			tooltip = true
		case compItemName:
			value, err := (&slotProjector{}).readNBT(r, false, 0)
			if err != nil {
				return ItemStack{}, err
			}
			if name, ok := mapTranslation(value); ok {
				it.MapPatch.Translation = name
				break
			}
			compound, ok := value.(map[string]any)
			if !ok || len(compound) != 1 || compound["translate"] != "block.minecraft.ominous_banner" {
				return ItemStack{}, fmt.Errorf("slot: custom item_name unmodeled")
			}
			itemName = true
		case compRarity:
			value, err := r.VarInt()
			if err != nil || value != rarityUncommon {
				return ItemStack{}, fmt.Errorf("slot: custom rarity unmodeled")
			}
			rarity = true
		case compWritableBook, compWrittenBook:
			value, err := readCanonicalBook(r, typ == compWrittenBook)
			if err != nil {
				return ItemStack{}, err
			}
			if typ == compWrittenBook {
				it.BookWritten = componentSNBT(value)
			} else {
				it.BookWritable = componentSNBT(value)
			}
		case compBaseColor:
			value, err := slotWireCount(r, 15)
			if err != nil {
				return ItemStack{}, err
			}
			it.BaseColor = value + 1
		case compOminousBottleAmplifier:
			value, err := slotWireCount(r, 4)
			if err != nil {
				return ItemStack{}, err
			}
			it.BottleAmpSet = true
			it.BottleAmp = value
		case compMapDecorations:
			value, err := (&slotProjector{}).readNBT(r, false, 0)
			if err != nil {
				return ItemStack{}, err
			}
			data, ok := mapDecorations(value)
			if !ok {
				return ItemStack{}, fmt.Errorf("slot: invalid map decorations")
			}
			it.MapPatch.Decorations = data
		case compMapColor:
			value, err := r.Int()
			if err != nil {
				return ItemStack{}, err
			}
			it.MapPatch.Color, it.MapPatch.ColorSet = value, true
		case compMapID:
			value, err := r.VarInt()
			if err != nil || value < 0 || value == 1<<31-1 {
				return ItemStack{}, fmt.Errorf("slot: invalid map ID")
			}
			it.MapID = value + 1
		case compMapPost:
			value, err := slotWireCount(r, 1)
			if err != nil {
				return ItemStack{}, err
			}
			it.MapPost = value + 1
		case compDye:
			value, err := slotWireCount(r, 15)
			if err != nil {
				return ItemStack{}, err
			}
			it.Dye = value + 1
		case compDyedColor:
			value, err := r.Int()
			if err != nil {
				return ItemStack{}, err
			}
			it.DyedColor = value
			it.DyedColorZero = value == 0
		default:
			if err := readSlotComponent(r, &it, typ); err != nil {
				return ItemStack{}, err
			}
		}
	}
	for i := int32(0); i < removed; i++ {
		typ, err := r.VarInt()
		if err != nil {
			return ItemStack{}, err
		}
		if added+removed > 1 && typ >= 0 && typ <= 255 {
			order = append(order, byte(typ))
		}
		switch typ {
		case compMaxStackSize:
			it.Limits.MaxStackSize = -1
		case compMaxDamage:
			it.Limits.MaxDamage = -1
		case compDamage:
			it.Damage = 0
			it.Limits.ZeroDamage = false
			it.Limits.DamageRemoved = true
		case compUnbreakable:
			it.Limits.Unbreakable = false
		case compContainer:
			it.ContainerRemoved = true
		case compRepairCost:
			it.RepairCostRemoved = true
		case compCustomData:
			it.CustomData = ""
		case compWritableBook:
			it.BookWritableRemoved = true
		case compInstrument:
			it.InstrumentRemoved = true
		case compGlider:
			it.Glider = gliderRemoved
		case compEquippable:
			it.Equippable = equipmentRemoved
		case compWeapon:
			it.Weapon = WeaponPatch{Removed: true}
		case compUseCooldown:
			it.UseCooldown = UseCooldownPatch{Removed: true}
		case compSwingAnimation:
			it.SwingRemoved = true
		default:
			return ItemStack{}, fmt.Errorf("slot: removal of component%d is unmodeled", typ)
		}
	}
	if itemName || tooltip || rarity {
		if !itemName || !tooltip || !rarity {
			return ItemStack{}, fmt.Errorf("slot: incomplete ominous banner model")
		}
		want := make([]string, 0, len(ominousBannerLayers))
		for _, layer := range ominousBannerLayers {
			pattern := strings.TrimPrefix(registryEntryName("minecraft:banner_pattern", layer.pattern), "minecraft:")
			want = append(want, pattern+":"+loomDyeNames[layer.color])
		}
		if it.BannerPatterns != strings.Join(want, ",") {
			return ItemStack{}, fmt.Errorf("slot: custom ominous banner patterns unmodeled")
		}
		it.Ominous = true
		it.BannerPatterns = ""
	}
	if !containerTemplate {
		it.normalizeContainer()
	}
	it.normalizeWritableBook()
	it.normalizeSwingAnimation()
	it.normalizeLimits()
	it.normalizeWeapon()
	it.normalizeUseCooldown()
	it.normalizeEquippable()
	it.normalizeGlider()
	it.normalizeMapDecorations()
	it.rememberPatchOrder(string(order))
	return it, nil
}
func readCanonicalBook(r *protocol.PacketReader, written bool) (map[string]any, error) {
	filterText := func() (map[string]any, error) {
		raw, err := r.String()
		if err != nil {
			return nil, err
		}
		out := map[string]any{"raw": raw}
		filtered, err := slotBool(r)
		if err != nil {
			return nil, err
		}
		if filtered {
			value, err := r.String()
			if err != nil {
				return nil, err
			}
			out["filtered"] = value
		}
		return out, nil
	}
	out := map[string]any{}
	if written {
		title, err := filterText()
		if err != nil {
			return nil, err
		}
		author, err := r.String()
		if err != nil {
			return nil, err
		}
		generation, err := r.VarInt()
		if err != nil {
			return nil, err
		}
		out["title"], out["author"], out["generation"] = title, author, generation
	}
	n, err := slotWireCount(r, 100)
	if err != nil {
		return nil, err
	}
	pages := nbt.List{Elem: nbt.TagCompound}
	for i := int32(0); i < n; i++ {
		var page map[string]any
		if written {
			raw, err := nbt.ReadUnnamed(slotNBTReader{r})
			if err != nil {
				return nil, err
			}
			page = map[string]any{"raw": raw}
			filtered, err := slotBool(r)
			if err != nil {
				return nil, err
			}
			if filtered {
				value, err := nbt.ReadUnnamed(slotNBTReader{r})
				if err != nil {
					return nil, err
				}
				page["filtered"] = value
			}
		} else {
			page, err = filterText()
			if err != nil {
				return nil, err
			}
		}
		pages.Items = append(pages.Items, page)
	}
	out["pages"] = pages
	if written {
		resolved, err := slotBool(r)
		if err != nil {
			return nil, err
		}
		value := int8(0)
		if resolved {
			value = 1
		}
		out["resolved"] = value
	}
	return out, nil
}
