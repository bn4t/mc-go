package server

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
)

// This nonempty representation distinguishes an explicitly empty component
// from an absent name in the existing comparable item and entity records.
const emptyStoredComponent = `{text:""}`

// A resource location with an empty namespace uses the default namespace,
// just like an unqualified location. This does not validate malformed IDs.
func componentResourceID(id string) string {
	if strings.HasPrefix(id, ":") {
		return "minecraft" + id
	}
	return normalizeID(id)
}

var componentStyleFlags = [...]string{"bold", "italic", "underlined", "strikethrough", "obfuscated"}

// Style-flag decoding requires a numeric NBT tag. Nonfinite numeric values
// are left to the existing normalization path rather than classified as a
// different tag type.
func componentFlagIsNumeric(value any) bool {
	switch value.(type) {
	case int8, int16, int32, int64, float32, float64:
		return true
	default:
		return false
	}
}

// Finite numeric style values represent false at zero and true otherwise.
func componentNumericFlag(value any) (int8, bool) {
	var number float64
	switch n := value.(type) {
	case int8:
		number = float64(n)
	case int16:
		number = float64(n)
	case int32:
		number = float64(n)
	case int64:
		number = float64(n)
	case float32:
		number = float64(n)
	case float64:
		number = n
	default:
		return 0, false
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}
	if number != 0 {
		return 1, true
	}
	return 0, true
}

// Shadow vectors can arrive as NBT lists or primitive numeric arrays.
func componentShadowItems(value any) ([]any, bool) {
	switch v := value.(type) {
	case nbt.List:
		return v.Items, true
	case []byte:
		items := make([]any, len(v))
		for i, n := range v {
			items[i] = int8(n)
		}
		return items, true
	case []int32:
		items := make([]any, len(v))
		for i, n := range v {
			items[i] = n
		}
		return items, true
	case []int64:
		items := make([]any, len(v))
		for i, n := range v {
			items[i] = n
		}
		return items, true
	default:
		return nil, false
	}
}

// The component codec accepts a four-number RGBA shadow as an alternative
// to a packed ARGB integer. Channels are floored and retain their low byte.
func componentShadowVector(value any) (int32, bool) {
	items, ok := componentShadowItems(value)
	if !ok || len(items) != 4 {
		return 0, false
	}
	var channels [4]uint32
	for i, item := range items {
		value, ok := nbtFloat(componentListItem(item))
		if !ok {
			return 0, false
		}
		scaled := math.Floor(float64(value * 255))
		var channel int32
		switch {
		case math.IsNaN(scaled):
			channel = 0
		case scaled >= math.MaxInt32:
			channel = math.MaxInt32
		case scaled <= math.MinInt32:
			channel = math.MinInt32
		default:
			channel = int32(scaled)
		}
		channels[i] = uint32(byte(channel))
	}
	return int32(channels[3]<<24 | channels[0]<<16 | channels[1]<<8 | channels[2]), true
}

// Numeric scalar shadows use the tag's integer conversion, including Java's
// saturating float-to-int conversion and low 32 bits for a long.
func componentShadowScalar(value any) (int32, bool) {
	var f float64
	switch v := value.(type) {
	case float32:
		f = float64(v)
	case float64:
		f = v
	default:
		return nbtInt32(value)
	}
	switch {
	case math.IsNaN(f):
		return 0, true
	case f >= math.MaxInt32:
		return math.MaxInt32, true
	case f <= math.MinInt32:
		return math.MinInt32, true
	default:
		return int32(f), true
	}
}

