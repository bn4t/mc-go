//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A newly summoned tree has two views. Its seats include all loaded
// children, even when a repeated UUID kept one out of world selectors.
// Observe every add and seat list before asking about the saved children.
func TestSummonPassengerIdentityParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "nclock"
		const one = "commands.execute.conditional.pass_count"
		const none = "commands.execute.conditional.fail"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		list := server.LatestVersion().IDs.PlaySetPassengers
		d.extra = []int32{list}
		var events []string
		var base, prev, raft int32
		d.observe = func(f conformance.Packet) {
			r := protocol.NewPacketReader(f.Data)
			switch f.ID {
			case server.IDPlaySpawnEntity:
				id, a := r.VarInt()
				u, b := r.UUID()
				typ, c := r.VarInt()
				kind, known := server.EntityTypeName(typ)
				if a != nil || b != nil || c != nil || !known || id <= 0 {
					t.Fatalf("bad add %x", f.Data)
				}
				if base == 0 {
					base = id
				}
				events = append(events, fmt.Sprintf("add %d %s %s", id-base, kind, giveUUIDArray(u)))
			case list:
				id, a := r.VarInt()
				n, b := r.VarInt()
				first, c := r.VarInt()
				second, e := r.VarInt()
				if a != nil || b != nil || c != nil || e != nil || r.Remaining() != 0 || base == 0 || id != base || n != 2 || first != id+1 || second != id+2 {
					t.Fatalf("passengers %x for root %d", f.Data, base)
				}
				events = append(events, "list")
			case server.IDPlayRemoveEntity:
				n, a := r.VarInt()
				id, b := r.VarInt()
				if a != nil || b != nil || r.Remaining() != 0 || n != 1 || id != raft || raft == 0 {
					t.Fatalf("unexpected removal %x", f.Data)
				}
				events = append(events, "remove")
			}
		}
		for i, tc := range []struct {
			kind    string
			visible int
		}{
			{"oak_boat", 2}, {"minecart", 2}, {"pig", 2},
			{"camel", 1}, {"bamboo_raft", 1}, {"pig", 1},
			{"oak_boat", 0}, {"camel", 0},
		} {
			base, events = 0, nil
			tag := fmt.Sprintf("S%d", i)
			root := fmt.Sprintf("[I;100,0,0,%d]", i)
			a := fmt.Sprintf("[I;110,0,0,%d]", i)
			b := fmt.Sprintf("[I;120,0,0,%d]", i)
			if tc.visible == 1 {
				b = a
			}
			if tc.visible == 0 {
				a, b = root, root
			}
			cmd := fmt.Sprintf("summon %s 5 -60 8 {Tags:[%s],UUID:%s,NoAI:1b,NoGravity:1b,Passengers:[{id:cow,Tags:[%sa],NoAI:1b,UUID:%s},{id:pig,Tags:[%sb],NoAI:1b,UUID:%s}]}", tc.kind, tag, root, tag, a, tag, b)
			relReplies(t, d, cmd, "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			sel := "@e[tag=" + tag + ",limit=1]"
			rel := "execute as " + sel + " on "
			relData(t, d, rel+"passengers run data get entity @s UUID", a, b)
			relData(t, d, rel+"passengers run data get entity @s Tags", `["`+tag+`a"]`, `["`+tag+`b"]`)
			if tc.kind == "oak_boat" || tc.kind == "bamboo_raft" {
				relData(t, d, rel+"controller run data get entity @s UUID", a)
			} else {
				relReplies(t, d, rel+"controller run data get entity @s UUID")
			}
			relData(t, d, "data get entity "+sel+" Passengers[0].UUID", a)
			relData(t, d, "data get entity "+sel+" Passengers[1].UUID", b)
			for j, suffix := range []string{"a", "b"} {
				want := none
				if j < tc.visible {
					want = one
				}
				relReplies(t, d, "execute if entity @e[tag="+tag+suffix+"]", want)
			}
			want := []string{"add 0 " + tc.kind + " " + root, "list"}
			if tc.visible >= 1 {
				want = append(want, "add 1 cow "+a, "list")
			}
			if tc.visible == 2 {
				want = append(want, "add 2 pig "+b, "list")
			}
			want = append(want, "list")
			if base <= prev || !slices.Equal(events, want) {
				t.Fatalf("%s ID %d events %q want %q", tag, base, events, want)
			}
			prev = base + 2
			if tc.kind == "bamboo_raft" {
				raft = base
			}
		}
		events = nil
		relReplies(t, d, "kill @e[tag=S4]", "commands.kill.success.single")
		d.waitPlayerFrames(clock, 3)
		relReplies(t, d, "execute if entity @e[tag=S4a]", one)
		relReplies(t, d, "execute if entity @e[tag=S4b]", none)
		relReplies(t, d, "execute as @e[tag=S4a] on vehicle if entity @s")
		if !slices.Equal(events, []string{"remove"}) {
			t.Fatalf("raft removal %q", events)
		}
	})
}

