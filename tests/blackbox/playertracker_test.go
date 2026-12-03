package blackbox

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	stationaryPlayer = "PT_Watched"
	stationaryTime   = "PTFrame"
)

// The displayed play_time emits a packet on each watched player frame.
// Tracker packets precede that frame's score on the same observer stream.
func TestStationaryPlayerTrackerCadenceParity(t *testing.T) {
	// The two teleport phases below describe the in-process mc-go and stock
	// tracker implementations. An external server may use a different phase.
	if os.Getenv(targetProp) != "" {
		t.Skipf("%s mode: stationary tracker comparison needs in-process mc-go", targetProp)
	}
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor("PT_Observer")}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct {
		name, addr string
		ingressTP  bool
	}{{"vanilla", targets.vanilla, false}, {"mc-go", targets.mcgo, true}} {
		t.Run(endpoint.name, func(t *testing.T) {
			oc, opr, opw, _ := joinPlayEid(t, endpoint.addr, "PT_Observer")
			defer oc.Close()
			awaitPlayReadyBlackbox(t, endpoint.addr, oc, opr, opw)
			sink := newFtCadenceSink(opr, opw)
			command := func(text, marker string) []string {
				t.Helper()
				sendCommand(t, opw, text)
				sendCommand(t, opw, "say "+marker)
				return ftWaitSay(t, sink, marker)
			}
			command("tp @s 0.5 162 -4.5", "PT_VIEW_READY")
			command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time", "PT_FRAME_OBJECTIVE")
			command("scoreboard objectives setdisplay sidebar "+stationaryTime, "PT_FRAME_DISPLAY")

			wc, wpr, wpw, id := joinPlayEid(t, endpoint.addr, stationaryPlayer)
			defer wc.Close()
			awaitPlayReadyBlackbox(t, endpoint.addr, wc, wpr, wpw)
			// Confirm teleports and keep the client alive without echoing movement.
			newFtCadenceSink(wpr, wpw)

			capture := stationaryPlayerFrames{id: id}
			capture.read(t, sink.take())
			capture.wait(t, sink, capture.frame+10)
			beforeTeleport, requestFrame := len(capture.body), capture.frame
			const marker = "PT_WATCHED_TELEPORTED"
			capture.marker = marker
			capture.read(t, command("tp "+stationaryPlayer+" 2.5 162 0.5", marker))
			capture.wait(t, sink, requestFrame+850)
			capture.check(t, beforeTeleport, endpoint.ingressTP)
		})
	}
}

type stationaryPlayerBodyFrame struct {
	packet   int32
	previous int32
	raw      []byte
}

func (event stationaryPlayerBodyFrame) frame() int32 { return event.previous + 1 }

type stationaryPlayerFrames struct {
	id          int32
	frame       int32
	marker      string
	completedAt int32
	body        []stationaryPlayerBodyFrame
}

