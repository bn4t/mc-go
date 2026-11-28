package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// copperCapture keeps packets read past a barrier for the next wait. In
// particular, a sprint report must not be discarded by a clock query.
type copperCapture struct {
	sink  *chatSink
	lines []string
	next  int
}

func (c *copperCapture) wait(t *testing.T, what string, timeout time.Duration, match func(string) bool) []string {
	t.Helper()
	start := c.next
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c.lines = append(c.lines, c.sink.take()...)
		for c.next < len(c.lines) {
			line := c.lines[c.next]
			c.next++
			if match(line) {
				return c.lines[start:c.next]
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("copper: timed out waiting for %s (%s)", what, c.sink.health())
	return nil
}

func copperSaid(line, marker string) bool {
	return structureSaidBB([]string{line}, marker)
}

func TestCopperCaptureRetainsPacketsAfterBarrier(t *testing.T) {
	sink := &chatSink{chat: []string{"before", "barrier", "report", "after"}}
	capture := &copperCapture{sink: sink}
	first := capture.wait(t, "barrier", time.Second, func(line string) bool { return line == "barrier" })
	second := capture.wait(t, "report", time.Second, func(line string) bool { return line == "report" })
	third := capture.wait(t, "after", time.Second, func(line string) bool { return line == "after" })
	if len(first) != 2 || len(second) != 1 || len(third) != 1 {
		t.Fatalf("capture lost or duplicated packets: %q %q %q", first, second, third)
	}
}

// The report is an actual System Chat broadcast from Server, with the
// sprint report component nested in chat.type.admin. A status reply,
// syntax-error echo, or marker containing the key is not a completion.
func copperSprintReport(line string) bool {
	if !strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
		return false
	}
	key, args, ok := componentArgs(line)
	if !ok || key != "chat.type.admin" || len(args) != 2 {
		return false
	}
	sender, ok := args[0].(map[string]any)
	if !ok || sender[""] != "Server" {
		return false
	}
	report, ok := args[1].(map[string]any)
	if !ok || report["translate"] != "commands.tick.sprint.report" {
		return false
	}
	values, ok := report["with"].(nbt.List)
	if !ok || len(values.Items) != 2 {
		return false
	}
	rate, rateOK := values.Items[0].(map[string]any)
	millis, millisOK := values.Items[1].(map[string]any)
	if !rateOK || !millisOK {
		return false
	}
	_, rateOK = rate[""].(int32)
	_, millisOK = millis[""].(string)
	return rateOK && millisOK
}

func TestCopperSprintReportDecoder(t *testing.T) {
	component := map[string]any{
		"translate": "chat.type.admin",
		"with": nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"": "Server"},
			map[string]any{
				"translate": "commands.tick.sprint.report",
				"with": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"": int32(2)}, map[string]any{"": "473.88"},
				}},
			},
		}},
	}
	packet := func(id int32, v any) string {
		var b bytes.Buffer
		if err := nbt.WriteUnnamed(&b, v); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%#x:%s", id, b.String())
	}
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{"report", packet(server.IDPlaySystemChatCB, component), true},
		{"wrong packet", packet(server.IDPlayPlayerChatCB, component), false},
		{"status", packet(server.IDPlaySystemChatCB, map[string]any{"translate": "commands.tick.status.sprinting"}), false},
		{"error echo", packet(server.IDPlaySystemChatCB, map[string]any{"text": "commands.tick.sprint.report"}), false},
		{"bare report", packet(server.IDPlaySystemChatCB, map[string]any{"translate": "commands.tick.sprint.report"}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := copperSprintReport(tc.line); got != tc.want {
				t.Fatalf("copperSprintReport = %v, want %v", got, tc.want)
			}
		})
	}
}

func copperGameTime(t *testing.T, pw *protocol.Writer, capture *copperCapture) int64 {
	t.Helper()
	var age int64
	sendCommand(t, pw, "time query gametime")
	capture.wait(t, "game time", 30*time.Second, func(line string) bool {
		if !strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
			return false
		}
		key, args, ok := componentArgs(line)
		if !ok || key != "commands.time.query.gametime" || len(args) != 1 {
			return false
		}
		age, ok = args[0].(int64)
		return ok
	})
	return age
}

