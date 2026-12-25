package blackbox

// Ender-chest parity: the menu opens over the player's own ender
// storage, clicks move stacks between that storage and the player, and
// the storage follows the player across close, reopen, and the block
// being broken. One script runs on both servers; logical slot state is
// compared after every step, and the open title bytes exactly.

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestEnderChestParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("EnderV", "EnderM"),
	}, nil)
	defer tg.cleanup()

	steps := []struct {
		tag        string
		slot       int16
		button     byte
		mode       int32
		closeFirst bool
		reopen     bool
		moveChest  bool
		expectOpen bool
		updated    []int16
		cursor     string
	}{
		{tag: "setup", expectOpen: true},
		{tag: "pickup-dirt", slot: 54, button: 0, mode: 0, updated: []int16{54}, cursor: fmt.Sprintf("%d#64", world.ItemIDs["dirt"])},
		{tag: "place-ender0", slot: 0, button: 0, mode: 0, updated: []int16{0}},
		{tag: "half-cobble", slot: 55, button: 1, mode: 0, updated: []int16{55}, cursor: fmt.Sprintf("%d#16", world.ItemIDs["cobblestone"])},
		{tag: "place-one", slot: 2, button: 1, mode: 0, updated: []int16{2}, cursor: fmt.Sprintf("%d#15", world.ItemIDs["cobblestone"])},
		{tag: "merge-rest", slot: 2, button: 0, mode: 0, updated: []int16{2}},
		{tag: "shift-ender0", slot: 0, button: 0, mode: 1, updated: []int16{0, 62}},
		{tag: "shift-player", slot: 55, button: 0, mode: 1, updated: []int16{55, 2}},
		{tag: "close", closeFirst: true},
		{tag: "reopen", reopen: true, expectOpen: true},
		{tag: "close2", closeFirst: true},
		{tag: "break-move", moveChest: true, expectOpen: true},
	}

	run := func(addr, name string) ([]clickSnap, [][]byte) {
		d := newClickDriverOn(t, addr, name, "minecraft:ender_chest", 2, [][2]string{
			{"hotbar.0", "minecraft:dirt 64"},
			{"hotbar.1", "minecraft:cobblestone 32"},
		}, [][2]string{
			{"enderchest.1", "minecraft:oak_planks 16"},
		})
		snaps := make([]clickSnap, 0, len(steps))
		var titles [][]byte
		seq := int32(12)
		for _, s := range steps {
			switch {
			case s.closeFirst:
				d.close()
			case s.reopen:
				d.reopen(d.stationX, -61, 0, seq, s.tag)
			case s.moveChest:
				sendCommand(t, d.pw, fmt.Sprintf("setblock %d -61 0 minecraft:air", d.stationX))
				if !digSentinel(t, d.pw, d.sink, "BRK", 10*time.Second) {
					t.Fatalf("%s: no break", name)
				}
				newX := d.stationX + 1
				sendCommand(t, d.pw, fmt.Sprintf("setblock %d -61 0 minecraft:ender_chest", newX))
				if !digSentinel(t, d.pw, d.sink, "SB2", 10*time.Second) {
					t.Fatalf("%s: no setblock2", name)
				}
				d.sink.take()
				d.reopen(newX, -61, 0, seq, s.tag)
			case !s.expectOpen:
				d.click(s.tag, s.slot, s.button, s.mode, false, false, s.updated...)
				if s.cursor != "" {
					d.awaitSnapshot(s.tag, func(snap clickSnap) bool { return snap.carried == s.cursor })
				}
			}
			if s.expectOpen {
				openSeq := int32(11)
				if s.reopen || s.moveChest {
					openSeq = seq
					seq++
				}
				d.requireChestContent(s.tag, openSeq)
				v := judgeUse(d.opened)
				titles = append(titles, v.title)
			}
			cp := clickSnap{carried: d.snap.carried, menu: map[int32]string{}, p0: map[int32]string{}}
			for k, v := range d.snap.menu {
				cp.menu[k] = v
			}
			for k, v := range d.snap.p0 {
				cp.p0[k] = v
			}
			snaps = append(snaps, cp)
		}
		return snaps, titles
	}

	want, wantTitles := run(tg.vanilla, "EnderV")
	got, gotTitles := run(tg.mcgo, "EnderM")
	for i, s := range steps {
		if diffs := diffSnaps(want[i], got[i]); len(diffs) > 0 {
			for _, df := range diffs {
				t.Errorf("step %s: %s", s.tag, df)
			}
		}
	}
	for i := range wantTitles {
		if !bytes.Equal(wantTitles[i], gotTitles[i]) {
			t.Errorf("open %d: title vanilla=%x mc-go=%x", i, wantTitles[i], gotTitles[i])
		}
	}
}
