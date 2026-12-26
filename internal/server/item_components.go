package server

// A stack patch first inherits the item defaults, then adds or removes
// specific components. The empty compound is still a present value.
func itemComponentPresent(id int32, key string, patch map[string]any) bool {
	if _, removed := patch["!"+key]; removed {
		return false
	}
	if _, added := patch[key]; added {
		return true
	}
	return defaultItemComponent(id, key)
}

func defaultItemComponent(id int32, key string) bool {
	for _, span := range itemComponentRanges[key] {
		if id < span.first {
			return false
		}
		if id <= span.last {
			return true
		}
	}
	return false
}
