//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Keys are menu indices. The first two cells hold equipment and
// only the following 3*cols cells belong to the saved Items list.
type packCells map[int]packStack
type packStack struct {
	name   string
	count  int32
	damage int32
}

func (v packStack) nbt() map[string]any {
	m := map[string]any{"id": "minecraft:" + v.name, "count": v.count}
	if v.damage != 0 {
		m["components"] = map[string]any{"minecraft:damage": v.damage}
	}
	return m
}

func (cells packCells) checkGear(t *testing.T, data map[string]any) {
	t.Helper()
	eq := map[string]any{}
	for i, key := range []string{"saddle", "body"} {
		if v, ok := cells[i]; ok {
			eq[key] = v.nbt()
		}
	}
	if got, yes := data["equipment"]; yes != (len(eq) > 0) || yes && !reflect.DeepEqual(got, eq) {
		t.Fatalf("equipment %#v, want %#v", got, eq)
	}
}

func (cells packCells) checkSave(t *testing.T, data map[string]any, cols int) {
	t.Helper()
	var chested int8
	if cols > 0 {
		chested = 1
	}
	if data["ChestedHorse"] != chested {
		t.Fatalf("ChestedHorse = %#v, columns %d", data["ChestedHorse"], cols)
	}
	cells.checkGear(t, data)
	if cols == 0 {
		if got, ok := data["Items"]; ok {
			t.Fatalf("unchested animal saved Items %#v", got)
		}
		return
	}
	var want []any
	for i := 0; i < 3*cols; i++ {
		if v, ok := cells[i+2]; ok {
			m := v.nbt()
			m["Slot"] = int8(i)
			want = append(want, m)
		}
	}
	items, ok := data["Items"].(nbt.List)
	elem := byte(nbt.TagCompound)
	if len(want) == 0 {
		elem = nbt.TagEnd
	}
	if !ok || items.Elem != elem || len(items.Items) != len(want) || len(want) != 0 && !reflect.DeepEqual(want, items.Items) {
		t.Fatalf("Items %#v, want list of type %d with %#v", data["Items"], elem, want)
	}
}

func (v packStack) wire(t *testing.T, b *protocol.Buffer) {
	t.Helper()
	b.VarInt(v.count)
	if v.count == 0 {
		return
	}
	id, ok := world.ItemID(v.name)
	if !ok {
		t.Fatalf("unknown fixture item %q", v.name)
	}
	b.VarInt(id)
	if v.damage == 0 {
		b.VarInt(0)
		b.VarInt(0)
		return
	}
	b.VarInt(1)
	b.VarInt(0)
	b.VarInt(3) // minecraft:damage in 776
	b.VarInt(v.damage)
}

func (cells packCells) content(t *testing.T, window, state int32, cols int, cursor packStack) []byte {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(window)
	b.VarInt(state)
	n := 38 + 3*cols
	b.VarInt(int32(n))
	for i := 0; i < n; i++ {
		cells[i].wire(t, &b)
	}
	cursor.wire(t, &b)
	return b.Bytes()
}

// Observe the complete open and contents pair through a receipt.
// For a rejected opening, window is zero and neither packet may arrive.
func (cells packCells) open(p *entityReachProbe, id, window int32, cols int, ride bool, marker string) map[string]any {
	t, c := p.t, p.client
	t.Helper()
	var open protocol.Buffer
	open.VarInt(window)
	open.VarInt(int32(cols))
	open.Int(id)
	content := cells.content(t, window, 1, cols, packStack{})
	step := 0
	observe := func(q conformance.Packet) {
		switch q.ID {
		case server.LatestVersion().IDs.PlayMountScreenOpen:
			if window == 0 || step != 0 || !bytes.Equal(q.Data, open.Bytes()) {
				t.Fatalf("%s screen step %d got %x want window %d payload %x", marker, step, q.Data, window, open.Bytes())
			}
			step++
		case server.IDPlayContainerContent:
			if len(q.Data) > 0 && q.Data[0] == 0 {
				return
			}
			if window == 0 || step != 1 || !bytes.Equal(q.Data, content) {
				t.Fatalf("%s content step %d got %x want %x", marker, step, q.Data, content)
			}
			step++
		case server.IDPlayOpenScreen, server.IDPlayContainerClose:
			t.Fatalf("%s unexpected menu packet %#x %x", marker, q.ID, q.Data)
		}
	}
	if ride {
		var b protocol.Buffer
		b.VarInt(c.EntityID)
		b.VarInt(5)
		b.VarInt(0)
		sendChatWirePacket(t, c, server.IDPlayPlayerCommandSB, b.Bytes())
	} else {
		sendShiftInteraction(t, c, id, 1)
	}
	data := p.query(id, observe)
	noteUseFence(t, p.ctx, c, marker, observe)
	if window == 0 && step != 0 || window != 0 && step != 2 {
		t.Fatalf("%s window %d got %d packets", marker, window, step)
	}
	return data
}

