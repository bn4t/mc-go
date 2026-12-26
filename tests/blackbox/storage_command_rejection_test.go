//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// Each failing edit must leave the held item intact. A numbered entity
// query after the feedback also proves the connection remains usable.
func runRejectedStorageCommands(t *testing.T, player string, inputs []string, digest string) {
	var first []string
	runEntityReach(t, player, func(m *entityReachProbe) {
		t := m.t
		m.command("item replace entity @s weapon.mainhand with minecraft:paper 3")
		initial := m.query(m.client.EntityID, nil)
		saved, ok := initial["Inventory"].(nbt.List)
		if !ok || len(saved.Items) != 1 || initial["SelectedItemSlot"] != int32(0) {
			t.Fatalf("initial hand %v", saved)
		}
		h := sha256.New()
		var rows []string
		for i, input := range inputs {
			if err := m.client.Command("item replace entity @s weapon.mainhand with " + input); err != nil {
				t.Fatal(err)
			}
			var errors []string
			marker := fmt.Sprintf("item-check-%d", i)
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlaySystemChatCB:
					tag, err := nbt.ReadUnnamed(bytes.NewReader(q.Data))
					if err != nil {
						t.Fatal(err)
					}
					if tag != marker {
						errors = append(errors, fmt.Sprint(tag))
					}
				case server.IDPlayContainerContent, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("%s unexpected %x %x", input, q.ID, q.Data)
				}
			}
			if err := compactSaveFence(m.ctx, m.client, marker, watch); err != nil {
				t.Fatal(err)
			}
			after := m.query(m.client.EntityID, watch)
			if len(errors) == 0 || !reflect.DeepEqual(after["Inventory"], saved) || after["SelectedItemSlot"] != int32(0) {
				t.Fatalf("%s response %v with %v", input, errors, after["Inventory"])
			}
			row := fmt.Sprintf("%s\t%v\n", input, errors)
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
		t.Logf("%d rejected item commands, SHA-256 %s", len(rows), got)
		if got != digest {
			t.Errorf("error digest %s, expected %s", got, digest)
		}
	})
}

func TestContainerItemRejectionParity(t *testing.T) {
	inputs := []string{
		`barrel[container=[{slot:256,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:1000,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:-1,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:paper",count:0}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:diamond_sword",count:7}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:stick",count:99}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:torch",count:128}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:air",count:1}}]]`,
	}
	runRejectedStorageCommands(t, "CheckBoxInput", inputs, "dbf1a4888b802f4b95fa7bdbaabcb1cc212d00c26fb8f0df794dc9442a9a4cc9")
}
