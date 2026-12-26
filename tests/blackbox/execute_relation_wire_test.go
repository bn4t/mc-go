//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func withRelationPair(t *testing.T, run func(*testing.T, *combatClock, *conformance.PlayClient)) {
	t.Helper()
	withRelationConnections(t, nil, run)
}

func withRelationConnections(t *testing.T, reserve func(*testing.T, context.Context, string) string, run func(*testing.T, *combatClock, *conformance.PlayClient)) {
	t.Helper()
	const a, b = "RelPilot", "RelGuest"
	hosts := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(a, b)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(a, 4)
		s.SetOpLevel(b, 4)
	})
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			guestAddr := host.addr
			if reserve != nil {
				guestAddr = reserve(t, ctx, host.addr)
			}
			c := compactSaveOpen(t, ctx, host.addr, 776, a)
			defer c.Close()
			d := &combatClock{t: t, peer: c}
			d.freezeAt(2, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			q := compactSaveOpen(t, ctx, guestAddr, 776, b)
			defer q.Close()
			d.command("tp RelGuest 3.5 -60 8.5 0 0", "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, q, "execute if entity @s[x=3.5,y=-60,z=8.5,distance=..0.00001]"), "commands.execute.conditional.pass_count")
			d.command("scoreboard objectives add branch dummy", "commands.scoreboard.objectives.add.success")
			run(t, d, q)
		})
	}
}

// relReplies drains through the list reply even for empty forks.
// Keep every response in order, including the separate syntax hint.
func relReplies(t *testing.T, d *combatClock, cmd string, want ...string) [][]any {
	t.Helper()
	var keys []string
	var result [][]any
	for _, f := range d.capture(cmd) {
		if f.ID != server.IDPlaySystemChatCB {
			continue
		}
		k, args, ok := componentArgs(fmt.Sprintf("%#x:%s", f.ID, f.Data))
		if !ok {
			k = chatKey(f.Data)
		}
		if k == "commands.execute.conditional.pass_count" && (len(args) != 1 || args[0] != int32(1)) {
			t.Fatalf("%q unexpected branch count %v", cmd, args)
		}
		keys = append(keys, k)
		result = append(result, args)
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("%q returned %q, want %q", cmd, keys, want)
	}
	return result
}

func relData(t *testing.T, d *combatClock, cmd string, want ...string) {
	t.Helper()
	keys := make([]string, len(want))
	for i := range keys {
		keys[i] = "commands.data.entity.query"
	}
	for i, args := range relReplies(t, d, cmd, keys...) {
		if len(args) != 2 {
			t.Fatalf("%q query %d arguments %v", cmd, i, args)
		}
		got := mobKBComponentTextBB(args[1])
		if strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(want[i], " ", "") {
			t.Fatalf("%q query %d got %q, want %q", cmd, i, got, want[i])
		}
	}
}

func relPlayerUUID(name string) string {
	return giveUUIDArray(server.OfflineUUID(name))
}

