package server

import (
	"bytes"
	"encoding/base64"
	"fmt"

	"mc-go/internal/nbt"
)

const blockEntityTypeRegistry = "minecraft:block_entity_type"

const blockEntityComponent = "minecraft:block_entity_data"

// The command form carries a namespaced id inside the compound.
// The slot stores the registry holder separately from its payload.
func parseItemBlockEntityData(tag *snbtTag) (itemBlockEntityData, string) {
	var empty itemBlockEntityData
	fields, problem := itemCustomDataValue(tag, false)
	if problem != "" {
		return empty, problem
	}
	value, present := fields["id"]
	if !present {
		return empty, "Expected 'id' field in " + snbtCompact(snbtToValue(tag))
	}
	if problem := componentIdentifierFailure(value); problem != "" {
		return empty, problem
	}
	id := componentResourceID(value.(string))
	if _, ok := builtinDomain(ProtocolVersion, blockEntityTypeRegistry).byName[id]; !ok {
		return empty, "Unknown registry key in ResourceKey[minecraft:root / " + blockEntityTypeRegistry + "]: " + id
	}
	delete(fields, "id")
	data, err := newItemBlockEntityData(id, fields)
	if err != nil {
		return empty, err.Error()
	}
	return data, ""
}

// itemBlockEntityData stores the registered type and canonical compound from
// the block_entity_data component. Base64 preserves the NBT in JSON player
// saves and keeps stack values comparable.
type itemBlockEntityData struct {
	Type string `json:"type"`
	NBT  string `json:"nbt"`
}

func newItemBlockEntityData(kind string, data map[string]any) (itemBlockEntityData, error) {
	return orderedItemBlockEntityData(kind, data, nil)
}

func orderedItemBlockEntityData(kind string, data map[string]any, order []string) (itemBlockEntityData, error) {
	if _, ok := builtinDomain(ProtocolVersion, blockEntityTypeRegistry).byName[kind]; !ok {
		return itemBlockEntityData{}, fmt.Errorf("slot: unknown block entity type %q", kind)
	}
	var body bytes.Buffer
	if err := nbt.WriteUnnamedSeq(&body, data, order); err != nil {
		return itemBlockEntityData{}, err
	}
	return itemBlockEntityData{Type: kind, NBT: base64.StdEncoding.EncodeToString(body.Bytes())}, nil
}

func (data itemBlockEntityData) wire() (int32, []byte) {
	if data.Type == "" {
		return 0, nil
	}
	id, ok := builtinDomain(ProtocolVersion, blockEntityTypeRegistry).byName[data.Type]
	body, err := base64.StdEncoding.DecodeString(data.NBT)
	if !ok || err != nil || len(body) == 0 {
		return 0, nil
	}
	return id, body
}

func (data itemBlockEntityData) compound() map[string]any {
	_, body := data.wire()
	if body == nil {
		return nil
	}
	value, err := nbt.ReadUnnamed(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	compound, _ := value.(map[string]any)
	return compound
}
