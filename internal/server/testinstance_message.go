package server

import (
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Test errors travel as text components, including the shorthand list
// form. Keep the native tag types until the component is normalized.
// An SNBT round trip can give a string list a compound element type.
func testInstanceComponent(value any) (any, bool) {
	cleaned, ok := testMessageContent(value)
	if !ok || componentInvalid(cleaned) != nil {
		return nil, false
	}
	return normalizedComponentNBT(cleaned), true
}

func testMessageList(v any, args bool) (nbt.List, bool) {
	input, ok := v.(nbt.List)
	if !ok || !args && len(input.Items) == 0 {
		return nbt.List{}, false
	}
	items := make([]any, 0, len(input.Items))
	for _, child := range nbtListItems(input) {
		if args && componentFlagIsNumeric(child) {
			items = append(items, child)
			continue
		}
		item, ok := testMessageContent(child)
		if !ok {
			return nbt.List{}, false
		}
		if args {
			item = normalizedComponentNBT(item)
		}
		items = append(items, item)
	}
	return snbtListValue(items), true
}

func testMessageContent(value any) (any, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case nbt.List:
		return testMessageList(v, false)
	case map[string]any:
		out := make(map[string]any)
		if !testMessageBody(v, out) {
			return nil, false
		}
		if font, ok := v["font"].(string); ok && !validJavaIdentifier(font) {
			return nil, false
		}
		for _, field := range componentStyleFlags {
			if flag, ok := v[field]; ok {
				out[field] = flag
			}
		}
		for _, key := range []string{"color", "shadow_color", "font", "insertion"} {
			if val, ok := v[key]; ok {
				if key == "insertion" {
					if _, valid := val.(string); !valid {
						return nil, false
					}
				}
				out[key] = cloneNBTValue(val)
			}
		}
		if extra, present := v["extra"]; present {
			list, ok := testMessageList(extra, false)
			if !ok {
				return nil, false
			}
			out["extra"] = list
		}
		for _, key := range []string{"hover_event", "click_event"} {
			if event, present := v[key]; present {
				fields, _ := event.(map[string]any)
				canonical, ok := testMessageEvent(fields, key == "hover_event")
				if !ok {
					return nil, false
				}
				out[key] = canonical
			}
		}
		return out, true
	}
	return nil, false
}

func testMessageBody(v, out map[string]any) bool {
	field := ""
	if kind, present := v["type"]; present {
		name, _ := kind.(string)
		switch name {
		case "text", "keybind", "selector", "nbt", "score", "object":
			field = name
		case "translatable":
			field = "translate"
		default:
			return false
		}
	} else {
		for _, key := range []string{"text", "translate", "keybind", "score", "selector", "nbt"} {
			_, valid := v[key].(string)
			if key == "score" {
				_, valid = v[key].(map[string]any)
			}
			if valid {
				field = key
				break
			}
		}
	}
	if field == "object" || field == "" {
		return testMessageObject(v, out)
	}
	if field == "score" {
		score, _ := v[field].(map[string]any)
		name, hasName := score["name"].(string)
		objective, hasObjective := score["objective"].(string)
		if !hasName || !hasObjective {
			return false
		}
		out[field] = map[string]any{"name": name, "objective": objective}
		return true
	}
	text, ok := v[field].(string)
	if !ok {
		return false
	}
	out[field] = text
	switch field {
	case "translate":
		if fallback, present := v["fallback"].(string); present {
			out["fallback"] = fallback
		}
		if args, present := v["with"]; present {
			list, valid := testMessageList(args, true)
			if !valid {
				return false
			}
			if len(list.Items) > 0 {
				out["with"] = list
			}
		}
	case "nbt", "selector":
		if field == "selector" {
			if !validMessageSelector(text) {
				return false
			}
		} else {
			if _, valid := parseNBTPath(text); !valid || text == "" {
				return false
			}
			if !testMessageSource(v, out) {
				return false
			}
		}
		if raw, present := v["separator"]; present {
			sep, valid := testMessageContent(raw)
			if valid {
				out["separator"] = sep
			} else if field == "selector" {
				return false
			}
		}
	}
	return true
}

