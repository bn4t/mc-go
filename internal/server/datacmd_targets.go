package server

import (
	"slices"

	"mc-go/internal/nbt"
)

// prepareDataModifyPaths resolves targets in path order and prepares missing
// parents before any terminal edit. When every branch stops at a parent,
// missing is the end of the first path prefix that has no matches.
func prepareDataModifyPaths(root map[string]any, steps []nbtPathStep, op string, value any) (paths [][]nbtPathStep, missing int) {
	if len(steps) > 0 && steps[0].match != nil && !steps[0].isIndex {
		if !nbtPathCompoundMatches(root, steps[0].match) {
			if len(steps) == 1 {
				return nil, 0
			}
			return nil, steps[0].end
		}
		steps = steps[1:]
	}
	reachedTerminal := false
	var walk func(any, []nbtPathStep, []nbtPathStep)
	walk = func(current any, remaining, resolved []nbtPathStep) {
		if len(remaining) == 0 {
			paths = append(paths, slices.Clone(resolved))
			return
		}
		step, rest := remaining[0], remaining[1:]
		var namedFilter map[string]any
		if len(rest) > 0 && rest[0].match != nil && !rest[0].isIndex {
			namedFilter, step.end = rest[0].match, rest[0].end
			rest = rest[1:]
		}
		last := len(rest) == 0
		if last {
			reachedTerminal = true
		}
		if step.allIndices {
			if last && op == "set" && step.match == nil {
				paths = append(paths, slices.Clone(append(resolved, step)))
				return
			}
			length := nbtSequenceLength(current)
			found := false
			for i := range length {
				index := nbtPathStep{isIndex: true, index: i}
				child, ok := nbtGet(current, []nbtPathStep{index})
				if ok && (step.match == nil || nbtPathCompoundMatches(child, step.match)) {
					found = true
					walk(child, rest, append(resolved, index))
				}
			}
			if found {
				return
			}
			if !last || op != "set" {
				child := newDataModifyTarget(rest, step.match, op, value)
				if nbtModify(root, resolved, "append", length, []any{child}) {
					walk(child, rest, append(resolved, nbtPathStep{isIndex: true, index: length}))
					return
				}
			}
			if !last {
				missing = max(missing, step.end)
			}
			return
		}

		child, found := nbtGet(current, []nbtPathStep{step})
		if compound, named := current.(map[string]any); named && !step.isIndex && !found {
			switch {
			case !last || op != "set":
				child = newDataModifyTarget(rest, namedFilter, op, value)
				compound[step.key] = child
				found = true
			case namedFilter == nil:
				// A terminal set can write a missing unfiltered key.
				found = true
			}
		}
		if !found || (namedFilter != nil && !nbtPathCompoundMatches(child, namedFilter)) {
			if !last {
				missing = max(missing, step.end)
			}
			return
		}
		walk(child, rest, append(resolved, step))
	}
	walk(root, steps, make([]nbtPathStep, 0, len(steps)))
	if reachedTerminal {
		missing = 0
	}
	return paths, missing
}

func newDataModifyTarget(rest []nbtPathStep, pattern map[string]any, op string, value any) any {
	switch {
	case pattern != nil:
		return nbtDeepCopy(pattern)
	case len(rest) > 0 && rest[0].isIndex:
		return nbt.List{}
	case len(rest) == 0 && (op == "append" || op == "prepend" || op == "insert"):
		return nbt.List{Elem: snbtListTagOf(value)}
	default:
		return map[string]any{}
	}
}
