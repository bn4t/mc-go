//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Keep the raw slot patch independent from the server codec. The component
// can be absent, explicitly removed, or present even with a zero-tick use.
func TestUseCooldownComponentParity(t *testing.T) {
	const owner, objective = "CooldownPatch", "GroupTicks"
	runEntityReach(t, owner, func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, m.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")
		type stack struct {
			item, patch, wire string
			group             string
			seconds           float32
			ticks             int32
		}
		var hands [2]stack
		var count [2]int
		raw := func(h int) string {
			if count[h] == 0 {
				return "00"
			}
			return fmt.Sprintf("%02x%s", count[h], hands[h].wire)
		}
		var frame, seq, ack, state, start, end int32
		var active stack
		var events []string
		var changed bool
		pending := -1
		header := func(r *protocol.PacketReader) {
			t.Helper()
			menu, a := r.VarInt()
			next, b := r.VarInt()
			if a != nil || b != nil || menu != 0 || next < 0 || next > 32767 || state != 0 && next != (state+1)&32767 {
				t.Fatalf("menu %d state %d after %d", menu, next, state)
			}
			state = next
		}
		observe := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				n, a := r.String()
				obj, b := r.String()
				v, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid score %x", q.Data)
				}
				if n == owner && obj == objective {
					if frame != 0 && v != frame+1 {
						t.Fatalf("skipped frame %d to %d", frame, v)
					}
					frame = v
				}
			case server.IDPlayContainerSlot:
				header(r)
				i, err := r.Short()
				if err != nil || pending < 0 || changed || i != []int16{36, 45}[pending] {
					t.Fatalf("unexpected hand update %x", q.Data)
				}
				if got := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]); got != raw(pending) {
					t.Fatalf("hand %d wire %s want %s", pending, got, raw(pending))
				}
				changed = true
			case server.IDPlayContainerContent:
				header(r)
				want := "2e" + strings.Repeat("00", 36) + raw(0) + strings.Repeat("00", 8) + raw(1) + "00"
				if got := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]); got != want {
					t.Fatalf("throw inventory %s want %s", got, want)
				}
				events = append(events, "inventory")
			case server.IDPlaySetPlayerInventory:
				t.Fatalf("unexpected inventory correction %x", q.Data)
			case server.IDPlaySpawnEntity:
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok || sp.data != c.EntityID {
					t.Fatalf("unexpected spawn %x", q.Data)
				}
				name, _ := server.EntityTypeName(sp.typ)
				events = append(events, name)
			case server.LatestVersion().IDs.PlayCooldown:
				key, a := r.String()
				ticks, b := r.VarInt()
				if a != nil || b != nil || r.Remaining() != 0 || key != active.group || active.ticks < 0 {
					t.Fatalf("unexpected group %q ticks %d during %+v", key, ticks, active)
				}
				if start == 0 {
					if ticks != active.ticks || frame == 0 || ack == seq {
						t.Fatalf("%s start %d at %d, seq %d ack %d", key, ticks, frame, seq, ack)
					}
					start = frame
					events = append(events, "start")
				} else {
					if ticks != 0 || end != 0 || ack != seq || frame != start+max(0, active.ticks-1) {
						t.Fatalf("expiry %s %d at %d after %d prior stop %d ack %d seq %d", key, ticks, frame, start, end, ack, seq)
					}
					end = frame
				}
			case server.IDPlayBlockChangedAck:
				got, err := r.VarInt()
				if err != nil || got != seq || ack == seq || r.Remaining() != 0 {
					t.Fatalf("ack %x for %d", q.Data, seq)
				}
				ack = got
				events = append(events, "ack")
			}
		}
		wait := func(label string, done func() bool) {
			t.Helper()
			if !done() {
				waitNoteUsePacket(t, m.ctx, c, label, func(q conformance.Packet) bool { observe(q); return done() })
			}
		}
		verify := func() {
			t.Helper()
			tag := m.query(c.EntityID, observe)
			inv, ok := tag["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != 1 {
				t.Fatalf("unexpected inventory %v", tag["Inventory"])
			}
			equip, _ := tag["equipment"].(map[string]any)
			for h, s := range hands {
				if count[h] == 0 {
					continue
				}
				item, _ := inv.Items[0].(map[string]any)
				if h == 1 {
					item, _ = equip["offhand"].(map[string]any)
				}
				if item["id"] != "minecraft:"+s.item || item["count"] != int32(count[h]) || h == 0 && item["Slot"] != int8(0) {
					t.Fatalf("hand %d item %v, want %+v x%d", h, item, s, count[h])
				}
				var want any
				if s.seconds > 0 {
					v := map[string]any{"seconds": s.seconds}
					if strings.Contains(s.patch, "cooldown_group") {
						v["cooldown_group"] = s.group
					}
					want = map[string]any{"minecraft:use_cooldown": v}
				} else if s.seconds < 0 {
					want = map[string]any{"!minecraft:use_cooldown": map[string]any{}}
				}
				if !reflect.DeepEqual(item["components"], want) {
					t.Fatalf("hand %d patch %v want %v", h, item["components"], want)
				}
			}
		}
		equip := func(hand int, s stack, n int) {
			t.Helper()
			hands[hand], count[hand] = s, n
			pending, changed = hand, false
			command := fmt.Sprintf("item replace entity @s weapon.%s with %s[%s] %d", []string{"mainhand", "offhand"}[hand], s.item, s.patch, n)
			if err := c.Command(command); err != nil {
				t.Fatal(err)
			}
			wait("patched stack", func() bool { return changed && frame != 0 })
			pending = -1
			verify()
		}
		use := func(hand int, accepted, survival bool) {
			t.Helper()
			var want []string
			if accepted {
				active = hands[hand]
				want = append(want, active.item)
				if active.ticks >= 0 {
					want = append(want, "start")
				}
				if survival {
					want = append(want, "inventory")
					count[hand]--
				}
			} else if start == 0 || end != 0 {
				t.Fatal("retry needs a running cooldown")
			}
			seq++
			var b protocol.Buffer
			b.VarInt(int32(hand))
			b.VarInt(seq)
			b.Float(180)
			b.Float(-50)
			sendChatWirePacket(t, c, server.IDPlayUseItemSB, b.Bytes())
			wait("item ack", func() bool { return ack == seq })
			if !slices.Equal(events, append(want, "ack")) {
				t.Fatalf("use %d events %v want %v then ack", seq, events, want)
			}
			events = nil
		}
		finish := func() {
			t.Helper()
			through := frame + 2
			if active.ticks >= 0 {
				through = start + active.ticks + 1
			}
			wait("cooldown end", func() bool { return frame >= through })
			verify()
			if len(events) != 0 || (active.ticks >= 0) != (end > 0) {
				t.Fatalf("%s unexpected expiry %d and events %v", active.item, end, events)
			}
			t.Logf("%s group %s ticks %d start %d stop %d", active.item, active.group, active.ticks, start, end)
			start, end = 0, 0
			active = stack{}
		}
		for _, s := range []stack{
			{"egg", "use_cooldown={seconds:0.001f}", "a40801001a3a83126f00", "minecraft:egg", .001, 0},
			{"egg", "use_cooldown={seconds:0.0499f}", "a40801001a3d4c63f100", "minecraft:egg", .0499, 0},
			{"egg", "use_cooldown={seconds:0.05f}", "a40801001a3d4ccccd00", "minecraft:egg", .05, 1},
			{"egg", "minecraft:use_cooldown={seconds:0.075f}", "a40801001a3d99999a00", "minecraft:egg", .075, 1},
			{"egg", "use_cooldown={seconds:0.1f}", "a40801001a3dcccccd00", "minecraft:egg", .1, 2},
			{"egg", "use_cooldown={seconds:0.251f,cooldown_group:'jam',extra:1b}", "a40801001a3e808312010d6d696e6563726166743a6a616d", "minecraft:jam", .251, 5},
			{"ender_pearl", "use_cooldown={seconds:1f}", "f8080000", "minecraft:ender_pearl", 0, 20},
			{"ender_pearl", "!minecraft:use_cooldown", "f80800011a", "", -1, -1},
			{"egg", "!use_cooldown", "a4080000", "", 0, -1},
			{"wind_charge", "use_cooldown={seconds:0.5f,cooldown_group:'wind_charge'}", "e10901001a3f00000001156d696e6563726166743a77696e645f636861726765", "minecraft:wind_charge", .5, 10},
			{"wind_charge", "use_cooldown={seconds:0.5f}", "e1090000", "minecraft:wind_charge", 0, 10},
		} {
			equip(0, s, 1)
			use(0, true, false)
			finish()
		}
		notePowerCommand(t, m.ctx, c, "gamemode survival", "commands.gamemode.success.self", "group-survival", observe)
		equip(0, stack{"egg", "use_cooldown={seconds:1.5f,cooldown_group:'suite:test'}", "a40801001a3fc00000010a73756974653a74657374", "suite:test", 1.5, 30}, 4)
		equip(1, stack{"snowball", "use_cooldown={seconds:0.4f,cooldown_group:'suite:test'}", "940801001a3ecccccd010a73756974653a74657374", "suite:test", .4, 8}, 4)
		use(0, true, true)
		use(1, false, true)
		verify()
		finish()
		use(1, true, true)
		finish()
		// A stack with no component still checks its own item key.
		equip(0, stack{"egg", "use_cooldown={seconds:1.5f,cooldown_group:'snowball'}", "a40801001a3fc0000001126d696e6563726166743a736e6f7762616c6c", "minecraft:snowball", 1.5, 30}, 4)
		equip(1, stack{"snowball", "!use_cooldown", "94080000", "", 0, -1}, 4)
		use(0, true, true)
		use(1, false, true)
		verify()
		finish()
		use(1, true, true)
		finish()
	})
}

