package server

import (
	"math"
	"mc-go/internal/world"
	"testing"
)

func TestMonsterRestBounds(t *testing.T) {
	s := simulationTestServer(t)
	p := &Session{server: s}
	p.uuid = [16]byte{7}
	p.setMode(GameModeSurvival)
	head := world.Pos{X: 10, Y: -60, Z: 11}
	e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("zombie"), NoAI: true, X: 10.5, Y: -60, Z: 11.5})
	check := func(label string, want bool) {
		t.Helper()
		if got := s.monstersPreventRest(p, head); got != want {
			t.Errorf("%s got %t want %t", label, got, want)
		}
	}
	check("same dimension", true)
	e.Dim = dimNether
	check("Nether", false)
	e.Dim = dimOverworld
	e.Dormant = true
	check("dormant", false)
	e.Dormant = false
	p.setMode(GameModeCreative)
	check("creative", false)
	p.setMode(GameModeAdventure)
	check("adventure", true)
	for _, edge := range []struct {
		name          string
		axis          *float64
		touch, inside float64
	}{
		{"east", &e.X, 18.5 + float64(float32(.3)), 10.5},
		{"west", &e.X, 2.5 - float64(float32(.3)), 10.5},
		{"south", &e.Z, 19.5 + float64(float32(.3)), 11.5},
		{"north", &e.Z, 3.5 - float64(float32(.3)), 11.5},
		{"above", &e.Y, -55, -60},
		{"below", &e.Y, -65 - float64(float32(1.95)), -60},
	} {
		*edge.axis = edge.touch
		check(edge.name+" touching", false)
		*edge.axis = math.Nextafter(edge.touch, edge.inside)
		check(edge.name+" overlapping", true)
		*edge.axis = edge.inside
	}
	e.Type = mustEntityType("zombified_piglin")
	check("calm", false)
	e.AngryAt[0] = 8
	check("other target", false)
	e.AngryAt = p.uuid
	check("sleeping player targeted", true)
	e.Type = mustEntityType("iron_golem")
	check("angry golem", false)
}
