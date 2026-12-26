package server

// A modifier uses the command executor for context lookups. Neither
// the owner of the destination slot nor the copy source replaces it.
type modifierSource struct {
	server *Server
	player string
}

type itemNumber func(modifierSource) (int32, float32)

type itemSum []any

func (terms itemSum) value(c *lootFillCtx) (float32, bool) {
	var total float32
	for _, t := range terms {
		n, ok := c.numFloat(t)
		if !ok {
			return 0, false
		}
		total += n
	}
	return total, true
}

func modifierField(parent *snbtTag, key string) (any, modifierIssue) {
	v := parent.vals[key]
	if v == nil {
		return nil, modFailure(missingModField(parent, key))
	}
	return modifierNumber(v)
}

// A compound can be either a typed number provider or a uniform
// interval. Keep both failures if neither interpretation works.
func modifierNumber(n *snbtTag) (any, modifierIssue) {
	if n.kind == snbtNumber {
		return snbtNum(n), modifierIssue{}
	}
	const prefix = "Failed to parse either. First: Not a number; Second: Failed to parse either. First: "
	if n.kind != snbtCompound {
		msg := "Not a map: " + snbtCanon(n)
		return nil, modFailure(prefix + msg + "; Second: " + msg)
	}
	v, typed := typedModifierNumber(n)
	if typed.message == "" || typed.exception {
		return v, typed
	}
	if t := n.vals["type"]; t != nil && t.kind == snbtString && echoItemID(t.str) == "minecraft:uniform" {
		return nil, modFailure(prefix + typed.message + "; Second: " + typed.message)
	}
	interval, untyped := modProviderPair(n, "minecraft:uniform", "min", "max")
	if untyped.message == "" || untyped.exception {
		return interval, untyped
	}
	if typed.bare {
		return nil, typed
	}
	return nil, modFailure(prefix + typed.message + "; Second: " + untyped.message)
}

func typedModifierNumber(n *snbtTag) (any, modifierIssue) {
	name, msg := modifierString(n, "type")
	if msg != "" {
		return nil, modFailure(msg)
	}
	if reason := componentIdentifierFailure(name); reason != "" {
		return nil, modFailure(reason)
	}
	id := echoItemID(name)
	switch id {
	case "minecraft:constant":
		value := n.vals["value"]
		if value == nil {
			return nil, modFailure(missingModField(n, "value"))
		}
		if value.kind != snbtNumber {
			return nil, modFailure("Not a number")
		}
		return snbtNum(value), modifierIssue{}
	case "minecraft:uniform":
		return modProviderPair(n, id, "min", "max")
	case "minecraft:binomial":
		return modProviderPair(n, id, "n", "p")
	case "minecraft:storage":
		return storageModifierNumber(n)
	case "minecraft:score":
		return scoreModifierNumber(n)
	case "minecraft:sum":
		terms := n.vals["summands"]
		if terms == nil {
			return nil, modFailure(missingModField(n, "summands"))
		}
		if terms.kind != snbtList {
			return nil, modFailure("Not a list: " + snbtCanon(terms))
		}
		values := make(itemSum, len(terms.items))
		var issue modifierIssue
		for i, term := range terms.items {
			v, problem := modifierNumber(term)
			values[i] = v
			issue = combineModIssues(problem, issue)
		}
		issue.bare = issue.message != ""
		return values, issue
	case "minecraft:enchantment_level", "minecraft:environment_attribute":
		key := "amount"
		if id == "minecraft:environment_attribute" {
			key = "attribute"
		}
		if n.vals[key] == nil {
			return nil, modFailure(missingModField(n, key))
		}
		return nil, modifierIssue{}
	}
	return nil, modFailure("Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_number_provider_type]: " + id)
}

func modProviderPair(parent *snbtTag, id, a, b string) (any, modifierIssue) {
	lo, lerr := modifierField(parent, a)
	hi, herr := modifierField(parent, b)
	if issue := combineModIssues(herr, lerr); issue.message != "" {
		return nil, issue
	}
	return map[string]any{"type": id, a: lo, b: hi}, modifierIssue{}
}

