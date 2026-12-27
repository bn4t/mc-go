//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Capture the actual installed or consumed player slot, ignoring the
// current container state ID (it depends on prior inventory changes).
func anchorHandSlot(t *testing.T, q conformance.Packet) (slot int16, stack server.ItemStack, ok bool) {
	t.Helper()
	if q.ID != server.IDPlayContainerSlot {
		return 0, stack, false
	}
	r := protocol.NewPacketReader(q.Data)
	menu, e := r.VarInt()
	_, v := r.VarInt()
	slot, k := r.Short()
	if e != nil || v != nil || k != nil {
		t.Fatalf("bad anchor slot header %x", q.Data)
	}
	if menu != 0 || slot != 36 && slot != 45 {
		return 0, stack, false
	}
	stack, err := readSlotBB(r)
	if err != nil || r.Remaining() != 0 {
		t.Fatalf("bad anchor slot body %x", q.Data)
	}
	return slot, stack, true
}

func (d *respawnBlockDriver) equipAnchorHand(slot int16, name string, count int32) {
	d.t.Helper()
	if name == "" {
		return
	}
	hand := "mainhand"
	if slot == 45 {
		hand = "offhand"
	}
	c := fmt.Sprintf("item replace entity @s weapon.%s with %s %d", hand, name, count)
	if err := d.client.Command(c); err != nil {
		d.t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(d.ctx, 10*time.Second)
	defer stop()
	if _, err := d.client.WaitPacket(ctx, func(q conformance.Packet) bool {
		got, stack, ok := anchorHandSlot(d.t, q)
		return ok && got == slot && stack.ID == world.ItemIDs[name] && stack.Count == count
	}); err != nil {
		d.t.Fatalf("install %s %s: %v", hand, name, err)
	}
}

func (d *respawnBlockDriver) checkAnchorHand(label string, hand int32, name string, count int32) {
	d.t.Helper()
	path := "Inventory[0]"
	pattern := "Inventory:[{Slot:0b,id:\"minecraft:%s\",count:%d}]"
	if hand == 1 {
		path = "equipment.offhand"
		pattern = "equipment:{offhand:{id:\"minecraft:%s\",count:%d}}"
	}
	condition := "unless data entity @s " + path
	if name != "" && count > 0 {
		condition = "if data entity @s {" + fmt.Sprintf(pattern, name, count) + "}"
	}
	if !d.matches(condition) {
		d.t.Fatalf("%s hand %d: %s", label, hand, condition)
	}
}

func TestRespawnAnchorFuelParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Minute)
		defer stop()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		cmd, match := d.require, d.matches
		for _, s := range []string{"GlowCount minecraft.used:minecraft.glowstone", "StoneCount minecraft.used:minecraft.stone"} {
			cmd("scoreboard objectives add "+s, "commands.scoreboard.objectives.add.success")
			d.command("scoreboard players set @s " + strings.Fields(s)[0] + " 0")
		}
		var glowUses, stoneUses int32
		checkUses := func() {
			t.Helper()
			for _, item := range []struct {
				name  string
				value int32
			}{{"GlowCount", glowUses}, {"StoneCount", stoneUses}} {
				got := readEndReturnInteger(t, d.movingBorderDriver, "scoreboard players get @s "+item.name, "commands.scoreboard.players.get.success")
				if got != item.value {
					t.Fatalf("%s got %d want %d", item.name, got, item.value)
				}
			}
		}
		checkUses()
		const (
			fuel     = "glowstone"
			creative = "creative"
			survive  = "survival"
		)
		type outcome int
		const (
			charge outcome = iota
			pass
			place
			blast
			register
		)
		type trial struct {
			name, mode    string
			charges, hand int32
			main, off     string
			count         int32
			want          outcome
		}
		registered := false
		seq := int32(210)
		run := func(q trial) {
			t.Helper()
			t.Log(q.name)
			seq++
			d.reset()
			cmd(fmt.Sprintf("setblock 10 132 10 respawn_anchor[charges=%d]", q.charges), "commands.setblock.success")
			d.command("clear @s")
			d.equipAnchorHand(36, q.main, q.count)
			d.equipAnchorHand(45, q.off, q.count)
			if q.mode != creative {
				cmd("gamemode "+q.mode, "commands.gamemode.success.self")
			}
			d.checkAnchorHand(q.name, 0, q.main, q.count)
			d.checkAnchorHand(q.name, 1, q.off, q.count)
			if !match(fmt.Sprintf("if block 10 132 10 respawn_anchor[charges=%d] if block 10 133 10 air if data entity @s {Pos:[10.5d,132.0d,8.5d]}", q.charges)) {
				t.Fatal(q.name, "approach or target")
			}
			// Measure the four charging transitions through a comparator
			// with dust on its output. A sensor two blocks away records the
			// vibration independently of the inventory and block corrections.
			signals := q.name == "zero" || q.name == "one" || q.name == "two" || q.name == "three"
			step := func(n int) { t.Helper(); d.step(d.frozenAge, n); d.frozenAge += int64(n) }
			checkSignal := func(tick int) {
				t.Helper()
				chargeLevel := q.charges
				sensor := "sculk_sensor[sculk_sensor_phase=inactive,power=0]"
				if tick >= 2 {
					chargeLevel++
					sensor = "sculk_sensor[sculk_sensor_phase=active,power=12] if data block 8 132 10 {last_vibration_frequency:11}"
				}
				signal := []int{0, 3, 7, 11, 15}[chargeLevel]
				condition := fmt.Sprintf("if block 12 132 10 redstone_wire[power=%d] if block 8 132 10 %s", signal, sensor)
				if !match(condition) {
					t.Fatalf("%s tick %d want %s", q.name, tick, condition)
				}
			}
			if signals {
				cmd("setblock 11 132 10 comparator[facing=west]", "commands.setblock.success")
				cmd("setblock 12 132 10 redstone_wire", "commands.setblock.success")
				step(5)
				cmd("setblock 8 132 10 sculk_sensor", "commands.setblock.success")
				step(5)
				checkSignal(-1)
			}
			held, slot := q.main, int16(36)
			if q.hand == 1 {
				held, slot = q.off, 45
			}
			spends := (q.want == charge || q.want == place) && q.mode != creative
			var events []string
			var corrections []int32
			d.click(q.hand, 10, seq, func(pkt conformance.Packet) {
				r := protocol.NewPacketReader(pkt.Data)
				switch pkt.ID {
				case server.IDPlayBlockChangedAck:
					events = append(events, "ack")
				case server.IDPlayEntityAnimation:
					id, err := r.VarInt()
					anim, e := r.Byte()
					if err != nil || e != nil || r.Remaining() != 0 {
						t.Fatalf("swing %x", pkt.Data)
					}
					if id == p.EntityID {
						events = append(events, fmt.Sprintf("swing%d", anim))
					}
				case server.IDPlaySystemChatCB:
					if k := chatKey(pkt.Data); strings.HasPrefix(k, "block.minecraft.") {
						events = append(events, fmt.Sprintf("%s/%d", k, pkt.Data[len(pkt.Data)-1]))
					}
				case 0x75:
					for _, event := range []string{"charge", "set_spawn"} {
						if checkAnchorSound(t, pkt, "block.respawn_anchor."+event, [3]float64{10.5, 132.5, 10.5}) {
							events = append(events, event)
						}
					}
				case 0x24:
					b := decodeExplode(t, pkt.Data)
					if b.radius != 5 || b.x != 10.5 || b.y != 132.5 || b.z != 10.5 {
						t.Errorf("%s blast %+v", q.name, b)
					}
					events = append(events, "explode")
				case server.IDPlayContainerSlot:
					if n, st, ok := anchorHandSlot(t, pkt); ok {
						if n != slot || st.Count != q.count-1 || !st.Empty() && st.ID != world.ItemIDs[held] {
							t.Errorf("%s slot %d got %+v", q.name, n, st)
						}
						events = append(events, "slot")
					}
				case server.IDPlayBlockUpdateCB:
					x, y, z, e := r.Position()
					state, u := r.VarInt()
					if e != nil || u != nil || r.Remaining() != 0 {
						t.Fatalf("block %x", pkt.Data)
					}
					if x == 10 && z == 10 && (y == 132 || y == 133) {
						corrections = append(corrections, y, state)
					}
				}
			})
			if signals {
				checkSignal(0)
				for tick := 1; tick <= 4; tick++ {
					step(1)
					checkSignal(tick)
				}
			}
			var want []string
			charges := q.charges
			neighbor := "air"
			switch q.want {
			case charge:
				charges++
				want = []string{"charge"}
			case place:
				neighbor = held
				if held == fuel {
					glowUses++
				} else {
					stoneUses++
				}
			case register:
				registered = true
				want = []string{"block.minecraft.set_spawn/0", "set_spawn", "swing0", "swing0"}
			case blast:
				want = []string{"explode", "swing0", "swing0"}
			}
			amounts := [2]int32{q.count, q.count}
			if spends {
				want = append(want, "slot")
				amounts[q.hand]--
			}
			want = append(want, "ack")
			if !slices.Equal(events, want) {
				t.Errorf("%s got %v want %v", q.name, events, want)
			}
			if q.want == blast {
				if !match("if block 10 132 10 air") && !match("if block 10 132 10 fire") {
					t.Errorf("%s anchor survived", q.name)
				}
			} else {
				if !match(fmt.Sprintf("if block 10 132 10 respawn_anchor[charges=%d] if block 10 133 10 %s", charges, neighbor)) {
					t.Errorf("%s want %d charges and %s above", q.name, charges, neighbor)
				}
				state, ok := world.BlockStateOf("respawn_anchor", map[string]string{"charges": fmt.Sprint(charges)})
				if !ok {
					t.Fatal("anchor state", charges)
				}
				// Section broadcasts may repeat a changed cell. Require the
				// prediction response for both the target and the clicked face.
				pair := []int32{132, int32(state), 133, int32(world.BlockStateMust(neighbor))}
				found := false
				for i := 0; i+4 <= len(corrections); i += 2 {
					if slices.Equal(corrections[i:i+4], pair) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("%s corrections %v missing %v", q.name, corrections, pair)
				}
			}
			d.checkAnchorHand(q.name, 0, q.main, amounts[0])
			d.checkAnchorHand(q.name, 1, q.off, amounts[1])
			spawn := "unless data entity @s respawn"
			if registered {
				spawn = `if data entity @s {respawn:{dimension:"minecraft:the_nether",pos:[I;10,132,10],yaw:0.0f,pitch:0.0f}} unless data entity @s respawn.forced`
			}
			if !match(spawn) {
				t.Errorf("%s expected %s", q.name, spawn)
			}
			checkUses()
			d.expectAge(d.frozenAge)
			if q.mode != creative {
				cmd("gamemode creative", "commands.gamemode.success.self")
			}
		}
		d.enter("minecraft:overworld")
		for _, q := range []trial{
			{"creative-main", creative, 0, 0, fuel, "", 3, charge},
			{"creative-off", creative, 2, 1, "", fuel, 3, charge},
			{"defer-to-offhand", creative, 1, 0, "", fuel, 3, pass},
			{"full-with-offhand-fuel", creative, 4, 0, "", fuel, 3, blast},
			{"empty-place", creative, 0, 0, "stone", fuel, 3, place},
			{"nonfuel-blast", creative, 3, 0, "stone", "", 3, blast},
			{"full-blast", creative, 4, 0, fuel, "", 3, blast},
			{"full-offhand-place", creative, 4, 1, "", fuel, 3, place},
		} {
			run(q)
		}
		d.enter("minecraft:the_nether")
		for _, q := range []trial{
			{"adventure", "adventure", 0, 1, "", fuel, 3, charge},
			{"zero", survive, 0, 0, fuel, "", 3, charge},
			{"one", survive, 1, 0, fuel, "", 3, charge},
			{"two", survive, 2, 1, "", fuel, 3, charge},
			{"three", survive, 3, 0, fuel, fuel, 3, charge},
			{"other-item", survive, 1, 1, "stone", fuel, 3, charge},
			{"defer", survive, 3, 0, "", fuel, 3, pass},
			{"place-main", survive, 2, 0, "stone", fuel, 3, place},
			{"place-on-empty", survive, 0, 0, "stone", "", 3, place},
			{"place-off", survive, 4, 1, "", fuel, 3, place},
			{"full-register", survive, 4, 0, fuel, "", 3, register},
			{"repeat", survive, 4, 0, fuel, "", 3, pass},
			{"registered", survive, 3, 0, fuel, "", 3, charge},
			{"creative", creative, 2, 0, fuel, "", 3, charge},
			{"last-main", survive, 0, 0, fuel, "stone", 1, charge},
			{"last-off", survive, 3, 1, fuel, fuel, 1, charge},
			{"spectator", "spectator", 1, 0, fuel, "", 3, pass},
		} {
			run(q)
		}
	})
}
