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

func TestBlockDestructionWireParity(t *testing.T) {
	const actor = "CrackActor"
	const packetID = 0x05
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			miner := openChatTestPeer(t, target.addr, actor)
			watcher := openChatTestPeer(t, target.addr, "CrackWatcher")
			far := openChatTestPeer(t, target.addr, "CrackFar")
			capturePlayCommand(t, miner, "gamemode survival")
			capturePlayCommand(t, miner, "tp @s 0.5 -60 0.5")
			capturePlayCommand(t, miner, "tp CrackFar 40.5 -60 0.5")
			capturePlayCommand(t, miner, "setblock 2 -59 0 minecraft:stone")
			if err := miner.Move(0.5, -60, 0.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			assertPlayControlOutcome(t, miner, "")
			assertPlayControlOutcome(t, far, "")

			send := func(action, seq int32) {
				var body protocol.Buffer
				body.VarInt(action)
				body.Position(2, -59, 0)
				body.Byte(4)
				body.VarInt(seq)
				sendChatWirePacket(t, miner, server.IDPlayPlayerActionSB, body.Bytes())
			}
			want := func(stage byte) []byte {
				var body protocol.Buffer
				body.VarInt(miner.EntityID)
				body.Position(2, -59, 0)
				body.Byte(stage)
				return body.Bytes()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			read := func() []byte {
				t.Helper()
				p, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == packetID })
				if err != nil {
					t.Fatalf("observer block destruction: %v", err)
				}
				return p.Data
			}
			send(0, 1)
			for _, stage := range []byte{0, 1} {
				if got := read(); !bytes.Equal(got, want(stage)) {
					t.Fatalf("progress stage %d = %x, want %x", stage, got, want(stage))
				}
			}
			send(1, 2)
			if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == packetID && bytes.Equal(p.Data, want(0xff))
			}); err != nil {
				t.Fatalf("observer crack clear: %v", err)
			}

			capturePlayCommand(t, miner, "item replace entity @s weapon.mainhand with minecraft:wooden_pickaxe")
			send(0, 3)
			if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == packetID && bytes.Equal(p.Data, want(7))
			}); err != nil {
				t.Fatalf("observer progress with wooden pickaxe: %v", err)
			}
			send(2, 4)
			if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == packetID && bytes.Equal(p.Data, want(0xff))
			}); err != nil {
				t.Fatalf("observer crack clear on finish: %v", err)
			}
			var air protocol.Buffer
			air.Position(2, -59, 0)
			air.VarInt(server.StateAir)
			if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayBlockUpdateCB && bytes.Equal(p.Data, air.Bytes())
			}); err != nil {
				t.Fatalf("observer block update after the crack clear: %v", err)
			}
			for _, p := range capturePlayCommand(t, miner, "time query gametime", packetID) {
				if p.ID == packetID {
					t.Fatalf("miner received its own crack progress: %x", p.Data)
				}
			}
			for _, p := range capturePlayCommand(t, far, "list", packetID) {
				if p.ID == packetID {
					t.Fatalf("out-of-range viewer received crack progress: %x", p.Data)
				}
			}
		})
	}
}
