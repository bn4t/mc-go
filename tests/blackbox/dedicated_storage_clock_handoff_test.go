//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Restart a copy of a completed save on the other implementation. On a clean
// chunk, loading and ticking must not replace the original machine timers.
func TestDedicatedStorageClockHandoff(t *testing.T) {
	jar := blackboxJar(t)
	runStorageSaveProbe(t, func(t *testing.T, src storageSaveProbe) {
		src.block(7, "furnace[lit=true]{lit_time_remaining:500s,lit_total_time:1600s,cooking_time_spent:1s,cooking_total_time:200s,Items:[{Slot:0b,id:'minecraft:raw_iron',count:4}]}")
		src.block(11, "hopper{TransferCooldown:500}")
		at := func(n int64) storageClocks { return storageClocks{int16(1 + n), int16(500 - n), int32(500 - n)} }
		inspect := func(t *testing.T, m map[[3]int]map[string]any) {
			t.Helper()
			checkStorageItems(t, m[[3]int{7, 280, 8}], storageSaveItem{0, "raw_iron", 4})
			checkStorageItems(t, m[[3]int{11, 280, 8}])
		}
		src.flush(t, "placed", 0, at(0), at(0), inspect)
		src.step(15)
		src.flush(t, "source", 15, at(15), at(0), inspect)

		savedAt := src.now()
		target := "vanilla"
		if src.target == "vanilla" {
			target = "mc-go"
		}
		t.Run("to-"+target, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "world")
			copyTree(t, src.root, root)
			c, stop := startDedicatedWorldRCON(t, jar, dir, target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			p := frozenStorageProbe(t, c, root, target)
			waitForcedTerrainReply(t, c, 81, "execute if block 11 280 8 minecraft:hopper", "Test passed")
			p.check("execute if block 7 -61 8 minecraft:grass_block", "Test passed")
			// Startup may admit a variable number of ticks before RCON can
			// freeze the target. Measure that offset without editing the chunk.
			read := func() int64 {
				t.Helper()
				got := p.cmd("data get block 7 280 8 cooking_time_spent")
				var n int64
				const format = "7, 280, 8 has the following block data: %ds"
				if _, err := fmt.Sscanf(got, format, &n); err != nil || got != fmt.Sprintf(format, n) || n < 1 || n >= 175 {
					t.Fatalf("cook time %q", got)
				}
				return n - 1
			}
			ticks := read()
			if elapsed := p.start - savedAt; ticks > elapsed {
				t.Fatalf("machines advanced %d in %d ticks", ticks, elapsed)
			}
			p.flush(t, "opened", 0, at(ticks), at(0), inspect)
			deadline := time.Now().Add(40 * time.Second)
			var steps int64
			for {
				p.step(1)
				steps++
				n := read()
				if n == ticks+1 {
					break
				}
				if n != ticks || time.Now().After(deadline) {
					t.Fatalf("no single step from %d, got %d after %d steps", ticks, n, steps)
				}
			}
			p.step(15)
			steps += 15
			ticks += 16
			p.flush(t, "clean", steps, at(ticks), at(0), inspect)
			p.block(1, "stone")
			p.flush(t, "edited", steps, at(ticks), at(ticks), inspect)
			p.step(6)
			p.flush(t, "after", steps+6, at(ticks+6), at(ticks), inspect)
		})
	})
}
