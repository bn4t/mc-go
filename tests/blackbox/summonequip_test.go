package blackbox

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

// equipSegRe marks slot-segment starts inside a flattened
// `data get entity @s equipment` reply: a slot key followed by its
// `count` or (component-carrying stacks) `components` subkey. The
// count and item id are then found inside the segment — flattened
// SNBT glues keys with no separators, so everything must key off
// segment boundaries.
var equipSegRe = regexp.MustCompile(`(mainhand|offhand|head|chest|legs|feet|body|saddle)(?:count\d|components)`)
var equipCountRe = regexp.MustCompile(`count(\d+)`)
var equipIDRe = regexp.MustCompile(`idminecraft:([a-z0-9_.]+)`)

// Empty equipment and absent flags produce no data reply inside
// execute as. Check the full sample size before each fork and drain
// the query through its command receipt instead of timing a scan.
func summonFieldRows(t *testing.T, d *combatClock, typ, key string, n int) []string {
	t.Helper()
	args := d.command("execute if entity @e[type=minecraft:"+typ+"]", "commands.execute.conditional.pass_count")
	if len(args) != 1 || args[0] != int32(n) {
		t.Fatalf("%s %s got population %v, expected %d", typ, key, args, n)
	}
	var lines []string
	for _, f := range d.capture("execute as @e[type=minecraft:" + typ + "] run data get entity @s " + key) {
		if f.ID != server.IDPlaySystemChatCB {
			continue
		}
		switch k := chatKey(f.Data); k {
		case "commands.data.entity.query":
			lines = append(lines, chatTextBlackbox(t, f.Data))
		case "arguments.nbtpath.nothing_found":
			lines = append(lines, "")
		default:
			t.Fatalf("%s %s returned %q", typ, key, k)
		}
	}
	if len(lines) > n {
		t.Fatalf("%s %s got %d results for only %d entities", typ, key, len(lines), n)
	}
	return lines
}

func equipScan(t *testing.T, d *combatClock, typ string, n int) map[string]map[string]int {
	t.Helper()
	for i := 0; i < n; i++ {
		cmd := "summon minecraft:" + typ + " " + itoaF(3.5+float64(i%10)) + " -59 " + itoaF(4.5+float64(i/10))
		d.command(cmd, "commands.summon.success")
	}
	out := map[string]map[string]int{}
	for _, ln := range summonFieldRows(t, d, typ, "equipment", n) {
		idx := equipSegRe.FindAllStringSubmatchIndex(ln, -1)
		for i, m := range idx {
			end := len(ln)
			if i+1 < len(idx) {
				end = idx[i+1][0]
			}
			seg := ln[m[0]:end]
			cnt := 1
			if cm := equipCountRe.FindStringSubmatch(seg); cm != nil {
				cnt, _ = strconv.Atoi(cm[1])
			}
			idm := equipIDRe.FindStringSubmatch(seg)
			if idm == nil {
				continue
			}
			slot, item := ln[m[2]:m[3]], idm[1]
			if out[slot] == nil {
				out[slot] = map[string]int{}
			}
			out[slot][item] += cnt
		}
	}
	return out
}

func itoaF(f float64) string {
	return strconv.FormatFloat(f, 'f', 1, 64)
}

// flagScan counts entities of typ whose scalar NBT key reads 1b.
func flagScan(t *testing.T, d *combatClock, typ, key string, total int) int {
	t.Helper()
	n := 0
	for _, ln := range summonFieldRows(t, d, typ, key, total) {
		if strings.HasSuffix(ln, "1b") {
			n++
		}
	}
	return n
}

