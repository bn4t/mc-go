package server

import (
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// /data block — get, merge, remove, modify — against the per-dimension
// block entity stores. Vanilla renders a queried tag through NbtUtils'
// pretty printer: keys in aqua, numbers in gold, their byte/short/long/
// float suffix letters in red, quoted strings in green, punctuation
// unstyled, each element preceded by an empty literal spacer. The tag
// order is the CompoundTag's own bucket order, reproduced by
// nbt.OrderedKeys.
//
// Replies measured on 26.2: a full read answers
// commands.data.block.query with the block position wrapped as {"":i}
// compounds and the pretty tag; merge/remove/modify answer
// commands.data.block.modified with bare int coordinates. A position
// with no block entity fails commands.data.block.invalid, a missing
// path arguments.nbtpath.nothing_found, a no-change write
// commands.data.merge.failed. A mutation marks the block entity
// changed, which for a sign sends block_entity_data to trackers
// (SignBlockEntity.setChanged calls sendBlockUpdated); chest and
// furnace mutations send nothing.
func (s *Server) runData(player string, args []string) reply {
	if len(args) > 1 && args[1] == "entity" {
		return s.runDataEntity(player, args)
	}
	if len(args) > 1 && args[1] == "storage" {
		return s.runDataStorage(player, args)
	}
	if len(args) < 2 || args[1] != "block" {
		return componentReply(commandError("command.unknown.command"))
	}
	d, pos, be, bad := s.readDataBlock(player, args[2:], 3)
	if bad != nil {
		return *bad
	}
	x, y, z := pos.X, pos.Y, pos.Z

	posArgs := []any{
		nestedCompound{key: "", value: int32(x)},
		nestedCompound{key: "", value: int32(y)},
		nestedCompound{key: "", value: int32(z)},
	}
	modified := translatable("commands.data.block.modified", int32(x), int32(y), int32(z))
	// applyBlockEntity writes the edited map back into the stores and
	// marks the position's block entity dirty — the update packet rides
	// the tick-end flush, after the reply chat like vanilla's
	// sendBlockUpdated.
	originalID := be["id"]
	apply := func() {
		// BlockDataAccessor owns its existing position/type. A compound
		// copied from another entity or block cannot retarget the write.
		be["id"] = originalID
		be["x"], be["y"], be["z"] = int32(pos.X), int32(pos.Y), int32(pos.Z)
		s.restoreBlockEntity(d, be)
		s.queueBlockEntityDirty(d, pos)
	}

	switch args[0] {
	case "get":
		target, scale, bad := readDataQuery(be, args[5:], 6)
		if bad != nil {
			return *bad
		}
		if scale != nil {
			return scale.reply(target, "commands.data.block.get", int32(x), int32(y), int32(z))
		}
		pretty := translatable("commands.data.block.query", append(posArgs,
			component{extra: nbtPrettyElems(target), text: ""})...)
		return dataQueryReply(pretty, target, len(args) > 5)

	case "merge":
		if len(args) < 6 {
			return componentReply(commandError("command.unknown.command"))
		}
		tg, _, perr := parseSNBTCompound(args[5], 0)
		if perr != nil || tg == nil || tg.kind != snbtCompound {
			return componentReply(commandError("command.unknown.command"))
		}
		if !nbtMergeInto(be, snbtToValue(tg)) {
			return dataWriteUnchanged()
		}
		apply()
		return dataWriteSuccess(modified, 1)

	case "remove":
		if len(args) < 6 {
			return componentReply(commandError("command.unknown.command"))
		}
		steps, ok := readNBTPath(args[5], true)
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		be = nbtDeepCopy(be).(map[string]any)
		removed := nbtRemove(be, steps)
		if removed == 0 {
			return dataWriteUnchanged()
		}
		apply()
		return dataWriteSuccess(modified, removed)

	case "modify":
		// data modify block <pos> <path> <op> <source>: the ops are
		// set/merge/append/prepend/insert with the same value|from|
		// string source forms the entity scope takes.
		if len(args) < 9 {
			return componentReply(commandError("command.unknown.command"))
		}
		op := args[6]
		steps, ok := readNBTPath(args[5], true)
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		rest := args[7:]
		sourceToken := 8
		var insertIdx int
		if op == "insert" {
			v, err := strconv.Atoi(rest[0])
			if err != nil || len(rest) < 2 {
				return componentReply(commandError("command.unknown.command"))
			}
			insertIdx = v
			rest = rest[1:]
			sourceToken++
		}
		sources, serr := s.modifySource(player, rest, sourceToken)
		if serr != nil {
			return *serr
		}
		be = nbtDeepCopy(be).(map[string]any)
		count, bad := modifyDataPath(be, args[5], steps, op, insertIdx, sources)
		if bad != nil {
			return *bad
		}
		apply()
		return dataWriteSuccess(modified, count)
	}
	return componentReply(commandError("command.unknown.command"))
}

func (s *Server) readDataBlock(player string, args []string, tokBase int) (*dimension, world.Pos, map[string]any, *reply) {
	source := s.commandSourceSnapshot(player)
	at, bad := s.parseSourceBlockPos(source, args, tokBase)
	if bad != nil {
		return nil, world.Pos{}, nil, bad
	}
	d := source.dim
	pos := world.Pos{X: at[0], Y: at[1], Z: at[2]}
	if key := s.commandBlockPositionError(d, pos, source.remoteRcon || source.console != nil); key != "" {
		return nil, world.Pos{}, nil, errp(componentReply(commandError(key)))
	}
	be, ok := s.blockEntitySaveMap(d, pos)
	if !ok {
		return nil, world.Pos{}, nil, errp(componentReply(commandError("commands.data.block.invalid")))
	}
	delete(be, "keepPacked")
	return d, pos, be, nil
}

// nbtPathStep selects a compound key, a compound filter, or list elements.
type nbtPathStep struct {
	key        string
	index      int
	isIndex    bool
	allIndices bool
	match      map[string]any
	end        int
}

// parseNBTPath reads a vanilla NBT path — `a.b`, `a[0]`, `a.b[0].c`,
// quoted keys — into steps. The empty root matcher {} selects the whole
// compound. Other compound matchers ({k:v}) and [] are not modeled.
func parseNBTPath(s string) ([]nbtPathStep, bool) {
	return readNBTPath(s, false)
}

func readNBTPath(s string, allowSelectors bool) ([]nbtPathStep, bool) {
	steps, failure := readPathSteps(s, allowSelectors, simplePath)
	return steps, failure == nil
}

type nbtPathIssue struct {
	reason    string
	pos       int
	exception bool
	key       string
	with      []any
}

type nbtPathMode byte

const (
	simplePath nbtPathMode = iota
	providerPath
	queryPath
)

// Providers keep a message relative to the path string. Command
// queries use translated errors at the cursor in the complete input.
func readPathSteps(s string, allowSelectors bool, mode nbtPathMode) ([]nbtPathStep, *nbtPathIssue) {
	strict := mode != simplePath
	if s == "{}" {
		return nil, nil
	}
	var steps []nbtPathStep
	i := 0
	for i < len(s) {
		if strict && s[i] == ' ' {
			break
		}
		hasKey := false
		switch {
		case allowSelectors && i == 0 && s[i] == '{':
			pattern, end, issue := nbtPathCompound(s, i, mode)
			if issue != nil {
				return nil, issue
			}
			steps = append(steps, nbtPathStep{match: pattern})
			i = end
		case s[i] == '[':
			if allowSelectors && i+1 < len(s) && s[i+1] == '{' {
				pattern, end, issue := nbtPathCompound(s, i+1, mode)
				if issue != nil {
					if mode == providerPath {
						issue.pos = i
					}
					return nil, issue
				}
				if end == len(s) || s[end] != ']' {
					if mode == queryPath {
						return nil, &nbtPathIssue{pos: end, key: "parsing.expected", with: []any{"]"}}
					}
					return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
				}
				steps = append(steps, nbtPathStep{isIndex: true, allIndices: true, match: pattern})
				i = end + 1
				break
			}
			if strict {
				step, end, failure := readPathIndex(s, i+1)
				if failure != nil {
					return nil, failure
				}
				steps = append(steps, step)
				i = end
				break
			}
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
			}
			index := s[i+1 : i+j]
			if index == "" && allowSelectors {
				steps = append(steps, nbtPathStep{isIndex: true, allIndices: true})
			} else {
				n, err := strconv.Atoi(index)
				if err != nil {
					return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
				}
				steps = append(steps, nbtPathStep{index: n, isIndex: true})
			}
			i += j + 1
		case allowSelectors && (s[i] == '"' || s[i] == '\''):
			var key string
			var end int
			if mode == queryPath {
				var bad *snbtError
				key, end, bad = readCommandString(s, i)
				if bad != nil {
					return nil, &nbtPathIssue{key: bad.key, pos: bad.pos, with: bad.with}
				}
			} else {
				var ok bool
				key, end, ok = parseSNBTQuoted(s, i)
				if !ok {
					return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
				}
			}
			steps = append(steps, nbtPathStep{key: key})
			i = end
			hasKey = true
		case s[i] == '"':
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
			}
			steps = append(steps, nbtPathStep{key: s[i+1 : i+1+j]})
			i += j + 2
		default:
			j := i
			for j < len(s) && s[j] != '.' && s[j] != '[' && (!allowSelectors || s[j] != '{') {
				if strict && strings.ContainsRune(" ]}\"'", rune(s[j])) {
					break
				}
				j++
			}
			if j == i {
				return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
			}
			steps = append(steps, nbtPathStep{key: s[i:j]})
			i = j
			hasKey = true
		}
		if allowSelectors && hasKey && i < len(s) && s[i] == '{' {
			pattern, end, issue := nbtPathCompound(s, i, mode)
			if issue != nil {
				return nil, issue
			}
			// A named filter is one argument node for error reporting.
			steps[len(steps)-1].end = end
			steps = append(steps, nbtPathStep{match: pattern})
			i = end
		}
		steps[len(steps)-1].end = i
		if i < len(s) && s[i] == '.' {
			i++
			if i >= len(s) && !strict {
				return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i}
			}
		} else if allowSelectors && i < len(s) && s[i] != '[' && !(strict && s[i] == ' ') {
			if mode == queryPath && s[i] == '{' {
				return nil, &nbtPathIssue{pos: i, key: "arguments.nbtpath.node.invalid"}
			}
			return nil, &nbtPathIssue{reason: "Invalid NBT path element", pos: i, key: "parsing.expected", with: []any{"."}}
		}
	}
	return steps, nil
}

