package server

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
)

// Only the transmitted type belongs to the receiver's registry. A
// player without an active body tracker uses the live coordinates,
// even if an unrelated movement baseline is present.
func TestPlayerSpawnCanonicalPosition(t *testing.T) {
	for _, number := range []int32{775, 776} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			profile := entityProfile(t, number)
			wire, err := profile.builtinRegistryID("minecraft:entity_type", "minecraft:player")
			if err != nil {
				t.Fatal(err)
			}
			live := [3]float64{-12.25, 77, 4.625}
			base := [3]float64{1.125, 65, -.5}
			stale := [3]float64{4608, -9, 338}
			owner := &Session{trackedBodyPosition: base}
			body := &Entity{ID: 32, Type: EntityTypePlayer, Living: true, X: live[0], Y: live[1], Z: live[2], syncInit: true, syncPos: stale, javaPlayer: owner}
			body.UUID[3] = 88
			check := func(label string, want [3]float64) {
				t.Helper()
				data, err := profile.encodeSpawn(body)
				if err != nil {
					t.Fatal(err)
				}
				r := protocol.NewPacketReader(data)
				id, err := r.VarInt()
				if err != nil || id != body.ID {
					t.Fatal(label, id, err)
				}
				uuid, err := r.UUID()
				if err != nil || uuid != body.UUID {
					t.Fatal(label, uuid, err)
				}
				kind, err := r.VarInt()
				if err != nil || kind != wire {
					t.Fatal(label, kind, err)
				}
				var got [3]float64
				for i := range got {
					got[i], err = r.Double()
					if err != nil {
						t.Fatal(err)
					}
				}
				if got != want {
					t.Errorf("%s type %d: got %v want %v", label, wire, got, want)
				}
				if body.Type != EntityTypePlayer || body.syncPos != stale || body.X != live[0] || body.Y != live[1] || body.Z != live[2] || owner.trackedBodyPosition != base {
					t.Fatal("changed shared pose")
				}
			}
			check("unbound", live)
			owner.trackedBodyEntityID = body.ID
			check("tracked", base)
			owner.riding.Store(19)
			check("riding", live)
			body.javaPlayer = nil
			check("detached", live)
		})
	}
}

// A new viewer sees the current live position or the established
// shared baseline. Neither case consumes a pending movement update.
func TestLivePlayerPairingPose(t *testing.T) {
	s, viewer := trackingFixture(2, 2)
	body, _ := s.entities.GetPtr(2)
	var owner *Session
	s.sessions.Range(func(_, v any) bool {
		if v != viewer {
			owner = v.(*Session)
		}
		return true
	})
	if owner == nil {
		t.Fatal("no second player")
	}
	body.javaPlayer = owner
	body.X, body.Y, body.Z = 1024, 88, 144
	body.syncInit = false
	body.PosDirty = true
	body.teleportDelay = 71
	body.syncPos = [3]float64{1020, 85, 145}
	saved := body.syncPos
	check := func(want [3]float64) {
		t.Helper()
		viewer.setTracked(body.ID, false)
		init := body.syncInit
		s.evalLivePair(viewer, body, 16.5, 75.25, 1.5)
		if !viewer.tracksEntity(body.ID) || viewer.gone() {
			t.Fatal("not paired")
		}
		var got [3]float64
		count := 0
		for len(viewer.sendCh) > 0 {
			p := materializeOutboundPacket(t, viewer, <-viewer.sendCh)
			if p.id != viewer.ids().PlaySpawnEntity {
				continue
			}
			count++
			r := protocol.NewPacketReader(p.data)
			_, _ = r.VarInt()
			_, _ = r.UUID()
			_, _ = r.VarInt()
			for i := range got {
				v, err := r.Double()
				if err != nil {
					t.Fatal(err)
				}
				got[i] = v
			}
		}
		if count != 1 || got != want {
			t.Fatal(count, got, want)
		}
		if body.syncInit != init || body.syncPos != saved || body.X != 1024 || body.Y != 88 || body.Z != 144 || !body.PosDirty || body.teleportDelay != 71 {
			t.Fatal("pairing consumed movement")
		}
	}
	check([3]float64{16.5, 75.25, 1.5})
	body.syncInit = true
	owner.trackedBodyEntityID = body.ID
	owner.trackedBodyPosition = [3]float64{14.75, 72, -1.25}
	check(owner.trackedBodyPosition)
}

func BenchmarkLivePlayerPairing(b *testing.B) {
	s, viewer := trackingFixture(2, 2)
	body, _ := s.entities.GetPtr(2)
	s.sessions.Range(func(_, v any) bool {
		if v != viewer {
			body.javaPlayer = v.(*Session)
		}
		return true
	})
	body.Living = true
	body.Health = 20
	body.X = 1024
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		viewer.setTracked(body.ID, false)
		s.evalLivePair(viewer, body, 16.5, 75.25, 1.5)
		if len(viewer.sendCh) < 3 {
			b.Fatal("no spawn bundle")
		}
		for len(viewer.sendCh) > 0 {
			viewer.retireOutbound(<-viewer.sendCh)
		}
	}
}
