package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestPlayerEffectDisplay(t *testing.T) {
	color := []byte{1, 28, 0xff, 0x94, 0xa0, 0x61}
	visible := playerEffectDisplay{particles: color}
	hidden := playerEffectDisplay{ambient: true}
	empty := playerEffectDisplay{}
	repeated := visible
	repeated.refresh = true
	for i, tc := range []struct {
		from, to playerEffectDisplay
		want     []byte
	}{
		{empty, visible, []byte{10, 17, 1, 28, 0xff, 0x94, 0xa0, 0x61}},
		{visible, visible, nil},
		{visible, repeated, []byte{10, 17, 1, 28, 0xff, 0x94, 0xa0, 0x61}},
		{visible, hidden, []byte{10, 17, 0, 11, 8, 1}},
		{hidden, visible, []byte{10, 17, 1, 28, 0xff, 0x94, 0xa0, 0x61, 11, 8, 0}},
		{visible, empty, []byte{10, 17, 0}},
		{hidden, empty, []byte{11, 8, 0}},
		{empty, empty, nil},
	} {
		var b protocol.Buffer
		tc.to.writeChange(&b, tc.from)
		if tc.to.changed(tc.from) != (len(tc.want) > 0) || !bytes.Equal(tc.want, b.Bytes()) {
			t.Fatalf("change %d got %x want %x", i, b.Bytes(), tc.want)
		}
	}
}

func TestPlayerSpectralPackets(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Spectral")
	p.active.Store(true)
	s.simulationAction(func() {
		s.clock.frozen = true
		body, ok := s.entities.GetPtr(p.entityID.Load())
		if !ok {
			t.Fatal("missing player")
		}
		if err := s.sendJoinPlayerMetadata(p, body); err != nil {
			t.Fatal(err)
		}
		entityPackets(t, p)
		require := func(ids ...int32) {
			t.Helper()
			var seen []int32
			for _, pkt := range entityPackets(t, p) {
				switch pkt.id {
				case IDPlayUpdateMobEffect, IDPlayRemoveMobEffect, IDPlaySetHealth, IDPlayEntityMetadata:
					seen = append(seen, pkt.id)
				}
			}
			if len(seen) != len(ids) {
				t.Fatalf("got %x want %x", seen, ids)
			}
			for i, id := range ids {
				if seen[i] != id {
					t.Fatalf("got %x want %x", seen, ids)
				}
			}
		}
		for _, duration := range []int32{1, 0, -2} {
			s.playerGiveEffect(p, effectGlowing, 0, duration, false)
			if n := p.effects[effectGlowing].wireRemaining(p.effectNow()); n != duration {
				t.Fatal(n, duration)
			}
			s.beginPlayerEffects()
			s.poseFlush(p)
			require(IDPlayUpdateMobEffect, IDPlayRemoveMobEffect)
			if p.effectSharedFlags != 0 || len(p.effectDisplay.particles) != 0 {
				t.Fatal("spent outline", duration)
			}
		}
		s.playerGiveEffect(p, effectGlowing, 0, 4, false)
		p.health = 18
		p.healthDirty.Store(true)
		p.embedded.count = 1
		s.beginPlayerEffects()
		s.poseFlush(p)
		require(IDPlayUpdateMobEffect)
		s.flushHealth(p)
		s.poseFlush(p)
		require(IDPlaySetHealth, IDPlayEntityMetadata)
		s.poseFlush(p)
		require()
		for range 2 {
			s.beginPlayerEffects()
			s.poseFlush(p)
			require()
		}
		s.beginPlayerEffects()
		s.poseFlush(p)
		require(IDPlayRemoveMobEffect, IDPlayEntityMetadata)
	})
}
func TestPlayerEffectDisplayOnRespawn(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Outline")
	p.active.Store(true)
	s.simulationAction(func() {
		s.clock.frozen = true
		s.playerGiveEffect(p, effectGlowing, 0, -1, false)
		s.beginPlayerEffects()
		s.poseFlush(p)
		if p.effectSharedFlags != 0x40 || len(p.trackedEffects.particles) == 0 {
			t.Fatal("missing permanent effect")
		}
		s.resetPlayerBodyAttributes(p)
		if p.effectSharedFlags != 0 || p.refreshEffectParticles || p.trackedEffects.changed(playerEffectDisplay{}) || p.effectDisplay.changed(playerEffectDisplay{}) {
			t.Fatal("old effect after respawn")
		}
	})
}