func readPathIndex(s string, start int) (nbtPathStep, int, *nbtPathIssue) {
	step := nbtPathStep{isIndex: true}
	if start == len(s) {
		size := strconv.Itoa(nbt.UTF16Len(s))
		return step, start, &nbtPathIssue{reason: "Index " + size + " out of bounds for length " + size, pos: start, exception: true}
	}
	if s[start] == ']' {
		step.allIndices = true
		return step, start + 1, nil
	}
	end := start
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '-' || s[end] == '.') {
		end++
	}
	if end == start {
		return step, end, &nbtPathIssue{reason: "Expected integer", pos: start, key: "parsing.int.expected"}
	}
	n, err := strconv.ParseInt(s[start:end], 10, 32)
	if err != nil {
		return step, end, &nbtPathIssue{reason: "Invalid integer '" + s[start:end] + "'", pos: start, key: "parsing.int.invalid", with: []any{s[start:end]}}
	}
	if end == len(s) || s[end] != ']' {
		return step, end, &nbtPathIssue{reason: "Expected ']'", pos: end, key: "parsing.expected", with: []any{"]"}}
	}
	step.index = int(n)
	return step, end + 1, nil
}

func nbtPathCompound(s string, start int, mode nbtPathMode) (map[string]any, int, *nbtPathIssue) {
	pattern, end, err := parseSNBTCompound(s, start)
	if err != nil {
		if mode == queryPath {
			return nil, end, &nbtPathIssue{pos: err.pos, key: err.key, with: err.with}
		}
		return nil, end, &nbtPathIssue{pos: start, reason: "Invalid NBT path element"}
	}
	return snbtToValue(pattern).(map[string]any), end, nil
}

