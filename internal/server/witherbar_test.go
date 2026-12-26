package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestWitherBarTracking(t *testing.T) {
	s := simulationTestServer(t)
	a := entityViewer(t, s, 776, "ShadeA")
	b := entityViewer(t, s, 776, "ShadeB")
	s.simulationAction(func() {
		boss := s.entities.Spawn(&Entity{Type: mustEntityType("wither"), Living: true, Dim: dimOverworld, Health: 150, MaxHealth: 300, NoAI: true})
		snapshot, ok := s.entities.Get(boss.ID)
		if !ok || snapshot.witherBar == nil || snapshot.witherBar != boss.witherBar {
			t.Fatal("pairing snapshot lost its bar")
		}
		id := boss.witherBar.id
		if id == ([16]byte{}) || id == boss.UUID {
			t.Fatal("invalid bar UUID")
		}
		pair := func(p *Session) {
			t.Helper()
			p.sent = map[[2]int]bool{{0, 0}: true}
			if !s.pairable(p, boss) {
				t.Fatal("viewer cannot track the wither in the sent column")
			}
			p.setTracked(boss.ID, true)
			if err := p.trackWitherBar(&snapshot); err != nil {
				t.Fatal(err)
			}
			packets := entityPackets(t, p)
			if len(packets) != 1 || packets[0].id != p.ids().PlayBossEvent || !bytes.HasPrefix(packets[0].data, append(id[:], 0)) {
				t.Fatalf("unexpected add %v", packets)
			}
		}
		pair(a)
		s.tickWitherBar(boss)
		if len(entityPackets(t, a)) != 0 || boss.witherBar.progress != 1 {
			t.Fatal("health changed an AI-disabled bar")
		}
		boss.NoAI = false
		s.tickWitherBar(boss)
		s.tickWitherBar(boss)
		var want protocol.Buffer
		want.UUID(id)
		want.VarInt(2)
		want.Float(.5)
		packets := entityPackets(t, a)
		if len(packets) != 1 || packets[0].id != a.ids().PlayBossEvent || !bytes.Equal(packets[0].data, want.Bytes()) || len(entityPackets(t, b)) != 0 {
			t.Fatalf("wrong progress or audience %v", packets)
		}
		pair(b)
		s.entities.Remove(boss.ID)
		for _, p := range []*Session{a, b} {
			s.unpairEnt(p, boss.ID)
			s.unpairEnt(p, boss.ID)
			drops := entityPackets(t, p)
			if len(drops) != 2 || drops[0].id != p.ids().PlayBossEvent || !bytes.Equal(drops[0].data, append(id[:], 1)) || drops[1].id != p.ids().PlayRemoveEntity || !bytes.Equal(drops[1].data, encodeRemove(boss.ID)) || len(p.trackedBars) != 0 {
				t.Fatalf("wrong cleanup %v", drops)
			}
		}
	})
}
