//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Use the same four values in both orders. Item command placement retains
// the sequence, even though the resulting stacks have the same properties.
func TestItemComponentOrderParity(t *testing.T) {
	runMobAirProbe(t, "SlotOrder", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode survival")
		components := []struct{ input, packet string }{
			{`custom_data={x:1}`, "000a030001780000000100"},
			{`custom_name="Wanted"`, "0608000657616e746564"},
			{"repair_cost=2", "1302"},
			{"damage=1", "0301"},
		}
		for index, keys := range [][]int{
			{0, 1}, {1, 0}, {2, 1}, {1, 2}, {0, 2}, {2, 0}, {3, 1}, {1, 3},
			{3, 0}, {0, 3}, {2, 3}, {3, 2}, {0, 1, 2}, {2, 1, 0}, {3, 0, 1, 2}, {2, 1, 0, 3},
		} {
			var args []string
			var want protocol.Buffer
			want.VarInt(0)
			want.VarInt(int32(index + 2))
			want.Short(int16(index + 9))
			want.VarInt(1)
			want.VarInt(964) // diamond sword on 776
			want.VarInt(int32(len(keys)))
			want.VarInt(0)
			for _, k := range keys {
				args = append(args, components[k].input)
				data, err := hex.DecodeString(components[k].packet)
				if err != nil {
					t.Fatal(err)
				}
				want.Raw(data)
			}
			cmd := fmt.Sprintf("item replace entity @s inventory.%d with diamond_sword[%s]", index, strings.Join(args, ","))
			checkComponentSlot(p, index, cmd, want.Bytes())
		}
	})
}

// A chest reads components from an NBT compound. Even reversed input
// keys can give the same sequence when the resulting stack leaves it.
func TestItemNativeComponentOrderParity(t *testing.T) {
	runMobAirProbe(t, "NbtOrder", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode survival")
		for i, tc := range []struct{ item, packet string }{
			{`id:"minecraft:salmon_bucket",components:{"minecraft:custom_name":"Tide","minecraft:salmon/size":"small","minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b}}`, "000200090198080300060800045469646557003b0a0500064865616c7468400000000100044e6f41490100"},
			{`id:"minecraft:axolotl_bucket",components:{"minecraft:custom_name":"Tide","minecraft:axolotl/variant":"lucy","minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b}}`, "0003000a019b080300060800045469646569003b0a0500064865616c7468400000000100044e6f41490100"},
			{`id:"minecraft:tropical_fish_bucket",components:{"minecraft:custom_name":"Tide","minecraft:tropical_fish/pattern":"kob","minecraft:tropical_fish/base_color":"blue","minecraft:tropical_fish/pattern_color":"red","minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b}}`, "0004000b019a0805005b0e5a0b060800045469646559003b0a0500064865616c7468400000000100044e6f41490100"},
			{`id:"minecraft:salmon_bucket",components:{"minecraft:bucket_entity_data":{Health:2.0f,NoAI:1b},"minecraft:salmon/size":"large","minecraft:custom_name":"Tide"}`, "0005000c0198080300060800045469646557023b0a0500064865616c7468400000000100044e6f41490100"},
			{`id:"minecraft:diamond_sword",components:{"minecraft:custom_data":{x:1},"minecraft:custom_name":"Wanted"}`, "0006000d01c40702000608000657616e746564000a030001780000000100"},
			{`id:"minecraft:diamond_sword",components:{"minecraft:custom_name":"Wanted","minecraft:custom_data":{x:1}}`, "0007000e01c40702000608000657616e746564000a030001780000000100"},
		} {
			p.command("setblock 8 -60 8 air")
			p.command("setblock 8 -60 8 chest{Items:[{Slot:0b,count:1," + tc.item + "}]}")
			cmd := fmt.Sprintf("item replace entity @s inventory.%d from block 8 -60 8 container.0", i)
			want, err := hex.DecodeString(tc.packet)
			if err != nil {
				t.Fatal(err)
			}
			checkComponentSlot(p, i, cmd, want)
		}
	})
}

func checkComponentSlot(p *mobAirProbe, index int, cmd string, want []byte) {
	t := p.t
	t.Helper()
	if err := p.client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	n := 0
	watch := func(pkt conformance.Packet) {
		switch pkt.ID {
		case server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetPlayerInventory:
			n++
			if n != 1 || pkt.ID != server.IDPlayContainerSlot || !bytes.Equal(pkt.Data, want) {
				t.Fatalf("%s packet %d %#x %x, want container slot %x", cmd, n, pkt.ID, pkt.Data, want)
			}
		}
	}
	if err := compactSaveFence(p.ctx, p.client, fmt.Sprintf("component-order-%d", index), watch); err != nil {
		t.Fatal(err)
	}
	p.query(p.client.EntityID, watch)
	if n == 0 {
		t.Fatalf("missing slot after %s", cmd)
	}
}
