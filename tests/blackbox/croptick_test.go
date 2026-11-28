package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

// TestCropGrowthParity drives the random-tick crop family end to end:
// probes are planted with random ticks disabled and the world frozen.
// Both servers then run the same measured tick window at high random-tick
// speed before each probe is read back with `execute if block`. The test
// checks the expected converged states, not random draw order or wall time.
func TestCropGrowthParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		// The probe strip spans chunks 1-6; the player sits at chunk 3,
		// so distance 3 covers every probe while keeping the saturated
		// tick loop cheap on both servers (hits per cell = elapsed
		// ticks, and slow ticks are the bottleneck here).
		"simulation-distance":            "3",
		"command-spam-threshold-seconds": "0",
	}, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, func(s *server.Server) {
		s.SimulationDistance = 3
	})
	defer targets.cleanup()

	setup := []string{
		`gamerule random_tick_speed 0`,
		`tick freeze`,
		`gamerule advance_weather false`,
		`weather clear`,
		// Wheat on watered farmland -> age 7, moisture pinned at 7.
		`setblock 30 -61 44 minecraft:farmland`,
		`setblock 31 -61 44 minecraft:water`,
		`setblock 30 -60 44 minecraft:wheat[age=0]`,
		// Wheat on dry farmland -> still reaches 7; farmland stays at 0
		// because the crop above maintains it. x=25 keeps its farmland
		// water box clear of the probe water at x=31 and sits outside
		// the roof slab (a roof edge leak still lights vanilla crops one
		// cell in, while mc-go reads any overhead cap as dark).
		`setblock 25 -61 44 minecraft:farmland`,
		`setblock 25 -60 44 minecraft:wheat[age=0]`,
		// Bare dry farmland behind a stone moat reverts to dirt and
		// stays dirt (no grass neighbor can reach it).
		`fill 39 -61 43 41 -61 45 minecraft:stone`,
		`setblock 40 -61 44 minecraft:farmland`,
		// Covered wheat never grows. A single cap is not enough for
		// vanilla: sky light leaks in sideways, so the roof has to extend
		// 7+ cells past the crop to pull brightness below 9. The same slab
		// also roofs the nether wart probe, which ignores light anyway.
		`setblock 44 -61 44 minecraft:farmland`,
		`setblock 44 -60 44 minecraft:wheat[age=0]`,
		`fill 36 -59 36 52 -59 52 minecraft:stone`,
		// Nether wart grows in the dark.
		`setblock 48 -61 44 minecraft:soul_sand`,
		`setblock 48 -60 44 minecraft:nether_wart[age=0]`,
		// Cocoa on a jungle log grows without a light check.
		`setblock 52 -60 45 minecraft:jungle_log`,
		`setblock 52 -60 44 minecraft:cocoa[facing=south,age=0]`,
		// Sweet berry bush on dirt, lit and shaded variants.
		`setblock 56 -61 44 minecraft:dirt`,
		`setblock 56 -60 44 minecraft:sweet_berry_bush[age=0]`,
		`setblock 60 -61 44 minecraft:dirt`,
		`setblock 60 -60 44 minecraft:sweet_berry_bush[age=0]`,
		`setblock 60 -59 44 minecraft:stone`,
		// A maxed melon stem fruits onto the one dirt-supported side.
		`setblock 64 -61 44 minecraft:farmland`,
		`setblock 64 -60 44 minecraft:melon_stem[age=7]`,
		`setblock 63 -61 44 minecraft:stone`,
		`setblock 65 -61 44 minecraft:stone`,
		`setblock 64 -61 45 minecraft:stone`,
		`setblock 64 -61 43 minecraft:dirt`,
		`setblock 68 -61 44 minecraft:farmland`,
		`setblock 68 -60 44 minecraft:pumpkin_stem[age=7]`,
		`setblock 67 -61 44 minecraft:stone`,
		`setblock 69 -61 44 minecraft:stone`,
		`setblock 68 -61 45 minecraft:stone`,
		`setblock 68 -61 43 minecraft:dirt`,
		// Pitcher crop grows into its own upper half.
		`setblock 72 -61 44 minecraft:farmland`,
		`setblock 72 -60 44 minecraft:pitcher_crop[age=0,half=lower]`,
		// The remaining crops on hydrated and dry farmland.
		`setblock 76 -61 44 minecraft:farmland`,
		`setblock 77 -61 44 minecraft:water`,
		`setblock 76 -60 44 minecraft:beetroots[age=0]`,
		`setblock 80 -60 44 minecraft:carrots[age=0]`,
		`setblock 80 -61 44 minecraft:farmland`,
		`setblock 84 -61 44 minecraft:farmland`,
		`setblock 84 -60 44 minecraft:potatoes[age=0]`,
		`setblock 88 -61 44 minecraft:farmland`,
		`setblock 88 -60 44 minecraft:torchflower_crop[age=0]`,
		// Turf spread: dirt raised one block into the air layer still
		// converts when a grass neighbor can reach it.
		`setblock 20 -60 44 minecraft:dirt`,
		// Shaded turf dies back to dirt.
		`setblock 96 -61 44 minecraft:grass_block`,
		`setblock 96 -60 44 minecraft:stone`,
		// Nylium under cover reverts to netherrack.
		`setblock 100 -61 44 minecraft:crimson_nylium`,
		`setblock 100 -60 44 minecraft:stone`,
		// A control grass block in the open keeps its turf.
		`setblock 104 -61 44 minecraft:grass_block`,
	}

	probes := []struct{ name, spec string }{
		{"wet wheat reaches 7", "30 -60 44 minecraft:wheat[age=7]"},
		{"wet farmland pins moisture 7", "30 -61 44 minecraft:farmland[moisture=7]"},
		{"dry wheat reaches 7", "25 -60 44 minecraft:wheat[age=7]"},
		{"dry farmland stays 0 under crop", "25 -61 44 minecraft:farmland[moisture=0]"},
		{"bare dry farmland reverts to dirt", "40 -61 44 minecraft:dirt"},
		{"covered wheat stays 0", "44 -60 44 minecraft:wheat[age=0]"},
		{"nether wart reaches 3 in dark", "48 -60 44 minecraft:nether_wart[age=3]"},
		{"cocoa reaches 2", "52 -60 44 minecraft:cocoa[facing=south,age=2]"},
		{"berry bush reaches 3", "56 -60 44 minecraft:sweet_berry_bush[age=3]"},
		{"shaded berry stays 0", "60 -60 44 minecraft:sweet_berry_bush[age=0]"},
		{"melon stem attaches north", "64 -60 44 minecraft:attached_melon_stem[facing=north]"},
		{"melon fruit lands on dirt", "64 -60 43 minecraft:melon"},
		{"pumpkin stem attaches north", "68 -60 44 minecraft:attached_pumpkin_stem[facing=north]"},
		{"pumpkin fruit lands on dirt", "68 -60 43 minecraft:pumpkin"},
		{"pitcher lower reaches 4", "72 -60 44 minecraft:pitcher_crop[age=4,half=lower]"},
		{"pitcher upper appears at 4", "72 -59 44 minecraft:pitcher_crop[age=4,half=upper]"},
		{"beetroots reach 3", "76 -60 44 minecraft:beetroots[age=3]"},
		{"carrots reach 7", "80 -60 44 minecraft:carrots[age=7]"},
		{"potatoes reach 7", "84 -60 44 minecraft:potatoes[age=7]"},
		// Vanilla matures the crop into the torchflower flower (AGE_1
		// tops out at 1 while getMaxAge is 2).
		{"torchflower crop matures", "88 -60 44 minecraft:torchflower"},
		{"raised dirt grassifies", "20 -60 44 minecraft:grass_block"},
		{"shaded grass reverts to dirt", "96 -61 44 minecraft:dirt"},
		{"shaded nylium reverts", "100 -61 44 minecraft:netherrack"},
		{"open grass keeps turf", "104 -61 44 minecraft:grass_block"},
	}

	run := func(name, addr string) []string {
		c, pr, pw := joinPlayQuiet(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(60 * time.Second))
		drainToJoinBlackbox(t, name, pr)
		awaitPlayReadyBlackbox(t, name, c, pr, pw)
		sendClientInformation(t, pw)
		drain := newChatSinkResolvedTP(pr, pw)
		drain.mu.Lock()
		drain.cap = 1 << 20
		drain.mu.Unlock()
		sink := &copperCapture{sink: drain}
		for _, cmd := range setup[:2] {
			sendCommand(t, pw, cmd)
		}
		sendCommand(t, pw, `tp @s 62.5 -60 44.5`)

		// Place only after the whole probe strip is resident. Setup at the
		// spawn position can leave distant setblock commands unapplied.
		deadline := time.Now().Add(60 * time.Second)
		for attempt := 0; ; attempt++ {
			for cx := 1; cx <= 6; cx++ {
				for cz := 2; cz <= 3; cz++ {
					sendCommand(t, pw, fmt.Sprintf("execute if loaded %d -60 %d run say CROPLOAD%dX%d", cx*16+8, cz*16+8, cx, cz))
				}
			}
			end := fmt.Sprintf("CROPLOADED%d", attempt)
			sendCommand(t, pw, "say "+end)
			lines := sink.wait(t, name+" crop columns", 30*time.Second, func(line string) bool {
				return copperSaid(line, end)
			})
			var missing []string
			for cx := 1; cx <= 6; cx++ {
				for cz := 2; cz <= 3; cz++ {
					if !structureSaidBB(lines, fmt.Sprintf("CROPLOAD%dX%d", cx, cz)) {
						missing = append(missing, fmt.Sprintf("%d,%d", cx, cz))
					}
				}
			}
			if len(missing) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: crop columns not loaded: %v", name, missing)
			}
			time.Sleep(100 * time.Millisecond)
		}
		var initial []string
		for _, cmd := range setup[2:] {
			sendCommand(t, pw, cmd)
			if spec, ok := strings.CutPrefix(cmd, "setblock "); ok {
				initial = append(initial, spec)
			}
		}
		sendCommand(t, pw, `gamerule random_tick_speed 4096`)
		for i, spec := range initial {
			sendCommand(t, pw, fmt.Sprintf("execute if block %s run say CROPINIT%d", spec, i))
		}
		sendCommand(t, pw, `execute if entity @s[x=62.5,y=-60,z=44.5,distance=..0.01] run say CROPPOS`)
		sendCommand(t, pw, "gamerule random_tick_speed")
		sendCommand(t, pw, "tick query")
		sendCommand(t, pw, "say CROPREADY")
		lines := sink.wait(t, name+" crop setup", 30*time.Second, func(line string) bool {
			return copperSaid(line, "CROPREADY")
		})
		for i, spec := range initial {
			if !structureSaidBB(lines, fmt.Sprintf("CROPINIT%d", i)) {
				t.Fatalf("%s: missing initial crop state %s", name, spec)
			}
		}
		if !structureSaidBB(lines, "CROPPOS") {
			t.Fatalf("%s: crop player position not established", name)
		}
		rule, frozen := false, false
		for _, line := range lines {
			if !strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
				continue
			}
			key, args, ok := componentArgs(line)
			if ok {
				rule = rule || key == "commands.gamerule.query" && len(args) == 2 && args[0] == "random_tick_speed" && args[1] == "4096"
				frozen = frozen || key == "commands.tick.status.frozen"
			}
		}
		if !rule || !frozen {
			t.Fatalf("%s: crop setup speed or frozen state missing: rule=%v frozen=%v", name, rule, frozen)
		}
		t.Logf("%s: verified %d initial crop states, player position, rule and frozen state", name, len(initial))

		// A 45-second window advanced 901 vanilla ticks but only 96 mc-go
		// ticks in the measured run. Give both legs five completed 101-tick
		// windows; actual draws remain random and may still vary by seed.
		for i := 0; i < 5; i++ {
			copperSprintTicks(t, pw, sink, 100)
		}

		var out []string
		for i, p := range probes {
			yes, no, end := fmt.Sprintf("CROPYES%d", i), fmt.Sprintf("CROPNO%d", i), fmt.Sprintf("CROPEND%d", i)
			sendCommand(t, pw, fmt.Sprintf("execute if block %s run say %s", p.spec, yes))
			sendCommand(t, pw, fmt.Sprintf("execute unless block %s run say %s", p.spec, no))
			sendCommand(t, pw, "say "+end)
			lines := sink.wait(t, name+" crop probe "+p.name, 30*time.Second, func(line string) bool {
				return copperSaid(line, end)
			})
			hit, miss := structureSaidBB(lines, yes), structureSaidBB(lines, no)
			if hit == miss {
				t.Fatalf("%s: crop probe %q returned hit=%v miss=%v", name, p.name, hit, miss)
			}
			if hit {
				out = append(out, "hit")
			} else {
				out = append(out, "miss")
			}
		}
		return out
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	for i, p := range probes {
		t.Logf("%-34s vanilla=%s mcgo=%s", p.name, want[i], got[i])
		if want[i] != "hit" || got[i] != "hit" {
			t.Errorf("probe %q: vanilla %s, mc-go %s; each should hit", p.name, want[i], got[i])
		}
	}
}
