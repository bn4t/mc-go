package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type pickupAllExpected struct {
	cursor string
	slots  map[int32]string
	sync   bool
}

func TestPickupAllParity(t *testing.T) {
	names := []string{"PAV0", "PAM0", "PAV1", "PAM1", "PAV2", "PAM2", "PAV3", "PAM3", "PAV4", "PAM4"}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	run := func(t *testing.T, addr, name string, kind int) []clickSnap {
		item, full, a, b := "stone", 64, 40, 40
		if kind == 2 {
			item, full, a, b = "egg", 16, 7, 12
		}
		key := func(name string, count int, customName string) string {
			return stackKey(server.ItemStack{ID: world.ItemIDs[name], Count: int32(count), Name: customName})
		}
		stack := func(count int) string { return key(item, count, "") }
		named := key(item, 8, `{"text":"other"}`)
		block, menu, size, hotbar := "minecraft:chest", int32(2), int32(63), int32(54)
		gives := [][2]string{{"hotbar.0", fmt.Sprintf("minecraft:%s 1", item)}, {"hotbar.1", fmt.Sprintf("minecraft:%s %d", item, full)}, {"hotbar.2", fmt.Sprintf("minecraft:%s %d", item, a)}, {"hotbar.3", fmt.Sprintf("minecraft:%s %d", item, b)}, {"hotbar.4", fmt.Sprintf(`minecraft:%s[custom_name='{"text":"other"}'] 8`, item)}}
		items := []string{stack(1), stack(full), stack(a), stack(b), named}
		planks := func(count int) string { return key("oak_planks", count, "") }
		log := key("oak_log", 1, "")
		if kind == 4 {
			block, menu, size, hotbar = "minecraft:crafting_table", 12, 46, 37
			gives = [][2]string{{"hotbar.0", "minecraft:oak_planks 1"}, {"hotbar.1", "minecraft:oak_log 1"}, {"hotbar.2", "minecraft:oak_planks 8"}}
			items = []string{planks(1), log, planks(8)}
		}
		d := newPickupAllDriver(t, addr, name, block, kind, gives)
		awaitPickupAllOpen(d, menu, size, hotbar, items)
		var snaps []clickSnap
		snap := func() { snaps = append(snaps, snapAnvil(d).snap) }
		click := func(tag string, slot int16, button byte, mode int32, want pickupAllExpected) {
			clickPickupAll(d, tag, slot, button, mode, kind == 3, want)
		}
		pick := func(tag string, slot int16, cursor string) {
			click(tag, slot, 0, 0, pickupAllExpected{cursor: cursor, slots: map[int32]string{int32(slot): "-"}})
		}
		noop := func(tag string, slot int16, button byte) {
			click(tag, slot, button, 6, pickupAllExpected{})
		}

		if kind == 4 {
			pick("log", 38, log)
			click("grid", 1, 0, 0, pickupAllExpected{cursor: "-", slots: map[int32]string{0: planks(4), 1: log}})
			pick("seed", 37, planks(1))
			click("collect-result-excluded", 2, 0, 6, pickupAllExpected{
				cursor: planks(9),
				slots:  map[int32]string{0: planks(4), 1: log, 37: "-", 39: "-"},
			})
			snap()
		} else if kind == 3 {
			d.close()
			click("sync", 10, 0, 0, pickupAllExpected{
				cursor: "-", sync: true,
				slots: map[int32]string{36: items[0], 37: items[1], 38: items[2], 39: items[3], 40: items[4]},
			})
			noop("empty-cursor", 9, 0)
			snap()
			pick("seed", 36, stack(1))
			noop("occupied", 37, 0)
			snap()
			click("collect", 9, 0, 6, pickupAllExpected{
				cursor: stack(full),
				slots:  map[int32]string{36: "-", 37: stack(full), 38: "-", 39: stack(17), 40: named},
			})
			snap()
			noop("full-cursor", 9, 1)
			snap()
		} else {
			for i := 1; i <= 4; i++ {
				label := fmt.Sprint(i)
				pick("get-"+label, int16(hotbar)+int16(i), items[i])
				click("put-"+label, int16(i-1), 0, 0, pickupAllExpected{
					cursor: "-", slots: map[int32]string{int32(i - 1): items[i]},
				})
			}
			noop("empty-cursor", 4, 0)
			snap()
			pick("seed", 54, stack(1))
			noop("occupied", 0, 0)
			snap()
			direction := byte(0)
			remainder := stack(1 + a + b - full)
			first, second := "-", remainder
			if kind == 1 {
				direction = 1
				first, second = remainder, "-"
			}
			click("collect", 4, direction, 6, pickupAllExpected{
				cursor: stack(full),
				slots:  map[int32]string{0: stack(full), 1: first, 2: second, 3: named, 54: "-"},
			})
			snap()
			noop("full-cursor", 4, direction)
			snap()
		}
		return snaps
	}
	for i, tag := range []string{"forward", "reverse", "limit16", "window0", "craft-result"} {
		t.Run(tag, func(t *testing.T) {
			want := run(t, tg.vanilla, fmt.Sprintf("PAV%d", i), i)
			got := run(t, tg.mcgo, fmt.Sprintf("PAM%d", i), i)
			for j := range want {
				if diffs := diffSnaps(want[j], got[j]); len(diffs) > 0 {
					t.Errorf("step%d: %v", j, diffs)
				}
			}
		})
	}
}

