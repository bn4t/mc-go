package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestMenuUseSharedCounters(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "Counter", 0.5, 0.5, 0.5)
	for _, role := range []byte{GameModeSurvival, GameModeSpectator, GameModeCreative} {
		p.setMode(role)
		for _, name := range []string{
			"anvil", "chipped_anvil", "damaged_anvil",
			"shulker_box", "red_shulker_box", "purple_shulker_box",
			"enchanting_table", "crafter", "dispenser", "dropper", "brewing_stand"} {
			p.recordMenuUse(name)
		}
	}
	want := map[string]int32{"interact_with_anvil": 6, "open_shulker_box": 6,
		"inspect_dispenser": 2, "inspect_dropper": 2, "interact_with_brewingstand": 2}
	if p.stats.totalCount() != len(want) {
		t.Fatalf("unexpected counters %v", p.stats.snapshot())
	}
	for name, count := range want {
		id, ok := CustomStatID(name)
		if got := p.stats.value(statKey{statCustom, id}); !ok || got != count {
			t.Fatalf("%s got %d want %d", name, got, count)
		}
	}
}
func TestEnderChestMenuAccess(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "Ender", 0.5, 0.5, 0.5)
	pos := world.Pos{X: 4, Y: 4, Z: 4}
	block, _ := world.BlockState("ender_chest")
	s.setBlockAndBroadcast("Ender", pos, block)
	for _, tc := range []struct {
		mode  byte
		above world.Block
		open  bool
	}{
		{GameModeSpectator, world.Air, false}, {GameModeSurvival, world.Stone, false}, {GameModeSurvival, world.Air, true},
	} {
		p.setMode(tc.mode)
		s.setBlockAndBroadcast("Ender", world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z}, tc.above)
		if !s.openBlockMenu(p, block, pos) {
			t.Fatal("unhandled ender chest")
		}
		if (p.window != nil) != tc.open {
			t.Fatalf("mode %d above %v window %v", tc.mode, tc.above, p.window != nil)
		}
	}
	if p.window.ender == nil || p.window.id != 1 {
		t.Fatalf("first ender ID %v", p.window.id)
	}
	if got := p.stats.value(statKey{statCustom, CustomStatIDs["open_enderchest"]}); got != 1 {
		t.Fatalf("ender chest count = %d", got)
	}
}
