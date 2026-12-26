package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Creating a map can refresh the background player inventory before it
// changes slots in the active window. Keep both revisions and both cursors.
func TestMapUseAtTableParity(t *testing.T) {
	cases := []struct {
		block string
		menu  int32
		size  int32
	}{
		{"crafting_table", 12, 10}, {"cartography_table", 23, 3}, {"furnace", 14, 3}, {"chest", 2, 27}, {"hopper", 16, 5}, {"anvil", 8, 3},
	}
	var names []string
	for i := range cases {
		names = append(names, fmt.Sprint("OpenMap", i))
	}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.block, func(t *testing.T) {
					checkMapUseAtTable(t, target.addr, names[i], i, tc.block, tc.menu, tc.size)
				})
			}
		})
	}
}

func checkMapUseAtTable(t *testing.T, addr, name string, i int, block string, menu, size int32) {
	first := size + 27
	d := newClickDriverStation(t, addr, name, "minecraft:"+block, menu, [][2]string{{"hotbar.0", "minecraft:map 3"}, {"hotbar.1", "minecraft:quartz 12"}}, nil, true, int32(38+32*i))
	d.clickQuery = 1273
	fold := func(pkts []usePkt) { d.foldPkts(pkts) }
	d.awaitClickQuery("opening", fold)
	d.awaitSnapshot("initial maps", func(s clickSnap) bool {
		return d.win == 1 && d.state == 1 && s.menu[first] == "1261#3" && s.menu[first+1] == "929#12" && s.carried == "-"
	})
	var frames []string
	ack := int32(5300)
	d.observe = func(p usePkt) {
		switch p.id {
		case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlayContainerClose, server.IDPlaySetPlayerInventory:
			frames = append(frames, fmt.Sprintf("%x=%x", p.id, p.data))
		case server.IDPlayBlockChangedAck:
			r := protocol.NewPacketReader(p.data)
			id, err := r.VarInt()
			if err != nil || r.Remaining() != 0 || id != ack+1 {
				t.Fatalf("map acknowledgment after %d: %x", ack, p.data)
			}
			ack = id
		}
	}
	next := int32(5300)
	// Each player creates five unique map IDs in the shared world.
	filled := func(offset int) string { return fmt.Sprintf("01ed0801002e%02x", 5*i+offset) }
	slot := func(rev, offset int, stack string) string {
		return fmt.Sprintf("14=01%02x%04x%s", rev, int(first)+offset, stack)
	}
	const quartz = "0ca1070000"
	// Slots 0..35 and 41..45 are empty. Window zero ends in a separate,
	// empty carried stack even with quartz on the active menu cursor.
	snapshot := func(rev int, hand, second string) string {
		return fmt.Sprintf("12=00%02x2e%s%s%s%s%s%s%s", rev, strings.Repeat("00", 36), hand, second, filled(0), filled(1), filled(2), strings.Repeat("00", 6))
	}
	check := func(label string, rev int32, cursor string, want ...string) {
		t.Helper()
		d.awaitClickQuery(label+" end", fold)
		if d.win != 1 || d.state != rev || d.snap.carried != cursor || !slices.Equal(frames, want) {
			t.Fatalf("%s: window %d/%d cursor %s packets %v, want 1/%d cursor %s packets %v", label, d.win, d.state, d.snap.carried, frames, rev, cursor, want)
		}
		frames = nil
	}
	use := func(label string, rev int32) {
		t.Helper()
		next++
		var b protocol.Buffer
		b.VarInt(0)
		b.VarInt(next)
		b.Float(0)
		b.Float(0)
		if err := d.pw.WritePacket(server.IDPlayUseItemSB, b.Bytes()); err != nil {
			t.Fatal(err)
		}
		d.awaitClickQuery(label, fold)
		d.awaitSnapshot(label, func(s clickSnap) bool { return ack == next && d.state >= rev })
	}
	check("open", 1, "-")
	use("creative", 2)
	check("creative", 2, "-", slot(2, 2, filled(0)))
	use("creative2", 3)
	check("creative2", 3, "-", slot(3, 3, filled(1)))
	sendCommand(t, d.pw, "gamemode survival")
	d.awaitClickQuery("mode", fold)
	check("survival", 3, "-")
	use("left2", 5)
	check("left2", 5, "-", snapshot(4, "02ed090000", quartz), slot(4, 0, "02ed090000"), slot(5, 4, filled(2)))
	d.click("carry", int16(first+1), 0, 0, false, false, int16(first+1))
	check("lift", 6, "929#12", slot(6, 1, "00"), "60="+quartz)
	use("left1", 8)
	check("left1", 8, "929#12", snapshot(5, "01ed090000", filled(3)), slot(7, 0, "01ed090000"), slot(8, 1, filled(3)))
	use("single", 9)
	check("single", 9, "929#12", snapshot(6, filled(4), filled(3)), slot(9, 0, filled(4)))
	d.click("return", int16(first+1), 0, 0, false, false, int16(first+1))
	check("return", 10, mapMenuFilled(int32(i*5+3)), slot(10, 1, quartz), "60="+filled(3))
}