func (capture *stationaryPlayerFrames) wait(t *testing.T, sink *ftCadenceSink, want int32) {
	t.Helper()
	deadline := time.Now().Add(85 * time.Second)
	for capture.frame < want {
		if time.Now().After(deadline) {
			t.Fatalf("watched play_time stalled at %d, want %d; %s", capture.frame, want, sink.health())
		}
		capture.read(t, sink.take())
		if capture.frame < want {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func (capture *stationaryPlayerFrames) read(t *testing.T, lines []string) {
	t.Helper()
	ids := server.LatestVersion().IDs
	for _, line := range lines {
		if capture.marker != "" && structureSaidBB([]string{line}, capture.marker) {
			capture.completedAt = capture.frame
		}
		id, body, _ := strings.Cut(line, ":")
		packet, err := strconv.ParseInt(id, 0, 32)
		if err != nil {
			t.Fatalf("invalid observer packet ID %q: %v", id, err)
		}
		switch int32(packet) {
		case server.IDPlayUpdateScore:
			r := protocol.NewPacketReader([]byte(body))
			holder, a := r.String()
			objective, b := r.String()
			value, c := r.VarInt()
			if a != nil || b != nil || c != nil {
				t.Fatalf("invalid Update Score %x", body)
			}
			if holder == stationaryPlayer && objective == stationaryTime {
				if value != capture.frame+1 {
					t.Fatalf("watched play_time jumped from %d to %d", capture.frame, value)
				}
				capture.frame = value
			}
		case ids.PlaySpawnEntity, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayEntityTeleportCB:
			raw := []byte(body)
			eid, err := protocol.NewPacketReader(raw).VarInt()
			if err != nil {
				t.Fatalf("invalid entity ID in observer packet %#x: %v", packet, err)
			}
			if eid == capture.id {
				capture.body = append(capture.body, stationaryPlayerBodyFrame{int32(packet), capture.frame, raw})
			}
		}
	}
}

func (capture *stationaryPlayerFrames) check(t *testing.T, beforeTeleport int, ingressTP bool) {
	t.Helper()
	ids := server.LatestVersion().IDs
	const periodicGap, lateGap, minimumPeriodics = 60, 802, 14
	var zeroDelta protocol.Buffer
	zeroDelta.VarInt(capture.id)
	zeroDelta.Short(0)
	zeroDelta.Short(0)
	zeroDelta.Short(0)
	zeroDelta.Bool(false)

	var spawn, pair int32
	for _, event := range capture.body[:beforeTeleport] {
		if event.packet == ids.PlaySpawnEntity {
			spawn = event.frame()
		} else if event.packet == ids.PlayMoveEntityPos && spawn != 0 {
			if !bytes.Equal(event.raw, zeroDelta.Bytes()) {
				t.Fatalf("pairing move_entity_pos %x, want %x", event.raw, zeroDelta.Bytes())
			}
			pair = event.frame()
			break
		}
	}
	if pair == 0 || pair-spawn > 5 {
		t.Fatalf("no prompt pairing zero delta after spawn: spawn frame %d, pairing frame %d", spawn, pair)
	}
	if capture.completedAt == 0 {
		t.Fatal("missing typed teleport command receipt")
	}

	// Java first reports the teleport with the old ground flag, then its
	// transition to airborne. Both belong to the command's first eight frames.
	earlyEnd := capture.completedAt + 8
	var early, late []stationaryPlayerBodyFrame
	var periodicFrames []int32
	for _, event := range capture.body[beforeTeleport:] {
		if event.frame() > capture.frame {
			break // The following score for this packet has not arrived.
		}
		switch event.packet {
		case ids.PlayEntityTeleportCB:
			if event.frame() <= earlyEnd {
				early = append(early, event)
			} else {
				late = append(late, event)
			}
		case ids.PlayMoveEntityPos:
			if !bytes.Equal(event.raw, zeroDelta.Bytes()) {
				t.Fatalf("periodic move_entity_pos at frame %d was %x, want %x", event.frame(), event.raw, zeroDelta.Bytes())
			}
			periodicFrames = append(periodicFrames, event.frame())
		default:
			t.Fatalf("unexpected observer body packet %#x at frame %d: %x", event.packet, event.frame(), event.raw)
		}
	}

	earlyGround := []bool{true, false}
	if ingressTP {
		earlyGround = []bool{false}
	}
	if len(early) != len(earlyGround) || len(late) != 1 {
		t.Fatalf("absolute counts early=%d late=%d, want early=%d late=1", len(early), len(late), len(earlyGround))
	}
	for i, event := range early {
		event.checkAbsolute(t, earlyGround[i])
	}
	late[0].checkAbsolute(t, false)

	wantPeriodics := int((capture.frame - pair) / periodicGap)
	if wantPeriodics < minimumPeriodics || len(periodicFrames) != wantPeriodics {
		t.Fatalf("periodic frames %v, want %d updates after pairing at %d through %d", periodicFrames, wantPeriodics, pair, capture.frame)
	}
	for i, frame := range periodicFrames {
		if expected := pair + int32(i+1)*periodicGap; frame != expected {
			t.Fatalf("periodic frames %v, slot %d at %d, want %d", periodicFrames, i+1, frame, expected)
		}
	}

	lastEarly := early[len(early)-1]
	anchor := lastEarly.frame()
	if ingressTP {
		// The Go command sends its teleport between tracker passes. Count
		// from the last completed interval-2 gate on the observed grid.
		anchor = lastEarly.previous
		if anchor%2 != periodicFrames[0]%2 {
			anchor--
		}
	}
	if gap := late[0].frame() - anchor; gap != lateGap {
		t.Fatalf("late absolute frame %d was %d frames after gate %d, want %d; early absolute between scores %d and %d",
			late[0].frame(), gap, anchor, lateGap, lastEarly.previous, lastEarly.frame())
	}
	t.Logf("play_time 1..%d; pairing frame %d; periodic frames %v; early ground %v, last absolute between scores %d and %d; late absolute frame %d after %d frames",
		capture.frame, pair, periodicFrames, earlyGround, lastEarly.previous, lastEarly.frame(), late[0].frame(), lateGap)
}

func (event stationaryPlayerBodyFrame) checkAbsolute(t *testing.T, onGround bool) {
	t.Helper()
	r := protocol.NewPacketReader(event.raw)
	_, a := r.VarInt()
	x, b := r.Double()
	y, c := r.Double()
	z, d := r.Double()
	_, e := r.Read(3 * 8) // Three velocity doubles.
	yaw, f := r.Float()
	pitch, g := r.Float()
	ground, h := r.Bool()
	if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || h != nil || r.Remaining() != 0 {
		t.Fatalf("invalid entity_position_sync at frame %d: %x", event.frame(), event.raw)
	}
	if x != 2.5 || y != 162 || z != 0.5 || yaw != 0 || pitch != 0 || ground != onGround {
		t.Fatalf("absolute at frame %d has position (%g,%g,%g) rotation (%g,%g) onGround=%t, want (2.5,162,0.5) (0,0) %t",
			event.frame(), x, y, z, yaw, pitch, ground, onGround)
	}
}