func modifierString(n *snbtTag, key string) (string, string) {
	v := n.vals[key]
	if v == nil {
		return "", missingModField(n, key)
	}
	if v.kind != snbtString {
		return "", "Not a string"
	}
	return v.str, ""
}

func scoreModifierNumber(n *snbtTag) (any, modifierIssue) {
	name, isContext, reason := modifierScoreTarget(n)
	objective, msg := modifierString(n, "score")
	issue := modFailure(joinModifierIssues(msg, reason))
	scale := float32(1)
	if field := n.vals["scale"]; field != nil {
		if field.kind != snbtNumber {
			return nil, combineModIssues(modifierIssue{message: "Not a number", bare: true}, issue)
		}
		scale = float32(snbtNum(field))
	}
	if issue.message != "" {
		return nil, issue
	}
	return itemNumber(func(src modifierSource) (int32, float32) {
		s, holder := src.server, name
		if isContext {
			if name != "this" || s == nil {
				return 0, 0
			}
			holder = s.scoreHolderName(src.player, "@s")
			if holder == "" {
				return 0, 0
			}
		}
		if s == nil {
			return 0, 0
		}
		s.board.mu.Lock()
		score := scoreValue(s.board.scores[holder][objective])
		s.board.mu.Unlock()
		v := float32(score) * scale
		return roundedLootNumber(v), v
	}), modifierIssue{}
}

func modifierScoreTarget(n *snbtTag) (string, bool, string) {
	target := n.vals["target"]
	if target == nil {
		return "", false, missingModField(n, "target")
	}
	context := func(name string) string {
		switch name {
		case "this", "attacker", "direct_attacker", "attacking_player", "interacting_entity", "target_entity":
			return ""
		}
		return "Unknown element name:" + name
	}
	first, second := "Not a string", ""
	if target.kind == snbtString {
		if first = context(target.str); first == "" {
			return target.str, true, ""
		}
	}
	if target.kind != snbtCompound {
		second = "Not a map: " + snbtCanon(target)
	} else {
		id, msg := modifierString(target, "type")
		if msg == "" {
			msg = componentIdentifierFailure(id)
		}
		if msg == "" {
			switch echoItemID(id) {
			case "minecraft:context":
				var name string
				name, msg = modifierString(target, "target")
				if msg == "" {
					msg = context(name)
				}
				if msg == "" {
					return name, true, ""
				}
			case "minecraft:fixed":
				var name string
				name, msg = modifierString(target, "name")
				if msg == "" {
					return name, false, ""
				}
			default:
				msg = "Unknown registry key in ResourceKey[minecraft:root / minecraft:loot_score_provider_type]: " + echoItemID(id)
			}
		}
		second = msg
	}
	return "", false, "Failed to parse either. First: " + first + "; Second: " + second
}

func storageModifierNumber(n *snbtTag) (any, modifierIssue) {
	key, reason := modifierString(n, "storage")
	if reason == "" {
		reason = componentIdentifierFailure(key)
	}
	path, msg := modifierString(n, "path")
	var steps []nbtPathStep
	if msg == "" {
		var failure *nbtPathIssue
		steps, failure = readPathSteps(path, true, true)
		if failure != nil {
			if failure.exception {
				return nil, modifierIssue{message: failure.reason, exception: true}
			}
			msg = "Failed to parse path " + path + ": " + itemCustomDataSyntaxError(failure.reason, path, failure.pos)
		}
	}
	if m := joinModifierIssues(msg, reason); m != "" {
		return nil, modFailure(m)
	}
	return itemNumber(func(src modifierSource) (int32, float32) {
		if src.server == nil {
			return 0, 0
		}
		value, count, _ := findDataQueryValue(src.server.storageRead(key), steps)
		if count != 1 {
			return 0, 0
		}
		// Storage uses the tag's native integer conversion. Its
		// fractional part remains observable in damage and sums.
		i, _ := nbtCodecInt(value)
		f, _ := nbtFloat(value)
		return i, f
	}), modifierIssue{}
}
