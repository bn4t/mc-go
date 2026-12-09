package server

import "mc-go/internal/nbt"

// nbtSetAll replaces the contents of the sequence selected by parents.
// Its result counts values that differ from the input before coercion.
func nbtSetAll(root map[string]any, parents []nbtPathStep, value any) int {
	count := 0
	nbtWriteRec(root, parents, func(target any) (any, bool) {
		switch list := target.(type) {
		case nbt.List:
			var items []any
			items, count = replaceNBTListItems(nbtListItems(list), value)
			if count > 0 {
				list = snbtListValue(items)
			}
			return list, true
		case []any:
			list, count = replaceNBTListItems(list, value)
			return list, true
		case []byte:
			list, count = replaceNBTArrayItems(list, value)
			return list, true
		case []int32:
			list, count = replaceNBTArrayItems(list, value)
			return list, true
		case []int64:
			list, count = replaceNBTArrayItems(list, value)
			return list, true
		default:
			return target, false
		}
	})
	return count
}

func replaceNBTListItems(items []any, value any) ([]any, int) {
	if len(items) == 0 {
		return append(items, nbtDeepCopy(value)), 1
	}
	count := 0
	for i, previous := range items {
		if !equalDataTags(previous, value) {
			items[i] = nbtDeepCopy(value)
			count++
		}
	}
	return items, count
}

func replaceNBTArrayItems[T byte | int32 | int64](items []T, value any) ([]T, int) {
	replacement, numeric := numericNBTElement[T](value)
	// Java 26.2 reports one attempted insertion into an empty array, even
	// when the array rejects the value. An incompatible replacement of
	// a populated array leaves it empty with a result of zero.
	if len(items) == 0 {
		if numeric {
			items = append(items, replacement)
		}
		return items, 1
	}
	if !numeric {
		return items[:0], 0
	}
	input, sameType := value.(T)
	if _, bytes := any(replacement).(byte); bytes {
		byteValue, same := value.(int8)
		input, sameType = T(byteValue), same
	}
	count := 0
	for i, previous := range items {
		if !sameType || previous != input {
			items[i] = replacement
			count++
		}
	}
	return items, count
}