func TestPackCargoParity(t *testing.T) {
	runMobAirProbe(t, "PackCargo", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("clear @s")
		p.command("difficulty normal")
		const items = `Items:[{Slot:0b,id:"minecraft:diamond",count:1},{Slot:1b,id:"minecraft:stick",count:2},{Slot:2b,id:"minecraft:emerald",count:3},{Slot:14b,id:"minecraft:gold_ingot",count:4},{Slot:15b,id:"minecraft:iron_ingot",count:5},{Slot:16b,id:"minecraft:lapis_lazuli",count:6}]`
		const equipped = `equipment:{saddle:{id:"minecraft:saddle",count:1},body:{id:"minecraft:green_carpet",count:1}}`
		const chest = "ChestedHorse:1b,"

		var window int32
		for i, tc := range []struct {
			kind, tag          string
			cols               int
			gear, loaded, edit bool
		}{
			{"donkey", chest + items, 5, false, true, true},
			{"mule", chest + equipped + "," + items, 5, true, true, false},
			{"llama", chest + "Strength:1," + equipped + "," + items, 1, true, true, true},
			{"trader_llama", chest + "Strength:4," + items, 4, false, true, false},
			{"llama", chest + "Strength:5," + items, 5, false, true, true},
			{"donkey", items, 0, false, false, false},
			{"mule", "ChestedHorse:1b", 5, false, false, false},
			{"llama", chest + "Strength:2," + equipped, 2, true, false, false},
			{"donkey", chest + `Items:[{Slot:0b,id:"minecraft:diamond",count:4},{Slot:0b,id:"minecraft:carrot",count:3},{Slot:1b,id:"minecraft:saddle"},{Slot:2b,id:"minecraft:apple",count:0},{Slot:5,id:"minecraft:stick",count:6},{Slot:-1b,id:"minecraft:iron_ingot"},{id:"minecraft:stone"}]`, 5, false, false, false},
			{"donkey", chest + `Items:[{Slot:1b,id:"minecraft:diamond_pickaxe",count:1,components:{"minecraft:damage":18}}]`, 5, false, false, false},
		} {
			name := fmt.Sprintf("cargo%d", i)
			target := "@e[tag=" + name + ",limit=1]"
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Tame:1b,Silent:1b,Tags:[%q],%s}", tc.kind, name, tc.tag)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, tc.kind, 10.5, -60, .5)
			cols := tc.cols
			cells := packCells{}
			if tc.loaded {
				cells = packCells{2: {"diamond", 1, 0}, 3: {"stick", 2, 0}, 4: {"emerald", 3, 0}}
				if cols == 5 {
					cells[16] = packStack{"gold_ingot", 4, 0}
				}
			}
			if tc.gear {
				cells[0] = packStack{"saddle", 1, 0}
				cells[1] = packStack{"green_carpet", 1, 0}
			}
			switch i {
			case 8: // Missing Slot selects zero. Later entries overwrite duplicates.
				cells = packCells{2: {"stone", 1, 0}, 3: {"saddle", 1, 0}, 4: {"apple", 1, 0}, 7: {"stick", 6, 0}}
			case 9:
				cells = packCells{3: {"diamond_pickaxe", 1, 18}}
			}
			check := func() {
				t.Helper()
				window++
				cells.checkSave(t, p.query(id, nil), cols)
				data := cells.open(p.entityReachProbe, id, window, cols, false, fmt.Sprintf("pack%d", window))
				cells.checkSave(t, data, cols)
				closePlacedBookMenu(t, c, window)
			}
			check()
			if tc.edit {
				p.command("data merge entity " + target + " {Strength:2}")
				if tc.kind == "llama" {
					cols = 2
					delete(cells, 16)
				}
				check()
				p.command("data modify entity " + target + ` Items set value [{Slot:5b,id:"minecraft:oak_log",count:7}]`)
				cells[7] = packStack{"oak_log", 7, 0}
				check()
				// Live loads retain unwritten cells, including after list removal.
				p.command("data remove entity " + target + " Items")
				check()
				p.command("data merge entity " + target + " {" + items + "}")
				check()
				p.command("data remove entity " + target + " ChestedHorse")
				old := cols
				cols = 0
				for slot := range cells {
					if slot >= 2 {
						delete(cells, slot)
					}
				}
				check()
				p.command("data merge entity " + target + " {ChestedHorse:1b}")
				cols = old
				check()
			}
			p.command("tp " + target + " 25.5 -60 24.5")
		}
		if window != 28 {
			t.Fatal(window)
		}
	})
}

