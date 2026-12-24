package server

import (
	"bytes"
	"strings"

	"mc-go/internal/protocol"
)

// Order is wire metadata. Only remember an order that would actually
// change the patch. Ordinary single-component stacks stay on the direct
// encoder, and equal stacks can still merge regardless of insertion order.
func (it *ItemStack) rememberComponentKeys(keys []string) {
	if len(keys) < 2 {
		return
	}
	domain := builtinDomain(ProtocolVersion, "minecraft:data_component_type")
	order := make([]byte, 0, len(keys))
	for _, key := range keys {
		name, _, _ := strings.Cut(key, "=")
		name = strings.TrimSpace(name)
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		if id, ok := domain.byName[name]; ok && id >= 0 && id <= 255 {
			order = append(order, byte(id))
		}
	}
	it.rememberPatchOrder(string(order))
}

func (it *ItemStack) rememberPatchOrder(order string) {
	it.patchOrder = ""
	if len(order) < 2 {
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

// Split at validated component boundaries. Retain the complete payloads
// and removal list. Components introduced later by gameplay follow the
// original additions, and removed or repeated keys cannot add an entry.
func reorderSlotPatch(b *protocol.Buffer, patch []byte, order string) bool {
	r := protocol.NewPacketReader(patch)
	count, err := slotWireCount(r, 256)
	if err != nil || count < 2 {
		return false
	}
	if _, err := slotWireCount(r, 256); err != nil {
		return false
	}
	header := patch[:len(patch)-r.Remaining()]
	profile, ok := javaProfileFor(ProtocolVersion)
	if !ok {
		return false
	}
	dialect, err := slotDialectFor(profile)
	if err != nil {
		return false
	}
	projector := slotProjector{source: dialect, target: dialect}
	var scratch protocol.Buffer
	fields := make(map[byte][]byte, count)
	sequence := make([]byte, 0, count)
	for range count {
		start := len(patch) - r.Remaining()
		id, err := r.VarInt()
		if err != nil || id < 0 || id > 255 || fields[byte(id)] != nil || projector.component(r, &scratch, id, 0) != nil {
			return false
		}
		sequence = append(sequence, byte(id))
		fields[byte(id)] = patch[start : len(patch)-r.Remaining()]
	}
	b.Raw(header)
	for i := 0; i < len(order); i++ {
		b.Raw(fields[order[i]])
		delete(fields, order[i])
	}
	for _, id := range sequence {
		b.Raw(fields[id])
	}
	b.Raw(patch[len(patch)-r.Remaining():])
	return true
}