func validMessageSelector(text string) bool {
	if strings.HasPrefix(text, "@") {
		_, err := parseSelector(text, 0)
		return err == nil
	}
	if len(text) <= 16 && nbtUnquotedKey(text) {
		return true
	}
	_, ok := parseWhitelistUUID(text)
	return ok
}

func testMessageSource(v, out map[string]any) bool {
	if flag, present := v["interpret"]; present {
		if componentFlagIsNumeric(flag) {
			out["interpret"] = flag
		}
	}
	source, explicit := v["source"].(string)
	if _, present := v["source"]; present && !explicit {
		return false
	}
	if entity, ok := v["entity"].(string); ok && (!explicit || source == "entity") && validMessageSelector(entity) {
		out["entity"] = entity
		return true
	}
	if block, ok := v["block"].(string); ok && (!explicit || source == "block") && testMessagePosition(block) {
		out["block"] = block
		return true
	}
	if id, ok := v["storage"].(string); ok && (!explicit || source == "storage") && validJavaIdentifier(id) {
		out["storage"] = componentResourceID(id)
		return true
	}
	return false
}

func testMessagePosition(block string) bool {
	parts := strings.Split(block, " ")
	if len(parts) != 3 {
		return false
	}
	if strings.HasPrefix(parts[0], "^") {
		return validateLocalTriple(parts, 0) == nil
	}
	_, err := parseWorldPosition(parts, 0, [3]float64{}, true)
	return err == nil
}

func testMessageEvent(raw map[string]any, hover bool) (map[string]any, bool) {
	action, _ := raw["action"].(string)
	out := map[string]any{"action": action}
	if hover {
		switch action {
		case "show_text":
			value, ok := testMessageContent(raw["value"])
			if !ok {
				return nil, false
			}
			out["value"] = value
		case "show_item", "show_entity":
			id, ok := raw["id"].(string)
			if !ok || !validJavaIdentifier(id) {
				return nil, false
			}
			id = componentResourceID(id)
			out["id"] = id
			name := strings.TrimPrefix(id, "minecraft:")
			if action == "show_item" {
				if _, valid := world.ItemID(name); !valid || name == "air" {
					return nil, false
				}
				if count, present := raw["count"]; present {
					n, valid := nbtCodecInt(count)
					if !valid || n < 1 || n > 99 {
						return nil, false
					}
					if n != 1 {
						out["count"] = n
					}
				}
				if fields, present := raw["components"]; present {
					components, valid := fields.(map[string]any)
					if !valid {
						return nil, false
					}
					if len(components) != 0 {
						patch, ok := testHoverPatch(components)
						if !ok {
							return nil, false
						}
						out["components"] = patch
					}
				}
			} else {
				if _, valid := EntityTypeID(name); !valid {
					return nil, false
				}
				switch id := raw["uuid"].(type) {
				case string:
					u, valid := parseWhitelistUUID(id)
					if !valid {
						return nil, false
					}
					out["uuid"] = uuidInts(u)
				default:
					words, valid := testMessageUUID(id)
					if !valid {
						return nil, false
					}
					out["uuid"] = words
				}
				if title, present := raw["name"]; present {
					value, ok := testMessageContent(title)
					if !ok {
						return nil, false
					}
					out["name"] = value
				}
			}
		default:
			return nil, false
		}
		return out, true
	}
	field := ""
	switch action {
	case "copy_to_clipboard":
		field = "value"
	case "run_command", "suggest_command":
		field = "command"
	case "open_url":
		field = "url"
	case "custom":
		field = "id"
	case "change_page":
		page, ok := nbtCodecInt(raw["page"])
		if !ok || page <= 0 {
			return nil, false
		}
		out["page"] = page
		return out, true
	default:
		return nil, false
	}
	s, ok := raw[field].(string)
	if !ok {
		return nil, false
	}
	switch field {
	case "command":
		if illegalChatText(s) {
			return nil, false
		}
	case "url":
		if !validBugReportLink(s) {
			return nil, false
		}
	case "id":
		if !validJavaIdentifier(s) {
			return nil, false
		}
		s = componentResourceID(s)
		if payload, present := raw["payload"]; present {
			out["payload"] = cloneNBTValue(payload)
		}
	}
	out[field] = s
	return out, true
}