// A loaded entity outside the new tree prevents every spawn, even
// when the collision is several levels below an otherwise valid root.
// A repeated identity first seen in this tree keeps both seat links.
func TestSummonPassengerCollisionParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const ok = "commands.summon.success"
		const blocked = "commands.summon.failed.uuid"
		const one = "commands.execute.conditional.pass_count"
		const none = "commands.execute.conditional.fail"
		const busy = "[I;77,66,555,12345]"
		run := func(cmd string, keys ...string) {
			t.Helper()
			relReplies(t, d, cmd, keys...)
		}
		summon := func(kind, tag, id, extra string) string {
			return "summon " + kind + " 7 -59 8 {NoAI:1b,NoGravity:1b,Tags:[" + tag + "],UUID:" + id + extra + "}"
		}
		leaf := func(tag, id string) string { return "{id:cow,NoAI:1b,Tags:[" + tag + "],UUID:" + id + "}" }
		run(summon("cow", "Leader", busy, ""), ok)
		for i, kind := range []string{"oak_boat", "minecart", "pig", "cow", "camel", "bamboo_raft"} {
			id := fmt.Sprintf("[I;90,0,0,%d]", i)
			other := fmt.Sprintf("[I;99,0,0,%d]", i)
			root := fmt.Sprintf("Root%d", i)
			seat := "@e[tag=" + root + ",limit=1]"
			sub := "R" + root
			run(summon(kind, root, id, ",Passengers:["+leaf("Spare", other)+","+leaf("Taken", busy)+"]"), blocked)
			run("execute if entity "+seat, none)
			run("execute if entity @e[tag=Spare]", none)
			run(summon(kind, root, id, ",Passengers:["+leaf(sub, other)+","+leaf(sub+"Again", other)+"]"), ok)
			run("execute if entity @e[tag="+sub+"]", one)
			run("execute if entity @e[tag="+sub+"Again]", none)
			exec := "execute as " + seat + " on passengers "
			relData(t, d, exec+"run data get entity @s UUID", other, other)
			run(exec+"if entity @s", one, one)
			run(exec+"if entity @s[tag="+sub+"Again]", one)
			relData(t, d, exec+"on vehicle run data get entity @s UUID", id, id)
			relData(t, d, "execute as @e[tag="+sub+"] on vehicle run data get entity @s UUID", id)
		}
		for i, kind := range []string{"oak_boat", "pig"} {
			id := fmt.Sprintf("[I;88,0,0,%d]", i)
			tag := fmt.Sprintf("RootS%d", i)
			src := "execute as @e[tag=" + tag + ",limit=1] on passengers "
			run(summon(kind, tag, id, ",Passengers:["+leaf("Kid", id)+"]"), ok)
			run("execute if entity @e[tag=Kid]", none)
			run(src+"if entity @s[tag=Kid]", one)
			relData(t, d, src+"run data get entity @s UUID", id)
		}
		run(summon("minecart", "Nest", "[I;30,32,2,19]", ",Passengers:[{id:horse,NoAI:1b,Tags:[NestPassenger],UUID:[I;1,88,7,6],Passengers:["+leaf("Nested", busy)+"]}]"), blocked)
		run("execute if entity @e[tag=Nest]", none)
		run(summon("pig", "Unsupported", "[I;130,9,8,7]", ",Passengers:[{id:bogus,UUID:"+busy+"}]"), ok)
		run("execute if entity @e[tag=Unsupported]", one)
	})
}

