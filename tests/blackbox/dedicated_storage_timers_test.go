//go:build blackbox

package blackbox

import (
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
)

type storageSaveProbe struct {
	root   string
	target string
	cmd    func(string) string
	now    func() int64
	start  int64
	check  func(string, string)
	step   func(int64)
	block  func(int, string)
}

type storageClocks struct {
	cook, fuel int16
	delay      int32
}

func frozenStorageProbe(t *testing.T, c net.Conn, root, target string) storageSaveProbe {
	t.Helper()
	now := dedicatedPauseGameTime(t, c)
	request := int32(222)
	cmd := func(s string) string {
		request++
		return forcedTerrainRCON(t, c, request, s)
	}
	check := func(s, want string) {
		t.Helper()
		if got := cmd(s); got != want {
			t.Fatalf("%s got %q want %q", s, got, want)
		}
	}
	check("tick freeze", "The game is frozen")
	step := func(n int64) {
		t.Helper()
		want := now() + n
		check(fmt.Sprintf("tick step %d", n), fmt.Sprintf("Stepping %d tick(s)", n))
		waitDedicatedGameTime(t, now, want)
	}
	block := func(x int, name string) {
		t.Helper()
		check(fmt.Sprintf("setblock %d 280 8 %s", x, name), fmt.Sprintf("Changed the block at %d, 280, 8", x))
	}

	return storageSaveProbe{root: root, target: target, cmd: cmd, now: now, start: now(), check: check, step: step, block: block}
}

func runStorageSaveProbe(t *testing.T, test func(*testing.T, storageSaveProbe)) {
	t.Helper()
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			// Use the harness's flat void biome. In a normally generated chunk,
			// an unrelated block update can persist the live timers between probes.
			root := filepath.Join(dir, "world")
			c, stop := startDedicatedWorldRCON(t, jar, dir, target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			p := frozenStorageProbe(t, c, root, target)
			check, block := p.check, p.block
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, c, 87, "execute if block 7 280 8 minecraft:air", "Test passed")
			check("execute if block 7 -61 8 minecraft:grass_block", "Test passed")
			waitForcedTerrainReply(t, c, 88, "execute if block 17 280 8 minecraft:air", "Test passed")
			// A loaded column may take several steps to admit block entity ticks.
			// Wait for a real cooldown decrement before placing either subject.
			block(14, "hopper{TransferCooldown:40}")
			deadline := time.Now().Add(40 * time.Second)
			for {
				p.step(1)
				got := p.cmd("data get block 14 280 8 TransferCooldown")
				if got == "14, 280, 8 has the following block data: 39" {
					break
				}
				if time.Now().After(deadline) || got != "14, 280, 8 has the following block data: 40" {
					t.Fatalf("warmup %q", got)
				}
			}
			block(14, "air")
			p.start = p.now()
			test(t, p)
		})
	}
}

func (p storageSaveProbe) machines() {
	p.block(7, "furnace[lit=true]{lit_time_remaining:500s,lit_total_time:1600s,cooking_time_spent:177s,cooking_total_time:200s,Items:[{Slot:0b,id:'minecraft:raw_iron',count:4}]}")
	p.block(11, "hopper{TransferCooldown:100}")
}

func (p storageSaveProbe) flush(t *testing.T, label string, elapsed int64, live, stored storageClocks, inspect func(*testing.T, map[[3]int]map[string]any)) {
	t.Helper()
	p.check("data get block 7 280 8 cooking_time_spent", fmt.Sprintf("7, 280, 8 has the following block data: %ds", live.cook))
	p.check("data get block 7 280 8 lit_time_remaining", fmt.Sprintf("7, 280, 8 has the following block data: %ds", live.fuel))
	p.check("data get block 11 280 8 TransferCooldown", fmt.Sprintf("11, 280, 8 has the following block data: %d", live.delay))

	p.snapshot(t, label, elapsed, func(t *testing.T, m map[[3]int]map[string]any) {
		a, b := m[[3]int{7, 280, 8}], m[[3]int{11, 280, 8}]
		if a["id"] != "minecraft:furnace" || b["id"] != "minecraft:hopper" {
			t.Fatalf("missing furnace or hopper %v %v", a, b)
		}
		if a["cooking_time_spent"] != stored.cook || a["lit_time_remaining"] != stored.fuel || b["TransferCooldown"] != stored.delay {
			t.Fatalf("at %d live %+v, stored %v/%v/%v want %+v", elapsed, live, a["cooking_time_spent"], a["lit_time_remaining"], b["TransferCooldown"], stored)
		}

		inspect(t, m)
	})
}

func (p storageSaveProbe) snapshot(t *testing.T, label string, elapsed int64, inspect func(*testing.T, map[[3]int]map[string]any)) {
	t.Helper()
	before := p.now()
	if before != p.start+elapsed {
		t.Fatalf("%s at %d, want %d", label, before-p.start, elapsed)
	}
	p.check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
	t.Run(label, func(t *testing.T) {
		// Snapshot the completed save before a later command or shutdown can change it.
		copyDir := t.TempDir()
		copyTree(t, p.root, copyDir)
		m := chunkBlockEntitiesByPos(t, copyDir)
		inspect(t, m)
	})
	if p.now() != before {
		t.Fatalf("%s advanced the clock", label)
	}
}

