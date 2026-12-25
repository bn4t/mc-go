package blackbox

// TestBlockEntityPiggybackParity pins vanilla's ChunkHolder
// broadcastChanges ordering: block_entity_data rides the same
// tick-end flush as the block update and lands right after it, not at
// write time. Only block entities whose getUpdatePacket is non-null
// emit — signs do, empty chests and furnaces do not.
//
// The script setblocks a chest, an oak sign and a furnace. Both
// servers must produce: one block_update per setblock, one
// block_entity_data for the sign alone, and a byte-identical sign
// payload after the block update.

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestBlockEntityPiggybackParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	type ev struct {
		id   byte
		body []byte
	}
	run := func(addr string) []ev {

		t.Helper()
		c := &combatClock{t: t, peer: openChatTestPeer(t, addr, "P")}
		c.freezeAt(4, 8.5, -59, 15, map[[2]int32]bool{{0, 0}: true})
		c.waitForEntityTicks([2]int32{0, 0})
		c.command("scoreboard objectives add FlushTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		ids := server.LatestVersion().IDs
		c.extra = []int32{server.IDPlayBlockEntityData, server.IDPlayBlockUpdateCB, ids.PlaySectionBlocksUpdate}
		var events []ev
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayBlockEntityData, server.IDPlayBlockUpdateCB, ids.PlaySectionBlocksUpdate:
				events = append(events, ev{byte(p.ID), p.Data})
			}
		}
		// A fixed delay can let two commands queue for the same tick,
		// turning independent block updates into a section update. Observe
		// each flush, including the quiet tail, before issuing the next write.
		for i, block := range []string{"chest", "oak_sign", "furnace"} {
			start := len(events)
			c.command(fmt.Sprintf("setblock %d -59 10 minecraft:%s", 8+i, block), "commands.setblock.success")
			c.advance(1)
			c.waitPlayerFrames("FlushTicks", 2)
			batch := events[start:]
			n := 1
			if block == "oak_sign" {
				n = 2
			}
			if len(batch) != n || batch[0].id != server.IDPlayBlockUpdateCB || n == 2 && batch[1].id != server.IDPlayBlockEntityData {
				t.Fatalf("%s flush got %+v", block, batch)
			}
			for j, event := range batch {
				r := protocol.NewPacketReader(event.body)
				x, y, z, err := r.Position()
				if err != nil || int(x) != 8+i || y != -59 || z != 10 {
					t.Fatalf("%s packet %#x position %d %d %d: %v", block, event.id, x, y, z, err)
				}
				if j == 0 {
					state, err := r.VarInt()
					name, ok := world.StateOwner(world.Block(state))
					if err != nil || !ok || name != block || r.Remaining() != 0 {
						t.Fatalf("%s block update %x", block, event.body)
					}
				}
			}
		}
		return events
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	ids := func(evs []ev) string {
		var out string
		for _, e := range evs {
			out += fmt.Sprintf("%02x ", e.id)
		}
		return out
	}
	if len(want) != len(got) {
		t.Fatalf("packet count: vanilla=[%s] mc-go=[%s]", ids(want), ids(got))
	}
	for i := range want {
		if want[i].id != got[i].id {
			t.Fatalf("packet %d id: vanilla=%02x mc-go=%02x\nvanilla=[%s]\nmc-go=[%s]",
				i, want[i].id, got[i].id, ids(want), ids(got))
		}
		if !bytes.Equal(want[i].body, got[i].body) {
			t.Fatalf("packet %d (%02x) body differs:\nvanilla %x\nmc-go    %x",
				i, want[i].id, want[i].body, got[i].body)
		}
	}
}
