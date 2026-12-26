package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Bundle facts measured from 26.2 BundleContents, its Mutable view and
// BundleItem using Temurin25 javap. List order is newest-first; selecting an
// already-selected or invalid index clears selection. Selection itself is
// deliberately absent from the list-only wire/save component.
const compBundleContents = 50

func isBundle(it ItemStack) bool {
	name, ok := world.ItemName(it.ID)
	return !it.Empty() && ok && (name == "bundle" || strings.HasSuffix(name, "_bundle"))
}

// Keep nested arrays inline. Repeatedly quoting a JSON string for
// each outer bundle doubles the escapes at every level. The string
// form remains readable for older snapshots.
type bundleEntry struct {
	ItemStack
	Nested json.RawMessage `json:"bundle,omitempty"`
}

func bundleItems(it ItemStack) []ItemStack {
	if it.Bundle == "" || len(it.Bundle) > 1<<20 {
		return nil
	}
	var entries []bundleEntry
	if json.Unmarshal([]byte(it.Bundle), &entries) != nil || entries == nil || len(entries) > 1024 {
		return nil
	}
	out := make([]ItemStack, len(entries))
	for i, entry := range entries {
		out[i] = entry.ItemStack
		if len(entry.Nested) == 0 {
			continue
		}
		switch entry.Nested[0] {
		case '[':
			out[i].Bundle = string(entry.Nested)
		case '"':
			if json.Unmarshal(entry.Nested, &out[i].Bundle) != nil {
				return nil
			}
		default:
			return nil
		}
	}
	return out
}

const bundleComponent = "minecraft:bundle_contents"

// A bundle entry is an item template. Keep empty patches inside another
// template until the item becomes a live stack.
func (it *ItemStack) normalizeBundle() {
	if it.Bundle != "" {
		it.BundleRemoved = false
		if it.Bundle == "[]" && defaultItemComponent(it.ID, bundleComponent) {
			it.Bundle = ""
			it.bundleWire = ""
		}
	} else if it.BundleRemoved && !defaultItemComponent(it.ID, bundleComponent) {
		it.BundleRemoved = false
	}
}

func (it *ItemStack) setBundleTemplates(items []ItemStack) {
	it.BundleRemoved = false
	it.bundleWire = ""
	if len(items) == 0 {
		it.Bundle = "[]"
		it.BundleSelected = 0
		return
	}
	entries := make([]bundleEntry, len(items))
	for i, item := range items {
		entries[i] = bundleEntry{ItemStack: item, Nested: json.RawMessage(item.Bundle)}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		// Keep invalid input visible to slot validation.
		raw, _ = json.Marshal(items)
	}
	it.Bundle = string(raw)
	// JSON is also the comparable contents snapshot. Preserve only the
	// exceptional packet order, separately from that value and save data.
	for _, child := range items {
		if child.patchOrder == "" && child.customWire == "" && child.stateWire == "" && child.beeWire == "" && child.bundleWire == "" && child.Contents == nil && child.ExtraContents == nil {
			continue
		}
		var ordered, canonical protocol.Buffer
		writeBundleTemplates(&ordered, items)
		writeBundleTemplates(&canonical, bundleItems(*it))
		if !bytes.Equal(ordered.Bytes(), canonical.Bytes()) {
			it.bundleWire = string(ordered.Bytes())
		}
		break
	}
}

func bundleSetItems(it *ItemStack, items []ItemStack) {
	it.setBundleTemplates(items)
	it.normalizeBundle()
	if it.Bundle == "" && it.patchOrder != "" {
		it.rememberPatchOrder(strings.ReplaceAll(it.patchOrder, string(rune(compBundleContents)), ""))
	}
}

// Editing realizes every direct template, even when only the
// selection changes. A nested bundle keeps its own templates.
func bundleItemsForEdit(it ItemStack) []ItemStack {
	items := orderedBundleItems(it)
	for i := range items {
		items[i].normalizeStorageComponents()
	}
	return items
}

func orderedBundleItems(it ItemStack) []ItemStack {
	if it.bundleWire != "" {
		r := protocol.NewPacketReader([]byte(it.bundleWire))
		if items, err := readBundleTemplates(r, 0); err == nil && r.Remaining() == 0 {
			return items
		}
	}
	return bundleItems(it)
}

func (it *ItemStack) normalizeStorageComponents() {
	it.normalizeContainer()
	it.normalizePotSides()
	it.normalizeBees()
	it.normalizeBlockState()
	it.normalizeBundle()
}

func bundleToggle(it *ItemStack, index int32) {
	if it.Bundle == "" {
		return
	}
	items := bundleItemsForEdit(*it)
	bundleSetItems(it, items)
	if index < 0 || int(index) >= len(items) || it.BundleSelected == index+1 {
		it.BundleSelected = 0
	} else {
		it.BundleSelected = index + 1
	}
}

func bundleRemove(it *ItemStack) ItemStack {
	items := bundleItemsForEdit(*it)
	if len(items) == 0 {
		return ItemStack{}
	}
	index := int(it.BundleSelected) - 1
	if index < 0 || index >= len(items) {
		index = 0
	}
	out := items[index]
	items = append(items[:index], items[index+1:]...)
	bundleSetItems(it, items)
	it.BundleSelected = 0
	return out
}

