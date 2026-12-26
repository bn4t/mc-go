//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"testing"
)

// Compare the exact item bytes independently of the window revision.
// A successful command must also produce a saved, selected held item.
func runStorageCommandCases(t *testing.T, player string, inputs []string, digest string) {
	var first []string
	runEntityReach(t, player, func(m *entityReachProbe) {
		t := m.t
		h := sha256.New()
		var rows []string
		for i, input := range inputs {
			m.command("clear @s")
			before := m.query(m.client.EntityID, nil)
			if inv, ok := before["Inventory"].(nbt.List); !ok || len(inv.Items) != 0 || before["SelectedItemSlot"] != int32(0) {
				t.Fatalf("%s setup %v", input, inv)
			}
			if err := m.client.Command("item replace entity @s weapon.mainhand with " + input); err != nil {
				t.Fatal(err)
			}
			var body []byte
			var success int
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot:
					r := protocol.NewPacketReader(q.Data)
					win, a := r.VarInt()
					_, b := r.VarInt()
					slot, c := r.Short()
					if a != nil || b != nil || c != nil || win != 0 || slot != 36 || body != nil || r.Remaining() == 0 {
						t.Fatalf("%s slot %x", input, q.Data)
					}
					body = append([]byte(nil), q.Data[len(q.Data)-r.Remaining():]...)
				case server.IDPlaySystemChatCB:
					if chatKey(q.Data) == "commands.item.entity.set.success.single" {
						success++
					}
				case server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("%s unexpected %x %x", input, q.ID, q.Data)
				}
			}
			if err := compactSaveFence(m.ctx, m.client, fmt.Sprintf("cmd-slot-%d", i), watch); err != nil {
				t.Fatal(err)
			}
			after := m.query(m.client.EntityID, watch)
			inv, ok := after["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != 1 || after["SelectedItemSlot"] != int32(0) || body == nil || success != 1 {
				t.Fatalf("%s got %v, slot %x, successes %d", input, inv, body, success)
			}
			row := fmt.Sprintf("%s\t%x\t%v\n", input, body, inv)
			if first != nil && row != first[i] {
				t.Errorf("got %s, first server sent %s", row, first[i])
			}
			rows = append(rows, row)
			fmt.Fprint(h, row)
		}
		if first == nil {
			first = rows
		}
		got := fmt.Sprintf("%x", h.Sum(nil))
		t.Logf("%d item commands, SHA-256 %s", len(rows), got)
		if got != digest {
			t.Fatalf("command digest %s, expected %s", got, digest)
		}
	})
}

func TestContainerItemCommandsParity(t *testing.T) {
	inputs := []string{
		`barrel[container=[{slot:0,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:1,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:5,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:26,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:3,item:{id:"minecraft:stone",count:1}},{slot:3,item:{id:"minecraft:paper",count:3}}]]`,
		`barrel[container=[{slot:0,item:{id:"minecraft:paper",count:3,components:{"minecraft:custom_name":"Mark"}}}]]`,
		`barrel[container=[{slot:2,item:"minecraft:stone"}]]`,
		`barrel[container=[{slot:1,item:{id:"diamond",components:{custom_name:"Named"}}}]]`,
	}
	runStorageCommandCases(t, "SetBoxItems", inputs, "0aa74481ca29766a115421938906ef1bffa4a7b832aa324ff1e1efee3e5629c4")
}

func TestWideItemContainersParity(t *testing.T) {
	inputs := []string{
		`barrel[container=[{slot:1,item:{id:"minecraft:paper",count:3}},{slot:27,item:{id:"minecraft:apple",count:1}}]]`,
		`barrel[container=[{slot:0,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:1,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:5,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:26,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:27,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:28,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:63,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:126,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:127,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:128,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:200,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:253,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:254,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:255,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[]]`,
		`barrel[container=[{slot:3,item:{id:"minecraft:stone",count:1}},{slot:3,item:{id:"minecraft:paper",count:3}}]]`,
		`barrel[container=[{slot:0,item:{id:"minecraft:paper",count:3,components:{"minecraft:custom_name":"Mark"}}}]]`,
		`barrel[container=[{slot:240,item:{id:"minecraft:paper",count:2,components:{"minecraft:custom_name":"Mark"}}}]]`,
		`barrel[container=[{slot:2,item:"minecraft:stone"}]]`,
		`barrel[container=[{slot:254,item:{id:"stick"}}]]`,
		`barrel[container=[{slot:1,item:{id:"diamond",components:{custom_name:"Named"}}}]]`,
		`barrel[container=[{slot:1,item:{id:"minecraft:barrel",components:{"minecraft:container":[{slot:244,item:{id:"paper",count:3}}]}}}]]`,
		`copper_chest[container=[]]`,
	}
	runStorageCommandCases(t, "LongBoxSlots", inputs, "b91112d3518c539b3decd9698248dbfbb5e65df471e373f5efa6c73ba0ff6142")
}
