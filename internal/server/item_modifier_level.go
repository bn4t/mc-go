package server

// /item never supplies an enchantment level. Decode the amount fully,
// but signal the absent context only when its value is actually used.
type missingItemLevel struct{}

func (c *lootFillCtx) requireItemLevel() {
	msg := commandError("command.failed")
	msg.extra[0].hover = map[string]any{"action": "show_text", "value": "minecraft:enchantment_level"}
	failure := componentReply(msg)
	c.itemFailure = &failure
}

func enchantmentModifierNumber(n *snbtTag) (any, modifierIssue) {
	amount := n.vals["amount"]
	if amount == nil {
		return nil, modFailure(missingModField(n, "amount"))
	}
	if issue := checkLevelAmount(amount); issue.message != "" {
		return nil, issue
	}
	return missingItemLevel{}, modifierIssue{}
}

func checkLevelAmount(n *snbtTag) modifierIssue {
	if n.kind == snbtNumber {
		return modifierIssue{}
	}
	issue := checkLevelFormula(n)
	if issue.message != "" && !issue.bare {
		issue.message = "Failed to parse either. First: Not a number; Second: " + issue.message
	}
	return issue
}

func checkLevelFormula(n *snbtTag) modifierIssue {
	if n.kind != snbtCompound {
		return modFailure("Not a map: " + snbtCanon(n))
	}
	name, reason := modifierString(n, "type")
	if reason == "" {
		reason = componentIdentifierFailure(name)
	}
	if reason != "" {
		return modFailure(reason)
	}
	var problem modifierIssue
	number := func(key string) float32 {
		v := n.vals[key]
		if v == nil {
			problem = combineModIssues(modFailure(missingModField(n, key)), problem)
		} else if v.kind != snbtNumber {
			problem = combineModIssues(modFailure("Not a number"), problem)
		} else {
			return float32(snbtNum(v))
		}
		return 0
	}
	amount := func(key string) {
		v := n.vals[key]
		if v == nil {
			problem = combineModIssues(modFailure(missingModField(n, key)), problem)
		} else {
			problem = combineModIssues(checkLevelAmount(v), problem)
		}
	}
	id := echoItemID(name)
	switch id {
	case "minecraft:linear":
		number("base")
		number("per_level_above_first")
	case "minecraft:levels_squared":
		number("added")
	case "minecraft:exponent":
		amount("base")
		amount("power")
	case "minecraft:fraction":
		amount("numerator")
		amount("denominator")
	case "minecraft:clamped":
		amount("value")
		lo := number("min")
		hi := number("max")
		if problem.message == "" && hi <= lo {
			return modFailure("Max must be larger than min, min: " + javaFloatStr32(lo) + ", max: " + javaFloatStr32(hi))
		}
	case "minecraft:lookup":
		values := n.vals["values"]
		switch {
		case values == nil:
			problem = modFailure(missingModField(n, "values"))
		case values.kind != snbtList:
			problem = modFailure("Not a list: " + snbtCanon(values))
		default:
			for _, v := range values.items {
				if v.kind != snbtNumber {
					problem = combineModIssues(modFailure("Not a number"), problem)
				}
			}
			problem.bare = problem.message != ""
		}
		amount("fallback")
	default:
		return modFailure("Unknown registry key in ResourceKey[minecraft:root / minecraft:enchantment_level_based_value_type]: " + id)
	}
	return problem
}
