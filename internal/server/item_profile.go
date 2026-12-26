package server

import (
	"fmt"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const itemProfileComponent = "minecraft:profile"

// Profile properties with the same name are consecutive on the wire.
// Preserve duplicates and the order in which each name first appears.
func itemProfileFields(value any) (map[string]any, bool) {
	fields, ok := playerProfileFields(value)
	if !ok {
		return nil, false
	}
	if props, ok := fields["properties"].(nbt.List); ok {
		if len(props.Items) > 16 {
			return nil, false
		}
		groups := map[string][]any{}
		var order []string
		for _, v := range props.Items {
			prop := v.(map[string]any)
			key := prop["name"].(string)
			if javaStringLength(key) > 64 || javaStringLength(prop["value"].(string)) > 32767 {
				return nil, false
			}
			if groups[key] == nil {
				order = append(order, key)
			}
			groups[key] = append(groups[key], prop)
		}
		if len(order) < len(props.Items) {
			props.Items = nil
			for _, key := range order {
				props.Items = append(props.Items, groups[key]...)
			}
			fields["properties"] = props
		}
	}
	return fields, true
}

func writeItemProfile(b *protocol.Buffer, fields map[string]any) {
	name, hasName := fields["name"].(string)
	words, hasID := fields["id"].([]int32)
	full := hasName && hasID
	b.Bool(full)
	if full {
		for _, word := range words {
			b.Int(word)
		}
		writeJavaString(b, name)
	} else {
		b.Bool(hasName)
		if hasName {
			writeJavaString(b, name)
		}
		b.Bool(hasID)
		for _, word := range words {
			b.Int(word)
		}
	}
	props, _ := fields["properties"].(nbt.List)
	b.VarInt(int32(len(props.Items)))
	for _, entry := range props.Items {
		prop := entry.(map[string]any)
		writeJavaString(b, prop["name"].(string))
		writeJavaString(b, prop["value"].(string))
		signature, ok := prop["signature"].(string)
		b.Bool(ok)
		if ok {
			writeJavaString(b, signature)
		}
	}
	for _, key := range []string{"texture", "cape", "elytra"} {
		value, ok := fields[key].(string)
		b.Bool(ok)
		if ok {
			writeJavaString(b, value)
		}
	}
	model, present := fields["model"].(string)
	b.Bool(present)
	if present {
		b.Bool(model == "slim")
	}
}

// The complete form starts with the UUID. The partial form uses two
// independent presence flags and puts the optional name first.
func readItemProfile(r *protocol.PacketReader) (map[string]any, error) {
	fields := map[string]any{}
	full, err := slotBool(r)
	if err != nil {
		return nil, err
	}
	readName := func() error {
		name, err := readJavaString(r, 16)
		if err == nil {
			fields["name"] = name
		}
		return err
	}
	readID := func() error {
		words := make([]int32, 4)
		for i := range words {
			v, err := r.Int()
			if err != nil {
				return err
			}
			words[i] = v
		}
		fields["id"] = words
		return nil
	}
	if full {
		if err := readID(); err != nil {
			return nil, err
		}
		if err := readName(); err != nil {
			return nil, err
		}
	} else {
		for _, read := range []func() error{readName, readID} {
			present, err := slotBool(r)
			if err != nil {
				return nil, err
			}
			if present {
				if err := read(); err != nil {
					return nil, err
				}
			}
		}
	}
	count, err := slotWireCount(r, 16)
	if err != nil {
		return nil, err
	}
	if count > 0 {
		props := nbt.List{Elem: nbt.TagCompound}
		for range count {
			key, err := readJavaString(r, 64)
			if err != nil {
				return nil, err
			}
			value, err := readJavaString(r, 32767)
			if err != nil {
				return nil, err
			}
			prop := map[string]any{"name": key, "value": value}
			signed, err := slotBool(r)
			if err != nil {
				return nil, err
			}
			if signed {
				signature, err := readJavaString(r, 1024)
				if err != nil {
					return nil, err
				}
				prop["signature"] = signature
			}
			props.Items = append(props.Items, prop)
		}
		fields["properties"] = props
	}
	for _, key := range []string{"texture", "cape", "elytra"} {
		present, err := slotBool(r)
		if err != nil {
			return nil, err
		}
		if present {
			value, err := readJavaString(r, 32767)
			if err != nil {
				return nil, err
			}
			fields[key] = value
		}
	}
	model, err := slotBool(r)
	if err != nil {
		return nil, err
	}
	if model {
		slim, err := slotBool(r)
		if err != nil {
			return nil, err
		}
		fields["model"] = "wide"
		if slim {
			fields["model"] = "slim"
		}
	}
	result, valid := itemProfileFields(fields)
	if !valid {
		return nil, fmt.Errorf("slot: invalid profile")
	}
	return result, nil
}