func newPickupAllDriver(t *testing.T, addr, name, block string, lane int, gives [][2]string) *clickDriver {
	t.Helper()
	conn, pr, pw := joinPlayQuietView(t, addr, name, 2)
	t.Cleanup(func() { conn.Close() })
	drainToJoinBlackbox(t, name, pr)
	awaitPlayReadyBlackbox(t, name, conn, pr, pw)
	d := &clickDriver{
		t: t, name: name, pw: pw, sink: newUseClient(pr, pw, true), win: -1,
		snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}},
	}
	sendClientInformationVD(t, pw, 2)

	// Every lane stands on a dry support cell two blocks south of its
	// menu. Keep earlier actors, dropped cursors, and adjacent chests away.
	x := int32(4 + 32*lane)
	if block == "minecraft:crafting_table" {
		// Keep the crafting station in the forward lane's loaded
		// column, ten blocks from its chest and drop location.
		x = 14
	}
	d.stationX = x
	sendCommand(t, pw, fmt.Sprintf("tp @s %d.5 -60 10.5 180 0", x))
	var pose posWatch
	if err := waitPickupAll(d, func(packets []usePkt) bool {
		pose.note(packets)
		for _, p := range packets {
			if p.id == server.IDPlayContainerClose {
				t.Logf("%s setup close window=%d", name, pickupAllCloseWindow(t, p))
			}
		}
		return pose.have && pose.x == float64(x)+.5 && pose.y == -60 && pose.z == 10.5
	}); err != nil {
		t.Fatalf("%s: teleport sync=%+v, want stand at %d.5 -60 10.5: %v", name, pose, x, err)
	}

	requirePickupAllStation(d, "dimension", "if dimension minecraft:overworld")
	loaded := fmt.Sprintf("if loaded %d -60 8", x)
	deadline := time.Now().Add(15 * time.Second)
	for attempt := 1; ; attempt++ {
		ready, replies := pickupAllStationReceipt(d, fmt.Sprintf("load-%d", attempt), loaded)
		if ready {
			t.Logf("%s: destination column (%d,0) confirmed loaded before writes on attempt %d", name, x>>4, attempt)
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("%s: destination predicate %q did not pass before writes, last replies %q", name, loaded, replies)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if block == "minecraft:chest" {
		block += "[facing=north,type=single]"
	}
	for _, placement := range []struct {
		label, state string
		pos          [3]int32
	}{
		{"support", "minecraft:stone", [3]int32{x, -61, 10}},
		{"menu", block, [3]int32{x, -60, 8}},
	} {
		p := placement.pos
		command := fmt.Sprintf("setblock %d %d %d %s", p[0], p[1], p[2], placement.state)
		args := pickupAllSetupSuccess(d, "place-"+placement.label, command, "commands.setblock.success")
		if len(args) != len(p) || unwrapComponentArgument(args[0]) != p[0] ||
			unwrapComponentArgument(args[1]) != p[1] || unwrapComponentArgument(args[2]) != p[2] {
			t.Fatalf("%s: %s placement replied at %#v, want %v", name, placement.label, args, p)
		}
	}
	for i, give := range gives {
		command := "item replace entity @s " + give[0] + " with " + give[1]
		pickupAllSetupSuccess(d, fmt.Sprintf("seed-%d", i), command, "commands.item.entity.set.success.single")
	}
	for _, check := range []struct{ label, condition string }{
		{"position", fmt.Sprintf("if entity @s[x=%d.5,y=-60,z=10.5,distance=..0.01]", x)},
		{"loaded-before-use", loaded},
		{"support", fmt.Sprintf("if block %d -61 10 minecraft:stone", x)},
		{"stand-feet", fmt.Sprintf("if block %d -60 10 minecraft:air", x)},
		{"stand-head", fmt.Sprintf("if block %d -59 10 minecraft:air", x)},
		{"menu", fmt.Sprintf("if block %d -60 8 %s", x, block)},
		{"menu-clearance", fmt.Sprintf("if block %d -59 8 minecraft:air", x)},
	} {
		requirePickupAllStation(d, check.label, check.condition)
	}
	return d
}

// Each setup command has its own owner fence. A missing predicate marker
// can be reported immediately with its actual preceding chat replies.
func pickupAllSetupReplies(d *clickDriver, label, command string) []usePkt {
	d.t.Helper()
	fence := "pickupall-" + d.name + "-setup-fence-" + label
	sendCommand(d.t, d.pw, command)
	sendCommand(d.t, d.pw, fmt.Sprintf("tellraw @s %q", fence))
	var replies []usePkt
	seen := false
	err := waitPickupAll(d, func(packets []usePkt) bool {
		for _, p := range packets {
			switch p.id {
			case server.IDPlayContainerClose:
				d.t.Logf("%s setup %s close window=%d", d.name, label, pickupAllCloseWindow(d.t, p))
			case server.IDPlaySystemChatCB:
				if chatTextBlackbox(d.t, p.data) == fence {
					seen = true
				} else if !seen {
					replies = append(replies, p)
				}
			}
		}
		return seen
	})
	if err != nil {
		d.t.Fatalf("%s setup %s: no owner fence for %q, replies %q: %v",
			d.name, label, command, pickupAllSetupTexts(d, replies), err)
	}
	return replies
}

func pickupAllSetupSuccess(d *clickDriver, label, command, key string) []any {
	d.t.Helper()
	replies := pickupAllSetupReplies(d, label, command)
	for _, p := range replies {
		if got, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.id, p.data)); ok && got == key {
			return args
		}
	}
	d.t.Fatalf("%s setup %s: %q did not return %s, replies %q", d.name, label, command, key, pickupAllSetupTexts(d, replies))
	return nil
}

