package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestDrinkSlotReplacementInterrupt(t *testing.T) {
	s := simulationTestServer(t)
	s.clock.setFrozen(true)
	p := entityViewer(t, s, 776, "DrinkReplace")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	milk := ItemStack{ID: world.ItemIDs["milk_bucket"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: .8, Group: "probe:drink"}}
	p.setStack(slotOffhand, milk)
	if !s.startHeldUse(p, 1, milk.ID) {
		t.Fatal("drink did not start")
	}
	p.eatingTicks = foodTable["milk_bucket"].eatTicks
	for range 31 {
		s.playerTick()
	}
	if p.eatingTicks != 1 || p.useFlags != 3 || p.stackAt(slotOffhand) != milk {
		t.Fatal("drink ended early")
	}
	stick := ItemStack{ID: world.ItemIDs["stick"], Count: 1}
	p.setStack(slotOffhand, stick)
	for range 3 {
		s.playerTick()
	}
	if p.eatingTicks != 0 || p.usingItemID != 0 || p.useFlags != 2 || p.stackAt(slotOffhand) != stick || !p.cooldownReady("probe:drink") {
		t.Fatal("replacement was consumed or use survived")
	}
	checkCooldownReceipts(t, p)
}

func TestDrinkRemainderMergesAndDefersSlots(t *testing.T) {
	s := simulationTestServer(t)
	s.clock.setFrozen(true)
	p := entityViewer(t, s, 776, "BottleMerge")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	p.invState.Store(32766)
	p.held.Store(3)
	honey := ItemStack{ID: world.ItemIDs["honey_bottle"], Count: 2, UseCooldown: UseCooldownPatch{Seconds: .8}}
	p.setStack(slotOffhand, honey)
	bottle := ItemStack{ID: world.ItemIDs["glass_bottle"], Count: 63}
	p.setStack(slotHotbarStart, bottle)
	p.setStack(slotHotbarStart+3, bottle)
	if !s.startHeldUse(p, 1, honey.ID) {
		t.Fatal("honey did not start")
	}
	p.eatingTicks = 1
	s.playerTick()
	honey.Count--
	if p.useFlags != 2 || p.stackAt(slotOffhand) != honey || p.heldStack().Count != 64 || p.stackAt(slotHotbarStart) != bottle {
		t.Fatal("remainder did not merge into selected stack")
	}
	if p.invState.Load() != 32766 {
		t.Fatal("published slots during completion")
	}
	s.playerTick()
	if p.invState.Load() != 0 || p.pendingInventoryChanges.Load() != 0 {
		t.Fatal("two slot updates did not wrap and clear")
	}
	s.playerTick()
	if p.invState.Load() != 0 {
		t.Fatal("duplicated slots")
	}
}
