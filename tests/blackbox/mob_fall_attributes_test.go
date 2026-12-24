package blackbox

import (
	"fmt"
	"testing"
)

func TestMobFallAttributesParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("MobFall")}, nil)
	defer targets.cleanup()
	cases := []struct {
		name, block string
		commands    []string
		health      float64
	}{
		{"safe", "stone", []string{"attribute %s minecraft:safe_fall_distance base set 6"}, 13},
		{"multiplier", "stone", []string{"attribute %s minecraft:fall_damage_multiplier base set 0.5"}, 15},
		{"jump_modifier", "stone", []string{"effect give %s minecraft:jump_boost 60 1 true", "attribute %s minecraft:safe_fall_distance modifier add minecraft:fall_test 1 add_multiplied_total"}, 17},
		{"hay", "hay_block", nil, 18},
		{"honey", "honey_block", nil, 18},
		{"honey_fractional", "honey_block", []string{"attribute %s minecraft:safe_fall_distance base set 3.5"}, 19},
		{"hay_double", "hay_block", []string{"attribute %s minecraft:fall_damage_multiplier base set 2"}, 16},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			conn, pr, pw := joinPlayBlackbox(t, target.addr, "MobFall")
			defer conn.Close()
			drainToJoinBlackbox(t, target.name, pr)
			awaitPlayReadyBlackbox(t, target.name, conn, pr, pw)
			p := &scheduledProbeBB{t: t, pw: pw, sink: newChatSinkResolvedTP(pr, pw)}
			p.command("tp @s 0 -55 4")
			p.command("tick freeze")
			start := gameTimeOf(t, pw, p.sink)
			p.command("time set 18000")
			p.command("fill -4 -61 -4 28 -45 4 air")
			p.command("fill -4 -62 -4 28 -62 4 stone")

			// Hold every zombie at the same height until all seven landings
			// have their support block and their attribute overrides installed.
			for i, tc := range cases {
				x := i * 4
				tag := "fall_" + tc.name
				selector := "@e[tag=" + tag + ",limit=1]"
				p.command(fmt.Sprintf("fill %d -62 -3 %d -62 3 %s", x-1, x+1, tc.block))
				p.expect(fmt.Sprintf("if block %d -62 0 %s if block %d -61 0 air", x, tc.block, x), tag+"_floor")
				p.command(fmt.Sprintf(`summon zombie %d.5 -48 0.5 {Tags:["%s"],NoGravity:1b,PersistenceRequired:1b}`, x, tag))
				for _, slot := range []string{"armor.head", "armor.chest", "armor.legs", "armor.feet"} {
					sendCommand(t, pw, "item replace entity "+selector+" "+slot+" with air")
				}
				for _, command := range tc.commands {
					sendCommand(t, pw, fmt.Sprintf(command, selector))
				}
				p.expect(fmt.Sprintf("if data entity %s {Health:20.0f,NoGravity:1b,OnGround:0b,Pos:[%d.5d,-48.0d,0.5d]}", selector, x), tag+"_start")
			}
			if got := gameTimeOf(t, pw, p.sink); got != start {
				t.Fatalf("time advanced during setup: %d -> %d", start, got)
			}
			// NoGravity has to survive live simulation, including air travel.
			// Even a short premature descent changes how far the mob can fall.
			p.step(5)
			for _, tc := range cases {
				selector := "@e[tag=fall_" + tc.name + ",limit=1]"
				_, y, _, ok := dataGetPos(t, p.sink, pw, selector)
				dy := nbtFloatOf(t, p.sink, pw, selector, "Motion[1]")
				if !ok || y != -48 || dy != 0 {
					t.Errorf("%s while held: height=%g parsed=%t motion magnitude=%g, want -48 and 0", tc.name, y, ok, dy)
				}
				p.command("data merge entity " + selector + " {NoGravity:0b}")
				p.expect("unless data entity "+selector+" {NoGravity:1b}", tc.name+"_released")
			}
			p.step(34)
			for _, tc := range cases {
				selector := "@e[tag=fall_" + tc.name + ",limit=1]"
				p.expect("if data entity "+selector+" {OnGround:1b}", tc.name+"_ground")
				if got := nbtFloatOf(t, p.sink, pw, selector, "Health"); got != tc.health {
					t.Errorf("%s landed with health %g, want %g", tc.name, got, tc.health)
				}
			}
		})
	}
}
