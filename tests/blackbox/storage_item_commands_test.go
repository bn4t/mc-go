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
func runStorageCommandCases(t *testing.T, player string, inputs []string, digest string, orders ...storageWireOrder) {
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
			wire := fmt.Sprintf("%x", body)
			for _, order := range orders {
				if input == order.input && wire == order.other {
					wire = order.first
				}
			}
			row := fmt.Sprintf("%s\t%s\t%v\n", input, wire, inv)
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

func TestStorageLockAndLootCommandsParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={items:"minecraft:stick"},container_loot={loot_table:"demo:table",seed:-123L}]`,
		`barrel[lock={}]`,
		`barrel[lock={items:"stick"}]`,
		`barrel[lock={items:"minecraft:stick"}]`,
		`barrel[lock={items:["stone","dirt","stone"]}]`,
		`barrel[lock={items:[]}]`,
		`barrel[lock={items:"#minecraft:planks"}]`,
		`barrel[lock={count:{min:1,max:7}}]`,
		`barrel[lock={count:2}]`,
		`barrel[lock={items:"paper",components:{"minecraft:custom_name":"Pass"}}]`,
		`barrel[lock={count:0,bogus:"xyz"}]`,
		`barrel[lock={components:{damage:0}}]`,
		`barrel[lock={components:{"minecraft:custom_name":{text:"Key",color:"red",bold:true}}}]`,
		`barrel[container_loot={loot_table:"foo"}]`,
		`barrel[container_loot={loot_table:"foo",seed:0}]`,
		`barrel[container_loot={loot_table:"demo:test",seed:9223372036854775807L}]`,
		`barrel[container_loot={loot_table:"foo",seed:7,other:1}]`,
		`barrel[lock={items:["minecraft:stick"]}]`,
		`barrel[lock={items:"#minecraft:logs",count:1}]`,
		`barrel[lock={count:-5}]`,
		`barrel[lock={items:"air"}]`,
		`barrel[lock={x:1}]`,
		`barrel[lock={predicates:{}}]`,
		`barrel[container_loot={loot_table:"a",seed:7.2f}]`,
		`barrel[container_loot={loot_table:"minecraft:foo"},lock={items:"stick"}]`,
		`barrel[!lock]`,
		`barrel[!container_loot]`,
	}
	runStorageCommandCases(t, "LockInput", inputs, "6a185ac33695d2cbd83db6d2beed3684b9c91cd4fa119cadee96b4d9972aebc1")
}

func TestStoragePredicateBoundsParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={count:{}}]`,
		`barrel[lock={count:{min:2,max:2}}]`,
		`barrel[lock={count:{min:1}}]`,
		`barrel[lock={count:{max:0}}]`,
		`barrel[lock={count:7.2f}]`,
		`barrel[lock={count:2147483647L}]`,
		`barrel[lock={count:-2147483648L}]`,
		`barrel[lock={items:"#planks"}]`,
		`barrel[lock={components:{custom_name:"K",damage:0}}]`,
		`barrel[lock={predicates:{damage:{damage:{min:4},durability:200}}}]`,
		`barrel[lock={predicates:{custom_data:{a:1}}}]`,
		`barrel[lock={items:"stick",count:{min:1,max:2},components:{custom_name:"Key"},predicates:{custom_data:{one:1}}}]`,
		`barrel[lock={}]`,
		`barrel[lock={components:{custom_data:{int:1}}}]`,
		`barrel[lock={components:{custom_name:{color:"blue",text:"Key"}}}]`,
		`barrel[container_loot={loot_table:"",seed:-1.6d}]`,
		`barrel[container_loot={loot_table:"good",seed:1e30f}]`,
		`barrel[container_loot={loot_table:"foo",seed:-1e30d}]`,
		`barrel[container=[{slot:3,item:{id:"chest",components:{lock:{items:"stick"}}}}]]`,
	}
	runStorageCommandCases(t, "LockRanges", inputs, "a96a560c7951304d33c065daf55b90f1ef3e1ef3f4df980562804f6fbe893e53")
}

type storageWireOrder struct{ input, first, other string }

