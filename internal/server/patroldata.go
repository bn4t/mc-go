package server

import (
	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func readPatrolTags(e *Entity, tag *snbtTag) {
	get := func(key string) any {
		if v := tag.vals[key]; v != nil {
			return snbtToValue(v)
		}
		return nil
	}
	loadPatrolFields(e, get("PatrolLeader"), get("Patrolling"), get("patrol_target"))
}

// Saving a flag does not confer the other flag, a banner or a destination.
// Loading an absent or rejected target also clears a previous live target.
func loadPatrolFields(e *Entity, leader, active, target any) {
	l, _ := numericNBTElement[byte](leader)
	a, _ := numericNBTElement[byte](active)
	e.PatrolLeader = l != 0
	e.Patrolling = a != 0
	e.PatrolTarget, e.HasPatrolTarget = patrolBlockPos(target)
	if !e.Patrolling || !e.HasPatrolTarget {
		e.patrolPath = nil
		e.patrolLook, e.patrolWait = 0, 0
	}
}

// Block coordinates take the first three numeric values. List elements
// truncate toward zero, unlike the byte flags, which floor first.
func patrolBlockPos(v any) (world.Pos, bool) {
	var a [3]int32
	switch t := v.(type) {
	case []int32:
		return nbtIntVec3(t)
	case []byte:
		if len(t) < 3 {
			return world.Pos{}, false
		}
		for i := range a {
			a[i] = int32(int8(t[i]))
		}
	case []int64:
		if len(t) < 3 {
			return world.Pos{}, false
		}
		for i := range a {
			a[i] = int32(t[i])
		}
	case nbt.List:
		if len(t.Items) < 3 {
			return world.Pos{}, false
		}
		for i := range a {
			n, ok := nbtInt32(t.Items[i])
			if !ok {
				return world.Pos{}, false
			}
			a[i] = n
		}
	default:
		return world.Pos{}, false
	}
	return world.Pos{X: int(a[0]), Y: int(a[1]), Z: int(a[2])}, true
}
