package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestRodCastAndReelHands(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "RodUser")
	p.setMode(GameModeSurvival)
	rod := ItemStack{ID: fishingRodItemID, Count: 1, Ench: "lure:2,luck_of_the_sea:3"}
	off := int16(slotOffhand)
	p.setStack(off, rod)
	s.useFishingRod(p, rod, off, 0, 0)
	hook, ok := s.entities.GetPtr(p.fishingBobber)
	if !ok || hook.fishing == nil || hook.fishing.lureSpeed != 10 || hook.fishing.luck != 3 || !bobberHeldBy(p) {
		t.Fatal("cast did not use the enchanted offhand rod")
	}
	p.setStack(off, ItemStack{})
	if bobberHeldBy(p) {
		t.Fatal("empty hands retained the line")
	}
	p.setStack(off, rod)
	p.setStack(slotHotbarStart, ItemStack{ID: fishingRodItemID, Count: 1, Damage: 7})
	hook.fishing.grounded = true
	s.useFishingRod(p, rod, off, 0, 0)
	if _, ok := s.entities.Get(hook.ID); ok || p.fishingBobber != 0 || p.stackAt(off).Damage != 2 || p.heldStack().Damage != 7 {
		t.Fatalf("offhand retrieval hook=%d slots=%d/%d", p.fishingBobber, p.heldStack().Damage, p.stackAt(off).Damage)
	}
	s.useFishingRod(p, p.stackAt(off), off, 0, 0)
	hook, ok = s.entities.GetPtr(p.fishingBobber)
	if !ok || hook.fishing == nil {
		t.Fatal("second hook missing")
	}
	hook.fishing.grounded = true
	s.useFishingRod(p, p.heldStack(), slotHotbarStart, 0, 0)
	if p.stackAt(off).Damage != 2 || p.heldStack().Damage != 9 {
		t.Fatalf("cross-hand retrieval slots=%d/%d", p.heldStack().Damage, p.stackAt(off).Damage)
	}
}

func TestMapHandSnapshotStateWrap(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "MapUser")
	p.setMode(GameModeSurvival)
	maps := ItemStack{ID: world.ItemIDs["map"], Count: 2}
	p.setStack(slotOffhand, maps)
	p.setStack(slotHotbarStart, ItemStack{ID: world.ItemIDs["stick"], Count: 3})
	p.invState.Store(32767)
	s.useEmptyMap(p, maps, slotOffhand)
	filled := p.stackAt(slotHotbarStart + 1)
	if filled.ID != world.ItemIDs["filled_map"] || filled.Count != 1 || filled.MapID != 1 || p.stackAt(slotOffhand).Count != 1 || p.heldStack().Count != 3 {
		t.Fatalf("unexpected inventory after map use: %+v", filled)
	}
	body := entityPacketOf(t, entityPackets(t, p), p.ids().PlayContainerContent)
	if p.invState.Load() != 0 || !bytes.HasPrefix(body, []byte{0, 0, slotCount}) {
		t.Fatalf("state %d snapshot %x", p.invState.Load(), body)
	}
}

func TestHandSoundSeedsAcrossProfiles(t *testing.T) {
	s := simulationTestServer(t)
	owner := entityViewer(t, s, 776, "HandOwner")
	other := entityViewer(t, s, 775, "HandOther")
	sound, ok := SoundEventID("ui.cartography_table.take_result")
	if !ok {
		t.Fatal("missing map sound")
	}
	seen := map[string]bool{}
	for range 2 {
		s.playSoundAt(dimOverworld, .5, -60, .5, sndBobberThrow, .5, .4)
		s.playSoundEntity(dimOverworld, owner.entityID.Load(), sound, 7, 1, 1, nil)
		a, b := entityPackets(t, owner), entityPackets(t, other)
		for _, kind := range []int32{owner.ids().PlaySound, owner.ids().PlaySoundEntity} {
			body, peer := entityPacketOf(t, a, kind), entityPacketOf(t, b, kind)
			if len(body) < 8 || len(peer) < 8 || !bytes.Equal(body[len(body)-8:], peer[len(peer)-8:]) {
				t.Fatalf("different event seeds %x and %x", body, peer)
			}
			seed := string(body[len(body)-8:])
			if seen[seed] {
				t.Fatal("successive sounds shared a seed")
			}
			seen[seed] = true
		}
	}
}
