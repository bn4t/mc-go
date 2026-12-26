package server

import (
	"fmt"
	"io"
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const (
	slotItemDomain = iota
	slotComponentDomain
	slotPotionDomain
	slotEffectDomain
	slotEntityDomain
	slotBlockEntityDomain
	slotBuiltinDomainCount
)
const (
	slotEnchantmentRegistry = iota
	slotTrimMaterialRegistry
	slotTrimPatternRegistry
	slotBannerPatternRegistry
	slotInstrumentRegistry
	slotSyncedRegistryCount
)

type slotRegistryProjection struct{ from776, to776 []int32 }
type slotDialect struct {
	protocol int32
	builtin  [slotBuiltinDomainCount]*javaBuiltinDomain
	synced   [slotSyncedRegistryCount]slotRegistryProjection
}

var slotDialects sync.Map

func slotDialectFor(p *javaProfile) (*slotDialect, error) {
	if value, ok := slotDialects.Load(p.version.Protocol); ok {
		return value.(*slotDialect), nil
	}
	config := p.config
	if config == nil {
		var err error
		config, err = javaConfigFor(p.version.Protocol)
		if err != nil {
			return nil, err
		}
	}
	d := &slotDialect{protocol: p.version.Protocol}
	for i, name := range []string{"minecraft:item", "minecraft:data_component_type", "minecraft:potion", "minecraft:mob_effect", "minecraft:entity_type", blockEntityTypeRegistry} {
		d.builtin[i] = builtinDomain(p.version.Protocol, name)
		if d.builtin[i] == nil {
			return nil, fmt.Errorf("slot: missing builtin registry %s for%d", name, p.version.Protocol)
		}
	}
	for i, name := range []string{"minecraft:enchantment", "minecraft:trim_material", "minecraft:trim_pattern", "minecraft:banner_pattern", "minecraft:instrument"} {
		d.synced[i] = slotRegistryProjection{from776: config.toWire[name], to776: config.fromWire[name]}
	}
	actual, _ := slotDialects.LoadOrStore(p.version.Protocol, d)
	return actual.(*slotDialect), nil
}
func slotMapID(from, to []int32, wire int32) (int32, error) {
	if wire < 0 || int64(wire) >= int64(len(from)) {
		return -1, fmt.Errorf("slot: unknown source registry ID %d", wire)
	}
	canonical := from[wire]
	if canonical < 0 || int64(canonical) >= int64(len(to)) || to[canonical] < 0 {
		return -1, fmt.Errorf("slot: registry entry %d has no target representation", wire)
	}
	return to[canonical], nil
}
func (s *slotDialect) projectBuiltin(target *slotDialect, domain int, wire int32) (int32, error) {
	return slotMapID(s.builtin[domain].to776, target.builtin[domain].from776, wire)
}
func (s *slotDialect) projectSynced(target *slotDialect, domain int, wire int32) (int32, error) {
	return slotMapID(s.synced[domain].to776, target.synced[domain].from776, wire)
}

// The server can send deeply nested command-created bundles. Client
// input retains its separate depth budget, including component NBT.
const maxItemTemplateDepth = 64

type slotProjector struct {
	outbound       bool
	source, target *slotDialect
	nodes          int
}

func (t *slotProjector) enter(depth int) error {
	t.nodes++
	limit := 16
	if t.outbound {
		limit += maxItemTemplateDepth
	}
	if depth > limit || t.nodes > 4096 {
		return fmt.Errorf("slot: nesting or node budget exceeded")
	}
	return nil
}
func slotWireCount(r *protocol.PacketReader, max int32) (int32, error) {
	n, err := r.VarInt()
	if err != nil {
		return 0, err
	}
	if n < 0 || n > max {
		return 0, fmt.Errorf("slot: count %d outside0..%d", n, max)
	}
	return n, nil
}
func slotBool(r *protocol.PacketReader) (bool, error) {
	b, err := r.Byte()
	if err != nil {
		return false, err
	}
	if b > 1 {
		return false, fmt.Errorf("slot: invalid boolean %d", b)
	}
	return b == 1, nil
}
func (t *slotProjector) slot(r *protocol.PacketReader, b *protocol.Buffer, depth int, untrusted bool) error {
	if err := t.enter(depth); err != nil {
		return err
	}
	count, err := slotWireCount(r, 127)
	if err != nil {
		return err
	}
	b.VarInt(count)
	if count == 0 {
		return nil
	}
	return t.stackTail(r, b, count, depth, untrusted, false)
}
func (t *slotProjector) template(r *protocol.PacketReader, b *protocol.Buffer, depth int) error {
	if err := t.enter(depth); err != nil {
		return err
	}
	return t.stackTail(r, b, 0, depth, false, true)
}
func (t *slotProjector) stackTail(r *protocol.PacketReader, b *protocol.Buffer, count int32, depth int, untrusted, template bool) error {
	sourceID, err := r.VarInt()
	if err != nil {
		return err
	}
	targetID, err := t.source.projectBuiltin(t.target, slotItemDomain, sourceID)
	if err != nil {
		return err
	}
	// The creative stack codec bounds a nonempty stack before the
	// handler considers the item's own limit. Air decodes as empty.
	if untrusted && t.source.protocol == ProtocolVersion && targetID != 0 && count > 99 {
		return fmt.Errorf("slot: creative count %d exceeds 99", count)
	}
	b.VarInt(targetID)
	if template {
		count, err = slotWireCount(r, 127)
		if err != nil || count == 0 {
			if err != nil {
				return err
			}
			return fmt.Errorf("slot: empty item template")
		}
		b.VarInt(count)
	}
	add, err := slotWireCount(r, 256)
	if err != nil {
		return err
	}
	remove, err := slotWireCount(r, 256)
	if err != nil {
		return err
	}
	if untrusted {
		return t.creativeComponents(r, b, depth, add, remove)
	}
	b.VarInt(add)
	b.VarInt(remove)
	seen := map[int32]bool{}
	for i := int32(0); i < add; i++ {
		wireType, err := r.VarInt()
		if err != nil {
			return err
		}
		domain := t.source.builtin[slotComponentDomain]
		if wireType < 0 || int64(wireType) >= int64(len(domain.to776)) || domain.to776[wireType] < 0 {
			return fmt.Errorf("slot: unknown component ID %d", wireType)
		}
		canonicalType := domain.to776[wireType]
		if seen[canonicalType] {
			return fmt.Errorf("slot: duplicate component %d", canonicalType)
		}
		seen[canonicalType] = true
		targetType, err := t.source.projectBuiltin(t.target, slotComponentDomain, wireType)
		if err != nil {
			return err
		}
		b.VarInt(targetType)
		if err = t.component(r, b, canonicalType, depth); err != nil {
			return err
		}
	}
	for i := int32(0); i < remove; i++ {
		wireType, err := r.VarInt()
		if err != nil {
			return err
		}
		targetType, err := t.source.projectBuiltin(t.target, slotComponentDomain, wireType)
		if err != nil {
			return err
		}
		canonical := t.source.builtin[slotComponentDomain].to776[wireType]
		if seen[canonical] {
			return fmt.Errorf("slot: duplicate or both added/removed component %d", canonical)
		}
		seen[canonical] = true
		b.VarInt(targetType)
	}
	return nil
}

// Creative additions are individually length-delimited. Decode each
// field in isolation so padding cannot become the next component, and
// a truncated field cannot borrow its neighbor's bytes. Even a field
// that a later entry replaces must decode successfully.
func (t *slotProjector) creativeComponents(r *protocol.PacketReader, b *protocol.Buffer, depth int, add, remove int32) error {
	type field struct {
		id      int32
		value   []byte
		removed bool
	}
	fields := make([]field, 0, add+remove)
	index := make(map[int32]int, add+remove)
	var removed int32
	for i := int32(0); i < add+remove; i++ {
		wire, err := r.VarInt()
		if err != nil {
			return err
		}
		id, err := t.source.projectBuiltin(t.target, slotComponentDomain, wire)
		if err != nil {
			return err
		}
		pos, seen := index[id]
		if seen && t.source.protocol != ProtocolVersion {
			return fmt.Errorf("slot: duplicate component %d", id)
		}
		f := field{id: id, removed: i >= add}
		if !f.removed {
			size, err := slotWireCount(r, 1<<20)
			if err != nil {
				return err
			}
			if int64(size) > int64(r.Remaining()) {
				return fmt.Errorf("slot: component payload exceeds remaining packet")
			}
			raw, err := r.Read(int(size))
			if err != nil {
				return err
			}
			payload := protocol.NewPacketReader(raw)
			var value protocol.Buffer
			canonical := t.source.builtin[slotComponentDomain].to776[wire]
			if err = t.component(payload, &value, canonical, depth); err != nil {
				return err
			}
			if t.source.protocol != ProtocolVersion && payload.Remaining() != 0 {
				return fmt.Errorf("slot: trailing untrusted component bytes")
			}
			f.value = value.Bytes()
		} else if !seen || !fields[pos].removed {
			removed++
		}
		if seen {
			fields[pos] = f
		} else {
			index[id] = len(fields)
			fields = append(fields, f)
		}
	}
	// Repeated types keep the last value. Removals follow additions on
	// the wire and therefore always win over an earlier value.
	b.VarInt(int32(len(fields)) - removed)
	b.VarInt(removed)
	for _, f := range fields {
		if !f.removed {
			b.VarInt(f.id)
			b.Raw(f.value)
		}
	}
	for _, f := range fields {
		if f.removed {
			b.VarInt(f.id)
		}
	}
	return nil
}

func (p *javaProfile) projectSlotFrom776(r *protocol.PacketReader, b *protocol.Buffer) error {
	sourceProfile, _ := javaProfileFor(776)
	source, err := slotDialectFor(sourceProfile)
	if err != nil {
		return err
	}
	target, err := slotDialectFor(p)
	if err != nil {
		return err
	}
	t := slotProjector{source: source, target: target, outbound: true}
	return t.slot(r, b, 0, false)
}
func (p *javaProfile) projectParticleItemFrom776(r *protocol.PacketReader, b *protocol.Buffer) error {
	sourceProfile, _ := javaProfileFor(776)
	source, err := slotDialectFor(sourceProfile)
	if err != nil {
		return err
	}
	target, err := slotDialectFor(p)
	if err != nil {
		return err
	}
	t := slotProjector{source: source, target: target, outbound: true}
	return t.template(r, b, 0)
}

// writeSlot is the target-profile boundary. Plain slots avoid scratch buffers;
// component-bearing stacks use the canonical writer and a shape-aware projector.
func (p *javaProfile) writeSlot(b *protocol.Buffer, it ItemStack) error {
	if it.Empty() {
		b.VarInt(0)
		return nil
	}
	dialect, err := slotDialectFor(p)
	if err != nil {
		return err
	}
	if it.Count < 1 || it.Count > 127 {
		return fmt.Errorf("slot: invalid stack count %d", it.Count)
	}
	plain := it
	plain.ID = 0
	plain.Count = 0
	if plain == (ItemStack{}) {
		canonical := dialect.builtin[slotItemDomain]
		if it.ID < 0 || int64(it.ID) >= int64(len(canonical.from776)) || canonical.from776[it.ID] < 0 {
			return fmt.Errorf("slot: item %d absent from target%d", it.ID, p.version.Protocol)
		}
		b.VarInt(it.Count)
		b.VarInt(canonical.from776[it.ID])
		b.VarInt(0)
		b.VarInt(0)
		return nil
	}
	if it.BookWritableRemoved && it.BookWritable != "" {
		return fmt.Errorf("slot: writable book content both added and removed")
	}
	if it.InstrumentRemoved && it.Instrument != "" {
		return fmt.Errorf("slot: instrument both added and removed")
	}
	if err := validateSlotName(it); err != nil {
		return err
	}
	if it.Contents != nil || it.ContainerWidth != 0 || it.Bundle != "" || it.PotDeco != "" || it.Bees != 0 || it.BeeData != "" {
		nodes := 0
		if err := validateSlotContents(it, 0, &nodes, map[*[shulkerSlots]ItemStack]bool{}); err != nil {
			return err
		}
	}
	var canonical protocol.Buffer
	writeSlot(&canonical, it)
	return p.projectSlotFrom776(protocol.NewPacketReader(canonical.Bytes()), b)
}
func (sess *Session) writeSlot(b *protocol.Buffer, it ItemStack) {
	profile, err := sess.javaProfile()
	if err == nil {
		err = profile.writeSlot(b, it)
	}
	// A builder may contain a partial slot after failure, but no packet can be
	// emitted: closing the queue makes every subsequent sess.write reject.
	if err != nil {
		sess.closeQueue()
	}
}
func (p *javaProfile) readSlot(r *protocol.PacketReader) (ItemStack, error) {
	return p.readSlotInput(r, false)
}
func (p *javaProfile) readUntrustedSlot(r *protocol.PacketReader) (ItemStack, error) {
	return p.readSlotInput(r, true)
}

// projectCreativeStack reads the 26.2 creative packet's optional stack into
// the canonical wire form before applying inventory representation limits.
func (p *javaProfile) projectCreativeStack(r *protocol.PacketReader) (protocol.Buffer, error) {
	var projected protocol.Buffer
	count, err := r.VarInt()
	if err != nil {
		return projected, err
	}
	projected.VarInt(max(0, count))
	if count <= 0 {
		return projected, nil
	}
	dialect, err := slotDialectFor(p)
	if err != nil {
		return projected, err
	}
	projector := slotProjector{source: dialect, target: dialect, nodes: 1}
	err = projector.stackTail(r, &projected, count, 0, true, false)
	return projected, err
}

func (p *javaProfile) readSlotInput(r *protocol.PacketReader, untrusted bool) (ItemStack, error) {
	source, err := slotDialectFor(p)
	if err != nil {
		return ItemStack{}, err
	}
	canonicalProfile, _ := javaProfileFor(776)
	target, err := slotDialectFor(canonicalProfile)
	if err != nil {
		return ItemStack{}, err
	}
	var output protocol.Buffer
	t := slotProjector{source: source, target: target}
	if err = t.slot(r, &output, 0, untrusted); err != nil {
		return ItemStack{}, err
	}
	decoded := protocol.NewPacketReader(output.Bytes())
	value, err := readCanonicalSlot(decoded, 0)
	if err == nil && decoded.Remaining() != 0 {
		return ItemStack{}, fmt.Errorf("slot: trailing canonical bytes")
	}
	return value, err
}

type slotComponentChecksum struct {
	kind  int32
	value uint32
}

type hashedSlotPrediction struct {
	id, count int32
	present   bool
	hasPatch  bool
	checksums []slotComponentChecksum
	removed   []int32
}

func (p *javaProfile) readHashedSlot(r *protocol.PacketReader) (hashedSlotPrediction, bool) {
	native := p.version.Protocol == ProtocolVersion
	present, err := readPlayBool(r, p.version.Protocol)
	if err != nil {
		return hashedSlotPrediction{}, false
	}
	if !present {
		return hashedSlotPrediction{}, true
	}
	source, err := slotDialectFor(p)
	if err != nil {
		return hashedSlotPrediction{}, false
	}
	id, err := r.VarInt()
	if err != nil || id < 0 || int64(id) >= int64(len(source.builtin[slotItemDomain].to776)) {
		return hashedSlotPrediction{}, false
	}
	canonical := source.builtin[slotItemDomain].to776[id]
	if canonical < 0 {
		return hashedSlotPrediction{}, false
	}
	count, err := r.VarInt()
	if err != nil || (!native && (count < 1 || count > 127)) {
		return hashedSlotPrediction{}, false
	}
	added, err := slotWireCount(r, 256)
	if err != nil {
		return hashedSlotPrediction{}, false
	}
	var checksums []slotComponentChecksum
	if native && added > 0 {
		checksums = make([]slotComponentChecksum, added)
	}
	var seen map[int32]bool
	if !native {
		seen = make(map[int32]bool)
	}
	for i := int32(0); i < added; i++ {
		typ, e := r.VarInt()
		if e != nil || typ < 0 || int64(typ) >= int64(len(source.builtin[slotComponentDomain].to776)) {
			return hashedSlotPrediction{}, false
		}
		component := source.builtin[slotComponentDomain].to776[typ]
		if component < 0 || seen[component] {
			return hashedSlotPrediction{}, false
		}
		if seen != nil {
			seen[component] = true
		}
		value, e := r.Int()
		if e != nil {
			return hashedSlotPrediction{}, false
		}
		if native {
			checksums[i] = slotComponentChecksum{component, uint32(value)}
		}
	}
	removed, err := slotWireCount(r, 256)
	if err != nil {
		return hashedSlotPrediction{}, false
	}
	var removals []int32
	if native && removed > 0 {
		removals = make([]int32, removed)
	}
	for i := int32(0); i < removed; i++ {
		typ, e := r.VarInt()
		if e != nil || typ < 0 || int64(typ) >= int64(len(source.builtin[slotComponentDomain].to776)) {
			return hashedSlotPrediction{}, false
		}
		component := source.builtin[slotComponentDomain].to776[typ]
		if component < 0 || seen[component] {
			return hashedSlotPrediction{}, false
		}
		if seen != nil {
			seen[component] = true
		}
		if native {
			removals[i] = component
		}
	}
	return hashedSlotPrediction{
		id: canonical, count: count, present: true,
		hasPatch:  added != 0 || removed != 0,
		checksums: checksums, removed: removals,
	}, true
}
func (sess *Session) readHashedSlot(r *protocol.PacketReader) (hashedSlotPrediction, bool) {
	p, err := sess.javaProfile()
	if err != nil {
		return hashedSlotPrediction{}, false
	}
	return p.readHashedSlot(r)
}
func (sess *Session) readChangedSlots(r *protocol.PacketReader) (int, bool) {
	return sess.readChangedSlotPredictions(r, nil)
}

func (sess *Session) readChangedSlotPredictions(r *protocol.PacketReader, predictions map[int]hashedSlotPrediction) (int, bool) {
	n, err := slotWireCount(r, 128)
	if err != nil {
		return 0, false
	}
	for i := int32(0); i < n; i++ {
		slot, err := r.Short()
		if err != nil {
			return 0, false
		}
		prediction, ok := sess.readHashedSlot(r)
		if !ok {
			return 0, false
		}
		if predictions != nil {
			predictions[int(slot)] = prediction
		}
	}
	return int(n), true
}

// projectEquipment776 keeps entry order and continuation bits; every embedded
// slot is parsed before its registry IDs are changed. Session.write owns this
// projection once, while inventory/menu packets are already profile-encoded.
func (p *javaProfile) projectEquipment776(body []byte) ([]byte, error) {
	r := protocol.NewPacketReader(body)
	var b protocol.Buffer
	entity, err := r.VarInt()
	if err != nil {
		return nil, err
	}
	b.VarInt(entity)
	seen := map[byte]bool{}
	for entries := 0; entries < 8; entries++ {
		slot, err := r.Byte()
		if err != nil {
			return nil, err
		}
		ordinal := slot & 127
		if ordinal > 7 || seen[ordinal] {
			return nil, fmt.Errorf("slot: invalid/duplicate equipment entry%d", ordinal)
		}
		seen[ordinal] = true
		b.Byte(slot)
		if err = p.projectSlotFrom776(r, &b); err != nil {
			return nil, err
		}
		if slot&128 == 0 {
			if r.Remaining() != 0 {
				return nil, fmt.Errorf("slot: trailing equipment bytes")
			}
			return b.Bytes(), nil
		}
	}
	return nil, fmt.Errorf("slot: equipment continuation limit exceeded")
}

// validateSlotName rejects malformed profiles and Java NBT names before
// the canonical writer, whose historical signature cannot return an error.
func validateSlotName(it ItemStack) error {
	if it.Profile != "" {
		raw := it.Profile.compound()
		if _, valid := itemProfileFields(raw); raw == nil || !valid {
			return fmt.Errorf("slot: invalid profile component")
		}
	}
	if !it.Empty() && it.Name != "" {
		if it.NameComp {
			tag, end, err := parseSNBTTag(it.Name, 0)
			if err != nil || end != len(it.Name) || tag == nil || (tag.kind != snbtCompound && tag.kind != snbtList) {
				return fmt.Errorf("slot: invalid structured custom name")
			}
		}
		if err := nbt.WriteUnnamed(io.Discard, componentNBTValue(it.Name, it.NameComp)); err != nil {
			return fmt.Errorf("slot: custom name: %w", err)
		}
	}
	return nil
}

func validateSlotContents(it ItemStack, depth int, nodes *int, path map[*[shulkerSlots]ItemStack]bool) error {
	*nodes++
	if depth > maxItemTemplateDepth || *nodes > 4096 {
		return fmt.Errorf("slot: content nesting budget exceeded")
	}
	if err := validateSlotName(it); err != nil {
		return err
	}
	children := bundleItems(it)
	if it.Bundle != "" && (it.BundleRemoved || children == nil) {
		return fmt.Errorf("slot: invalid bundle contents")
	}
	for _, child := range children {
		if err := validateSlotContents(child, depth+1, nodes, path); err != nil {
			return err
		}
	}
	if it.BlockState != "" {
		props := it.blockStateProperties()
		if it.BlockStateRemoved || props == nil || len(props) > 128 {
			return fmt.Errorf("slot: invalid block state properties")
		}
	}
	if !it.validBeeRecords() {
		return fmt.Errorf("slot: invalid hive occupants")
	}
	if it.PotDeco != "" && (it.PotDecoRemoved || !validPotSides(it.PotDeco)) {
		return fmt.Errorf("slot: invalid pot decorations")
	}
	if it.ContainerRemoved && it.Contents != nil {
		return fmt.Errorf("slot: container both added and removed")
	}
	if it.ContainerWidth > itemContainerSize || it.ContainerWidth != 0 && it.Contents == nil {
		return fmt.Errorf("slot: invalid container width %d", it.ContainerWidth)
	}
	if it.Empty() || it.Contents == nil {
		return nil
	}
	if path[it.Contents] {
		return fmt.Errorf("slot: cyclic container contents")
	}
	path[it.Contents] = true
	defer delete(path, it.Contents)
	if it.ExtraContents != nil {
		for index, child := range *it.ExtraContents {
			if index < shulkerSlots {
				return fmt.Errorf("slot: overlapping container index %d", index)
			}
			if err := validateSlotContents(child, depth+1, nodes, path); err != nil {
				return err
			}
		}
	}
	for _, child := range it.Contents {
		if err := validateSlotContents(child, depth+1, nodes, path); err != nil {
			return err
		}
	}
	return nil
}

// projectItemTemplateFrom776 is the streaming item-template boundary used by
// advancement icons and particle options. Unlike Slot, item ID precedes count.
func (p *javaProfile) projectItemTemplateFrom776(r *protocol.PacketReader, b *protocol.Buffer) error {
	return p.projectParticleItemFrom776(r, b)
}
