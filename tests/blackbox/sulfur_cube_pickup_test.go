package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSulfurCubePickupParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 4; s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -50, .5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {1, 0}: true, {-1, 1}: true, {0, 1}: true, {1, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
			c.command("difficulty normal", "")

			// Start with griefing disabled. Zero in the last column means
			// the item should remain in the world, untouched, throughout.
			const audibleTNT, filledCube = 2, 6
			trials := []struct {
				extra, item string
				count       int
				dx, dy      float64
				take        int
			}{
				{`NoAI:1b`, "stone", 3, 0, 0, 2},
				{`NoAI:1b,Age:-21`, "stone", 2, 0, 0, 0},
				{`NoAI:1b,CanPickUpLoot:0b`, "tnt", 3, 0, 0, 2},
				{`NoAI:0b,pickup_timer:3`, "stone", 2, 0, 0, 3},
				{`NoAI:1b,pickup_timer:-1`, "stone", 2, 0, 0, 2},
				{`NoAI:1b,pickup_timer:1`, "stone", 1, 0, 0, 0},
				{`NoAI:1b,equipment:{body:{id:"minecraft:stone",count:1}}`, "tnt", 1, 0, 0, 0},
				{`NoAI:1b`, "stick", 2, 0, 0, 0},
				{`NoAI:1b`, "stone", 2, 1.37, 0, 2},
				{`NoAI:1b`, "stone", 2, 1.370001, 0, 0},
				{`NoAI:1b`, "stone", 2, 0, -0.249999, 2},
				{`NoAI:1b`, "stone", 2, 0, -0.25, 0},
				{`NoAI:1b`, "stone", 2, 0, 0.49, 2},
				{`NoAI:1b`, "stone", 2, 0, 0.490001, 0},
				{`NoAI:1b`, "stone", 1, 0, 0, 2},
				{`NoAI:1b,Size:1`, "stone", 2, 1.614999, 0, 2},
				{`NoAI:1b,Size:1`, "stone", 2, 1.615001, 0, 0},
				{`NoAI:1b,Age:-3`, "stone", 2, 0, 0, 4},
				{`NoAI:1b,Age:-3,AgeLocked:1b`, "stone", 2, 0, 0, 0},
				{`NoAI:1b`, "stone", 2, -1.370001, 0, 0},
			}
			type record struct {
				mob, item               int32
				took, removed, equipped []int
			}
			rec := make([]record, len(trials))
			ids := server.LatestVersion().IDs
			actor, _ := server.EntityTypeID("sulfur_cube")
			food, _ := server.EntityTypeID("item")
			start := c.age
			sounds := 0
			pos := func(i int) (float64, float64) { return float64(-16+8*(i%5)) + .5, float64(5+6*(i/5)) + .5 }
			c.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				tick := int(c.age - start)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok || add.eid <= 0 || tick != 0 {
						t.Fatalf("unexpected add at %d: %x", tick, p.Data)
					}
					for i, q := range trials {
						x, z := pos(i)
						if add.z != z {
							continue
						}
						if add.typ == actor && add.x == x && add.y == -50 && rec[i].mob == 0 {
							rec[i].mob = add.eid
							return
						}
						if add.typ == food && math.Abs(add.x-(x+q.dx)) < 1e-10 && math.Abs(add.y-(-50+q.dy)) < 1e-10 && rec[i].item == 0 {
							rec[i].item = add.eid
							return
						}
					}
					t.Fatalf("unexpected spawn %+v", add)
				case server.IDPlayTakeItem:
					item, a := r.VarInt()
					mob, b := r.VarInt()
					n, d := r.VarInt()
					if a != nil || b != nil || d != nil || r.Remaining() != 0 || n != 1 || item <= 0 || mob <= 0 {
						t.Fatalf("take packet %x", p.Data)
					}
					for i, e := range rec {
						if e.item == item && e.mob == mob {
							rec[i].took = append(e.took, tick)
							return
						}
					}
					t.Fatalf("unmatched take %x", p.Data)
				case server.IDPlaySetEquipment:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					for i, e := range rec {
						if e.mob != id {
							continue
						}
						var b protocol.Buffer
						b.VarInt(id)
						b.Byte(6)
						b.VarInt(1)
						if trials[i].item == "tnt" && i != filledCube {
							b.VarInt(774)
						} else {
							b.VarInt(1)
						}
						b.VarInt(0)
						b.VarInt(0)
						if !bytes.Equal(p.Data, b.Bytes()) {
							t.Fatalf("cube %d body %x, want %x", i, p.Data, b.Bytes())
						}
						rec[i].equipped = append(e.equipped, tick)
						return
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n <= 0 {
						t.Fatalf("removal %x", p.Data)
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						for i, e := range rec {
							if id == e.mob {
								t.Fatalf("cube %d disappeared at %d", i, tick)
							}
							if id == e.item {
								rec[i].removed = append(e.removed, tick)
							}
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("extra removal bytes")
					}
				case ids.PlaySound:
					holder, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if holder != 1932 {
						return
					}
					var b protocol.Buffer
					b.VarInt(1932)
					b.VarInt(6)
					b.Int(4)
					b.Int(-400)
					b.Int(44)
					b.Float(1)
					b.Float(1)
					if tick != 2 || len(p.Data) != len(b.Bytes())+8 || !bytes.HasPrefix(p.Data, b.Bytes()) {
						t.Fatalf("absorb at %d: %x", tick, p.Data)
					}
					sounds++
				}
			}
			for i, q := range trials {
				x, z := pos(i)
				silent := "Silent:1b,"
				if i == audibleTNT {
					silent = ""
				}
				c.command(fmt.Sprintf("summon sulfur_cube %.1f -50 %.1f {Tags:[\"sc%d\"],NoGravity:1b,%s%s}", x, z, i, silent, q.extra), "commands.summon.success")
				c.command(fmt.Sprintf("summon item %.6f %.6f %.1f {Tags:[\"food%d\"],NoGravity:1b,PickupDelay:0s,Item:{id:\"minecraft:%s\",count:%d}}", x+q.dx, -50+q.dy, z, i, q.item, q.count), "commands.summon.success")
			}
			read := func(tag string) map[string]any {
				t.Helper()
				args := c.command("data get entity @e[tag="+tag+",limit=1]", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("missing %s: %v", tag, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				m, _ := r.value().(map[string]any)
				if r.truncated || m == nil {
					t.Fatalf("bad %s value", tag)
				}
				return m
			}
			for step := 1; step <= 5; step++ {
				if step == 2 {
					c.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")
				}
				c.advance(1)
				for i, q := range trials {
					raw := read(fmt.Sprintf("sc%d", i))
					held := ""
					left := q.count
					if i == filledCube {
						held = "stone"
					}
					if q.take > 0 && step >= q.take {
						held = q.item
						left--
					}
					gear, _ := raw["equipment"].(map[string]any)
					body, _ := gear["body"].(map[string]any)
					ch, _ := raw["drop_chances"].(map[string]any)
					if held == "" {
						if body != nil || raw["CanPickUpLoot"] != float64(1) {
							t.Fatalf("%d at %d unexpected body %v", i, step, raw)
						}
					} else if body["id"] != "minecraft:"+held || body["count"] != float64(1) || raw["CanPickUpLoot"] != float64(0) {
						t.Fatalf("%d at %d body %v, want one %s", i, step, raw, held)
					}
					if left != q.count {
						if len(ch) != 1 || ch["body"] != float64(2) {
							t.Fatalf("%d at %d drop chances %v", i, step, ch)
						}
					} else if ch != nil {
						t.Fatalf("unexpected drop override on %d at %d: %v", i, step, ch)
					}
					if left > 0 && (step == 1 || step == 5 || q.take == step) {
						item, _ := read(fmt.Sprintf("food%d", i))["Item"].(map[string]any)
						if item["count"] != float64(left) || item["id"] != "minecraft:"+q.item {
							t.Fatalf("%d at %d item %v, want %d %s", i, step, item, left, q.item)
						}
					}
				}
			}
			if c.now() != start+5 || sounds != 1 {
				t.Fatalf("time %d, absorb sounds %d", c.age, sounds)
			}
			for i, q := range trials {
				e := rec[i]
				var take, eq, gone []int
				if i == filledCube {
					eq = []int{0, 1}
				}
				if q.take != 0 {
					take = []int{q.take}
					eq = []int{q.take + 1}
					if q.count == 1 {
						gone = take
					}
				}
				if e.mob <= 0 || e.item <= 0 || !slices.Equal(e.took, take) || !slices.Equal(e.equipped, eq) || !slices.Equal(e.removed, gone) {
					t.Fatalf("case %d got %+v, want take %v equipment %v removal %v", i, e, take, eq, gone)
				}
			}
		})
	}
}
