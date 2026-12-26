package server

func (tag *snbtTag) summonUUID() ([16]byte, bool) {
	if tag == nil {
		return [16]byte{}, false
	}
	return numericEntityUUID(tag.fieldValue("UUID"))
}

// An all-zero UUID supplied by the command is a real identity. Only
// the absence of a valid UUID requests normal ID generation.
func (m *Manager) spawnSummoned(tag *snbtTag, e *Entity) *Entity {
	if id, ok := tag.summonUUID(); ok {
		e.UUID = id
		return m.register(e)
	}
	return m.Spawn(e)
}

// Admission tests the destination dimension. Include dying entities
// until their actual removal. A remote namesake is a separate entity.
func (m *Manager) hasSummonUUID(dim string, id [16]byte) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, e := range m.byID {
		if e.Dim == dim && e.UUID == id {
			return true
		}
	}
	return false
}
