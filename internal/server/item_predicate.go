package server

import (
	"reflect"
	"slices"
	"strings"

	"mc-go/internal/world"
)

// Each comma starts a new requirement. The alternatives in one requirement
// are joined by | and contribute a stack's count at most once.
type itemPredicate struct {
	item   int32
	groups [][]itemRequirement
}
type itemRequirement struct {
	match  func(ItemStack) bool
	negate bool
}

func itemPredicateMatch(p itemPredicate, st ItemStack) bool {
	if st.Empty() || st.ID <= 0 || p.item != 0 && p.item != st.ID {
		return false
	}
	for _, group := range p.groups {
		pass := false
		for _, alt := range group {
			if alt.match(st) != alt.negate {
				pass = true
				break
			}
		}
		if !pass {
			return false
		}
	}
	return true
}

// A selector can be separated from its optional brackets by whitespace.
// The space after the complete filter belongs to the execute chain. Keep
// raw spans for error cursors even when the filter covers two arguments.
func (s *Server) executeItemFilter(args []string, next, base int) (itemPredicate, int, *reply) {
	endArg := next + 1
	if endArg < len(args) && strings.HasPrefix(args[endArg], "[") && !strings.Contains(args[next], "[") {
		endArg++
	}
	filter := args[next]
	if endArg > next+1 {
		filter += " " + args[next+1]
	}
	var input string
	var start, end int
	if src := s.activeCommandSource; src != nil && src.input != "" {
		left, right := tokenBounds(src.input, base+next)
		if src.input[left:right] == args[next] {
			input, start, end = src.input, left, right
			if endArg > next+1 {
				_, end = nextCommandArg(input, right)
			}
			filter = input[start:end]
		}
	}
	p, bad := s.parseItemPredicate(filter, base+next)
	if bad != nil {
		if input != "" && bad.fail != nil {
			bad.fail.abs = start + bad.fail.off
			bad.fail.hasAbs = true
		}
		return p, 0, bad
	}
	if end < len(input) {
		if input[end] != ' ' {
			return p, 0, errp(errAbsCmd("command.expected.separator", end))
		}
		if end+1 == len(input) {
			return p, 0, errp(errAbsCmd("command.unknown.command", end+1))
		}
		if input[end+1] == ' ' || input[end+1] == '\t' {
			return p, 0, errp(errAbsCmd("command.unknown.argument", end+1))
		}
	}
	return p, endArg, nil
}

// Parse the selector and each value in place so a quoted comma, vertical
// bar or bracket stays inside the SNBT value. Cursor offsets refer to tok.
func (s *Server) parseItemPredicate(tok string, tokNum int) (itemPredicate, *reply) {
	p := itemPredicate{}
	pos := 0
	bad := func(key string, with ...any) *reply { return errp(errTokenOff(key, tokNum, pos, with...)) }
	take := func(c byte) bool {
		if pos >= len(tok) || tok[pos] != c {
			return false
		}
		pos++
		return true
	}
	if !take('*') {
		tag := take('#')
		prefix := idPrefix(tok[pos:])
		if prefix == "" {
			return p, bad("argument.id.invalid")
		}
		pos += len(prefix)
		name := componentResourceID(prefix)
		if tag {
			members, found := s.itemTagMembers(name)
			if !found {
				return p, bad("arguments.item.tag.unknown", name)
			}
			qualified := s.configItemTags != nil
			p.groups = append(p.groups, []itemRequirement{{match: func(it ItemStack) bool {
				key, _ := itemNameOf(it.ID)
				if qualified {
					key = "minecraft:" + key
				}
				return slices.Contains(members, key)
			}}})
		} else {
			id, found := world.ItemIDs[strings.TrimPrefix(name, "minecraft:")]
			if !found {
				return p, bad("argument.item.id.invalid", name)
			}
			if id == 0 {
				id = -1
			} // air never matches an empty slot
			p.item = id
		}
	}
	pos = snbtSkipWhitespace(tok, pos)
	if pos == len(tok) {
		return p, nil
	}
	if !take('[') {
		return p, bad("command.expected.separator")
	}
	pos = snbtSkipWhitespace(tok, pos)
	if !take(']') {
		var group []itemRequirement
		for {
			pos = snbtSkipWhitespace(tok, pos)
			neg := take('!')
			pos = snbtSkipWhitespace(tok, pos)
			prefix := idPrefix(tok[pos:])
			if prefix == "" {
				return p, bad("argument.id.invalid")
			}
			pos += len(prefix)
			key := componentResourceID(prefix)
			if _, ok := builtinDomain(ProtocolVersion, "minecraft:data_component_type").byName[key]; !ok && key != "minecraft:count" {
				return p, bad("arguments.item.component.unknown", key)
			}
			pos = snbtSkipWhitespace(tok, pos)
			var value *snbtTag
			subset := take('~')
			if subset || take('=') {
				var issue *snbtError
				value, pos, issue = parseSNBTTag(tok, pos)
				if issue != nil {
					pos = issue.pos
					return p, bad(issue.key, issue.with...)
				}
			} else if pos == len(tok) || !strings.ContainsRune(",|]", rune(tok[pos])) {
				return p, bad("argument.literal.incorrect", "=")
			}
			test, problem := compileItemRequirement(key, value, subset)
			if problem != "" {
				kind := "arguments.item.component.malformed"
				if subset {
					kind = "arguments.item.predicate.malformed"
				}
				return p, bad(kind, key, problem)
			}
			group = append(group, itemRequirement{match: test, negate: neg})
			pos = snbtSkipWhitespace(tok, pos)
			if take('|') {
				continue
			}
			p.groups = append(p.groups, group)
			group = nil
			if take(']') {
				break
			}
			if !take(',') {
				return p, bad("argument.literal.incorrect", "|")
			}
		}
	}
	if pos != len(tok) {
		return p, bad("command.expected.separator")
	}
	return p, nil
}