func TestUseCooldownErrorParity(t *testing.T) {
	runEntityReach(t, "GroupErrors", func(m *entityReachProbe) {
		t := m.t
		const target = "item replace entity @s weapon.mainhand with "
		const message = "arguments.item.component.malformed"
		const repeated = "arguments.item.component.repeated"
		const key = "minecraft:use_cooldown"
		movingBorderReply(t, m.command(target+"stone 3"), "commands.item.entity.set.success.single")
		held := func() {
			t.Helper()
			tag := m.query(m.client.EntityID, func(conformance.Packet) {})
			if got := readCreativeDropInventory(t, tag); len(got) != 1 || got[0] != (noteUseStack{Item: "minecraft:stone", Count: 3}) {
				t.Fatalf("unexpected sentinel %v", got)
			}
		}
		held()
		for _, tc := range []struct{ raw, want string }{
			{"{}", "No key seconds in MapLike[{}]"},
			{"{seconds:0}", "Value must be positive: 0.0"},
			{"{seconds:-1f}", "Value must be positive: -1.0"},
			{"{seconds:'1'}", "Not a number"},
			{"{seconds:1,cooldown_group:'BAD'}", "Not a valid resource location: BAD Non [a-z0-9/._-] character in path of location: minecraft:BAD"},
			{"{seconds:1,cooldown_group:'bad/namespace:b'}", "Not a valid resource location: bad/namespace:b Non [a-z0-9_.-] character in namespace of identifier: bad/namespace:b"},
			{"{seconds:1,cooldown_group:1}", "Not a string"},
			{"{seconds:0,cooldown_group:123}", "Not a string; Value must be positive: 0.0"},
			{"{cooldown_group:'go'}", `No key seconds in MapLike[{cooldown_group:"go"}]`},
			{"1", "Not a map: 1"},
			{"'1'", `Not a map: "1"`},
			{"[]", "Not a map: []"},
			{"{seconds:1},use_cooldown={seconds:0}", ""},
			{"{seconds:1},!minecraft:use_cooldown", ""},
		} {
			const before = target + "egg[use_cooldown="
			cmd := before + tc.raw + "]"
			packets := m.command(cmd)
			expect, args, cursor := message, []any{key, tc.want}, len(before)
			if tc.want == "" {
				expect, args = repeated, []any{key}
				cursor = -1
			}
			if got := movingBorderReply(t, packets, expect); !reflect.DeepEqual(got, args) {
				t.Errorf("%q args %v want %v", tc.raw, got, args)
			}
			matched := false
			var actual []string
			for _, q := range packets {
				if q.ID != server.IDPlaySystemChatCB {
					continue
				}
				if body, ok := componentTree(fmt.Sprintf("%#x:%s", q.ID, q.Data), true); ok {
					matched = matched || cursor >= 0 && body == timeGrammarContextBB(cmd, cursor)
					actual = append(actual, body)
				}
			}
			if cursor < 0 {
				if len(actual) != 1 {
					t.Errorf("%q expected one error without a cursor, replies %v", tc.raw, actual)
				}
			} else if !matched || len(actual) != 2 {
				t.Errorf("%q expected error and cursor %d, replies %v", tc.raw, cursor, actual)
			}
			held()
		}
	})
}
