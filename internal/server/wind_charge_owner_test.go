package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestWindOwnerResolution(t *testing.T) {
	s := simulationTestServer(t)
	id := []int32{12, 34, 56, -123}
	for _, name := range []string{"wind_charge", "breeze_wind_charge"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, X: 10.5, Y: 132.65, Z: 10.5})
		s.loadProjectileFlight(e, map[string]any{"Owner": id})
		if !e.HasProjOwner || e.ProjOwner != uuidFromInts(id) || e.Data != 0 || e.arrowShooter != 0 {
			t.Fatal("unresolved owner", name)
		}
		newOwner := func() *Entity {
			m := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, Living: true, X: 10.5, Y: 132, Z: 10.5})
			m.UUID = uuidFromInts(id)
			return m
		}
		original := newOwner()
		s.resolveProjectileOwner(e)
		if e.Data != original.ID || e.arrowShooter != original.ID || s.projOutsideOwnerRange(e, e.X, e.Y, e.Z) {
			t.Fatalf("%s initial owner=%d spawn=%d", name, e.arrowShooter, e.Data)
		}
		s.entities.Remove(original.ID)
		s.resolveProjectileOwner(e)
		if e.arrowShooter != 0 || e.Data != 0 || !e.HasProjOwner {
			t.Fatal("gone shooter", name)
		}
		replacement := newOwner()
		s.resolveProjectileOwner(e)
		if e.Data != replacement.ID || e.arrowShooter != replacement.ID || e.Data == original.ID {
			t.Fatal("stale owner reference", name)
		}
		e.MotionX = .25
		s.windChargeTick(e, name)
		if e.LeftOwner || !e.HasBeenShot {
			t.Fatalf("%s first flight flags %t/%t", name, e.LeftOwner, e.HasBeenShot)
		}
		e.MotionX = 2
		s.windChargeTick(e, name)
		if !e.LeftOwner {
			t.Fatal("owner not cleared", name)
		}
		s.entities.Remove(replacement.ID)
		s.entities.Remove(e.ID)
	}
}

func TestWindOwnerNumericFields(t *testing.T) {
	s := simulationTestServer(t)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("wind_charge"), Dim: dimOverworld})
	for _, c := range []struct {
		owner, flag any
		words       []int32
		set         bool
	}{
		{[]int32{-1, 2, 3, 4}, int32(1), []int32{-1, 2, 3, 4}, true},
		{nbt.List{Elem: nbt.TagInt, Items: []any{int32(5), int32(6), int32(7), int32(8)}}, .5, []int32{5, 6, 7, 8}, false},
		{[]int32{1, 2, 3}, int8(2), nil, true},
		{nil, "true", nil, false},
	} {
		s.loadProjectileFlight(e, map[string]any{"Owner": c.owner, "LeftOwner": c.flag, "HasBeenShot": c.flag})
		if e.HasProjOwner != (c.words != nil) || e.HasProjOwner && !reflect.DeepEqual(uuidInts(e.ProjOwner), c.words) || e.LeftOwner != c.set || e.HasBeenShot != c.set || e.arrowShooter != 0 {
			t.Errorf("input %+v resolved %v/%t flags %t/%t", c, e.ProjOwner, e.HasProjOwner, e.LeftOwner, e.HasBeenShot)
		}
	}
}
