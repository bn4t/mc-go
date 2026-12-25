package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A real DROP_ITEM binds a thrower. A summoned stack does not.
// Keep the full advancement comparison, including the opening definitions,
// while recording the item, collector and delay at known world steps.
func TestThrownItemPickupParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 4 })
	defer tg.cleanup()
	var flushes []*advFlush
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
			flushes = append(flushes, f)
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer, extra: []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySyncPos, server.IDPlayUpdateAdvance, server.IDPlayBlockChangedAck}}
			cube, _ := server.EntityTypeID("sulfur_cube")
			piglin, _ := server.EntityTypeID("piglin")
			item, _ := server.EntityTypeID("item")
			collectors := map[int32]int32{}
			var held server.ItemStack
			var drop fwSpawn
			var expectedMob int32
			var start int64
			var takes, removals []int64
			var synced bool
			c.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok || a.eid <= 0 {
						t.Fatalf("bad spawn %x", p.Data)
					}
					switch a.typ {
					case cube, piglin:
						collectors[a.typ] = a.eid
					case item:
						if drop.eid != 0 {
							t.Fatalf("duplicate item spawn %d and %d", drop.eid, a.eid)
						}
						drop = a
					}
				case server.IDPlayTakeItem:
					id, a := r.VarInt()
					mob, b := r.VarInt()
					n, d := r.VarInt()
					if a != nil || b != nil || d != nil || id <= 0 || id != drop.eid || mob <= 0 || mob != expectedMob || n != 1 || r.Remaining() != 0 {
						t.Fatalf("unexpected collect %x", p.Data)
					}
					takes = append(takes, c.age-start)
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 1 {
						t.Fatalf("bad removal %x", p.Data)
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == drop.eid {
							removals = append(removals, c.age-start)
						}
					}
					if r.Remaining() != 0 {
						t.Fatalf("trailing removal %x", p.Data)
					}
				case server.IDPlayUpdateAdvance:
					decodeUpdateAdv(t, p.Data, f)
				case server.IDPlaySetPlayerInventory, server.IDPlayContainerSlot:
					if v, _, ok := openBookHeldSlot(t, p, 0); ok {
						held = v
					}
				case server.IDPlaySyncPos:
					synced = true
				case server.IDPlaySystemChatCB:
					// Clock polling frequency depends on the tick rate.
					if k := chatKey(p.Data); k != "commands.time.query.gametime" {
						f.chats = append(f.chats, k)
					}
				}
			}
			for _, p := range peer.InitialPackets() {
				if p.ID == server.IDPlayUpdateAdvance {
					c.observe(p)
				}
			}
			c.freeze()
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")
			// Preserve the two one-block-wide pens and the original facing directions.
			c.command("advancement grant @s only minecraft:adventure/kill_a_mob", "commands.advancement.grant.one.to.one.success")
			c.command("fill 8 -60 6 8 -60 14 minecraft:stone", "commands.fill.success")
			c.command("summon minecraft:sulfur_cube 8.5 -59 10.0 {NoAI:1b}", "commands.summon.success")
			c.command("summon minecraft:piglin 8.5 -59 13.5 {NoAI:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b}", "commands.summon.success")
			c.command("fill 7 -59 8 7 -56 11 minecraft:stone", "commands.fill.success")
			c.command("fill 9 -59 8 9 -56 11 minecraft:stone", "commands.fill.success")
			c.command("fill 7 -59 11 9 -56 11 minecraft:stone", "commands.fill.success")
			c.command("fill 7 -59 12 7 -56 15 minecraft:stone", "commands.fill.success")
			c.command("fill 9 -59 12 9 -56 15 minecraft:stone", "commands.fill.success")
			c.command("fill 7 -59 12 9 -56 12 minecraft:stone", "commands.fill.success")
			wait := func(what string, done func() bool) {
				t.Helper()
				until := time.Now().Add(10 * time.Second)
				for !done() {
					if time.Now().After(until) {
						t.Fatalf("missing %s, held=%d/%d, drop=%d", what, held.ID, held.Count, drop.eid)
					}
					if got := c.now(); got != c.age {
						t.Fatalf("frozen age %d became %d", c.age, got)
					}
				}
			}
			tp := func(z float64, yaw float32) {
				t.Helper()
				synced = false
				c.command(fmt.Sprintf("tp @s 8.5 -59 %.1f %.0f 0", z, yaw), "commands.teleport.success.location.single")
				wait("absolute teleport", func() bool { return synced })
				if err := peer.Move(8.5, -59, z, yaw, 0, true); err != nil {
					t.Fatal(err)
				}
				c.now()
			}
			tp(8, 0)
			for i, q := range []struct {
				id             string
				typ            int32
				z, exit        float64
				yaw            float32
				adv, criterion string
			}{
				{"tnt", cube, 9.5, 0, 0, "minecraft:husbandry/uh_oh", "pick_up_dropped_tnt"},
				{"gold_ingot", piglin, 15.5, 20, 180, "minecraft:nether/distract_piglin", "distract_piglin"},
			} {
				tp(q.z, q.yaw)
				itemID, _ := world.ItemID(q.id)
				c.command("item replace entity @s weapon.mainhand with minecraft:"+q.id, "commands.item.entity.set.success.single")
				wait("installed "+q.id, func() bool { return held.ID == itemID && held.Count == 1 })
				expectedMob = collectors[q.typ]
				if expectedMob <= 0 {
					t.Fatalf("missing collector for %s", q.id)
				}
				drop = fwSpawn{}
				start = c.age
				takes, removals = nil, nil
				var b protocol.Buffer
				b.VarInt(4)
				b.Position(0, 0, 0)
				b.Byte(0)
				b.VarInt(int32(31 + i))
				if err := peer.SendPacket(server.IDPlayPlayerActionSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
				// DROP_ITEM can be applied on a later player frame even with
				// the world frozen. Do not move this player out of the pen early.
				wait("thrown "+q.id, func() bool { return drop.eid > 0 })
				wantY := -59 + float64(float32(1.62)) - float64(float32(.3))
				if drop.x != 8.5 || drop.y != wantY || drop.z != q.z || math.Hypot(drop.vx, drop.vz-(1-float64(i)*2)*.3) > .0202 || drop.vy < -.0002 || drop.vy > .2002 {
					t.Fatalf("%s release position %v velocity %v", q.id, [...]float64{drop.x, drop.y, drop.z}, [...]float64{drop.vx, drop.vy, drop.vz})
				}
				check := func(age int64) {
					t.Helper()
					args := c.command("data get entity @e[type=item,limit=1]", "commands.data.entity.query")
					if len(args) != 2 {
						t.Fatal("missing item data")
					}
					r := snbtReader{s: mobKBComponentTextBB(args[1])}
					m, _ := r.value().(map[string]any)
					stack, _ := m["Item"].(map[string]any)
					if r.truncated || m["PickupDelay"] != float64(40-age) || m["Age"] != float64(age) || stack["id"] != "minecraft:"+q.id || stack["count"] != float64(1) {
						t.Fatalf("%s at %d: %v", q.id, age, m)
					}
					if len(takes)+len(removals) > 0 || f.prog[q.adv][q.criterion] {
						t.Fatalf("early pickup of %s at age %d", q.id, age)
					}
				}
				check(0)
				tp(q.exit, 0)
				c.advance(39)
				check(39)
				c.advance(1)
				check(40)
				c.advance(1)
				wait("collect and removal for "+q.id, func() bool { return len(takes) > 0 && len(removals) > 0 })
				c.advance(2)
				wait("advancement "+q.criterion, func() bool { return f.prog[q.adv][q.criterion] })
				if !slices.Equal(takes, []int64{41}) || !slices.Equal(removals, takes) {
					t.Fatalf("%s take %v removal %v", q.id, takes, removals)
				}
				t.Logf("%s entity %d collected by %d on tick %d, criterion %s", q.id, drop.eid, expectedMob, takes[0], q.criterion)
			}
		})
	}
	if len(flushes) == 2 {
		if diffs := diffAdvFlush(flushes[0], flushes[1]); len(diffs) > 0 {
			t.Fatalf("thrown_item_picked_up_by_entity parity: %d diffs\n%s", len(diffs), joinLines(diffs))
		}
	}
}
