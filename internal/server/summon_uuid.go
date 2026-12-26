package server

import "strings"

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

// A conflict with an existing record rejects the complete tree. Even a
// rejected summon consumes the runtime IDs of every constructed entity.
// Inspect all valid children, including those after a conflicting UUID.
func (m *Manager) inspectSummon(dim, kind string, tag *snbtTag) (int32, bool) {
	n := int32(1)
	if kind == "ender_dragon" {
		n += 8
	}
	if tag == nil {
		return n, false
	}
	id, ok := tag.summonUUID()
	conflict := ok && m.hasSummonUUID(dim, id)
	list := tag.vals["Passengers"]
	if list != nil && list.kind == snbtList {
		for _, sub := range list.items {
			name, ok := passengerType(sub)
			if !ok {
				continue
			}
			count, busy := m.inspectSummon(dim, name, sub)
			n += count
			conflict = conflict || busy
		}
	}
	return n, conflict
}

func passengerType(sub *snbtTag) (string, bool) {
	if sub == nil || sub.vals["id"] == nil {
		return "", false
	}
	name := strings.TrimPrefix(sub.vals["id"].str, "minecraft:")
	_, ok := EntityTypeID(name)
	return name, ok && name != "player"
}

// A repeated UUID in the same summon still produces a passenger object.
// Only the first record joins the world. Keep any subsequent object on
// its vehicle, out of selectors, UUID resolution and normal entity ticks.
func (s *Server) assignPassengerUUID(veh, rider *Entity, tag *snbtTag) {
	id, ok := tag.summonUUID()
	if !ok {
		return
	}
	if s.entities.hasSummonUUID(veh.Dim, id) {
		s.entities.Remove(rider.ID)
		if veh.unlistedPassengers == nil {
			veh.unlistedPassengers = make(map[int32]*Entity)
		}
		veh.unlistedPassengers[rider.ID] = rider
	}
	rider.UUID = id
}

func (m *Manager) passengerRecord(veh *Entity, id int32) (*Entity, bool) {
	if guest := veh.unlistedPassengers[id]; guest != nil {
		return guest, true
	}
	return m.GetPtr(id)
}
