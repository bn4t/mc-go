//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
)

// TestExecuteOwnerParity uses two live owners so replacement must
// select a different player. Re-read the UUID after removing it to
// distinguish an unresolved reference from an absent reference.
func TestExecuteOwnerParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const summoned = "commands.summon.success"
		const changed = "commands.data.entity.modified"
		const absent = "arguments.nbtpath.nothing_found"
		const pass = "commands.execute.conditional.pass_count"
		guest, pilot := relPlayerUUID("RelGuest"), relPlayerUUID("RelPilot")
		run := func(cmd string, want ...string) {
			t.Helper()
			relReplies(t, d, cmd, want...)
		}
		for _, group := range []struct {
			owners bool
			kinds  []string
		}{
			{true, []string{"wolf", "cat", "parrot", "nautilus", "zombie_nautilus"}},
			{true, []string{"horse", "donkey", "mule", "llama", "trader_llama", "camel", "camel_husk", "zombie_horse", "skeleton_horse"}},
			{false, []string{"vex", "fox", "armor_stand", "cow", "allay"}},
		} {
			for _, kind := range group.kinds {
				tag := "Kind_" + kind
				target := "@e[tag=" + tag + ",limit=1]"
				read := "data get entity " + target + " Owner"
				owner := "execute as " + target + " on owner run data get entity @s UUID"
				run("summon "+kind+" 4 -60 8 {Tags:["+tag+"],NoAI:1b,NoGravity:1b,Owner:"+guest+"}", summoned)
				run("execute if entity "+target, pass)
				if group.owners {
					relData(t, d, read, guest)
					relData(t, d, owner, guest)
				} else {
					run(read, absent)
					run(owner)
				}
				run("data modify entity "+target+" Owner set value "+pilot, changed)
				if group.owners {
					relData(t, d, owner, pilot)
					run("data remove entity "+target+" Owner", changed)
				} else {
					run(owner)
					run("data remove entity "+target+" Owner", "commands.data.merge.failed")
				}
				run(owner)
				run(read, absent)
			}
		}

		// Two pets refer to a UUID missing at summon. A third points to a
		// nonliving entity. Check that the reference follows a later living
		// target and survives across removal and reuse of the saved UUID.
		const id = "[I;1,2,3,4]"
		run("summon wolf 8 -60 8 {NoAI:1b,Tags:[W],Owner:"+id+"}", summoned)
		run("summon horse 8 -60 8 {NoAI:1b,Tags:[H],Owner:"+id+"}", summoned)
		run("summon wolf 8 -60 8 {NoAI:1b,Tags:[D],Owner:[I;4,5,6,7]}", summoned)
		run("summon wolf 8 -60 8 {NoAI:1b,Tags:[P],Owner:"+guest+"}", summoned)
		check := func(want ...string) {
			t.Helper()
			for _, tag := range []string{"W", "H"} {
				relData(t, d, "execute as @e[tag="+tag+",limit=1] on owner run data get entity @s UUID", want...)
			}
			run("execute as @e[tag=D,limit=1] on owner run data get entity @s UUID")
		}
		check()
		relData(t, d, "execute as @e[tag=P,limit=1] on owner run data get entity @s UUID", guest)
		run("summon oak_boat 7 -60 8 {NoGravity:1b}", summoned)
		boat := relReplies(t, d, "data get entity @e[type=oak_boat,limit=1] UUID", "commands.data.entity.query")[0]
		if len(boat) != 2 {
			t.Fatalf("expected the new boat UUID, got %v", boat)
		}
		uuid := mobKBComponentTextBB(boat[1])
		if !strings.HasPrefix(uuid, "[I;") {
			t.Fatalf("invalid boat UUID %q", uuid)
		}
		run("data modify entity @e[tag=D,limit=1] Owner set from entity @e[type=oak_boat,limit=1] UUID", changed)
		relData(t, d, "data get entity @e[tag=D,limit=1] Owner", uuid)
		run("summon cow 8 -60 8 {NoAI:1b,UUID:"+id+",Tags:[Leader]}", summoned)
		check(id)
		relData(t, d, "execute as @e[tag=P,limit=1] on owner run data get entity @s UUID", guest)
		run("execute as @e[tag=W] in minecraft:the_nether on owner if dimension minecraft:the_nether", "commands.execute.conditional.pass")
		run("kill @e[tag=Leader]", "commands.kill.success.single")
		check(id)
		d.advance(19)
		check(id)
		d.advance(1)
		check()
		d.advance(1)
		check()
		run("summon pig 8 -60 8 {NoAI:1b,UUID:"+id+",Tags:[Leader2]}", summoned)
		check(id)
		for _, tag := range []string{"W", "H"} {
			run(fmt.Sprintf("execute as @e[tag=%s] on owner if entity @s[tag=Leader2]", tag), pass)
		}
	})
}

func TestMountOwnerFormsParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		guest := relPlayerUUID("RelGuest")
		const other = "[I;1,2,3,4]"
		for _, kind := range []string{"wolf", "horse"} {
			sel := "@e[type=" + kind + ",limit=1]"
			relReplies(t, d, "summon "+kind+" 5 -60 8 {NoAI:1b,NoGravity:1b}", "commands.summon.success")
			for _, tc := range []struct{ raw, uuid string }{
				{guest, guest}, {`"RelGuest"`, guest}, {`"relguest"`, guest},
				// Vanilla asks the profile service about any valid name, even
				// offline. A dot makes the name invalid and keeps this local.
				{`"new.Name"`, relPlayerUUID("new.name")},
				{`"b14583f414793bb6b88ca3f54354b9d3"`, ""},
				{`"b14583f4-1479-3fb6-b88c-a9f5435449d3"`, "[I;-1320844300,343490486,-1198741003,1129597395]"},
				{"[I;0,0,0,0]", "[I;0,0,0,0]"},
				{other, other}, {"[I;1,2,3,4,5]", other}, {"[1,2,3,4]", other},
				{"[1,2,3]", ""}, {"[1,2,3,4,5]", other}, {"[L;1L,2L,3L,4L]", other},
				{"{UUID:" + guest + "}", ""}, {"1", ""}, {"{}", ""},
			} {
				relReplies(t, d, "data modify entity "+sel+" Owner set value "+tc.raw, "commands.data.entity.modified")
				read := "data get entity " + sel + " Owner"
				if tc.uuid == "" {
					relReplies(t, d, read, "arguments.nbtpath.nothing_found")
				} else {
					relData(t, d, read, tc.uuid)
				}
				rel := "execute as " + sel + " on owner run data get entity @s UUID"
				if tc.uuid == guest {
					relData(t, d, rel, guest)
				} else {
					relReplies(t, d, rel)
				}
			}
		}
	})
}
