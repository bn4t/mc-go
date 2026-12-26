package server

import (
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestFireworkHandBroadcasts(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Fireworks")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	const group = "minecraft:shared"
	st := ItemStack{ID: world.ItemIDs["firework_rocket"], Count: 4, UseCooldown: UseCooldownPatch{Seconds: 3, Group: group}}
	menu := func(want ...int32) {
		t.Helper()
		var got []int32
		for _, packet := range entityPackets(t, p) {
			switch packet.id {
			case p.ids().PlayCooldown, p.ids().PlayContainerSlot, p.ids().PlayContainerContent:
				got = append(got, packet.id)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("inventory sequence %#x want %#x", got, want)
		}
	}
	launch := func() {
		t.Helper()
		if !s.useFireworkPlace(p, 1, 0, -61, 0, 0, 1, 0, [3]float64{.5, 1, .5}) {
			t.Fatal("rocket click fell through")
		}
	}
	s.simulationAction(func() {
		p.inv[slotOffhand] = st
		p.invState.Store(32767)
		launch()
		launch()
		menu()
		if v := p.stackAt(slotOffhand); v.Count != 2 || v.UseCooldown != st.UseCooldown || !p.cooldownReady(group) {
			t.Fatalf("free launches left %+v, cooldowns %v", v, p.cooldowns)
		}
		s.flushInventoryChanges(p)
		menu(p.ids().PlayContainerSlot)
		if p.invState.Load() != 0 {
			t.Fatalf("block launch revision %d", p.invState.Load())
		}
		p.fallFlying = true
		launch()
		s.flushInventoryChanges(p)
		menu()
		s.useFireworkBoost(p, p.stackAt(slotOffhand), 1)
		menu(p.ids().PlayCooldown, p.ids().PlayContainerContent)
		p.fallFlying = false
		launch()
		s.flushInventoryChanges(p)
		menu()
		if p.stackAt(slotOffhand).Count != 1 || p.cooldownReady(group) || p.invState.Load() != 1 {
			t.Fatalf("boost and retry count %d cooldowns %v state %d", p.stackAt(slotOffhand).Count, p.cooldowns, p.invState.Load())
		}
		p.statMu.Lock()
		defer p.statMu.Unlock()
		if got := p.ensureStats().counts[statKey{statUsed, st.ID}]; got != 3 {
			t.Fatalf("rocket uses %d, want 3", got)
		}
	})
}
