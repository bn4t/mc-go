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

func (ops itemModifier) apply(st ItemStack, src modifierSource) (ItemStack, bool) {
	if st.Empty() {
		return ItemStack{}, false
	}
	result, applied := ops.applyInPlace(st, src)
	if result.Empty() {
		return ItemStack{}, applied
	}
	return result, applied
}

// A block inventory retains the original item at count zero until
// another stack replaces it. It stays absent from saves, copies and
// the wire, but a second in-place edit can increase the count again.
func (ops itemModifier) applyInPlace(st ItemStack, src modifierSource) (ItemStack, bool) {
	if st.ID == 0 || len(ops) == 0 {
		return st, false
	}
	c := lootFillCtx{r: worldgen.NewLegacy(rand.Int63()), item: src}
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
		ops, issue := decodeItemOperation(tag)
		if issue.exception {
			return nil, errTokenEnd("command.exception", tokNum, issue.message), false
		}
		if issue.message != "" {
			msg := issue.message
			if !issue.bare {
				msg = modEither(msg, snbtCanon(tag))
			}
			return nil, errTokenOffReply(tokNum, tok, end, msg), false
		}
		return ops, reply{}, true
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
		if issue.exception {
			return nil, errTokenEnd("command.exception", tokNum, issue.message), false
		}
		if issue.message != "" {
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

// Issues in optional fields and nested lists can bypass the outer
// modifier-versus-list error. A complete tag's registry lookup fails
// at the end of the entire argument, including any closing brackets.
type modifierIssue struct {
	message         string
	bare, exception bool
}

func modFailure(msg string) modifierIssue {
	return modifierIssue{message: msg}
}

func combineModIssues(a, b modifierIssue) modifierIssue {
	if b.message == "" || a.exception {
		return a
	}
	if a.message == "" || b.exception {
		return b
	}
	return modFailure(joinModifierIssues(a.message, b.message))
}

func decodeItemOperations(items []*snbtTag) (itemModifier, modifierIssue) {
	var ops itemModifier
	var issue modifierIssue
	for _, tag := range items {
		group, problem := decodeItemOperation(tag)
		ops = append(ops, group...)
		issue = combineModIssues(problem, issue)
	}
	return ops, issue
}

func decodeItemOperation(tag *snbtTag) (itemModifier, modifierIssue) {
	if tag.kind != snbtCompound {
		return nil, modFailure("Not a map: " + snbtCanon(tag))
	}
	fn, msg := modifierString(tag, "function")
	if msg != "" {
		return nil, modFailure(msg)
	}
	if reason := componentIdentifierFailure(fn); reason != "" {
		return nil, modFailure(reason)
	}
	id := echoItemID(fn)
	op := itemOperation{name: strings.TrimPrefix(id, "minecraft:")}
	if !lootFunctionTypes[op.name] {
		return nil, modifierIssue{message: "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_function_type]: " + id}
	}
	var issue modifierIssue
	switch op.name {
	case "sequence":
		// Unlike the root argument, each element here is one typed
		// function. Execute nested sequences with a single slot cap.
		functions := tag.vals["functions"]
		if functions == nil {
			return nil, modFailure(missingModField(tag, "functions"))
		}
		if functions.kind != snbtList {
			return nil, modFailure("Not a list: " + snbtCanon(functions))
		}
		ops, problem := decodeItemOperations(functions.items)
		problem.bare = true
		return ops, problem
	case "set_count", "set_damage":
		op.value, issue = modifierField(tag, strings.TrimPrefix(op.name, "set_"))
		if add := tag.vals["add"]; add != nil {
			if add.kind != snbtNumber {
				issue = combineModIssues(modifierIssue{message: "Not a number", bare: true}, issue)
			} else {
				op.add = snbtNum(add) != 0
			}
		}
	case "limit_count":
		issue = op.decodeRange(tag)
	default:
		return nil, modifierIssue{}
	}
	conditions, problem := modifierConditions(tag.vals["conditions"])
	op.conditions = conditions
	issue = combineModIssues(issue, problem)
	if issue.message != "" && problem.message != "" {
		issue.bare = true
	}
	if issue.message != "" {
		return nil, issue
	}
	return itemModifier{op}, modifierIssue{}
}

func missingModField(parent *snbtTag, key string) string {
	return "No key " + key + " in MapLike[" + snbtCanon(parent) + "]"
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

func (op *itemOperation) decodeRange(tag *snbtTag) modifierIssue {
	n := tag.vals["limit"]
	if n == nil {
		return modFailure(missingModField(tag, "limit"))
	}
	if n.kind == snbtNumber {
		op.value, _ = nbtCodecInt(snbtToValue(n))
		return modifierIssue{}
	}
	if n.kind != snbtCompound {
		return modFailure("Failed to parse either. First: Not a number; Second: Not a map: " + snbtCanon(n))
	}
	var lo, hi modifierIssue
	if v := n.vals["min"]; v != nil {
		op.lower, lo = modifierNumber(v)
	}
	if v := n.vals["max"]; v != nil {
		op.upper, hi = modifierNumber(v)
	}
	issue := combineModIssues(hi, lo)
	issue.bare = true
	return issue
}

func modifierConditions(tag *snbtTag) ([]itemCondition, modifierIssue) {
	if tag == nil {
		return nil, modifierIssue{}
	}
	if tag.kind != snbtList {
		return nil, modifierIssue{message: "Not a list: " + snbtCanon(tag), bare: true}
	}
	var issue modifierIssue
	tests := make([]itemCondition, len(tag.items))
	for i, el := range tag.items {
		test, problem := modifierCondition(el)
		tests[i] = test
		issue = combineModIssues(problem, issue)
	}
	issue.bare = true
	return tests, issue
}

func modifierCondition(n *snbtTag) (itemCondition, modifierIssue) {
	if n.kind == snbtList {
		terms, issue := modifierConditions(n)
		return conditionGroup(terms, true), issue
	}
	test, issue := typedModifierCondition(n)
	if issue.message != "" && !issue.bare && !issue.exception {
		issue.message = modEither(issue.message, snbtCanon(n))
	}
	return test, issue
}

func conditionGroup(terms []itemCondition, all bool) itemCondition {
	return func(c *lootFillCtx) bool {
		for _, term := range terms {
			if term(c) != all {
				return !all
			}
		}
		return all
	}
}

func typedModifierCondition(n *snbtTag) (itemCondition, modifierIssue) {
	if n.kind != snbtCompound {
		return nil, modFailure("Not a map: " + snbtCanon(n))
	}
	key, msg := modifierString(n, "condition")
	if msg != "" {
		return nil, modFailure(msg)
	}
	if reason := componentIdentifierFailure(key); reason != "" {
		return nil, modFailure(reason)
	}
	id := echoItemID(key)
	name := strings.TrimPrefix(id, "minecraft:")
	switch name {
	case "survives_explosion", "killed_by_player":
		// /item supplies neither an explosion radius nor a killer.
		return func(*lootFillCtx) bool { return name == "survives_explosion" }, modifierIssue{}
	case "random_chance":
		p, issue := modifierField(n, "chance")
		return func(c *lootFillCtx) bool {
			chance, ok := c.numFloat(p)
			return ok && c.r.NextFloat() < chance
		}, issue
	case "inverted":
		term := n.vals["term"]
		if term == nil {
			return nil, modFailure(missingModField(n, "term"))
		}
		inner, issue := modifierCondition(term)
		return func(c *lootFillCtx) bool { return !inner(c) }, issue
	case "any_of", "all_of":
		terms := n.vals["terms"]
		if terms == nil {
			return nil, modFailure(missingModField(n, "terms"))
		}
		tests, issue := modifierConditions(terms)
		if terms.kind != snbtList {
			issue.bare = false
		}
		return conditionGroup(tests, name == "all_of"), issue
	}
	// An unsupported registered condition must never promote a
	// conditional function to an unconditional item edit.
	if slices.Contains(javaBuiltinRegistryFacts[ProtocolVersion]["minecraft:loot_condition_type"], id) {
		return func(*lootFillCtx) bool { return false }, modifierIssue{}
	}
	return nil, modFailure("Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_condition_type]: " + id)
}
