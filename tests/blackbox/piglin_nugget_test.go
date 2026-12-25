package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// All ground stacks have four items. Storage has eight slots. A
// negative count below denotes a full slot of stone as a control.
type nuggetCaseBB struct {
	before, after []int
	main, off     string
	baby, ingot   bool
	scale         float64
	take, loose   int32
	equip         string
}

func nuggetStackBB(name string, n int) map[string]any {
	return map[string]any{"id": "minecraft:" + name, "count": float64(n)}
}

func nuggetContentsBB(counts []int) (string, []any) {
	var tags []string
	var stacks []any
	for _, n := range counts {
		name := "gold_nugget"
		if n < 0 {
			name, n = "stone", -n
		}
		tags = append(tags, fmt.Sprintf(`{id:"minecraft:%s",count:%d}`, name, n))
		stacks = append(stacks, nuggetStackBB(name, n))
	}
	return strings.Join(tags, ","), stacks
}

func nuggetPosBB(i int) (float64, float64) { return float64(-12+i%4*8) + .5, float64(6+i/4*7) + .5 }

func nuggetDataBB(c *combatClock, selector string) map[string]any {
	c.t.Helper()
	args := c.command("data get entity "+selector, "commands.data.entity.query")
	if len(args) != 2 {
		c.t.Fatalf("missing entity %s", selector)
	}
	r := snbtReader{s: mobKBComponentTextBB(args[1])}
	m, ok := r.value().(map[string]any)
	if r.truncated || !ok {
		c.t.Fatalf("bad entity %s %v", selector, args)
	}
	return m
}

func (q nuggetCaseBB) check(c *combatClock, i int, after bool) any {
	c.t.Helper()
	row := nuggetDataBB(c, fmt.Sprintf("@e[tag=collector%d,limit=1]", i))
	persistent := float64(0)
	if after && q.equip == "mainhand" {
		persistent = 1
	}
	if row["PersistenceRequired"] != persistent || row["UUID"] == nil {
		c.t.Fatalf("piglin %d after %t persistence %v want %v, id %v", i, after, row["PersistenceRequired"], persistent, row["UUID"])
	}
	counts := q.before
	main, off := q.main, q.off
	n := 1
	var chance any
	if after {
		counts = q.after
		if q.equip != "" {
			chance = map[string]any{q.equip: float64(2)}
			if q.equip == "mainhand" {
				main, n = "gold_nugget", 4
			} else {
				off = "gold_ingot"
			}
		}
	}
	_, expected := nuggetContentsBB(counts)
	inv, ok := row["Inventory"].([]any)
	if !ok || len(inv) != len(expected) || len(inv) > 0 && !reflect.DeepEqual(inv, expected) {
		c.t.Fatalf("piglin %d after %t inventory %v want %v", i, after, inv, expected)
	}
	gear, _ := row["equipment"].(map[string]any)
	slots := map[string]any{}
	if main != "" {
		slots["mainhand"] = nuggetStackBB(main, n)
	}
	if off != "" {
		slots["offhand"] = nuggetStackBB(off, 1)
	}
	if len(gear) != len(slots) || len(gear) > 0 && !reflect.DeepEqual(gear, slots) || !reflect.DeepEqual(row["drop_chances"], chance) {
		c.t.Fatalf("piglin %d after %t gear %v chance %v want %v/%v", i, after, gear, row["drop_chances"], slots, chance)
	}
	return row["UUID"]
}

type nuggetTraceBB struct {
	mob, item, drop int32
	events          string
}