// Shadow decoding reports a partial result when at least four numeric
// channels were decoded, which changes the enclosing error text.
func componentShadowFailure(value any) string {
	if _, ok := componentShadowScalar(value); ok {
		return ""
	}
	items, ok := componentShadowItems(value)
	if !ok {
		raw := componentSNBT(value)
		if tag, end, err := parseSNBTTag(raw, 0); err == nil && end == len(raw) {
			raw = snbtCanon(tag)
		}
		return "Failed to parse either. First: Not a number; Second: Not a list: " + raw
	}
	var failures []string
	numeric := 0
	for _, item := range items {
		if _, ok := nbtFloat(componentListItem(item)); ok {
			numeric++
		} else {
			failures = append(failures, "Not a number")
		}
	}
	if numeric != 4 {
		failures = append(failures, "Input is not a list of 4 elements")
	}
	if len(failures) == 0 {
		return ""
	}
	message := strings.Join(failures, "; ")
	if numeric < 4 {
		return "Failed to parse either. First: Not a number; Second: " + message
	}
	return message
}

// NBT represents a mixed list with empty-key wrappers for its non-compounds.
// Component-list and numeric-list codecs consume the wrapped value, not the
// wrapper compound. Other fields, such as item-hover custom data, keep it.
func componentListItem(item any) any {
	if wrapper, ok := item.(map[string]any); ok && len(wrapper) == 1 {
		if wrapped, ok := wrapper[""]; ok {
			return wrapped
		}
	}
	return item
}

// normalizedComponentList preserves the component codec's homogeneous NBT
// list, wrapping literals when another component is a compound.
func normalizedComponentList(list nbt.List) (nbt.List, bool) {
	if len(list.Items) == 0 {
		return list, true
	}
	items := make([]any, 0, len(list.Items))
	compound := false
	for _, item := range list.Items {
		item = normalizedComponentNBT(componentListItem(item))
		switch item.(type) {
		case string:
		case map[string]any:
			compound = true
		default:
			return list, false
		}
		items = append(items, item)
	}
	kind := byte(nbt.TagString)
	if compound {
		kind = nbt.TagCompound
		for i, item := range items {
			if text, ok := item.(string); ok {
				items[i] = map[string]any{"": text}
			}
		}
	}
	return nbt.List{Elem: kind, Items: items}, true
}

type componentFailure struct {
	message     string
	codec       bool
	missedInput map[string]any
	noValue     bool
}

func (*componentFailure) Error() string { return "invalid component" }

const emptyComponentListMessage = "Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []"

// A sequence may itself be empty (for example, translation arguments or item
// lore); an empty component list produces no value. The tested malformed text
// compound still yields partial content, affecting its enclosing diagnostic.
func componentListMembersFailure(list nbt.List) (*componentFailure, bool) {
	var result *componentFailure
	hasValue := false
	for _, child := range list.Items {
		child = componentListItem(child)
		failure := componentInvalid(child)
		if failure == nil {
			hasValue = true
			continue
		}
		_, compound := child.(map[string]any)
		hasValue = hasValue || !failure.noValue || compound
		if result == nil {
			result = failure
		} else if result.noValue && failure.noValue {
			result.message += "; " + failure.message
		}
	}
	return result, hasValue
}

