package server

import (
	"context"
	"fmt"
	"testing"

	"mc-go/internal/world"
)

func TestPickupInConnectionOrder(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	s.GameMode = GameModeSurvival
	players := []*Session{joinPrepTestSession(t, s, "Zed"), joinPrepTestSession(t, s, "Ada"), joinPrepTestSession(t, s, "Mel")}
	// Publish in reverse order. The last player is closest to both drops.
	for i := len(players) - 1; i >= 0; i-- {
		p := players[i]
		p.entityID.Store(int32(30 - i))
		p.state.Store(StatePlay)
		p.initSurvival()
		p.setPos(1.5-float64(i)*.5, 70, .5, 0, 0, true)
		p.spawned.Store(true)
		p.loaded.Store(true)
		s.simulationAction(func() { s.commitPlayerAdmissionOwned(&p.playerRecord) })
		s.track(p)
		t.Cleanup(func() { s.simulationAction(func() { s.untrack(p) }) })
	}
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 1}
	for i, p := range players[:2] {
		for slot := slotMainStart; slot < slotOffhand; slot++ {
			p.inv[slot] = ItemStack{ID: world.ItemIDs["dirt"], Count: 64}
		}
		p.inv[slotHotbarStart] = stone.withCount(62 - int32(i))
	}
	for _, tc := range []struct {
		drop int32
		want [3]int32
	}{
		{4, [3]int32{64, 63, 0}},
		{3, [3]int32{64, 64, 2}},
	} {
		item := s.entities.Spawn(&Entity{Type: mustEntityType("item"), Dim: players[0].dimName(), X: .5, Y: 70.1, Z: .5, Item: stone.withCount(tc.drop)})
		s.playerTick()
		if _, ok := s.entities.GetPtr(item.ID); ok {
			t.Fatalf("%d drop survived", tc.drop)
		}
		for i, p := range players {
			if n := p.inv[slotHotbarStart].Count; n != tc.want[i] {
				t.Errorf("drop %d player %d got %d want %d", tc.drop, i, n, tc.want[i])
			}
		}
	}
}

func TestPlayerTickSkipsUnpublishedSessions(t *testing.T) {
	for _, phase := range []int32{StateConfiguration, StatePlay} {
		t.Run(fmt.Sprint(phase), func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			s.GameMode = GameModeSurvival
			sess, _ := outboundPipe(t, s, false)
			sess.playerRecord.java, sess.playerRecord.core = sess, s
			sess.setIdentity("PendingTicks", offlineUUID("PendingTicks"))
			sess.state.Store(phase)
			sess.setPos(8.5, 80, 8.5, 0, 0, true)
			sess.initSurvival()
			s.simulationAction(func() {
				if err := s.reservePlayerOwned(context.Background(), &sess.playerRecord); err != nil {
					t.Fatal(err)
				}
			})
			s.track(sess)
			t.Cleanup(func() { s.simulationAction(func() { s.untrack(sess) }) })
			sess.attackTicker, sess.locTicks = 7, 19
			sess.eatingTicks = 1
			sess.food, sess.saturation, sess.takeXpDelay = 10, 0, 3
			bread := ItemStack{ID: world.ItemIDs["bread"], Count: 1}
			sess.inv[slotHotbarStart], sess.usingItemID, sess.useFlags = bread, bread.ID, useActive
			sess.healthDirty.Store(true)
			s.playerTick()
			if sess.attackTicker != 7 || sess.locTicks != 19 || sess.eatingTicks != 1 ||
				sess.food != 10 || sess.saturation != 0 || sess.takeXpDelay != 3 || sess.inv[slotHotbarStart] != bread ||
				!sess.healthDirty.Load() || sess.invSnapOK || len(sess.sendCh) != 0 {
				t.Fatalf("unpublished player tick mutated gameplay: attack=%d location=%d eating=%d food=%d saturation=%v xpDelay=%d bread=%+v healthDirty=%v inventorySnapshot=%v packets=%d",
					sess.attackTicker, sess.locTicks, sess.eatingTicks, sess.food, sess.saturation, sess.takeXpDelay,
					sess.inv[slotHotbarStart], sess.healthDirty.Load(), sess.invSnapOK, len(sess.sendCh))
			}
			// The same gameplay clocks become eligible at actual admission.
			s.simulationAction(func() {
				sess.state.Store(StatePlay)
				s.commitPlayerAdmissionOwned(&sess.playerRecord)
			})
			s.playerTick()
			if sess.attackTicker != 8 || sess.locTicks != 20 || sess.eatingTicks != 0 ||
				sess.food != 15 || !sess.inv[slotHotbarStart].Empty() || !sess.invSnapOK || len(sess.sendCh) == 0 {
				t.Fatal("admitted player's gameplay clocks did not resume")
			}
		})
	}
}