// finalizeSpawn equipment on /summon. Vanilla's generic armor cascade
// is gated by specialMultiplier=0 on a fresh flat world (effective
// difficulty id·0.75 < 2), so zombies/skeletons never wear armor and
// nothing rolls enchantments; the unconditional rolls carry the
// signal: piglin 50% crossbow + per-slot 10% gold armor, drowned ~6%
// trident / ~4% rod / 3% offhand nautilus, pillager always crossbow,
// skeleton always bow.
func TestSummonEquipmentParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel("P", 4)
	})
	defer targets.cleanup()

	type row map[string]map[string]int
	type result struct {
		piglin, drowned, zombie, pillager, skeleton row
		babies, lefties                             int
	}
	run := func(addr string) result {
		var r result
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		c := compactSaveOpen(t, ctx, addr, 776, "P")
		defer c.Close()
		d := &combatClock{t: t, peer: c}
		d.freezeAt(2, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
		d.command("kill @e[type=!minecraft:player]", "")
		d.command("time set 6000", "commands.time.set.absolute")

		// A tagged summon skips spawn equipment rolls. Keep all bare
		// summons in the same frozen world tick to exclude conversion.
		r.piglin = equipScan(t, d, "piglin", 40)
		r.babies = flagScan(t, d, "piglin", "IsBaby", 40)
		r.drowned = equipScan(t, d, "drowned", 48)
		r.zombie = equipScan(t, d, "zombie", 30)
		r.pillager = equipScan(t, d, "pillager", 60)
		r.skeleton = equipScan(t, d, "skeleton", 10)
		r.lefties = flagScan(t, d, "zombie", "LeftHanded", 30)
		if d.now() != d.age {
			t.Fatal("world advanced during summon queries")
		}
		return r
	}

	van := run(targets.vanilla)
	mc := run(targets.mcgo)
	t.Logf("van %+v", van)
	t.Logf("mc  %+v", mc)

	for name, r := range map[string]result{"vanilla": van, "mc-go": mc} {
		// Piglin: 20% baby roll gates everything — each adult gets a
		// weapon (~50% crossbow, 5% spear), each adult armor slot 10%.
		cb := r.piglin["mainhand"]["crossbow"]
		sword := r.piglin["mainhand"]["golden_sword"]
		spear := r.piglin["mainhand"]["golden_spear"]
		weapons := cb + sword + spear
		if weapons+r.babies != 40 {
			t.Errorf("%s armed piglins=%d and babies=%d, expected 40", name, weapons, r.babies)
		}
		if weapons < 22 || weapons > 40 {
			t.Errorf("%s piglin weapons=%d (%d/%d/%d) outside ~80%% band", name, weapons, cb, sword, spear)
		}
		if cb < weapons/4 || cb > 3*weapons/4 {
			t.Errorf("%s piglin crossbows=%d/%d outside ~50%% band", name, cb, weapons)
		}
		gold := 0
		for _, slot := range []string{"head", "chest", "legs", "feet"} {
			for item, n := range r.piglin[slot] {
				if !strings.HasPrefix(item, "golden_") {
					t.Errorf("%s piglin %s rolled non-golden %s", name, slot, item)
				}
				gold += n
			}
		}
		if gold > weapons {
			t.Errorf("%s piglin gold pieces=%d exceeds armed adults=%d", name, gold, weapons)
		}
		// Drowned: ~10% weapon (trident≈rod×1.67), ~3% offhand shell,
		// never armor.
		tri := r.drowned["mainhand"]["trident"]
		rod := r.drowned["mainhand"]["fishing_rod"]
		if tri > 12 || rod > 8 || tri+rod > 14 {
			t.Errorf("%s drowned weapons trident=%d rod=%d outside ~10%% band", name, tri, rod)
		}
		if n := r.drowned["offhand"]["nautilus_shell"]; n > 5 {
			t.Errorf("%s drowned nautilus=%d outside ~3%% band", name, n)
		}
		for _, slot := range []string{"head", "chest", "legs", "feet"} {
			if len(r.drowned[slot]) > 0 {
				t.Errorf("%s drowned rolled armor %v — drowned skips the cascade", name, r.drowned[slot])
			}
		}
		// A fresh world suppresses the armor cascade. Zombies can still
		// roll a rare iron weapon independently of the local difficulty.
		for slot, gear := range r.zombie {
			for item := range gear {
				if slot != "mainhand" || (item != "iron_sword" && item != "iron_spear" && item != "iron_shovel") {
					t.Errorf("%s unexpected zombie gear %s %s", name, slot, item)
				}
			}
		}
		if n := r.pillager["mainhand"]["crossbow"]; n != 60 {
			t.Errorf("%s pillager crossbows=%d/60", name, n)
		}
		// PatrolLeader roll: ~6% of non-patrol spawns get the ominous
		// (white) banner on HEAD.
		if n := r.pillager["head"]["white_banner"]; n > 10 {
			t.Errorf("%s pillager patrol banners=%d outside ~6%% band", name, n)
		}
		for item := range r.pillager["head"] {
			if item != "white_banner" {
				t.Errorf("%s pillager head rolled %s — only white_banner allowed", name, item)
			}
		}
		if n := r.skeleton["mainhand"]["bow"]; n != 10 {
			t.Errorf("%s skeleton bows=%d/10", name, n)
		}

		// Piglin 20% baby roll; zombie-family 5% left-handed roll.
		if r.babies < 2 || r.babies > 16 {
			t.Errorf("%s piglin babies=%d/40 outside ~20%% band", name, r.babies)
		}
		if r.lefties > 8 {
			t.Errorf("%s zombie left-handed=%d/30 outside ~5%% band", name, r.lefties)
		}
	}
}