// Check gaps from the wire IDs, independently of the command result.
// Construction precedes the UUID check, including on a failed root.
func TestRejectedSummonIDsParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "idclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		type spawn struct {
			id         int32
			kind, uuid string
		}
		var got, want []spawn
		var first int32
		d.observe = func(f conformance.Packet) {
			if f.ID != server.IDPlaySpawnEntity {
				return
			}
			r := protocol.NewPacketReader(f.Data)
			id, a := r.VarInt()
			u, b := r.UUID()
			typ, c := r.VarInt()
			name, ok := server.EntityTypeName(typ)
			if a != nil || b != nil || c != nil || !ok || id <= 0 {
				t.Fatalf("bad add %x", f.Data)
			}
			if first == 0 {
				first = id
			}
			got = append(got, spawn{id - first, name, giveUUIDArray(u)})
		}
		var next int32
		add := func(kind, id string) string {
			item := ""
			if kind == "item" {
				item = `,PickupDelay:30000s,Item:{id:"minecraft:stone",count:1}`
			}
			cmd := "summon " + kind + " 4 -59 8 {NoAI:1b,NoGravity:1b,UUID:" + id + item + "}"
			relReplies(t, d, cmd, "commands.summon.success")
			want = append(want, spawn{next, kind, id})
			next++
			return cmd
		}
		reject := func(cmd string, n int32) {
			relReplies(t, d, cmd, "commands.summon.failed.uuid")
			next += n
		}
		for i, kind := range []string{"oak_boat", "cow", "minecart", "pig", "item", "arrow", "end_crystal", "armor_stand"} {
			reject(add(kind, fmt.Sprintf("[I;101,0,0,%d]", i)), 1)
		}
		const busy = "[I;1,2,3,44]"
		add("cow", busy)
		for i, tc := range []struct {
			kind  string
			count int32
		}{
			{"ender_dragon", 11}, {"player", 1}, {"fishing_bobber", 3}, {"bogus", 1},
			{"cow", 3}, {"minecraft:cow", 3}, {"other:cow", 1}, {"item", 3}, {"marker", 3},
			{"lightning_bolt", 3}, {"arrow", 3}, {"pig", 3}, {"minecart", 3}, {"armor_stand", 3},
		} {
			reject(fmt.Sprintf("summon pig 5 -59 8 {NoAI:1b,UUID:%s,Passengers:[{id:%q,UUID:[I;3,2,3,99],Passengers:[{id:pig}]}]}", busy, tc.kind), tc.count)
			add("cow", fmt.Sprintf("[I;1,2,3,%d]", 50+i))
		}
		reject("summon ender_dragon 5 -59 8 {NoAI:1b,UUID:"+busy+"}", 9)
		add("cow", "[I;1,2,3,88]")
		reject("summon oak_boat 3 -59 8 {Passengers:[{id:cow,UUID:[I;1,2,3,45]},{id:pig,UUID:"+busy+"}]}", 3)
		add("cow", "[I;1,2,3,46]")
		reject("summon pig 7 -59 8 {Passengers:[{id:horse,NoAI:1b,UUID:[I;6,2,1,5],Passengers:[{id:cow,UUID:"+busy+"}]}]}", 3)
		add("cow", "[I;1,2,3,47]")
		d.waitPlayerFrames(clock, 3)
		if !slices.Equal(got, want) {
			t.Fatalf("adds %v want %v", got, want)
		}
	})
}
