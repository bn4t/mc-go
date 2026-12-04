package server

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/world"
)

type liveTeleportTestProvider struct {
	target [2]int
	gate   *livePrepGate
}

func (p *liveTeleportTestProvider) ProvideChunk(cx, cz int) *world.BaseChunk {
	if [2]int{cx, cz} == p.target {
		p.gate.block(world.Pos{})
	}
	return &world.BaseChunk{MinY: -16, Height: 32, Sections: make([][]world.Block, 2)}
}

func TestLiveTeleportDefersColdProviderOutsideOwnerMutation(t *testing.T) {
	s := joinPrepTestServer(t, nil)
	gate := newLivePrepGate(t)
	defer gate.open()
	target := [2]int{40, 40}
	d := s.dims[dimOverworld]
	d.w.Stop()
	d.w = world.NewProvided(nil, 8, &liveTeleportTestProvider{target: target, gate: gate})
	s.world = d.w
	sess := livePrepSession(t, s, "ColdTeleport")
	s.simulationAction(func() {
		x, y, z, yaw, pitch, ground := sess.Pos()
		entity := s.entities.Spawn(&Entity{
			UUID: sess.getUUID(), Type: mustEntityType("player"), javaPlayer: sess,
			Dim: d.name, X: x, Y: y, Z: z, Yaw: yaw, Pitch: pitch, HeadYaw: yaw, Grounded: ground,
		})
		sess.setEntityID(entity.ID)
		sess.setMode(GameModeSurvival)
		sess.loaded.Store(true)
	})
	if d.w.PeekBaseChunk(target[0], target[1]) != nil {
		t.Fatal("destination was resident before the test")
	}
	gate.armed.Store(true)

	want := [3]float64{640.5, 9, 640.5}
	ownerFrameDone := make(chan struct{})
	ownerResult := make(chan error, 1)
	// The next owner action is the public teleport. This callback runs at
	// the end of that turn, before the preparation scheduler can run an
	// owned unit, so any provider access before it completes is premature.
	if !s.queueSimulationAction(func() {
		defer close(ownerFrameDone)
		x, y, z, _, _, _ := sess.Pos()
		if got := [3]float64{x, y, z}; got != want {
			ownerResult <- fmt.Errorf("owned callback saw position %v, want %v", got, want)
			return
		}
		if sess.livePreparation == nil || d.w.PeekBaseChunk(target[0], target[1]) != nil {
			ownerResult <- fmt.Errorf("destination must remain cold with its live preparation staged")
			return
		}
		// A player frame may race ordinary preparation. It may inspect a
		// residency marker, but cannot perform its own cold terrain read.
		s.playerHeadTrackingTick(sess)
		ownerResult <- nil
	}) {
		t.Fatal("could not queue the independent owner callback")
	}
	teleported := make(chan bool, 1)
	go func() {
		teleported <- s.TeleportPlayer(sess.getName(), want[0], want[1], want[2])
	}()

	select {
	case <-ownerFrameDone:
	case <-gate.started:
		select {
		case <-ownerFrameDone:
		default:
			t.Fatal("cold provider entered before the teleport and player frame relinquished ownership")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("teleport and player frame never reached their owner boundary")
	}
	if err := <-ownerResult; err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-teleported:
		if !ok {
			t.Fatal("TeleportPlayer rejected the live admitted owner")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TeleportPlayer did not return while its destination provider was gated")
	}
	joinPrepTestWait(t, gate.started, "scheduled destination preparation")
}