func copperSprintTicks(t *testing.T, pw *protocol.Writer, capture *copperCapture, n int) {
	t.Helper()
	before := copperGameTime(t, pw, capture)
	sendCommand(t, pw, fmt.Sprintf("tick sprint %d", n))
	started := false
	start := time.Now()
	// At speed 4096 the measured mc-go 100-tick sprint took 60.65s;
	// allow three minutes without changing the shared game-time helper.
	capture.wait(t, fmt.Sprintf("sprint %d completion", n), 3*time.Minute, func(line string) bool {
		if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
			key, _, ok := componentArgs(line)
			started = started || ok && key == "commands.tick.status.sprinting"
		}
		return started && copperSprintReport(line)
	})
	after := copperGameTime(t, pw, capture)
	if delta := after - before; delta != int64(n+1) {
		t.Fatalf("copper: sprint %d advanced game time by %d, want %d", n, delta, n+1)
	}
	t.Logf("copper: sprint %d report after %v, game time %d -> %d", n, time.Since(start), before, after)
}

func copperRequireStates(t *testing.T, pw *protocol.Writer, capture *copperCapture, phase string, specs []string, checkPosition bool) {
	t.Helper()
	for i, spec := range specs {
		sendCommand(t, pw, fmt.Sprintf("execute if block %s run say COPPER%s%02d", spec, phase, i))
	}
	pos := "COPPER" + phase + "POS"
	if checkPosition {
		sendCommand(t, pw, "execute if entity @s[x=64.5,y=-55,z=52.5,distance=..0.01] run say "+pos)
	}
	end := "COPPER" + phase + "END"
	sendCommand(t, pw, "say "+end)
	lines := capture.wait(t, phase+" state barrier", 30*time.Second, func(line string) bool {
		return copperSaid(line, end)
	})
	for i, spec := range specs {
		if !structureSaidBB(lines, fmt.Sprintf("COPPER%s%02d", phase, i)) {
			t.Fatalf("copper: %s missing initial state %s", phase, spec)
		}
	}
	if checkPosition && !structureSaidBB(lines, pos) {
		t.Fatalf("copper: %s missing authoritative player position", phase)
	}

	// Check the actual queried rule and frozen status, not only the setup
	// command's feedback, before counting the next window.
	sendCommand(t, pw, "gamerule random_tick_speed")
	sendCommand(t, pw, "tick query")
	end = "COPPER" + phase + "META"
	sendCommand(t, pw, "say "+end)
	lines = capture.wait(t, phase+" rule barrier", 30*time.Second, func(line string) bool {
		return copperSaid(line, end)
	})
	rule, frozen := false, false
	for _, line := range lines {
		if !strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
			continue
		}
		key, args, ok := componentArgs(line)
		if !ok {
			continue
		}
		rule = rule || key == "commands.gamerule.query" && len(args) == 2 && args[0] == "random_tick_speed" && args[1] == "4096"
		frozen = frozen || key == "commands.tick.status.frozen"
	}
	if !rule || !frozen {
		t.Fatalf("copper: %s expected speed 4096 and frozen status, got rule=%v frozen=%v", phase, rule, frozen)
	}
	t.Logf("copper: %s verified %d block states, position checked=%v, random tick speed and frozen status", phase, len(specs), checkPosition)
}