// Bundle items handle menu clicks only while their contents component
// is present. Other items can carry the same component and weight.
func (it ItemStack) canEditBundle() bool {
	return isBundle(it) && !it.BundleRemoved
}

func bundleWeight(it ItemStack, depth int) *big.Rat {
	if depth > maxItemTemplateDepth {
		return big.NewRat(1<<30, 1)
	}
	if it.Bundle != "" || it.canEditBundle() {
		weight := big.NewRat(1, 16)
		for _, child := range bundleItems(it) {
			weight.Add(weight, new(big.Rat).Mul(bundleWeight(child, depth+1), big.NewRat(int64(child.Count), 1)))
		}
		return weight
	}
	if it.Bees > 0 {
		return big.NewRat(1, 1)
	}
	return big.NewRat(1, int64(it.stackLimit()))
}

func bundleInsert(bundle *ItemStack, source *ItemStack) int32 {
	if source.Empty() {
		return 0
	}
	name, _ := world.ItemName(source.ID)
	if name == "shulker_box" || strings.HasSuffix(name, "_shulker_box") {
		return 0
	}
	items := bundleItemsForEdit(*bundle)
	remaining := big.NewRat(1, 1)
	for _, child := range items {
		remaining.Sub(remaining, new(big.Rat).Mul(bundleWeight(child, 0), big.NewRat(int64(child.Count), 1)))
	}
	weight := bundleWeight(*source, 0)
	if remaining.Sign() <= 0 || weight.Sign() <= 0 {
		return 0
	}
	quotient := new(big.Rat).Quo(remaining, weight)
	capacity := new(big.Int).Quo(quotient.Num(), quotient.Denom())
	n := source.Count
	if capacity.IsInt64() && capacity.Int64() < int64(n) {
		n = int32(capacity.Int64())
	}
	if n <= 0 {
		return 0
	}
	inserted := source.withCount(n)
	for i, it := range items {
		if inserted.stackLimit() > 1 && inserted.Stackable(it) {
			// Keep the existing entry's component and NBT field order.
			inserted = it.withCount(n + it.Count)
			items = append(items[:i], items[i+1:]...)
			break
		}
	}
	items = append([]ItemStack{inserted}, items...)
	bundleSetItems(bundle, items)
	source.Count -= n
	if source.Count <= 0 {
		*source = ItemStack{}
	}
	return n
}

func writeBundleContents(b *protocol.Buffer, it ItemStack) {
	if it.bundleWire != "" {
		b.Raw([]byte(it.bundleWire))
		return
	}
	writeBundleTemplates(b, bundleItems(it))
}

func writeBundleTemplates(b *protocol.Buffer, items []ItemStack) {
	b.VarInt(int32(len(items)))
	for _, child := range items {
		b.VarInt(child.ID)
		b.VarInt(child.Count)
		writeSlotPatch(b, child)
	}
}

func readBundleContents(r *protocol.PacketReader, it *ItemStack, depth int) error {
	items, err := readBundleTemplates(r, depth)
	if err == nil {
		it.setBundleTemplates(items)
	}
	return err
}

func readBundleTemplates(r *protocol.PacketReader, depth int) ([]ItemStack, error) {
	n, err := slotWireCount(r, 1024)
	if err != nil {
		return nil, err
	}
	items := make([]ItemStack, 0, n)
	for range n {
		id, err := r.VarInt()
		if err != nil {
			return nil, err
		}
		count, err := slotWireCount(r, 127)
		if err != nil || count == 0 {
			return nil, fmt.Errorf("bundle: invalid item count")
		}
		child, err := readCanonicalStackTail(r, ItemStack{ID: id, Count: count}, depth+1, true)
		if err != nil {
			return nil, err
		}
		items = append(items, child)
	}
	return items, nil
}

func bundleContentsNBT(it ItemStack) nbt.List {
	var out nbt.List
	for _, child := range bundleItems(it) {
		out.Elem = nbt.TagCompound
		out.Items = append(out.Items, itemNBTInner(child))
	}
	return out
}

func (it ItemStack) addBundleComponent(comps map[string]any) {
	if it.BundleRemoved {
		comps["!"+bundleComponent] = map[string]any{}
	} else if it.Bundle != "" {
		comps[bundleComponent] = bundleContentsNBT(it)
	}
}

func (it *ItemStack) loadBundleTemplates(v any) {
	list, ok := v.(nbt.List)
	if !ok || len(list.Items) > 1024 {
		return
	}
	items := make([]ItemStack, 0, len(list.Items))
	for _, v := range list.Items {
		var m map[string]any
		switch t := v.(type) {
		case map[string]any:
			m = t
		case string:
			m = map[string]any{"id": t}
		default:
			return
		}
		child := itemTemplateFromNBT(m)
		if child.Empty() || child.Count > 99 {
			return
		}
		items = append(items, child)
	}
	it.setBundleTemplates(items)
}
