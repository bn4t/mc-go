package server

import "mc-go/internal/nbt"

// Crystals and projectiles bypass the mob loader. Their scoreboard
// tags also form a set used by selectors and saved entity data.
func applySummonTags(e *Entity, raw any) {
	list, ok := raw.(nbt.List)
	if !ok || list.Elem != nbt.TagString {
		return
	}
	seen := make(map[string]bool, len(list.Items))
	tags := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		tag, ok := item.(string)
		if ok && !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	setMobTagList(e, tags)
}

func (e *Entity) readSummonTags(tag *snbtTag) {
	if tag != nil {
		if tags := tag.vals["Tags"]; tags != nil {
			applySummonTags(e, snbtToValue(tags))
		}
	}
}
