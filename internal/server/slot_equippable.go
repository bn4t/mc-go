package server

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
)

func readEquipmentID(r *protocol.PacketReader) (string, error) {
	raw, err := readJavaString(r, 32767)
	if err != nil {
		return "", err
	}
	id, msg := equipIdentifier(raw)
	if msg != "" {
		return "", fmt.Errorf("slot: %s", msg)
	}
	return id, nil
}

func readEquipmentSound(r *protocol.PacketReader, version int32, def string) (equipmentSound, error) {
	var s equipmentSound
	holder, err := r.VarInt()
	if err != nil {
		return s, err
	}
	if holder != 0 {
		sounds := builtinDomain(version, "minecraft:sound_event")
		if holder < 0 || int64(holder) > int64(len(sounds.names)) {
			return s, fmt.Errorf("slot: invalid sound holder %d", holder)
		}
		if id := sounds.names[holder-1]; id != def {
			s.ID = id
		}
		return s, nil
	}
	s.Direct = true
	if s.ID, err = readEquipmentID(r); err != nil {
		return s, err
	}
	fixed, err := readPlayBool(r, version)
	if err != nil {
		return s, err
	}
	if fixed {
		v, err := r.Float()
		if err != nil {
			return s, err
		}
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return s, fmt.Errorf("slot: non-finite sound range")
		}
		s.Range = &v
	}
	return s, nil
}

func (s equipmentSound) write(b *protocol.Buffer, version int32, def string) error {
	if s.Direct {
		b.VarInt(0)
		b.String(s.ID)
		b.Bool(s.Range != nil)
		if s.Range != nil {
			b.Float(*s.Range)
		}
		return nil
	}
	name := s.ID
	if name == "" {
		name = def
	}
	id, ok := builtinDomain(version, "minecraft:sound_event").byName[name]
	if !ok {
		return fmt.Errorf("slot: sound %s unavailable in protocol %d", name, version)
	}
	b.VarInt(id + 1)
	return nil
}

// Both holders use version-specific registries. The optional entity set
// distinguishes a tag (zero), an empty list (one) and no filter.
func readEquipmentSpec(r *protocol.PacketReader, version int32) (equipmentSpec, error) {
	var e equipmentSpec
	n, err := r.VarInt()
	if err != nil {
		return e, err
	}
	if n < 0 || int(n) >= len(equipmentSlots) {
		if version != ProtocolVersion {
			return e, fmt.Errorf("slot: invalid equipment slot %d", n)
		}
		// The 26.2 equipment slot ID falls back to the main hand.
		n = 0
	}
	e.Slot = equipmentSlots[n]
	if e.EquipSound, err = readEquipmentSound(r, version, genericEquipSound); err != nil {
		return e, err
	}
	for _, dst := range []*string{&e.Asset, &e.Overlay} {
		present, err := readPlayBool(r, version)
		if err != nil {
			return e, err
		}
		if present {
			if *dst, err = readEquipmentID(r); err != nil {
				return e, err
			}
		}
	}
	present, err := readPlayBool(r, version)
	if err != nil {
		return e, err
	}
	if present {
		size, err := slotWireCount(r, 1<<20)
		if err != nil {
			return e, err
		}
		if size == 0 {
			if e.Tag, err = readEquipmentID(r); err != nil {
				return e, err
			}
			if _, ok := data.EntityTypeTags[strings.TrimPrefix(e.Tag, "minecraft:")]; version == ProtocolVersion && !ok {
				return e, fmt.Errorf("slot: unknown entity type tag %s", e.Tag)
			}
		} else {
			if int(size)-1 > r.Remaining() {
				return e, fmt.Errorf("slot: truncated entity set")
			}
			names := builtinDomain(version, "minecraft:entity_type").names
			e.Entities = make([]string, size-1)
			for i := range e.Entities {
				id, err := slotWireCount(r, int32(len(names)-1))
				if err != nil {
					return e, err
				}
				e.Entities[i] = names[id]
			}
		}
	}
	for _, dst := range []*bool{&e.Dispensable, &e.Swappable, &e.DamageOnHurt, &e.EquipOnInteract, &e.CanBeSheared} {
		if *dst, err = readPlayBool(r, version); err != nil {
			return e, err
		}
	}
	e.ShearingSound, err = readEquipmentSound(r, version, genericShearingSound)
	return e, err
}

func (e equipmentSpec) write(b *protocol.Buffer, version int32) error {
	slot := slices.Index(equipmentSlots, e.Slot)
	if slot < 0 {
		return fmt.Errorf("slot: unknown equipment slot %s", e.Slot)
	}
	b.VarInt(int32(slot))
	if err := e.EquipSound.write(b, version, genericEquipSound); err != nil {
		return err
	}
	for _, id := range []string{e.Asset, e.Overlay} {
		b.Bool(id != "")
		if id != "" {
			b.String(id)
		}
	}
	b.Bool(e.Tag != "" || e.Entities != nil)
	switch {
	case e.Tag != "":
		b.VarInt(0)
		b.String(e.Tag)
	case e.Entities != nil:
		b.VarInt(int32(len(e.Entities) + 1))
		ids := builtinDomain(version, "minecraft:entity_type").byName
		for _, name := range e.Entities {
			id, ok := ids[name]
			if !ok {
				return fmt.Errorf("slot: entity %s unavailable in protocol %d", name, version)
			}
			b.VarInt(id)
		}
	}
	b.Bool(e.Dispensable)
	b.Bool(e.Swappable)
	b.Bool(e.DamageOnHurt)
	b.Bool(e.EquipOnInteract)
	b.Bool(e.CanBeSheared)
	return e.ShearingSound.write(b, version, genericShearingSound)
}
