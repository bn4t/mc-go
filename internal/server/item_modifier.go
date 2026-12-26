package server

import (
	"math/rand"
	"slices"
	"strings"

	"mc-go/internal/worldgen"
)

// Decode once, even for a selector with several targets. Providers
// and conditions are evaluated anew against each target stack.
type itemModifier []itemOperation

type itemOperation struct {
	name                string
	value, lower, upper any
	add                 bool
	conditions          []itemCondition
}

type itemCondition func(*lootFillCtx) bool

func (ops itemModifier) apply(st ItemStack) (ItemStack, bool) {
	if st.Empty() {
		return ItemStack{}, false
	}
	result, applied := ops.applyInPlace(st)
	if result.Empty() {
		return ItemStack{}, applied
	}
	return result, applied
}

// A block inventory retains the original item at count zero until
// another stack replaces it. It stays absent from saves, copies and
// the wire, but a second in-place edit can increase the count again.
func (ops itemModifier) applyInPlace(st ItemStack) (ItemStack, bool) {
	if st.ID == 0 || len(ops) == 0 {
		return st, false
	}
	c := lootFillCtx{r: worldgen.NewLegacy(rand.Int63())}
	applied := false
next:
	for _, f := range ops {
		for _, test := range f.conditions {
			if !test(&c) {
				continue next
			}
		}
		switch f.name {
		case "set_count":
			n, ok := c.numInt(f.value)
			if !ok {
				continue
			}
			if f.add {
				n += max(int32(0), st.Count)
			}
			st.Count = n
		case "limit_count":
			n := max(int32(0), st.Count)
			if fixed, ok := f.value.(int32); ok {
				n = fixed
			}
			if f.lower != nil {
				v, ok := c.numInt(f.lower)
				if !ok {
					continue
				}
				n = max(n, v)
			}
			if f.upper != nil {
				v, ok := c.numInt(f.upper)
				if !ok {
					continue
				}
				n = min(n, v)
			}
			st.Count = n
		case "set_damage":
			limit, wears := st.wearLimit()
			if st.Empty() || !wears {
				continue
			}
			fraction, ok := c.numFloat(f.value)
			if !ok {
				continue
			}
			// Both the retained fraction and the new wear use single
			// precision. Retaining 0.8 of a 250-use tool leaves 49 wear.
			if f.add {
				fraction += 1 - float32(min(limit, max(0, st.Damage)))/float32(limit)
			}
			wear := (1 - min(float32(1), max(float32(0), fraction))) * float32(limit)
			st.setDamageValue(int32(min(int64(limit), int64(wear))))
		default:
			continue
		}
		applied = true
	}
	// Later operations can recover a cleared stack or reduce an
	// oversized intermediate result. Apply the slot cap only once.
	st.Count = max(0, min(st.Count, st.stackLimit()))
	return st, applied
}

// Parse the modifier on item modify or after a copy source. Check the
// registry and inline forms before looking up the source stack.
func parseItemModifier(tok string, tokNum int) (itemModifier, reply, bool) {
	if prefix := idPrefix(tok); prefix != "" {
		echo := echoItemID(prefix)
		if prefix == tok {
			return nil, errTokenEnd("argument.resource_or_id.no_such_element", tokNum,
				echo, "minecraft:item_modifier"), false
		}
		return nil, errTokenOff("argument.resource_or_id.no_such_element", tokNum,
			len(prefix), echo, "minecraft:item_modifier"), false
	}
	if strings.HasPrefix(tok, "{") {
		tag, end, err := parseSNBTCompound(tok, 0)
		if err != nil {
			return nil, snbtReply(tokNum, tok, err), false
		}
		op, issue := decodeItemOperation(tag)
		if issue.message != "" {
			msg := issue.message
			if !issue.bare {
				msg = modEither(msg, snbtCanon(tag))
			}
			if issue.pos > 0 {
				end = issue.pos
			}
			return nil, errTokenOffReply(tokNum, tok, end, msg), false
		}
		return itemModifier{op}, reply{}, true
	}
	if strings.HasPrefix(tok, "[") {
		tag, end, err := parseSNBTList(tok, 0)
		if err != nil {
			return nil, snbtReply(tokNum, tok, err), false
		}
		if end != len(tok) {
			return nil, errTokenOff("command.expected.separator", tokNum, end), false
		}
		ops, issue := decodeItemOperations(tag.items)
		if issue.message != "" {
			if issue.pos > 0 {
				end = issue.pos
			}
			return nil, errTokenOffReply(tokNum, tok, end, issue.message), false
		}
		return ops, reply{}, true
	}
	// Neither an id nor a tag: the reader reports both failures at the end of the argument.
	return nil, errTokenEnd("argument.resource_or_id.failed_to_parse", tokNum,
		`Failed to parse either. First: Not a map: "`+tok+`"; Second: Not a list: "`+tok+`"`), false
}

