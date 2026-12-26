package server

import "slices"

var executeRelations = []string{"owner", "leasher", "target", "attacker", "vehicle", "controller", "origin", "passengers"}

func validExecuteRelation(name string) bool { return slices.Contains(executeRelations, name) }

// A relation changes the executor. It does not move the command
// origin or limit it to the dimension selected by an earlier "in".
func (s *Server) executeRelated(subject *dataEntity, relation string) []*dataEntity {
	if subject == nil {
		return nil
	}
	e := s.entityPtr(subject)
	if e == nil && subject.mob != nil {
		if parent, ok := s.entities.GetPtr(subject.mob.Riding); ok && parent.unlistedPassengers[subject.mob.ID] == subject.mob {
			e = subject.mob
		}
	}
	if e == nil {
		return nil
	}
	var out []*dataEntity
	add := func(id int32) {
		if id == 0 {
			return
		}
		other, ok := s.entities.passengerRecord(e, id)
		if !ok || other.Dormant || other.presenceOnly {
			return
		}
		if other.Type == EntityTypePlayer {
			if p := s.sessionForEntityID(id); p != nil && p.state.Load() == StatePlay {
				out = append(out, &dataEntity{sess: p})
			}
			return
		}
		out = append(out, &dataEntity{mob: other})
	}
	switch relation {
	case "owner":
		name, _ := EntityTypeName(e.Type)
		if (hasTamableOwner(name) && e.tamed) || (mountScreenTypes[name] && e.mountOwnerSet) {
			add(s.relationUUID(e, e.ownerUUID, true))
		}
	case "vehicle":
		if subject.sess != nil {
			add(subject.sess.riding.Load())
		} else {
			add(e.Riding)
		}
	case "controller":
		add(s.tpControllingPassenger(e))
	case "passengers":
		for _, id := range e.Passengers {
			add(id)
		}
	}
	return out
}

// A saved reference may precede its target or survive it. Resolve
// against the current entities so a removed or later reloaded target
// cannot leave behind a stale runtime ID. Dying mobs remain eligible
// until removal, as long as their type meets the relationship's rules.
func (s *Server) relationUUID(source *Entity, id [16]byte, living bool) int32 {
	target := s.commandEntityByUUID(nil, s.dimensionByName(source.Dim), id)
	if target == nil || living && target.mob != nil && !target.mob.Living {
		return 0
	}
	return entityIDOf(target)
}