// TestCopperOxidizeParity drives ChangeOverTimeBlock.changeOverTime on
// the weathering-copper families: a 0.05688889 outer roll, then a
// manhattan-4 scan of neighbouring WeatherState blocks where a
// less-oxidized neighbour vetoes the roll outright and each
// more-oxidized one raises the odds to (more+1)/(more+same+1) squared
// times the stage modifier (0.75 unaffected, 1.0 after). A pass writes
// the next stage with the state's shared properties kept.
// Waxed and oxidized blocks are not weathering copper — they neither
// tick nor count. Both servers are frozen and sprinted for exact tick
// windows. At random_tick_speed 4096 each cell sees about one roll per
// tick on average; the individual oxidation outcomes remain random.
func TestCopperOxidizeParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"simulation-distance": "3",
	}, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, func(s *server.Server) {
		s.SimulationDistance = 3
	})
	defer targets.cleanup()

	setup := []string{
		`gamerule random_tick_speed 4096`,
		`tick freeze`,
		`fill 44 -60 36 92 -60 80 minecraft:stone`,
		`fill 44 -59 36 92 -50 80 minecraft:air`,
		// Row L: lone unaffected copper — modifier 0.75, ratio 1.
		`setblock 48 -59 40 minecraft:copper_block`,
		`setblock 56 -59 40 minecraft:copper_block`,
		`setblock 64 -59 40 minecraft:copper_block`,
		`setblock 72 -59 40 minecraft:copper_block`,
		// Row E: exposed centres walled by four oxidized blocks —
		// more=4, same=0, ratio 1, modifier 1.
		`setblock 48 -59 46 minecraft:exposed_copper`,
		`setblock 47 -59 46 minecraft:oxidized_copper`,
		`setblock 49 -59 46 minecraft:oxidized_copper`,
		`setblock 48 -59 45 minecraft:oxidized_copper`,
		`setblock 48 -59 47 minecraft:oxidized_copper`,
		`setblock 56 -59 46 minecraft:exposed_copper`,
		`setblock 55 -59 46 minecraft:oxidized_copper`,
		`setblock 57 -59 46 minecraft:oxidized_copper`,
		`setblock 56 -59 45 minecraft:oxidized_copper`,
		`setblock 56 -59 47 minecraft:oxidized_copper`,
		// Row W: waxed — not weathering copper, never ticks.
		`setblock 48 -59 52 minecraft:waxed_copper_block`,
		`setblock 56 -59 52 minecraft:waxed_copper_block`,
		// Row O: oxidized — terminal stage, never ticks.
		`setblock 48 -59 58 minecraft:oxidized_copper`,
		`setblock 56 -59 58 minecraft:oxidized_copper`,
		// Props row: stage transitions keep shared properties.
		`setblock 48 -59 64 minecraft:cut_copper_stairs[facing=north,half=top]`,
		`setblock 56 -59 64 minecraft:copper_bulb[lit=true,powered=true]`,
		`tp @s 64 -55 52`,
	}
	// Phase-2 fixtures are placed mid-run while frozen, so the
	// less-oxidized gate is freshly armed: unblocking needs the
	// neighbour to finish two stage transitions first.
	gatedSetup := []string{}
	freeSetup := []string{}
	for i := 0; i < 4; i++ {
		x := 48 + 8*i
		gatedSetup = append(gatedSetup,
			fmt.Sprintf(`setblock %d -59 70 minecraft:weathered_copper`, x),
			fmt.Sprintf(`setblock %d -59 71 minecraft:copper_block`, x),
		)
		freeSetup = append(freeSetup,
			fmt.Sprintf(`setblock %d -59 76 minecraft:weathered_copper`, x),
			fmt.Sprintf(`setblock %d -59 77 minecraft:oxidized_copper`, x),
			fmt.Sprintf(`setblock %d -59 75 minecraft:oxidized_copper`, x),
		)
	}

	probe := func(pw *protocol.Writer, sink *copperCapture, spec string, i int) string {
		yes, no, end := fmt.Sprintf("ZC-ok-%d", i), fmt.Sprintf("ZC-miss-%d", i), fmt.Sprintf("ZCK%d", i)
		sendCommand(t, pw, fmt.Sprintf("execute if block %s run say %s", spec, yes))
		sendCommand(t, pw, fmt.Sprintf("execute unless block %s run say %s", spec, no))
		sendCommand(t, pw, "say "+end)
		lines := sink.wait(t, "copper probe "+spec, 30*time.Second, func(line string) bool {
			return copperSaid(line, end)
		})
		hit, miss := structureSaidBB(lines, yes), structureSaidBB(lines, no)
		if hit == miss {
			t.Fatalf("copper: probe %s returned hit=%v miss=%v", spec, hit, miss)
		}
		if hit {
			return "hit"
		}
		return "miss"
	}

	run := func(addr string) []string {
		c, pr, pw := joinPlayQuiet(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(60 * time.Second))
		drainToJoinBlackbox(t, addr, pr)
		awaitPlayReadyBlackbox(t, addr, c, pr, pw)
		sendClientInformation(t, pw)
		drain := newChatSinkResolvedTP(pr, pw)
		drain.mu.Lock()
		drain.cap = 1 << 20
		drain.mu.Unlock()
		sink := &copperCapture{sink: drain}
		time.Sleep(4 * time.Second)
		initial := []string{
			"44 -60 36 minecraft:stone", "92 -60 80 minecraft:stone",
			"44 -59 36 minecraft:air", "92 -59 80 minecraft:air",
		}
		for _, cmd := range setup {
			sendCommand(t, pw, cmd)
			if spec, ok := strings.CutPrefix(cmd, "setblock "); ok {
				// Placement can clear powered while retaining lit.
				initial = append(initial, strings.ReplaceAll(spec, "[lit=true,powered=true]", "[lit=true]"))
			}
		}
		copperRequireStates(t, pw, sink, "INITIAL", initial, true)
		copperSprintTicks(t, pw, sink, 100)

		var out []string
		// Lone row: each cell advanced past unaffected.
		for i := 0; i < 4; i++ {
			out = append(out, probe(pw, sink,
				fmt.Sprintf("%d -59 40 minecraft:copper_block", 48+8*i), i))
		}
		// Boosted row: each centre advanced past exposed.
		for i := 0; i < 2; i++ {
			out = append(out, probe(pw, sink,
				fmt.Sprintf("%d -59 46 minecraft:exposed_copper", 48+8*i), i))
		}
		// Waxed and oxidized rows hold.
		out = append(out, probe(pw, sink, "48 -59 52 minecraft:waxed_copper_block", 0))
		out = append(out, probe(pw, sink, "56 -59 52 minecraft:waxed_copper_block", 1))
		out = append(out, probe(pw, sink, "48 -59 58 minecraft:oxidized_copper", 2))
		out = append(out, probe(pw, sink, "56 -59 58 minecraft:oxidized_copper", 3))
		// Prop pins: the stairs kept facing=north,half=top across the
		// transition — probe the three later stages and count a hit.
		propHit := false
		for j, st := range []string{"exposed_", "weathered_", "oxidized_"} {
			if probe(pw, sink, fmt.Sprintf("48 -59 64 minecraft:%scut_copper_stairs[facing=north,half=top]", st), 10+j) == "hit" {
				propHit = true
			}
		}
		if propHit {
			out = append(out, "hit")
		} else {
			out = append(out, "miss")
		}
		bulbHit := false
		for j, st := range []string{"exposed_", "weathered_", "oxidized_"} {
			if probe(pw, sink, fmt.Sprintf("56 -59 64 minecraft:%scopper_bulb[lit=true]", st), 20+j) == "hit" {
				bulbHit = true
			}
		}
		if bulbHit {
			out = append(out, "hit")
		} else {
			out = append(out, "miss")
		}

		// Phase 2: gated vs free weathered cells in one 40-tick
		// window — the gated cells can only move once their
		// unaffected neighbour has cleared two transitions (~40
		// rolls on its own), the free ones need ~18.
		var phase2 []string
		for _, cmd := range gatedSetup {
			sendCommand(t, pw, cmd)
			phase2 = append(phase2, strings.TrimPrefix(cmd, "setblock "))
		}
		for _, cmd := range freeSetup {
			sendCommand(t, pw, cmd)
			phase2 = append(phase2, strings.TrimPrefix(cmd, "setblock "))
		}
		copperRequireStates(t, pw, sink, "GATED", phase2, false)
		copperSprintTicks(t, pw, sink, 40)
		for i := 0; i < 4; i++ {
			out = append(out, probe(pw, sink,
				fmt.Sprintf("%d -59 70 minecraft:weathered_copper", 48+8*i), i))
		}
		for i := 0; i < 4; i++ {
			out = append(out, probe(pw, sink,
				fmt.Sprintf("%d -59 76 minecraft:weathered_copper", 48+8*i), i))
		}
		return out
	}

	va := run(targets.vanilla)
	mc := run(targets.mcgo)
	for i := range va {
		t.Logf("probe %02d: vanilla=%-4s mcgo=%-4s", i, va[i], mc[i])
	}

	// Lone row: >=3 of 4 cells no longer copper_block on both.
	loneMiss := func(out []string) int {
		n := 0
		for i := 0; i < 4; i++ {
			if out[i] == "miss" {
				n++
			}
		}
		return n
	}
	if loneMiss(mc) < 3 || loneMiss(va) < 3 {
		t.Fatalf("lone copper oxidation: mc=%v vanilla=%v", mc[:4], va[:4])
	}
	// Boosted row: both centres past exposed on both.
	for i := 4; i < 6; i++ {
		if mc[i] != "miss" || va[i] != "miss" {
			t.Fatalf("boosted exposed oxidation: mc[%d]=%s vanilla[%d]=%s", i, mc[i], i, va[i])
		}
	}
	// Waxed + oxidized hold (probes 6..9 all hit).
	for i := 6; i < 10; i++ {
		if mc[i] != "hit" || va[i] != "hit" {
			t.Fatalf("terminal/waxed hold: mc[%d]=%s vanilla[%d]=%s", i, mc[i], i, va[i])
		}
	}
	// Prop pins (probes 10, 11).
	for i := 10; i < 12; i++ {
		if mc[i] != "hit" || va[i] != "hit" {
			t.Fatalf("prop-preserving oxidation: mc[%d]=%s vanilla[%d]=%s", i, mc[i], i, va[i])
		}
	}
	// Gated row (probes 12..15): >=3 of 4 still weathered.
	gatedHold := func(out []string) int {
		n := 0
		for i := 12; i < 16; i++ {
			if out[i] == "hit" {
				n++
			}
		}
		return n
	}
	if gatedHold(mc) < 3 || gatedHold(va) < 3 {
		t.Fatalf("gated weathered hold: mc=%v vanilla=%v", mc[12:16], va[12:16])
	}
	// Free row (probes 16..19): >=3 of 4 advanced past weathered.
	freeAdv := func(out []string) int {
		n := 0
		for i := 16; i < 20; i++ {
			if out[i] == "miss" {
				n++
			}
		}
		return n
	}
	if freeAdv(mc) < 3 || freeAdv(va) < 3 {
		t.Fatalf("free weathered advance: mc=%v vanilla=%v", mc[16:20], va[16:20])
	}
}
