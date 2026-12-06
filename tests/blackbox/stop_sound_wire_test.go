package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestStopSoundWireParity(t *testing.T) {
	const op = "StopSoundProbe"
	const packetID = 0x77
	const sound = "minecraft:block.stone.place"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	var soundOnly, sourceAndSound protocol.Buffer
	soundOnly.Byte(2)
	soundOnly.String(sound)
	sourceAndSound.Byte(3)
	sourceAndSound.VarInt(4)
	sourceAndSound.String(sound)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			for _, tc := range []struct {
				arguments, reply string
				want             []byte
			}{
				{"", "commands.stopsound.success.sourceless.any", []byte{0}},
				{" block", "commands.stopsound.success.source.any", []byte{1, 4}},
				{" * " + sound, "commands.stopsound.success.sourceless.sound", soundOnly.Bytes()},
				{" block " + sound, "commands.stopsound.success.source.sound", sourceAndSound.Bytes()},
				{" *", "", nil},
			} {
				packets := capturePlayCommand(t, peer, "stopsound @s"+tc.arguments, packetID)
				var matches int
				var sawReply bool
				for _, p := range packets {
					if p.ID != packetID {
						sawReply = sawReply || tc.reply == "" || chatKey(p.Data) == tc.reply
						continue
					}
					if sawReply || tc.want == nil || !bytes.Equal(p.Data, tc.want) {
						t.Fatalf("arguments %q sent packet %x (reply already seen %v), want %x", tc.arguments, p.Data, sawReply, tc.want)
					}
					matches++
				}
				wantMatches := 0
				if tc.want != nil {
					wantMatches = 1
				}
				if matches != wantMatches || !sawReply {
					t.Fatalf("arguments %q sent %d packets and reply %v, want %d and %s", tc.arguments, matches, sawReply, wantMatches, tc.reply)
				}
			}
		})
	}
}
