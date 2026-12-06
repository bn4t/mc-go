package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The interaction gate: a player's use and dig are dropped until the
// client reports its terrain loaded, or until the grace runs out.
//
// Vanilla 26.2 counts the fallback in admitted player ticks. Go counts
// world ticks from admission. The ordinary unpaused comparison observes
// both clocks before probing a client that never reports loading.
const gateName = "GateProbe"

// gateSign is the sign the reporting client works with and gateSlowSign
// the one the silent client does. They have to be different signs: a
// sign answers nothing at all while another player's editor is open on
// it, and the reporting client leaves its editor open, so one sign
// between the two halves would measure that rule instead of the gate.
var (
	gateSign     = [3]int{8, -60, 0}
	gateSlowSign = [3]int{8, -60, -24}
)

// gateOutcome is what one connection saw of the gate.
type gateOutcome struct {
	swallowed   bool // a use right after joining was dropped
	afterReport bool // a use after the terrain-loaded report was acted on
	afterGrace  bool // a use after the grace was acted on
}

// gateSteps runs the gate script against one server.
func gateSteps(t *testing.T, tag, addr, name string) gateOutcome {
	t.Helper()
	var out gateOutcome

	// A connection that reports nothing: a use inside the first moments
	// of the session is dropped, and the same use works the instant the
	// report goes out. The two halves are what make this a measurement
	// of the gate rather than of the player's position or reach.
	c, pr, pw := joinPlayQuiet(t, addr, name)
	defer c.Close()
	sink := newSignSink(pr, pw)
	_ = c.SetDeadline(time.Time{})

	// A sign to open the editor on, and the player standing in front of
	// it: /tp is a command, which the gate does not touch.
	sendCommand(t, pw, "forceload add -64 -64 128 128")
	signHold(t, pw, "")
	before := sink.syncCount()
	sendCommand(t, pw, fmt.Sprintf("tp %s %g %g %g %g %v", name,
		float64(gateSign[0])+0.5, float64(gateSign[1]), float64(gateSign[2])+3.5, 180.0, 10.0))
	if !sink.waitSync(before, 10*time.Second) {
		t.Fatalf("%s: no teleport to accept after /tp", tag)
	}
	time.Sleep(200 * time.Millisecond)

	mark := sink.mark()
	signUse(t, pw, gateSign, 3)
	time.Sleep(400 * time.Millisecond)
	out.swallowed = len(sink.since(mark)) == 0

	if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	signHold(t, pw, "")
	mark = sink.mark()
	signUse(t, pw, gateSign, 3)
	time.Sleep(500 * time.Millisecond)
	out.afterReport = sawEditor(sink.since(mark))

	out.afterGrace = gateAfterGrace(t, tag, addr, name+"Slow")

	t.Logf("%s: use swallowed=%v, acted on after the report=%v, after the grace=%v",
		tag, out.swallowed, out.afterReport, out.afterGrace)
	return out
}

