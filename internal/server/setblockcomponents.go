package server

import (
	"strings"

	"mc-go/internal/nbt"
)

// modeledItemComponents reuses the modeled component decoder used by item
// commands. Unknown component models retain the loader's existing fallback;
// they do not prevent an independently modeled component from being restored.
func modeledItemComponents(base ItemStack, components map[string]any) ItemStack {
	item := decodeItemComponents(base, components, false)
	item.normalizeStorageComponents()
	return item
}

func decodeItemComponents(base ItemStack, components map[string]any, templatesLoaded bool) ItemStack {
	keys := nbt.OrderedKeys(components)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		// Native loading already decoded the nested templates. Repeating
		// that work through SNBT at every parent is costly for deep lists.
		if templatesLoaded && (key == containerComponent || key == bundleComponent) {
			continue
		}
		if strings.TrimPrefix(key, "minecraft:") == "custom_data" {
			var compound map[string]any
			switch tag := components[key].(type) {
			case map[string]any:
				compound = tag
			case string:
				compound, _ = itemCustomDataValue(&snbtTag{kind: snbtString, str: tag}, false)
			}
			if compound != nil {
				if data, err := newItemCustomData(compound); err == nil {
					base.CustomData = data
				}
			}
			continue
		}
		part := key
		if !strings.HasPrefix(key, "!") {
			part += "=" + componentSNBT(components[key])
		}
		if _, _, ok := parseItemPatch(part, 0); ok {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return base
	}
	patch, _, ok := parseItemPatch(strings.Join(parts, ","), 0)
	if !ok {
		return base
	}
	patch.ID, patch.Count = base.ID, base.Count
	patch.CustomData = base.CustomData
	patch.normalizeWritableBook()
	patch.normalizeSwingAnimation()
	patch.normalizeLimits()
	patch.normalizeWeapon()
	patch.normalizeUseCooldown()
	patch.normalizeEquippable()
	patch.normalizeGlider()
	patch.normalizeMapDecorations()
	patch.rememberComponentKeys(keys)
	return patch
}
