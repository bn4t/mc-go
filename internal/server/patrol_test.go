package server

import "testing"

func TestPatrolCountdownRules(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	rules := []string{"minecraft:spawn_mobs", "minecraft:spawn_monsters", "minecraft:spawn_patrols"}
	for _, key := range rules {
		s.gameRules[key] = "true"
	}
	for _, disabled := range rules {
		s.patrolNext = 2
		s.gameRules[disabled] = "false"
		for range 3 {
			s.patrolTickStep()
		}
		if s.patrolNext != 2 {
			t.Fatalf("%s disabled, countdown moved to %d", disabled, s.patrolNext)
		}
		s.gameRules[disabled] = "true"
		s.patrolTickStep()
		if s.patrolNext != 1 {
			t.Fatalf("%s reenabled, countdown %d", disabled, s.patrolNext)
		}
		s.patrolTickStep()
		if s.patrolNext < 12000 || s.patrolNext >= 13200 {
			t.Fatalf("rearmed countdown %d", s.patrolNext)
		}
	}
}
