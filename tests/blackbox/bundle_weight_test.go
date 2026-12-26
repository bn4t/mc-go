//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBundleWeightParity(t *testing.T) {
	inputs := [][2]string{
		{`bundle`, `stone[max_stack_size=16] 16`},
		{`bundle[bundle_contents=[{id:"stone",count:32}]]`, `dirt[max_stack_size=10] 10`},
		{`bundle[bundle_contents=[{id:"stone",count:20}]]`, `dirt[max_stack_size=8] 8`},
		{`bundle[bundle_contents=[{id:"stone",count:3,components:{"minecraft:max_stack_size":4}}]]`, `dirt 64`},
		{`bundle[bundle_contents=[{id:"stone",count:16}]]`, `gold_nugget[max_stack_size=80] 80`},
		{`bundle[bundle_contents=[{id:"bee_nest",components:{"minecraft:bees":[],"minecraft:block_state":{honey_level:"0"}}}]]`, ``},
		{`bundle[bundle_contents=[{id:"stone",components:{"!minecraft:block_state":{}}}]]`, ``},
		{`bundle[bundle_contents=[{id:"bundle",components:{"minecraft:bundle_contents":[]}}]]`, ``},
		{`bundle[bundle_contents=[{id:"light",components:{"minecraft:block_state":{level:"15"}}}]]`, ``},
		{`bundle[bundle_contents=[{id:"beehive",components:{"minecraft:bees":[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:8}]}}]]`, `dirt 19`},
		{`bundle[!bundle_contents]`, `stone 12`},
		{`bundle`, `bundle[!bundle_contents]`},
		{`bundle[bundle_contents=[{id:"stone",count:59}]]`, `bundle[!bundle_contents]`},
		{`bundle[bundle_contents=[{id:"stone",count:59}]]`, `bundle`},
		{`bundle[bundle_contents=[{id:"stone",count:40}]]`, `stone[max_stack_size=16] 16`},
		{`bundle[bundle_contents=["dirt","stone"]]`, `dirt 32`},
	}
	runBundleWeightClicks(t, "MeasuredPacks", inputs, false, "5d4b21549dec56d63c87d840bfaa43d89ab267b5f1be05360a70230c5c28ed59")
}

func TestBundleMergingParity(t *testing.T) {
	inputs := [][2]string{
		{`bundle[bundle_contents=[{id:'stone',count:2,components:{max_stack_size:7}}]]`, `stone[max_stack_size=7] 7`},
		{`bundle[bundle_contents=[{id:'stone',count:2,components:{custom_data:{q:1,a:2}}}]]`, `stone[custom_data={a:2,q:1}] 61`},
		{`bundle[bundle_contents=[{id:'stone',count:2,components:{custom_data:{a:2,q:1}}}]]`, `stone[custom_data={q:1,a:2}] 61`},
		{`bundle[bundle_contents=[{id:'bee_nest',components:{bees:[]}}]]`, `bee_nest 4`},
		{`bundle[bundle_contents=[{id:'bee_nest',components:{block_state:{honey_level:'0'}}}]]`, `bee_nest 4`},
		{`bundle[bundle_contents=[{id:'bundle',components:{bundle_contents:[]}}]]`, `bundle`},
		{`bundle[bundle_contents=[{id:'stone',count:48}]]`, `dirt[bundle_contents=[]] 5`},
		{`bundle[bundle_contents=[{id:'stone',count:32}]]`, `bee_nest[bees=[{entity_data:{id:'bee'},ticks_in_hive:3,min_ticks_in_hive:67}]]`},
		{`bundle[bundle_contents=[{id:'stone',count:6}]]`, `stone[!max_stack_size]`},
		{`bundle[bundle_contents=[{id:'stone',count:56}]]`, `stone[bundle_contents=['stone']] 3`},
		{`bundle[bundle_contents=[{id:'stone',count:32}]]`, `shulker_box`},
		{`bundle`, `bundle[max_stack_size=8] 2`},
		{`bundle[bundle_contents=[{id:'stone',count:32}]]`, `bundle[max_stack_size=8] 8`},
		{`stone[bundle_contents=['dirt']]`, `paper 4`},
		{`bundle[bundle_contents=['dirt']]`, `bundle[!bundle_contents]`},
		{`bundle[!bundle_contents]`, `stone[bundle_contents=['paper']] 3`},
		{`bundle[bundle_contents=[{id:'stone',count:64},'stone']]`, `dirt 22`},
		{`bundle[bundle_contents=[{id:'stone',count:60}]]`, `dirt[max_stack_size=99] 99`},
		{`bundle[bundle_contents=[{id:'bee_nest',components:{bees:[]}}]]`, `stone 64`},
		{`bundle[bundle_contents=[{id:'stone',count:1,components:{max_stack_size:3}}]]`, `stone[max_stack_size=7] 7`},
	}
	runBundleWeightClicks(t, "MoreWeights", inputs, false, "13c45eddb315ed8aaecabd45dedb98d51cba45956cd9e095fad3eab153382fc1")
	runBundleWeightClicks(t, "BackWeights", inputs, true, "4f0c56fe214a676001590a8d242e96635bf7943221ac97d5d81b411f6eb22ef0")
}

// Send an old revision to get the full menu, including the carried
// stack after each click. Compare it alongside the actual inventory.
func runBundleWeightClicks(t *testing.T, actor string, inputs [][2]string, reverse bool, digest string) {
	t.Helper()
	runEntityReach(t, actor, func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		v := &crafterMenuViewer{peer: m.client}
		var rows []string
		for i, tc := range inputs {
			m.command("clear @s")
			for j, item := range tc {
				if item != "" {
					movingBorderReply(t, m.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", j+1, item)), "commands.item.entity.set.success.single")
				}
			}
			waitInventoryFrames(m, func(conformance.Packet) {})
			click := func(slot int16, button byte) {
				v.sendPredictedClick(t, -1, slot, button, 0, server.ItemStack{}, false, nil)
				var snap []byte
				after := m.query(m.client.EntityID, func(q conformance.Packet) {
					if q.ID != server.IDPlayContainerContent {
						return
					}
					r := protocol.NewPacketReader(q.Data)
					window, e1 := r.VarInt()
					state, e2 := r.VarInt()
					if e1 != nil || e2 != nil || window != 0 || state < 0 || snap != nil {
						t.Fatalf("click %d %x", i, q.Data)
					}
					snap = q.Data[len(q.Data)-r.Remaining():]
				})
				if len(snap) == 0 {
					t.Fatalf("no inventory receipt %d slot %d", i, slot)
				}
				rows = append(rows, fmt.Sprintf("%d %d %d %x %v", i, slot, button, snap, after["Inventory"]))
			}
			if reverse {
				click(38, 0)
				click(37, 0)
				click(39, 0)
				click(37, 1)
			} else if tc[1] != "" {
				click(37, 0)
				click(38, 0)
				click(39, 0)
				click(39, 1)
			} else {
				click(37, 1)
			}
			click(40, 0)
		}
		checkHiveRows(t, "bundle clicks", rows, digest)
	})
}
