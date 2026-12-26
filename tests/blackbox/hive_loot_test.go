//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Preserve slot bytes, the command's show_item value and the final
// server-side inventory. The fence also covers commands with no drops.
func hiveItemReply(m *entityReachProbe, i int, command string) string {
	t := m.t
	t.Helper()
	if err := m.client.Command(command); err != nil {
		t.Fatal(err)
	}
	var msg []string
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlayContainerSlot:
			r := protocol.NewPacketReader(q.Data)
			window, e1 := r.VarInt()
			_, e2 := r.VarInt()
			slot, e3 := r.Short()
			if e1 != nil || e2 != nil || e3 != nil || window != 0 || slot != 36 || r.Remaining() == 0 {
				t.Fatalf("invalid slot %x", q.Data)
			}
			msg = append(msg, fmt.Sprintf("%d=%x", slot, q.Data[len(q.Data)-r.Remaining():]))
		case server.IDPlaySystemChatCB:
			raw, err := nbt.ReadUnnamed(bytes.NewReader(q.Data))
			if err != nil {
				t.Fatal(err)
			}
			msg = append(msg, fmt.Sprint(raw))
		case server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
			t.Fatalf("%s unexpected %x %x", command, q.ID, q.Data)
		}
	}
	if err := compactSaveFence(m.ctx, m.client, fmt.Sprintf("slot-%d", i), watch); err != nil {
		t.Fatal(err)
	}
	after := m.query(m.client.EntityID, watch)
	if after["SelectedItemSlot"] != int32(0) {
		t.Fatalf("%s changed selected slot", command)
	}
	return fmt.Sprintf("%v |%s", after["Inventory"], strings.Join(msg, " "))
}

func TestHiveLootParity(t *testing.T) {
	runEntityReach(t, "SilkCensus", func(m *entityReachProbe) {
		t := m.t
		blocks := []string{
			`beehive`,
			`bee_nest`,
			`beehive[honey_level=5]`,
			`bee_nest[honey_level=1]`,
			`bee_nest[honey_level=0]{bees:[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]}`,
			`beehive[honey_level=2]{bees:[{entity_data:{id:"bee",HasNectar:1b,CustomName:"Bee",Age:-91},ticks_in_hive:8,min_ticks_in_hive:300}]}`,
			`bee_nest[honey_level=5]{flower_pos:[I;1,3,-9],bees:[{entity_data:{id:"bee",Tags:["Flower"],Health:4.5f},ticks_in_hive:4,min_ticks_in_hive:999},{entity_data:{id:"cow"},ticks_in_hive:-1,min_ticks_in_hive:0}]}`,
			`beehive[honey_level=4]{bees:[{entity_data:{id:"bee",q:1,a:2},ticks_in_hive:1,min_ticks_in_hive:3}],components:{"minecraft:custom_name":"Named","minecraft:custom_data":{foo:"Hello"}}}`,
			`bee_nest[honey_level=5]{bees:[{entity_data:{id:"bee",q:1,a:2,Health:2.0f},ticks_in_hive:212,min_ticks_in_hive:666}],components:{"minecraft:block_state":{honey_level:"0"},"minecraft:bees":[],"minecraft:custom_name":"Home"}}`,
			`beehive[honey_level=1]{bees:[{},{entity_data:{id:"bee",silent:1b},ticks_in_hive:7b,min_ticks_in_hive:100s},{entity_data:{id:"fireball"},ticks_in_hive:2,min_ticks_in_hive:4}]}`,
			`beehive{components:{"minecraft:bees":[{entity_data:{id:"bee"},ticks_in_hive:5,min_ticks_in_hive:7}],"minecraft:repair_cost":7}}`,
			`bee_nest[honey_level=5]{bees:[{entity_data:{id:"bad"},ticks_in_hive:5,min_ticks_in_hive:7}],flower_pos:[I;3,4,5]}`,
		}
		var rows []string
		for _, block := range blocks {
			for _, tool := range []string{"diamond_axe[enchantments={silk_touch:1}]", "diamond_axe"} {
				m.command("clear @s")
				m.command("setblock 2 -60 0 stone strict")
				m.command("setblock 2 -60 0 " + block + " strict")
				if !m.witness("if block 2 -60 0 " + strings.Split(block, "{")[0]) {
					t.Fatal(block)
				}
				rows = append(rows, hiveItemReply(m, len(rows), "loot replace entity @s weapon.mainhand mine 2 -60 0 "+tool))
			}
		}
		checkHiveRows(t, "hive drops", rows, "ea4839cb4c1b348e4324850cb8ecf1d9e0b1e37ac4d791a25654ad74bb4ade2f")
	})
}

func TestHiveItemHoverParity(t *testing.T) {
	runEntityReach(t, "HiveReports", func(m *entityReachProbe) {
		var rows []string
		for i, input := range []string{
			`bee_nest[!bees]`,
			`beehive[!block_state]`,
			`beehive[!bees,!block_state]`,
			`stone[bees=[]]`,
			`stone[block_state={}]`,
			`stone[bees=[],block_state={a:"1",q:"q"}]`,
			`bee_nest[bees=[],block_state={}]`,
			`stone[!bees,!block_state]`,
			`beehive[bees=[{entity_data:{id:"bee",Age:3,CustomName:"L"},ticks_in_hive:7,min_ticks_in_hive:5}]]`,
		} {
			m.command("clear @s")
			rows = append(rows, hiveItemReply(m, i, "item replace entity @s weapon.mainhand with "+input))
		}
		checkHiveRows(m.t, "hover items", rows, "c0522f1276c82d56a80928cd1d2bd870f9287e06aedb345d99b3d3018bc9d090")
	})
}