// nbtGet follows steps into root: map[string]any compounds and
// nbt.List / []any lists.
func nbtGet(root any, steps []nbtPathStep) (any, bool) {
	cur := root
	for _, st := range steps {
		if st.isIndex {
			if st.index < 0 {
				st.index = nbtRelativeIndex(st.index, nbtSequenceLength(cur))
			}
			// CompoundTag path resolution indexes typed arrays the
			// same as lists — [B;]/[I;]/[L;] elements get by index.
			var items []any
			switch l := cur.(type) {
			case nbt.List:
				items = l.Items
			case []any:
				items = l
			case []byte:
				if st.index < 0 || st.index >= len(l) {
					return nil, false
				}
				cur = int8(l[st.index])
				continue
			case []int32:
				if st.index < 0 || st.index >= len(l) {
					return nil, false
				}
				cur = l[st.index]
				continue
			case []int64:
				if st.index < 0 || st.index >= len(l) {
					return nil, false
				}
				cur = l[st.index]
				continue
			default:
				return nil, false
			}
			if st.index < 0 || st.index >= len(items) {
				return nil, false
			}
			cur = nbtListItem(items[st.index])
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[st.key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func nbtPathMatchCount(root any, steps []nbtPathStep) int {
	if len(steps) == 0 {
		return 1
	}
	step, rest := steps[0], steps[1:]
	if step.allIndices && len(rest) == 0 && step.match == nil {
		return nbtSequenceLength(root)
	}
	count := 0
	step.visit(root, func(child any) bool {
		count += nbtPathMatchCount(child, rest)
		return true
	})
	return count
}

// visit visits a read-only path step's matches in NBT order.
func (step nbtPathStep) visit(root any, yield func(any) bool) bool {
	if step.allIndices {
		for i := range nbtSequenceLength(root) {
			child, ok := nbtGet(root, []nbtPathStep{{isIndex: true, index: i}})
			if ok && (step.match == nil || nbtPathCompoundMatches(child, step.match)) && !yield(child) {
				return false
			}
		}
		return true
	}
	if step.match != nil {
		return !nbtPathCompoundMatches(root, step.match) || yield(root)
	}
	child, ok := nbtGet(root, []nbtPathStep{step})
	return !ok || yield(child)
}

func nbtPathCompoundMatches(value any, pattern map[string]any) bool {
	tag, ok := value.(map[string]any)
	return ok && nbtSubset(tag, pattern)
}

func nbtSequenceLength(value any) int {
	switch list := value.(type) {
	case nbt.List:
		return len(list.Items)
	case []any:
		return len(list)
	case []byte:
		return len(list)
	case []int32:
		return len(list)
	case []int64:
		return len(list)
	default:
		return 0
	}
}

// nbtSet writes the final key or index once the path's parents resolve.
func nbtSet(root map[string]any, steps []nbtPathStep, val any) bool {
	if !slices.ContainsFunc(steps, func(step nbtPathStep) bool {
		return step.match != nil || step.allIndices
	}) {
		return nbtSetSingle(root, steps, val)
	}
	paths, _ := prepareDataModifyPaths(root, steps, "set", val)
	changed := false
	for _, path := range paths {
		if nbtSetSingle(root, path, nbtDeepCopy(val)) {
			changed = true
		}
	}
	return changed
}

func nbtSetSingle(root map[string]any, steps []nbtPathStep, val any) bool {
	if len(steps) == 0 {
		return false
	}
	last := steps[len(steps)-1]
	parents := steps[:len(steps)-1]
	if last.allIndices {
		return nbtSetAll(root, parents, val) > 0
	}
	parent, ok := nbtGet(root, parents)
	if !ok {
		return false
	}
	if last.isIndex {
		length := nbtSequenceLength(parent)
		index := nbtRelativeIndex(last.index, length)
		if index < 0 || index >= length {
			return false
		}
		switch l := parent.(type) {
		case nbt.List:
			items := nbtListItems(l)
			items[index] = val
			_, changed := nbtWriteRec(root, parents, func(any) (any, bool) {
				return snbtListValue(items), true
			})
			return changed
		case []any:
			l[index] = val
		case []byte:
			return setNumericNBT(l, index, val)
		case []int32:
			return setNumericNBT(l, index, val)
		case []int64:
			return setNumericNBT(l, index, val)
		default:
			return false
		}
		return true
	}
	m, ok := parent.(map[string]any)
	if !ok {
		return false
	}
	m[last.key] = val
	return true
}

func modifyDataPath(root map[string]any, path string, steps []nbtPathStep, op string, idx int, sources []any) (int, *reply) {
	insertion := false
	switch op {
	case "set":
	case "append", "prepend", "insert":
		insertion = true
	case "merge":
		// Fold the source snapshots before resolving or changing the target.
		// The target sees only the final overlay.
		var merged map[string]any
		for _, source := range sources {
			tag, ok := source.(map[string]any)
			if !ok {
				return 0, errp(dataQueryFailure("commands.data.modify.expected_object", snbtCompact(source)))
			}
			if merged == nil {
				merged = tag
			} else {
				nbtMergeInto(merged, tag)
			}
		}
		sources = []any{merged}
	default:
		return 0, errp(dataWriteUnchanged())
	}
	paths, end := prepareDataModifyPaths(root, steps, op, sources[0])
	if end != 0 {
		return 0, errp(dataQueryFailure("arguments.nbtpath.nothing_found", path[:end]))
	}
	count := 0
	for _, targetPath := range paths {
		target, found := nbtGet(root, targetPath)
		if op == "merge" && found {
			if _, ok := target.(map[string]any); !ok {
				return 0, errp(dataQueryFailure("commands.data.modify.expected_object", snbtCompact(target)))
			}
		}
		targetIndex := idx
		if insertion {
			if !found {
				continue
			}
			var compatible bool
			var bad *reply
			targetIndex, compatible, bad = dataListInsertionIndex(target, op, idx, sources)
			if bad != nil {
				return 0, bad
			}
			if !compatible {
				continue
			}
		}
		values := sources
		if len(paths) > 1 {
			values = make([]any, len(sources))
			for i, source := range sources {
				values[i] = nbtDeepCopy(source)
			}
		}
		if last := len(targetPath) - 1; last >= 0 && targetPath[last].allIndices {
			count += nbtSetAll(root, targetPath[:last], values[len(values)-1])
		} else if nbtModify(root, targetPath, op, targetIndex, values) {
			count++
		}
	}
	if count == 0 {
		return 0, errp(dataWriteUnchanged())
	}
	return count, nil
}

func dataListInsertionIndex(target any, op string, index int, sources []any) (int, bool, *reply) {
	switch target.(type) {
	case nbt.List, []any:
	case []byte, []int32, []int64:
		if !slices.ContainsFunc(sources, func(source any) bool {
			_, ok := nbtArrayNumber(source, false)
			return ok
		}) {
			return 0, false, nil
		}
	default:
		return 0, false, errp(dataQueryFailure("commands.data.modify.expected_list", snbtCompact(target)))
	}
	length := nbtSequenceLength(target)
	switch op {
	case "append":
		index = length
	case "prepend":
		index = 0
	case "insert":
		index = nbtRelativeIndex(index, length+1)
	}
	if index < 0 || index > length {
		return 0, false, errp(dataQueryFailure("commands.data.modify.invalid_index", int32(index)))
	}
	return index, true, nil
}

// nbtRemove deletes every matched value and returns the count. The root
// compound itself cannot be removed.
func nbtRemove(root map[string]any, steps []nbtPathStep) int {
	_, removed := nbtRemoveRec(root, steps)
	return removed
}

func nbtRemoveRec(current any, steps []nbtPathStep) (any, int) {
	if len(steps) == 0 {
		return current, 0
	}
	step, rest := steps[0], steps[1:]
	if step.isIndex {
		return nbtRemoveSequence(current, step, rest)
	}
	if step.match != nil {
		if nbtPathCompoundMatches(current, step.match) {
			return nbtRemoveRec(current, rest)
		}
		return current, 0
	}
	compound, ok := current.(map[string]any)
	if !ok {
		return current, 0
	}
	child, ok := compound[step.key]
	if !ok {
		return current, 0
	}
	// A named compound filter is represented by a key and a filter.
	if len(rest) == 0 || (len(rest) == 1 && rest[0].match != nil &&
		!rest[0].isIndex && nbtPathCompoundMatches(child, rest[0].match)) {
		delete(compound, step.key)
		return current, 1
	}
	replacement, removed := nbtRemoveRec(child, rest)
	if removed > 0 {
		compound[step.key] = replacement
	}
	return current, removed
}

func nbtRemoveSequence(value any, step nbtPathStep, rest []nbtPathStep) (any, int) {
	switch list := value.(type) {
	case nbt.List:
		items, removed := nbtRemoveList(list.Items, step, rest)
		list.Items = items
		return list, removed
	case []any:
		return nbtRemoveList(list, step, rest)
	}
	if len(rest) != 0 || step.match != nil {
		return value, 0
	}
	switch list := value.(type) {
	case []byte:
		return nbtRemoveArray(list, step)
	case []int32:
		return nbtRemoveArray(list, step)
	case []int64:
		return nbtRemoveArray(list, step)
	}
	return value, 0
}

func nbtRemoveList(items []any, step nbtPathStep, rest []nbtPathStep) ([]any, int) {
	start, end := 0, len(items)
	if !step.allIndices {
		start = nbtRelativeIndex(step.index, len(items))
		if start < 0 || start >= len(items) {
			return items, 0
		}
		end = start + 1
	}
	if len(rest) == 0 {
		if step.match == nil {
			return slices.Delete(items, start, end), end - start
		}
		before := len(items)
		items = slices.DeleteFunc(items, func(item any) bool {
			return nbtPathCompoundMatches(item, step.match)
		})
		return items, before - len(items)
	}
	removed := 0
	for i := start; i < end; i++ {
		if step.match == nil || nbtPathCompoundMatches(items[i], step.match) {
			replacement, count := nbtRemoveRec(items[i], rest)
			if count > 0 {
				items[i] = replacement
				removed += count
			}
		}
	}
	return items, removed
}

func nbtRemoveArray[T any](items []T, step nbtPathStep) ([]T, int) {
	if step.allIndices {
		return items[:0], len(items)
	}
	index := nbtRelativeIndex(step.index, len(items))
	if index < 0 || index >= len(items) {
		return items, 0
	}
	return slices.Delete(items, index, index+1), 1
}

func nbtRelativeIndex(index, length int) int {
	if index < 0 {
		return index + length
	}
	return index
}

// nbtModify writes resolved sources into the target. A merge receives a
// single combined source. Insertion indices are already resolved.
func nbtModify(root map[string]any, steps []nbtPathStep, op string, idx int, sources []any) bool {
	if op == "set" {
		val := sources[len(sources)-1]
		if existing, ok := nbtGet(root, steps); ok && equalDataTags(existing, val) {
			return false
		}
		return nbtSetSingle(root, steps, val)
	}
	_, ok := nbtWriteRec(root, steps, func(target any) (any, bool) {
		switch op {
		case "merge":
			dm, ok1 := target.(map[string]any)
			sm, ok2 := sources[0].(map[string]any)
			if !ok1 || !ok2 {
				return nil, false
			}
			return dm, nbtMergeInto(dm, sm)
		case "append", "prepend", "insert":
			switch l := target.(type) {
			case nbt.List:
				items := slices.Insert(nbtListItems(l), idx, sources...)
				return snbtListValue(items), true
			case []any:
				return slices.Insert(l, idx, sources...), true
			case []byte:
				return insertNumericNBT(l, idx, sources)
			case []int32:
				return insertNumericNBT(l, idx, sources)
			case []int64:
				return insertNumericNBT(l, idx, sources)
			default:
				return nil, false
			}
		}
		return nil, false
	})
	return ok
}

func insertNumericNBT[T byte | int32 | int64](list []T, index int, values []any) ([]T, bool) {
	numbers := make([]T, 0, len(values))
	for _, value := range values {
		if number, ok := numericNBTElement[T](value); ok {
			numbers = append(numbers, number)
		}
	}
	if len(numbers) == 0 {
		return list, false
	}
	return slices.Insert(list, index, numbers...), true
}

func setNumericNBT[T byte | int32 | int64](list []T, index int, value any) bool {
	number, ok := numericNBTElement[T](value)
	if ok {
		list[index] = number
	}
	return ok
}

func numericNBTElement[T byte | int32 | int64](value any) (T, bool) {
	var element T
	_, wide := any(element).(int64)
	number, ok := nbtArrayNumber(value, wide)
	return T(number), ok
}

func nbtArrayNumber(value any, wide bool) (int64, bool) {
	var number float64
	switch value := value.(type) {
	case float32:
		number = float64(value)
	case float64:
		number = value
	default:
		return nbtNumber(value)
	}
	if !wide {
		return int64(dataNumericResult(number)), true
	}
	switch {
	case math.IsNaN(number):
		return 0, true
	case number >= math.MaxInt64:
		return math.MaxInt64, true
	case number <= math.MinInt64:
		return math.MinInt64, true
	}
	return int64(math.Floor(number)), true
}

// nbtWriteRec descends cur to steps and replaces the target with
// fn(target), rebuilding list headers on the way back so a replaced
// slice reaches the parent map.
func nbtWriteRec(cur any, steps []nbtPathStep, fn func(any) (any, bool)) (any, bool) {
	if len(steps) == 0 {
		return fn(cur)
	}
	st := steps[0]
	if st.isIndex {
		st.index = nbtRelativeIndex(st.index, nbtSequenceLength(cur))
		switch l := cur.(type) {
		case nbt.List:
			if st.index < 0 || st.index >= len(l.Items) {
				return nil, false
			}
			items := nbtListItems(l)
			nv, ok := nbtWriteRec(items[st.index], steps[1:], fn)
			if !ok {
				return nil, false
			}
			items[st.index] = nv
			return snbtListValue(items), true
		case []any:
			if st.index < 0 || st.index >= len(l) {
				return nil, false
			}
			nv, ok := nbtWriteRec(l[st.index], steps[1:], fn)
			if !ok {
				return nil, false
			}
			l[st.index] = nv
			return l, true
		}
		return nil, false
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, false
	}
	nv, ok := nbtWriteRec(m[st.key], steps[1:], fn)
	if !ok {
		return nil, false
	}
	m[st.key] = nv
	return m, true
}

// nbtMergeInto merges src's compound keys into dst and reports a change.
// Nested compounds merge recursively. Other tags replace the old value.
func nbtMergeInto(dst map[string]any, src any) bool {
	m, ok := src.(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for k, v := range m {
		previous := dst[k]
		if dm, ok1 := previous.(map[string]any); ok1 {
			if sm, ok2 := v.(map[string]any); ok2 {
				if nbtMergeInto(dm, sm) {
					changed = true
				}
				continue
			}
		}
		if !equalDataTags(previous, v) {
			dst[k] = v
			changed = true
		}
	}
	return changed
}

func equalDataTags(left, right any) bool {
	switch left := left.(type) {
	case nbt.List:
		// The element encoding and nil backing slice do not distinguish
		// an empty stored list from an empty SNBT list.
		right, ok := right.(nbt.List)
		return ok && slices.EqualFunc(left.Items, right.Items, equalDataTags)
	case map[string]any:
		right, ok := right.(map[string]any)
		return ok && maps.EqualFunc(left, right, equalDataTags)
	case []byte:
		right, ok := right.([]byte)
		return ok && slices.Equal(left, right)
	case []int32:
		right, ok := right.([]int32)
		return ok && slices.Equal(left, right)
	case []int64:
		right, ok := right.([]int64)
		return ok && slices.Equal(left, right)
	}
	return reflect.DeepEqual(left, right)
}

func dataWriteUnchanged() reply {
	r := componentReply(commandError("commands.data.merge.failed"))
	r.hasResult = true
	return r
}

func dataWriteSuccess(message component, count int) reply {
	r := opsEchoReply(message)
	r.result, r.hasResult = count, true
	return r
}

// fieldValue preserves a supplied numeric tag's NBT width. An absent
// key is nil, as it would be in a decoded native compound.
func (t *snbtTag) fieldValue(key string) any {
	if v := t.vals[key]; v != nil {
		return snbtToValue(v)
	}
	return nil
}

// snbtToValue converts a parsed SNBT tag to the value form the block
// entity stores carry: compounds to maps, lists to nbt.List (or the
// typed Go slices for [B;]/[I;]/[L;] arrays), numbers to the suffix's
// Go width.
func snbtToValue(t *snbtTag) any {
	switch t.kind {
	case snbtCompound:
		m := make(map[string]any, len(t.vals))
		for k, v := range t.vals {
			m[k] = snbtToValue(v)
		}
		return m
	case snbtList:
		switch t.str {
		case "B":
			out := make([]byte, 0, len(t.items))
			for _, it := range t.items {
				n, _ := strconv.ParseInt(strings.TrimSuffix(it.num, "b"), 10, 8)
				out = append(out, byte(n))
			}
			return out
		case "I":
			out := make([]int32, 0, len(t.items))
			for _, it := range t.items {
				n, _ := strconv.ParseInt(strings.TrimRight(it.num, "bBsSiI"), 10, 32)
				out = append(out, int32(n))
			}
			return out
		case "L":
			out := make([]int64, 0, len(t.items))
			for _, it := range t.items {
				n, _ := strconv.ParseInt(strings.TrimSuffix(it.num, "L"), 10, 64)
				out = append(out, int64(n))
			}
			return out
		}
		items := make([]any, 0, len(t.items))
		for _, it := range t.items {
			items = append(items, snbtToValue(it))
		}
		return snbtListValue(items)
	case snbtString:
		return t.str
	case snbtNumber:
		return snbtNumValue(t.num)
	}
	return nil
}

// Mixed lists store noncompound elements inside empty-key wrappers.
func snbtListValue(items []any) nbt.List {
	if len(items) == 0 {
		return nbt.List{Items: items}
	}
	elem := snbtListTagOf(items[0])
	for _, item := range items[1:] {
		if snbtListTagOf(item) != elem {
			for i, item := range items {
				if _, ok := item.(map[string]any); !ok {
					items[i] = map[string]any{"": item}
				}
			}
			elem = nbt.TagCompound
			break
		}
	}
	return nbt.List{Elem: elem, Items: items}
}

func nbtListItems(list nbt.List) []any {
	if list.Elem != nbt.TagCompound {
		return list.Items
	}
	items := make([]any, len(list.Items))
	for i, item := range list.Items {
		items[i] = nbtListItem(item)
	}
	return items
}

// nbtListItem decodes the empty-key wrapper of a logical list element.
func nbtListItem(item any) any {
	if wrapper, ok := item.(map[string]any); ok && len(wrapper) == 1 {
		if wrapped, ok := wrapper[""]; ok {
			return wrapped
		}
	}
	return item
}

// snbtNumValue parses a canonical SNBT number — "3b", "5", "1.5d",
// "-2L" — into its typed Go value, defaulting to int or double.
func snbtNumValue(num string) any {
	if len(num) == 0 {
		return int32(0)
	}
	last := num[len(num)-1]
	body := num
	if strings.IndexByte("bBsSlLfFdD", last) >= 0 {
		body = num[:len(num)-1]
	}
	switch last {
	case 'b', 'B':
		n, _ := strconv.ParseInt(body, 10, 8)
		return int8(n)
	case 's', 'S':
		n, _ := strconv.ParseInt(body, 10, 16)
		return int16(n)
	case 'l', 'L':
		n, _ := strconv.ParseInt(body, 10, 64)
		return int64(n)
	case 'f', 'F':
		f, _ := strconv.ParseFloat(body, 32)
		return float32(f)
	case 'd', 'D':
		f, _ := strconv.ParseFloat(body, 64)
		return f
	}
	if strings.IndexAny(num, ".eE") >= 0 {
		f, _ := strconv.ParseFloat(num, 64)
		return f
	}
	n, err := strconv.ParseInt(num, 10, 32)
	if err != nil {
		f, _ := strconv.ParseFloat(num, 64)
		return f
	}
	return int32(n)
}

// snbtListTagOf reports a Go value's NBT tag id for list typing.
func snbtListTagOf(v any) byte {
	switch v.(type) {
	case int8:
		return nbt.TagByte
	case int16:
		return nbt.TagShort
	case int32:
		return nbt.TagInt
	case int64:
		return nbt.TagLong
	case float32:
		return nbt.TagFloat
	case float64:
		return nbt.TagDouble
	case []byte:
		return nbt.TagByteArray
	case string:
		return nbt.TagString
	case nbt.List:
		return nbt.TagList
	case map[string]any:
		return nbt.TagCompound
	case []int32:
		return nbt.TagIntArray
	case []int64:
		return nbt.TagLongArray
	}
	return nbt.TagString
}

// nbtPretty renders a queried tag the way the real server prints it:
// the flat element list — punctuation as {"":txt} literals, keys in
// aqua, numbers in gold with a red suffix letter, strings in green
// inside quote literals — wrapped by the caller's {"":""} spacer.
func nbtPretty(v any) []component {
	return nbtPrettyElems(v)
}

func nbtPrettyElems(v any) []component { return nbtPrettyElemsSeq(v, nil) }

// A queried list of compounds retains the write order of each element.
func nbtPrettyElemsSeq(v any, seq []string) []component {
	return queryItemOrders(nil).elements(v, seq)
}

func (o queryItemOrders) elements(v any, seq []string) []component {
	switch t := v.(type) {
	case map[string]any:
		if seq == nil {
			seq = o.keys(t)
		}
		return o.compound(t, seq)
	case nbt.List:
		out := []component{{emptyKey: "["}}
		for i, it := range t.Items {
			it = nbtListItem(it)
			// String and compound elements carry the same {"": ""}
			// preamble a compound's keys do; numbers and arrays don't.
			switch it.(type) {
			case string, map[string]any:
				out = append(out, component{emptyKey: "", forceCompound: true})
			}
			out = append(out, o.elements(it, seq)...)
			if i+1 < len(t.Items) {
				out = append(out, component{emptyKey: ","}, component{emptyKey: " "})
			}
		}
		out = append(out, component{emptyKey: "]"})
		return out
	case []any:
		return o.elements(nbt.List{Elem: 0, Items: t}, seq)
	case string:
		// The pretty printer quotes strings with the delimiter that
		// needs no escapes: double quotes normally, single quotes when
		// the text carries a double quote.
		q := "\""
		if strings.Contains(t, "\"") && !strings.Contains(t, "'") {
			q = "'"
		}
		return []component{
			{emptyKey: q},
			{color: "green", text: t},
			{emptyKey: q},
		}
	case int8:
		return nbtNumPretty(strconv.FormatInt(int64(t), 10), "b")
	case int16:
		return nbtNumPretty(strconv.FormatInt(int64(t), 10), "s")
	case int32:
		return nbtNumPretty(strconv.FormatInt(int64(t), 10), "")
	case int64:
		return nbtNumPretty(strconv.FormatInt(t, 10), "L")
	case float32:
		return nbtNumPretty(javaFloatStr32(t), "f")
	case float64:
		return nbtNumPretty(javaFloatStr(t), "d")
	case []byte:
		return nbtArrayPretty("B", "b", len(t), func(i int) string { return strconv.Itoa(int(int8(t[i]))) })
	case []int32:
		return nbtArrayPretty("I", "", len(t), func(i int) string { return strconv.Itoa(int(t[i])) })
	case []int64:
		return nbtArrayPretty("L", "L", len(t), func(i int) string { return strconv.FormatInt(t[i], 10) })
	}
	return []component{{emptyKey: strconv.Itoa(0)}}
}

// compound renders a compound in HashMap bucket order — seq is
// the write order for same-bucket ties (nil = alphabetical fallback).
func (o queryItemOrders) compound(t map[string]any, seq []string) []component {
	out := []component{{emptyKey: "{"}}
	var keys []string
	if seq != nil {
		keys = nbt.OrderedKeysSeq(t, seq)
	} else {
		keys = nbt.OrderedKeys(t)
	}
	for i, k := range keys {
		out = append(out, component{emptyKey: "", forceCompound: true})
		// A key outside SNBT's unquoted-name alphabet ([0-9a-zA-Z_.+-])
		// prints quoted: vanilla emits text:"\"" with the aqua key and
		// the closing quote as extra children.
		if !nbtUnquotedKey(k) {
			out = append(out, component{text: "\"", extra: []component{
				{color: "aqua", text: k},
				{emptyKey: "\""},
			}})
		} else {
			out = append(out, component{color: "aqua", text: k})
		}
		out = append(out,
			component{emptyKey: ":"},
			component{emptyKey: " "})
		if child, ok := t[k].(map[string]any); ok && k == "minecraft:equippable" {
			out = append(out, o.compound(child, equipmentFieldOrder)...)
		} else if child, ok := t[k].(map[string]any); ok && k == "Pose" && slices.Contains(seq, "Passengers") {
			out = append(out, o.compound(child, standLimbs[:])...)
		} else if k == "CustomName" && slices.Contains(seq, "Passengers") || (k == "extra" || k == "with") && slices.Equal(seq, nameComponentSeq) {
			out = append(out, o.elements(t[k], nameComponentSeq)...)
		} else if child, ok := t[k].(map[string]any); ok && k == "DisplayState" && slices.Contains(seq, "Passengers") {
			out = append(out, o.compound(child, entityStateSeq)...)
		} else if child, ok := t[k].(map[string]any); ok && k == "Properties" && slices.Equal(seq, entityStateSeq) {
			out = append(out, o.compound(child, statePropertiesSeq(child))...)
		} else if k == "active_effects" && slices.Contains(seq, k) || k == "hidden_effect" && slices.Equal(seq, effectSaveSeq) {
			out = append(out, o.elements(t[k], effectSaveSeq)...)
		} else if k == "Passengers" && slices.Contains(seq, k) {
			out = append(out, o.elements(t[k], passengerSaveSeq)...)
		} else {
			out = append(out, o.elements(t[k], nil)...)
		}
		if i+1 < len(keys) {
			out = append(out, component{emptyKey: ","}, component{emptyKey: " "})
		}
	}
	out = append(out, component{emptyKey: "}"})
	return out
}

// nbtUnquotedKey is vanilla's isAllowedInUnquotedName: digits, ASCII
// letters, and _ - . + print bare; anything else quotes the key.
func nbtUnquotedKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' ||
			c >= 'A' && c <= 'Z' || c == '_' || c == '-' ||
			c == '.' || c == '+') {
			return false
		}
	}
	return true
}

// Format at the width of the NBT tag. Widening a float before choosing
// the shortest digits would expose its binary rounding error.
func javaFloatStr(f float64) string   { return javaDecimal(f, 64) }
func javaFloatStr32(f float32) string { return javaDecimal(float64(f), 32) }

func javaDecimal(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	if a := math.Abs(f); a == 0 || a >= 1e-3 && a < 1e7 {
		text := strconv.FormatFloat(f, 'f', -1, bits)
		if !strings.Contains(text, ".") {
			text += ".0"
		}
		return text
	}
	// The exponent has neither a plus sign nor zero padding. Scientific
	// notation needs at least two significant digits. For the smallest
	// subnormal values rounding again can also change the exponent.
	text := strconv.FormatFloat(f, 'E', -1, bits)
	if !strings.Contains(text, ".") {
		text = strconv.FormatFloat(f, 'E', 1, bits)
	}
	mantissa, exponent, _ := strings.Cut(text, "E")
	power, _ := strconv.Atoi(exponent)
	return mantissa + "E" + strconv.Itoa(power)
}

// nbtNumPretty renders a number: the digits in gold, then the suffix
// letter in red when the tag carries one (ints and shorts share "s"? —
// vanilla prints the raw suffix the tag writes: byte b, short s,
// long l, float f, double d; ints carry none).
func nbtNumPretty(digits, suffix string) []component {
	out := []component{{color: "gold", text: digits}}
	if suffix != "" {
		out = append(out, component{color: "red", text: suffix})
	}
	return out
}

// nbtArrayPretty renders a typed array [I;-1,2]: the element letter
// in red, "; " then the bare gold digits with no element preamble.
func nbtArrayPretty(letter, suffix string, n int, digits func(int) string) []component {
	out := []component{
		{emptyKey: "["},
		{color: "red", text: letter},
		{emptyKey: ";"},
	}
	if n > 0 {
		out = append(out, component{emptyKey: " "})
	}
	for i := 0; i < n; i++ {
		out = append(out, nbtNumPretty(digits(i), suffix)...)
		if i+1 < n {
			out = append(out, component{emptyKey: ","}, component{emptyKey: " "})
		}
	}
	out = append(out, component{emptyKey: "]"})
	return out
}
