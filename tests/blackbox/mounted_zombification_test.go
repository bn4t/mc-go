package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/protocol"
)

func seatRemove(id int32) string {
	var b protocol.Buffer
	b.VarInt(1)
	b.VarInt(id)
	return fmt.Sprintf("remove %x", b.Bytes())
}

func TestMountedZombificationParity(t *testing.T) {
	pairedLivingSeats(t, func(t *testing.T, c *combatClock, tr *livingSeatTrace) {
		c.command("difficulty normal", "")
		riders := []struct {
			source, target string
			x, y           float64
		}{
			{"piglin", "zombified_piglin", -7.5, -49.83125001192093},
			{"piglin_brute", "zombified_piglin", .5, -49.83125001192093},
			{"hoglin", "zoglin", 8.5, -49.13125002384186},
		}
		for i, p := range riders {
			c.command(fmt.Sprintf(`summon pig %.1f -50 12.5 {Tags:["mount%d"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,Passengers:[{id:"minecraft:%s",Tags:["old%d"],TimeInOverworld:299,PersistenceRequired:1b,equipment:{mainhand:{id:"minecraft:stone",count:1}}}]}`, p.x, i, p.source, i), "commands.summon.success")
		}
		ids := tr.waitFor(6, 3)
		var start, loose, before []string
		for i, p := range riders {
			mount, rider := ids[2*i], ids[2*i+1]
			list := seatList(mount, rider)
			start = append(start, "|", seatAdd("pig", p.x, -50, 12.5), list, "|", "|", seatAdd(p.source, p.x, -50, 12.5), seatStone(rider), list, "|")
			loose = append(loose, list)
			before = append(before, seatStone(rider))
		}
		tr.check(start, loose)
		check := func(tick int) {
			t.Helper()
			for i, p := range riders {
				passengers, _ := seatData(c, fmt.Sprintf("mount%d", i))["Passengers"].([]any)
				if len(passengers) != 1 {
					t.Fatalf("mount %d tick %d passengers %v", i, tick, passengers)
				}
				sub, _ := passengers[0].(map[string]any)
				tags, _ := sub["Tags"].([]any)
				gear, _ := sub["equipment"].(map[string]any)
				main, _ := gear["mainhand"].(map[string]any)
				kind, y := p.source, p.y
				if tick == 0 {
					y = -50
				}
				if tick >= 2 {
					kind = p.target
				}
				if sub["id"] != "minecraft:"+kind || !slices.Equal(tags, []any{fmt.Sprintf("old%d", i)}) || main["id"] != "minecraft:stone" || main["count"] != float64(1) {
					t.Fatalf("mount %d tick %d got %v tags %v equipment %v", i, tick, sub["id"], tags, gear)
				}
				checkSeatCoordinates(t, sub, p.x, y, 12.5)
				effects, _ := sub["active_effects"].([]any)
				if tick < 2 {
					if sub["TimeInOverworld"] != float64(299+tick) || len(effects) != 0 {
						t.Fatalf("tick %d %s time %v effects %v", tick, kind, sub["TimeInOverworld"], effects)
					}
					continue
				}
				if sub["TimeInOverworld"] != nil || len(effects) != 1 {
					t.Fatalf("tick %d %s counter %v effects %v", tick, kind, sub["TimeInOverworld"], effects)
				}
				effect, _ := effects[0].(map[string]any)
				if effect["id"] != "minecraft:nausea" || effect["duration"] != float64(202-tick) || effect["show_icon"] != float64(1) {
					t.Fatalf("%s effect %v on tick %d", kind, effect, tick)
				}
			}
		}
		check(0)
		c.advance(1)
		check(1)
		tr.check(before, nil)
		c.advance(1)
		ids = tr.waitFor(9, 3)
		check(2)
		var changes, lists, after []string
		for i, p := range riders {
			mount, old, fresh := ids[2*i], ids[2*i+1], ids[6+i]
			list := seatList(mount, fresh)
			changes = append(changes, "|", seatAdd(p.target, p.x, p.y, 12.5), seatStone(fresh), list, "|", seatRemove(old))
			lists = append(lists, list)
			after = append(after, seatStone(fresh))
		}
		tr.check(changes, lists)
		c.advance(1)
		check(3)
		tr.check(after, nil)
	})
}

