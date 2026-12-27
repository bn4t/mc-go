package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/internal/server"
)

// Load more columns than the simulation radius. A covered grass block
// sampled by random ticks turns into dirt. A neighbor just beyond the
// ticking area stays grass, even while present on the client.
func TestRandomTickBoundaryParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance": "5", "simulation-distance": "2", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance, s.SimulationDistance = 5, 2 })
	defer targets.cleanup()
	offsets := [][2]int{{0, 0}, {-1, 0}, {1, 0}, {-2, 0}, {2, 0}, {3, 0}, {-3, 0}, {0, -2}, {0, 2}, {0, 3}, {0, -3}, {-2, -2}, {2, 2}, {-2, 2}, {2, -2}, {3, 3}}
	// The position is a fraction of a block before the next chunk on
	// both axes. Truncating it toward zero selects a different center.
	const cx, cz = -65, -49
	play := func(name, addr string) []bool {
		c, pr, pw := joinPlayQuiet(t, addr, "P")
		defer c.Close()
		drainToJoinBlackbox(t, name, pr)
		awaitPlayReadyBlackbox(t, name, c, pr, pw)
		sendClientInformation(t, pw)
		drain := newChatSinkResolvedTP(pr, pw)
		sink := &copperCapture{sink: drain}
		mark := func(marker string) []string {
			sendCommand(t, pw, "say "+marker)
			return sink.wait(t, name+" "+marker, 30*time.Second, func(line string) bool { return copperSaid(line, marker) })
		}
		for _, cmd := range []string{"gamerule random_tick_speed 0", "tick freeze", "gamerule advance_weather false", "weather clear", "tp @s -1024.25 -60 -768.25"} {
			sendCommand(t, pw, cmd)
		}
		cells := make([][2]int, len(offsets))
		for i, d := range offsets {
			cells[i] = [2]int{(cx+d[0])*16 + 8, (cz+d[1])*16 + 8}
		}
		deadline := time.Now().Add(60 * time.Second)
		for pass := 0; ; pass++ {
			sendCommand(t, pw, "execute if entity @s[x=-1024.25,y=-60,z=-768.25,distance=..0.01] run say RPOS")
			for i, p := range cells {
				sendCommand(t, pw, fmt.Sprintf("execute if loaded %d -60 %d run say RLOAD%02d", p[0], p[1], i))
			}
			lines := mark(fmt.Sprintf("RREADY%d", pass))
			var missing []int
			for i := range cells {
				if !structureSaidBB(lines, fmt.Sprintf("RLOAD%02d", i)) {
					missing = append(missing, i)
				}
			}
			position := structureSaidBB(lines, "RPOS")
			if position && len(missing) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s missing arena %v position=%v", name, missing, position)
			}
			time.Sleep(100 * time.Millisecond)
		}
		copperSprintTicks(t, pw, sink, 16)
		var initial []string
		for _, p := range cells {
			for _, spec := range []string{fmt.Sprintf("%d -61 %d minecraft:grass_block", p[0], p[1]), fmt.Sprintf("%d -60 %d minecraft:stone", p[0], p[1])} {
				sendCommand(t, pw, "setblock "+spec)
				initial = append(initial, spec)
			}
		}
		sendCommand(t, pw, "gamerule random_tick_speed 4096")
		copperRequireStates(t, pw, sink, "RSTART", initial, false)
		// One expected draw per block per tick. The last cold section
		// can take ten passes at the current scan budget.
		copperSprintTicks(t, pw, sink, 48)
		for i, p := range cells {
			sendCommand(t, pw, fmt.Sprintf("execute if block %d -61 %d minecraft:dirt run say RDIRT%02d", p[0], p[1], i))
			sendCommand(t, pw, fmt.Sprintf("execute if block %d -61 %d minecraft:grass_block run say RGRASS%02d", p[0], p[1], i))
		}
		lines := mark("REND")
		out := make([]bool, len(cells))
		for i := range cells {
			dirt := structureSaidBB(lines, fmt.Sprintf("RDIRT%02d", i))
			grass := structureSaidBB(lines, fmt.Sprintf("RGRASS%02d", i))
			if dirt == grass {
				t.Fatalf("%s no unique final block at %v", name, offsets[i])
			}
			out[i] = dirt
		}
		t.Logf("%s dirt %v", name, out)
		return out
	}
	want := play("vanilla", targets.vanilla)
	got := play("mc-go", targets.mcgo)
	expected := make([]bool, len(offsets))
	for i, p := range offsets {
		expected[i] = p[0] >= -2 && p[0] <= 2 && p[1] >= -2 && p[1] <= 2
	}
	if !slices.Equal(want, expected) {
		t.Fatalf("unexpected vanilla tick boundary %v", want)
	}
	if !slices.Equal(want, got) {
		t.Errorf("random tick radius for %v got=%v want=%v", offsets, got, want)
	}
}
