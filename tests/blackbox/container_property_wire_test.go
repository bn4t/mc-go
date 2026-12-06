package blackbox

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestContainerInitialPropertiesWireParity(t *testing.T) {
	const name = "MenuDataWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	blocks := []string{"anvil", "furnace", "blast_furnace", "smoker", "brewing_stand", "enchanting_table", "loom", "stonecutter", "crafter", "beacon"}
	type property struct{ index, value int16 }
	run := func(addr string) map[string][]property {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		capturePlayCommand(t, peer, "gamemode creative")
		capturePlayCommand(t, peer, "tick freeze")
		capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
		out := make(map[string][]property, len(blocks))
		for i, block := range blocks {
			capturePlayCommand(t, peer, "setblock 1 -60 0 minecraft:"+block)
			var hit protocol.Buffer
			hit.VarInt(0)
			hit.Position(1, -60, 0)
			hit.VarInt(1)
			hit.Float(0.5)
			hit.Float(1)
			hit.Float(0.5)
			hit.Bool(false)
			hit.Bool(false)
			hit.VarInt(int32(i + 1))
			sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, hit.Bytes())
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			open, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayOpenScreen })
			cancel()
			if err != nil {
				t.Fatalf("%s did not open %s: %v", addr, block, err)
			}
			window, err := protocol.NewPacketReader(open.Data).VarInt()
			if err != nil || window <= 0 {
				t.Fatalf("%s invalid window for %s: %x", addr, block, open.Data)
			}
			for _, packet := range capturePlayCommand(t, peer, "version", server.IDPlayContainerProperty) {
				if packet.ID != server.IDPlayContainerProperty {
					continue
				}
				r := protocol.NewPacketReader(packet.Data)
				id, idErr := r.VarInt()
				index, indexErr := r.Short()
				value, valueErr := r.Short()
				if idErr != nil || indexErr != nil || valueErr != nil || r.Remaining() != 0 || id != window {
					t.Fatalf("%s %s invalid property body %x for window %d", addr, block, packet.Data, window)
				}
				if block == "enchanting_table" && index == 3 {
					value = 0 // initial player enchantment seed varies by world
				}
				out[block] = append(out[block], property{index, value})
			}
			var close protocol.Buffer
			close.VarInt(window)
			sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
			capturePlayCommand(t, peer, "version")
		}
		return out
	}
	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for _, block := range blocks {
		if len(want[block]) == 0 {
			t.Errorf("%s: official server sent no opening properties", block)
		}
		if !reflect.DeepEqual(got[block], want[block]) {
			t.Errorf("%s: mc-go %v, vanilla %v", block, got[block], want[block])
		} else {
			t.Logf("%s %v", block, want[block])
		}
	}
}