func TestPiglinNuggetPickupParity(t *testing.T) {
	full := []int{-64, -64, -64, -64, -64, -64, -64, -64}
	one := []int{63, -64, -64, -64, -64, -64, -64, -64}
	filled := []int{64, -64, -64, -64, -64, -64, -64, -64}
	const sword = "golden_sword"
	cases := []nuggetCaseBB{
		{take: 4, equip: "mainhand"},
		{main: sword, take: 4, after: []int{4}},
		{main: sword, before: full, after: full},
		{before: full, after: full},
		{main: sword, before: one, after: filled, take: 4, loose: 3},
		{before: one, after: one, take: 4, equip: "mainhand"},
		{main: sword, before: []int{63}, after: []int{64, 3}, take: 4},
		{main: sword, before: []int{64}, after: []int{64, 4}, scale: 1.5, take: 4},
		{main: "stone", take: 4, after: []int{4}},
		{main: sword, off: "gold_ingot", take: 4, after: []int{4}},
		{off: "gold_ingot", take: 4, equip: "mainhand"},
		{main: "gold_ingot", off: "stone", take: 4, after: []int{4}},
		{main: sword, baby: true, scale: 1.5, take: 4, after: []int{4}},
		{baby: true, take: 4, equip: "mainhand"},
		{ingot: true, main: sword, before: full, after: full, take: 1, equip: "offhand"},
		{ingot: true, main: sword, off: "gold_ingot"},
	}
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Pickup")}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{-1, 1}, [2]int32{0, 1})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.command("scoreboard objectives add NuggetClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			start := c.age
			trace := make([]nuggetTraceBB, len(cases))
			byID := map[int32]int{}
			item, _ := server.EntityTypeID("item")
			piglin, _ := server.EntityTypeID("piglin")
			nugget, _ := world.ItemID("gold_nugget")
			ingot, _ := world.ItemID("gold_ingot")
			c.observe = func(p conformance.Packet) {
				age := c.age - start
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok || a.eid <= 0 {
						t.Fatalf("bad spawn %x", p.Data)
					}
					if _, ok := byID[a.eid]; ok {
						t.Fatalf("duplicate entity %d", a.eid)
					}
					for i, q := range cases {
						x, z := nuggetPosBB(i)
						if a.x != x || a.z != z {
							continue
						}
						v := &trace[i]
						byID[a.eid] = i
						switch {
						case age == 0 && a.typ == item && a.y == -50 && v.item == 0:
							v.item = a.eid
						case age == 0 && a.typ == piglin && a.y == -50 && v.mob == 0:
							v.mob = a.eid
						case age == 4 && a.typ == item && v.events == "TR" && q.equip == "" && v.drop == 0:
							v.drop = a.eid
							v.events += "A"
							if a.y != q.dropY() || a.vx != 0 || a.vz != 0 || a.vy != 0.3000061038881767 || a.data != 0 {
								t.Fatalf("remainder %d y %.17g velocity %.17g %.17g %.17g data %d", i, a.y, a.vx, a.vy, a.vz, a.data)
							}
						default:
							t.Fatalf("case %d unexpected spawn at %d %+v after %v", i, age, a, *v)
						}
						return
					}
					t.Fatalf("unmatched spawn %+v", a)
				case server.IDPlayTakeItem:
					id, a := r.VarInt()
					mob, b := r.VarInt()
					n, d := r.VarInt()
					i, ok := byID[id]
					if a != nil || b != nil || d != nil || r.Remaining() != 0 || !ok || id != trace[i].item || mob != trace[i].mob || age != 4 || n != cases[i].take || n <= 0 {
						t.Fatalf("take at %d %x", age, p.Data)
					}
					trace[i].events += "T"
				case server.IDPlayRemoveEntity:
					n, a := r.VarInt()
					id, b := r.VarInt()
					i, ok := byID[id]
					if a != nil || b != nil || n != 1 || r.Remaining() != 0 || !ok {
						t.Fatalf("removal at %d %x", age, p.Data)
					}
					v := &trace[i]
					switch {
					case id == v.item && age == 4:
						v.events += "R"
					case id == v.drop && age == 5:
						v.events += "D"
					default:
						t.Fatalf("removed id %d age %d case %d %v", id, age, i, *v)
					}
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					i, ok := byID[id]
					if !ok || age < 4 || id == trace[i].mob {
						return
					}
					v := &trace[i]
					idx, a := r.Byte()
					kind, b := r.VarInt()
					stack, err := readSlotBB(r)
					end, d := r.Byte()
					if a != nil || b != nil || idx != 8 || kind != 7 || id != v.drop || age != 4 || err != nil || d != nil || end != 0xff || r.Remaining() != 0 || stack != (server.ItemStack{ID: nugget, Count: cases[i].loose}) {
						t.Fatalf("case %d stack at %d %x", i, age, p.Data)
					}
					v.events += "M"
				case server.IDPlaySetEquipment:
					if age < 4 {
						return
					}
					id, a := r.VarInt()
					slot, b := r.Byte()
					held, d := readSlotBB(r)
					i, ok := byID[id]
					if a != nil || b != nil || d != nil || r.Remaining() != 0 || !ok || id != trace[i].mob || age != 5 {
						t.Fatalf("gear at %d %x", age, p.Data)
					}
					want := server.ItemStack{ID: nugget, Count: 4}
					wireSlot := byte(0)
					if cases[i].equip == "offhand" {
						want = server.ItemStack{ID: ingot, Count: 1}
						wireSlot = 1
					}
					if slot != wireSlot || held != want {
						t.Fatalf("case %d slot %d stack %v", i, slot, held)
					}
					trace[i].events += "E"
				}
			}
			gear := func(name string) string {
				if name == "" {
					return "{}"
				}
				return fmt.Sprintf(`{id:"minecraft:%s",count:1}`, name)
			}
			kind := func(i int) string {
				if cases[i].ingot {
					return "gold_ingot"
				}
				return "gold_nugget"
			}
			for i, q := range cases {
				x, z := nuggetPosBB(i)
				inv, _ := nuggetContentsBB(q.before)
				c.command(fmt.Sprintf(`summon piglin %.1f -50 %.1f {Tags:["collector%d"],NoAI:1b,NoGravity:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b,IsBaby:%t,Inventory:[%s],equipment:{mainhand:%s,offhand:%s}}`, x, z, i, q.baby, inv, gear(q.main), gear(q.off)), "commands.summon.success")
				if q.scale > 0 {
					c.command(fmt.Sprintf("attribute @e[tag=collector%d,limit=1] minecraft:scale base set %.1f", i, q.scale), "commands.attribute.base_value.set.success")
				}
				c.command(fmt.Sprintf(`summon item %.1f -50 %.1f {Tags:["feed%d"],NoGravity:1b,PickupDelay:0s,Item:{id:"minecraft:%s",count:4}}`, x, z, i, kind(i)), "commands.summon.success")
			}
			c.advance(3)
			c.waitPlayerFrames("NuggetClock", 3)
			checkSource := func(i, n int) {
				t.Helper()
				row := nuggetDataBB(c, fmt.Sprintf("@e[tag=feed%d,limit=1]", i))
				if !reflect.DeepEqual(row["Item"], nuggetStackBB(kind(i), n)) || row["PickupDelay"] != float64(0) {
					t.Fatalf("case %d age %d ground %v delay %v", i, c.age-start, row["Item"], row["PickupDelay"])
				}
			}
			for i, q := range cases {
				if trace[i].mob <= 0 || trace[i].item <= 0 {
					t.Fatalf("case %d missing pairing %v", i, trace[i])
				}
				q.check(c, i, false)
				checkSource(i, 4)
			}
			c.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")
			c.advance(1)
			c.waitPlayerFrames("NuggetClock", 3)
			for i, q := range cases {
				uuid := q.check(c, i, true)
				if q.take < 4 {
					checkSource(i, 4-int(q.take))
				}
				if q.take == 4 && q.equip == "" {
					x, z := nuggetPosBB(i)
					row := nuggetDataBB(c, fmt.Sprintf("@e[type=item,x=%.1f,y=-50,z=%.1f,distance=..3,sort=nearest,limit=1]", x, z))
					var stack any
					if q.loose > 0 {
						stack = nuggetStackBB("gold_nugget", int(q.loose))
					}
					if !reflect.DeepEqual(row["Thrower"], uuid) || row["Owner"] != nil || !reflect.DeepEqual(row["Item"], stack) || row["PickupDelay"] != float64(10) || row["Age"] != float64(0) || row["Health"] != float64(5) ||
						!reflect.DeepEqual(row["Pos"], []any{x, q.dropY(), z}) || !reflect.DeepEqual(row["Motion"], []any{float64(0), float64(float32(.3)), float64(0)}) {
						t.Fatalf("case %d remainder %+v", i, row)
					}
				}
			}
			c.advance(1)
			c.waitPlayerFrames("NuggetClock", 3)
			for i, q := range cases {
				want := ""
				switch {
				case q.take == 1:
					want = "TE"
				case q.take == 4 && q.equip != "":
					want = "TRE"
				case q.loose > 0:
					want = "TRAMM"
				case q.take == 4:
					want = "TRAD"
				}
				if trace[i].events != want {
					t.Fatalf("case %d events %q want %q", i, trace[i].events, want)
				}
			}
		})
	}
}

// Scaling in mid-air also moves the feet. These are the measured
// spawn coordinates after the scale callback and three admitted steps.
func (q nuggetCaseBB) dropY() float64 {
	if q.baby {
		if q.scale == 1.5 {
			return -49.375000059604645
		}
		return -49.520000040531158
	}
	if q.scale == 1.5 {
		return -48.102500140666962
	}
	return -48.510000050067902
}
