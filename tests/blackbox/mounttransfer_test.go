//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type packInteraction struct {
	p            *entityReachProbe
	id           int32
	view         crafterMenuViewer
	cells        packCells
	cols, clicks int
}

func (v packStack) plain(t *testing.T) server.ItemStack {
	t.Helper()
	if v.count == 0 {
		return server.ItemStack{}
	}
	id, ok := world.ItemID(v.name)
	if !ok || v.damage != 0 {
		t.Fatalf("not a plain click fixture: %+v", v)
	}
	return server.ItemStack{ID: id, Count: v.count}
}

// 'changed' specifies authoritative results including explicit clears.
// Predictions are encoded independently, as in the stock 776 client.
func (m *packInteraction) click(slot int, mode int32, button byte, changed packCells, cursor packStack, predicted packCells, predictedCursor packStack, stale bool) {
	p := m.p
	t := p.t
	t.Helper()
	m.clicks++
	v := &m.view
	var sent []crafterCursorEvent
	for _, i := range slices.Sorted(maps.Keys(predicted)) {
		sent = append(sent, crafterCursorEvent{slot: int16(i), stack: predicted[i].plain(t)})
	}
	state := v.state
	if stale {
		state += 8
	}
	v.sendPredictedClick(t, state, int16(slot), button, mode, predictedCursor.plain(t), false, sent)
	for i, s := range changed {
		if s.count == 0 {
			delete(m.cells, i)
		} else {
			m.cells[i] = s
		}
	}
	type reply struct {
		id   int32
		body []byte
	}
	var want []reply
	if stale {
		v.state++
		want = append(want, reply{server.IDPlayContainerContent, m.cells.content(t, v.window, v.state, m.cols, cursor)})
	} else {
		corrections := maps.Clone(changed)
		if corrections == nil {
			corrections = packCells{}
		}
		for i, s := range predicted {
			if s == m.cells[i] {
				delete(corrections, i)
			} else {
				corrections[i] = m.cells[i]
			}
		}
		for _, i := range slices.Sorted(maps.Keys(corrections)) {
			v.state++
			var b protocol.Buffer
			b.VarInt(v.window)
			b.VarInt(v.state)
			b.Short(int16(i))
			corrections[i].wire(t, &b)
			want = append(want, reply{server.IDPlayContainerSlot, b.Bytes()})
		}
		if cursor != predictedCursor {
			var b protocol.Buffer
			cursor.wire(t, &b)
			want = append(want, reply{server.IDPlaySetCursorItem, b.Bytes()})
		}
	}
	marker := fmt.Sprintf("click%dX%d", v.window, m.clicks)
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlayContainerClose, server.IDPlaySetPlayerInventory:
			if len(want) == 0 || q.ID != want[0].id || !bytes.Equal(q.Data, want[0].body) {
				t.Fatalf("%s slot %d mode %d got %#x %x, pending %v", marker, slot, mode, q.ID, q.Data, want)
			}
			want = want[1:]
		}
	}
	data := p.query(m.id, watch)
	noteUseFence(t, p.ctx, p.client, marker, watch)
	if len(want) > 0 {
		t.Fatalf("%s missing %v", marker, want)
	}
	if _, chestedType := data["ChestedHorse"]; chestedType {
		m.cells.checkSave(t, data, m.cols)
	} else {
		m.cells.checkGear(t, data)
	}
}

func (m *packInteraction) move(slot int, changed packCells) {
	m.p.t.Helper()
	m.click(slot, 1, 0, changed, packStack{}, nil, packStack{}, false)
}
func (m *packInteraction) swap(slot int, button byte, changed packCells) {
	m.p.t.Helper()
	m.click(slot, 2, button, changed, packStack{}, nil, packStack{}, false)
}
func (m *packInteraction) take(slot int, button byte, changed packCells, cursor packStack) {
	m.p.t.Helper()
	m.click(slot, 0, button, changed, cursor, nil, packStack{}, false)
}

