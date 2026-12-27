//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"mc-go/conformance"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNearbyBedMonsterParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: p}
		cmd := func(c, key string) { t.Helper(); movingBorderReply(t, d.command(c), key) }
		match := func(cond string) bool {
			return slices.ContainsFunc(d.command("execute "+cond+" run tellraw @s \"bed-mob-ok\""), func(q conformance.Packet) bool { return compactSaveLiteralToken(q, "bed-mob-ok") })
		}
		age := prepareFrozenBed(t, &d)
		cmd("gamerule advance_time false", "commands.gamerule.set")
		cmd("gamerule mob_drops false", "commands.gamerule.set")
		cmd("time set 18000", "commands.time.set.absolute")
		d.command("difficulty normal")
		cmd("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
		d.step(age, 2)
		age += 2
		if !match("unless data entity @s respawn") {
			t.Fatal("unexpected initial spawn")
		}
		const (
			allowed = "sleep.skipping_night"
			unsafe  = "block.minecraft.bed.not_safe"
			near    = "13.5 -60 11.5"
			spawn   = `if data entity @s {respawn:{dimension:"minecraft:overworld",pos:[I;10,-60,11],yaw:0.0f,pitch:0.0f}} unless data entity @s respawn.forced`
		)
		ix := 0
		run := func(kind, pos, extra, want string) {
			t.Helper()
			ix++
			cmd("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
			tag := "bedThreat" + strconv.Itoa(ix)
			target := "@e[tag=" + tag + ",limit=1]"
			if kind != "" {
				cmd(fmt.Sprintf("summon minecraft:%s %s {Tags:[\"%s\"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b%s}", kind, pos, tag, extra), "commands.summon.success")
				xyz := strings.Fields(pos)
				// Decimal horizontal coordinates avoid the command's centering
				// rule. The exact saved position matters at the narrow boundaries.
				check := fmt.Sprintf("if entity @e[type=minecraft:%s,tag=%s,limit=1] if data entity %s {Pos:[%sd,%sd,%sd]%s}", kind, tag, target, xyz[0], xyz[1], xyz[2], extra)
				if !match(check) {
					t.Fatalf("%s at %s setup %s", kind, pos, check)
				}
			}
			if !match("if block 10 -60 11 red_bed[part=head,occupied=false] if block 10 -60 10 red_bed[part=foot,occupied=false] if data entity @s {Pos:[10.5d,-60.0d,9.5d]}") {
				t.Fatal(kind, "missing approach")
			}
			got := sleepBedAttempt(t, p, int32(500+ix))
			active := sleepPositionPresent(t, &d)
			if !slices.Equal(got, []string{want}) || active != (want == allowed) {
				t.Errorf("%s %s%s active=%t msg=%v want %s", kind, pos, extra, active, got, want)
			}
			if !match(fmt.Sprintf("%s if block 10 -60 11 red_bed[occupied=%t] if block 10 -60 10 red_bed[occupied=%t]", spawn, active, active)) {
				t.Fatalf("%s at %s incorrect spawn or occupancy after %v", kind, pos, got)
			}
			if active {
				sendBedWake(t, p)
				waitForSleepExit(t, &d, age)
			}
			if kind != "" {
				// Relocate before the next trial. A frozen world retains even
				// monsters that would normally be removed by a subsequent tick.
				cmd("tp "+target+" 0.5 -50 0.5", "commands.teleport.success.location.single")
				if !match("if data entity " + target + " {Pos:[0.5d,-50.0d,0.5d]}") {
					t.Fatal("did not move", kind, ix)
				}
			}
			d.expectAge(age)
		}
		// The first rejection must still record an ordinary personal spawn.
		for _, kind := range strings.Fields(`
  zombie husk drowned zombie_villager giant skeleton parched stray bogged wither_skeleton
  spider cave_spider silverfish endermite creeper witch pillager vindicator ravager vex
  evoker illusioner guardian elder_guardian blaze breeze enderman piglin piglin_brute
  zoglin warden creaking wither`) {
			run(kind, near, "", unsafe)
		}
		for _, kind := range strings.Fields(`
  cow skeleton_horse zombie_horse camel_husk zombie_nautilus slime magma_cube
  ghast shulker phantom zombified_piglin hoglin bee wolf polar_bear iron_golem`) {
			run(kind, near, "", allowed)
		}
		run("", near, "", allowed)
		// Only the zombified piglin's target UUID is significant on the
		// frozen frame. Test a different target and a timer without a target.
		const pig = "zombified_piglin"
		self := ",angry_at:" + uuidIntArray(offlineUUIDBlackbox(effectiveDriverName))
		other := ",angry_at:" + uuidIntArray(offlineUUIDBlackbox("SomeoneElse"))
		deadline := fmt.Sprintf(",anger_end_time:%dL", age+5000)
		run(pig, near, self, unsafe)
		run(pig, near, deadline, allowed)
		run(pig, near, self+deadline, unsafe)
		run(pig, near, other+deadline, allowed)
		run(pig, near, self+",anger_end_time:1L", unsafe)
		run("enderman", near, other+deadline, unsafe)
		run("bee", near, self+deadline, allowed)
		run("wolf", near, self+deadline, allowed)
		// Include the boundary introduced by widening 0.6f to double.
		for _, q := range []struct{ pos, want string }{
			{"18.8 -60 11.5", unsafe}, {"18.80000001192093 -60 11.5", allowed},
			{"2.21 -60 11.5", unsafe}, {"2.19 -60 11.5", allowed},
			{"10.5 -60 19.8", unsafe}, {"10.5 -60 19.800001", allowed},
			{"10.5 -60 3.21", unsafe}, {"10.5 -60 3.19", allowed},
			{"10.5 -55.01 11.5", unsafe}, {"10.5 -55 11.5", allowed},
			{"10.5 -66.95 11.5", unsafe}, {"10.5 -66.95001 11.5", allowed},
			{"18.79 -55.1 19.79", unsafe},
		} {
			run("zombie", q.pos, "", q.want)
		}
		cmd("fill 12 -60 8 12 -55 14 stone", "commands.fill.success")
		run("zombie", near, "", unsafe)
		run("enderman", near, "", unsafe)
		cmd("gamemode creative", "commands.gamemode.success.self")
		run("zombie", near, "", allowed)
		cmd("gamemode survival", "commands.gamemode.success.self")
		run("zombie", near, "", unsafe)
		// A dying monster disappears from live selectors immediately, but its
		// body prevents sleep through the last frame before removal.
		cmd("summon zombie "+near+" {Tags:[\"bedDying\"],NoAI:1b,NoGravity:1b,Silent:1b}", "commands.summon.success")
		if !match("if data entity @e[tag=bedDying,limit=1] {Pos:[13.5d,-60.0d,11.5d]}") {
			t.Fatal("missing zombie")
		}
		cmd("kill @e[tag=bedDying,limit=1]", "commands.kill.success.single")
		if !match("unless entity @e[tag=bedDying]") {
			t.Fatal("zombie survived kill")
		}
		run("", near, "", unsafe)
		d.step(age, 19)
		age += 19
		run("", near, "", unsafe)
		d.step(age, 1)
		age++
		run("", near, "", allowed)
		cmd("time set 6000", "commands.time.set.absolute")
		run("zombie", near, "", "block.minecraft.bed.no_sleep")
		t.Logf("verified %d attempts at age %d", ix, age)
	})
}