// TestExecuteVehicleRelationsParity compares the executors selected by
// the relation chain, separately from its position, dimension and callback.
func TestExecuteVehicleRelationsParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const root = "@e[tag=Boat,limit=1]"
		const pig = "@e[tag=Pig,limit=1]"
		const pass = "commands.execute.conditional.pass_count"
		const add = "commands.scoreboard.players.add.success.single"
		const mount = "commands.ride.mount.success"
		const off = "commands.ride.dismount.success"
		const item = "commands.item.entity.set.success.single"
		const bad = "command.unknown.argument"
		const boat = "execute as " + root + " on "
		const both = "execute on vehicle on passengers "
		pilot, guest := relPlayerUUID("RelPilot"), relPlayerUUID("RelGuest")
		run := func(cmd string, want ...string) {
			t.Helper()
			relReplies(t, d, cmd, want...)
		}
		score := func(name string, want int64) {
			t.Helper()
			args := relReplies(t, d, "scoreboard players get "+name+" branch", "commands.scoreboard.players.get.success")
			if got := d.playerScoreValue("branch", args[0]); got != want {
				t.Fatalf("%s score %d, want %d", name, got, want)
			}
		}
		run("execute on vehicle if entity @s")
		run("execute on passengers run say absent")
		run("execute on vehicle run bogus", bad, "literal")
		run("execute on bogus run list", bad, "literal")
		run("execute on vehicle", "command.unknown.command", "literal")
		run("summon oak_boat 5.5 -60 8.5 {NoGravity:1b,Tags:[Boat]}", "commands.summon.success")
		run("summon pig 4 -60 7 {NoAI:1b,Tags:[Pig]}", "commands.summon.success")
		run("ride @s mount "+root, mount)
		run("ride RelGuest mount "+root, mount)
		run("execute on vehicle if entity @s[tag=Boat]", pass)
		run("execute on vehicle if entity @s[tag=None]")
		run("execute if entity @s[name=RelPilot]", pass)
		run("execute on vehicle on controller if entity @s[name=RelPilot]", pass)
		run(both+"if entity @s", pass, pass)
		run(boat+"passengers if entity @s[name=RelGuest]", pass)
		run(both+"on vehicle if entity @s[tag=Boat]", pass, pass)
		run(both+"run scoreboard players add @s branch 1", add, add)
		score("RelPilot", 1)
		score("RelGuest", 1)
		const pos = "[5.5d, -60.4125d, 8.5d]"
		relData(t, d, both+"run data get entity @s Pos", pos, pos)
		relData(t, d, both+"run data get entity @s UUID", pilot, guest)
		relData(t, d, "execute on vehicle on controller run data get entity @s UUID", pilot)
		run("execute positioned 15 -60 12 on vehicle if entity @s[tag=Boat,x=5.5,y=-60,z=8.5,distance=..0.1]", pass)
		run("execute in minecraft:the_nether on vehicle if dimension minecraft:the_nether", "commands.execute.conditional.pass")
		run("execute on vehicle as @s on passengers if entity @s", pass, pass)
		run("execute on vehicle if entity @s[distance=..1]", pass)
		run("execute on vehicle if entity @s[distance=1..]")
		run("execute as RelGuest on vehicle on controller if entity @s[name=RelPilot]", pass)
		run("execute on passengers run data get entity @s UUID")
		run("execute on vehicle positioned 2.5 -60 3.5 on passengers if entity @s[distance=..1]")
		run("execute positioned 2.5 -60 3.5 on vehicle if entity @s[distance=..1]")
		run("execute on vehicle at @s if entity @s[distance=..0.01]", pass)
		relData(t, d, boat+"passengers at @s run data get entity @s Pos", pos, pos)

		// Compare stores before and after a fork. Check both sides of every
		// write so a successful-looking reply cannot hide a dropped branch.
		run(both+"run scoreboard players add #hits branch 1", add, add)
		run(both+"store result score @s branch run scoreboard players add #hits branch 1", add, add)
		score("RelPilot", 3)
		score("RelGuest", 4)
		score("#hits", 4)
		run("execute store result score #ret branch on vehicle on passengers run scoreboard players add #sum branch 2", add, add)
		score("#ret", 4)
		score("#sum", 4)
		run("ride @s dismount", off)
		run(boat+"controller if entity @s[name=RelGuest]", pass)
		run("ride RelGuest dismount", off)
		run(boat + "controller if entity @s")

		run("ride "+pig+" mount "+root, mount)
		run(boat+"controller if entity @s[tag=Pig]", pass)
		run("ride @s mount "+pig, mount)
		run("execute on vehicle if entity @s[tag=Pig]", pass)
		run("execute on vehicle on vehicle if entity @s[tag=Boat]", pass)
		run(boat + "passengers if entity @s[name=RelPilot]")
		run(boat+"passengers on passengers if entity @s[name=RelPilot]", pass)
		run("execute as " + pig + " on controller if entity @s")
		run("item replace entity "+pig+" saddle with saddle", item)
		run("execute as " + pig + " on controller if entity @s")
		run("item replace entity @s weapon.mainhand with carrot_on_a_stick", item)
		run("execute as "+pig+" on controller if entity @s[name=RelPilot]", pass)
		run(boat+"passengers on controller if entity @s[name=RelPilot]", pass)
		relData(t, d, "execute on vehicle run data get entity @s Tags", `["Pig"]`)
		run("execute on vehicle run bogus", bad, "literal")
		run("execute on vehicle on owner if entity @s")
		run("execute on vehicle if entity @s[tag=Boat]")
		run("execute if entity @s[name=RelPilot]", pass)
		run("ride @s dismount", off)
		run("execute on vehicle if entity @s")
	})
}
