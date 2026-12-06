package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPickBlockContainerDataWireParity(t *testing.T) {
	const name = "PickContentWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	cases := []struct{ block, contents, name string }{
		{"chest", "item replace block 1 -60 0 container.4 with minecraft:stone 3", ""},
		{"red_shulker_box", "item replace block 1 -60 0 container.5 with minecraft:diamond 2", `data merge block 1 -60 0 {CustomName:"Wire Box"}`},
		{"barrel", "", ""},
	}
	run := func(addr string) [][]byte {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		capturePlayCommand(t, peer, "gamemode creative")
		capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
		var patches [][]byte
		for _, tc := range cases {
			capturePlayCommand(t, peer, "setblock 1 -60 0 minecraft:"+tc.block)
			for _, setup := range []struct{ command, key string }{
				{tc.contents, "commands.item.block.set.success"}, {tc.name, "commands.data.block.modified"},
			} {
				if setup.command == "" {
					continue
				}
				confirmed := false
				for _, packet := range capturePlayCommand(t, peer, setup.command) {
					confirmed = confirmed || packet.ID == server.IDPlaySystemChatCB && chatKey(packet.Data) == setup.key
				}
				if !confirmed {
					t.Fatalf("%s missed the setup receipt for %q", addr, setup.command)
				}
			}
			item, _ := world.ItemID(tc.block)
			for _, include := range []bool{false, true} {
				capturePlayCommand(t, peer, "clear @s", server.IDPlayContainerSlot)
				var request protocol.Buffer
				request.Position(1, -60, 0)
				request.Bool(include)
				sendChatWirePacket(t, peer, server.IDPlayPickItemFromBlockSB, request.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				held, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySetHeldItemCB })
				if err != nil || len(held.Data) != 1 || held.Data[0] > 8 {
					cancel()
					t.Fatalf("%s part %s include=%v invalid held slot %x: %v", addr, tc.block, include, held.Data, err)
				}
				slot, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerSlot })
				cancel()
				if err != nil {
					t.Fatalf("%s %s include=%v no slot update: %v", addr, tc.block, include, err)
				}
				r := protocol.NewPacketReader(slot.Data)
				window, windowErr := r.VarInt()
				_, stateErr := r.VarInt()
				index, indexErr := r.Short()
				count, countErr := r.VarInt()
				id, idErr := r.VarInt()
				if windowErr != nil || stateErr != nil || indexErr != nil || countErr != nil || idErr != nil ||
					window != 0 || index != 36+int16(held.Data[0]) || count != 1 || id != item {
					t.Fatalf("%s %s include=%v invalid inventory slot %x", addr, tc.block, include, slot.Data)
				}
				patch := slot.Data[len(slot.Data)-r.Remaining():]
				if !include && !bytes.Equal(patch, []byte{0, 0}) {
					t.Errorf("%s plain %s patch %x, want 0000", addr, tc.block, patch)
				}
				t.Logf("%s %s include=%v patch %x", addr, tc.block, include, patch)
				patches = append(patches, patch)
			}
		}
		return patches
	}
	want, got := run(targets.vanilla), run(targets.mcgo)
	for i, tc := range cases {
		if tc.contents != "" && len(want[2*i+1]) <= 2 {
			t.Errorf("official %s with contents produced an empty patch", tc.block)
		}
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Errorf("%s include=%v patch %x, vanilla %x", cases[i/2].block, i%2 == 1, got[i], want[i])
		}
	}
}
