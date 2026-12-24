package blackbox

import (
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Map recipe gestures depend on the cursor and the active window revision
// published by the previous gesture. Client Status's statistics request
// runs after the click in the same Play packet queue on both endpoints.
func clickMapMenu(d *clickDriver, tag string, slot int16, button byte, mode int32) {
	d.t.Helper()
	d.fold()
	var click protocol.Buffer
	click.VarInt(d.win)
	click.VarInt(d.state)
	click.Short(slot)
	click.Byte(button)
	click.VarInt(mode)
	click.VarInt(0)
	click.VarInt(0)
	if d.debug {
		d.t.Logf("%s map-menu send %s window=%d state=%d slot=%d button=%d mode=%d",
			d.name, tag, d.win, d.state, slot, button, mode)
	}
	if err := d.pw.WritePacket(server.IDPlayClickContainerSB, click.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	awaitMapMenuAction(d, tag, true)
}

func awaitMapMenuAction(d *clickDriver, tag string, inferEmptyCursor bool) {
	d.t.Helper()
	awaitMenuAction(d, tag, inferEmptyCursor, nil)
}

// The statistics reply follows the click in the play queue, even when
// there are no changed slots. Keep intermediate packets for wire checks.
func awaitMenuAction(d *clickDriver, tag string, inferEmptyCursor bool, inspect func(usePkt)) {
	d.t.Helper()
	if err := d.pw.WritePacket(server.IDPlayClientStatusSB, []byte{1}); err != nil {
		d.t.Fatal(err)
	}
	var touched, carried bool
	receipts := 0
	observe := func(pkts []usePkt) {
		mt, sc := d.foldPkts(pkts)
		touched, carried = touched || mt, carried || sc
		for _, p := range pkts {
			if inspect != nil {
				inspect(p)
			}
			if p.id == server.LatestVersion().IDs.PlayAwardStats {
				receipts++
			}
		}
	}
	// Keep the original sound settling so distinct takes retain their
	// original observations. The quiet interval itself is not a receipt.
	settleUse(d.t, d.sink, observe, tag)
	for deadline := time.Now().Add(15 * time.Second); receipts == 0 && time.Now().Before(deadline); {
		d.sink.mu.Lock()
		err := d.sink.err
		d.sink.mu.Unlock()
		if err != nil {
			d.t.Fatalf("%s %s waiting for owner statistics receipt: %v", d.name, tag, err)
		}
		time.Sleep(20 * time.Millisecond)
		observe(d.sink.take())
	}
	if receipts != 1 {
		d.t.Fatalf("%s %s got %d owner statistics replies", d.name, tag, receipts)
	}
	if inferEmptyCursor && touched && !carried {
		d.snap.carried = "-"
	}
}

// Map creation can publish its inventory change after the stats
// reply. Both creative-mode gestures leave the empty map in hand.
// Require the exact new ID in this window's player slots before use.
func awaitCreatedMap(d *clickDriver, tag string, id int32) int16 {
	d.t.Helper()
	awaitMapMenuAction(d, tag, false)
	found := int16(-1)
	want := mapMenuFilled(id)
	d.awaitSnapshot(tag+" "+want, func(s clickSnap) bool {
		for i := int16(3); i < 39; i++ {
			if s.menu[int32(i)] == want {
				found = i
				return true
			}
		}
		return false
	})
	return found
}

func mapMenuFilled(id int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: id + 1})
}

func mapMenuPaper(count int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs["paper"], Count: count})
}
