package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestPlayerLookPacketsWireParity(t *testing.T) {
	const op, anchor = "LookPacketOp", "LookPacketEye"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	const lookAt, rotation = 0x47, 0x49
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			driver := openChatTestPeer(t, target.addr, op)
			view := openChatTestPeer(t, target.addr, anchor)
			capturePlayCommand(t, driver, "tick freeze")
			capturePlayCommand(t, driver, "tp LookPacketEye 6.5 -57.0 7.5")
			capturePlayCommand(t, driver, "tp @s 0.5 -60.0 0.5 10 20")
			expect := func(cmd string, id int32, body []byte) {
				t.Helper()
				var seen [][]byte
				for _, p := range capturePlayCommand(t, driver, cmd, lookAt, rotation) {
					if p.ID == id {
						seen = append(seen, p.Data)
					}
				}
				if len(seen) != 1 || !bytes.Equal(seen[0], body) {
					t.Fatalf("%s emitted %#x %x, want one packet with %x", cmd, id, seen, body)
				}
			}
			for _, tc := range []struct {
				command                    string
				yaw, pitch                 float32
				relativeYaw, relativePitch bool
			}{
				{"rotate @s 90.5 -45.25", 90.5, -45.25, false, false},
				{"rotate @s ~10 ~-5", 10, -5, true, true},
				{"rotate @s ~10 23", 10, 23, true, false},
				{"rotate @s 12 ~5", 12, 5, false, true},
				{"execute rotated 50 20 run rotate @s ~5 ~-5", 43, -13, true, true},
			} {
				var body protocol.Buffer
				body.Float(tc.yaw)
				body.Bool(tc.relativeYaw)
				body.Float(tc.pitch)
				body.Bool(tc.relativePitch)
				expect(tc.command, rotation, body.Bytes())
			}
			for _, tc := range []struct {
				command  string
				from     int32
				x, y, z  float64
				toEntity bool
				to       int32
			}{
				{"rotate @s facing 8.5 -57.0 9.5", 0, 8.5, -57, 9.5, false, 0},
				{"execute anchored eyes run rotate @s facing 8.5 -57.0 9.5", 1, 8.5, -57, 9.5, false, 0},
				{"rotate @s facing entity LookPacketEye feet", 0, 6.5, -57, 7.5, true, 0},
				{"execute anchored eyes run rotate @s facing entity LookPacketEye eyes", 1, 6.5, -57 + float64(float32(1.62)), 7.5, true, 1},
			} {
				var body protocol.Buffer
				body.VarInt(tc.from)
				body.Double(tc.x)
				body.Double(tc.y)
				body.Double(tc.z)
				body.Bool(tc.toEntity)
				if tc.toEntity {
					body.VarInt(view.EntityID)
					body.VarInt(tc.to)
				}
				expect(tc.command, lookAt, body.Bytes())
			}
		})
	}
}