func pickupAllSetupTexts(d *clickDriver, replies []usePkt) []string {
	texts := make([]string, 0, len(replies))
	for _, p := range replies {
		texts = append(texts, chatTextBlackbox(d.t, p.data))
	}
	return texts
}

func pickupAllStationReceipt(d *clickDriver, label, condition string) (bool, []string) {
	d.t.Helper()
	marker := "pickupall-" + d.name + "-station-" + label
	command := fmt.Sprintf("execute %s run tellraw @s %q", condition, marker)
	texts := pickupAllSetupTexts(d, pickupAllSetupReplies(d, label, command))
	for _, text := range texts {
		if text == marker {
			return true, texts
		}
	}
	return false, texts
}

func requirePickupAllStation(d *clickDriver, label, condition string) {
	d.t.Helper()
	if ready, replies := pickupAllStationReceipt(d, label, condition); !ready {
		d.t.Fatalf("%s setup %s: predicate %q did not pass, replies %q", d.name, label, condition, replies)
	}
}

func awaitPickupAllOpen(d *clickDriver, menu, size, hotbar int32, items []string) {
	d.t.Helper()
	const sequence = 11
	want := make(map[int32]string, len(items))
	for i, stack := range items {
		want[hotbar+int32(i)] = stack
	}
	x := d.stationX
	sendUseItemOnCursor(d.t, d.pw, x, -60, 8, 1, .5, .875, .5, sequence)
	marker := "pickupall-" + d.name + "-opened"
	sendCommand(d.t, d.pw, fmt.Sprintf("tellraw @s %q", marker))
	var window int32
	var full, fenced bool
	acks := 0
	err := waitPickupAll(d, func(packets []usePkt) bool {
		for _, p := range packets {
			r := protocol.NewPacketReader(p.data)
			switch p.id {
			case server.IDPlayOpenScreen:
				id, a := r.VarInt()
				kind, b := r.VarInt()
				if a != nil || b != nil || id <= 0 || kind != menu || window != 0 {
					d.t.Fatalf("%s: malformed or unexpected Open Screen %x after window %d, want menu %d",
						d.name, p.data, window, menu)
				}
				window = id
			case server.IDPlayContainerClose:
				closed := pickupAllCloseWindow(d.t, p)
				d.t.Logf("%s: opening stream close window=%d current=%d", d.name, closed, window)
				if window != 0 && closed == window {
					d.t.Fatalf("%s: newly opened window %d closed at station %d -60 8, ack11=%d full=%v fence=%v",
						d.name, window, x, acks, full, fenced)
				}
			case server.IDPlayBlockChangedAck:
				if seq, err := r.VarInt(); err == nil && r.Remaining() == 0 && seq == sequence {
					acks++
				}
			case server.IDPlaySystemChatCB:
				fenced = fenced || chatTextBlackbox(d.t, p.data) == marker
			case server.IDPlayContainerContent:
				full = full || window != 0 && pickupAllContent([]usePkt{p}, window, size)
			}
			if window != 0 {
				d.foldPkts([]usePkt{p})
			}
		}
		return window != 0 && acks > 0 && fenced && full && len(d.snap.menu) == int(size) &&
			d.snap.carried == "-" && pickupAllSlotsMatch(d.snap.menu, want)
	})
	if err != nil || d.win != window || acks != 1 {
		d.t.Fatalf("%s: opening station %d -60 8 window=%d active=%d ack11=%d full=%v fence=%v seeded slots=%v want=%v cursor=%s: %v",
			d.name, x, window, d.win, acks, full, fenced, d.snap.menu, want, d.snap.carried, err)
	}
	d.t.Logf("%s: verified station %d -60 8 window=%d state=%d slots=%d ack=%d", d.name, x, window, d.state, size, sequence)
}

