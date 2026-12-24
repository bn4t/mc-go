//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const trackedStand = "@e[type=minecraft:armor_stand,limit=1]"

// Keep both ends of the teleport in ticking chunks. The operator stays
// at the remote end so that command receipts never drain the viewer's wire.
func runStandTracking(t *testing.T, check func(*testing.T, *movingBorderDriver, *conformance.PlayClient)) {
	t.Helper()
	const remote, viewer = "StandRemote", "StandWatch"
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(remote, viewer)}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(remote, 4)
		s.SetOpLevel(viewer, 4)
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			join := func(user string, x float64) *conformance.PlayClient {
				t.Helper()
				c := openChatTestPeer(t, host.addr, user)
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
				if err := c.Command(fmt.Sprintf("tp @s %.1f -60 %.1f", x, x)); err != nil {
					t.Fatal(err)
				}
				dest := [2]int32{int32(x) >> 4, int32(x) >> 4}
				liveWindowFence(t, ctx, c, shape, w, user+"-moved")
				if !w.hasWindow(dest) {
					if err := readLiveWindow(ctx, c, shape, w, dest, nil, nil); err != nil {
						t.Fatal(err)
					}
				}
				liveWindowFence(t, ctx, c, shape, w, user+"-ready")
				return c
			}
			op := &movingBorderDriver{t: t, ctx: ctx, client: join(remote, 140.5)}
			watch := join(viewer, 8.5)
			movingBorderReply(t, op.command("tick freeze"), "commands.tick.status.frozen")
			op.step(op.age(), 3)
			check(t, op, watch)
		})
	}
}

func TestArmorStandAttributeWireParity(t *testing.T) {
	runStandTracking(t, func(t *testing.T, op *movingBorderDriver, watch *conformance.PlayClient) {
		var stand int32
		check := func(label string, wantAdds, wantRemoves, wantValues int, speed float64, bundled bool) {
			t.Helper()
			var adds, removes, values int
			var inside bool
			err := coldJoinToken(op.ctx, watch, "stand-"+label, func(p conformance.Packet) error {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case 0x00: // bundle delimiter
					inside = !inside
				case server.IDPlaySpawnEntity:
					id, a := r.VarInt()
					_, b := r.UUID()
					kind, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						return fmt.Errorf("malformed spawn %x", p.Data)
					}
					if kind == 5 { // 26.2 armor stand
						if !inside || stand != 0 && id != stand {
							return fmt.Errorf("stand pairing %d after %d in bundle=%t", id, stand, inside)
						}
						adds++
						stand = id
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 0 {
						return fmt.Errorf("malformed remove %x", p.Data)
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							return err
						}
						if id == stand {
							removes++
						}
					}
				case server.IDPlayUpdateAttributes:
					id, err := r.VarInt()
					if err != nil {
						return err
					}
					if stand != 0 && id == stand {
						var body protocol.Buffer
						body.VarInt(stand)
						body.VarInt(1)
						body.VarInt(26) // movement speed
						body.Double(speed)
						body.VarInt(0)
						if !bytes.Equal(p.Data, body.Bytes()) || inside != bundled {
							return fmt.Errorf("attributes %x in bundle=%t, want %x in bundle=%t", p.Data, inside, body.Bytes(), bundled)
						}
						values++
					}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			if inside || adds != wantAdds || removes != wantRemoves || values != wantValues {
				t.Fatalf("%s: adds=%d removes=%d values=%d inside=%t", label, adds, removes, values, inside)
			}
		}
		movingBorderReply(t, op.command("summon armor_stand 8.5 -60 8.5 {Marker:1b,NoGravity:1b}"), "commands.summon.success")
		check("new", 1, 0, 0, 0, false)
		op.step(op.age(), 4)
		check("first", 0, 0, 1, .7, false)
		for i, dest := range []string{"140.5 -60 140.5", "8.5 -60 8.5"} {
			movingBorderReply(t, op.command("tp "+trackedStand+" "+dest), "commands.teleport.success.location.single")
			op.step(op.age(), 4)
			if i == 0 {
				check("leave", 0, 1, 0, 0, false)
			} else {
				check("return", 1, 0, 1, .7, true)
			}
		}
	})
}
