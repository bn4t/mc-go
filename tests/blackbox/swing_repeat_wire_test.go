package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSwingRepeatWireParity(t *testing.T) {
	runSwingRepeatWireParity(t, "effect give @s minecraft:mining_fatigue 30 63 true")
}

func TestItemSwingRepeatWireParity(t *testing.T) {
	runSwingRepeatWireParity(t, `item replace entity @s hotbar.0 with minecraft:stick[minecraft:swing_animation={type:"stab",duration:132}]`)
}

func runSwingRepeatWireParity(t *testing.T, setup string) {
	t.Helper()
	const name = "SwingTiming"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			observer := openChatTestPeer(t, target.addr, "TimingObserver")
			conn, reader, writer := joinPlayBlackbox(t, target.addr, name)
			defer conn.Close()
			join := waitForWirePacket(t, reader, server.IDPlayJoinGame)
			eid, err := protocol.NewPacketReader(join.Data).Int()
			if err != nil {
				t.Fatal(err)
			}
			awaitPlayReadyBlackbox(t, target.addr, conn, reader, writer)
			sink := newChatSinkTP(reader, writer)
			collect := func(marker string) []string {
				return waitForExactSayBB(t, sink, marker, 10*time.Second)
			}
			setupPlayerTickBarrierBB(t, writer)
			sendCommand(t, writer, setup)
			sendCommand(t, writer, "say SWINGPROBE_READY")
			collect("SWINGPROBE_READY")
			swing := func(hand byte) {
				t.Helper()
				if err := writer.WritePacket(server.IDPlaySwingArmSB, []byte{hand}); err != nil {
					t.Fatal(err)
				}
			}
			animation := func(p conformance.Packet) bool {
				if p.ID != server.IDPlayEntityAnimation {
					return false
				}
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				return err == nil && id == eid
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			requireAnimation := func(action byte) {
				t.Helper()
				var want protocol.Buffer
				want.VarInt(eid)
				want.Byte(action)
				p, err := observer.WaitPacket(ctx, animation)
				if err != nil || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("animation %x, want %x: %v", p.Data, want.Bytes(), err)
				}
			}
			swing(0)
			requireAnimation(0)
			waitPlayerTicksBB(t, writer, collect, "SWINGEARLY", 2)
			swing(1)
			const earlyMarker = "SWINGPROBE_EARLY"
			sendCommand(t, writer, "say "+earlyMarker)
			p, err := observer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return animation(p) || bytes.Contains(p.Data, []byte(earlyMarker))
			})
			if err != nil || animation(p) {
				t.Fatalf("early swing receipt %#x body %x: %v", p.ID, p.Data, err)
			}
			waitPlayerTicksBB(t, writer, collect, "SWINGLATE", 70)
			swing(1)
			requireAnimation(3)
		})
	}
}