func testMessageObject(v, out map[string]any) bool {
	kind, explicit := v["object"].(string)
	if _, present := v["object"]; present && !explicit {
		return false
	}
	if sprite, ok := v["sprite"].(string); ok && (!explicit || kind == "atlas") {
		if !validJavaIdentifier(sprite) {
			return false
		}
		out["sprite"] = componentResourceID(sprite)
		if raw, present := v["atlas"]; present {
			atlas, ok := raw.(string)
			if !ok || !validJavaIdentifier(atlas) {
				return false
			}
			if id := componentResourceID(atlas); id != "minecraft:blocks" {
				out["atlas"] = id
			}
		}
		return true
	}
	if explicit && kind != "player" {
		return false
	}
	profile, ok := playerProfileFields(v["player"])
	if !ok {
		return false
	}
	out["player"] = profile
	if raw, present := v["hat"]; present {
		flag, ok := componentNumericFlag(raw)
		if !ok {
			return false
		}
		if flag == 0 {
			out["hat"] = flag
		}
	}
	return true
}

// Player head names follow the network name character range, independent
// of file-based admin lookups. The profile ID uses four numeric words.
func playerProfileFields(value any) (map[string]any, bool) {
	p, ok := value.(map[string]any)
	if name, short := value.(string); short {
		p = map[string]any{"name": name}
	} else if !ok {
		return nil, false
	}
	out := make(map[string]any)
	if raw, present := p["name"]; present {
		name, ok := raw.(string)
		if !ok || len(name) > 16 || strings.ContainsFunc(name, func(ch rune) bool { return ch <= ' ' || ch >= 127 }) {
			return nil, false
		}
		out["name"] = name
	}
	if raw, present := p["id"]; present {
		words, valid := testMessageUUID(raw)
		if !valid {
			return nil, false
		}
		out["id"] = words
	}
	for _, field := range []string{"texture", "elytra", "cape"} {
		if raw, present := p[field]; present {
			name, ok := raw.(string)
			if !ok || !validJavaIdentifier(name) {
				return nil, false
			}
			out[field] = componentResourceID(name)
		}
	}
	if model, present := p["model"]; present {
		if model != "wide" && model != "slim" {
			return nil, false
		}
		out["model"] = model
	}
	if raw, present := p["properties"]; present {
		props, ok := testProfileProperties(raw)
		if !ok {
			return nil, false
		}
		if len(props.Items) > 0 {
			out["properties"] = props
		}
	}
	return out, true
}

func testMessageUUID(value any) ([]int32, bool) {
	switch id := value.(type) {
	case []byte:
		if len(id) == 4 {
			return []int32{int32(int8(id[0])), int32(int8(id[1])), int32(int8(id[2])), int32(int8(id[3]))}, true
		}
	case []int64:
		if len(id) == 4 {
			return []int32{int32(id[0]), int32(id[1]), int32(id[2]), int32(id[3])}, true
		}
	case []int32:
		if len(id) == 4 {
			return append([]int32(nil), id...), true
		}
	case nbt.List:
		if len(id.Items) != 4 {
			return nil, false
		}
		words := make([]int32, 4)
		for i, v := range id.Items {
			n, ok := nbtCodecInt(v)
			if !ok {
				return nil, false
			}
			words[i] = n
		}
		return words, true
	}
	return nil, false
}

