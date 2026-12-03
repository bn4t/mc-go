package blackbox

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// TestMobDrownParity: LivingEntity.baseTick's air block — an eye in
// water (not a bubble column) on a mob that can't breathe under water
// drains airSupply one per tick; at -20 it resets to zero, broadcasts
// entity event 67 and takes 2 drown damage. Measured on the 26.2 jar:
// decreaseAirSupply's oxygen_bonus branch never fires for mobs, so the
// drain is a flat -1/tick and the first hit lands ~320 ticks in (300
// down to -20), repeating every 20 ticks until death.
//
// A swimming pig does NOT drown — FloatGoal's surface bob keeps the
// eye (~0.77 above the feet) past the fluid surface at the ~0.4 bob
// depth. The fixture therefore summons a NoAI pig inside a 5-deep
// walled pool. In the original fixture both servers measured its feet
// at y=-56.5, not on the bed, with its eye in the top water cell.
func TestMobDrownParity(t *testing.T) {
	// The login/configuration deadline is absolute; set the readiness
	// budget before joining, not after the configuration stream is read.
	oldDeadline := clientDeadline
	clientDeadline = 60 * time.Second
	defer func() { clientDeadline = oldDeadline }()
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor("DR")}, nil)
	defer targets.cleanup()

	type read struct {
		dump   string
		air    int64
		health float64
	}
	mid := map[string]read{}
	for _, s := range []struct{ label, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(s.label, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, s.addr, "DR")
			defer c.Close()
			awaitPlayReadyBlackbox(t, s.label, c, pr, pw)
			sendClientInformation(t, pw)
			sink := newChatSinkTP(pr, pw)
			sink.setCaptureLimit(1 << 20)
			collect := func(marker string) []string {
				var lines []string
				deadline := time.Now().Add(15 * time.Second)
				for !structureSaidBB(lines, marker) && time.Now().Before(deadline) {
					lines = append(lines, sink.take()...)
					time.Sleep(10 * time.Millisecond)
				}
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing %s barrier (%s)", marker, sink.health())
				}
				return lines
			}
			sendCommand(t, pw, "gamerule do_mob_spawning false")
			sendCommand(t, pw, "kill @e[type=!minecraft:player]")
			for _, cmd := range []string{
				"fill 9 -61 9 11 -54 9 minecraft:stone",
				"fill 9 -61 11 11 -54 11 minecraft:stone",
				"fill 9 -61 9 9 -54 11 minecraft:stone",
				"fill 11 -61 9 11 -54 11 minecraft:stone",
				// 5-deep column: cells -60..-56.
				"fill 10 -60 10 10 -56 10 minecraft:water",
			} {
				sendCommand(t, pw, cmd)
			}
			const pig = "@e[type=minecraft:pig,limit=1,sort=nearest]"
			sendCommand(t, pw, `summon minecraft:pig 10.5 -56.5 10.5 {NoAI:1b}`)
			readNow := func() read {
				d := dataGetAll(t, sink, pw, pig)
				if d == "" {
					return read{}
				}
				r := read{dump: d}
				var okAir, okHealth bool
				r.air, okAir = snbtInt(t, d, "Air")
				r.health, okHealth = snbtFloat(t, d, "Health")
				if !okAir || !okHealth || math.IsNaN(r.health) || math.IsInf(r.health, 0) {
					t.Fatalf("unreadable pig Air/Health: %q", d)
				}
				return r
			}
			// Seeing the pig is not enough: its decreasing air witnesses an
			// admitted submerged body tick before the world is frozen.
			deadline := time.Now().Add(15 * time.Second)
			var admitted read
			for time.Now().Before(deadline) {
				admitted = readNow()
				if admitted.dump != "" && admitted.air < 300 {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if admitted.dump == "" || admitted.air >= 300 {
				t.Fatalf("pig never showed a submerged body tick: %+v", admitted)
			}
			sendCommand(t, pw, "tick freeze")
			sendCommand(t, pw, "tick query")
			sendCommand(t, pw, "say DROWNFROZENEND")
			frozen := false
			for _, line := range collect("DROWNFROZENEND") {
				key, _, ok := componentArgs(line)
				frozen = frozen || ok && key == "commands.tick.status.frozen"
			}
			if !frozen {
				t.Fatal("tick query did not confirm frozen world")
			}
			initial := readNow()
			if initial.dump == "" || initial.air < 260 || initial.air >= 300 || initial.health != 10 {
				t.Fatalf("unexpected admitted frozen pig: %+v", initial)
			}
			t.Logf("admitted Air=%d Health=%.1f", initial.air, initial.health)

			// Witness the five actual source cells and the enclosing walls,
			// not merely the successful fill commands. Also query the pig's
			// actual eye cell and the original fixture's measured feet.
			geometry := func(phase string) {
				for y := -60; y <= -56; y++ {
					sendCommand(t, pw, fmt.Sprintf("execute if block 10 %d 10 minecraft:water[level=0] if block 9 %d 10 minecraft:stone if block 11 %d 10 minecraft:stone if block 10 %d 9 minecraft:stone if block 10 %d 11 minecraft:stone run say DROWN%s%d", y, y, y, y, y, phase, -y))
				}
				sendCommand(t, pw, "execute if block 10 -61 10 minecraft:grass_block run say DROWN"+phase+"FLOOR")
				sendCommand(t, pw, "execute if block 10 -61 10 minecraft:dirt run say DROWN"+phase+"FLOOR")
				sendCommand(t, pw, "execute as "+pig+" at @s anchored eyes if block ^ ^ ^ minecraft:water run say DROWN"+phase+"EYES")
				sendCommand(t, pw, "execute if entity @e[type=minecraft:pig,x=10.5,y=-56.5,z=10.5,distance=..0.15] run say DROWN"+phase+"FEET")
				sendCommand(t, pw, "say DROWN"+phase+"END")
				lines := collect("DROWN" + phase + "END")
				for y := -60; y <= -56; y++ {
					if !structureSaidBB(lines, fmt.Sprintf("DROWN%s%d", phase, -y)) {
						t.Errorf("%s: water/walls missing at y=%d", phase, y)
					}
				}
				for _, suffix := range []string{"FLOOR", "EYES", "FEET"} {
					if !structureSaidBB(lines, "DROWN"+phase+suffix) {
						t.Errorf("%s: missing %s receipt", phase, suffix)
					}
				}
			}
			geometry("START")
			step := func(n int) {
				before := gameTimeOf(t, pw, sink)
				sendCommand(t, pw, fmt.Sprintf("tick step %d", n))
				deadline := time.Now().Add(time.Duration(n)*150*time.Millisecond + 20*time.Second)
				var after int64
				for time.Now().Before(deadline) {
					after = gameTimeOf(t, pw, sink)
					if after >= before+int64(n) {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				if after-before != int64(n) {
					t.Fatalf("step %d advanced game time %d -> %d", n, before, after)
				}
				t.Logf("step %d: game time %d -> %d", n, before, after)
			}
			step(100)
			mid[s.label] = readNow()
			m := mid[s.label]
			if m.dump == "" {
				t.Fatal("pig unreadable mid-window")
			}
			t.Logf("mid Air=%d Health=%.1f", m.air, m.health)
			if m.air < 150 || m.air > 250 {
				t.Errorf("Air %d outside drain band [150,250] after 100 ticks", m.air)
			}
			if m.health != 10 {
				t.Errorf("mid-window Health %.1f, want 10", m.health)
			}
			geometry("MID")
			// 340 additional ticks after admission is beyond the first
			// damage window even when the original 300 air was full.
			step(240)
			e := readNow()
			if e.dump == "" {
				t.Fatal("pig gone before the drown window")
			}
			t.Logf("end Air=%d Health=%.1f", e.air, e.health)
			if e.air > 0 || e.air < -20 {
				t.Errorf("Air %d outside reset band [-20,0]", e.air)
			}
			if e.health >= 10 || e.health <= 0 {
				t.Errorf("Health %.1f: expected a living pig that took drown damage", e.health)
			}
			geometry("END")
			step(280)
			if d := dataGetAll(t, sink, pw, pig); d != "" {
				t.Errorf("pig still registered after drowning window: %s", d)
			}
			sendCommand(t, pw, "execute unless entity "+pig+" run say DROWNGONE")
			sendCommand(t, pw, "say DROWNDEATHEND")
			if !structureSaidBB(collect("DROWNDEATHEND"), "DROWNGONE") {
				t.Error("pig retirement not confirmed")
			}
		})
	}
	if v, vok := mid["vanilla"]; vok {
		if m, mok := mid["mcgo"]; mok {
			if d := math.Abs(float64(v.air - m.air)); d > 40 {
				t.Errorf("Air divergence vanilla %d vs mc-go %d (>40)", v.air, m.air)
			}
		}
	}
}

