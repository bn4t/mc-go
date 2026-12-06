package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGameTestHighlightWireParity(t *testing.T) {
	const name = "TestHighlight"
	const highlight = 0x28
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "setblock -5 69 11 minecraft:stone")
			capturePlayCommand(t, peer, "setblock -5 71 7 minecraft:stone")
			capturePlayCommand(t, peer, "tp @s -4.5 70 11.5 180 0", server.IDPlaySyncPos)
			assertPlayControlOutcome(t, peer, "")
			got := capturePlayCommand(t, peer, "test pos", highlight)
			sawMiss := false
			for _, p := range got {
				if p.ID == highlight {
					t.Errorf("outside a test sent a highlight %x", p.Data)
				}
				sawMiss = sawMiss || chatTextBlackbox(t, p.Data) == "commands.test.error.no_test_containing_pos-5717"
			}
			if !sawMiss {
				t.Fatalf("expected no-test feedback, got %v", got)
			}

			capturePlayCommand(t, peer, `setblock -6 69 4 minecraft:test_instance_block{data:{size:[I;4,4,5],rotation:"none",ignore_entities:0b,status:"cleared",test:"minecraft:always_pass"}}`)
			probe := func(command, variable string, x, relativeX int32) {
				t.Helper()
				var want protocol.Buffer
				want.Position(x, 71, 7)
				want.Position(relativeX, 1, 2)
				copyText := fmt.Sprintf("final BlockPos %s = new BlockPos(%d, 1, 2);", variable, relativeX)
				count := 0
				sawRelative := false
				for _, p := range capturePlayCommand(t, peer, command, highlight) {
					if p.ID != highlight {
						sawRelative = sawRelative || chatKey(p.Data) == "commands.test.relative_position" && bytes.Contains(p.Data, []byte(copyText))
						continue
					}
					count++
					if !sawRelative && !strings.HasPrefix(command, "execute ") {
						t.Errorf("%q sent highlight before relative feedback", command)
					}
					if !bytes.Equal(p.Data, want.Bytes()) {
						t.Fatalf("%q body = %x, want %x", command, p.Data, want.Bytes())
					}
				}
				if count != 1 || !sawRelative {
					t.Fatalf("%q emitted %d highlight packets, relative feedback=%t", command, count, sawRelative)
				}
			}
			probe("test pos", "pos", -5, 1)
			probe("test pos target", "target", -5, 1)
			probe("execute at @s run test pos anchored", "anchored", -5, 1)
			capturePlayCommand(t, peer, `data merge block -6 69 4 {data:{rotation:"clockwise_90"}}`)
			capturePlayCommand(t, peer, "setblock -2 69 11 minecraft:stone")
			capturePlayCommand(t, peer, "setblock -2 71 7 minecraft:stone")
			capturePlayCommand(t, peer, "tp @s -1.5 70 11.5 180 0", server.IDPlaySyncPos)
			assertPlayControlOutcome(t, peer, "")
			probe("test pos edge", "edge", -2, 4)
		})
	}
}
