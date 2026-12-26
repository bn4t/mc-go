//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Branching trees can leave no clear exit. Compare the constraints on
// the actual placements without assuming a common random stream.
func TestGeneratedHiveParity(t *testing.T) {
	runHiveClock(t, "TreeHive", func(c *combatClock) {
		t := c.t
		c.command("setblock 8 -60 7 dirt strict", "commands.setblock.success")
		var tx int32
		for _, feature := range []string{"super_birch_bees", "fancy_oak_bees", "birch", "fancy_oak", "super_birch_bees_0002", "oak_bees_002", "birch_bees_002", "birch_bees_0002", "fancy_oak_bees_002"} {
			attempts := 1
			if feature == "super_birch_bees" || feature == "fancy_oak_bees" {
				attempts = 8
			}
			for i := 0; i < attempts; i++ {
				c.command("fill 0 -59 0 15 -35 15 air strict", "")
				c.waitPlayerFrames("FlushTicks", 2)
				h := observeHive(c)
				c.command("place feature minecraft:"+feature+" 8 -59 7", "commands.place.feature.success")
				c.waitPlayerFrames("FlushTicks", 2)
				var nests [][3]int32
				logName := "oak_log"
				if strings.Contains(feature, "birch") {
					logName = "birch_log"
				}
				logs := map[[3]int32]bool{}
				for p, v := range h.changes {
					state := world.Block(v)
					name, _ := world.StateOwner(state)
					switch name {
					case logName:
						logs[p] = true
					case "bee_nest":
						facing, _ := world.StateProperty(state, "facing")
						hl, _ := world.StateProperty(state, "honey_level")
						if facing != "south" || hl != "0" {
							t.Fatalf("%s nest %v facing %s honey %s", feature, p, facing, hl)
						}
						nests = append(nests, p)
					}
				}
				if len(logs) == 0 || len(nests) > 1 || !strings.Contains(feature, "bees") && len(nests) != 0 || feature == "super_birch_bees" && len(nests) != 1 {
					t.Fatalf("%s attempt %d logs %d nests %v", feature, i, len(logs), nests)
				}
				if strings.HasPrefix(feature, "super_birch") && (len(logs) < 5 || len(logs) > 13) {
					t.Fatalf("%s height %d", feature, len(logs))
				}
				for _, p := range nests {
					x, y, z := p[0], p[1], p[2]
					if !logs[[3]int32{x - 1, y, z}] && !logs[[3]int32{x + 1, y, z}] && !logs[[3]int32{x, y, z - 1}] {
						t.Fatalf("%s no log beside %v", feature, p)
					}
					if strings.HasPrefix(feature, "super_birch") && int(y) != -59+len(logs)-4 {
						t.Fatalf("nest row %v for %d logs", p, len(logs))
					}
					c.command(fmt.Sprintf("execute if block %d %d %d air", x, y, z+1), "commands.execute.conditional.pass")
					read := func() []int32 {
						tx++
						var b protocol.Buffer
						b.VarInt(tx)
						b.Position(x, y, z)
						sendChatWirePacket(t, c.peer, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
						ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
						defer cancel()
						fields := readEntityDataBB(t, ctx, c.peer, tx, c.observe)
						list, ok := fields["bees"].(nbt.List)
						if !ok || list.Elem != nbt.TagCompound || len(list.Items) < 2 || len(list.Items) > 3 {
							t.Fatalf("%s hive %v data %v", feature, p, fields)
						}
						clocks := make([]int32, len(list.Items))
						for j, item := range list.Items {
							record, _ := item.(map[string]any)
							data, _ := record["entity_data"].(map[string]any)
							ticks, ok := record["ticks_in_hive"].(int32)
							if !ok || len(record) != 3 || len(data) != 1 || data["id"] != "minecraft:bee" || record["min_ticks_in_hive"] != int32(600) {
								t.Fatalf("unexpected occupant %v", record)
							}
							clocks[j] = ticks
						}
						return clocks
					}
					before := read()
					hiveClockStep(c)
					after := read()
					if len(after) != len(before) {
						t.Fatalf("%s changed occupants %v to %v", feature, before, after)
					}
					for j, start := range before {
						if start < 0 || start >= 599 || after[j] != start+1 {
							t.Fatalf("%s clocks %v then %v", feature, before, after)
						}
					}
					t.Logf("%s nest %v timers %v", feature, p, before)
				}
			}
		}
	})
}
