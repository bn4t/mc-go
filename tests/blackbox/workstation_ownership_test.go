//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A visitor opens the same block while the source player has a live
// input. Closing the visitor's screen must leave the source untouched.
type stationPeerBB struct {
	*combatClock
	window, state, inventory int32
	size                     int
	source                   server.ItemStack
	events                   []string
}

func (v *stationPeerBB) record(q conformance.Packet) {
	t := v.t
	t.Helper()
	r := protocol.NewPacketReader(q.Data)
	number := func() int32 {
		n, e := r.VarInt()
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	stack := func() string {
		it, e := readSlotBB(r)
		if e != nil {
			t.Fatal(e)
		}
		if !it.Empty() && it == v.source {
			return "input"
		}
		return stackKey(it)
	}
	window := func() {
		if id := number(); id != v.window {
			t.Fatalf("%s window %d, want %d", v.peer.Username(), id, v.window)
		}
	}
	emit := func(s string) { v.events = append(v.events, s) }
	switch q.ID {
	case server.IDPlayOpenScreen:
		window()
		emit(fmt.Sprintf("open%d", number()))
		return
	case server.IDPlayContainerContent:
		window()
		v.state = number()
		n := int(number())
		if v.state != 1 || n != v.size+36 {
			t.Fatalf("bad opening contents %x", q.Data)
		}
		for i := 0; i <= n; i++ {
			want := "-"
			if i == v.size && !v.source.Empty() {
				want = "input"
			}
			if got := stack(); got != want {
				t.Fatalf("%s opening slot %d=%s want %s", v.peer.Username(), i, got, want)
			}
		}
		emit("contents")
	case server.IDPlayContainerClose:
		window()
		emit("close")
	case server.IDPlayBlockChangedAck:
		if seq := number(); seq != v.window {
			t.Fatalf("ack %d want %d", seq, v.window)
		}
		emit("ack")
	case server.IDPlayContainerSlot:
		id, rev := number(), number()
		slot, e := r.Short()
		if e != nil {
			t.Fatal(e)
		}
		val := stack()
		if id == 0 {
			if v.inventory >= 0 && rev != ((v.inventory+1)&32767) {
				t.Fatalf("inventory revision %d after %d", rev, v.inventory)
			}
			v.inventory = rev
			emit(fmt.Sprintf("inventory%d=%s", slot, val))
		} else {
			if id != v.window || rev != v.state+1 {
				t.Fatalf("bad slot after window %d state %d: %x", v.window, v.state, q.Data)
			}
			v.state = rev
			emit(fmt.Sprintf("slot%d=%s", slot, val))
		}
	case server.IDPlaySetPlayerInventory:
		emit(fmt.Sprintf("return%d=%s", number(), stack()))
	case server.IDPlaySetCursorItem:
		emit("cursor=" + stack())
	case server.IDPlaySpawnEntity:
		a, ok := fwDecodeSpawn(fwPkt{id: q.ID, data: q.Data})
		item, _ := server.EntityTypeID("item")
		if !ok || a.typ == item {
			t.Fatalf("unexpected drop %x", q.Data)
		}
		return
	default:
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing bytes in %#x: %x", q.ID, q.Data)
	}
}

func (v *stationPeerBB) inventoryCheck(item string) {
	t := v.t
	t.Helper()
	args := v.command("data get entity @s Inventory", "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("inventory reply %v", args)
	}
	rd := snbtReader{s: mobKBComponentTextBB(args[1])}
	entries, ok := rd.value().([]any)
	if !ok || rd.truncated {
		t.Fatalf("inventory data %s", rd.s)
	}
	if item == "" {
		if len(entries) != 0 {
			t.Fatalf("visitor acquired %v", entries)
		}
		return
	}
	if len(entries) != 1 {
		t.Fatalf("owner inventory %v", entries)
	}
	it, _ := entries[0].(map[string]any)
	if it["id"] != "minecraft:"+item || it["Slot"] != float64(0) || it["count"] != float64(1) || it["components"] != nil {
		t.Fatalf("expected original %s in the first hotbar slot, got %v", item, it)
	}
}

func TestWorkstationOwnershipParity(t *testing.T) {
	tg := requireBlackboxFiles(t,
		map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor("Source", "Visitor")},
		func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			join := func(name string, x float64) *stationPeerBB {
				v := &stationPeerBB{combatClock: &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}}
				v.freezeAt(4, x, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
				v.extra = []int32{server.IDPlayContainerSlot, server.IDPlayOpenScreen, server.IDPlayContainerClose, server.IDPlayContainerContent,
					server.IDPlayBlockChangedAck, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory}
				return v
			}
			a := join("Source", 6.5)
			a.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			a.command("scoreboard objectives add Inn minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			a.waitForEntityTicks([2]int32{0, 0})
			a.command("fill 3 -62 4 21 -61 11 stone", "commands.fill.success")
			b := join("Visitor", 10.5)
			a.waitPlayerFrames("Inn", 3)
			b.waitPlayerFrames("Inn", 3)

			var seq int32
			for _, tc := range []struct {
				block, item string
				menu        int
				size, input int16
			}{
				{"anvil", "iron_pickaxe", 8, 3, 0},
				{"stonecutter", "stone", 24, 2, 0},
				{"grindstone", "iron_pickaxe", 15, 3, 0},
				{"loom", "white_banner", 18, 4, 0},
				{"cartography_table", "paper", 23, 3, 1},
				{"smithing_table", "diamond_pickaxe", 21, 4, 1},
				{"enchanting_table", "iron_pickaxe", 13, 2, 0},
				{"crafting_table", "oak_planks", 12, 10, 1},
			} {
				seq++
				a.observe, b.observe = nil, nil
				a.command("clear @s", "")
				a.command("setblock 8 -60 8 "+tc.block, "commands.setblock.success")
				a.waitPlayerFrames("Inn", 2)
				b.now()
				id, ok := world.ItemID(tc.item)
				if !ok {
					t.Fatal(tc.item)
				}
				a.source = server.ItemStack{ID: id, Count: 1}
				for _, v := range []*stationPeerBB{a, b} {
					v.window, v.size = seq, int(tc.size)
					v.inventory = -1
					v.observe = v.record
				}
				check := func(step string, owner, visitor []string) {
					t.Helper()
					a.waitPlayerFrames("Inn", 3)
					b.now()
					if !slices.Equal(a.events, owner) || !slices.Equal(b.events, visitor) {
						t.Fatalf("%s %s owner %v want %v, visitor %v want %v", tc.block, step, a.events, owner, b.events, visitor)
					}
					a.events, b.events = nil, nil
				}
				a.command("item replace entity @s inventory.0 with "+tc.item, "commands.item.entity.set.success.single")
				check("setup", []string{"inventory9=input"}, nil)
				opening := []string{fmt.Sprintf("open%d", tc.menu), "contents", "ack"}
				sendMenuUseBB(a.combatClock, 8, 8, 0, seq)
				check("open", opening, nil)
				sendStaleCollectClick(t, a.peer, a.window, a.state, tc.size, 0)
				check("lift", []string{fmt.Sprintf("slot%d=-", tc.size), "cursor=input"}, nil)
				sendStaleCollectClick(t, a.peer, a.window, a.state, tc.input, 0)
				placed := []string{fmt.Sprintf("slot%d=input", tc.input)}
				if tc.block == "crafting_table" {
					button, _ := world.ItemID("oak_button")
					placed = append([]string{fmt.Sprintf("slot0=%d#1", button)}, placed...)
				}
				check("place", placed, nil)
				if tc.block == "anvil" {
					var x protocol.Buffer
					x.String("Owner")
					sendChatWirePacket(t, a.peer, server.IDPlayRenameItemSB, x.Bytes())
					check("rename", []string{fmt.Sprintf("slot2=%d#1[n%q]", id, "Owner")}, nil)
				}
				sendMenuUseBB(b.combatClock, 8, 8, 0, seq)
				check("visit", nil, opening)
				var c protocol.Buffer
				c.VarInt(b.window)
				sendChatWirePacket(t, b.peer, server.IDPlayCloseContainerSB, c.Bytes())
				b.waitPlayerFrames("Inn", 2)
				check("visitor close", nil, nil)
				a.command("setblock 8 -60 8 stone", "commands.setblock.success")
				check("replace", []string{"close", "return0=input", "inventory36=input"}, nil)
				a.inventoryCheck(tc.item)
				b.inventoryCheck("")
				check("settled", nil, nil)
				t.Logf("%s returned %s only to source", tc.block, tc.item)
			}
		})
	}
}
