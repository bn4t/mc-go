package server

import (
	"strconv"
)

const (
	compMaxStackSize = 1
	compMaxDamage    = 2
	compUnbreakable  = 4
)

// ItemLimits describes changes to the stack and durability components.
// Both limits are positive when present. Zero inherits the item default,
// and -1 removes the component. An ordinary tool has damage zero by
// default, whereas a stick only has damage if the patch supplies it.
type ItemLimits struct {
	MaxStackSize  int32 `json:"max_stack_size,omitempty"`
	MaxDamage     int32 `json:"max_damage,omitempty"`
	ZeroDamage    bool  `json:"zero_damage,omitempty"`
	DamageRemoved bool  `json:"damage_removed,omitempty"`
	Unbreakable   bool  `json:"unbreakable,omitempty"`
}

func (it ItemStack) stackLimit() int32 {
	if n := it.Limits.MaxStackSize; n != 0 {
		return max(1, n)
	}
	return maxStackOfID(it.ID)
}

func (it ItemStack) damageLimit() int32 {
	if n := it.Limits.MaxDamage; n != 0 {
		return max(0, n)
	}
	return MaxDamageOfID(it.ID)
}

func (it ItemStack) addsDamage() bool {
	return it.Damage != 0 || it.Limits.ZeroDamage
}

func (it ItemStack) hasDamage() bool {
	return !it.Limits.DamageRemoved && (it.addsDamage() || MaxDamageOfID(it.ID) > 0)
}

// Durability needs both components. A maximum alone does not opt an
// item into wear, and unbreakable keeps the components without wear.
func (it ItemStack) wearLimit() (int32, bool) {
	n := it.damageLimit()
	return n, n > 0 && !it.Limits.Unbreakable && it.hasDamage()
}

func (it *ItemStack) normalizeLimits() {
	p := &it.Limits
	if *p == (ItemLimits{}) {
		if len(it.patchOrder) == 1 && !it.keepOrderForWear() {
			it.patchOrder = ""
		}
		return
	}
	if p.MaxStackSize == maxStackOfID(it.ID) {
		p.MaxStackSize = 0
	}
	base := MaxDamageOfID(it.ID)
	if p.MaxDamage == base || (p.MaxDamage < 0 && base == 0) {
		p.MaxDamage = 0
	}
	if base == 0 {
		p.DamageRemoved = false
	} else {
		p.ZeroDamage = false
	}
	if it.patchOrder != "" {
		it.rememberPatchOrder(it.patchOrder)
	}
}

func (it *ItemStack) setDamageValue(n int32) {
	it.Damage = max(0, min(n, it.damageLimit()))
	it.Limits.DamageRemoved = false
	it.Limits.ZeroDamage = it.Damage == 0 && MaxDamageOfID(it.ID) == 0
}

func (it ItemStack) addLimitsTo(m map[string]any) {
	p := it.Limits
	if p.MaxStackSize > 0 {
		m["minecraft:max_stack_size"] = p.MaxStackSize
	} else if p.MaxStackSize < 0 {
		m["!minecraft:max_stack_size"] = map[string]any{}
	}
	if p.MaxDamage > 0 {
		m["minecraft:max_damage"] = p.MaxDamage
	} else if p.MaxDamage < 0 {
		m["!minecraft:max_damage"] = map[string]any{}
	}
	if p.DamageRemoved {
		m["!minecraft:damage"] = map[string]any{}
	} else if it.addsDamage() {
		m["minecraft:damage"] = it.Damage
	}
	if p.Unbreakable {
		m["minecraft:unbreakable"] = map[string]any{}
	}
}

func (it *ItemStack) setItemLimit(component string, tag *snbtTag) string {
	if component == "unbreakable" {
		if tag.kind != snbtCompound {
			return "Not a map: " + snbtCanon(tag)
		}
		it.Limits.Unbreakable = true
		return ""
	}
	n, ok := nbtCodecInt(snbtToValue(tag))
	if !ok {
		return "Not a number"
	}
	switch component {
	case "max_stack_size":
		if n < 1 || n > 99 {
			return "Value must be within range [1;99]: " + strconv.FormatInt(int64(n), 10)
		}
		it.Limits.MaxStackSize = n
	case "max_damage":
		if n < 1 {
			return "Value must be positive: " + strconv.FormatInt(int64(n), 10)
		}
		it.Limits.MaxDamage = n
	case "damage":
		if n < 0 {
			return "Value must be non-negative: " + strconv.FormatInt(int64(n), 10)
		}
		it.Damage = n
		it.Limits.ZeroDamage = n == 0
	}
	return ""
}