// Validate measured list shapes and style fields in component-valued positions
// without treating item-hover custom data as a component.
func componentInvalid(value any) *componentFailure {
	switch v := value.(type) {
	case nbt.List:
		if len(v.Items) == 0 {
			return &componentFailure{message: emptyComponentListMessage, noValue: true}
		}
		if failure, hasValue := componentListMembersFailure(v); failure != nil {
			if !hasValue {
				failure.message = "Failed to parse either. First: Failed to parse either. First: Not a string; Second: " + failure.message + "; List must have contents; Second: Not a map: " + componentSNBT(v)
				failure.noValue = true
			} else {
				failure.noValue = false
			}
			return failure
		}
	case map[string]any:
		if color, present := v["color"]; present {
			if message := componentColorFailure(color); message != "" {
				return &componentFailure{message: message}
			}
		}
		if shadow, present := v["shadow_color"]; present {
			if message := componentShadowFailure(shadow); message != "" {
				return &componentFailure{message: message}
			}
		}
		if font, present := v["font"]; present {
			if message := componentFontFailure(font); message != "" {
				return &componentFailure{message: message}
			}
		}
		for _, field := range componentStyleFlags {
			if flag, present := v[field]; present && !componentFlagIsNumeric(flag) {
				return &componentFailure{message: "Not a number"}
			}
		}
		if extra, ok := v["extra"].(nbt.List); ok {
			if len(extra.Items) == 0 {
				return &componentFailure{}
			}
			if failure, hasValue := componentListMembersFailure(extra); failure != nil {
				if !hasValue {
					failure.message += "; List must have contents"
				}
				failure.noValue = false
				return failure
			}
		}
		if _, translates := v["translate"].(string); translates {
			if with, ok := v["with"].(nbt.List); ok {
				if failure, _ := componentListMembersFailure(with); failure != nil {
					return &componentFailure{codec: true}
				}
			}
		}
		if _, selector := v["selector"].(string); selector && componentInvalid(v["separator"]) != nil {
			return &componentFailure{codec: true}
		}
		if hover, ok := v["hover_event"].(map[string]any); ok {
			switch hover["action"] {
			case "show_text":
				return componentInvalid(hover["value"])
			case "show_entity":
				return componentInvalid(hover["name"])
			case "show_item":
				if components, ok := hover["components"].(map[string]any); ok {
					for _, key := range nbt.OrderedKeys(components) {
						var failure *componentFailure
						switch componentResourceID(key) {
						case "minecraft:custom_name", "minecraft:item_name":
							failure = componentInvalid(components[key])
						case "minecraft:lore":
							if lore, ok := components[key].(nbt.List); ok {
								failure, _ = componentListMembersFailure(lore)
							}
						}
						if failure != nil {
							failure.missedInput = components
							return failure
						}
					}
				}
			}
		}
	}
	return nil
}

// Named text colors are the sixteen formatting colors, not the reset code.
// Hex input uses signed 32-bit parsing before the RGB range check.
func componentColorFailure(value any) string {
	color, ok := value.(string)
	if !ok {
		return "Not a string"
	}
	if strings.HasPrefix(color, "#") {
		rgb, err := strconv.ParseInt(color[1:], 16, 32)
		if err != nil {
			return "Invalid color value: " + color
		}
		if rgb < 0 || rgb > 0xffffff {
			return "Color value out of range: " + color
		}
		return ""
	}
	if _, ok := chatFormattingName[color]; !ok {
		return "Invalid color name: " + color
	}
	return ""
}

// Font identifiers permit an empty path and default an empty namespace to
// minecraft. Report namespace and path failures in the measured codec form.
func componentFontFailure(value any) string {
	font, ok := value.(string)
	if !ok {
		return "Not a string"
	}
	id := componentResourceID(font)
	if _, ok := reslocID(id); ok {
		return ""
	}
	namespace, _, _ := strings.Cut(id, ":")
	if _, ok := reslocID(namespace + ":"); !ok {
		return "Not a valid resource location: " + font + " Non [a-z0-9_.-] character in namespace of identifier: " + id
	}
	return "Not a valid resource location: " + font + " Non [a-z0-9/._-] character in path of location: " + id
}

// Entity NBT loading retains the partial text component when a measured
// invalid style fails. A shadow list can itself have a partial four-channel
// result; item-command and slot decoding instead reject the failure.
func entityComponentPartialStyles(value any) any {
	switch v := value.(type) {
	case map[string]any:
		result := maps.Clone(v)
		if color, present := v["color"]; present && componentColorFailure(color) != "" {
			delete(result, "color")
		}
		if shadow, present := v["shadow_color"]; present && componentShadowFailure(shadow) != "" {
			var numeric []any
			if items, ok := componentShadowItems(shadow); ok {
				for _, item := range items {
					item = componentListItem(item)
					if _, ok := nbtFloat(item); ok {
						numeric = append(numeric, item)
					}
				}
			}
			if len(numeric) >= 4 {
				if packed, ok := componentShadowVector(nbt.List{Items: numeric[:4]}); ok {
					result["shadow_color"] = packed
				}
			} else {
				delete(result, "shadow_color")
			}
		}
		if font, present := v["font"]; present && componentFontFailure(font) != "" {
			delete(result, "font")
		}
		for _, field := range componentStyleFlags {
			if flag, present := v[field]; present && !componentFlagIsNumeric(flag) {
				delete(result, field)
			}
		}
		if extra, ok := v["extra"].(nbt.List); ok {
			items := make([]any, len(extra.Items))
			for i, child := range extra.Items {
				items[i] = entityComponentPartialStyles(child)
			}
			result["extra"] = nbt.List{Elem: extra.Elem, Items: items}
		}
		return result
	case nbt.List:
		items := make([]any, len(v.Items))
		for i, child := range v.Items {
			items[i] = entityComponentPartialStyles(child)
		}
		return nbt.List{Elem: v.Elem, Items: items}
	default:
		return value
	}
}