// Commands can put stacks into equipment that the normal menu filters
// would reject. Removing one equipment field keeps the other intact.
func TestPackEquipmentParity(t *testing.T) {
	runMobAirProbe(t, "PackGear", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("clear @s")
		var window int32
		for i, tc := range []struct {
			gear  string
			cells packCells
		}{
			{`saddle:{id:"minecraft:saddle"},body:{id:"minecraft:stone",count:4}`, packCells{0: {"saddle", 1, 0}, 1: {"stone", 4, 0}}},
			{`saddle:{id:"minecraft:apple",count:2},body:{id:"minecraft:diamond_pickaxe",count:1,components:{"minecraft:damage":18}}`, packCells{0: {"apple", 2, 0}, 1: {"diamond_pickaxe", 1, 18}}},
			{`saddle:{},body:{id:"minecraft:iron_horse_armor",count:1}`, packCells{1: {"iron_horse_armor", 1, 0}}},
		} {
			tag := fmt.Sprintf("gear%d", i)
			if err := c.Command(fmt.Sprintf("summon mule 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Tame:1b,Silent:1b,Tags:[%q],equipment:{%s}}", tag, tc.gear)); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, "mule", 10.5, -60, .5)
			target := "@e[tag=" + tag + ",limit=1]"
			check := func() {
				t.Helper()
				window++
				data := tc.cells.open(p.entityReachProbe, id, window, 0, false, fmt.Sprintf("gearCheck%d", window))
				tc.cells.checkSave(t, data, 0)
				closePlacedBookMenu(t, c, window)
			}
			check()
			if _, ok := tc.cells[0]; ok {
				p.command("data remove entity " + target + " equipment.saddle")
				delete(tc.cells, 0)
				check()
			}
			p.command("data remove entity " + target + " equipment")
			delete(tc.cells, 1)
			check()
			p.command("data merge entity " + target + ` {equipment:{body:{id:"minecraft:orange_carpet",count:2}}}`)
			tc.cells[1] = packStack{"orange_carpet", 2, 0}
			check()
			p.command("tp " + target + " 25.5 -60 24.5")
		}
	})
}

func TestSaddleWorkNativeHandoff(t *testing.T) {
	const tag = "cold_work_donkey"
	cost := int32(4)
	h := mobHandoff{name: "SaddleWork", kind: "donkey", tag: tag}
	h.check = func(data map[string]any) {
		t.Helper()
		want := map[string]any{"saddle": map[string]any{"id": "minecraft:saddle", "count": int32(1), "components": map[string]any{"minecraft:repair_cost": cost}}}
		if !reflect.DeepEqual(data["equipment"], want) {
			t.Fatalf("equipment %#v want %#v", data["equipment"], want)
		}
	}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon donkey 8.5 -60 9.5 {Tags:["cold_work_donkey"],Tame:1b,NoAI:1b,Silent:1b,PersistenceRequired:1b,ChestedHorse:1b,equipment:{saddle:{id:"minecraft:saddle",count:1,components:{"minecraft:repair_cost":4}}}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, "donkey", 8.5, -60, 9.5)
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		if phase == "Go" {
			p.command(`data modify entity @e[tag=cold_work_donkey,limit=1] equipment.saddle.components."minecraft:repair_cost" set value 7`)
			cost = 7
		}
	}
	h.run(t)
}

// Keep the same UUID and compare both the saved NBT and the full menu
// after each restart. Edit a cargo cell on Go before returning to vanilla.
func TestPackCargoNativeHandoff(t *testing.T) {
	const tag = "cold_pack_mule"
	cells := packCells{0: {"saddle", 1, 0}, 2: {"diamond", 1, 0}, 3: {"diamond_pickaxe", 1, 18}, 16: {"emerald", 3, 0}}
	h := mobHandoff{name: "PackHandoff", kind: "mule", tag: tag}
	h.check = func(data map[string]any) { cells.checkSave(t, data, 5) }
	h.create = func(p *entityReachProbe) int32 {
		c := p.client
		p.command("gamemode survival")
		p.command("clear @s")
		if err := c.Command(`summon mule 8.5 -60 9.5 {Tags:["cold_pack_mule"],Tame:1b,NoAI:1b,Silent:1b,PersistenceRequired:1b,ChestedHorse:1b,equipment:{saddle:{id:"minecraft:saddle",count:1}},Items:[{Slot:0b,id:"minecraft:diamond",count:1},{Slot:1b,id:"minecraft:diamond_pickaxe",count:1,components:{"minecraft:damage":18}},{Slot:14b,id:"minecraft:emerald",count:3}]}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, c, "mule", 8.5, -60, 9.5)
		h.check(cells.open(p, id, 1, 5, false, "packCreate"))
		closePlacedBookMenu(t, c, 1)
		return id
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(cells.open(p, id, 1, 5, false, "packCold"+phase))
		closePlacedBookMenu(t, p.client, 1)
		if phase == "Go" {
			p.command(`data modify entity @e[tag=cold_pack_mule,limit=1] Items set value [{Slot:14b,id:"minecraft:gold_ingot",count:7}]`)
			cells[16] = packStack{"gold_ingot", 7, 0}
			h.check(cells.open(p, id, 2, 5, false, "packChanged"))
			closePlacedBookMenu(t, p.client, 2)
		}
	}
	h.run(t)
}
