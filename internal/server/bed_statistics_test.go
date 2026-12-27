package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestSleepStatTransitions(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "RestClock")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	p.setPos(8.5, -60, .5, 0, 0, true)
	d := p.dimension()
	foot := world.Pos{X: 8, Y: -60, Z: 1}
	head := world.Pos{X: 8, Y: -60, Z: 2}
	value := func(name string) int32 {
		p.statMu.Lock()
		defer p.statMu.Unlock()
		return p.ensureStats().counts[statKey{statCustom, int32(CustomStatIDs[name])}]
	}
	check := func(rest, beds, play int32) {
		t.Helper()
		if r, b, v := value("time_since_rest"), value("sleep_in_bed"), value("play_time"); r != rest || b != beds || v != play {
			t.Fatalf("rest, beds, time = %d %d %d, want %d %d %d", r, b, v, rest, beds, play)
		}
	}
	s.simulationAction(func() {
		for part, pos := range map[string]world.Pos{"foot": foot, "head": head} {
			block, ok := world.BlockStateOf("red_bed", map[string]string{"part": part, "facing": "south", "occupied": "false"})
			if !ok {
				t.Fatal(part)
			}
			s.setSilentBlock(d, pos, block)
		}
		s.setDayTime(1000)
		s.playerTickOwned()
		s.useBed(p, head)
		check(1, 0, 1)
		s.setDayTime(13000)
		s.useBed(p, foot)
		check(0, 1, 1)
		s.useBed(p, head)
		for range 3 {
			s.playerTickOwned()
		}
		check(0, 1, 4)
		s.stopSleeping(p, wakeNormal)
		check(0, 1, 4)
		s.playerTickOwned()
		check(1, 1, 5)
	})
}
