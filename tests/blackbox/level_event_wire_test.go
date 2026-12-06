package blackbox

import (
	"bytes"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestBlockBreakLevelEventWireParity(t *testing.T) {
	const name = "LevelEventWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	stone, ok := world.BlockStateOf("stone", nil)
	if !ok {
		t.Fatal("missing 26.2 stone state")
	}
	var want protocol.Buffer
	want.Int(2001)
	want.Position(-3, -59, 2)
	want.Int(int32(stone))
	want.Bool(false)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "tp @s -2.5 -60 3.5", server.IDPlaySyncPos)
			for _, tc := range []struct {
				command string
				emit    bool
			}{
				{"setblock -3 -59 2 minecraft:stone", false},
				{"setblock -3 -59 2 minecraft:air destroy", true},
			} {
				var events []conformance.Packet
				success := false
				for _, p := range capturePlayCommand(t, peer, tc.command, server.IDPlayLevelEvent) {
					if p.ID == server.IDPlayLevelEvent {
						events = append(events, p)
					} else if chatKey(p.Data) == "commands.setblock.success" {
						success = true
					}
				}
				if !success {
					t.Fatalf("%q did not report success", tc.command)
				}
				if tc.emit {
					if len(events) != 1 || !bytes.Equal(events[0].Data, want.Bytes()) {
						t.Fatalf("Level Event packets = %v, want one body %x", events, want.Bytes())
					}
				} else if len(events) != 0 {
					t.Fatalf("plain block replacement emitted Level Event %v", events)
				}
			}
		})
	}
}