func TestLockComponentValuesParity(t *testing.T) {
	inputs := []string{
		`barrel[lock={predicates:{custom_name:{text:"K"}}}]`,
		`barrel[lock={predicates:{custom_data:"{k:1}"}}]`,
		`barrel[lock={predicates:{damage:{}}}]`,
		`barrel[lock={predicates:{damage:{durability:{}}}}]`,
		`barrel[lock={components:{custom_data:"{k:2}"}}]`,
		`barrel[lock={components:{unbreakable:{}}}]`,
		`barrel[lock={items:["stone","air"]}]`,
		`barrel[lock={items:":stick"}]`,
		`barrel[lock={items:["stick","minecraft:stick"]}]`,
		`barrel[lock={items:"#logs",count:0}]`,
		`barrel[lock={count:1e30f}]`,
		`barrel[lock={count:{min:-1e30f,max:1e30f}}]`,
		`barrel[lock={count:{max:-1e30f}}]`,
		`barrel[lock={count:{min:0,max:0}}]`,
		`barrel[lock={components:{"minecraft:custom_name":{text:"Key",italic:1b},"minecraft:damage":0}}]`,
		`barrel[lock={components:{"minecraft:custom_data":{k:1}},predicates:{"minecraft:custom_data":{b:2}}}]`,
		`barrel[lock={predicates:{damage:{durability:0,damage:0}}}]`,
		`barrel[lock={components:{custom_name:"Name",max_stack_size:32}}]`,
		`barrel[lock={components:{custom_data:{k:1b}},items:"paper"}]`,
		`barrel[lock={predicates:{custom_name:{}}}]`,
		`barrel[lock={predicates:{custom_name:{exists:true}}}]`,
		`barrel[lock={predicates:{custom_name:{exists:false}}}]`,
		`barrel[lock={predicates:{custom_name:{value:"Key"}}}]`,
		`barrel[lock={predicates:{custom_name:{value:"Key",exists:false}}}]`,
		`barrel[lock={predicates:{custom_name:{absent:true}}}]`,
		`barrel[lock={predicates:{custom_name:{absent:false}}}]`,
		`barrel[lock={predicates:{custom_name:{matches:"K"}}}]`,
		`barrel[lock={predicates:{custom_name:{equals:"K"}}}]`,
		`barrel[lock={predicates:{custom_name:{present:true}}}]`,
		`barrel[lock={predicates:{custom_name:{present:false}}}]`,
		`barrel[lock={predicates:{custom_name:{min:2,max:9}}}]`,
		`barrel[lock={predicates:{custom_name:{components:{}}}}]`,
		`barrel[lock={predicates:{custom_name:{exact:"K"}}}]`,
		`barrel[lock={predicates:{custom_name:{min:"1",pattern:"X"}}}]`,
		`barrel[lock={predicates:{max_stack_size:{}}}]`,
		`barrel[lock={predicates:{max_stack_size:{value:32}}}]`,
		`barrel[lock={predicates:{max_stack_size:{min:1,max:99}}}]`,
		`barrel[lock={predicates:{max_stack_size:{absent:true}}}]`,
		`barrel[lock={components:{unbreakable:{hidden:true}}}]`,
		`barrel[lock={predicates:{damage:{}}}]`,
		`barrel[lock={count:1,items:"stick",predicates:{custom_name:{}}}]`,
		`barrel[lock={predicates:{custom_data:{test:2}},components:{custom_name:"Key"}}]`,
		`barrel[lock={components:{custom_name:"Key"},predicates:{custom_name:{}}}]`,
		`barrel[lock={predicates:{custom_name:{},max_stack_size:{}}}]`,
		`barrel[lock={items:"#minecraft:logs",predicates:{custom_data:{foo:1}}}]`,
		`barrel[lock={components:{unbreakable:{},damage:0}}]`,
		`barrel[lock={components:{custom_name:"K",damage:0},count:3,items:"stick"}]`,
	}
	// Both keys occupy the same NBT hash bucket. Separate vanilla JVMs
	// produced these two permutations. Admit only the measured full slot
	// bodies for this input and keep the owner query in the digest.
	order := storageWireOrder{
		input: `barrel[lock={components:{unbreakable:{},damage:0}}]`,
		first: "01e90a01004f0a0a000a636f6d706f6e656e74730a00156d696e6563726166743a756e627265616b61626c65000300106d696e6563726166743a64616d616765000000000000",
		other: "01e90a01004f0a0a000a636f6d706f6e656e74730300106d696e6563726166743a64616d616765000000000a00156d696e6563726166743a756e627265616b61626c65000000",
	}
	runStorageCommandCases(t, "KeyDetails", inputs, "5b6b2e2aa3d801fba4fef6133ec8bba0b39560bd36a05e2851b98579f432a9b9", order)
}

