package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

// The attack path may pass a copy of the victim. Movement and health
// must survive in the live record until the next tracker pass.
func TestMobRepeatHitPackets(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	v := entityViewer(t, s, 776, "Watcher")
	v.sent = map[[2]int]bool{{0, 0}: true}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Living: true, Dim: dimOverworld, X: 4.5, Y: -60, Z: .5, AirSupply: 300, Health: 10, MaxHealth: 10})
	s.broadcastEntitySpawn(nil, *e)
	s.frozenTrackerStep()
	entityPacketOf(t, entityPackets(t, v), v.ids().PlaySpawnEntity)
	id := v.entityID.Load()
	src := &damageInfo{typeName: "mob_attack", cause: id, direct: id}
	for i, c := range []struct {
		amount, health, dealt float32
		motion                float64
		impulse               bool
	}{
		{2, 8, 2, .4000000059604645, true},
		{2, 8, 0, .4000000059604645, false},
		{1, 8, 0, .4000000059604645, false},
		{4, 6, 2, .4000000059604645, false},
		{2, 6, 0, .4000000059604645, false},
		{3, 3, 3, .6000000089406967, true},
	} {
		if i == 4 {
			e.invulnTicks = 11
		}
		if i == 5 {
			e.invulnTicks = 10
		}
		snapshot := *e
		hit := s.applyMobHit(&snapshot, c.amount, "mob_attack", nil, src)
		if hit.accepted != (c.dealt > 0) || hit.dealt != c.dealt || hit.graced == c.impulse || e.HurtMarked != c.impulse || e.Health != c.health || e.MotionX != c.motion || e.MotionY != 0 || e.MotionZ != 0 {
			t.Fatalf("hit %d %+v health %g marked %v motion %g,%g,%g", i, hit, e.Health, e.HurtMarked, e.MotionX, e.MotionY, e.MotionZ)
		}
		for _, p := range entityPackets(t, v) {
			if p.id == v.ids().PlaySetEntityMotion || p.id == IDPlayEntityMetadata {
				t.Fatalf("hit %d early packet %x", i, p.id)
			}
		}
		s.frozenTrackerStep()
		var got protocol.Buffer
		for _, p := range entityPackets(t, v) {
			if p.id == v.ids().PlaySetEntityMotion || p.id == IDPlayEntityMetadata {
				got.VarInt(p.id)
				got.Raw(p.data)
			}
		}
		var want protocol.Buffer
		motion := func() { want.VarInt(v.ids().PlaySetEntityMotion); want.Raw(encodeEntityMotion(e.ID, c.motion, 0, 0)) }
		if c.impulse {
			motion()
		}
		if c.dealt > 0 {
			want.VarInt(IDPlayEntityMetadata)
			want.VarInt(e.ID)
			want.Raw(encodeLivingHealth(c.health))
		}
		if c.impulse {
			motion()
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Errorf("hit %d tracked %x want %x", i, got.Bytes(), want.Bytes())
		}
	}
}
