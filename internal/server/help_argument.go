package server

import (
	"strconv"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
)

// Help only needs a parse. It must never resolve the supplied targets,
// run the command, or report a syntax error from the topic itself.
func (s *Server) helpArgument(b commandBranch, topic string, start, end int) (int, bool) {
	word := topic[start:end]
	switch b.parser {
	case "minecraft:block_pos", "minecraft:vec3", "minecraft:column_pos", "minecraft:vec2", "minecraft:rotation":
		return helpCoordinates(b.parser, topic, start, end)
	case "minecraft:entity":
		if !strings.HasPrefix(word, "@") {
			return end, !strings.ContainsAny(word, "^~")
		}
		spec, bad := parseSelector(word, 0)
		if bad != nil {
			return 0, false
		}
		var flags byte
		if len(b.properties) > 0 {
			flags = b.properties[0]
		}
		return end, (flags&1 == 0 || spec.singleMaxRes() <= 1) && (flags&2 == 0 || spec.playersOnly())
	case "minecraft:block_state", "minecraft:block_predicate":
		if b.parser == "minecraft:block_predicate" && strings.HasPrefix(word, "#") {
			_, bad := parseBlockTagPredicate(word, 0)
			return end, bad == nil
		}
		_, _, _, bad := parseCommandBlockState(word, 0)
		return end, bad == nil
	case "minecraft:item_stack":
		name, _, _ := strings.Cut(word, "[")
		if !validJavaIdentifier(name) {
			return 0, false
		}
		_, _, ok := s.parseItemStack([]string{word}, 1)
		return end, ok
	case "minecraft:item_slot":
		_, ok := parseItemSlot(word)
		return end, ok
	case "minecraft:int_range":
		lo, hi, ok := parseRandomCommandRange(word)
		return end, ok && lo <= hi
	case "minecraft:time":
		min, err := protocol.NewPacketReader(b.properties).Int()
		ticks, problem, _ := functionScheduleTime(word)
		return end, err == nil && problem == "" && ticks >= min
	case "minecraft:gamemode":
		_, ok := parseGameMode(word)
		return end, ok
	case "minecraft:resource":
		return end, helpResource(b, word)
	case "minecraft:resource_location":
		return end, validJavaIdentifier(word)
	case "brigadier:integer", "brigadier:long", "brigadier:double", "brigadier:float":
		return end, helpNumber(b, word)
	case "brigadier:bool":
		return end, word == "true" || word == "false"
	case "minecraft:message":
		return len(topic), true
	}
	return end, true
}

func helpCoordinates(parser, topic string, start, end int) (int, bool) {
	width := 2
	if parser == "minecraft:block_pos" || parser == "minecraft:vec3" {
		width = 3
	}
	words := []string{topic[start:end]}
	for len(words) < width {
		a, z := nextCommandArg(topic, end)
		if a != end+1 || a == z || z < len(topic) && topic[z] != ' ' {
			return 0, false
		}
		words = append(words, topic[a:z])
		end = z
	}
	if width == 2 {
		words = append(words, "0")
	}
	if strings.HasPrefix(words[0], "^") {
		return end, width == 3 && validateLocalTriple(words, 0) == nil
	}
	_, bad := parseWorldPosition(words, 0, [3]float64{}, parser == "minecraft:block_pos" || parser == "minecraft:column_pos")
	return end, bad == nil
}

func helpResource(b commandBranch, word string) bool {
	if !validJavaIdentifier(word) {
		return false
	}
	registry, err := protocol.NewPacketReader(b.properties).String()
	if err != nil {
		return false
	}
	id := componentResourceID(word)
	name := strings.TrimPrefix(id, "minecraft:")
	switch registry {
	case "minecraft:world_clock":
		_, ok := worldClockID(id)
		return ok
	case "minecraft:timeline":
		_, ok := builtinTimelinePeriod(id)
		return ok
	case "minecraft:entity_type":
		_, ok := EntityTypeID(name)
		return ok
	case "minecraft:mob_effect":
		_, ok := MobEffectID(name)
		return ok
	case "minecraft:enchantment":
		_, ok := data.Enchantments[name]
		return ok
	}
	return true
}

// The bounds in the advertised tree have the same type as the parser.
func helpNumber(b commandBranch, word string) bool {
	if commandNumberPrefix(word) != word {
		return false
	}
	r := protocol.NewPacketReader(b.properties)
	flags, err := r.Byte()
	if err != nil {
		return false
	}
	switch b.parser {
	case "brigadier:integer":
		v, err := strconv.ParseInt(word, 10, 32)
		return err == nil && withinHelpBounds(int32(v), flags, r.Int)
	case "brigadier:long":
		v, err := strconv.ParseInt(word, 10, 64)
		return err == nil && withinHelpBounds(v, flags, r.Long)
	case "brigadier:float":
		v, err := strconv.ParseFloat(word, 32)
		return err == nil && withinHelpBounds(float32(v), flags, r.Float)
	default:
		v, err := strconv.ParseFloat(word, 64)
		return err == nil && withinHelpBounds(v, flags, r.Double)
	}
}

func withinHelpBounds[T int32 | int64 | float32 | float64](value T, flags byte, read func() (T, error)) bool {
	if flags&1 != 0 {
		min, err := read()
		if err != nil || value < min {
			return false
		}
	}
	if flags&2 != 0 {
		max, err := read()
		if err != nil || value > max {
			return false
		}
	}
	return true
}