func TestPackTransferParity(t *testing.T) {
	runMobAirProbe(t, "PackClicks", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		var window int32
		run := func(kind, tag string, cols int, cells packCells, actions func(*packInteraction)) {
			t.Helper()
			p.command("clear @s")
			window++
			label := fmt.Sprintf("packmove%d", window)
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {Tame:1b,Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b%s}", kind, label, tag)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
			hotbar := 29 + 3*cols
			for i := 0; i < 9; i++ {
				if it, ok := cells[i+hotbar]; ok {
					p.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s %d", i, it.name, it.count))
				}
			}
			p.query(id, nil)
			cells.open(p.entityReachProbe, id, window, cols, false, label)
			m := &packInteraction{p: p.entityReachProbe, id: id, cols: cols, cells: cells, view: crafterMenuViewer{window: window, state: 1, peer: c}}
			actions(m)
			closePlacedBookMenu(t, c, window)
			window++
			// A prediction can suppress a reply. Reopening checks the actual
			// player slots and every equipment and storage cell after the edits.
			cells.open(p.entityReachProbe, id, window, cols, false, label+"again")
			closePlacedBookMenu(t, c, window)
			p.command("tp @e[tag=" + label + ",limit=1] 30.5 -60 20.5")
		}
		const chest = ",ChestedHorse:1b"
		air := packStack{}
		saddle := packStack{"saddle", 1, 0}
		armor := packStack{"iron_horse_armor", 1, 0}
		// Reproduce both 19-byte predictions from the stock client. The
		// correct pair leaves state at one, a bad one corrects even untouched cells.
		run("donkey", chest+`,Items:[{Slot:0b,id:"minecraft:diamond"},{Slot:1b,id:"minecraft:stick",count:2},{Slot:2b,id:"minecraft:emerald",count:3},{Slot:14b,id:"minecraft:gold_ingot",count:4}]`, 5,
			packCells{2: {"diamond", 1, 0}, 3: {"stick", 2, 0}, 4: {"emerald", 3, 0}, 16: {"gold_ingot", 4, 0}}, func(m *packInteraction) {
				out := packCells{4: air, 52: {"emerald", 3, 0}}
				in := packCells{4: {"emerald", 3, 0}, 52: air}
				m.click(4, 1, 0, out, air, out, air, false)
				m.click(52, 1, 0, in, air, in, air, false)
				m.click(4, 1, 0, out, air, packCells{0: saddle, 4: air, 52: {"emerald", 2, 0}}, saddle, false)
				m.click(52, 1, 0, in, air, nil, air, true)
				m.move(4, out)
				m.move(52, in)
			})
		run("donkey", chest+`,Items:[{Slot:2b,id:"minecraft:emerald",count:3},{Slot:3b,id:"minecraft:emerald",count:62}]`, 5,
			packCells{4: {"emerald", 3, 0}, 5: {"emerald", 62, 0}, 44: {"emerald", 4, 0}, 45: saddle, 46: armor}, func(m *packInteraction) {
				m.move(44, packCells{4: {"emerald", 7, 0}, 44: air})
				m.move(45, packCells{0: saddle, 45: air})
				m.move(46, packCells{2: armor, 46: air})
				m.move(4, packCells{4: air, 52: {"emerald", 7, 0}})
				m.move(0, packCells{0: air, 51: saddle})
				m.move(52, packCells{3: {"emerald", 5, 0}, 5: {"emerald", 64, 0}, 52: air})
				m.click(47, 1, 0, nil, air, nil, air, true)
				m.take(2, 0, packCells{2: air}, armor)
				m.take(0, 0, nil, armor)
				m.take(9, 1, packCells{9: armor}, air)
				m.take(2, 0, nil, air)
			})
		run("llama", chest+",Strength:1", 1,
			packCells{32: {"green_carpet", 3, 0}, 33: saddle, 34: {"stone", 9, 0}, 35: {"apple", 2, 0}, 36: {"carrot", 8, 0}}, func(m *packInteraction) {
				m.move(32, packCells{1: {"green_carpet", 1, 0}, 2: {"green_carpet", 2, 0}, 32: air})
				m.move(33, packCells{3: saddle, 33: air})
				m.move(34, packCells{4: {"stone", 9, 0}, 34: air})
				m.move(35, packCells{5: {"apple", 2, 0}, 35: air})
				m.move(36, packCells{6: {"carrot", 8, 0}, 36: air})
				m.move(1, packCells{1: air, 40: {"green_carpet", 1, 0}})
				m.take(32, 0, nil, air)
				m.take(1, 0, nil, air)
			})
		for _, kind := range []string{"nautilus", "zombie_nautilus"} {
			sea := packStack{"iron_nautilus_armor", 1, 0}
			run(kind, ",Owner:[I;1,2,3,4]", 0, packCells{29: saddle, 30: sea, 31: armor}, func(m *packInteraction) {
				m.move(29, packCells{0: saddle, 29: air})
				m.move(30, packCells{1: sea, 30: air})
				m.move(31, packCells{2: armor, 31: air})
				m.move(1, packCells{1: air, 37: sea})
				m.move(0, packCells{0: air, 36: saddle})
			})
		}
		run("horse", "", 0, packCells{29: {"diamond", 4, 0}, 30: saddle, 31: armor, 32: saddle}, func(m *packInteraction) {
			m.move(29, packCells{2: {"diamond", 4, 0}, 29: air})
			m.move(30, packCells{0: saddle, 30: air})
			m.move(31, packCells{1: armor, 31: air})
			m.move(32, packCells{3: saddle, 32: air})
			m.move(2, packCells{2: air, 29: {"diamond", 4, 0}})
			m.move(0, packCells{0: air, 37: saddle})
			m.move(1, packCells{1: air, 36: armor})
			m.swap(29, 2, packCells{29: air, 31: {"diamond", 4, 0}})
			m.swap(0, 0, nil)
		})
		run("donkey", chest, 5, packCells{44: {"emerald", 3, 0}}, func(m *packInteraction) {
			moved := packCells{2: {"emerald", 3, 0}, 44: air}
			m.click(44, 1, 0, moved, air, nil, air, true)
			m.move(2, packCells{2: air, 52: {"emerald", 3, 0}})
			m.click(52, 1, 0, packCells{2: {"emerald", 3, 0}, 52: air}, air, nil, air, true)
			m.swap(2, 0, packCells{2: air, 44: {"emerald", 3, 0}})
			m.swap(2, 0, moved)
		})
		run("llama", chest+",Strength:1", 1, packCells{32: {"green_carpet", 3, 0}, 33: {"blue_carpet", 2, 0}, 34: {"moss_carpet", 1, 0}, 35: saddle}, func(m *packInteraction) {
			green := packStack{"green_carpet", 2, 0}
			blue := packStack{"blue_carpet", 1, 0}
			m.take(32, 0, packCells{32: air}, packStack{"green_carpet", 3, 0})
			m.take(1, 0, packCells{1: {"green_carpet", 1, 0}}, green)
			m.take(1, 0, nil, green)
			m.take(1, 1, nil, green)
			m.take(32, 0, packCells{32: green}, air)
			m.swap(1, 1, packCells{1: blue, 32: {"green_carpet", 3, 0}, 33: blue})
			m.swap(1, 2, nil)
			m.swap(1, 3, nil)
			m.take(1, 0, packCells{1: air}, blue)
			m.take(1, 1, packCells{1: blue}, air)
			m.take(1, 1, packCells{1: air}, blue)
			m.take(1, 0, packCells{1: blue}, air)
		})
		run("llama", chest+`,Strength:1,Items:[{Slot:0b,id:"minecraft:diamond",count:64},{Slot:1b,id:"minecraft:emerald",count:63},{Slot:2b,id:"minecraft:stone",count:64}]`, 1,
			packCells{2: {"diamond", 64, 0}, 3: {"emerald", 63, 0}, 4: {"stone", 64, 0}, 32: {"emerald", 4, 0}, 33: {"stick", 3, 0}, 34: saddle, 35: {"blue_carpet", 3, 0}, 36: {"moss_carpet", 2, 0}}, func(m *packInteraction) {
				m.move(32, packCells{3: {"emerald", 64, 0}, 5: {"emerald", 3, 0}, 32: air})
				m.move(33, packCells{6: {"stick", 3, 0}, 33: air})
				m.move(34, packCells{7: saddle, 34: air})
				m.move(35, packCells{1: {"blue_carpet", 1, 0}, 8: {"blue_carpet", 2, 0}, 35: air})
				m.move(1, packCells{1: air, 8: {"blue_carpet", 3, 0}})
				m.move(36, packCells{9: {"moss_carpet", 2, 0}, 36: air})
				m.swap(2, 0, packCells{2: air, 32: {"diamond", 64, 0}})
				m.swap(1, 0, nil)
			})
		for _, kind := range []string{"camel_husk", "skeleton_horse", "zombie_horse"} {
			leather := packStack{"leather_horse_armor", 1, 0}
			run(kind, "", 0, packCells{29: saddle, 30: leather}, func(m *packInteraction) {
				m.move(29, packCells{0: saddle, 29: air})
				where := 2
				if kind == "zombie_horse" {
					where = 1
				}
				m.move(30, packCells{where: leather, 30: air})
				m.move(0, packCells{0: air, 37: saddle})
				if where == 1 {
					m.move(1, packCells{1: air, 36: leather})
				} else {
					m.move(1, nil)
				}
			})
		}
		run("donkey", chest, 5, packCells{44: {"emerald", 3, 0}, 45: {"gold_ingot", 2, 0}}, func(m *packInteraction) {
			em := packStack{"emerald", 1, 0}
			gold := packStack{"gold_ingot", 2, 0}
			m.take(44, 1, packCells{44: em}, packStack{"emerald", 2, 0})
			m.take(2, 1, packCells{2: em}, em)
			m.take(0, 0, nil, em)
			m.take(45, 1, packCells{45: em}, gold)
			m.take(2, 0, packCells{2: gold}, em)
			m.take(44, 0, packCells{44: {"emerald", 2, 0}}, air)
			m.take(3, 0, nil, air)
			m.take(2, 1, packCells{2: {"gold_ingot", 1, 0}}, packStack{"gold_ingot", 1, 0})
			m.take(2, 0, packCells{2: gold}, air)
			m.take(0, 0, nil, air)
		})
	})
}