// normalizedComponentNBT renders a component list as its first component
// with the remaining components appended as siblings. Mixed sibling types
// use the NBT empty-key wrapper so the list remains homogeneous.
func normalizedComponentNBT(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 1 {
			if text, ok := v["text"].(string); ok {
				return text
			}
		}
		var result map[string]any
		shadow, shadowOK := componentShadowScalar(v["shadow_color"])
		if !shadowOK {
			shadow, shadowOK = componentShadowVector(v["shadow_color"])
		}
		if shadowOK {
			result = maps.Clone(v)
			result["shadow_color"] = shadow
		}
		// Serialize numeric style flags as canonical boolean bytes.
		for _, field := range componentStyleFlags {
			if flag, ok := componentNumericFlag(v[field]); ok && v[field] != flag {
				if result == nil {
					result = maps.Clone(v)
				}
				result[field] = flag
			}
		}
		// Valid numeric RGB colors are serialized as six uppercase digits.
		// Leave unmodeled or invalid strings unchanged until codec validation.
		if color, ok := v["color"].(string); ok && strings.HasPrefix(color, "#") {
			if rgb, err := strconv.ParseInt(color[1:], 16, 32); err == nil && rgb >= 0 && rgb <= 0xffffff {
				if result == nil {
					result = maps.Clone(v)
				}
				result["color"] = fmt.Sprintf("#%06X", rgb)
			}
		}
		if font, ok := v["font"].(string); ok {
			if result == nil {
				result = maps.Clone(v)
			}
			result["font"] = componentResourceID(font)
		}
		for _, field := range []string{"with", "extra"} {
			if list, ok := v[field].(nbt.List); ok {
				if field == "with" && len(list.Items) == 0 {
					if _, translates := v["translate"].(string); translates {
						if result == nil {
							result = maps.Clone(v)
						}
						delete(result, field)
						continue
					}
				}
				normalized, ok := normalizedComponentList(list)
				if !ok {
					continue
				}
				if result == nil {
					result = maps.Clone(v)
				}
				result[field] = normalized
			}
		}
		_, selector := v["selector"].(string)
		_, nbtContent := v["nbt"].(string)
		// Unlike optional style flags, NBT interpretation defaults to false
		// and is omitted from the encoded component in that case.
		if nbtContent {
			if flag, ok := componentNumericFlag(v["interpret"]); ok {
				if result == nil {
					result = maps.Clone(v)
				}
				if flag == 0 {
					delete(result, "interpret")
				} else {
					result["interpret"] = flag
				}
			}
		}
		if selector || nbtContent {
			if separator, present := v["separator"]; present {
				if result == nil {
					result = maps.Clone(v)
				}
				// The measured NBT-content codec drops this malformed optional
				// separator, while a selector rejects the same component.
				if nbtContent && !selector && componentInvalid(separator) != nil {
					delete(result, "separator")
				} else {
					result["separator"] = normalizedComponentNBT(separator)
				}
			}
		}
		if hover, ok := v["hover_event"].(map[string]any); ok {
			field := ""
			switch hover["action"] {
			case "show_text":
				field = "value"
			case "show_entity":
				field = "name"
			}
			if field != "" {
				event := maps.Clone(hover)
				changed := false
				if text, present := hover[field]; present {
					event[field] = normalizedComponentNBT(text)
					changed = true
				}
				if hover["action"] == "show_entity" {
					if id, ok := hover["id"].(string); ok {
						event["id"] = componentResourceID(id)
						changed = true
					}
				}
				if changed {
					if result == nil {
						result = maps.Clone(v)
					}
					result["hover_event"] = event
				}
			}
			if hover["action"] == "show_item" {
				event := maps.Clone(hover)
				if id, ok := event["id"].(string); ok {
					event["id"] = componentResourceID(id)
				}
				if components, ok := hover["components"].(map[string]any); ok {
					normalized := make(map[string]any, len(components))
					for key, value := range components {
						canonical := componentResourceID(key)
						if strings.HasPrefix(key, "!") {
							canonical = "!" + componentResourceID(strings.TrimPrefix(key, "!"))
						}
						if _, exists := normalized[canonical]; exists {
							// Duplicate aliases require codec validation rather than
							// nondeterministically choosing one map entry.
							normalized = nil
							break
						}
						normalized[canonical] = value
					}
					for _, key := range []string{"minecraft:custom_name", "minecraft:item_name"} {
						if text, present := normalized[key]; present {
							normalized[key] = normalizedComponentNBT(text)
						}
					}
					if lore, ok := normalized["minecraft:lore"].(nbt.List); ok {
						if lines, ok := normalizedComponentList(lore); ok {
							normalized["minecraft:lore"] = lines
						}
					}
					if normalized != nil {
						event["components"] = normalized
					}
				}
				if result == nil {
					result = maps.Clone(v)
				}
				result["hover_event"] = event
			}
		}
		if result != nil {
			return result
		}
		return v
	case nbt.List:
		if len(v.Items) == 0 {
			return v
		}
		first := normalizedComponentNBT(componentListItem(v.Items[0]))
		if len(v.Items) == 1 {
			return first
		}
		var result map[string]any
		switch first := first.(type) {
		case string:
			result = map[string]any{"text": first}
		case map[string]any:
			result = make(map[string]any, len(first)+1)
			for key, child := range first {
				result[key] = child
			}
		default:
			return v
		}
		var siblings []any
		if old, ok := result["extra"]; ok {
			list, ok := old.(nbt.List)
			if !ok {
				return v
			}
			siblings = append(siblings, list.Items...)
		}
		siblings = append(siblings, v.Items[1:]...)
		normalized, ok := normalizedComponentList(nbt.List{Items: siblings})
		if !ok {
			return v
		}
		result["extra"] = normalized
		return result
	}
	return value
}

