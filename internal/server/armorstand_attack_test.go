package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestStandAttackWear(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Hammer")
	p.setMode(GameModeSurvival)
	s.setGameTimeBase(40)
	id, _ := world.ItemID("iron_sword")
	p.inv[slotHotbarStart] = ItemStack{ID: id, Count: 1}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Living: true, Dim: dimOverworld, X: 2.5, Y: -60, Z: .5, Health: 20, NoGravity: true, ArmorStandMarker: true})
	p.attackTicker = 100
	used := statKey{statUsed, id}
	damageID, ok := CustomStatID("damage_dealt")
	if !ok {
		t.Fatal("missing damage counter")
	}
	dealt := statKey{statCustom, damageID}
	s.attackEntity(p, e.ID)
	if p.inv[slotHotbarStart].Damage != 0 || p.pendingInventoryChanges.Load() != 0 {
		t.Fatal("rejected hit wore the weapon")
	}
	if p.stats != nil {
		if _, ok := p.stats.counts[used]; ok {
			t.Fatal("rejected hit used the weapon")
		}
		if _, ok := p.stats.counts[dealt]; ok {
			t.Fatal("rejected hit recorded damage")
		}
	}
	p.attackTicker = 100
	e.ArmorStandMarker = false
	p.invState.Store(32767)
	for i := int32(1); i <= 2; i++ {
		s.attackEntity(p, e.ID)
		if p.stats == nil || p.stats.counts[used] != i || p.inv[slotHotbarStart].Damage != i {
			t.Fatalf("strike %d sword %+v", i, p.inv[slotHotbarStart])
		}
		if v, ok := p.stats.counts[dealt]; !ok || v != 0 || !p.stats.dirty[dealt] {
			t.Fatalf("damage %d exists %t", v, ok)
		}
		if e.Health != 20 || e.Dying || e.MotionX != 0 || e.MotionY != 0 || e.MotionZ != 0 {
			t.Fatal("ordinary hurt leaked into stand hit")
		}
		if _, alive := s.entities.Get(e.ID); alive != (i == 1) {
			t.Fatalf("hit %d alive %t", i, alive)
		}
		if p.invState.Load() != (32766+i)&32767 || p.pendingInventoryChanges.Load() != 1<<slotHotbarStart {
			t.Fatal("unexpected early inventory update")
		}
		s.flushInventoryChanges(p)
		if p.invState.Load() != i-1 || p.pendingInventoryChanges.Load() != 0 {
			t.Fatalf("strike %d menu revision %d", i, p.invState.Load())
		}
	}
}

func TestStandAttackDamageScore(t *testing.T) {
	p := &Session{server: &Server{}}
	id, _ := CustomStatID("damage_dealt")
	p.addCustomStat("damage_dealt", 17)
	key := statKey{statCustom, id}
	p.stats.dirty[key] = false
	p.stats.dirtyOrder = nil
	p.awardStat(statCustom, id, 0)
	p.awardStat(statCustom, id, 0)
	if p.stats.counts[key] != 17 || !p.stats.dirty[key] || len(p.stats.dirtyOrder) != 1 || len(p.stats.insertOrder) != 1 {
		t.Fatal("explicit zero must retain total and mark it once")
	}
}
