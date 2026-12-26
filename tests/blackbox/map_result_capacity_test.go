//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestMapResultSpaceParity(t *testing.T)  { checkMapResultSpace(t, false) }
func TestMapResultBundleParity(t *testing.T) { checkMapResultSpace(t, true) }

// One map in hand, one vacant storage slot and a full row of hotbar
// stacks. Fill the vacancy after placing three layers of paper.
func checkMapResultSpace(t *testing.T, bundle bool) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("ScaleFull")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			checkMapResultActions(t, target.addr, bundle)
		})
	}
}
func checkMapResultActions(t *testing.T, addr string, bundle bool) {
	gives := [][2]string{{"hotbar.0", "minecraft:map"}, {"hotbar.1", "minecraft:paper 32"}, {"hotbar.2", "minecraft:bundle"}}
	for i := 3; i < 9; i++ {
		gives = append(gives, [2]string{fmt.Sprintf("hotbar.%d", i), "minecraft:quartz 64"})
	}
	for i := 0; i < 26; i++ {
		gives = append(gives, [2]string{fmt.Sprintf("inventory.%d", i), "minecraft:quartz 64"})
	}
	d := newClickDriverStation(t, addr, "ScaleFull", "minecraft:crafting_table", 12, gives, nil, false, 6)
	d.clickQuery = 2000
	d.awaitSnapshot("sole empty slot", func(s clickSnap) bool {
		return len(s.menu) == 46 && s.menu[36] == "-" && s.menu[37] == stackKey(server.ItemStack{ID: world.ItemIDs["map"], Count: 1}) && s.menu[38] == mapMenuPaper(32)
	})
	full := func() {
		for i := int32(10); i < 46; i++ {
			if d.snap.menu[i] == "-" || d.snap.menu[i] == "" {
				t.Fatalf("slot %d empty", i)
			}
		}
	}
	d.awaitClickQuery("opening", func(pkts []usePkt) { d.foldPkts(pkts) })
	var frames []string
	ack := false
	d.observe = func(p usePkt) {
		switch p.id {
		case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlayContainerClose:
			frames = append(frames, fmt.Sprintf("%x=%x", p.id, p.data))
		case server.IDPlayBlockChangedAck:
			r := protocol.NewPacketReader(p.data)
			id, e := r.VarInt()
			if e == nil && id == 3690 && r.Remaining() == 0 {
				ack = true
			}
		}
	}
	var b protocol.Buffer
	b.VarInt(0)
	b.VarInt(3690)
	b.Float(0)
	b.Float(0)
	if err := d.pw.WritePacket(server.IDPlayUseItemSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	d.awaitSnapshot("fresh map", func(s clickSnap) bool { return ack && s.menu[36] == mapMenuFilled(0) })
	full()
	// Include every result preview and repeated empty slot, even on a
	// rejected click. Snapshots alone miss duplicate allocations.
	var rows []string
	record := func(label string) {
		rows = append(rows, fmt.Sprintf("%s result=%s center=%s paper=%s cursor=%s end=%s %v", label, d.snap.menu[0], d.snap.menu[5], d.snap.menu[1], d.snap.carried, d.snap.menu[45], frames))
		frames = nil
	}
	click := func(sl int16, btn byte, mode int32) { d.click(fmt.Sprintf("slot%d", sl), sl, btn, mode, false, false) }
	record("initial")
	click(36, 0, 0)
	click(5, 0, 0)
	click(38, 0, 0)
	for range 3 {
		for _, slot := range []int16{1, 2, 3, 4, 6, 7, 8, 9} {
			click(slot, 1, 0)
		}
	}
	click(38, 0, 0)
	if d.snap.menu[5] != mapMenuFilled(0) || d.snap.menu[38] != mapMenuPaper(8) || d.snap.carried != "-" {
		t.Fatalf("arrangement %+v", d.snap)
	}
	frames = nil
	sendCommand(t, d.pw, "item replace entity @s inventory.26 with quartz 64")
	d.awaitSnapshot("full inventory", func(s clickSnap) bool {
		return s.menu[36] == stackKey(server.ItemStack{ID: world.ItemIDs["quartz"], Count: 64})
	})
	full()
	record("full")
	if bundle {
		// Picking up the processed preview leaves the next successful
		// Shift-click to create maps 2 and 3. The bundle gets map 4.
		click(0, 0, 1)
		record("blocked")
		click(0, 1, 1)
		record("blocked2")
		click(0, 0, 2)
		record("swap")
		click(0, 0, 0)
		record("pickup")
		click(5, 0, 0)
		record("return")
		click(45, 0, 0)
		record("make-room")
		click(0, 0, 1)
		record("shift")
		click(45, 0, 0)
		record("recover")
		click(5, 0, 0)
		record("center")
		click(39, 0, 0)
		record("lift-bundle")
		click(0, 0, 0)
		record("bundle")
		click(39, 0, 0)
		record("stored")

		checkHiveRows(t, "bundle", rows, "40dd3b9188129e1e28b7d49f892fba1ebe5fa8013817dbfa3f0262ed6cb2ec6f")
		return
	}
	// Number keys and a mismatched cursor leave the preview unchanged.
	// The first blocked Shift-click commits map 1. The second is silent.
	click(0, 0, 2)
	record("blocked-swap")
	click(40, 0, 0)
	record("lift-quartz")
	click(0, 0, 0)
	record("wrong-cursor")
	click(40, 0, 0)
	record("return-quartz")
	click(0, 0, 1)
	record("blocked")
	click(0, 1, 1)
	record("blocked2")
	click(45, 0, 0)
	record("make-room")
	click(0, 1, 1)
	record("shift-resume")
	click(45, 0, 0)
	record("recover")
	click(5, 0, 0)
	record("center")
	click(45, 0, 0)
	record("make-room-again")
	click(0, 0, 1)
	record("shift")
	click(45, 0, 0)
	record("recover2")
	click(5, 0, 0)
	record("center-again")
	click(0, 0, 0)
	record("pickup")
	click(5, 0, 0)
	record("fourth")
	click(38, 0, 0)
	for _, slot := range []int16{1, 2, 3, 4, 6, 7, 8, 9} {
		click(slot, 1, 0)
	}
	record("fresh-paper")
	click(0, 1, 0)
	record("secondary")
	click(38, 0, 0)
	record("save-fourth")
	sendCommand(t, d.pw, "item replace entity @s hotbar.4 with paper 16")
	d.awaitSnapshot("next paper", func(s clickSnap) bool { return s.menu[41] == mapMenuPaper(16) })
	click(41, 0, 0)
	for range 2 {
		for _, slot := range []int16{1, 2, 3, 4, 6, 7, 8, 9} {
			click(slot, 1, 0)
		}
	}
	record("prepare")
	// An invented key has no recipe. The second record of the
	// successful Shift-click does, even though the player received ID 2.
	for _, id := range []int32{6, 3} {
		sendCommand(t, d.pw, fmt.Sprintf("item replace entity @s hotbar.5 with filled_map[map_id=%d]", id))
		d.awaitSnapshot("map command", func(s clickSnap) bool { return s.menu[42] == mapMenuFilled(id) })
		d.awaitClickQuery("map grant", func(ps []usePkt) { d.foldPkts(ps) })
		click(42, 0, 0)
		click(5, 0, 0)
		record(fmt.Sprintf("named-%d", id))
		if id == 6 {
			click(5, 0, 0)
			click(42, 0, 0)
		}
	}
	click(0, 0, 0)
	record("secondary-id")
	click(5, 0, 0)
	record("secondary-next")
	click(0, 0, 0)
	record("secondary-last")
	click(5, 0, 0)
	click(41, 0, 0)
	sendCommand(t, d.pw, "item replace entity @s hotbar.6 with paper 8")
	d.awaitSnapshot("final paper", func(s clickSnap) bool { return s.menu[43] == mapMenuPaper(8) })
	click(43, 0, 0)
	for _, slot := range []int16{1, 2, 3, 4, 6, 7, 8, 9} {
		click(slot, 1, 0)
	}
	record("secondary-limit")

	checkHiveRows(t, "resume", rows, "d9c6a3ea7c2ff81a08c467be10b5de76fe385510276063ce933748c88a2cd692")
}
