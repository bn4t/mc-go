//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// The packet uses the normal protocol string limit. Only the menu
// applies filtering and the shorter 50 UTF-16 unit limit.
func TestAnvilNameFieldsParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	const prefix = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const name = "serverbound/minecraft:rename_item"
	const bad = prefix + "Failed to decode packet '" + name + "'"
	const extra = prefix + "java.io.IOException: Packet play/" + name + " (ServerboundRenameItemPacket) was larger than I expected, found 2 bytes extra whilst reading packet " + name
	encode := func(s string) []byte {
		var b protocol.Buffer
		b.VarInt(int32(len(s)))
		b.Raw([]byte(s))
		return b.Bytes()
	}
	cases := []struct {
		label   string
		body    []byte
		problem string
	}{
		{"empty_name", encode(""), ""},
		{"unicode", encode("⚒Pick§axe🙂"), ""},
		{"nonminimal_length", []byte{0x81, 0x80, 0x80, 0x80, 0, 'A'}, ""},
		{"replacement", []byte{3, 0xe2, 0x82, '!'}, ""},
		{"filtered", encode(strings.Repeat("§", 51) + "OK"), ""},
		{"menu_limit", encode(strings.Repeat("a", 51)), ""},
		{"max_utf16", encode(strings.Repeat("🙂", 16383) + "a"), ""},
		{"max_bytes", encode(strings.Repeat("界", 32767)), ""},
		{"past_units", encode(strings.Repeat("🙂", 16384)), bad},
		{"past_bytes", encode(strings.Repeat("界", 32768)), bad},
		{"missing_length", nil, bad},
		{"incomplete_length", []byte{0x80}, bad},
		{"incomplete_string", []byte{4, 'a'}, bad},
		{"negative_length", []byte{255, 255, 255, 255, 15}, bad},
		{"trailing", []byte{1, 'A', 1, 2}, extra},
	}
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					peer := openChatTestPeer(t, host.addr, fmt.Sprintf("Rename%d", i))
					defer peer.Close()
					sendChatWirePacket(t, peer, server.IDPlayRenameItemSB, tc.body)
					assertPlayControlOutcome(t, peer, tc.problem)
				})
			}
		})
	}
}

// Each rename starts with the same unmodified pickaxe. Check result and
// cost changes separately. A silent rename must not consume a revision.
func TestAnvilNameLifetimeParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		v := &stationPeerBB{combatClock: p.combatClock, window: 1, inventory: 1, size: 3, source: server.ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1}}
		v.extra = append(v.extra, server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayContainerProperty)
		v.observe = func(q conformance.Packet) {
			if q.ID == server.IDPlayContainerProperty {
				if len(q.Data) != 5 || int32(q.Data[0]) != v.window || q.Data[1] != 0 || q.Data[2] != 0 || q.Data[3] != 0 {
					t.Fatalf("bad anvil property %x", q.Data)
				}
				v.events = append(v.events, fmt.Sprintf("cost%d", q.Data[4]))
				return
			}
			// Both window IDs and all revisions in this test fit one byte.
			if q.ID == server.IDPlayContainerSlot && len(q.Data) >= 4 && int32(q.Data[0]) == v.window && q.Data[2] == 0 && q.Data[3] == 2 {
				v.state++
				if int32(q.Data[1]) != v.state {
					t.Fatalf("preview revision %x want %d", q.Data, v.state)
				}
				v.events = append(v.events, fmt.Sprintf("preview=%x", q.Data[4:]))
				return
			}
			v.record(q)
		}
		preview := func(name string) string {
			// One pickaxe with one custom-name patch containing a string tag.
			if name == "" {
				return "preview=00"
			}
			var b protocol.Buffer
			b.VarInt(1)
			b.VarInt(v.source.ID)
			b.VarInt(1)
			b.VarInt(0)
			b.VarInt(6)
			b.Byte(8)
			b.Short(int16(len(name)))
			b.Raw([]byte(name))
			return fmt.Sprintf("preview=%x", b.Bytes())
		}
		check := func(step string, want ...string) {
			t.Helper()
			v.waitPlayerFrames("MenuTicks", 2)
			if !slices.Equal(v.events, want) {
				t.Fatalf("%s got %v want %v", step, v.events, want)
			}
			v.events = nil
		}
		raw := func(label string, data []byte, want ...string) {
			t.Helper()
			sendChatWirePacket(t, v.peer, server.IDPlayRenameItemSB, data)
			check(label, want...)
		}
		name := func(s string, want ...string) {
			t.Helper()
			var b protocol.Buffer
			b.String(s)
			raw(s, b.Bytes(), want...)
		}
		open := func() {
			t.Helper()
			v.command("item replace entity @s inventory.0 with iron_pickaxe", "commands.item.entity.set.success.single")
			check("seed", "inventory9=input")
			sendMenuUseBB(v.combatClock, 8, 8, 0, v.window)
			check("open", "open8", "contents", "cost0", "ack")
		}
		place := func(want ...string) {
			t.Helper()
			sendStaleCollectClick(t, v.peer, v.window, v.state, 3, 0)
			check("pick", "slot3=-", "cursor=input")
			sendStaleCollectClick(t, v.peer, v.window, v.state, 0, 0)
			check("input", append([]string{"slot0=input"}, want...)...)
		}
		p.set("anvil")
		name("Before")
		open()
		name("Ready")
		place(preview("Ready"), "cost1")
		name("Ready")
		name("Iron Pickaxe", preview(""), "cost0")
		name("Iron Pickaxe")
		name("Iron+", preview("Iron+"), "cost1")
		name("I§ron+")
		raw("nonminimal length", []byte{0x84, 0x80, 0x80, 0x80, 0, 'E', 'd', 'g', 'e'}, preview("Edge"))
		raw("incomplete code point", []byte{3, 0xe2, 0x82, '!'}, preview("�!"))
		name("�!")
		name(" \t  ", preview(""), "cost0")
		name("\u00a0")
		name("\u2009")
		name(strings.Repeat("a", 51))
		v.command("gamemode spectator @s", "commands.gamemode.success.self")
		check("spectator")
		name("Watching", preview("Watching"), "cost1")
		v.command("gamemode creative @s", "commands.gamemode.success.self")
		check("creative")
		p.set("chipped_anvil")
		check("chip")
		name("Chipped", preview("Chipped"))
		p.set("damaged_anvil")
		check("damage")
		name("Damaged", preview("Damaged"))
		p.move(17.975)
		check("inside")
		name("Inside", preview("Inside"))
		p.move(17.99)
		check("outside", "close", "return0=input", "inventory36=input")
		name("Stale")
		p.move(6.5)
		v.inventoryCheck("iron_pickaxe")
		v.command("clear @s iron_pickaxe", "commands.clear.success.single")
		check("reset", "inventory36=-", "inventory0=-")
		v.window++
		open()
		place()
		p.set("stone")
		check("replace", "close", "return0=input", "inventory36=input")
		name("Removed")
		v.inventoryCheck("iron_pickaxe")
	})
}
