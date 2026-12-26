package server

import (
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// The item template codec bounds count first. Its effective stack
// limit is checked separately after decoding the component patch.
func parseContainerItem(s *Server, tag *snbtTag) (ItemStack, string) {
	var child ItemStack
	var fields map[string]any
	var name string
	switch value := snbtToValue(tag).(type) {
	case string:
		name = value
	case map[string]any:
		fields = value
		name, _ = value["id"].(string)
	}
	id, known := world.ItemID(strings.TrimPrefix(name, "minecraft:"))
	if !known {
		return child, "Failed to get element " + componentResourceID(name)
	}
	if id == 0 {
		return child, "Failed to parse either. First: Item must not be minecraft:air; Second: Not a string"
	}
	count := int32(1)
	if v, ok := fields["count"]; ok {
		var valid bool
		count, valid = nbtCodecInt(v)
		if !valid {
			return child, "Not a number"
		}
		if count < 1 || count > 99 {
			return child, "Value must be within range [1;99]: " + strconv.Itoa(int(count))
		}
	}
	if components, ok := fields["components"].(map[string]any); ok {
		parts := make([]string, 0, len(components))
		for _, key := range nbt.OrderedKeys(components) {
			part := key
			if !strings.HasPrefix(key, "!") {
				part += "=" + componentSNBT(components[key])
			}
			parts = append(parts, part)
		}
		patch, _, valid := parseItemPatchValues(s, strings.Join(parts, ","), 0, tag.vals["components"].vals)
		if !valid {
			return child, "Invalid item components"
		}
		child = patch
	}
	child.ID, child.Count = id, count
	child.normalizeLimits()
	return child, ""
}

// Item container components span 256 slots. The first 27 are also used
// directly by placed storage blocks. Keep only occupied higher slots so
// one item at index 255 does not allocate 229 more full item stacks.
const itemContainerSize = 256
const containerComponent = "minecraft:container"

// No patch and removing a component are distinct on container items.
// On other items, adding even an empty list changes the stack.
func (it *ItemStack) normalizeContainer() {
	if it.Contents == nil && !it.ContainerRemoved {
		return
	}
	implicit := defaultItemComponent(it.ID, containerComponent)
	if it.Contents != nil {
		it.ContainerRemoved = false
		if implicit && it.containedLength() == 0 {
			it.Contents = nil
		}
	} else if !implicit {
		it.ContainerRemoved = false
	}
}

type extraItemSlots map[uint8]ItemStack

func (it *ItemStack) putContained(slot int, child ItemStack) {
	if slot < 0 || slot >= itemContainerSize {
		return
	}
	it.ContainerRemoved = false
	if it.Contents == nil {
		it.Contents = new([shulkerSlots]ItemStack)
	}
	if slot < shulkerSlots {
		it.Contents[slot] = child
		return
	}
	if child.Empty() {
		if it.ExtraContents != nil {
			delete(*it.ExtraContents, uint8(slot))
			if len(*it.ExtraContents) == 0 {
				it.ExtraContents = nil
			}
		}
		return
	}
	if it.ExtraContents == nil {
		it.ExtraContents = &extraItemSlots{}
	}
	(*it.ExtraContents)[uint8(slot)] = child
}

func (it *ItemStack) containedAt(slot int) ItemStack {
	if slot < 0 || slot >= itemContainerSize {
		return ItemStack{}
	}
	if slot < shulkerSlots {
		if it.Contents == nil {
			return ItemStack{}
		}
		return it.Contents[slot]
	}
	if it.ExtraContents == nil {
		return ItemStack{}
	}
	return (*it.ExtraContents)[uint8(slot)]
}

// The slot protocol can include trailing empty positions. Only keep a
// length when it cannot be recovered from the occupied positions alone.
// Native item tags have no way to express those trailing positions.
func (it *ItemStack) rememberContainerWidth(n int32) {
	it.ContainerWidth = 0
	if int(n) > it.occupiedLength() {
		it.ContainerWidth = uint16(n)
	}
}

func (it *ItemStack) containedLength() int {
	return max(int(it.ContainerWidth), it.occupiedLength())
}

func (it *ItemStack) occupiedLength() int {
	if it.ExtraContents != nil {
		n := 0
		for i := range *it.ExtraContents {
			n = max(n, int(i)+1)
		}
		if n > shulkerSlots {
			return n
		}
	}
	if it.Contents == nil {
		return 0
	}
	for i := len(it.Contents) - 1; i >= 0; i-- {
		if !it.Contents[i].Empty() {
			return i + 1
		}
	}
	return 0
}
