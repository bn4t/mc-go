package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestBossBarVisibilityWireParity(t *testing.T) {
	const name, bossEvent = "BossBarWire", 0x09
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			var barID []byte
			check := func(command string, want []byte) {
				t.Helper()
				var bodies [][]byte
				for _, p := range capturePlayCommand(t, peer, "bossbar "+command, bossEvent) {
					if p.ID == bossEvent {
						bodies = append(bodies, p.Data)
					}
				}
				if want == nil {
					if len(bodies) != 0 {
						t.Errorf("%s sent unexpected Boss Event bodies %x", command, bodies)
					}
					return
				}
				if len(bodies) != 1 || len(bodies[0]) < 17 || !bytes.Equal(bodies[0][16:], want) {
					t.Fatalf("%s sent Boss Event bodies %x, want one UUID followed by %x", command, bodies, want)
				}
				if barID == nil {
					barID = bytes.Clone(bodies[0][:16])
				} else if !bytes.Equal(bodies[0][:16], barID) {
					t.Fatalf("%s used a different UUID in %x, initial UUID %x", command, bodies[0], barID)
				}
			}
			add := func(title string, progress float32, color, style int32) []byte {
				var b protocol.Buffer
				b.VarInt(0)
				b.Byte(8)
				b.Short(int16(len(title)))
				b.Raw([]byte(title))
				b.Float(progress)
				b.VarInt(color)
				b.VarInt(style)
				b.Byte(0)
				return b.Bytes()
			}
			check(`add test:visibility "initial"`, nil)
			check("set test:visibility players @s", add("initial", 0, 6, 0))
			check("set test:visibility max 50", nil)
			check("set test:visibility value 25", []byte{2, 0x3f, 0, 0, 0})
			check("set test:visibility color blue", []byte{4, 1, 0})
			check("set test:visibility style notched_12", []byte{4, 1, 3})
			check(`set test:visibility name "visible"`, []byte{3, 8, 0, 7, 'v', 'i', 's', 'i', 'b', 'l', 'e'})
			check("set test:visibility visible false", []byte{1})
			check(`set test:visibility name "hidden"`, nil)
			check("set test:visibility value 50", nil)
			check("set test:visibility players", nil)
			check("set test:visibility players @s", nil)
			check("set test:visibility visible true", add("hidden", 1, 1, 3))
			check("set test:visibility value 51", nil)
			check("set test:visibility visible false", []byte{1})
			check("remove test:visibility", nil)
		})
	}
}