// Compile once per argument. A slot range can cover multiple containers
// or players, but the typed SNBT and the bounds are shared by all stacks.
func compileItemRequirement(key string, tag *snbtTag, subset bool) (func(ItemStack) bool, string) {
	if key == "minecraft:count" {
		if problem := lockRangeProblem(tag); problem != "" {
			return nil, problem
		}
		var bounds any
		if tag != nil {
			bounds = lockNumberRange(snbtToValue(tag))
		}
		return func(st ItemStack) bool { return lockRangeMatches(bounds, st.Count) }, ""
	}
	if key == itemCustomDataComponent {
		if tag == nil {
			return func(st ItemStack) bool { return st.CustomData != "" }, ""
		}
		compound, problem := itemCustomDataValue(tag, subset)
		if problem != "" {
			return nil, problem
		}
		if subset {
			return func(st ItemStack) bool { return nbtSubset(st.CustomData.compound(), compound) }, ""
		}
		exact, err := newItemCustomData(compound)
		if err != nil {
			return nil, err.Error()
		}
		return func(st ItemStack) bool { return st.CustomData == exact }, ""
	}
	if tag == nil {
		return func(st ItemStack) bool { return itemComponentPresent(st.ID, key, itemComponentsNBT(st)) }, ""
	}
	if !subset && (key == "minecraft:enchantments" || key == "minecraft:stored_enchantments") {
		want, ok := itemEnchantmentMap(tag)
		if !ok {
			return nil, "Not an enchantment map"
		}
		return func(st ItemStack) bool {
			if key == "minecraft:enchantments" {
				return st.Ench == want
			}
			return (st.StoredEnch != "" || defaultItemComponent(st.ID, key)) && st.StoredEnch == want
		}, ""
	}
	group := "components"
	if subset {
		group = "predicates"
	}
	if problem := lockFieldProblem(group, key, tag); problem != "" {
		return nil, problem
	}
	if subset && key == "minecraft:damage" {
		var damage, durability any
		if field := tag.vals["damage"]; field != nil {
			damage = lockNumberRange(snbtToValue(field))
		}
		if field := tag.vals["durability"]; field != nil {
			durability = lockNumberRange(snbtToValue(field))
		}
		return func(st ItemStack) bool {
			return st.hasDamage() && lockRangeMatches(damage, st.Damage) && lockRangeMatches(durability, st.damageLimit()-st.Damage)
		}, ""
	}
	if subset {
		if _, typed := builtinDomain(ProtocolVersion, "minecraft:data_component_predicate_type").byName[key]; !typed {
			return func(st ItemStack) bool { return itemComponentPresent(st.ID, key, itemComponentsNBT(st)) }, ""
		}
		return func(ItemStack) bool { return false }, ""
	}
	want := lockComponent(group, key, snbtToValue(tag))
	return func(st ItemStack) bool {
		switch key {
		case "minecraft:damage":
			return st.hasDamage() && st.Damage == want
		case "minecraft:max_damage":
			return st.damageLimit() > 0 && st.damageLimit() == want
		case "minecraft:max_stack_size":
			return st.Limits.MaxStackSize >= 0 && st.stackLimit() == want
		case "minecraft:rarity":
			name, _ := itemNameOf(st.ID)
			rarity := itemRarity[name]
			if rarity == "" {
				rarity = "common"
			}
			return rarity == want
		}
		got, present := itemComponentsNBT(st)[key]
		return present && reflect.DeepEqual(got, want)
	}, ""
}
