package server

import (
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// A malformed template points to the component value. A valid list
// containing an oversized stack fails the later stack validation and
// has no command cursor. List decode errors appear last entry first.
func parseBundleTemplates(s *Server, tag *snbtTag) (items []ItemStack, malformed, invalid string) {
	if tag.kind != snbtList {
		return nil, "Not a list: " + snbtCompact(snbtToValue(tag)), ""
	}
	var problems []string
	for _, entry := range tag.items {
		child, problem := parseContainerItem(s, entry)
		if problem != "" {
			if strings.HasPrefix(problem, "Failed to get element ") || entry.kind == snbtString {
				problem = bundleItemIDError(entry)
			}
			problems = append(problems, problem)
			continue
		}
		if limit := child.stackLimit(); child.Count > limit && invalid == "" {
			invalid = "Item stack with count of " + strconv.Itoa(int(child.Count)) + " was larger than maximum: " + strconv.Itoa(int(limit))
		}
		items = append(items, child)
	}
	slices.Reverse(problems)
	return items, strings.Join(problems, "; "), invalid
}

// The bundle codec tries a compound and a bare name and reports both
// causes if neither form yields an item.
func bundleItemIDError(tag *snbtTag) string {
	itemProblem := func(v *snbtTag) string {
		if v.kind != snbtString {
			return "Not a string"
		}
		if reason := componentIdentifierFailure(v.str); reason != "" {
			return reason
		}
		name := componentResourceID(v.str)
		if name == "minecraft:air" {
			return "Item must not be minecraft:air"
		}
		return "Unknown registry key in ResourceKey[minecraft:root / minecraft:item]: " + name
	}
	var first string
	switch {
	case tag.kind != snbtCompound:
		first = "Not a map: " + snbtCanon(tag)
	case tag.vals["id"] == nil:
		first = "No key id in MapLike[" + snbtCanon(tag) + "]"
	default:
		first = itemProblem(tag.vals["id"])
	}
	return "Failed to parse either. First: " + first + "; Second: " + itemProblem(tag)
}

// The template codec reports all failed fields in reverse iteration
// order, then prints just those fields as the unconsumed input.
func parseTemplatePatch(s *Server, tag *snbtTag, components map[string]any) (ItemStack, string) {
	keys := nbt.OrderedKeys(components)
	domain := builtinDomain(ProtocolVersion, "minecraft:data_component_type")
	problems := make(map[string]string)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		v := tag.vals[key]
		id := componentResourceID(strings.TrimPrefix(key, "!"))
		if _, ok := domain.byName[id]; !ok {
			if _, valid := reslocID(id); !valid {
				id = "null"
			}
			detail := "No component with type: '" + id + "'"
			problems[key] = detail + "; " + detail
		} else if strings.HasPrefix(key, "!") {
			if v.kind != snbtCompound {
				problems[key] = "Not a map: " + snbtCanon(v)
			} else {
				parts = append(parts, key)
			}
		} else {
			parts = append(parts, key+"="+componentSNBT(components[key]))
		}
	}
	// A valid patch takes a single pass. If decoding fails, drop the
	// offending field before looking for further diagnostics.
	for len(parts) > 0 {
		patch, bad, ok := parseItemPatchValues(s, strings.Join(parts, ","), 0, tag.vals)
		if ok {
			if len(problems) == 0 {
				return patch, ""
			}
			break
		}
		if len(bad.comp.extra) == 0 {
			return ItemStack{}, "Invalid item components"
		}
		cause := bad.comp.extra[0]
		if cause.translate != "arguments.item.component.malformed" || len(cause.with) != 2 {
			return ItemStack{}, "Invalid item components"
		}
		id, _ := cause.with[0].(string)
		message, _ := cause.with[1].(string)
		idx := slices.IndexFunc(parts, func(v string) bool {
			k, _, _ := strings.Cut(v, "=")
			return componentResourceID(k) == id
		})
		if idx < 0 || message == "" {
			return ItemStack{}, "Invalid item components"
		}
		key, _, _ := strings.Cut(parts[idx], "=")
		problems[key] = message
		parts = slices.Delete(parts, idx, idx+1)
	}
	if len(problems) == 0 {
		return ItemStack{}, ""
	}
	var details []string
	missed := map[string]*snbtTag{}
	for _, key := range slices.Backward(keys) {
		if reason, failed := problems[key]; failed {
			details = append(details, reason)
			missed[key] = tag.vals[key]
		}
	}
	return ItemStack{}, strings.Join(details, "; ") + " missed input: " + snbtCanon(&snbtTag{kind: snbtCompound, vals: missed})
}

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
	id, known := world.ItemID(strings.TrimPrefix(componentResourceID(name), "minecraft:"))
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
	if raw, exists := fields["components"]; exists {
		components, ok := raw.(map[string]any)
		tag := tag.vals["components"]
		if !ok {
			return child, "Not a map: " + snbtCanon(tag)
		}
		patch, problem := parseTemplatePatch(s, tag, components)
		if problem != "" {
			return child, problem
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
