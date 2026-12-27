package server

import "mc-go/internal/nbt"

const maxEntityTags = 1024

// The saved list is bounded before duplicates are dropped. Retain the
// first occurrence of each tag for deterministic serialization.
func entityTagsFromNBT(raw any) []string {
	var items []any
	switch v := raw.(type) {
	case nbt.List:
		if v.Elem != nbt.TagString {
			return nil
		}
		items = v.Items
	case []any:
		items = v
	default:
		return nil
	}
	items = items[:min(len(items), maxEntityTags)]
	tags := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if tag, ok := item.(string); ok && !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	return tags
}

func applySummonTags(e *Entity, raw any) {
	setMobTagList(e, entityTagsFromNBT(raw))
}

// All summon branches share the saved vector decoder. Preserve the
// original numeric tag widths until conversion to doubles.
func (e *Entity) readSummonBase(tag *snbtTag) {
	if tag != nil {
		e.loadMotion(tag.fieldValue("Motion"))
		if tags := tag.vals["Tags"]; tags != nil {
			applySummonTags(e, snbtToValue(tags))
		}
	}
}