// modEither wraps a bare compound's modifier failure the way the real
// server's resource-or-nbt reader does: it tried the token as a
// modifier and as a list, and names both failures.
func modEither(first, canon string) string {
	return "Failed to parse either. First: " + first + "; Second: Not a list: " + canon
}

// modFunctionID resolves a modifier's function value against the loot
// function registry. It returns the failure's bare message: the caller
// wraps it for a bare compound and reports it bare for a list element.
func modFunctionID(fn *snbtTag) string {
	if fn.kind != snbtString {
		return "Not a string"
	}
	name := strings.TrimPrefix(fn.str, "minecraft:")
	if !lootFunctionTypes[name] {
		return "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_function_type]: " + fn.str
	}
	return ""
}

// modResolveID reports a modifier compound's unknown string function
// id at the value's end, which is where the real server points when the
// id read fine but the registry does not hold it. Deeper levels stay
// data: only the modifier's own compound resolves.
func modResolveID(c *snbtTag) (msg string, pos int, has bool) {
	fn, ok := c.vals["function"]
	if !ok || fn.kind != snbtString {
		return "", 0, false
	}
	if msg := modFunctionID(fn); msg != "" {
		return msg, fn.end, true
	}
	return "", 0, false
}

// Issues inside a function can carry a more specific error position.
// Some optional fields also report their error without the outer
// compound-versus-list diagnostic.
type modifierIssue struct {
	message string
	pos     int
	bare    bool
}

func decodeItemOperations(items []*snbtTag) (itemModifier, modifierIssue) {
	ops := make(itemModifier, len(items))
	var first modifierIssue
	var messages []string
	// Keep execution order, but join parse errors in reverse order.
	for i := len(items) - 1; i >= 0; i-- {
		op, issue := decodeItemOperation(items[i])
		ops[i] = op
		if issue.message != "" {
			first = issue
			messages = append(messages, issue.message)
		}
	}
	if len(messages) > 1 {
		return nil, modifierIssue{message: strings.Join(messages, "; ")}
	}
	return ops, first
}

func decodeItemOperation(tag *snbtTag) (itemOperation, modifierIssue) {
	var op itemOperation
	if tag.kind != snbtCompound {
		return op, modifierIssue{message: "Not a map: " + snbtCanon(tag)}
	}
	if msg, pos, failed := modResolveID(tag); failed {
		return op, modifierIssue{message: msg, pos: pos}
	}
	fn := tag.vals["function"]
	if fn == nil {
		return op, modifierIssue{message: missingModField(tag, "function")}
	}
	if fn.kind != snbtString {
		return op, modifierIssue{message: "Not a string"}
	}
	op.name = strings.TrimPrefix(fn.str, "minecraft:")
	var msg string
	switch op.name {
	case "set_count", "set_damage":
		op.value, msg = modifierField(tag, strings.TrimPrefix(op.name, "set_"))
		if add := tag.vals["add"]; add != nil {
			if add.kind != snbtNumber {
				return op, modifierIssue{message: joinModifierIssues("Not a number", msg), bare: msg == ""}
			}
			op.add = snbtNum(add) != 0
		}
	case "limit_count":
		msg = op.decodeRange(tag)
		if msg != "" && tag.vals["limit"] != nil && tag.vals["limit"].kind == snbtCompound {
			return op, modifierIssue{message: msg, bare: true}
		}
	default:
		return op, modifierIssue{}
	}
	if msg != "" {
		return op, modifierIssue{message: msg}
	}
	op.conditions, msg = modifierConditions(tag.vals["conditions"])
	return op, modifierIssue{message: msg, bare: true}
}

func missingModField(parent *snbtTag, key string) string {
	return "No key " + key + " in MapLike[" + snbtCanon(parent) + "]"
}

func modifierField(parent *snbtTag, key string) (any, string) {
	v := parent.vals[key]
	if v == nil {
		return nil, missingModField(parent, key)
	}
	return modifierNumber(v)
}

