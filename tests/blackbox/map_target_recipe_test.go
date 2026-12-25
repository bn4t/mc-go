//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The grid receives an undecorated copy. Its other copy with the same ID
// stays in the player's inventory and activates the destination marker.
func TestExplorerMapCraftingParity(t *testing.T) {
	names := []string{"RingMarker", "RingControl", "TableMarker", "TableControl"}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "gamemode": "creative"}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for i, tc := range []struct {
				marker        string
				table, scales bool
			}{
				{"mansion", false, false},
				{"target_x", false, true},
				{"mansion", true, true},
				{"target_x", true, true},
			} {
				id := int32(i)
				block, menu, first, hotbar, center, result := "crafting_table", int32(12), int16(10), int16(37), int16(5), int32(0)
				slots := []int16{1, 2, 3, 4, 6, 7, 8, 9}
				if tc.table {
					block, menu, first, hotbar, center, result = "cartography_table", 23, 3, 30, 0, 2
					slots = []int16{1}
				}
				gives := [][2]string{{"hotbar.0", "minecraft:map"}}
				for j := 1; j <= 8; j++ {
					gives = append(gives, [2]string{fmt.Sprintf("hotbar.%d", j), "minecraft:paper"})
				}
				d := newClickDriverOn(t, host.addr, names[i], "minecraft:"+block, menu, gives, nil)
				var use protocol.Buffer
				use.VarInt(0)
				use.VarInt(0)
				use.Float(0)
				use.Float(0)
				if err := d.pw.WritePacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
					t.Fatal(err)
				}
				if got := awaitCreatedMap(d, "blank", id); got != first {
					t.Fatalf("%s map %d at %d want %d", block, id, got, first)
				}
				sendCommand(t, d.pw, fmt.Sprintf(`item replace entity @s inventory.1 with minecraft:filled_map[map_id=%d,map_decorations={"+":{type:"minecraft:%s",x:%d.0d,z:2.0d,rotation:180.0f}}]`, id, tc.marker, d.stationX))
				d.awaitSnapshot("decorated copy", func(s clickSnap) bool { return s.menu[int32(first)+1] == mapMenuFilled(id) })
				move := func(src, dst int16, want string) {
					t.Helper()
					clickMapMenu(d, "lift", src, 0, 0)
					if d.snap.carried != want || d.snap.menu[int32(src)] != "-" {
						t.Fatalf("lift %d: cursor %s source %s", src, d.snap.carried, d.snap.menu[int32(src)])
					}
					clickMapMenu(d, "place", dst, 0, 0)
					if d.snap.carried != "-" || d.snap.menu[int32(dst)] != want {
						t.Fatalf("place %d: cursor %s destination %s", dst, d.snap.carried, d.snap.menu[int32(dst)])
					}
				}
				move(first, center, mapMenuFilled(id))
				for k, slot := range slots {
					move(hotbar+1+int16(k), slot, mapMenuPaper(1))
				}
				got := d.snap.menu[result]
				t.Logf("%s %s id %d result %s", block, tc.marker, id, got)
				if tc.scales {
					if !strings.HasPrefix(got, mapMenuFilled(id)) || !strings.HasSuffix(got, "[mpp1]") {
						t.Fatalf("%s %s expected scaling %d, got %q", block, tc.marker, id, got)
					}
				} else if got != "-" {
					t.Fatalf("%s %s unexpectedly allowed scaling %d: %q", block, tc.marker, id, got)
				}
				d.close()
			}
		})
	}
}
