//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

// TestXPOrbDamageParity compares vanilla 26.2 and mc-go on ExperienceOrb
// hurtServer semantics: default Health=5, float truncation, explicit Health=0,
// Invulnerable gates (and bypasses), mob_griefing independence, fire/soul_fire/
// lava/cactus contact, below-world void discard, and 6000-tick age expiry.
func TestXPOrbDamageParity(t *testing.T) {
	const actor = "OrbHurt"
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance":                  "2",
		"command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	run := func(addr string) []float64 {
		c, pr, pw := joinPlayBlackbox(t, addr, actor)
		defer c.Close()
		awaitPlayReadyBlackbox(t, addr, c, pr, pw)
		sink := newChatSinkTP(pr, pw)
		serial := 0
		command := func(cmd string) []string {
			serial++
			receipt := fmt.Sprintf("ORBHURT_BARRIER_%d", serial)
			sendCommand(t, pw, cmd)
			sendCommand(t, pw, "say "+receipt)
			return waitForExactSayBB(t, sink, receipt, 30*time.Second)
		}
		get := func(path string) float64 {
			for _, line := range command("data get entity @e[type=experience_orb,tag=orbhurt,limit=1] " + path) {
				if i := strings.Index(line, "data.entity.query"); i >= 0 {
					return lastNumberSigned(line[:i])
				}
			}
			return -999
		}
		step := func() {
			shulkerStepTicks(t, pw, sink, 1)
		}

		command("gamemode spectator @s")
		command("tick freeze")
		command("setblock 0 69 0 stone")
		command("tp @s 0.5 70 0.5")

		// 1. Default Health=5, fractional 0.25 hits (5 -> 4 -> 3), /data merge Health:0s,
		//    summon Health:0s, and 0-damage discard at Health=0.
		command("kill @e[type=experience_orb]")
		command(`summon experience_orb 2.5 72 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		out := []float64{get("Health")}
		command("damage @e[tag=orbhurt,limit=1] 0.25")
		out = append(out, get("Health"))
		command("damage @e[tag=orbhurt,limit=1] 0.25")
		out = append(out, get("Health"))
		command("data merge entity @e[tag=orbhurt,limit=1] {Health:0s}")
		out = append(out, get("Health"))
		command("damage @e[tag=orbhurt,limit=1] 0")
		out = append(out, get("Health"))

		command(`summon experience_orb 2.5 72 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Health:0s,Value:5s}`)
		out = append(out, get("Health"))
		command("kill @e[tag=orbhurt]")

		// 2. Invulnerable rejects generic/cactus/in_fire, accepts generic_kill.
		command(`summon experience_orb 2.5 72 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Invulnerable:1b,Value:5s}`)
		command("damage @e[tag=orbhurt,limit=1] 1 minecraft:generic")
		command("damage @e[tag=orbhurt,limit=1] 1 minecraft:cactus")
		command("damage @e[tag=orbhurt,limit=1] 1 minecraft:in_fire")
		out = append(out, get("Health"))
		command("damage @e[tag=orbhurt,limit=1] 2 minecraft:generic_kill")
		out = append(out, get("Health"))
		command("kill @e[tag=orbhurt]")

		// 3. Unlike ItemEntity, ExperienceOrb.hurtServer ignores mob_griefing=false.
		command("gamerule mob_griefing false")
		command(`summon zombie 2.5 72 2.5 {Tags:["orbmob"],NoAI:1b,NoGravity:1b,Silent:1b}`)
		command(`summon experience_orb 2.5 72 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		command("damage @e[tag=orbhurt,limit=1] 1 minecraft:mob_attack by @e[tag=orbmob,limit=1]")
		out = append(out, get("Health"))
		command("kill @e[tag=orbhurt]")
		command("kill @e[tag=orbmob]")
		command("gamerule mob_griefing true")

		// 4. Fire block: step 1 -> 4 (in_fire 1 + ignite 160), step 2 -> 2 (on_fire 1 + in_fire 1).
		command("fill 2 71 -1 7 74 1 air")
		command("setblock 2 71 0 netherrack")
		command("setblock 2 72 0 fire")
		command(`summon experience_orb 2.5 72.25 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		step()
		out = append(out, get("Health"))
		step()
		out = append(out, get("Health"))
		command("kill @e[tag=orbhurt]")
		command("setblock 2 72 0 air")

		// 5. Soul fire block: step 1 -> 3 (in_fire 2).
		command("setblock 3 71 0 soul_soil")
		command("setblock 3 72 0 soul_fire")
		command(`summon experience_orb 3.5 72.25 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		step()
		out = append(out, get("Health"))
		command("kill @e[tag=orbhurt]")
		command("setblock 3 72 0 air")

		// 6. Cactus contact above 15/16 collision shape: 4, 3, 2, 1, then dead.
		command("setblock 4 70 0 stone")
		command("setblock 4 71 0 sand")
		command("setblock 4 72 0 cactus")
		command(`summon experience_orb 4.5 72.95 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		for range 5 {
			step()
			out = append(out, get("Health"))
		}
		command("setblock 4 72 0 air")

		// 7. Lava: step 1 -> 1 (lava 4), step 2 -> dead.
		command("fill 5 71 -1 7 73 1 stone")
		command("setblock 6 72 0 lava")
		command(`summon experience_orb 6.5 72.25 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		step()
		out = append(out, get("Health"))
		command("tp @e[tag=orbhurt,limit=1] 6.5 72.25 0.5")
		step()
		out = append(out, get("Health"))

		// 8. Below-world void discard (Overworld minY-64 = -128): verify present before step, discarded after.
		command(`summon experience_orb 0.5 -128.5 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		out = append(out, get("Health"))
		step()
		out = append(out, get("Health"))

		// 9. Age expiry at 6000 ticks: 5998 -> 5999 (alive), then 6000 (discarded).
		command(`summon experience_orb 0.5 72 0.5 {Tags:["orbhurt"],NoGravity:1b,Motion:[0d,0d,0d],Age:5998s,Value:5s}`)
		step()
		out = append(out, get("Age"))
		step()
		out = append(out, get("Age"))

		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	t.Logf("vanilla %v; mcgo %v", want, got)
	expected := []float64{
		5, 4, 3, 0, -999,
		0,
		5, 3,
		4,
		4, 2,
		3,
		4, 3, 2, 1, -999,
		1, -999,
		5, -999,
		5999, -999,
	}
	if !reflect.DeepEqual(want, expected) {
		t.Errorf("unexpected vanilla baseline: got %v want %v", want, expected)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("experience_orb damage differs: vanilla=%v mcgo=%v", want, got)
	}
}

// TestXPOrbExplosionParity compares vanilla 26.2 and mc-go TNT blast damage
// and radial impulse on open, shielded, and invulnerable experience orbs.
func TestXPOrbExplosionParity(t *testing.T) {
	const actor = "OrbBlast"
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance":                  "2",
		"command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	run := func(addr string) []float64 {
		c, pr, pw := joinPlayBlackbox(t, addr, actor)
		defer c.Close()
		awaitPlayReadyBlackbox(t, addr, c, pr, pw)
		sink := newChatSinkTP(pr, pw)
		serial := 0
		command := func(cmd string) []string {
			serial++
			receipt := fmt.Sprintf("ORBBLAST_BARRIER_%d", serial)
			sendCommand(t, pw, cmd)
			sendCommand(t, pw, "say "+receipt)
			return waitForExactSayBB(t, sink, receipt, 30*time.Second)
		}
		get := func(tag, path string) float64 {
			for _, line := range command("data get entity @e[type=experience_orb,tag=" + tag + ",limit=1] " + path) {
				if i := strings.Index(line, "data.entity.query"); i >= 0 {
					return lastNumberSigned(line[:i])
				}
			}
			return -999
		}

		command("gamemode spectator @s")
		command("tick freeze")
		command("setblock -4 69 0 stone")
		command("tp @s -3.5 70 0.5")
		command("fill 0 70 -2 6 76 2 air")
		command("fill 3 70 -2 3 76 2 stone")
		command(`summon experience_orb 1.5 72 0.5 {Tags:["orb_open"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		command(`summon experience_orb 4.25 72 0.5 {Tags:["orb_shield"],NoGravity:1b,Motion:[0d,0d,0d],Value:5s}`)
		command(`summon experience_orb 2.5 73.5 0.5 {Tags:["orb_invuln"],NoGravity:1b,Invulnerable:1b,Motion:[0d,0d,0d],Value:5s}`)
		if n := get("orb_open", "Health"); n != 5 {
			t.Fatalf("%s open orb missing before blast: %v", addr, n)
		}
		command(`summon tnt 2.5 72 0.5 {fuse:1,explosion_power:1f,Motion:[0d,0d,0d]}`)
		shulkerStepTicks(t, pw, sink, 1)

		push := get("orb_invuln", "Motion[1]")
		if push > 0 {
			push = 1
		}
		return []float64{
			get("orb_open", "Health"),
			get("orb_shield", "Health"),
			get("orb_invuln", "Health"),
			push,
		}
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	t.Logf("vanilla %v; mcgo %v", want, got)
	if !reflect.DeepEqual(want, []float64{-999, 4, 5, 1}) {
		t.Errorf("unexpected vanilla blast baseline: %v", want)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("experience_orb explosion differs: vanilla=%v mcgo=%v", want, got)
	}
}

// TestXPOrbNativeSaveRestartParity verifies full Vanilla 26.2 -> mc-go ->
// Vanilla 26.2 native entity region persistence for ExperienceOrb counters
// (Health, Age, Value, Count, Fire, Invulnerable, NoGravity, UUID) and live
// post-restart fire/damage continuity.
func TestXPOrbNativeSaveRestartParity(t *testing.T) {
	const target = "@e[type=minecraft:experience_orb,tag=cold_orb,limit=1]"
	h := mobHandoff{name: "OrbHandoff", kind: "experience_orb", tag: "cold_orb"}
	var elapsed int32
	var hit bool
	h.check = func(data map[string]any) {
		t.Helper()
		hp := int16(4)
		if hit {
			hp = 3
		}
		wantAge := int16(120 + elapsed)
		wantFire := int16(4000 - elapsed)
		if data["Age"] != wantAge || data["Health"] != hp || data["Value"] != int16(7) || data["Count"] != int32(3) || data["Fire"] != wantFire {
			t.Fatalf("after %d frames: Age=%#v Health=%#v Value=%#v Count=%#v Fire=%#v, want %d %d 7 3 %d",
				elapsed, data["Age"], data["Health"], data["Value"], data["Count"], data["Fire"],
				wantAge, hp, wantFire)
		}
	}
	h.create = func(p *entityReachProbe) int32 {
		// Switch owner to spectator before spawning so the orb is never
		// pulled or collected during cold join on either server.
		p.command("gamemode spectator @s")
		if err := p.client.Command(`summon experience_orb 8.5 -60 9.5 {Tags:["cold_orb"],NoGravity:1b,Silent:1b,Invulnerable:1b,Motion:[0d,0d,0d],Age:120s,Health:4s,Value:7s,Count:3,Fire:4000s}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "experience_orb", 8.5, -60, 9.5)
		h.check(p.query(id, nil))
		p.step(p.age(), 3)
		elapsed = 3
		return id
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		row := p.query(id, nil)
		age, ok := row["Age"].(int16)
		if !ok || int32(age) < 120+elapsed || age >= 6000 {
			t.Fatalf("%s admission Age=%#v after %d frames", phase, row["Age"], elapsed)
		}
		elapsed = int32(age) - 120
		t.Logf("%s UUID %v after %d frames, age=%v health=%v value=%v count=%v fire=%v",
			phase, row["UUID"], elapsed, row["Age"], row["Health"], row["Value"], row["Count"], row["Fire"])
		h.check(row)
		p.step(p.age(), 5)
		elapsed += 5
		h.check(p.query(id, nil))
		if phase == "vanilla" {
			// Clear invulnerability and advance to the exact Fire%20==0 on_fire hit.
			p.command("data merge entity " + target + " {Invulnerable:0b}")
			if n := (4000 - elapsed) % 20; n != 0 {
				p.step(p.age(), int(n))
				elapsed += n
			}
			h.check(p.query(id, nil))
			p.step(p.age(), 1)
			elapsed++
			hit = true
		}
	}
	h.run(t)
}

var _ = server.IDPlayPlayerLoadedSB