// componentSNBT is an internal, lossless bridge from modeled component NBT to
// its parser input. A bare string is safe only if parsing it yields that same
// string; numbers, booleans and namespace identifiers require quotes. Public
// /data presentation retains its existing formatting independently.
func componentSNBT(value any) string {
	var out strings.Builder
	var quoted func(string)
	quoted = func(text string) {
		out.WriteByte('"')
		for i := 0; i < len(text); i++ {
			if text[i] == '"' || text[i] == '\\' {
				out.WriteByte('\\')
			}
			out.WriteByte(text[i])
		}
		out.WriteByte('"')
	}
	var write func(any)
	write = func(value any) {
		switch v := value.(type) {
		case string:
			parsed, end, err := parseSNBTTag(v, 0)
			if err == nil && end == len(v) && parsed.kind == snbtString && parsed.str == v {
				out.WriteString(v)
			} else {
				quoted(v)
			}
		case map[string]any:
			out.WriteByte('{')
			for i, key := range nbt.OrderedKeys(v) {
				if i > 0 {
					out.WriteByte(',')
				}
				if strings.Contains(key, ":") {
					quoted(key)
				} else {
					writeSNBTString(&out, key)
				}
				out.WriteByte(':')
				write(v[key])
			}
			out.WriteByte('}')
		case nbt.List:
			out.WriteByte('[')
			for i, child := range v.Items {
				if i > 0 {
					out.WriteByte(',')
				}
				write(child)
			}
			out.WriteByte(']')
		default:
			writeSNBTCompact(&out, value)
		}
	}
	write(value)
	return out.String()
}