type storageSaveItem struct {
	slot  int8
	id    string
	count int32
}

func checkStorageItems(t *testing.T, be map[string]any, want ...storageSaveItem) {
	t.Helper()
	list, ok := be["Items"].(nbt.List)
	if !ok || len(list.Items) != len(want) {
		t.Fatalf("stored %v want %+v", be, want)
	}
	for i, w := range want {
		it, ok := list.Items[i].(map[string]any)
		if !ok || it["Slot"] != w.slot || it["id"] != "minecraft:"+w.id || it["count"] != w.count {
			t.Fatalf("slot at index %d in %v want %+v", i, be, w)
		}
	}
}

func TestDedicatedStorageTimersParity(t *testing.T) {
	runStorageSaveProbe(t, func(t *testing.T, p storageSaveProbe) {
		p.machines()
		step, block, check := p.step, p.block, p.check
		save := func(label string, elapsed int64, live, stored storageClocks) {
			t.Helper()
			p.flush(t, label, elapsed, live, stored, func(t *testing.T, m map[[3]int]map[string]any) {
				a, b := m[[3]int{7, 280, 8}], m[[3]int{11, 280, 8}]
				contents, ok := b["Items"].(nbt.List)
				if a["lit_total_time"] != int16(1600) || a["cooking_total_time"] != int16(200) || !ok || len(contents.Items) != 0 {
					t.Fatal("unexpected capacity or hopper contents", a, b)
				}
				slots, ok := a["Items"].(nbt.List)
				used, okUsed := a["RecipesUsed"].(map[string]any)
				if !ok || !okUsed {
					t.Fatal("missing furnace items or recipe counts", a)
				}
				smelts := 0
				if elapsed >= 23 {
					smelts = 1
				}
				if len(slots.Items) != 1+smelts || len(used) != smelts {
					t.Fatal("unexpected smelt", a)
				}
				input, ok := slots.Items[0].(map[string]any)
				if !ok || input["Slot"] != int8(0) || input["id"] != "minecraft:raw_iron" || input["count"] != int32(4-smelts) {
					t.Fatal("input", input)
				}
				if smelts == 1 {
					output, ok := slots.Items[1].(map[string]any)
					if !ok || output["Slot"] != int8(2) || output["id"] != "minecraft:iron_ingot" || output["count"] != int32(1) || used["minecraft:iron_ingot_from_smelting_raw_iron"] != int32(1) {
						t.Fatal("output or credit", a)
					}
				}

			})
		}
		save("start", 0, storageClocks{177, 500, 100}, storageClocks{177, 500, 100})
		step(7)
		save("progress", 7, storageClocks{184, 493, 93}, storageClocks{177, 500, 100})
		step(15)
		save("almost", 22, storageClocks{199, 478, 78}, storageClocks{177, 500, 100})
		step(1)
		save("complete", 23, storageClocks{0, 477, 77}, storageClocks{0, 477, 77})
		step(5)
		save("next", 28, storageClocks{5, 472, 72}, storageClocks{0, 477, 77})
		block(17, "stone")
		save("other", 28, storageClocks{5, 472, 72}, storageClocks{0, 477, 77})
		block(1, "stone")
		block(1, "air")
		save("column", 28, storageClocks{5, 472, 72}, storageClocks{5, 472, 72})
		step(4)
		save("late", 32, storageClocks{9, 468, 68}, storageClocks{5, 472, 72})
		check("data merge block 11 280 8 {TransferCooldown:85}", "Modified block data of 11, 280, 8")
		save("delay", 32, storageClocks{9, 468, 85}, storageClocks{9, 468, 85})
		step(3)
		save("nextDelay", 35, storageClocks{12, 465, 82}, storageClocks{9, 468, 85})
		check("data merge block 7 280 8 {cooking_time_spent:180s}", "Modified block data of 7, 280, 8")
		save("cooking", 35, storageClocks{180, 465, 82}, storageClocks{180, 465, 82})
		step(5)
		save("more", 40, storageClocks{185, 460, 77}, storageClocks{180, 465, 82})
		check("data merge block 7 280 8 {lit_time_remaining:4s}", "Modified block data of 7, 280, 8")
		save("short", 40, storageClocks{185, 4, 77}, storageClocks{185, 4, 77})
		step(3)
		save("last", 43, storageClocks{188, 1, 74}, storageClocks{185, 4, 77})
		step(1)
		save("out", 44, storageClocks{186, 0, 73}, storageClocks{186, 0, 73})
		step(6)
		save("cold", 50, storageClocks{174, 0, 67}, storageClocks{186, 0, 73})
		save("same", 50, storageClocks{174, 0, 67}, storageClocks{186, 0, 73})
	})
}
