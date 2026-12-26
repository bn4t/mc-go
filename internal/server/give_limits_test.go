package server

import (
	"testing"

	"mc-go/internal/world"
)

// The selected hand and offhand accept matching remainders before
// the rest of the hotbar. Equal limits alone do not make stacks equal.
func TestGrantStackLimits(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "GiveLimits", .5, 70, .5)
	p.setMode(GameModeSurvival)
	p.held.Store(2)
	const token = "stick[max_stack_size=4,damage=0]"
	it, _, ok := s.parseItemStack([]string{token}, 1)
	if !ok {
		t.Fatal("parse")
	}
	p.inv[36] = it.withCount(3)
	p.inv[36].Limits.ZeroDamage = false
	p.inv[37], p.inv[38], p.inv[45] = it.withCount(3), it.withCount(2), it.withCount(3)
	s.runGive("GiveLimits", []string{"@s", token, "9"})
	for i, want := range map[int16]int32{36: 3, 37: 4, 38: 4, 39: 4, 40: 1, 45: 4} {
		got := p.inv[i]
		if got.Count != want || got.stackLimit() != 4 || got.Stackable(it) != (i != 36) {
			t.Errorf("slot %d count %d patch %+v", i, got.Count, got.Limits)
		}
	}
	before := p.inv
	for _, args := range [][]string{{"@s", token, "401"}, {"@s", "air", "100"}, {"@s", "air[max_stack_size=20]", "101"}, {"@s", "stone", "2147483647"}} {
		s.runGive("GiveLimits", args)
		if p.inv != before {
			t.Fatalf("%v changed inventory", args)
		}
	}
}

func TestGrantStackOverflow(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		p := slotTestSession(profile)
		p.server = s
		p.setMode(GameModeSurvival)
		for i := slotMainStart; i < slotOffhand; i++ {
			p.inv[i] = ItemStack{ID: world.ItemIDs["dirt"], Count: 64}
		}
		const token = "iron_sword[!max_damage,max_stack_size=7,damage=2]"
		it, _, ok := s.parseItemStack([]string{token}, 1)
		if !ok {
			t.Fatal(token)
		}
		p.inv[36] = it.withCount(5)
		p.inv[45] = it.withCount(6)
		var left ItemStack
		if version == 776 {
			left = s.queuePickupStack(p, it.withCount(7))
		} else {
			left, _ = p.addStackToSlots(it.withCount(7), false)
		}
		if left.Count != 4 || !left.Stackable(it) || p.inv[36].Count != 7 || p.inv[45].Count != 7 {
			t.Errorf("%d hotbar %d offhand %d remaining %d", version, p.inv[36].Count, p.inv[45].Count, left.Count)
		}
	}
}
