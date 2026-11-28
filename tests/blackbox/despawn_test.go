package blackbox

// TestDespawnParity checks distance, idle, and peaceful despawning on
// both servers. The distance bodies are stationary: an ordinary mob
// wandering toward the player can leave the >128 band or its ticking
// chunk before a wall-clock observation. The player teleport, player
// frames, body positions, and individual surviving bodies' ticks are
// witnessed separately; a removed body's last tick cannot be read back.

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestDespawnParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Cap2"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, "Cap2")
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.addr, c, pr, pw)
			sink := newChatSinkResolvedTP(pr, pw)
			capture := &copperCapture{sink: sink}
			var position [3]float64
			var known [3]bool
			var teleports [][3]float64
			consume := func(lines []string) {
				for _, line := range lines {
					body, ok := gravityPacketBody(line, server.IDPlaySyncPos)
					if !ok {
						continue
					}
					id, next, nextKnown, valid := resolveSinkTeleport(body, position, known)
					if !valid {
						t.Fatalf("invalid teleport packet %x", body)
					}
					position, known = next, nextKnown
					teleports = append(teleports, position)
					t.Logf("teleport id=%d position=%v known=%v", id, position, known)
				}
			}
			collect := func(marker string) []string {
				lines := capture.wait(t, marker, 30*time.Second, func(line string) bool { return copperSaid(line, marker) })
				consume(lines)
				return lines
			}
			serial := 0
			command := func(cmd string) []string {
				serial++
				marker := fmt.Sprintf("DESPAWNEND%d", serial)
				sendCommand(t, pw, cmd)
				sendCommand(t, pw, "say "+marker)
				return collect(marker)
			}
			expect := func(condition, marker string) {
				t.Helper()
				if !structureSaidBB(command("execute "+condition+" run say "+marker), marker) {
					t.Fatalf("missing %s (%s)", marker, condition)
				}
			}
			count := func(sel string) int {
				t.Helper()
				lines := command("execute if entity " + sel)
				for _, line := range lines {
					key, args, ok := componentArgs(line)
					if !ok {
						continue
					}
					switch key {
					case "commands.execute.conditional.fail":
						return 0
					case "commands.execute.conditional.pass_count":
						if len(args) == 1 {
							if n, ok := args[0].(int32); ok && n > 0 {
								return int(n)
							}
						}
						t.Fatalf("invalid entity count for %s: %v", sel, args)
					}
				}
				t.Fatalf("no entity count receipt for %s", sel)
				return -1
			}
			number := func(sel, path string) int {
				t.Helper()
				for _, line := range command("data get entity " + sel + " " + path) {
					key, args, ok := componentArgs(line)
					if !ok || key != "commands.data.entity.query" || len(args) == 0 {
						continue
					}
					text := componentPlain(args[len(args)-1])
					matches := dataNumLooseRe.FindAllStringSubmatch(text, -1)
					if len(matches) != 1 {
						t.Fatalf("invalid %s %s response %q", sel, path, text)
					}
					v, err := strconv.Atoi(matches[0][1])
					if err != nil {
						t.Fatal(err)
					}
					return v
				}
				t.Fatalf("missing %s %s", sel, path)
				return 0
			}
			waitNumber := func(sel, path string, want int) int {
				t.Helper()
				deadline := time.Now().Add(30 * time.Second)
				var got int
				for time.Now().Before(deadline) {
					got = number(sel, path)
					if got == want {
						return got
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Fatalf("%s %s = %d, want %d", sel, path, got, want)
				return 0
			}
			clock := func() int64 {
				t.Helper()
				for _, line := range command("time query gametime") {
					key, args, ok := componentArgs(line)
					if ok && key == "commands.time.query.gametime" && len(args) > 0 {
						if n, ok := args[0].(int64); ok {
							return n
						}
					}
				}
				t.Fatal("missing game time receipt")
				return 0
			}
			step := func(n int) {
				t.Helper()
				before := clock()
				command(fmt.Sprintf("tick step %d", n))
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					now := clock()
					if now == before+int64(n) {
						return
					}
					if now > before+int64(n) {
						t.Fatalf("step %d advanced game time %d -> %d", n, before, now)
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Fatalf("step %d did not complete", n)
			}

			command("tick freeze")
			command("gamerule minecraft:advance_weather false")
			command("gamerule minecraft:spawn_phantoms false")
			command("gamerule minecraft:spawn_wandering_traders false")
			command("gamerule minecraft:random_tick_speed 0")
			command("weather clear")
			command("difficulty normal")
			command("gamemode creative Cap2")
			// Keep the sprint within the night so sunlight is not an
			// alternative cause of the idle zombie's disappearance.
			command("time set 13000")
			command("tp Cap2 0.5 -60 0.5")
			setupPlayerTickBarrierBB(t, pw)
			waitPlayerTicksBB(t, pw, collect, "DESPSTART", 5)

			// NoAI and NoGravity keep the bodies stationary. The injected
			// HurtTime is a per-zombie living-frame countdown, not damage;
			// the baby's uncapped Age independently witnesses the pig.
			command(`summon minecraft:zombie 4.5 -60 0.5 {NoAI:1b,NoGravity:1b,HurtTime:20000s,Tags:["despPlain"]}`)
			command(`summon minecraft:zombie 8.5 -60 0.5 {NoAI:1b,NoGravity:1b,PersistenceRequired:1b,HurtTime:20000s,Tags:["despPersist"]}`)
			command(`summon minecraft:pig 4.5 -60 6.5 {NoAI:1b,NoGravity:1b,Age:-24000,Tags:["despPig"]}`)
			command(`effect give @e[tag=despPersist,limit=1] minecraft:glowing 600 0 true`)
			command(`effect give @e[tag=despPig,limit=1] minecraft:glowing 600 0 true`)
			for _, row := range []struct{ tag, pos string }{
				{"despPlain", "4.5,y=-60,z=0.5"},
				{"despPersist", "8.5,y=-60,z=0.5"},
				{"despPig", "4.5,y=-60,z=6.5"},
			} {
				expect("if entity @e[tag="+row.tag+",x="+row.pos+",distance=..0.001]", "DESPBEFORE"+row.tag)
			}
			if n := count("@e[type=minecraft:zombie]"); n != 2 {
				t.Fatalf("post-summon zombies = %d, want 2", n)
			}
			if n := count("@e[type=minecraft:pig]"); n != 1 {
				t.Fatalf("post-summon pigs = %d, want 1", n)
			}

			plain := "@e[tag=despPlain,limit=1]"
			persist := "@e[tag=despPersist,limit=1]"
			pig := "@e[tag=despPig,limit=1]"
			p0, a0 := number(persist, "active_effects[0].duration"), number(pig, "active_effects[0].duration")
			if p0 != 12000 || a0 != 12000 {
				t.Fatalf("frozen control effects = %d,%d, want 12000,12000", p0, a0)
			}
			for _, sel := range []string{plain, persist} {
				if got := number(sel, "HurtTime"); got != 20000 {
					t.Fatalf("frozen %s HurtTime = %d, want 20000", sel, got)
				}
			}
			if got := number(pig, "Age"); got != -24000 {
				t.Fatalf("frozen pig Age = %d, want -24000", got)
			}
			// Establish each body's own frame while the player is near,
			// before the ordinary zombie becomes unqueryable on removal.
			step(2)
			plainH := waitNumber(plain, "HurtTime", 19998)
			persistH := waitNumber(persist, "HurtTime", 19998)
			pigAge := waitNumber(pig, "Age", -23998)
			t.Logf("nearby body receipts: plain HurtTime=20000->%d persistent HurtTime=20000->%d pig Age=-24000->%d", plainH, persistH, pigAge)
			p0, a0 = number(persist, "active_effects[0].duration"), number(pig, "active_effects[0].duration")
			command("tp Cap2 140.5 -60 0.5")
			wantPos := [3]float64{140.5, -60, 0.5}
			for i := 0; i < 20 && (len(teleports) == 0 || teleports[len(teleports)-1] != wantPos); i++ {
				command("say DESPTELEPORTPOLL")
			}
			if len(teleports) == 0 || teleports[len(teleports)-1] != wantPos {
				t.Fatalf("target teleport missing: %v", teleports)
			}
			expect("if entity @s[x=140.5,y=-60,z=0.5,distance=..0.001]", "DESPPLAYER")
			waitPlayerTicksBB(t, pw, collect, "DESPHOP", 10)
			expect("if entity @s[x=140.5,y=-60,z=0.5,distance=..0.001]", "DESPPLAYERAFTER")
			for _, row := range []struct{ tag, pos string }{
				{"despPlain", "4.5,y=-60,z=0.5"},
				{"despPersist", "8.5,y=-60,z=0.5"},
				{"despPig", "4.5,y=-60,z=6.5"},
			} {
				expect("if entity @e[tag="+row.tag+",x="+row.pos+",distance=..0.001]", "DESPHOP"+row.tag)
			}
			// Player-only frames during the frozen hop must not change
			// any of these three body counters.
			if h := number(plain, "HurtTime"); h != plainH {
				t.Fatalf("frozen hop plain HurtTime = %d, want %d", h, plainH)
			}
			if h := number(persist, "HurtTime"); h != persistH {
				t.Fatalf("frozen hop persistent HurtTime = %d, want %d", h, persistH)
			}
			if age := number(pig, "Age"); age != pigAge {
				t.Fatalf("frozen hop pig Age = %d, want %d", age, pigAge)
			}
			// The ordinary zombie is 136 blocks away, in chunk 0 while
			// the player is in chunk 8. The two surviving bodies have
			// independent living-frame receipts; effect durations do not
			// prove admission because mc-go derives them from world time.
			step(10)
			persistH1 := waitNumber(persist, "HurtTime", persistH-10)
			pigAge1 := waitNumber(pig, "Age", pigAge+10)
			p1, a1 := number(persist, "active_effects[0].duration"), number(pig, "active_effects[0].duration")
			t.Logf("distance player=%v plain=[4.5 -60 0.5] persistent=[8.5 -60 0.5] pig=[4.5 -60 6.5]; frozen hop plain/persistent HurtTime=%d/%d pig Age=%d; 10 stepped: persistent HurtTime=%d->%d pig Age=%d->%d effects=%d->%d,%d->%d", wantPos, plainH, persistH, pigAge, persistH, persistH1, pigAge, pigAge1, p0, p1, a0, a1)
			if p1 != p0-10 || a1 != a0-10 {
				t.Fatalf("control effect durations: persistent %d->%d pig %d->%d", p0, p1, a0, a1)
			}
			if n := count("@e[type=minecraft:zombie]"); n != 1 {
				t.Fatalf("after >128 hop zombies = %d, want 1 (persistent only)", n)
			}
			if n := count("@e[type=minecraft:pig]"); n != 1 {
				t.Fatalf("after >128 hop pigs = %d, want 1 (animal exempt)", n)
			}
			expect("if entity @e[tag=despPersist] unless entity @e[tag=despPlain]", "DESPDISTANCERESULT")
			t.Log("distance counts: zombies=1 (persistent only), pigs=1")

			// The idle zombie is 56 blocks out. Keep its AI enabled; a
			// verified cage keeps it in the >32, <128 band while AI runs.
			for _, fill := range []struct {
				cmd   string
				count int32
			}{
				{"fill 195 -60 -1 195 -58 1 minecraft:glass", 9},
				{"fill 197 -60 -1 197 -58 1 minecraft:glass", 9},
				{"fill 196 -60 -1 196 -58 -1 minecraft:glass", 3},
				{"fill 196 -60 1 196 -58 1 minecraft:glass", 3},
			} {
				placed := false
				for _, line := range command(fill.cmd) {
					key, args, ok := componentArgs(line)
					if ok && key == "commands.fill.success" && len(args) == 1 {
						value := args[0]
						if component, ok := value.(map[string]any); ok {
							value = component[""]
						}
						placed = value == fill.count
					}
				}
				if !placed {
					t.Fatalf("cage fill %q did not place %d blocks", fill.cmd, fill.count)
				}
			}
			command("setblock 196 -58 0 minecraft:glass")
			expect("if block 195 -60 0 minecraft:glass if block 197 -60 0 minecraft:glass if block 196 -60 -1 minecraft:glass if block 196 -60 1 minecraft:glass if block 196 -58 0 minecraft:glass if block 196 -60 0 minecraft:air if block 196 -59 0 minecraft:air", "DESPIDLECAGE")
			command(`summon minecraft:zombie 196.5 -60 0.5 {NoGravity:1b,HurtTime:20000s,Tags:["despIdle"]}`)
			command(`effect give @e[tag=despIdle,limit=1] minecraft:glowing 600 0 true`)
			expect("if entity @e[tag=despIdle,x=196.5,y=-60,z=0.5,distance=..0.001]", "DESPIDLESTART")
			if n := count("@e[type=minecraft:zombie,nbt={PersistenceRequired:0b}]"); n != 1 {
				t.Fatalf("idle setup nonpersistent zombies = %d, want 1", n)
			}
			idle := "@e[tag=despIdle,limit=1]"
			idle0 := number(idle, "active_effects[0].duration")
			if h := number(idle, "HurtTime"); h != 20000 {
				t.Fatalf("frozen idle HurtTime = %d, want 20000", h)
			}
			step(20)
			idleH := waitNumber(idle, "HurtTime", 19980)
			idle1 := number(idle, "active_effects[0].duration")
			if idle0 != 12000 || idle1 != idle0-20 {
				t.Fatalf("idle setup effect duration: %d -> %d", idle0, idle1)
			}
			expect("if entity @s[x=140.5,y=-60,z=0.5,distance=..0.001] if entity @e[tag=despIdle,x=196.5,y=-60,z=0.5,distance=..0.5]", "DESPIDLEFRAMES")
			t.Logf("idle source=[140.5 -60 0.5] body within 0.5 of [196.5 -60 0.5]; HurtTime=20000->%d effect=%d->%d", idleH, idle0, idle1)
			// Remain below the 600-frame idle warmup for a second,
			// independent receipt from this same AI-enabled zombie.
			beforeWarmup := clock()
			sendCommand(t, pw, "tick sprint 500")
			lines := capture.wait(t, "completed 500-tick warmup", 240*time.Second, copperSprintReport)
			consume(lines)
			afterWarmup := clock()
			warmupTicks := int(afterWarmup - beforeWarmup)
			if warmupTicks < 500 || warmupTicks+20 >= 600 {
				t.Fatalf("unexpected idle warmup clock %d -> %d", beforeWarmup, afterWarmup)
			}
			idleHWarm := waitNumber(idle, "HurtTime", idleH-warmupTicks)
			expect("if entity @s[x=140.5,y=-60,z=0.5,distance=..0.001] if entity @e[tag=despIdle,x=196.5,y=-60,z=0.5,distance=..0.5]", "DESPIDLEWARM")
			t.Logf("idle warmup clock=%d->%d zombie HurtTime=%d->%d", beforeWarmup, afterWarmup, idleH, idleHWarm)
			p1, a1 = number(persist, "active_effects[0].duration"), number(pig, "active_effects[0].duration")
			persistHSprint := number(persist, "HurtTime")
			pigAgeSprint := number(pig, "Age")
			// A completed 6000-tick sprint gives the idle roll a
			// ~99.9% chance to remove the ordinary zombie, not certainty.
			beforeSprint := clock()
			sendCommand(t, pw, "tick sprint 6000")
			lines = capture.wait(t, "completed 6000-tick sprint", 240*time.Second, copperSprintReport)
			consume(lines)
			afterSprint := clock()
			sprintTicks := int(afterSprint - beforeSprint)
			persistHEnd := waitNumber(persist, "HurtTime", persistHSprint-sprintTicks)
			pigAgeEnd := waitNumber(pig, "Age", pigAgeSprint+sprintTicks)
			p2, a2 := number(persist, "active_effects[0].duration"), number(pig, "active_effects[0].duration")
			t.Logf("completed sprint clock=%d->%d persistent HurtTime=%d->%d pig Age=%d->%d effects persistent=%d->%d pig=%d->%d", beforeSprint, afterSprint, persistHSprint, persistHEnd, pigAgeSprint, pigAgeEnd, p1, p2, a1, a2)
			if afterSprint-beforeSprint < 6000 || p1-p2 < 6000 || a1-a2 < 6000 {
				t.Fatalf("sprint clock or effect durations advanced by less than 6000")
			}
			if n := count("@e[type=minecraft:zombie,nbt={PersistenceRequired:0b}]"); n != 0 {
				t.Fatalf("idle zombie survived 6000 sprinted ticks at >32 blocks")
			}
			if n := count("@e[type=minecraft:zombie]"); n != 1 {
				t.Fatalf("post-sprint zombies = %d, want 1 (persistent only)", n)
			}
			if n := count("@e[type=minecraft:pig]"); n != 1 {
				t.Fatalf("post-sprint pigs = %d, want 1", n)
			}
			expect("if entity @e[tag=despPersist] unless entity @e[tag=despIdle]", "DESPIDLERESULT")
			t.Log("post-sprint counts: nonpersistent zombies=0, zombies=1 (persistent only), pigs=1")

			// Peaceful purge must beat persistence, while the pig lives.
			command("difficulty peaceful")
			expect("if entity @e[tag=despPersist] if entity @e[tag=despPig]", "DESPPEACEFROZEN")
			step(1)
			pigAgePeace := waitNumber(pig, "Age", pigAgeEnd+1)
			if a3 := number(pig, "active_effects[0].duration"); a3 != a2-1 {
				t.Fatalf("peaceful pig effect duration: %d -> %d", a2, a3)
			}
			t.Logf("peaceful frozen persistent present; pig Age=%d->%d before counts", pigAgeEnd, pigAgePeace)
			if n := count("@e[type=minecraft:zombie]"); n != 0 {
				t.Fatalf("peaceful zombies = %d, want 0 (purge beats persistence)", n)
			}
			if n := count("@e[type=minecraft:pig]"); n != 1 {
				t.Fatalf("peaceful pigs = %d, want 1", n)
			}
			t.Log("peaceful counts after pig frame: zombies=0, pigs=1")
			command("difficulty normal")
		})
	}
}
