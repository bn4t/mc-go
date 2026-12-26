package server

import (
	"bytes"
	"strings"

	"mc-go/internal/protocol"
)

// Commands can interleave additions and removals. Keep the order for
// packet encoding and query formatting, independently of merge identity.
func (it *ItemStack) rememberComponentKeys(keys []string) {
	if len(keys) < 2 && !it.keepOrderForWear() {
		return
	}
	it.rememberPatchOrder(componentKeyOrder(keys))
}

func componentKeyOrder(keys []string) string {
	domain := builtinDomain(ProtocolVersion, "minecraft:data_component_type")
	order := make([]byte, 0, len(keys))
	for _, key := range keys {
		name, _, _ := strings.Cut(key, "=")
		name = strings.TrimPrefix(strings.TrimSpace(name), "!")
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		if id, ok := domain.byName[name]; ok && id >= 0 && id <= 255 {
			order = append(order, byte(id))
		}
	}
	return string(order)
}

// A first hit or flight appends damage after the existing additions.
func (it ItemStack) keepOrderForWear() bool {
	if it.Damage != 0 || it.Limits.DamageRemoved {
		return false
	}
	// Command patches are parsed before we know the base item. Once
	// resolved, only items that can wear need a place for future damage.
	if it.ID != 0 {
		if _, ok := it.wearLimit(); !ok {
			return false
		}
	}
	return it.Glider == gliderAdded || (it.Equippable != "" && it.Equippable != equipmentRemoved) || it.Ench != "" || it.Weapon.Set || it.Limits.MaxDamage > 0 || it.RepairCost > 0
}

func (it *ItemStack) rememberPatchOrder(order string) {
	if it.keepOrderForWear() {
		// Explicit damage zero on a fresh tool equals the default and
		// does not reserve a position for later wear.
		if !it.Limits.ZeroDamage {
			order = strings.ReplaceAll(order, string(rune(compDamage)), "")
		}
		it.patchOrder = order
		return
	}
	it.patchOrder = ""
	if len(order) < 2 {
		return
	}
	// Removals follow additions on the wire but retain their position
	// in a saved component map. Two keys can share a bucket.
	// A shelf or campfire can consume the contents and append them
	// again after the other components. Even an initially canonical
	// order can matter when the inventory moves to the end.
	if it.Limits != (ItemLimits{}) || it.Contents != nil {
		it.patchOrder = order
		return
	}
	var defaultPatch, ordered protocol.Buffer
	writeDefaultSlotPatch(&defaultPatch, *it)
	if reorderSlotPatch(&ordered, defaultPatch.Bytes(), order) && !bytes.Equal(defaultPatch.Bytes(), ordered.Bytes()) {
		it.patchOrder = order
	}
}

func writeSlotPatch(b *protocol.Buffer, it ItemStack) {
	if it.patchOrder == "" {
		writeDefaultSlotPatch(b, it)
		return
	}
	var patch protocol.Buffer
	writeDefaultSlotPatch(&patch, it)
	if !reorderSlotPatch(b, patch.Bytes(), it.patchOrder) {
		b.Raw(patch.Bytes())
	}
}

// Additions and removals each follow their original order. Validate
// complete fields before publishing either list. Later gameplay edits
// without an original position follow the retained entries.
func reorderSlotPatch(b *protocol.Buffer, patch []byte, order string) bool {
	r := protocol.NewPacketReader(patch)
	added, err := slotWireCount(r, 256)
	if err != nil {
		return false
	}
	removed, err := slotWireCount(r, 256)
	if err != nil || (added < 2 && removed < 2) {
		return false
	}
	profile, ok := javaProfileFor(ProtocolVersion)
	if !ok {
		return false
	}
	dialect, err := slotDialectFor(profile)
	if err != nil {
		return false
	}
	projector := slotProjector{source: dialect, target: dialect, outbound: true}
	var scratch, out protocol.Buffer
	out.Raw(patch[:len(patch)-r.Remaining()])
	for group, count := range [...]int32{added, removed} {
		if count == 0 {
			continue
		}
		fields := make(map[byte][]byte, count)
		sequence := make([]byte, 0, count)
		for range count {
			start := len(patch) - r.Remaining()
			id, err := r.VarInt()
			if err != nil || id < 0 || id > 255 || fields[byte(id)] != nil {
				return false
			}
			if group == 0 && projector.component(r, &scratch, id, 0) != nil {
				return false
			}
			sequence = append(sequence, byte(id))
			fields[byte(id)] = patch[start : len(patch)-r.Remaining()]
		}
		for i := 0; i < len(order); i++ {
			out.Raw(fields[order[i]])
			delete(fields, order[i])
		}
		for _, id := range sequence {
			out.Raw(fields[id])
		}
	}
	if r.Remaining() != 0 {
		return false
	}
	b.Raw(out.Bytes())
	return true
}

// Only retain keys present in the placed block. The block may have
// consumed an item field or moved it into its own saved data.
func (it ItemStack) retainedComponentOrder(components map[string]any) string {
	if it.patchOrder == "" || len(components) == 0 {
		return ""
	}
	names := builtinDomain(ProtocolVersion, "minecraft:data_component_type").names
	var order strings.Builder
	for i := 0; i < len(it.patchOrder); i++ {
		id := int(it.patchOrder[i])
		if id < len(names) {
			if _, ok := components[names[id]]; ok {
				order.WriteByte(byte(id))
			}
		}
	}
	return order.String()
}
