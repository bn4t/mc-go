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

func TestStoragePredicateRejectionParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={items:"minecraft:nonesuch"}]`,
		`barrel[lock={items:"#minecraft:not_here"}]`,
		`barrel[lock="Key"]`,
		`barrel[container_loot={loot_table:"!wrong"}]`,
		`barrel[lock={items:[]},lock={}]`,
		`barrel[lock={items:["minecraft:stone","bad"]}]`,
		`barrel[lock={items:"stick",count:{min:2,max:1}}]`,
		`barrel[lock={count:"oops"}]`,
		`barrel[lock={components:{xyz:1}}]`,
		`barrel[container_loot={}]`,
		`barrel[container_loot={seed:5L,loot_table:"ab c"}]`,
		`barrel[container_loot={loot_table:"foo",seed:"no"}]`,
		`barrel[container_loot={loot_table:"a"},container_loot={loot_table:"b"}]`,
	}
	runRejectedStorageCommands(t, "RejectKeys", inputs, "8c9926b9b7fb3d8e27cc6e04e9d47512e8569c0ac24876cec28e8d0e0a1b9b58")
}

func TestStorageLockFieldRejectionParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={count:{min:"bad"}}]`,
		`barrel[lock={items:7}]`,
		`barrel[lock={items:{}}]`,
		`barrel[lock={items:[1]}]`,
		`barrel[lock={items:["minecraft:stick","!bad"]}]`,
		`barrel[lock={items:"#Bad"}]`,
		`barrel[lock={items:"Bad"}]`,
		`barrel[lock={items:["#logs"]}]`,
		`barrel[lock={components:7}]`,
		`barrel[lock={components:{custom_name:7}}]`,
		`barrel[lock={components:{damage:-1}}]`,
		`barrel[lock={components:{damage:"1"}}]`,
		`barrel[lock={components:{max_damage:0}}]`,
		`barrel[lock={components:{max_stack_size:101}}]`,
		`barrel[lock={predicates:7}]`,
		`barrel[lock={predicates:{xyz:{}}}]`,
		`barrel[lock={predicates:{damage:{damage:{min:2,max:1}}}}]`,
		`barrel[lock=[]]`,
		`barrel[container_loot="abc"]`,
		`barrel[container_loot=4]`,
		`barrel[container_loot={loot_table:4}]`,
		`barrel[container_loot={seed:15L}]`,
		`barrel[container=[],container=[]]`,
		`barrel[lock={},!lock]`,
		`barrel[!lock,lock={}]`,
		`barrel[!container_loot,container_loot={loot_table:"foo"}]`,
		`barrel[!container,!container]`,
	}
	runRejectedStorageCommands(t, "BadLockFields", inputs, "381e48bda208180f3f90b1b18113d3fd387af3e30fa943db2de803d9c39be414")
}

func TestLockComponentErrorsParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={predicates:{custom_name:"K"}}]`,
		`barrel[lock={predicates:{max_stack_size:3}}]`,
		`barrel[lock={predicates:{custom_data:1}}]`,
		`barrel[lock={predicates:{damage:1}}]`,
		`barrel[lock={components:{custom_data:1}}]`,
		`barrel[lock={components:{custom_name:[]}}]`,
		`barrel[lock={components:{custom_name:{}}}]`,
		`barrel[lock={components:{custom_name:{text:"Hey",color:"bogus"}}}]`,
		`barrel[lock={components:{max_stack_size:0}}]`,
		`barrel[lock={items:""}]`,
		`barrel[lock={items:[1,"stick"]}]`,
		`barrel[lock={components:{"minecraft:damage":"4"}}]`,
		`barrel[lock={components:{custom_name:"Hey"},predicates:{custom_name:"Hi"}}]`,
		`barrel[lock={components:{custom_name:"Name",minecraft:1}}]`,
		`barrel[lock={components:{custom_data:"bad"}}]`,
		`barrel[lock={predicates:{custom_data:"bad"}}]`,
	}
	runRejectedStorageCommands(t, "KeyMessages", inputs, "a5f278339c37f37e0e4a97429cca4507f223c772fffcebe6ed0921ea0b8f9071")
}