func TestRiderConversionCapacityParity(t *testing.T) {
	pairedLivingSeats(t, func(t *testing.T, c *combatClock, tr *livingSeatTrace) {
		// Forced passenger trees can exceed normal boarding capacity. A
		// replacement must release its old ID and try for an available seat.
		for i, ps := range []string{
			`{id:"minecraft:piglin",TimeInOverworld:300,Tags:["first"]},{id:"minecraft:sheep",NoAI:1b,Tags:["next"]}`,
			`{id:"minecraft:cow",NoAI:1b,Tags:["before"]},{id:"minecraft:hoglin",TimeInOverworld:300,Tags:["carrier"],Passengers:[{id:"minecraft:chicken",NoAI:1b,Tags:["onback"]}]},{id:"minecraft:sheep",NoAI:1b,Tags:["last"]}`,
			`{id:"minecraft:piglin_brute",TimeInOverworld:300,Tags:["alpha"]},{id:"minecraft:piglin",TimeInOverworld:300,Tags:["beta"]}`,
		} {
			c.command(fmt.Sprintf("summon pig %.1f -50 8.5 {NoAI:1b,NoGravity:1b,Tags:[\"q%d\"],Passengers:[%s]}", float64(1+5*i)+.5, i, ps), "commands.summon.success")
		}

		ids := tr.waitFor(11, 4)
		// Each initial list occurs once on the tracker and once per
		// participant's pairing. The other seat test pins exact bundle order.
		first := seatList(ids[0], ids[1], ids[2])
		second := seatList(ids[3], ids[4], ids[5], ids[7])
		nested := seatList(ids[5], ids[6])
		last := seatList(ids[8], ids[9], ids[10])
		var start []string
		add := func(kind string, x float64, lists ...string) {
			start = append(start, "|", seatAdd(kind, x, -50, 8.5))
			start = append(start, lists...)
			start = append(start, "|")
		}
		add("pig", 1.5, first)
		add("piglin", 1.5, first)
		add("sheep", 1.5, first)
		add("pig", 6.5, second)
		add("cow", 6.5, second)
		add("hoglin", 6.5, nested, second)
		add("chicken", 6.5, nested)
		add("sheep", 6.5, second)
		add("pig", 11.5, last)
		add("piglin_brute", 11.5, last)
		add("piglin", 11.5, last)
		tr.check(start, []string{first, second, nested, last})
		c.advance(1)
		ids = tr.waitFor(15, 4)
		back := seatList(ids[12], ids[6])
		only := seatList(ids[8], ids[14])
		tr.check([]string{
			"|", seatAdd("zombified_piglin", 1.5, -50, 8.5), "|", seatRemove(ids[1]),
			"|", seatAdd("zoglin", 6.5, -50, 8.5), back, "|", seatRemove(ids[5]),
			"|", seatAdd("zombified_piglin", 11.5, -50, 8.5), "|", seatRemove(ids[9]),
			"|", seatAdd("zombified_piglin", 11.5, -50, 8.5), only, "|", seatRemove(ids[10]),
		}, []string{seatList(ids[0], ids[2]), seatList(ids[3], ids[4], ids[7]), back, only})
		check := func(tag string, expected ...string) {
			t.Helper()
			seats, _ := seatData(c, tag)["Passengers"].([]any)
			var got []string
			for _, p := range seats {
				m, _ := p.(map[string]any)
				got = append(got, fmt.Sprint(m["Tags"]))
			}
			if !slices.Equal(got, expected) {
				t.Fatalf("%s passenger order %v, want %v", tag, got, expected)
			}
		}
		for tick := 1; tick <= 2; tick++ {
			if tick == 2 {
				c.advance(1)
			}
			check("q0", "[next]")
			check("q1", "[before]", "[last]")
			check("carrier", "[onback]")
			check("q2", "[beta]")
			checkSeatCoordinates(t, seatData(c, "beta"), 11.5, []float64{-50, -49.83125001192093}[tick-1], 8.5)
			checkSeatCoordinates(t, seatData(c, "onback"), 6.5, []float64{-48.60000002384186, -48.50625002384186}[tick-1], 8.5)
			tr.check(nil, nil)
		}
	})
}

