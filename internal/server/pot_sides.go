package server

import (
	"fmt"
	"strings"

	"mc-go/internal/world"
)

const (
	potComponent  = "minecraft:pot_decorations"
	plainPotSides = "brick,brick,brick,brick"
)

// A short list describes the first sides in back, left, right, front
// order. The component accepts any registered item, including air.
func potSides(parts []string) string {
	var sides = [4]string{"brick", "brick", "brick", "brick"}
	copy(sides[:], parts)
	return strings.Join(sides[:], ",")
}

func parsePotSides(tag *snbtTag) (string, string) {
	if tag.kind != snbtList {
		return "", "Not a list: " + snbtCanon(tag)
	}
	if len(tag.items) > 4 {
		return "", fmt.Sprintf("List is too long: %d, expected range [0-4]", len(tag.items))
	}
	var problems, parts []string
	for _, item := range tag.items {
		if problem := componentIdentifierFailure(snbtToValue(item)); problem != "" {
			problems = append(problems, problem)
			continue
		}
		key := componentResourceID(item.str)
		name := strings.TrimPrefix(key, "minecraft:")
		if _, ok := world.ItemID(name); !ok {
			problems = append(problems, "Unknown registry key in ResourceKey[minecraft:root / minecraft:item]: "+key)
			continue
		}
		parts = append(parts, name)
	}
	if len(problems) > 0 {
		return "", strings.Join(problems, "; ")
	}
	return potSides(parts), ""
}

// Apply the prototype only to actual stacks. A component stored in a
// container template keeps explicit defaults and explicit removals.
func (it *ItemStack) normalizePotSides() {
	if it.PotDeco == "" && !it.PotDecoRemoved {
		return
	}
	implicit := defaultItemComponent(it.ID, potComponent)
	if it.PotDeco != "" {
		it.PotDecoRemoved = false
		if implicit && it.PotDeco == plainPotSides {
			it.PotDeco = ""
		}
	} else if !implicit {
		it.PotDecoRemoved = false
	}
}

func validPotSides(value string) bool {
	for i := range 4 {
		name, rest, more := strings.Cut(value, ",")
		if _, ok := world.ItemID(name); !ok || more != (i < 3) {
			return false
		}
		value = rest
	}
	return true
}
