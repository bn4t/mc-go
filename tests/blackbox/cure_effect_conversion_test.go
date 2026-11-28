package blackbox

import "testing"

// Cure conversion copies effects before the source's final living tick.
// Observe source and replacement separately while world time is frozen so
// a missing effect cannot be confused with an unseen replacement or a later
// expiry. The longer effect also checks the hidden-effect conversion rule.
func TestCureEffectConversionParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("CubeProbe")}, nil)
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			p := newCubeProbe(t, leg.name, leg.addr)
			defer p.c.Close()
			p.command("gamemode creative @s")
			p.command("gamerule do_mob_spawning false")
			p.command("time set night")
			p.command("tp @s 8.5 -60 25")
			p.command("tick freeze")
			p.command(`summon minecraft:zombie_villager 8.5 -60 8.5 {NoAI:1b,NoGravity:1b,ConversionTime:5,active_effects:[{id:'minecraft:speed',duration:12,amplifier:1b,hidden_effect:{duration:20}},{id:'minecraft:glowing',duration:-1},{id:'minecraft:fire_resistance',duration:4},{id:'minecraft:instant_damage',duration:7},{id:'minecraft:night_vision',duration:0}]}`)
			start := p.clock()
			check := func(condition, marker string) {
				t.Helper()
				if !structureSaidBB(p.command("execute "+condition+" run say "+marker), marker) {
					t.Fatalf("%s: missing %s receipt", leg.name, marker)
				}
			}
			source := "@e[type=minecraft:zombie_villager,limit=1]"
			villager := "@e[type=minecraft:villager,limit=1]"
			check(`if data entity `+source+` {active_effects:[{id:"minecraft:strength",duration:5},{id:"minecraft:speed",duration:12,amplifier:1b,hidden_effect:{duration:20}},{id:"minecraft:glowing",duration:-1},{id:"minecraft:fire_resistance",duration:4},{id:"minecraft:instant_damage",duration:7}]} unless entity `+villager, "CUREINITIAL")
			p.step(4)
			check(`if data entity `+source+` {active_effects:[{id:"minecraft:strength",duration:1},{id:"minecraft:speed",duration:8,amplifier:1b,hidden_effect:{duration:16}},{id:"minecraft:glowing",duration:-1},{id:"minecraft:instant_damage",duration:3}]} unless data entity `+source+` {active_effects:[{id:"minecraft:fire_resistance"}]} unless data entity `+source+` {active_effects:[{id:"minecraft:night_vision"}]} unless entity `+villager, "CUREBEFORE")
			p.step(1)
			check(`unless entity `+source+` if data entity `+villager+` {Health:20.0f,active_effects:[{id:"minecraft:strength",duration:1},{id:"minecraft:speed",duration:8,amplifier:1b},{id:"minecraft:glowing",duration:-1},{id:"minecraft:nausea",duration:200},{id:"minecraft:instant_damage",duration:3}]} unless data entity `+villager+` {active_effects:[{id:"minecraft:speed",hidden_effect:{}}]} unless data entity `+villager+` {active_effects:[{id:"minecraft:fire_resistance"}]}`, "CURECONVERTED")
			p.step(1)
			check(`if data entity `+villager+` {Health:14.0f,active_effects:[{id:"minecraft:speed",duration:7,amplifier:1b},{id:"minecraft:glowing",duration:-1},{id:"minecraft:nausea",duration:199},{id:"minecraft:instant_damage",duration:2}]} unless data entity `+villager+` {active_effects:[{id:"minecraft:strength"}]}`, "CUREFIRSTTICK")
			p.step(7)
			check(`if data entity `+villager+` {active_effects:[{id:"minecraft:glowing",duration:-1},{id:"minecraft:nausea",duration:192}]} unless data entity `+villager+` {active_effects:[{id:"minecraft:speed"}]}`, "CUREEXPIRED")
			if got := p.clock() - start; got != 13 {
				t.Fatalf("world advanced %d ticks, want 13", got)
			}

			// Zero-duration instances are still present when conversion
			// preempts their first source tick, but must never pulse.
			p.command(`summon minecraft:zombie_villager 20.5 -60 8.5 {NoAI:1b,NoGravity:1b,ConversionTime:1,active_effects:[{id:'minecraft:instant_damage',duration:0},{id:'minecraft:fire_resistance',duration:0}]}`)
			zeroSource := "@e[type=minecraft:zombie_villager,x=20.5,y=-60,z=8.5,distance=..3,limit=1]"
			zeroVillager := "@e[type=minecraft:villager,x=20.5,y=-60,z=8.5,distance=..3,limit=1]"
			check(`if data entity `+zeroSource+` {Health:20.0f,active_effects:[{id:"minecraft:instant_damage"},{id:"minecraft:fire_resistance"},{id:"minecraft:strength",duration:1}]} unless entity `+zeroVillager, "CUREZEROSOURCE")
			p.step(1)
			check(`unless entity `+zeroSource+` if data entity `+zeroVillager+` {Health:20.0f,active_effects:[{id:"minecraft:instant_damage"},{id:"minecraft:fire_resistance"},{id:"minecraft:strength",duration:1},{id:"minecraft:nausea",duration:200}]}`, "CUREZEROTRANSFER")
			p.step(1)
			check(`if data entity `+zeroVillager+` {Health:20.0f,active_effects:[{id:"minecraft:nausea",duration:199}]} unless data entity `+zeroVillager+` {active_effects:[{id:"minecraft:instant_damage"}]} unless data entity `+zeroVillager+` {active_effects:[{id:"minecraft:fire_resistance"}]} unless data entity `+zeroVillager+` {active_effects:[{id:"minecraft:strength"}]}`, "CUREZEROEXPIRED")
		})
	}
}
