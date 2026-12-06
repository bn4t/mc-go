package blackbox

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWorldBorderTransitionWireParity(t *testing.T) {
	const op = "BorderTransition"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			capturePlayCommand(t, peer, "tick freeze")

			const sizeID, lerpID = 0x5a, 0x59
			checkInit := func(p *conformance.PlayClient, x, z, width, target float64, ticks int64, warnBlocks, warnTicks int32) {
				t.Helper()
				var body protocol.Buffer
				body.Double(x)
				body.Double(z)
				body.Double(width)
				body.Double(target)
				body.VarLong(ticks)
				body.VarInt(29999984)
				body.VarInt(warnBlocks)
				body.VarInt(warnTicks)
				var got []byte
				for _, packet := range p.InitialPackets() {
					if packet.ID == server.IDPlayInitializeBorder {
						got = packet.Data
						break
					}
				}
				if !bytes.Equal(got, body.Bytes()) {
					t.Fatalf("%s Initialize Border %x, want %x", p.Username(), got, body.Bytes())
				}
			}
			checkInit(peer, 0, 0, 59999968, 59999968, 0, 5, 300)
			check := func(cmd string, id int32, sizes []float64, ticks int64) {
				t.Helper()
				var body protocol.Buffer
				for _, size := range sizes {
					body.Double(size)
				}
				if id == lerpID {
					body.VarLong(ticks)
				}
				for _, p := range capturePlayCommand(t, peer, cmd, sizeID, lerpID) {
					if p.ID == id && bytes.Equal(p.Data, body.Bytes()) {
						return
					}
				}
				t.Fatalf("%q did not emit packet %#x with body %x", cmd, id, body.Bytes())
			}
			check("worldborder set 100", sizeID, []float64{100}, 0)
			check("worldborder set 200 10", lerpID, []float64{100, 200}, 10)
			stepBorderTicks(t, peer, 3)

			var currentWidth string
			for _, p := range capturePlayCommand(t, peer, "worldborder get") {
				if p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.worldborder.get" {
					currentWidth = chatTextBlackbox(t, p.Data)
				}
			}
			if currentWidth != "commands.worldborder.get130" {
				t.Fatalf("unexpected transition width reply %q", currentWidth)
			}
			capturePlayCommand(t, peer, "worldborder center 1.5 -2.5")
			capturePlayCommand(t, peer, "worldborder warning distance 8")
			capturePlayCommand(t, peer, "worldborder warning time 2s")
			joined := openChatTestPeer(t, target.addr, "BorderObserver")
			checkInit(joined, 1.5, -2.5, 130, 200, 7, 8, 40)
			check("worldborder add 10 3", lerpID, []float64{130, 140}, 10)
			stepBorderTicks(t, peer, 4)
			check("worldborder add 10", sizeID, []float64{144}, 0)
			check("worldborder set 114 3", lerpID, []float64{144, 114}, 3)
			stepBorderTicks(t, peer, 3)
			check("worldborder add 1", sizeID, []float64{115}, 0)
		})
	}
}

func stepBorderTicks(t *testing.T, peer *conformance.PlayClient, ticks int64) {
	t.Helper()
	age := func() int64 {
		for _, p := range capturePlayCommand(t, peer, "time query gametime") {
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if ok && key == "commands.time.query.gametime" && len(args) == 1 {
				if tick, ok := args[0].(int64); ok {
					return tick
				}
			}
		}
		t.Fatal("no game-time reply")
		return 0
	}
	want := age() + ticks
	capturePlayCommand(t, peer, fmt.Sprintf("tick step %d", ticks))
	deadline := time.Now().Add(10 * time.Second)
	for current := age(); current != want; current = age() {
		if current > want || time.Now().After(deadline) {
			t.Fatalf("game time %d, want %d", current, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