func TestItemContainerDefaultsParity(t *testing.T) {
	inputs := []string{
		`stone[container=[]]`,
		`stone[!container]`,
		`paper[container=[]]`,
		`paper[!container]`,
		`bundle[container=[]]`,
		`bundle[!container]`,
		`barrel[container=[]]`,
		`barrel[!container]`,
		`chest[container=[]]`,
		`chest[!container]`,
		`trapped_chest[container=[]]`,
		`trapped_chest[!container]`,
		`ender_chest[container=[]]`,
		`ender_chest[!container]`,
		`copper_chest[container=[]]`,
		`copper_chest[!container]`,
		`waxed_oxidized_copper_chest[container=[]]`,
		`waxed_oxidized_copper_chest[!container]`,
		`hopper[container=[]]`,
		`hopper[!container]`,
		`furnace[container=[]]`,
		`furnace[!container]`,
		`smoker[container=[]]`,
		`smoker[!container]`,
		`blast_furnace[container=[]]`,
		`blast_furnace[!container]`,
		`dropper[container=[]]`,
		`dropper[!container]`,
		`dispenser[container=[]]`,
		`dispenser[!container]`,
		`brewing_stand[container=[]]`,
		`brewing_stand[!container]`,
		`crafter[container=[]]`,
		`crafter[!container]`,
		`campfire[container=[]]`,
		`campfire[!container]`,
		`soul_campfire[container=[]]`,
		`soul_campfire[!container]`,
		`oak_shelf[container=[]]`,
		`oak_shelf[!container]`,
		`chiseled_bookshelf[container=[]]`,
		`chiseled_bookshelf[!container]`,
		`decorated_pot[container=[]]`,
		`decorated_pot[!container]`,
		`jukebox[container=[]]`,
		`jukebox[!container]`,
		`shulker_box[container=[]]`,
		`shulker_box[!container]`,
		`red_shulker_box[container=[]]`,
		`red_shulker_box[!container]`,
		`lectern[container=[]]`,
		`lectern[!container]`,
		`spawner[container=[]]`,
		`spawner[!container]`,
		`beehive[container=[]]`,
		`beehive[!container]`,
		`bee_nest[container=[]]`,
		`bee_nest[!container]`,
		`chest_minecart[container=[]]`,
		`chest_minecart[!container]`,
		`hopper_minecart[container=[]]`,
		`hopper_minecart[!container]`,
		`oak_chest_boat[container=[]]`,
		`oak_chest_boat[!container]`,
		`armor_stand[container=[]]`,
		`armor_stand[!container]`,
		`flower_pot[container=[]]`,
		`flower_pot[!container]`,
	}
	runStorageCommandCases(t, "BoxDefaults", inputs, "bcf9452ef54fafd290f2c7c1dcad00db61f6414017779fa85b346733701a56ea")
}

func TestContainerPatchOrderParity(t *testing.T) {
	inputs := []string{
		`barrel[container=[],custom_name="Case"]`,
		`barrel[custom_name="Case",!container]`,
		`barrel[!container,custom_name="Case"]`,
		`barrel[!repair_cost,!container]`,
		`barrel[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"barrel",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"barrel",components:{"!minecraft:container":{}}}}]]`,
		`stone[container=[],custom_name="Case"]`,
		`stone[custom_name="Case",!container]`,
		`stone[!container,custom_name="Case"]`,
		`stone[!repair_cost,!container]`,
		`stone[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"stone",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"stone",components:{"!minecraft:container":{}}}}]]`,
		`copper_chest[container=[],custom_name="Case"]`,
		`copper_chest[custom_name="Case",!container]`,
		`copper_chest[!container,custom_name="Case"]`,
		`copper_chest[!repair_cost,!container]`,
		`copper_chest[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"copper_chest",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"copper_chest",components:{"!minecraft:container":{}}}}]]`,
		`decorated_pot[container=[],custom_name="Case"]`,
		`decorated_pot[custom_name="Case",!container]`,
		`decorated_pot[!container,custom_name="Case"]`,
		`decorated_pot[!repair_cost,!container]`,
		`decorated_pot[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"decorated_pot",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"decorated_pot",components:{"!minecraft:container":{}}}}]]`,
		`iron_sword[container=[],custom_name="Case"]`,
		`iron_sword[custom_name="Case",!container]`,
		`iron_sword[!container,custom_name="Case"]`,
		`iron_sword[!repair_cost,!container]`,
		`iron_sword[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"iron_sword",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"iron_sword",components:{"!minecraft:container":{}}}}]]`,
		`blue_shulker_box[container=[],custom_name="Case"]`,
		`blue_shulker_box[custom_name="Case",!container]`,
		`blue_shulker_box[!container,custom_name="Case"]`,
		`blue_shulker_box[!repair_cost,!container]`,
		`blue_shulker_box[!container,!repair_cost]`,
		`chest[container=[{slot:32,item:{id:"blue_shulker_box",components:{"minecraft:container":[]}}}]]`,
		`chest[container=[{slot:32,item:{id:"blue_shulker_box",components:{"!minecraft:container":{}}}}]]`,
	}
	runStorageCommandCases(t, "BoxNested", inputs, "d752f209d632f122b8fb7aa039e2e8496b57a76d3b63ee3a8900c38f70ea1a3c")
}