// TestAirSupplyRestoreParity: the same block's else arm — an eye out
// of water regenerates airSupply by increaseAirSupply's +4 per tick up
// to getMaxAirSupply (measured on the 26.2 jar: a merged Air:100 on a
// pig on land read back 148 after ~12 ticks, capped at 300 by ~50).
func TestAirSupplyRestoreParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("AR")}, nil)
	defer targets.cleanup()

	air := map[string]int64{}
	for _, s := range []struct{ label, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(s.label, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, s.addr, "AR")
			defer c.Close()
			sendClientInformation(t, pw)
			sink := newChatSink(pr, pw)
			sink.setCaptureLimit(1 << 20)
			time.Sleep(400 * time.Millisecond)
			sendCommand(t, pw, "gamerule do_mob_spawning false")
			sendCommand(t, pw, "kill @e[type=!minecraft:player]")
			cmd := `summon minecraft:pig 10.5 -60 10.5 {NoAI:1b}`
			for attempt := 0; attempt < 5; attempt++ {
				sendCommand(t, pw, cmd)
				time.Sleep(300 * time.Millisecond)
				if d := dataGetAll(t, sink, pw,
					"@e[type=minecraft:pig,limit=1,sort=nearest]"); d != "" {
					break
				}
				if attempt == 4 {
					t.Fatalf("%s: pig summon never landed", s.label)
				}
			}
			sendCommand(t, pw,
				"data merge entity @e[type=minecraft:pig,limit=1,sort=nearest] {Air:100s}")
			time.Sleep(600 * time.Millisecond)
			d := dataGetAll(t, sink, pw,
				"@e[type=minecraft:pig,limit=1,sort=nearest]")
			if d == "" {
				t.Fatalf("%s: pig unreadable after merge", s.label)
			}
			a, ok := snbtInt(t, d, "Air")
			if !ok {
				t.Fatalf("%s: Air unreadable after merge: %q", s.label, d)
			}
			air[s.label] = a
		})
	}
	// Dry land: the else arm regenerates +4/tick from the merged 100 —
	// each leg reads >100 inside ~50 ticks and never past the 300 cap.
	for _, c := range []struct {
		label string
		a     int64
	}{{"vanilla", air["vanilla"]}, {"mcgo", air["mcgo"]}} {
		if c.a <= 100 || c.a > 300 {
			t.Errorf("%s: Air %d after merge on land outside regen band (100,300]", c.label, c.a)
		}
	}
}
