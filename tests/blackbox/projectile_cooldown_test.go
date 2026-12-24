//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Run with the world frozen so neither the world age nor the successive
// projectile collisions can be mistaken for the player's use clock.
func TestProjectileUseCooldownParity(t *testing.T) {
	const owner, objective = "CooldownWire", "ItemTicks"
	runEntityReach(t, owner, func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, m.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, m.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")
		var frame, seq, ack, state int32
		type stack struct{ id, count int32 }
		var inventory [46]stack
		ids := server.LatestVersion().IDs
		projectiles := map[int32]bool{}
		creative := false
		for _, lane := range []struct {
			item               string
			count, hand, ticks int32
			creative           bool
		}{
			{"ender_pearl", 6, 0, 20, false}, {"wind_charge", 6, 1, 10, false},
			{"egg", 1, 0, 0, false}, {"blue_egg", 2, 1, 0, false}, {"brown_egg", 2, 0, 0, false},
			{"snowball", 6, 1, 0, false}, {"experience_bottle", 3, 0, 0, false},
			{"splash_potion", 1, 0, 0, false}, {"lingering_potion", 1, 1, 0, false},
			{"egg", 5, 0, 0, true}, {"ender_pearl", 5, 0, 20, true}, {"wind_charge", 5, 1, 10, true},
		} {
			name := "minecraft:" + lane.item
			slot := []int{36, 45}[lane.hand]
			entity := lane.item
			if entity == "blue_egg" || entity == "brown_egg" {
				entity = "egg"
			}
			typ := mustEType(t, entity)
			equipped := false
			var events []string
			var start, expired int32
			header := func(r *protocol.PacketReader) {
				t.Helper()
				window, a := r.VarInt()
				next, b := r.VarInt()
				if a != nil || b != nil || window != 0 || next < 0 || next > 32767 || state != 0 && next != (state+1)&32767 {
					t.Fatalf("%s menu %d state %d after %d", name, window, next, state)
				}
				state = next
			}
			observe := func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayUpdateScore:
					n, a := r.String()
					obj, b := r.String()
					v, d := r.VarInt()
					if a != nil || b != nil || d != nil {
						t.Fatalf("malformed score %x", p.Data)
					}
					if n == owner && obj == objective {
						if frame != 0 && v != frame+1 {
							t.Fatalf("player frame gap %d -> %d", frame, v)
						}
						frame = v
					}
				case server.IDPlayContainerSlot:
					header(r)
					which, a := r.Short()
					it, b := readSlotBB(r)
					if equipped || a != nil || b != nil || r.Remaining() != 0 || int(which) != slot || it.ID != world.ItemIDs[lane.item] || it.Count != lane.count {
						t.Fatalf("unexpected slot for %s x%d, %x", name, lane.count, p.Data)
					}
					equipped = true
					inventory[slot] = stack{it.ID, it.Count}
				case ids.PlaySetPlayerInventory:
					t.Fatalf("unexpected player inventory correction %x", p.Data)
				case ids.PlayContainerContent:
					header(r)
					count, e := r.VarInt()
					if e != nil || count != int32(len(inventory)) || !equipped || creative {
						t.Fatalf("unexpected inventory for %s: %x", name, p.Data)
					}
					for i, want := range inventory {
						it, err := readSlotBB(r)
						if err != nil || it.ID != want.id || it.Count != want.count {
							t.Fatalf("%s slot %d got %d x%d, want %+v: %v", name, i, it.ID, it.Count, want, err)
						}
					}
					cursor, e := r.VarInt()
					if e != nil || cursor != 0 || r.Remaining() != 0 {
						t.Fatalf("invalid cursor %x", p.Data)
					}
					events = append(events, "inventory")
				case server.IDPlaySpawnEntity:
					sp, ok := dfDecodeSpawn(p.Data)
					if !ok || sp.typ != typ || sp.data != c.EntityID || sp.eid <= 0 || projectiles[sp.eid] {
						t.Fatalf("unexpected projectile %+v", sp)
					}
					projectiles[sp.eid] = true
					events = append(events, "throw")
				case ids.PlayCooldown:
					group, a := r.String()
					ticks, b := r.VarInt()
					if a != nil || b != nil || r.Remaining() != 0 || group != name || lane.ticks == 0 {
						t.Fatalf("invalid cooldown for %s: %x", name, p.Data)
					}
					switch ticks {
					case lane.ticks:
						if start != 0 {
							t.Fatalf("duplicate cooldown at frame %d", frame)
						}
						start = frame
						events = append(events, "start")
					case 0:
						if start == 0 || expired != 0 || frame != start+lane.ticks-1 {
							t.Fatalf("%s start %d stop %d prior stop %d", name, start, frame, expired)
						}
						expired = frame
					default:
						t.Fatalf("%s ticks %d, want %d or zero", name, ticks, lane.ticks)
					}
				case server.IDPlayBlockChangedAck:
					v, e := r.VarInt()
					if e != nil || v != seq || ack == seq || expired != 0 || r.Remaining() != 0 {
						t.Fatalf("ack for action %d: %x", seq, p.Data)
					}
					ack = v
					events = append(events, "ack")
				}
			}
			wait := func(label string, done func() bool) {
				t.Helper()
				if !done() {
					waitNoteUsePacket(t, m.ctx, c, label, func(p conformance.Packet) bool { observe(p); return done() })
				}
			}
			held := func() {
				t.Helper()
				tag := m.query(c.EntityID, observe)
				if tag["SelectedItemSlot"] != int32(0) {
					t.Fatal("selected slot changed")
				}
				var actual map[string]any
				if lane.hand == 0 {
					items, ok := tag["Inventory"].(nbt.List)
					if !ok {
						t.Fatal("missing inventory")
					}
					for _, entry := range items.Items {
						st, ok := entry.(map[string]any)
						if ok && st["Slot"] == int8(0) {
							actual = st
						}
					}
				} else {
					equip, _ := tag["equipment"].(map[string]any)
					actual, _ = equip["offhand"].(map[string]any)
				}
				if count := inventory[slot].count; count == 0 && actual != nil || count != 0 && (actual["id"] != name || actual["count"] != count) {
					t.Fatalf("want %s x%d, got %v", name, count, actual)
				}
			}
			use := func(accepted bool) {
				t.Helper()
				var want []string
				if accepted {
					want = append(want, "throw")
					if lane.ticks != 0 {
						want = append(want, "start")
					}
					if !creative {
						want = append(want, "inventory")
						inventory[slot].count--
						if inventory[slot].count == 0 {
							inventory[slot] = stack{}
						}
					}
				}
				want = append(want, "ack")
				seq++
				var b protocol.Buffer
				b.VarInt(lane.hand)
				b.VarInt(seq)
				b.Float(180)
				b.Float(-40)
				sendChatWirePacket(t, c, server.IDPlayUseItemSB, b.Bytes())
				wait("exact use ack", func() bool { return ack == seq })
				// Send the hot retry before a command round trip. Expiry
				// can occur during the following inventory read.
				if !accepted || lane.ticks == 0 {
					held()
				}
				if !slices.Equal(events, want) {
					t.Fatalf("%s use %d: %v, want %v", name, seq, events, want)
				}
				events = nil
			}
			if lane.creative != creative {
				notePowerCommand(t, m.ctx, c, "gamemode creative", "commands.gamemode.success.self", "creative-throw", observe)
				creative = lane.creative
			}
			hand := []string{"mainhand", "offhand"}[lane.hand]
			if err := c.Command(fmt.Sprintf("item replace entity @s weapon.%s with %s %d", hand, name, lane.count)); err != nil {
				t.Fatal(err)
			}
			wait("confirmed hand", func() bool { return equipped && frame > 0 })
			held()
			use(true)
			if lane.ticks == 0 {
				continue
			}
			use(false)
			expiry := func() {
				t.Helper()
				wait("cooldown boundary", func() bool { return frame >= start+lane.ticks+1 })
				held()
				if expired == 0 || len(events) != 0 {
					t.Fatalf("%s stop %d, additional events %v at frame %d", name, expired, events, frame)
				}
				t.Logf("%s creative=%t start %d stop %d", name, creative, start, expired)
				events = nil
				start, expired = 0, 0
			}
			expiry()
			use(true)
			expiry()
		}
	})
}
