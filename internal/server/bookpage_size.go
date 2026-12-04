package server

import (
	"bytes"
	"encoding/json"
	"slices"
	"unicode/utf16"

	"mc-go/internal/nbt"
)

const writtenBookPageLimit = 32767

// writtenBookPageFits checks the compact JSON component length in UTF-16
// units. Network NBT and the saved SNBT have different sizes.
func writtenBookPageFits(value any) bool {
	var jsonBody bytes.Buffer
	encoder := json.NewEncoder(&jsonBody)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(bookPageJSONValue(value)); err != nil {
		return true
	}
	units := -1 // Encoder ends the value with one newline.
	for _, r := range jsonBody.String() {
		units += utf16.RuneLen(r)
		if units > writtenBookPageLimit {
			return false
		}
	}
	return true
}

// bookPageJSONValue bridges the component's typed NBT tree to JSON. Its
// homogeneous NBT list may wrap literals alongside compound components.
func bookPageJSONValue(value any) any {
	switch v := value.(type) {
	case nbt.List:
		items := make([]any, len(v.Items))
		for i, item := range v.Items {
			items[i] = bookPageJSONValue(componentListItem(item))
		}
		return items
	case map[string]any:
		object := make(map[string]any, len(v))
		for name, field := range v {
			if slices.Contains(componentStyleFlags[:], name) {
				if flag, ok := componentNumericFlag(field); ok {
					object[name] = flag != 0
					continue
				}
			}
			object[name] = bookPageJSONValue(field)
		}
		return object
	case []byte:
		values := make([]int8, len(v))
		for i, b := range v {
			values[i] = int8(b)
		}
		return values
	default:
		return value
	}
}