func testProfileProperties(value any) (nbt.List, bool) {
	var props []any
	switch raw := value.(type) {
	case nbt.List:
		if len(raw.Items) > 16 {
			return nbt.List{}, false
		}
		for _, v := range raw.Items {
			item, _ := v.(map[string]any)
			k, keyOK := item["name"].(string)
			val, valueOK := item["value"].(string)
			if !keyOK || !valueOK || javaStringLength(k) > 64 || javaStringLength(val) > 32767 {
				return nbt.List{}, false
			}
			prop := map[string]any{"name": k, "value": val}
			if rawSig, present := item["signature"]; present {
				sig, ok := rawSig.(string)
				if !ok || javaStringLength(sig) > 1024 {
					return nbt.List{}, false
				}
				prop["signature"] = sig
			}
			props = append(props, prop)
		}
	case map[string]any:
		// The map form only requires string lists. The stricter bounds
		// apply when serializing its expansion back to the list form.
		for _, key := range nbt.OrderedKeys(raw) {
			list, ok := raw[key].(nbt.List)
			if !ok {
				return nbt.List{}, false
			}
			for _, v := range list.Items {
				text, ok := v.(string)
				if !ok {
					return nbt.List{}, false
				}
				props = append(props, map[string]any{"name": key, "value": text})
			}
		}
	default:
		return nbt.List{}, false
	}
	return nbt.List{Elem: nbt.TagCompound, Items: props}, true
}

// Hover stacks carry a patch against an item, including removals.
// Resolve aliases before combining the two sides of a patch.
func testHoverPatch(fields map[string]any) (map[string]any, bool) {
	registry := builtinDomain(ProtocolVersion, "minecraft:data_component_type")
	out := make(map[string]any, len(fields))
	for raw, value := range fields {
		key, remove := strings.CutPrefix(raw, "!")
		if !validJavaIdentifier(key) {
			return nil, false
		}
		name := componentResourceID(key)
		if _, ok := registry.byName[name]; !ok {
			return nil, false
		}
		if remove {
			if _, ok := value.(map[string]any); !ok {
				return nil, false
			}
			name = "!" + name
			if _, duplicate := out[name]; duplicate {
				return nil, false
			}
			out[name] = map[string]any{}
			continue
		}
		if _, duplicate := out[name]; duplicate {
			return nil, false
		}
		v, ok := testHoverValue(name, value)
		if !ok {
			return nil, false
		}
		out[name] = v
	}
	for key := range out {
		if name, remove := strings.CutPrefix(key, "!"); remove {
			delete(out, name)
		}
	}
	return out, true
}

func testHoverValue(key string, value any) (any, bool) {
	switch key {
	case "minecraft:custom_name", "minecraft:item_name":
		return testMessageContent(value)
	case "minecraft:lore":
		list, ok := value.(nbt.List)
		if !ok || len(list.Items) > 256 {
			return nil, false
		}
		if len(list.Items) == 0 {
			return nbt.List{Items: []any{}}, true
		}
		return testMessageList(list, false)
	case "minecraft:custom_data":
		switch raw := value.(type) {
		case string:
			compound, problem := itemCustomDataValue(&snbtTag{kind: snbtString, str: raw}, false)
			return compound, problem == ""
		case map[string]any:
			return cloneNBTValue(raw), true
		default:
			return nil, false
		}
	case "minecraft:profile":
		return playerProfileFields(value)
	case "minecraft:damage", "minecraft:repair_cost", "minecraft:max_damage", "minecraft:max_stack_size":
		n, ok := nbtCodecInt(value)
		if !ok || n < 0 {
			return nil, false
		}
		if key == "minecraft:max_stack_size" && (n == 0 || n > 99) || key == "minecraft:max_damage" && n == 0 {
			return nil, false
		}
		return n, true
	case "minecraft:unbreakable":
		_, ok := value.(map[string]any)
		return map[string]any{}, ok
	case "minecraft:rarity":
		return value, value == "common" || value == "uncommon" || value == "rare" || value == "epic"
	case "minecraft:enchantment_glint_override":
		return componentNumericFlag(value)
	case "minecraft:item_model":
		id, ok := value.(string)
		if !ok || !validJavaIdentifier(id) {
			return nil, false
		}
		return componentResourceID(id), true
	}
	return cloneNBTValue(value), true
}