func pickupAllCloseWindow(t *testing.T, p usePkt) int32 {
	t.Helper()
	r := protocol.NewPacketReader(p.data)
	window, err := r.VarInt()
	if err != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Close Container %x: %v", p.data, err)
	}
	return window
}

func pickupAllFoldClick(d *clickDriver, tag string, active int32, packets []usePkt) bool {
	d.t.Helper()
	for _, p := range packets {
		if p.id != server.IDPlayContainerClose {
			continue
		}
		window := pickupAllCloseWindow(d.t, p)
		if window == active {
			d.t.Fatalf("%s %s: active window %d closed", d.name, tag, active)
		}
		d.t.Logf("%s %s: close window=%d while active=%d", d.name, tag, window, active)
	}
	_, carried := d.foldPkts(packets)
	if d.win != active {
		d.t.Fatalf("%s %s: active window changed from %d to %d", d.name, tag, active, d.win)
	}
	return carried
}

func clickPickupAll(d *clickDriver, tag string, slot int16, button byte, mode int32, window0 bool, want pickupAllExpected) {
	d.t.Helper()
	active := d.win
	pickupAllFoldClick(d, tag, active, d.sink.take())
	read := func() (int32, map[int32]string) {
		if window0 {
			return d.p0state, d.snap.p0
		}
		return d.state, d.snap.menu
	}
	window := active
	if window0 {
		window = 0
	}
	state, slots := read()
	before := snapAnvil(d).snap
	// A complete transfer into an empty slot predicts an empty cursor.
	// Native may suppress that cursor packet when the prediction matches.
	wholePut := mode == 0 && slots[int32(slot)] == "-" && before.carried != "-" &&
		want.cursor == "-" && want.slots[int32(slot)] == before.carried

	var b protocol.Buffer
	b.VarInt(window)
	if want.sync {
		b.VarInt(state + 999)
	} else {
		b.VarInt(state)
	}
	b.Short(slot)
	b.Byte(button)
	b.VarInt(mode)
	b.VarInt(0) // changed slots
	b.VarInt(0) // predicted empty cursor
	if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	marker := fmt.Sprintf("pickupall-%s-%s", d.name, tag)
	sendCommand(d.t, d.pw, fmt.Sprintf("tellraw @s %q", marker))

	var fenced, carried, full bool
	nextState := state
	err := waitPickupAll(d, func(packets []usePkt) bool {
		cursorPacket := pickupAllFoldClick(d, tag, active, packets)
		carried = carried || cursorPacket
		for _, p := range packets {
			if p.id == server.IDPlaySystemChatCB && chatTextBlackbox(d.t, p.data) == marker {
				fenced = true
			}
		}
		nextState, slots = read()
		full = full || (want.sync && pickupAllContent(packets, 0, 46))
		if !fenced || !pickupAllSlotsMatch(slots, want.slots) {
			return false
		}
		if want.cursor == "" {
			if diffs := diffSnaps(before, d.snap); len(diffs) > 0 {
				d.t.Fatalf("%s %s: no-op changed snapshot: %v", d.name, tag, diffs)
			}
			return true
		}
		if want.sync {
			return full && carried && d.snap.carried == want.cursor
		}
		if nextState == state {
			return false
		}
		if wholePut && !carried {
			d.snap.carried = "-"
			return true
		}
		return carried && d.snap.carried == want.cursor
	})
	if err != nil {
		d.t.Fatalf("%s %s: click receipt window=%d state=%d->%d fence=%v cursor=%q (packet=%v) want=%q slots=%v want=%v: %v",
			d.name, tag, window, state, nextState, fenced, d.snap.carried, carried, want.cursor, slots, want.slots, err)
	}
	d.t.Logf("%s %s: window=%d state=%d->%d cursor=%s", d.name, tag, window, state, nextState, d.snap.carried)
}

func pickupAllSlotsMatch(slots, want map[int32]string) bool {
	for slot, stack := range want {
		if slots[slot] != stack {
			return false
		}
	}
	return true
}

func pickupAllContent(packets []usePkt, window, size int32) bool {
	for _, p := range packets {
		if p.id != server.IDPlayContainerContent {
			continue
		}
		r := protocol.NewPacketReader(p.data)
		id, idErr := r.VarInt()
		_, stateErr := r.VarInt()
		count, countErr := r.VarInt()
		if idErr == nil && stateErr == nil && countErr == nil && id == window && count == size {
			return true
		}
	}
	return false
}

func waitPickupAll(d *clickDriver, observe func([]usePkt) bool) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		if observe(d.sink.take()) {
			return nil
		}
		d.sink.mu.Lock()
		readErr := d.sink.err
		d.sink.mu.Unlock()
		if readErr != nil {
			return readErr
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out waiting for packet receipts")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