func TestConvertedVehicleSeatsParity(t *testing.T) {
	pairedLivingSeats(t, func(t *testing.T, c *combatClock, tr *livingSeatTrace) {
		// Reverse the rider types on the second vehicle to distinguish seat
		// priority from species. All passengers have disabled AI.
		cases := []struct {
			source, target, first, second         string
			x, firstY, secondY, transferY, finalY float64
		}{
			{"piglin", "zombified_piglin", "chicken", "piglin", 1.5, -47.987499952316284, -48.687499940395355, -48.049999952316284, -48},
			{"piglin_brute", "zombified_piglin", "piglin", "chicken", 6.5, -48.687499940395355, -47.987499952316284, -48.049999952316284, -48.69999998807907},
			{"hoglin", "zoglin", "piglin", "chicken", 11.5, -49.20625001192093, -48.50625002384186, -48.60000002384186, -49.20625001192093},
		}
		for i, p := range cases {
			c.command(fmt.Sprintf(`summon %s %.1f -50 8.5 {TimeInOverworld:299,NoGravity:1b,Tags:["body%d"],Passengers:[{id:"minecraft:%s",NoAI:1b,Tags:["one%d"]},{id:"minecraft:%s",NoAI:1b,Tags:["two%d"]}]}`, p.source, p.x, i, p.first, i, p.second, i), "commands.summon.success")
		}
		ids := tr.waitFor(9, 3)
		var start, loose []string
		for i, p := range cases {
			list := seatList(ids[i*3], ids[i*3+1], ids[i*3+2])
			for _, typ := range []string{p.source, p.first, p.second} {
				start = append(start, "|", seatAdd(typ, p.x, -50, 8.5), list, "|")
			}
			loose = append(loose, list)
		}
		tr.check(start, loose)
		for tick := 1; tick <= 3; tick++ {
			c.advance(1)
			var updates, lists []string
			if tick == 2 {
				ids = tr.waitFor(12, 3)
				for i, p := range cases {
					list := seatList(ids[9+i], ids[3*i+1])
					updates = append(updates, "|", seatAdd(p.target, p.x, -50, 8.5), list, "|", seatRemove(ids[3*i]))
					lists = append(lists, list)
				}
			}
			for i, p := range cases {
				body := seatData(c, fmt.Sprintf("body%d", i))
				passengers, _ := body["Passengers"].([]any)
				want := 1
				if tick == 1 {
					want = 2
				}
				if len(passengers) != want {
					t.Fatalf("tick %d %s riders %v", tick, p.source, passengers)
				}
				first, _ := passengers[0].(map[string]any)
				if first["id"] != "minecraft:"+p.first {
					t.Fatalf("tick %d %s kept %v", tick, p.source, first["id"])
				}
				y := []float64{p.firstY, p.transferY, p.finalY}[tick-1]
				checkSeatCoordinates(t, first, p.x, y, 8.5)
				checkSeatCoordinates(t, seatData(c, fmt.Sprintf("one%d", i)), p.x, y, 8.5)
				checkSeatCoordinates(t, seatData(c, fmt.Sprintf("two%d", i)), p.x, p.secondY, 8.5)
			}
			tr.check(updates, lists)
		}
	})
}