// gateAfterGrace keeps the loading report absent and waits for actual
// world and player progress from a confirmed, in-reach position.
func gateAfterGrace(t *testing.T, tag, addr, name string) bool {
	t.Helper()
	c, pr, pw := joinPlayQuiet(t, addr, name)
	defer c.Close()
	_ = c.SetDeadline(time.Time{})
	sink := newChatSinkResolvedTP(pr, pw)
	signHold(t, pw, "")

	x, y, z := float64(gateSlowSign[0])+0.5, float64(gateSlowSign[1]), float64(gateSlowSign[2])+3.5
	sendCommand(t, pw, fmt.Sprintf("tp @s %g %g %g 180 10", x, y, z))
	syncPrefix := fmt.Sprintf("%#x:", server.IDPlaySyncPos)
	if !waitGatePackets(sink, func(lines []string) bool {
		for _, line := range lines {
			if body, ok := strings.CutPrefix(line, syncPrefix); ok {
				gotX, gotY, gotZ, valid := parseSyncPos([]byte(body))
				if valid && gotX == x && gotY == y && gotZ == z {
					return true
				}
			}
		}
		return false
	}) {
		t.Fatalf("%s: no slow-client teleport to %g %g %g (%s)", tag, x, y, z, sink.health())
	}

	collect := func(marker string) []string {
		t.Helper()
		var packets []string
		if !waitGatePackets(sink, func(lines []string) bool {
			packets = append(packets, lines...)
			return structureSaidBB(lines, marker)
		}) {
			t.Fatalf("%s: slow client missing %s (%s)", tag, marker, sink.health())
		}
		return packets
	}
	sendCommand(t, pw, fmt.Sprintf(
		"execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] if loaded %d %d %d if block %d %d %d minecraft:oak_sign[rotation=0] run say GATESLOWREADY",
		x, y, z, gateSlowSign[0], gateSlowSign[1], gateSlowSign[2], gateSlowSign[0], gateSlowSign[1], gateSlowSign[2]))
	sendCommand(t, pw, "say GATESLOWREADYEND")
	if !structureSaidBB(collect("GATESLOWREADYEND"), "GATESLOWREADY") {
		t.Fatalf("%s: slow client missing position, loaded cell or sign", tag)
	}

	const grace = 60
	setupPlayerTickBarrierBB(t, pw)
	before := sustainedClock(t, pw, sink)
	waitPlayerTicksBB(t, pw, collect, "GATEGRACE", grace)
	now := sustainedClock(t, pw, sink)
	deadline := time.Now().Add(15 * time.Second)
	for now-before < grace && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		now = sustainedClock(t, pw, sink)
	}
	if now-before < grace {
		t.Fatalf("%s: only %d world ticks elapsed after slow-client teleport, need %d", tag, now-before, grace)
	}
	t.Logf("%s: grace witnessed by %d world ticks and at least %d admitted-player ticks", tag, now-before, grace)

	const sequence = 37
	ackPrefix := fmt.Sprintf("%#x:", server.IDPlayBlockChangedAck)
	editorPrefix := fmt.Sprintf("%#x:", server.IDPlayOpenSignEditor)
	acked, editor := false, false
	sendUseItemOn(t, pw, int32(gateSlowSign[0]), int32(gateSlowSign[1]), int32(gateSlowSign[2]), 3, sequence)
	if !waitGatePackets(sink, func(lines []string) bool {
		for _, line := range lines {
			if body, ok := strings.CutPrefix(line, ackPrefix); ok {
				r := protocol.NewPacketReader([]byte(body))
				got, err := r.VarInt()
				acked = acked || (err == nil && r.Remaining() == 0 && got == sequence)
			}
			if body, ok := strings.CutPrefix(line, editorPrefix); ok {
				r := protocol.NewPacketReader([]byte(body))
				x, y, z, posErr := r.Position()
				_, sideErr := r.Bool()
				target := [3]int{int(x), int(y), int(z)}
				editor = editor || (posErr == nil && sideErr == nil && r.Remaining() == 0 && target == gateSlowSign)
			}
		}
		return acked && editor
	}) {
		t.Logf("%s: slow action sequence %d ack=%t, target editor=%t, %s", tag, sequence, acked, editor, sink.health())
		return false
	}
	t.Logf("%s: received ACK %d and editor for %v", tag, sequence, gateSlowSign)
	return true
}

func waitGatePackets(sink *chatSink, match func([]string) bool) bool {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if match(sink.take()) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// sawEditor reports whether any recorded event is an editor opening.
func sawEditor(events []string) bool {
	_, ok := signEditorSide(events)
	return ok
}

// TestInteractionGateParity proves both servers swallow a player's
// interactions until the terrain-loaded report arrives, and act on them
// once it does, or once the grace has run out without it.
func TestInteractionGateParity(t *testing.T) {
	defer func(previous time.Duration) { clientDeadline = previous }(clientDeadline)
	clientDeadline = 45 * time.Second
	// The setup client needs the same operator level as the rest: without
	// it the real server refuses the setblock, no sign exists, and every
	// use is answered with nothing - which is exactly what a gate looks
	// like, so the test would measure the wrong thing.
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(gateName, gateName+"Slow", gateName+"Setup")}, nil)
	defer tg.cleanup()

	// A sign to interact with, placed before anyone joins: the gate
	// script only has the first three seconds of a session to work in,
	// so no time can go on setting it up.
	setup := func(addr string) {
		c, pr, pw := joinPlayBlackbox(t, addr, gateName+"Setup")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		sink := newChatSink(pr, pw)
		sendCommand(t, pw, fmt.Sprintf("setblock %d %d %d minecraft:oak_sign[rotation=0]", gateSign[0], gateSign[1], gateSign[2]))
		sendCommand(t, pw, fmt.Sprintf("setblock %d %d %d minecraft:oak_sign[rotation=0]", gateSlowSign[0], gateSlowSign[1], gateSlowSign[2]))
		sendCommand(t, pw, "forceload add -64 -64 128 128")
		time.Sleep(500 * time.Millisecond)
		waitDrained(t, pw, sink)
		for _, line := range sink.take() {
			for _, bad := range []string{"nknown or incomplete", "ermission", "o such"} {
				if strings.Contains(line, bad) {
					t.Errorf("%s: the setup command was refused (%s): %s", addr, bad, line)
				}
			}
		}
	}
	setup(tg.vanilla)
	setup(tg.mcgo)

	v := gateSteps(t, "vanilla", tg.vanilla, gateName)
	m := gateSteps(t, "mc-go", tg.mcgo, gateName)

	for _, got := range []struct {
		tag string
		gateOutcome
	}{{"vanilla", v}, {"mc-go", m}} {
		if !got.swallowed {
			t.Errorf("%s acted on a use sent before the client reported loading", got.tag)
		}
		if !got.afterReport {
			t.Errorf("%s did not act on a use sent after the terrain-loaded report", got.tag)
		}
		if !got.afterGrace {
			t.Errorf("%s did not act on a use sent after the grace had run out", got.tag)
		}
	}
	if v != m {
		t.Errorf("vanilla %+v, mc-go %+v", v, m)
	}
}
