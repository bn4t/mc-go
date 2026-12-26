package server

import (
	"fmt"
	"strings"

	"mc-go/internal/nbt"
)

func profileTextProblem(tag *snbtTag, limit int) string {
	if tag.kind != snbtString {
		return "Not a string"
	}
	if n := javaStringLength(tag.str); n > limit {
		return fmt.Sprintf("String \"%s\" is too long: %d, expected range [0-%d]", tag.str, n, limit)
	}
	return ""
}

func profileNameProblem(tag *snbtTag) string {
	if tag == nil {
		return ""
	}
	if detail := profileTextProblem(tag, 16); detail != "" {
		return detail
	}
	if strings.ContainsFunc(tag.str, func(ch rune) bool { return ch < 33 || ch > 126 }) {
		return "Player name contained disallowed characters: '" + tag.str + "'"
	}
	return ""
}

func profileIDProblem(tag *snbtTag) string {
	if tag == nil {
		return ""
	}
	if tag.kind != snbtList {
		return "Not a list"
	}
	for _, v := range tag.items {
		if v.kind != snbtNumber {
			return "Some elements are not ints: " + snbtCanon(tag)
		}
	}
	if len(tag.items) != 4 {
		return "Input is not a list of 4 ints"
	}
	return ""
}

func profilePropertiesProblem(t *snbtTag) string {
	if t == nil {
		return ""
	}
	var problems []string
	switch t.kind {
	case snbtList:
		if len(t.items) > 16 {
			return fmt.Sprintf("List is too long: %d, expected range [0-16]", len(t.items))
		}
		for _, entry := range t.items {
			if entry.kind != snbtCompound {
				problems = append(problems, "Not a map: "+snbtCanon(entry))
				continue
			}
			for _, key := range []struct {
				name  string
				limit int
			}{{"signature", 1024}, {"value", 32767}, {"name", 64}} {
				tag := entry.vals[key.name]
				if tag == nil {
					if key.name != "signature" {
						problems = append(problems, "No key "+key.name+" in MapLike["+snbtCanon(entry)+"]")
					}
				} else if detail := profileTextProblem(tag, key.limit); detail != "" {
					problems = append(problems, detail)
				}
			}
		}
	case snbtCompound:
		raw := snbtToValue(t).(map[string]any)
		missed := &snbtTag{kind: snbtCompound, vals: map[string]*snbtTag{}}
		total := 0
		for _, key := range nbt.OrderedKeys(raw) {
			value := t.vals[key]
			if value.kind != snbtList {
				missed.vals[key] = value
				problems = append(problems, "Not a list: "+snbtCanon(value))
				continue
			}
			for _, v := range value.items {
				total++
				if v.kind != snbtString {
					missed.vals[key] = value
					problems = append(problems, "Not a string")
				}
			}
		}
		if len(missed.vals) > 0 {
			return strings.Join(problems, "; ") + " missed input: " + snbtCanon(missed)
		}
		if total > 16 {
			return fmt.Sprintf("List is too long: %d, expected range [0-16]", total)
		}
	default:
		raw := snbtCanon(t)
		return "Failed to parse either. First: Not a map: " + raw + "; Second: Not a list: " + raw
	}
	return strings.Join(problems, "; ")
}

// A profile accepts a partial record, a complete record or a short
// name. An invalid record reports the errors for both record forms.
func itemProfileProblem(t *snbtTag) string {
	if t.kind != snbtCompound {
		return "Failed to parse either. First: Not a map: " + snbtCanon(t) + "; Second: " + profileNameProblem(t)
	}
	var problems []string
	add := func(s string) {
		if s != "" {
			problems = append(problems, s)
		}
	}
	if model := t.vals["model"]; model != nil {
		if model.kind != snbtString {
			add("Not a string")
		} else if model.str != "wide" && model.str != "slim" {
			add("Unknown element name:" + model.str)
		}
	}
	for _, key := range []string{"elytra", "cape", "texture"} {
		if field := t.vals[key]; field != nil {
			add(componentIdentifierFailure(snbtToValue(field)))
		}
	}
	props := profilePropertiesProblem(t.vals["properties"])
	name := profileNameProblem(t.vals["name"])
	id := profileIDProblem(t.vals["id"])
	if props == "" && name == "" && id == "" {
		if len(problems) == 0 {
			return "Invalid player profile"
		}
		return strings.Join(problems, "; ")
	}
	add(props)
	add(id)
	add(name)
	add(props)
	raw := snbtCanon(t)
	if v := t.vals["id"]; v != nil && v.kind == snbtList && v.str != "" {
		raw = strings.Replace(raw, "id:"+snbtCanon(v), "id:"+snbtCompact(snbtToValue(v)), 1)
	}
	if t.vals["name"] == nil {
		add("No key name in MapLike[" + raw + "]")
	} else {
		add(name)
	}
	if t.vals["id"] == nil {
		add("No key id in MapLike[" + raw + "]")
	} else {
		add(id)
	}
	return "Failed to parse either. First: " + strings.Join(problems, "; ") + "; Second: Not a string"
}
