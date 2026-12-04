package server

import (
	"sync"
	"testing"

	"mc-go/internal/world"
)

const poseScanFixtureY = 160

func newPoseScanServer(tb testing.TB) *Server {
	tb.Helper()
	w := world.New(nil, 8)
	tb.Cleanup(w.Stop)
	return &Server{
		entities: NewManager(),
		dims:     map[string]*dimension{dimOverworld: testOverworld(w)},
	}
}

func newPoseScanPlayer(s *Server, x, z float64) *Session {
	sess := &Session{server: s}
	sess.setPos(x, poseScanFixtureY, z, 0, 0, true)
	player := s.entities.Spawn(&Entity{
		Type: mustEntityType("player"), Dim: dimOverworld,
		X: x, Y: poseScanFixtureY, Z: z,
	})
	sess.setEntityID(player.ID)
	return sess
}

func TestPlayerPoseEntityFit(t *testing.T) {
	s := newPoseScanServer(t)
	sess := newPoseScanPlayer(s, .5, .5)
	eid := sess.entityID.Load()
	fits := func(want bool) {
		t.Helper()
		s.simulationAction(func() {
			if got := s.playerCanFit(sess, 0); got != want {
				t.Errorf("standing entity fit = %t, want %t", got, want)
			}
		})
	}
	for _, entity := range []*Entity{
		{Type: mustEntityType("pig"), Dim: dimOverworld, X: .5, Y: poseScanFixtureY, Z: .5},
		{Type: mustEntityType("oak_boat"), Dim: dimNether, X: .5, Y: poseScanFixtureY, Z: .5},
		{Type: mustEntityType("shulker"), Dim: dimOverworld, X: .5, Y: poseScanFixtureY, Z: .5, Living: true},
		{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: .5, Y: poseScanFixtureY, Z: .5, Riding: eid},
		{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 64.5, Y: poseScanFixtureY, Z: .5},
	} {
		s.entities.Spawn(entity)
	}
	fits(true)

	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), X: .5, Y: poseScanFixtureY, Z: .5})
	fits(false)
	sess.riding.Store(boat.ID)
	fits(true)
	sess.riding.Store(0)
	s.entities.Remove(boat.ID)
	fits(true)
}

func TestPlayerPoseEntityFitConcurrentManagerWrites(t *testing.T) {
	s := newPoseScanServer(t)
	sess := newPoseScanPlayer(s, .5, .5)
	kind := mustEntityType("oak_boat")
	start := make(chan struct{})
	var writers sync.WaitGroup
	for writer := range 2 {
		writers.Go(func() {
			<-start
			for i := range 512 {
				entity := s.entities.Spawn(&Entity{Type: kind, X: 64.5, Y: poseScanFixtureY, Z: float64(writer*i) + .5})
				s.entities.Update(entity.ID, 65.5, poseScanFixtureY, 64.5, 0, 0, true)
				s.entities.SetDimension(entity.ID, dimNether)
				s.entities.Remove(entity.ID)
			}
		})
	}
	close(start)
	for range 512 {
		s.simulationAction(func() {
			if !s.playerCanFit(sess, 0) {
				t.Error("a distant entity obstructed the player")
			}
		})
	}
	writers.Wait()
}
