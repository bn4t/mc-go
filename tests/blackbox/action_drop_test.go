package blackbox

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerActionDropParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -59, 8.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true})
			move := server.LatestVersion().IDs.PlayMoveEntityPos
			c.extra = []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlayBlockChangedAck, move}
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("fill -16 -60 6 16 -60 14 minecraft:stone", "commands.fill.success")
			query := func(target string) any {
				t.Helper()
				args := c.command("data get entity "+target, "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("query %q returned %v", target, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				v := r.value()
				if r.truncated {
					t.Fatalf("truncated data for %s", target)
				}
				return v
			}
			player := server.OfflineUUID("Pickup")
			uuid := []any{"I;"}
			for i := 0; i < len(player); i += 4 {
				uuid = append(uuid, float64(int32(binary.BigEndian.Uint32(player[i:]))))
			}
			itemType, _ := server.EntityTypeID("item")
			// Exercise both whole-stack (3) and single (4) drops, including
			// the vertical throw where there is no horizontal aim component.
			for i, q := range []struct {
				yaw, pitch float32
				status     int32
			}{{0, 0, 4}, {90, 0, 3}, {-90, -60, 4}, {180, 45, 3}, {-31.5, 90, 4}} {
				x := -12.5 + float64(i)*6
				c.command(fmt.Sprintf("tp @s %.1f -59 8.5 %g %g", x, q.yaw, q.pitch), "commands.teleport.success.location.single")
				if err := peer.Move(x, -59, 8.5, q.yaw, q.pitch, true); err != nil {
					t.Fatal(err)
				}
				count := int32(4 + i)
				dropped := int32(1)
				if q.status == 3 {
					dropped = count
				}
				var installed, sent bool
				var spawn fwSpawn
				var frames int
				var positioned bool
				c.observe = func(p conformance.Packet) {
					if held, _, ok := openBookHeldSlot(t, p, 0); ok {
						if sent {
							t.Fatalf("unexpected slot repair after %v: %+v", q, held)
						}
						installed = held.ID == 1 && held.Count == count
					}
					if !sent {
						return
					}
					switch p.ID {
					case server.IDPlayBlockChangedAck:
						t.Fatalf("unexpected block ack for %v: %x", q, p.Data)
					case server.IDPlaySpawnEntity:
						a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
						if !ok {
							t.Fatalf("bad spawn %x", p.Data)
						}
						if a.typ == itemType {
							if a.eid <= 0 || spawn.eid != 0 {
								t.Fatalf("bad drop %v after %v", a, spawn)
							}
							spawn = a
						}
					case move:
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if spawn.eid == 0 || id != spawn.eid || positioned {
							return
						}
						dx, a := r.Short()
						dy, b := r.Short()
						dz, d := r.Short()
						ground, g := r.Byte()
						if a != nil || b != nil || d != nil || g != nil || dx != 0 || dy != 0 || dz != 0 || ground != 0 || r.Remaining() != 0 || frames != 1 {
							t.Fatalf("first frozen position %x followed %d metadata packets for %v", p.Data, frames, q)
						}
						positioned = true
					case server.IDPlayEntityMetadata:
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if spawn.eid != 0 && id == spawn.eid {
							index, a := r.Byte()
							kind, b := r.VarInt()
							stack, d := readSlotBB(r)
							end, e := r.Byte()
							if a != nil || b != nil || d != nil || e != nil || index != 8 || kind != 7 || stack != (server.ItemStack{ID: 1, Count: dropped}) || end != 255 || r.Remaining() != 0 {
								t.Fatalf("bad item metadata %x", p.Data)
							}
							frames++
							if frames == 2 && !positioned {
								t.Fatalf("second stack metadata preceded the first position for %v", q)
							}
						}
					}
				}
				c.command(fmt.Sprintf("item replace entity @s weapon.mainhand with minecraft:stone %d", count), "commands.item.entity.set.success.single")
				deadline := time.Now().Add(12 * time.Second)
				for !installed {
					if time.Now().After(deadline) {
						t.Fatalf("missing hotbar receipt for %d stone", count)
					}
					c.now()
				}
				var b protocol.Buffer
				b.VarInt(q.status)
				b.Position(0, 0, 0)
				b.Byte(1)
				b.VarInt(int32(50 + i))
				sent = true
				if err := peer.SendPacket(server.IDPlayPlayerActionSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
				deadline = time.Now().Add(12 * time.Second)
				for spawn.eid == 0 || frames < 2 || !positioned {
					if time.Now().After(deadline) {
						t.Fatalf("missing item or first tracker update for %v: spawn %d position %t metadata %d", q, spawn.eid, positioned, frames)
					}
					c.now()
				}
				if spawn.x != x || spawn.y != -59+float64(float32(1.62))-float64(float32(.3)) || spawn.z != 8.5 || spawn.data != 0 {
					t.Fatalf("bad release for %v: %+v", q, spawn)
				}
				// The random horizontal offset is radial. Allow the LpVec3
				// quantization and the server's discrete sine table on each axis.
				yaw, pitch := float64(q.yaw)*math.Pi/180, float64(q.pitch)*math.Pi/180
				horizontal := .3 * math.Cos(pitch)
				drift := math.Hypot(spawn.vx+horizontal*math.Sin(yaw), spawn.vz-horizontal*math.Cos(yaw))
				vertical := math.Abs(spawn.vy + .3*math.Sin(pitch) - .1)
				if !(drift <= .0202 && vertical <= .1002) {
					t.Fatalf("velocity outside %v envelope: %+v", q, spawn)
				}
				m, _ := query("@e[type=item,sort=nearest,limit=1]").(map[string]any)
				stack, _ := m["Item"].(map[string]any)
				owner, _ := m["Thrower"].([]any)
				if stack["id"] != "minecraft:stone" || stack["count"] != float64(dropped) || m["PickupDelay"] != float64(40) || m["Age"] != float64(0) || m["Owner"] != nil || !slices.Equal(owner, uuid) {
					t.Fatalf("bad ground stack %v delay %v age %v thrower %v", stack, m["PickupDelay"], m["Age"], owner)
				}
				inventory, ok := query("@s Inventory").([]any)
				wantSlots := 0
				if dropped < count {
					wantSlots = 1
				}
				if !ok || len(inventory) != wantSlots {
					t.Fatalf("bad remainder %v after %v", inventory, q)
				}
				if len(inventory) == 1 {
					slot, _ := inventory[0].(map[string]any)
					if slot["Slot"] != float64(0) || slot["count"] != float64(count-dropped) || slot["id"] != "minecraft:stone" {
						t.Fatalf("inventory after %v: %v", q, inventory)
					}
				}
				c.advance(2)
				if c.now() != c.age || frames != 2 {
					t.Fatalf("expected two metadata updates for %v, got %d", q, frames)
				}
				c.observe = nil
			}
		})
	}
}
