package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestCraftingTablePackets keeps the complete wire path runnable without
// Java. Its companion exercises the identical script on both servers.
func TestCraftingTablePackets(t *testing.T) {
	runHandTable(t, requireMcGoOnly(t), "Crafter")
}

func TestTableHandCraftWireParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("HandV", "HandG")}, nil)
	defer tg.cleanup()
	t.Run("vanilla", func(t *testing.T) { runHandTable(t, tg.vanilla, "HandV") })
	t.Run("mc-go", func(t *testing.T) { runHandTable(t, tg.mcgo, "HandG") })
}

func runHandTable(t *testing.T, addr, name string) {
	t.Helper()
	gives := [][2]string{{"hotbar.0", "minecraft:oak_planks 4"}}
	d := newClickDriverStation(t, addr, name, "minecraft:crafting_table", 12, gives, nil, false, 6)
	checkRecipeOpening(t, d, gives)
	d.clickQuery = 1
	if d.win <= 0 || d.state != 1 {
		t.Fatalf("%s opened window %d with revision %d", name, d.win, d.state)
	}

	type update struct {
		slot int16
		item string
	}
	var frames []string
	d.observe = func(p usePkt) {
		switch p.id {
		case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlayContainerClose:
			frames = append(frames, fmt.Sprintf("%x=%x", p.id, p.data))
		}
	}
	// One wire revision per state-bearing frame. The driver echoes the
	// actual revision and waits for a numbered response on every click.
	click := func(slot int16, button byte, held string, count int32, updates ...update) {
		t.Helper()
		state := d.state
		var want []string
		stack := func(b *protocol.Buffer, item string, n int32) server.ItemStack {
			if item == "" {
				b.VarInt(0)
				return server.ItemStack{}
			}
			id, ok := world.ItemIDs[item]
			if !ok {
				t.Fatalf("unknown item %s", item)
			}
			b.VarInt(n)
			b.VarInt(id)
			b.VarInt(0)
			b.VarInt(0)
			return server.ItemStack{ID: id, Count: n}
		}
		for _, u := range updates {
			state = (state + 1) & 32767
			var b protocol.Buffer
			b.VarInt(d.win)
			b.VarInt(state)
			b.Short(u.slot)
			stack(&b, u.item, 1)
			want = append(want, fmt.Sprintf("%x=%x", server.IDPlayContainerSlot, b.Bytes()))
		}
		var cursor protocol.Buffer
		carried := stack(&cursor, held, count)
		if !carried.Empty() {
			want = append(want, fmt.Sprintf("%x=%x", server.IDPlaySetCarriedItem, cursor.Bytes()))
		}
		frames = nil
		d.click(fmt.Sprint("hand-", slot), slot, button, 0, false, false)
		if !slices.Equal(frames, want) || d.state != state || d.snap.carried != stackKey(carried) {
			t.Fatalf("%s slot %d got state %d cursor %s frames %v, want %d %s %v", name, slot, d.state, d.snap.carried, frames, state, stackKey(carried), want)
		}
	}
	const plank = "oak_planks"
	click(37, 0, plank, 4, update{37, ""})
	click(1, 1, plank, 3, update{0, "oak_button"}, update{1, plank})
	click(2, 1, plank, 2, update{0, "oak_pressure_plate"}, update{2, plank})
	click(4, 1, plank, 1, update{0, ""}, update{4, plank})
	click(5, 1, "", 0, update{0, "crafting_table"}, update{5, plank})
	click(0, 0, "crafting_table", 1,
		update{0, ""}, update{0, "oak_pressure_plate"}, update{0, "oak_button"}, update{0, ""},
		update{1, ""}, update{2, ""}, update{4, ""}, update{5, ""})
	for i := int32(0); i < 46; i++ {
		if d.snap.menu[i] != "-" {
			t.Fatalf("%s leftover in menu slot %d: %s", name, i, d.snap.menu[i])
		}
	}
}
