package server

import "slices"

// A bare number sets one exact integer. Each side of a compound
// interval is a separate number provider, evaluated for the target.
type itemNumberRange struct {
	fixed        *int32
	lower, upper any
}

func modifierRangeField(n *snbtTag, key string) (itemNumberRange, modifierIssue) {
	v := n.vals[key]
	if v == nil {
		return itemNumberRange{}, modFailure(missingModField(n, key))
	}
	return readModifierRange(v)
}

func readModifierRange(n *snbtTag) (itemNumberRange, modifierIssue) {
	if n.kind == snbtNumber {
		i, _ := nbtCodecInt(snbtToValue(n))
		return itemNumberRange{fixed: &i}, modifierIssue{}
	}
	if n.kind != snbtCompound {
		return itemNumberRange{}, modFailure("Failed to parse either. First: Not a number; Second: Not a map: " + snbtCanon(n))
	}
	var result itemNumberRange
	var lo, hi modifierIssue
	if v := n.vals["min"]; v != nil {
		result.lower, lo = modifierNumber(v)
	}
	if v := n.vals["max"]; v != nil {
		result.upper, hi = modifierNumber(v)
	}
	issue := combineModIssues(hi, lo)
	issue.bare = issue.message != ""
	return result, issue
}

// Test and clamp differ for inverted bounds. Nothing matches that
// interval, while clamping still applies the upper bound last.
func (r itemNumberRange) matches(c *lootFillCtx, n int32) bool {
	if r.fixed != nil {
		return n == *r.fixed
	}
	if r.lower != nil {
		if v, ok := c.numInt(r.lower); !ok || n < v {
			return false
		}
	}
	if r.upper != nil {
		if v, ok := c.numInt(r.upper); !ok || n > v {
			return false
		}
	}
	return true
}

func (r itemNumberRange) clamp(c *lootFillCtx, n int32) (int32, bool) {
	if r.fixed != nil {
		return *r.fixed, true
	}
	if r.lower != nil {
		v, ok := c.numInt(r.lower)
		if !ok {
			return 0, false
		}
		n = max(n, v)
	}
	if r.upper != nil {
		v, ok := c.numInt(r.upper)
		if !ok {
			return 0, false
		}
		n = min(n, v)
	}
	return n, true
}

func itemValueCheck(n *snbtTag) (itemCondition, modifierIssue) {
	value, problem := modifierField(n, "value")
	bounds, issue := modifierRangeField(n, "range")
	return func(c *lootFillCtx) bool {
		v, ok := c.numInt(value)
		return ok && bounds.matches(c, v)
	}, combineModIssues(issue, problem)
}

func modifierEntityName(name string) string {
	switch name {
	case "this", "attacker", "direct_attacker", "attacking_player", "interacting_entity", "target_entity":
		return ""
	}
	return "Unknown element name:" + name
}

func (src modifierSource) entityHolder(name string) string {
	if name != "this" || src.server == nil {
		return ""
	}
	return src.server.scoreHolderName(src.player, "@s")
}

// A number provider can use zero for an absent score. An entity_scores
// condition requires an actual entry, even when its range includes zero.
// Release the lock before evaluating a bound that can read another score.
func (src modifierSource) score(holder, objective string) (int32, bool) {
	s := src.server
	if s == nil {
		return 0, false
	}
	s.board.mu.Lock()
	defer s.board.mu.Unlock()
	entry := s.board.scores[holder][objective]
	return scoreValue(entry), entry != nil
}

type itemScoreCheck struct {
	objective string
	bounds    itemNumberRange
}

func itemEntityScoreCheck(n *snbtTag) (itemCondition, modifierIssue) {
	name, reason := modifierString(n, "entity")
	if reason == "" {
		reason = modifierEntityName(name)
	}
	checks, issue := modifierScoreChecks(n)
	if problem := combineModIssues(modFailure(reason), issue); problem.message != "" {
		return nil, problem
	}
	return func(c *lootFillCtx) bool {
		holder := c.item.entityHolder(name)
		if holder == "" {
			return false
		}
		for _, check := range checks {
			v, ok := c.item.score(holder, check.objective)
			if !ok || !check.bounds.matches(c, v) {
				return false
			}
		}
		return true
	}, modifierIssue{}
}

func modifierScoreChecks(n *snbtTag) ([]itemScoreCheck, modifierIssue) {
	scores := n.vals["scores"]
	if scores == nil {
		return nil, modFailure(missingModField(n, "scores"))
	}
	if scores.kind != snbtCompound {
		return nil, modFailure("Not a map: " + snbtCanon(scores))
	}
	keys := make([]string, 0, len(scores.vals))
	for key := range scores.vals {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int { return scores.vals[a].keyPos - scores.vals[b].keyPos })
	var checks []itemScoreCheck
	var issue modifierIssue
	var failed map[string]*snbtTag
	for _, objective := range keys {
		value := scores.vals[objective]
		bounds, problem := readModifierRange(value)
		if problem.message != "" {
			if failed == nil {
				failed = make(map[string]*snbtTag)
			}
			failed[objective] = value
			issue = combineModIssues(problem, issue)
			continue
		}
		checks = append(checks, itemScoreCheck{objective, bounds})
	}
	if len(failed) > 0 && !issue.exception {
		issue.bare = true
		issue.message += " missed input: " + snbtCanon(&snbtTag{kind: snbtCompound, vals: failed})
	}
	return checks, issue
}
