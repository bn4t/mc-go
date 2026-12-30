package blackbox

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestNegativeFractionalChunkWindowParity(t *testing.T) {
	const name = "NegativeWindow"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ label, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.label, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			c := compactSaveOpen(t, ctx, target.addr, 776, name)
			defer c.Close()
			shape := liveWindowShape(t, 776)
			w := &liveWindowTrace{}
			initial := c.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
				t.Fatal(err)
			}
			liveWindowFence(t, ctx, c, shape, w, "negative-window-ready")

			send := func(command string) {
				t.Helper()
				if err := c.Command(command); err != nil {
					t.Fatal(err)
				}
			}
			read := func(phase string) conformance.Packet {
				t.Helper()
				packet, err := c.ReadPacket(ctx)
				if err != nil {
					t.Fatalf("%s at center %v with %d columns: %v", phase, w.center, len(w.loaded), err)
				}
				if err := w.apply(c, shape, packet); err != nil {
					t.Fatalf("%s: %v", phase, err)
				}
				return packet
			}

			// Decimal spelling makes this an integer-valued pose with no block centering.
			wantCenter := [2]int32{-1, -2}
			send("tp @s -1.0 -60 -17.0")
			if err := readLiveWindow(ctx, c, shape, w, wantCenter, nil, nil); err != nil {
				t.Fatal(err)
			}
			liveWindowFence(t, ctx, c, shape, w, "negative-control-window-ready")
			if len(w.loaded) != 49 {
				t.Fatalf("control window at %v has %d columns", w.center, len(w.loaded))
			}
			readPosition := func(index string) float64 {
				t.Helper()
				send("data get entity @s Pos[" + index + "]")
				for {
					p := read("authoritative move")
					if p.ID != server.IDPlaySystemChatCB {
						continue
					}
					key, args, _ := componentArgs("0x79:" + string(p.Data))
					if key != "commands.data.entity.query" || len(args) != 2 {
						continue
					}
					text := mobKBComponentTextBB(args[1])
					got, err := strconv.ParseFloat(strings.TrimSuffix(text, "d"), 64)
					if err != nil {
						t.Fatalf("authoritative Pos[%s] = %q from %#v", index, text, args[1])
					}
					return got
				}
			}
			var x, z float64
			for range 10 {
				if err := c.Move(-1, -60, -16.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				if err := c.SendPacket(server.IDPlayClientTickEndSB, nil); err != nil {
					t.Fatal(err)
				}
				// Commands do not wait for the tick that applies the move.
				awaitPacketTick(t, c)
				x, z = readPosition("0"), readPosition("2")
				if x == -1 && z == -16.5 {
					break
				}
			}
			if x != -1 || z != -16.5 {
				t.Fatalf("authoritative horizontal pose = (%v, %v), want (-1, -16.5)", x, z)
			}
			if w.center != wantCenter {
				t.Errorf("fractional move advertised center %v, want %v", w.center, wantCenter)
			}

			if err := c.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(3)); err != nil {
				t.Fatal(err)
			}
			for len(w.loaded) != 81 || w.open {
				read("view distance update")
			}
			checkNegativeSquareWindow(t, "view distance update", w, wantCenter)

			before := w.center
			send("tp @s -160.5 -60 -176.5")
			for w.center == before || len(w.loaded) != 81 || w.open || w.loaded[w.center] == nil {
				read("fractional teleport")
			}
			checkNegativeSquareWindow(t, "fractional teleport", w, [2]int32{-11, -12})
		})
	}
}

func checkNegativeSquareWindow(t *testing.T, phase string, w *liveWindowTrace, want [2]int32) {
	t.Helper()
	if w.center != want {
		t.Errorf("%s advertised center %v, want %v", phase, w.center, want)
	}
	for x := want[0] - 4; x <= want[0]+4; x++ {
		for z := want[1] - 4; z <= want[1]+4; z++ {
			if w.loaded[[2]int32{x, z}] == nil {
				t.Errorf("%s window of %d columns lacks (%d, %d) in the square around %v", phase, len(w.loaded), x, z, want)
				return
			}
		}
	}
}
