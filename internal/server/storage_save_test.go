package server

import (
	"errors"
	"testing"

	"mc-go/internal/world"
)

func savedTimerFixture(t *testing.T) (*Server, world.Pos, *hopperData) {
	t.Helper()
	s := nativeSaveTestServer(t)
	p := world.Pos{X: -1, Y: 2, Z: 16}
	block, _ := world.BlockState("hopper")
	s.setBlockAndBroadcast(dimOverworld, p, block)
	h := s.hopperAt(s.dims[dimOverworld], p)
	h.cooldown = 100
	return s, p, h
}

func storedCooldown(t *testing.T, s *Server, p world.Pos) int32 {
	t.Helper()
	d := s.dims[dimOverworld]
	rows := s.storageSaveRows(d, s.chunkBlockEntities(d, p.X>>4, p.Z>>4), nil)
	for _, row := range rows {
		if row["x"] == int32(p.X) && row["z"] == int32(p.Z) && row["y"] == int32(p.Y) {
			return row["TransferCooldown"].(int32)
		}
	}
	t.Fatalf("missing hopper at %v", p)
	return -1
}

func TestStorageSaveFailure(t *testing.T) {
	s, p, h := savedTimerFixture(t)
	failure := errors.New("injected failure")
	s.nativeSaveWrite = func(*nativeWorldSaveSnapshot) error { return failure }
	if err := s.SaveWorld(); !errors.Is(err, failure) {
		t.Fatalf("first save %v", err)
	}
	s.storageTickStep()
	s.nativeSaveWrite = nil
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	s.storageTickStep()
	if got := storedCooldown(t, s, p); got != 99 || h.cooldown != 98 {
		t.Fatalf("retry stored %d live %d", got, h.cooldown)
	}
}

func TestStorageSaveOverlappingEdit(t *testing.T) {
	s, p, h := savedTimerFixture(t)
	started, resume := nativeSaveBarrier(t, s)
	done := make(chan error, 1)
	go func() { done <- s.SaveWorld() }()
	joinPrepTestWait(t, started, "machine snapshot")
	s.simulationAction(func() {
		s.storageTickStep()
		s.world.SetBlock(world.Pos{X: -16, Y: 2, Z: 31}, world.Stone)
	})
	resume()
	if err := compactSaveWait(t, done); err != nil {
		t.Fatal(err)
	}
	s.storageTickStep()
	if got := storedCooldown(t, s, p); got != 98 || h.cooldown != 98 {
		t.Fatalf("lost edit after snapshot %d live %d", got, h.cooldown)
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	s.storageTickStep()
	s.world.SetBlock(world.Pos{X: 0, Y: 2, Z: 16}, world.Stone)
	if got := storedCooldown(t, s, p); got != 98 || h.cooldown != 97 {
		t.Fatalf("other column %d live %d", got, h.cooldown)
	}
	s.world.SetBlock(world.Pos{X: -16, Y: 2, Z: 31}, world.Air)
	if got := storedCooldown(t, s, p); got != 97 {
		t.Fatalf("same column %d", got)
	}
}

func TestStorageSaveColdTimers(t *testing.T) {
	s, p, _ := savedTimerFixture(t)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	next := nativeSaveTestServer(t)
	next.WorldDir = s.WorldDir
	if err := next.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	d := next.dims[dimOverworld]
	h := next.peekHopper(d, p)
	if h == nil || h.cooldown != 100 {
		t.Fatalf("cold hopper %v", h)
	}
	next.storageTickStep()
	if err := next.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	if h.cooldown != 99 {
		t.Fatalf("live cooldown %d", h.cooldown)
	}
	again := nativeSaveTestServer(t)
	again.WorldDir = s.WorldDir
	if err := again.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	if h2 := again.peekHopper(again.dims[dimOverworld], p); h2 == nil || h2.cooldown != 100 {
		t.Fatalf("cold cooldown %v", h2)
	}
}
