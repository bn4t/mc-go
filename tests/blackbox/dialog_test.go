package blackbox

// TestDialogPacketsParity pins /dialog on the wire: a show writes
// show_dialog carrying the dialog's Holder (registry index + 1 as one
// VarInt) ahead of the sendSuccess chat, a clear writes an empty
// clear_dialog ahead of its chat, and the parse/lookup errors stay
// chat-only. The dialog registry's entry order comes from the same
// captured registries packet the client already holds, so the holder
// bytes compare verbatim on both servers.

import (
	"fmt"
	"testing"
)

func TestDialogPacketsParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		"dialog show @s minecraft:server_links",
		"dialog show @s minecraft:quick_actions",
		"dialog show @s minecraft:custom_options",
		"dialog show @s minecraft:no_such_dialog",
		"dialog show @e minecraft:server_links",
		"dialog clear @s",
		"dialog clear @e",
	}

	const show, clear = 0x8c, 0x8b
	wanted := []int32{show, show, show, 0, 0, clear, 0}
	run := func(addr string) [][]string {
		peer := openChatTestPeer(t, addr, "P")
		var out [][]string
		for i, cmd := range cmds {
			var evs []string
			var packetID int32
			for _, p := range capturePlayCommand(t, peer, cmd, show, clear) {
				if p.ID == show || p.ID == clear {
					if packetID != 0 || len(evs) != 0 {
						t.Fatalf("%q sent a repeated or late dialog packet", cmd)
					}
					packetID = p.ID
					evs = append(evs, fmt.Sprintf("pkt %#x %q", p.ID, p.Data))
				} else if tree, ok := componentTree(fmt.Sprintf("%#x:%s", p.ID, p.Data), true); ok {
					evs = append(evs, "chat "+maskUUID(tree))
				}
			}
			if packetID != wanted[i] || len(evs) == 0 {
				t.Fatalf("%q returned packet %#x and events %v", cmd, packetID, evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if fmt.Sprintf("%v", want[i]) != fmt.Sprintf("%v", got[i]) {
			t.Errorf("cmd %q:\n  vanilla %v\n  mc-go   %v", cmd, want[i], got[i])
		}
	}
}
