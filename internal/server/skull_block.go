package server

import (
	"maps"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Stored profiles discard malformed appearance overrides individually.
// Identity and property errors invalidate the whole profile.
func skullProfile(value any) (map[string]any, bool) {
	fields, ok := value.(map[string]any)
	if !ok {
		return itemProfileFields(value)
	}
	fields = maps.Clone(fields)
	for _, key := range []string{"texture", "cape", "elytra"} {
		if id, ok := fields[key].(string); !ok || !validJavaIdentifier(id) {
			delete(fields, key)
		}
	}
	if model := fields["model"]; model != "wide" && model != "slim" {
		delete(fields, "model")
	}
	return itemProfileFields(fields)
}

// Heads use lower-case field names. A skull can carry a profile even
// when its block does not represent a player.
func skullFields(src map[string]any) map[string]any {
	out := map[string]any{}
	if profile, ok := skullProfile(src["profile"]); ok {
		out["profile"] = profile
	}
	if raw, ok := src[noteBlockSoundField].(string); ok {
		if id, valid := jigsawIdentifier(raw); valid {
			out[noteBlockSoundField] = id
		}
	}
	var named ItemStack
	if name, ok := src["custom_name"]; ok && validAdvancementComponent(normalizedComponentNBT(name)) && setItemCustomName(&named, name) {
		out["custom_name"] = componentNBTValue(named.Name, named.NameComp)
	}
	if raw, ok := src["components"].(map[string]any); ok && len(raw) > 0 {
		c := cloneNBTValue(raw).(map[string]any)
		if value, present := c[itemProfileComponent]; present {
			delete(c, itemProfileComponent)
			if profile, ok := skullProfile(value); ok {
				c[itemProfileComponent] = profile
			}
		}
		if value, present := c[noteBlockSoundComponent]; present {
			delete(c, noteBlockSoundComponent)
			sound, ok := value.(string)
			if id, valid := jigsawIdentifier(sound); ok && valid {
				c[noteBlockSoundComponent] = id
			}
		}
		if len(c) > 0 {
			out["components"] = c
		}
	}
	return out
}

func (s *Server) placeSkull(d *dimension, pos world.Pos, held ItemStack) {
	components := placedBlockComponents(held)
	fields := map[string]any{}
	for _, key := range []string{"profile", noteBlockSoundField, "custom_name"} {
		if value, ok := components["minecraft:"+key]; ok {
			fields[key] = value
			delete(components, "minecraft:"+key)
		}
	}
	if len(components) > 0 {
		fields["components"] = components
	}
	s.restoreGenericBlockEntity(d, pos, skullBlockEntityID, fields)
	if g := d.genericBE[pos]; g != nil && g.id == skullBlockEntityID {
		g.componentOrder = held.retainedComponentOrder(components)
	}
}

func pickSkull(g *genericBlockEntity, stack *ItemStack) {
	c, _ := g.fields["components"].(map[string]any)
	if len(c) > 0 {
		name, _ := world.ItemName(stack.ID)
		*stack = itemFromNBT(map[string]any{"id": "minecraft:" + name, "components": c})
	}
	stack.Profile = ""
	if profile, ok := g.fields["profile"].(map[string]any); ok {
		stack.Profile, _ = newItemCustomData(profile)
	}
	stack.NoteBlockSound, _ = g.fields[noteBlockSoundField].(string)
	stack.Name, stack.NameComp = "", false
	if name, ok := g.fields["custom_name"]; ok {
		setItemCustomName(stack, name)
	}
	if g.componentOrder != "" {
		stack.rememberPatchOrder(g.componentOrder + string([]byte{compProfile, compNoteBlockSound, compCustomName}))
	} else {
		stack.rememberComponentKeys(append(nbt.OrderedKeys(c), "profile", noteBlockSoundField, "custom_name"))
	}
}
