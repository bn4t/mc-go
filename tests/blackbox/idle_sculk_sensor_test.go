//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestSensorFrequencyParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: p}
		cmd := func(c, key string) { t.Helper(); movingBorderReply(t, d.command(c), key) }
		awaitSleepColumn(t, p, 0, 0)
		cmd("tick freeze", "commands.tick.status.frozen")
		age := d.age()
		cmd("gamerule spawn_mobs false", "commands.gamerule.set")
		cmd("tp @s 10.5 -60 9.5 0 0", "commands.teleport.success.location.single")
		cmd("fill 0 131 0 15 131 15 stone", "commands.fill.success")

		// Check the live block data before the save and decode the typed
		// fields from the resulting chunk independently.
		verify := func(kind string, x, want int) {
			t.Helper()
			args := movingBorderReply(t, d.command(fmt.Sprintf("data get block %d 132 9", x)), "commands.data.block.query")
			if len(args) != 4 {
				t.Fatalf("%s at %d got %#v", kind, x, args)
			}
			expected := fmt.Sprintf(`{components: {}, last_vibration_frequency: %d, listener: {selector: {tick: -1L}, event_delay: 0}, x: %d, y: 132, z: 9, id: "minecraft:%s"}`, want, x, kind)
			if got := playerRotationTextBB(args[3]); got != expected {
				t.Errorf("%s x=%d got %s want %s", kind, x, got, expected)
			}
		}
		type probe struct {
			kind  string
			value int32
		}
		want := make(map[int]probe)
		for i, kind := range []string{"sculk_sensor", "calibrated_sculk_sensor"} {
			for j, frequency := range []int{0, 7, -1, 0, 31, 2} {
				x := i*7 + j + 1
				data := ""
				if j > 0 {
					data = fmt.Sprintf("{last_vibration_frequency:%d}", frequency)
				}
				cmd(fmt.Sprintf("setblock %d 132 9 %s%s", x, kind, data), "commands.setblock.success")
				verify(kind, x, frequency)
				switch j {
				case 3:
					cmd(fmt.Sprintf("data merge block %d 132 9 {last_vibration_frequency:13}", x), "commands.data.block.modified")
					frequency = 13
					verify(kind, x, frequency)
				case 4:
					cmd(fmt.Sprintf("data modify block %d 132 9 last_vibration_frequency set value -8", x), "commands.data.block.modified")
					frequency = -8
					verify(kind, x, frequency)
				case 5:
					cmd(fmt.Sprintf("data remove block %d 132 9 last_vibration_frequency", x), "commands.data.block.modified")
					frequency = 0
					verify(kind, x, frequency)
				}
				want[x] = probe{kind, int32(frequency)}
			}
		}
		d.expectAge(age)
		if save == nil {
			cmd("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatal(err)
		}
		saved := savedBlockEntities(readChunkAt(t, dir, 0, 0))
		idle := map[string]any{"event_delay": int32(0), "selector": map[string]any{"tick": int64(-1)}}
		for x, q := range want {
			be := saved[[3]int{x, 132, 9}]
			if be["id"] != "minecraft:"+q.kind || be["last_vibration_frequency"] != q.value || !reflect.DeepEqual(be["listener"], idle) {
				t.Errorf("%s x=%d saved %#v want frequency %d and idle listener", q.kind, x, be, q.value)
			}
		}
		d.expectAge(age)
	})
}

// The digest covers one lower-case hex slot body per line, in this
// order, captured from the official server. The inventory query also
// verifies that explicit negative frequencies survive the pick.
func TestSensorFrequencyPickParity(t *testing.T) {
	checkSensorFrequencyPicks(t, "setblock 2 -60 0 ", "commands.setblock.success")
}

func TestFillSensorPickParity(t *testing.T) {
	checkSensorFrequencyPicks(t, "fill 2 -60 0 2 -60 0 ", "commands.fill.success")
}

func checkSensorFrequencyPicks(t *testing.T, prefix, success string) {
	t.Helper()
	runEntityReach(t, "SensorPick", func(m *entityReachProbe) {
		t := m.t
		p := blockPickProbe{entityReachProbe: m, state: 1}
		h := sha256.New()
		for _, kind := range []string{"sculk_sensor", "calibrated_sculk_sensor"} {
			for _, value := range []int{7, -1, 0, 31} {
				input := fmt.Sprintf("%s{last_vibration_frequency:%d}", kind, value)
				if err := m.client.Command("clear @s"); err != nil {
					t.Fatal(err)
				}
				movingBorderReply(t, m.command(prefix+input+" strict"), success)
				p.expectEmptyHand(input)
				noteUseCondition(t, m.movingBorderDriver, "if block 2 -60 0 "+input)
				name, raw, item := p.pickPrepared(input, 255)
				parts, _ := item["components"].(map[string]any)
				be, _ := parts["minecraft:block_entity_data"].(map[string]any)
				if name != kind || be["id"] != "minecraft:"+kind || be["last_vibration_frequency"] != int32(value) {
					t.Errorf("%s picked %#v", input, item)
				}
				fmt.Fprintf(h, "%x\n", raw)
			}
		}
		if got := fmt.Sprintf("%x", h.Sum(nil)); got != "64c41541da5eaa10477818f2746952b479e7ab5a970c9c20a2ee6135368b898f" {
			t.Errorf("eight sensor pick slot bodies SHA-256 %s", got)
		}
	})
}
