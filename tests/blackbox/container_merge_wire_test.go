//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each grant starts with one occupied slot. A merge updates slot 36
// to count two. A separate stack appears in slot 37 with count one.
func TestContainerMergeParity(t *testing.T) {
	inputs := []struct {
		initial, grant string
		merge          bool
	}{
		{`barrel`, `barrel[container=[]]`, true},
		{`barrel`, `barrel[!container]`, false},
		{`barrel[container=[]]`, `barrel[container=[]]`, true},
		{`barrel[!container]`, `barrel[!container]`, true},
		{`barrel[container=[]]`, `barrel[!container]`, false},
		{`stone`, `stone[container=[]]`, false},
		{`stone`, `stone[!container]`, true},
		{`stone[container=[]]`, `stone[container=[]]`, true},
		{`stone[!container]`, `stone[!container]`, true},
		{`stone[container=[]]`, `stone[!container]`, false},
		{`copper_chest`, `copper_chest[container=[]]`, false},
		{`copper_chest`, `copper_chest[!container]`, true},
		{`copper_chest[container=[]]`, `copper_chest[container=[]]`, true},
		{`copper_chest[!container]`, `copper_chest[!container]`, true},
		{`copper_chest[container=[]]`, `copper_chest[!container]`, false},
		{`oak_shelf`, `oak_shelf[container=[]]`, true},
		{`oak_shelf`, `oak_shelf[!container]`, false},
		{`oak_shelf[container=[]]`, `oak_shelf[container=[]]`, true},
		{`oak_shelf[!container]`, `oak_shelf[!container]`, true},
		{`oak_shelf[container=[]]`, `oak_shelf[!container]`, false},
		{`chest`, `chest[container=[]]`, true},
		{`chest`, `chest[!container]`, false},
		{`chest[container=[]]`, `chest[container=[]]`, true},
		{`chest[!container]`, `chest[!container]`, true},
		{`chest[container=[]]`, `chest[!container]`, false},
		{`campfire`, `campfire[container=[]]`, true},
		{`campfire`, `campfire[!container]`, false},
		{`campfire[container=[]]`, `campfire[container=[]]`, true},
		{`campfire[!container]`, `campfire[!container]`, true},
		{`campfire[container=[]]`, `campfire[!container]`, false},
		{`barrel`, `barrel[container=[{slot:1,item:{id:"stone",count:1}}]]`, false},
		{`barrel[container=[{slot:1,item:{id:"stone",count:1}}]]`, `barrel[container=[{slot:1,item:{id:"stone",count:1}}]]`, true},
		{`barrel[container=[{slot:27,item:{id:"stone",count:1}}]]`, `barrel[container=[{slot:27,item:{id:"stone",count:1}}]]`, true},
		{`barrel[container=[{slot:255,item:{id:"stone",count:1}}]]`, `barrel[container=[{slot:255,item:{id:"stone",count:1}}]]`, true},
		{`barrel[container=[{slot:255,item:{id:"stone",count:1}}]]`, `barrel[container=[{slot:255,item:{id:"stone",count:2}}]]`, false},
		{`barrel[container=[{slot:255,item:{id:"stone",count:1}}]]`, `barrel[container=[{slot:254,item:{id:"stone",count:1}}]]`, false},
		{`stone[container=[{slot:3,item:{id:"stone",count:1}}]]`, `stone[container=[{slot:3,item:{id:"stone",count:1}}]]`, true},
		{`shulker_box[container=[{slot:3,item:{id:"stone",count:1}}]]`, `shulker_box[container=[{slot:3,item:{id:"stone",count:1}}]]`, false},
		{`barrel[lock={items:"stick"}]`, `barrel[lock={items:"minecraft:stick"}]`, true},
		{`barrel[container_loot={loot_table:"foo"}]`, `barrel[container_loot={loot_table:"minecraft:foo",seed:0}]`, true},
		{`barrel[container=[{slot:1,item:"stone"}]]`, `barrel[container=[{slot:1,item:{id:"minecraft:stone",count:1}}]]`, true},
		{`barrel[container=[{slot:1,item:"stone"}]]`, `barrel[custom_name="Here",container=[{slot:1,item:"stone"}]]`, false},
		{`barrel[custom_name="Here",container=[{slot:1,item:"stone"}]]`, `barrel[container=[{slot:1,item:"stone"}],custom_name="Here"]`, true},
		{`barrel[container=[{slot:31,item:"barrel"}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[]}}}]]`, false},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[]}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[]}}}]]`, true},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"!minecraft:container":{}}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"!minecraft:container":{}}}}]]`, true},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"!minecraft:container":{}}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[]}}}]]`, false},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, true},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:6}}]}}}]]`, false},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:254,item:{id:"paper",count:7}}]}}}]]`, false},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, `barrel[container=[{slot:8,item:{id:"barrel",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:7}}]}}}]]`, false},
		{`shulker_box[container=[{slot:1,item:"stone"}]]`, `shulker_box[container=[{slot:1,item:"stone"}]]`, false},
		{`barrel[max_stack_size=1,container=[{slot:1,item:"stone"}]]`, `barrel[max_stack_size=1,container=[{slot:1,item:"stone"}]]`, false},
		{`barrel[max_stack_size=2,container=[{slot:1,item:"stone"}]]`, `barrel[max_stack_size=2,container=[{slot:1,item:"stone"}]]`, true},
		{`shulker_box[max_stack_size=4,container=[{slot:1,item:"stone"}]]`, `shulker_box[max_stack_size=4,container=[{slot:1,item:"stone"}]]`, true},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:custom_name":"Inner","minecraft:repair_cost":1}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:repair_cost":1,"minecraft:custom_name":"Inner"}}}]]`, true},
		{`barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:custom_name":"Inner","minecraft:repair_cost":1}}}]]`, `barrel[container=[{slot:31,item:{id:"barrel",components:{"minecraft:custom_name":"Inner","minecraft:repair_cost":2}}}]]`, false},
	}
	runEntityReach(t, "BoxMerge", func(m *entityReachProbe) {
		t := m.t
		h := sha256.New()
		for i, tc := range inputs {
			m.command("clear @s")
			m.command("item replace entity @s weapon.mainhand with " + tc.initial)
			before := m.query(m.client.EntityID, nil)
			if inv, ok := before["Inventory"].(nbt.List); !ok || len(inv.Items) != 1 || before["SelectedItemSlot"] != int32(0) {
				t.Fatalf("case %d setup %v", i, inv)
			}
			if err := m.client.Command("give @s " + tc.grant); err != nil {
				t.Fatal(err)
			}
			wantSlot, wantCount, wantStacks := int16(37), byte(1), 2
			if tc.merge {
				wantSlot, wantCount, wantStacks = 36, 2, 1
			}
			var update string
			successes := 0
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot:
					r := protocol.NewPacketReader(q.Data)
					win, a := r.VarInt()
					_, b := r.VarInt()
					slot, c := r.Short()
					body := q.Data[len(q.Data)-r.Remaining():]
					if a != nil || b != nil || c != nil || win != 0 || slot != wantSlot || len(body) == 0 || body[0] != wantCount || update != "" {
						t.Fatalf("case %d expected slot %d count %d, got %x", i, wantSlot, wantCount, q.Data)
					}
					update = fmt.Sprintf("%d=%x", slot, body)
				case server.IDPlaySystemChatCB:
					if chatKey(q.Data) == "commands.give.success.single" {
						successes++
					}
				case server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("case %d unexpected %x %x", i, q.ID, q.Data)
				}
			}
			if err := compactSaveFence(m.ctx, m.client, fmt.Sprintf("give-%d", i), watch); err != nil {
				t.Fatal(err)
			}
			after := m.query(m.client.EntityID, watch)
			inv, ok := after["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != wantStacks || after["SelectedItemSlot"] != int32(0) || successes != 1 || update == "" {
				t.Fatalf("case %d after %v successes %d update %s", i, inv, successes, update)
			}
			fmt.Fprintf(h, "%s\t%s\t%v\t%v\t%s\n", tc.initial, tc.grant, before["Inventory"], inv, update)
		}
		got := fmt.Sprintf("%x", h.Sum(nil))
		if got != "5d5b2c88051bb7795d876b401b3060f7bf9c51590bab3158d97379b9a441ddd2" {
			t.Fatalf("container grants digest %s", got)
		}
		t.Logf("%d container grants, SHA-256 %s", len(inputs), got)
	})
}
