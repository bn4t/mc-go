//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each layer tests up to 256 items at once in the player's own chunk.
// Verify every installed item while frozen. After exactly one tick,
// checking the two stacks as well as all four timers distinguishes
// unburnable items from silent setup failures or a missing tick.
func TestFurnaceFuelRegistryParity(t *testing.T) {
	const actor = "FuelSurvey"
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer tg.cleanup()
	names := probeItemNames()
	if len(names) != 1536 {
		t.Fatalf("expected 1536 non-air items, got %d", len(names))
	}
	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
			defer cancel()
			m := joinBoatViewer(t, ctx, host.addr, actor, .5)
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			var rows []string
			for ix, unit := range []struct {
				block, input string
				time         int16
			}{
				{"furnace", "sand", 200}, {"smoker", "salmon", 100}, {"blast_furnace", "raw_gold", 100},
			} {
				pos := func(i int) [3]int32 { return [3]int32{int32(i % 16), int32(75 + i/256 + ix*7), int32((i / 16) % 16)} }
				query := func(begin, end int, before bool) {
					t.Helper()
					tx := m.tx
					for i := begin; i < end; i++ {
						p := pos(i)
						m.tx++
						var b protocol.Buffer
						b.VarInt(m.tx)
						b.Position(p[0], p[1], p[2])
						sendChatWirePacket(t, m.client, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
					}
					for i := begin; i < end; i++ {
						tx++
						v := m.queryReply(tx, nil)
						row := fuelSurveyRow(t, unit.input, unit.time, names[i], v, before)
						if !before {
							if reference != nil && reference[len(rows)] != row {
								t.Fatalf("%s got %s, want %s", unit.block, row, reference[len(rows)])
							}
							rows = append(rows, row)
						}
					}
				}
				const batch = 32
				for lo := 0; lo < len(names); lo += 256 {
					hi := min(lo+256, len(names))
					for start := lo; start < hi; start += batch {
						end := min(start+batch, hi)
						for i := start; i < end; i++ {
							p := pos(i)
							cmd := fmt.Sprintf(`setblock %d %d %d %s{cooking_total_time:%ds,Items:[{Slot:0b,id:"minecraft:%s",count:1},{Slot:1b,id:"minecraft:%s",count:1}]}`,
								p[0], p[1], p[2], unit.block, unit.time, unit.input, names[i])
							if err := m.client.Command(cmd); err != nil {
								t.Fatal(err)
							}
						}
						noteUseFence(t, ctx, m.client, fmt.Sprintf("fuel-%d-%d", ix, start), func(conformance.Packet) {})
						query(start, end, true)
					}
					stepColdAllayHeld(t, m.movingBorderDriver, 1, func(conformance.Packet) {})
					for start := lo; start < hi; start += batch {
						query(start, min(start+batch, hi), false)
					}
				}
				digest := "64cb19358bab964c106ded781fccd8c994479aa8d82d8d110a0877d762f2fc21"
				if ix != 0 {
					digest = "f09b658dabc670938ef56bfc3a775b186e141a001cc937379f40bb7b4b68ee6f"
				}
				checkHiveRows(t, unit.block, rows[ix*len(names):], digest)
			}
			reference = rows
		})
	}
}

func fuelSurveyRow(t *testing.T, input string, total int16, name string, tag map[string]any, before bool) string {
	t.Helper()
	items, ok := tag["Items"].(nbt.List)
	if !ok || len(items.Items) < 1 || len(items.Items) > 2 {
		t.Fatalf("%s items %v", name, tag)
	}
	first, ok := items.Items[0].(map[string]any)
	if !ok || first["Slot"] != int8(0) || first["id"] != "minecraft:"+input || first["count"] != int32(1) {
		t.Fatalf("%s input %v", name, first)
	}
	fuel := "-"
	if len(items.Items) == 2 {
		stack, ok := items.Items[1].(map[string]any)
		if !ok || stack["Slot"] != int8(1) || stack["count"] != int32(1) {
			t.Fatalf("%s unexpected stack %v", name, items)
		}
		fuel = fmt.Sprint(stack["id"])
	}
	left, a := tag["lit_time_remaining"].(int16)
	heat, b := tag["lit_total_time"].(int16)
	spent, c := tag["cooking_time_spent"].(int16)
	if !a || !b || !c || tag["cooking_total_time"] != total {
		t.Fatalf("%s timers %v", name, tag)
	}
	if before && (fuel != "minecraft:"+name || left != 0 || heat != 0 || spent != 0) {
		t.Fatalf("%s setup %v", name, tag)
	}
	return fmt.Sprintf("%s %d %d %d %s", name, left, heat, spent, fuel)
}
