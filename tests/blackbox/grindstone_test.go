package blackbox

import (
	"bytes"
	"fmt"
	"maps"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Keep the complete menu and event stream through each receipt.
func grindWait(d *clickDriver, tag string, seen func(usePkt) bool) {
	d.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		for _, p := range d.sink.take() {
			d.foldPkts([]usePkt{p})
			if seen(p) {
				done = true
			}
		}
		d.sink.mu.Lock()
		err := d.sink.err
		d.sink.mu.Unlock()
		if err != nil || d.sawClose {
			d.t.Fatalf("%s %s: window closed=%v read=%v", d.name, tag, d.sawClose, err)
		}
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.t.Fatalf("%s %s: no receipt, window %d/%d cursor=%s menu=%v events=%d", d.name, tag, d.win, d.state, d.snap.carried, d.snap.menu, d.grindSounds)
}

// All actions move a whole stack between an occupied and an empty
// cell, except for the deliberately refused stone. Predict 64 stone
// on the cursor so even an empty or unchanged cursor needs a receipt.
func grindClick(d *clickDriver, tag string, slot int32, result string, refused bool) {
	d.t.Helper()
	win, st := d.win, d.state
	if win <= 0 || len(d.snap.menu) != 39 || d.snap.menu[slot] == "" {
		d.t.Fatalf("%s %s: missing menu %d %v", d.name, tag, win, d.snap.menu)
	}
	menu := maps.Clone(d.snap.menu)
	cursor, sounds := d.snap.carried, d.grindSounds
	if (menu[slot] == "-") == (cursor == "-") {
		d.t.Fatalf("%s %s: slot %d=%s cursor=%s", d.name, tag, slot, menu[slot], cursor)
	}
	if !refused {
		menu[slot], cursor = cursor, menu[slot]
	}
	if slot < 2 {
		menu[2] = result
	}
	if slot == 2 {
		menu[0], menu[1] = "-", "-"
		sounds++
	}
	var b protocol.Buffer
	b.VarInt(win)
	b.VarInt(st)
	b.Short(int16(slot))
	b.Byte(0)
	b.VarInt(0)
	b.VarInt(0) // no slot predictions
	b.Bool(true)
	b.VarInt(1)
	b.VarInt(64)
	b.VarInt(0)
	b.VarInt(0)
	if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	carried := false
	matches := func() bool {
		return d.win == win && (refused || d.state != st) && carried && cursor == d.snap.carried && maps.Equal(menu, d.snap.menu) && sounds == d.grindSounds
	}
	grindWait(d, fmt.Sprintf("%s from %d/%d want slot %d=%s result=%s cursor=%s events=%d", tag, win, st, slot, menu[slot], menu[2], cursor, sounds), func(p usePkt) bool {
		if p.id == server.IDPlaySetCarriedItem {
			r := protocol.NewPacketReader(p.data)
			st, err := readSlotBB(r)
			if err != nil || r.Remaining() != 0 || stackKey(st) != cursor {
				d.t.Fatalf("%s %s: cursor %x want %s", d.name, tag, p.data, cursor)
			}
			carried = true
		}
		return matches()
	})
	if !matches() {
		d.t.Fatalf("%s %s: extra updates: %v, cursor=%s sounds=%d", d.name, tag, d.snap.menu, d.snap.carried, d.grindSounds)
	}
}

// Wait for all of this take's orbs to leave the world before
// sampling XpTotal. A pair of equal samples can precede a pickup.
func grindXP(d *clickDriver) int {
	d.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; {
		sendCommand(d.t, d.pw, "execute if entity @e[type=minecraft:experience_orb]")
		empty := false
		grindWait(d, "orb census", func(p usePkt) bool {
			if p.id != server.IDPlaySystemChatCB {
				return false
			}
			key, _, ok := componentArgs(":" + string(p.data))
			if !ok {
				return false
			}
			empty = key == "commands.execute.conditional.fail"
			return empty || key == "commands.execute.conditional.pass_count"
		})
		if empty {
			break
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("%s: uncollected grindstone orbs", d.name)
		}
		time.Sleep(80 * time.Millisecond)
	}
	sendCommand(d.t, d.pw, "data get entity @s XpTotal")
	var total int
	grindWait(d, "XpTotal", func(p usePkt) bool {
		if p.id != server.IDPlaySystemChatCB {
			return false
		}
		key, args, ok := componentArgs(":" + string(p.data))
		if !ok || key != "commands.data.entity.query" || len(args) != 2 {
			return false
		}
		v, err := strconv.Atoi(mobKBComponentTextBB(args[1]))
		if err != nil || v < 0 {
			d.t.Fatalf("%s: invalid XpTotal %v", d.name, args[1])
		}
		total = v
		return true
	})
	return total
}

// TestGrindstoneParity pins the measured 26.2 grindstone behaviour.
// Inputs take only a damageable item or one carrying enchantments.
// A plain stone stays on the cursor. Two singly enchanted sticks
// can enter separately and merge into a plain two-stack.
// A lone enchanted item grinds to the same item minus non-curse
// enchantments. A drained enchanted_book turns into a book. A pair
// of the same damageable item merges remaining durability plus 5% of
// max. Taking pays getExperienceAmount XP — i3=ceil(x/2) plus a
// random [0,i3) — as orbs at the block, and sounds event 1042.
func TestGrindstoneParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("GrinV", "GrinM"),
	}, nil)

	run := func(addr, name string) (map[string]string, map[string]int) {
		d := newClickDriverOn(t, addr, name, "minecraft:grindstone", 15, [][2]string{
			{"hotbar.0", `minecraft:diamond_pickaxe[minecraft:enchantments={sharpness:5,unbreaking:3}] 1`},
			{"hotbar.1", `minecraft:diamond_pickaxe[minecraft:enchantments={binding_curse:1,sharpness:5}] 1`},
			{"hotbar.2", `minecraft:enchanted_book[minecraft:stored_enchantments={fortune:3}] 1`},
			{"hotbar.3", `minecraft:iron_pickaxe[minecraft:damage=200] 1`},
			{"hotbar.4", `minecraft:iron_pickaxe[minecraft:damage=200] 1`},
			{"hotbar.5", `minecraft:stone 2`},
			{"hotbar.6", `minecraft:stick[minecraft:enchantments={knockback:1}] 2`},
			{"hotbar.7", `minecraft:wooden_pickaxe 1`},
			{"hotbar.8", `minecraft:iron_pickaxe[minecraft:damage=100] 1`},
			{"inventory.0", `minecraft:diamond_pickaxe[minecraft:enchantments={sharpness:5},minecraft:damage=100,minecraft:custom_name='{"text":"APick"}',minecraft:repair_cost=20] 1`},
			{"inventory.1", `minecraft:stick[minecraft:enchantments={knockback:1}] 1`},
			{"inventory.2", `minecraft:stick[minecraft:enchantments={knockback:1}] 1`},
		}, nil)
		var use protocol.Buffer
		use.Int(1042)
		use.Position(d.stationX, -61, 0)
		use.Int(0)
		use.Bool(false)
		d.observe = func(p usePkt) {
			if p.id != server.IDPlayLevelEvent {
				return
			}
			if id, err := protocol.NewPacketReader(p.data).Int(); err == nil && id == 1042 && !bytes.Equal(p.data, use.Bytes()) {
				t.Fatalf("%s grindstone use %x, want %x", name, p.data, use.Bytes())
			}
		}
		ev := map[string]string{}
		xps := map[string]int{}
		// Grindstone orbs spawn at the block's center — inside the
		// block's own collision shape — and on both servers they can
		// never move out; they only pay when a player touches them.
		// Stand on the block so each take's orbs pay on spawn.
		sendCommand(t, d.pw, fmt.Sprintf("tp @s %d.5 -60 0.5", d.stationX))
		grindWait(d, "on grindstone", func(p usePkt) bool {
			if p.id != server.IDPlaySyncPos {
				return false
			}
			r := protocol.NewPacketReader(p.data)
			_, a := r.VarInt()
			x, b := r.Double()
			y, c := r.Double()
			z, e := r.Double()
			return a == nil && b == nil && c == nil && e == nil && x == float64(d.stationX)+0.5 && y == -60 && z == 0.5
		})
		xp0 := grindXP(d)
		click := func(tag string, slot int32) { t.Helper(); grindClick(d, tag, slot, "-", false) }
		step := func(tag string) {
			ev[tag] = fmt.Sprintf("menu=%v|car=%q|grind=%d", d.snap.menu, d.snap.carried, d.grindSounds)
		}
		take := func(tag string) {
			t.Helper()
			click(tag, 2)
			step(tag)
			xp := grindXP(d)
			xps[tag] = xp - xp0
			xp0 = xp
		}
		// hotbar.i sits at menu slot 30+i (3 container + 27 main);
		// inventory.i at menu slot 3+i. Taken results park at
		// distinct main slots 29,28,... so they never swap-chain.
		click("p1", 30)
		grindClick(d, "i1", 0, "966#1", false)
		step("single")
		take("take1")
		click("out1", 29)

		click("p2", 31)
		grindClick(d, "i2", 0, "966#1[rc1][e2:1]", false)
		step("curse")
		take("take2")
		click("out2", 28)

		click("p3", 32)
		grindClick(d, "i3", 0, "1058#1", false)
		step("book")
		take("take3")
		click("out3", 27)

		click("p4", 33)
		click("i4", 0)
		click("p5", 34)
		grindClick(d, "i5", 1, "961#1[d138]", false)
		step("pair")
		take("take4")
		click("out4", 26)

		// mayPlace refuses the stone: it stays on the cursor and the
		// input stays empty. An enchanted stick 2-stack enters
		// (hasAnyEnchantments) but a count>1 input never produces
		// output.
		click("p6", 35)
		grindClick(d, "i6", 0, "-", true)
		step("refused")
		if d.snap.carried != "1#2" {
			t.Fatalf("%s: stone carried=%s want it refused back: %v", name, d.snap.carried, d.snap.menu)
		}
		click("drop6", 35)
		click("p7", 36)
		click("i7", 0)
		step("count2")
		click("back7", 0)
		click("drop7", 36)

		// Two enchanted sticks merge through the non-damageable
		// branch: same id, stackable, matching components -> count-2
		// with every enchantment stripped.
		click("ps1", 4)
		grindClick(d, "is1", 0, "974#1", false)
		click("ps2", 5)
		grindClick(d, "is2", 1, "974#2", false)
		step("sticks")
		take("take5")
		click("out5", 25)

		// An unenchanted damaged item enters (damageable) but has
		// nothing to strip.
		click("p8", 38)
		click("i8", 0)
		step("noench")
		click("back8", 0)
		click("drop8", 38)

		// Named+damaged+repair_cost pick: enchants strip, name and
		// damage stay, and the folded repair_cost drops to absent.
		click("p9", 3)
		grindClick(d, "i9", 0, `966#1[d100][n"{\"text\":\"APick\"}"]`, false)
		step("named")
		take("take6")
		click("out6", 24)

		// Mismatched ids never merge.
		click("p10", 37)
		click("i10", 0)
		click("p11", 29)
		click("i11", 1)
		step("mismatch")
		return ev, xps
	}

	want, wx := run(tg.vanilla, "GrinV")
	got, gx := run(tg.mcgo, "GrinM")
	for tag, w := range want {
		if got[tag] != w {
			t.Errorf("step %s:\n  vanilla %s\n  mc-go   %s", tag, w, got[tag])
		}
	}
	// The XP payout is randomized: i3=ceil(x/2) plus a draw in [0,i3).
	// sharp5+unb3=66 -> [33,65], curse+sharp5=45 -> [23,45],
	// fortune3=33 -> [17,33], plain tools=0, two knockback1=10
	// -> [5,9], sharp5=45 -> [23,45].
	for _, tc := range []struct {
		key    string
		lo, hi int
	}{
		{"take1", 33, 65},
		{"take2", 23, 45},
		{"take3", 17, 33},
		{"take4", 0, 0}, {"take5", 5, 9}, {"take6", 23, 45},
	} {
		for side, xps := range map[string]map[string]int{"vanilla": wx, "mc-go": gx} {
			v, ok := xps[tc.key]
			if !ok || v < tc.lo || v > tc.hi {
				t.Errorf("%s %s: xp delta %v out of [%v,%v]", side, tc.key, v, tc.lo, tc.hi)
			}
		}
	}
}