// Normalize inline SNBT providers to the same numeric forms used by
// loot tables. A compound also gets a second decode as {min,max}.
func modifierNumber(n *snbtTag) (any, string) {
	if n.kind == snbtNumber {
		return snbtNum(n), ""
	}
	const prefix = "Failed to parse either. First: Not a number; Second: Failed to parse either. First: "
	if n.kind != snbtCompound {
		msg := "Not a map: " + snbtCanon(n)
		return nil, prefix + msg + "; Second: " + msg
	}
	var typed string
	typeTag := n.vals["type"]
	switch {
	case typeTag == nil:
		typed = missingModField(n, "type")
	case typeTag.kind != snbtString:
		typed = "Not a string"
	default:
		id := echoItemID(typeTag.str)
		switch id {
		case "minecraft:constant":
			value := n.vals["value"]
			if value == nil {
				typed = missingModField(n, "value")
			} else if value.kind == snbtNumber {
				return snbtNum(value), ""
			} else {
				typed = "Not a number"
			}
		case "minecraft:uniform":
			// Both alternatives require the same bounds.
		case "minecraft:score":
			if n.vals["score"] == nil {
				typed = missingModField(n, "score")
			}
			if n.vals["target"] == nil {
				typed = joinModifierIssues(typed, missingModField(n, "target"))
			}
			if typed == "" {
				return nil, ""
			}
		case "minecraft:binomial":
			v, msg := modProviderPair(n, id, "n", "p")
			if msg == "" {
				return v, ""
			}
			typed = msg
		default:
			if slices.Contains(javaBuiltinRegistryFacts[ProtocolVersion]["minecraft:loot_number_provider_type"], id) {
				return nil, ""
			}
			typed = componentIdentifierFailure(typeTag.str)
			if typed == "" {
				typed = "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_number_provider_type]: " + id
			}
		}
	}
	v, untyped := modProviderPair(n, "minecraft:uniform", "min", "max")
	if untyped == "" {
		return v, ""
	}
	if typed == "" {
		typed = untyped
	}
	return nil, prefix + typed + "; Second: " + untyped
}

func modProviderPair(parent *snbtTag, id, a, b string) (any, string) {
	lo, lerr := modifierField(parent, a)
	hi, herr := modifierField(parent, b)
	if msg := joinModifierIssues(herr, lerr); msg != "" {
		return nil, msg
	}
	return map[string]any{"type": id, a: lo, b: hi}, ""
}

func joinModifierIssues(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "; " + b
}
func (op *itemOperation) decodeRange(tag *snbtTag) string {
	n := tag.vals["limit"]
	if n == nil {
		return missingModField(tag, "limit")
	}
	if n.kind == snbtNumber {
		op.value, _ = nbtCodecInt(snbtToValue(n))
		return ""
	}
	if n.kind != snbtCompound {
		return "Failed to parse either. First: Not a number; Second: Not a map: " + snbtCanon(n)
	}
	var lo, hi string
	if v := n.vals["min"]; v != nil {
		op.lower, lo = modifierNumber(v)
	}
	if v := n.vals["max"]; v != nil {
		op.upper, hi = modifierNumber(v)
	}
	return joinModifierIssues(hi, lo)
}

func modifierConditions(tag *snbtTag) ([]itemCondition, string) {
	if tag == nil {
		return nil, ""
	}
	if tag.kind != snbtList {
		return nil, "Not a list: " + snbtCanon(tag)
	}
	var tests []itemCondition
	for _, el := range tag.items {
		test, msg := modifierCondition(el)
		if msg != "" {
			return nil, modEither(msg, snbtCanon(el))
		}
		tests = append(tests, test)
	}
	return tests, ""
}

func modifierCondition(n *snbtTag) (itemCondition, string) {
	if n.kind != snbtCompound {
		return nil, "Not a map: " + snbtCanon(n)
	}
	key := n.vals["condition"]
	if key == nil {
		return nil, missingModField(n, "condition")
	}
	if key.kind != snbtString {
		return nil, "Not a string"
	}
	name := strings.TrimPrefix(key.str, "minecraft:")
	switch name {
	case "survives_explosion", "killed_by_player":
		// /item supplies neither an explosion radius nor a killer.
		return func(*lootFillCtx) bool { return name == "survives_explosion" }, ""
	case "random_chance":
		p, msg := modifierField(n, "chance")
		if msg != "" {
			return nil, msg
		}
		return func(c *lootFillCtx) bool { chance, ok := c.numFloat(p); return ok && c.r.NextFloat() < chance }, ""
	case "inverted":
		term := n.vals["term"]
		if term == nil {
			return nil, missingModField(n, "term")
		}
		inner, msg := modifierCondition(term)
		if msg != "" {
			return nil, msg
		}
		return func(c *lootFillCtx) bool { return !inner(c) }, ""
	case "any_of", "all_of":
		if n.vals["terms"] == nil {
			return nil, missingModField(n, "terms")
		}
		terms, msg := modifierConditions(n.vals["terms"])
		if msg != "" {
			return nil, msg
		}
		all := name == "all_of"
		return func(c *lootFillCtx) bool {
			for _, term := range terms {
				if term(c) != all {
					return !all
				}
			}
			return all
		}, ""
	}
	// A registered condition without a command implementation must
	// not turn an existing no-op into an unconditional item edit.
	if slices.Contains(javaBuiltinRegistryFacts[ProtocolVersion]["minecraft:loot_condition_type"], echoItemID(key.str)) {
		return func(*lootFillCtx) bool { return false }, ""
	}
	return nil, "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_condition_type]: " + echoItemID(key.str)
}
