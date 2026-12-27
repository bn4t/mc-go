package server

import (
	"fmt"
	"mc-go/internal/world"
	"testing"
)

func TestPrimedTNTMetadataLifecycle(t *testing.T) {
	e := &Entity{Type: mustEntityType("tnt"), Fuse: tntFuseTicks, tnt: defaultPrimedTNTData()}
	check := func(pair bool, want string) {
		t.Helper()
		got := withEntityBaseMetadata(e.primedTNTMetadata(pair), e, !pair)
		if fmt.Sprintf("%x", got) != want {
			t.Fatalf("pair=%t got %x want %s", pair, got, want)
		}
	}
	check(true, "")
	data := map[string]any{"fuse": int16(-2), "block_state": saveEntityBlockState(world.Air)}
	e.loadPrimedTNT(data)
	check(true, "0801feffffff0f090e00ff")
	check(false, "0801feffffff0f090e00ff")
	check(false, "")
	e.loadPrimedTNT(nil)
	check(true, "")
	check(false, "080150090ea612ff")
	e.loadPrimedTNT(data)
	e.finishNativeMetadata()
	check(true, "0801feffffff0f090e00ff")
	check(false, "")
	// Untracked changes to power or owner carry no body.
	data["owner"] = []int32{1, 2, 3, 4}
	data["explosion_power"] = float32(2.5)
	e.loadPrimedTNT(data)
	check(false, "")
	// Edits during one frame retain each changed index even if its
	// final value equals the last sent value.
	e.loadPrimedTNT(nil)
	e.loadPrimedTNT(data)
	check(false, "0801feffffff0f090e00ff")
}
func TestPrimedTNTFrameTrackerCount(t *testing.T) {
	s := simulationTestServer(t)
	entityViewer(t, s, 776, "FuseWatcher")
	e := s.entities.Spawn(&Entity{Type: mustEntityType("tnt"), Dim: dimOverworld, X: .5, Y: -32, Z: .5, Fuse: 80, NoGravity: true})
	check := func(track int64, fuse int32, pending bool) {
		t.Helper()
		if e.SyncCount != track || e.Fuse != fuse || e.tntFuseDirty != pending {
			t.Fatalf("tracker %d fuse %d dirty %t want %d %d %t", e.SyncCount, e.Fuse, e.tntFuseDirty, track, fuse, pending)
		}
	}
	s.clock.setFrozen(true)
	s.playerTickForFrameOwned(0)
	check(1, 80, false)
	s.clock.mu.Lock()
	s.clock.pacedStep = true
	s.clock.stepRemain = 1
	s.clock.mu.Unlock()
	s.playerTickForFrameOwned(0)
	check(2, 80, false)
	if !s.runPacedStepOwned() {
		t.Fatal("missed step")
	}
	check(2, 79, true)
	s.playerTickForFrameOwned(0)
	check(3, 79, false)
	s.clock.setFrozen(false)
	s.playerTickForFrameOwned(1)
	check(4, 79, false)
	s.gameTickOwned()
	check(4, 78, true)
	s.gameTickOwned()
	check(5, 77, true)
}
