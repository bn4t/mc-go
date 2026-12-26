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
	if e == nil {
		return nil
	}
	var out []*dataEntity
	add := func(id int32) {
		if id == 0 {
			return
		}
		other, ok := s.entities.GetPtr(id)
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
