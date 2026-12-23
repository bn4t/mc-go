package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A player at (-0.5, -16.5) is in column (-1, -2). The hive is in the
// corner column (-4, -5), where truncating either coordinate loses it.
func TestDebugWindowLifecycleParity(t *testing.T) {
	const op = "DebugView"
	const timing, hives, raids = 0, 7, 11
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer tg.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			c := openChatTestPeer(t, target.addr, op)
			initial := c.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			shape := liveWindowShape(t, server.ProtocolVersion)
			w := &liveWindowTrace{}
			if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
				t.Fatal(err)
			}
			command := func(cmd string) {
				t.Helper()
				if err := c.Command(cmd); err != nil {
					t.Fatal(err)
				}
			}
			const home = "tp @s -0.5 -60 -16.5"
			corner := [2]int32{-1, -2}
			command(home)
			if err := readLiveWindow(ctx, c, shape, w, corner, nil, nil); err != nil {
				t.Fatal(err)
			}
			command("setblock -50 -60 -66 minecraft:beehive[honey_level=2]")
			liveWindowFence(t, ctx, c, shape, w, "edge-hive-installed")
			var hive protocol.Buffer
			hive.Position(-50, -60, -66)
			hive.VarInt(hives)
			hive.Bool(true)
			hive.VarInt(912) // beehive
			hive.VarInt(0)
			hive.VarInt(2)
			hive.Bool(false)
			known := map[[2]int32]bool{}
			subscribe := func(enabled bool) {
				t.Helper()
				request := []byte{1, timing}
				if enabled {
					request = []byte{3, timing, raids, hives}
				} else {
					clear(known)
				}
				sendChatWirePacket(t, c, server.IDPlayDebugSubscriptionRequestSB, request)
			}
			// Tick timing remains subscribed as a fence even when the two value
			// subscriptions are off. Observe complete batches and the following ticks.
			check := func(label string, at [2]int32, radius int32, newChunks, newHives int) {
				t.Helper()
				updates, blocks := 0, 0
				apply := func(p conformance.Packet) error {
					if err := w.apply(c, shape, p); err != nil {
						return err
					}
					switch p.ID {
					case ids.PlayForgetChunk, ids.PlayDebugChunkValue:
						if len(p.Data) < 8 {
							return fmt.Errorf("short chunk key %x", p.Data)
						}
						k := [2]int32{int32(binary.BigEndian.Uint32(p.Data[4:])), int32(binary.BigEndian.Uint32(p.Data))}
						if p.ID == ids.PlayForgetChunk {
							delete(known, k)
							return nil
						}
						if !bytes.Equal(p.Data[8:], []byte{raids, 1, 0}) || known[k] || w.loaded[k] == nil {
							return fmt.Errorf("chunk value %x at %v, already sent=%t loaded=%t", p.Data, k, known[k], w.loaded[k] != nil)
						}
						known[k] = true
						updates++
					case ids.PlayDebugBlockValue:
						if !bytes.Equal(p.Data, hive.Bytes()) || w.loaded[[2]int32{-4, -5}] == nil {
							return fmt.Errorf("unexpected hive value %x", p.Data)
						}
						blocks++
					}
					return nil
				}
				if err := coldJoinToken(ctx, c, "debug-"+label, apply); err != nil {
					t.Fatalf("%s: %v", label, err)
				}
				for ticks := 0; ticks < 8; {
					p, err := c.ReadPacket(ctx)
					if err != nil {
						t.Fatalf("%s after %d updates with %d columns: %v", label, updates, len(w.loaded), err)
					}
					if err := apply(p); err != nil {
						t.Fatalf("%s: %v", label, err)
					}
					if len(w.loaded) != int((2*radius+1)*(2*radius+1)) || !w.hasSquare(at, radius) {
						ticks = 0
					} else if p.ID == ids.PlayDebugSample {
						ticks++
					}
				}
				if updates != newChunks || blocks != newHives {
					t.Fatalf("%s: got %d raid and %d hive values, want %d and %d", label, updates, blocks, newChunks, newHives)
				}
			}
			subscribe(false)
			check("before", corner, 3, 0, 0)
			subscribe(true)
			check("initial", corner, 3, 49, 1)
			subscribe(true)
			check("unchanged", corner, 3, 0, 0)
			subscribe(false)
			check("off", corner, 3, 0, 0)
			subscribe(true)
			check("resubscribe", corner, 3, 49, 1)
			sendChatWirePacket(t, c, server.IDPlayClientInfoSB, clientInformationBody(3))
			check("grow", corner, 4, 32, 0)
			command("tp @s 0.5 -60 -16.5")
			check("shift", [2]int32{0, -2}, 4, 9, 0)
			sendChatWirePacket(t, c, server.IDPlayClientInfoSB, clientInformationBody(2))
			check("shrink", [2]int32{0, -2}, 3, 0, 0)
			command("tp @s 160.5 -60 160.5")
			check("far", [2]int32{10, 10}, 3, 49, 0)
			command(home)
			check("return", corner, 3, 49, 1)
			subscribe(false)
			sendChatWirePacket(t, c, server.IDPlayClientInfoSB, clientInformationBody(3))
			check("silent", corner, 4, 0, 0)
			subscribe(true)
			check("wide", corner, 4, 81, 1)
		})
	}
}
