package server

import (
	"math"
	"slices"

	"mc-go/internal/protocol"
)

const (
	swingWhack         int32 = 1
	swingStab          int32 = 2
	defaultSwingTicks  int32 = 6
	compSwingAnimation       = 40
)

var swingAnimationNames = [...]string{"none", "whack", "stab"}

func (it ItemStack) defaultSwingAnimation() (int32, int32) {
	name, _ := itemNameOf(it.ID)
	switch name {
	case "wooden_spear":
		return swingStab, 13
	case "stone_spear":
		return swingStab, 15
	case "copper_spear":
		return swingStab, 17
	case "iron_spear", "golden_spear":
		return swingStab, 19
	case "diamond_spear":
		return swingStab, 21
	case "netherite_spear":
		return swingStab, 23
	}
	return swingWhack, defaultSwingTicks
}

func (it ItemStack) swingAnimationTicks() int32 {
	if it.SwingRemoved {
		return defaultSwingTicks
	}
	if it.SwingSet {
		return it.SwingDuration
	}
	_, duration := it.defaultSwingAnimation()
	return duration
}

func (it *ItemStack) normalizeSwingAnimation() {
	if it.SwingSet {
		kind, ticks := it.defaultSwingAnimation()
		if it.SwingType == kind && it.SwingDuration == ticks {
			it.SwingType, it.SwingDuration, it.SwingSet = 0, 0, false
		}
	}
}

func (it *ItemStack) setSwingAnimation(value any) bool {
	compound, ok := value.(map[string]any)
	if !ok {
		return false
	}
	kind, ticks := swingWhack, defaultSwingTicks
	if rawType, exists := compound["type"]; exists {
		name, _ := rawType.(string)
		index := slices.Index(swingAnimationNames[:], name)
		if index < 0 {
			return false
		}
		kind = int32(index)
	}
	if rawTicks, exists := compound["duration"]; exists {
		n, ok := nbtNumber(rawTicks)
		if !ok || n <= 0 || n > math.MaxInt32 {
			return false
		}
		ticks = int32(n)
	}
	it.SwingType, it.SwingDuration, it.SwingSet, it.SwingRemoved = kind, ticks, true, false
	return true
}

func readItemSwingAnimation(r *protocol.PacketReader) (kind, duration int32, err error) {
	kind, err = r.VarInt()
	if err != nil {
		return 0, 0, err
	}
	if kind < 0 || kind >= int32(len(swingAnimationNames)) {
		kind = 0 // the native enum codec falls back to NONE
	}
	duration, err = r.VarInt()
	return kind, duration, err
}
