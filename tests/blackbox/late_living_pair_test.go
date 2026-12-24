//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLateLivingTeleportPairParity(t *testing.T) {
	const left, right = "StayView", "ArriveView"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(left, right)}, func(s *server.Server) { s.ViewDistance = 3; s.SimulationDistance = 4 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			join := func(name string, x float64) *conformance.PlayClient {
				c := openChatTestPeer(t, host.addr, name)
				resident := map[int32]bool{}
				pending := map[int32]bool{}
				see := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayChunkData:
						cx, a := r.Int()
						cz, b := r.Int()
						if a != nil || b != nil {
							t.Fatal("column coordinates")
						}
						if cz == 0 {
							pending[cx] = true
						}
					case server.IDPlayChunkBatchDone:
						for col := range pending {
							resident[col] = true
						}
						clear(pending)
					case server.IDPlayForgetChunk:
						k, e := r.Long()
						if e != nil || r.Remaining() != 0 {
							t.Fatal("forget column")
						}
						if int32(k>>32) == 0 {
							delete(resident, int32(k))
							delete(pending, int32(k))
						}
					}
				}
				for _, packet := range c.InitialPackets() {
					see(packet)
				}
				if err := c.Command(fmt.Sprintf("tp @s %g -60 8.5 180 0", x)); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, ctx, c, "absolute viewer position", func(p conformance.Packet) bool {
					see(p)
					if p.ID != server.IDPlaySyncPos {
						return false
					}
					sx, sy, sz, ok := parseSyncPos(p.Data)
					return ok && sx == x && sy == -60 && sz == 8.5
				})
				if err := c.Move(x, -60, 8.5, 180, 0, true); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, ctx, c, "late-arrival", see)
				ready := func() bool { return resident[2] && (name == right || resident[0]) }
				if !ready() {
					waitNoteUsePacket(t, ctx, c, "target column batch", func(p conformance.Packet) bool { see(p); return ready() })
				}
				noteUseCondition(t, &movingBorderDriver{t: t, ctx: ctx, client: c}, fmt.Sprintf("if entity @s[x=%g,y=-60,z=8.5,distance=..0.001]", x))
				return c
			}
			a, b := join(left, 8.5), join(right, 60.5)
			d := &movingBorderDriver{t: t, ctx: ctx, client: a}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			start := d.age()
			if err := a.Command(`summon armor_stand 0.50006 -60 8.50009 {Tags:["tst"],Marker:1b,NoGravity:1b}`); err != nil {
				t.Fatal(err)
			}
			kind, ok := server.EntityTypeID("armor_stand")
			if !ok {
				t.Fatal("missing armor stand entity type")
			}
			var id int32
			var uuid [16]byte
			// Keep the exact sub-grid coordinates in the original spawn.
			old := waitNoteUsePacket(t, ctx, a, "original pairing", func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				n, e := r.VarInt()
				u, f := r.UUID()
				typ, g := r.VarInt()
				if e != nil || f != nil || g != nil || n <= 0 {
					t.Fatalf("invalid spawn header %x", p.Data)
				}
				if typ != kind {
					return false
				}
				id, uuid = n, u
				return true
			})
			var spawn, zero, sync, head protocol.Buffer
			spawn.VarInt(id)
			spawn.UUID(uuid)
			spawn.VarInt(kind)
			spawn.Double(.50006)
			spawn.Double(-60)
			spawn.Double(8.50009)
			// Zero LpVec3, pitch, yaw, head and data.
			spawn.Raw([]byte{0, 0, 0, 0, 0})
			if !bytes.Equal(old.Data, spawn.Bytes()) || uuid == ([16]byte{}) {
				t.Fatalf("fresh spawn %x, want %x", old.Data, spawn.Bytes())
			}
			zero.VarInt(id)
			zero.Raw([]byte{0, 0, 0, 0, 0, 0, 0})
			sync.VarInt(id)
			for _, d := range []float64{32.50006, -60, 8.50009, 0, 0, 0} {
				sync.Double(d)
			}
			sync.Float(90)
			sync.Float(30)
			sync.Bool(true)
			head.VarInt(id)
			head.Byte(64)
			ids := server.LatestVersion().IDs
			type receipt struct {
				packet int32
				data   []byte
			}
			// Both viewers already received the destination chunk. Only a
			// was in range of the original position at view distance three.
			peers := []*conformance.PlayClient{a, b}
			waiting := map[*conformance.PlayClient][]receipt{}
			observe := func(c *conformance.PlayClient) func(conformance.Packet) {
				return func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case ids.PlayRemoveEntity:
						n, err := r.VarInt()
						if err != nil || n < 0 || int(n) > r.Remaining() {
							t.Fatal("invalid remove count")
						}
						for range n {
							removed, e := r.VarInt()
							if e != nil || removed == id {
								t.Fatalf("%s unexpected removal %x", c.Username(), p.Data)
							}
						}
						if r.Remaining() != 0 {
							t.Fatal("trailing removal bytes")
						}
						return
					case ids.PlaySpawnEntity, ids.PlayEntityTeleportCB, ids.PlayMoveEntityPos,
						ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead,
						ids.PlaySetEntityMotion, 0x7d:
					default:
						return
					}
					got, e := r.VarInt()
					if e != nil {
						t.Fatalf("invalid entity packet %#x %x", p.ID, p.Data)
					}
					if got != id {
						return
					}
					q := waiting[c]
					if len(q) == 0 || p.ID != q[0].packet || !bytes.Equal(p.Data, q[0].data) {
						t.Fatalf("%s received %#x %x, pending %v", c.Username(), p.ID, p.Data, q)
					}
					waiting[c] = q[1:]
				}
			}
			await := func(c *conformance.PlayClient, label string) {
				t.Helper()
				see := observe(c)
				waitNoteUsePacket(t, ctx, c, label, func(p conformance.Packet) bool {
					see(p)
					return len(waiting[c]) == 0
				})
			}
			waiting[a] = []receipt{{ids.PlayMoveEntityPos, zero.Bytes()}}
			await(a, "initial tracker frame")
			for _, c := range peers {
				noteUseFence(t, ctx, c, "before-move", observe(c))
			}
			waiting[b] = []receipt{{ids.PlaySpawnEntity, spawn.Bytes()}}
			for _, c := range peers {
				waiting[c] = append(waiting[c], receipt{ids.PlayEntityTeleportCB, sync.Bytes()}, receipt{ids.PlayRotateHead, head.Bytes()})
			}
			if err := a.Command("tp @e[tag=tst,limit=1] 32.50006 -60 8.50009 90 30"); err != nil {
				t.Fatal(err)
			}
			for i, c := range peers {
				await(c, "absolute movement and head")
				tx := int32(81 + i)
				requestEntityDataBB(t, c, tx, id)
				tag := readEntityDataBB(t, ctx, c, tx, observe(c))
				pos := nbt.List{Elem: nbt.TagDouble, Items: []any{32.50006, float64(-60), 8.50009}}
				rot := nbt.List{Elem: nbt.TagFloat, Items: []any{float32(90), float32(30)}}
				if !reflect.DeepEqual(tag["UUID"], coldMotionUUIDNBT(uuid)) || !reflect.DeepEqual(tag["Pos"], pos) ||
					!reflect.DeepEqual(tag["Rotation"], rot) || tag["OnGround"] != int8(1) {
					t.Fatalf("%s pose %v %v %v uuid %v", c.Username(), tag["Pos"], tag["Rotation"], tag["OnGround"], tag["UUID"])
				}
			}
			for _, c := range peers {
				noteUseFence(t, ctx, c, "after-move", observe(c))
			}
			d.expectAge(start)
		})
	}
}
