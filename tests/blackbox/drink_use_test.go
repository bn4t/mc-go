//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Follow the finishing sound, conversion and cooldown on one owner
// stream. The use flags are the only hand metadata on these stacks.
func (u *handTrace) watchMeal(q conformance.Packet, r *protocol.PacketReader) {
	t := u.t
	switch q.ID {
	case server.IDPlayEntityMetadata:
		id, a := r.VarInt()
		field, b := r.Byte()
		if a != nil || b != nil {
			t.Fatalf("metadata %x", q.Data)
		}
		if id != u.client.EntityID || field != 8 {
			return
		}
		typ, c := r.VarInt()
		flags, d := r.Byte()
		end, e := r.Byte()
		if c != nil || d != nil || e != nil || typ != 0 || end != 255 || r.Remaining() != 0 {
			t.Fatalf("hand state %x", q.Data)
		}
		u.add(fmt.Sprintf("flags %d", flags))
	case server.IDPlayEntityEvent:
		id, a := r.Int()
		status, b := r.Byte()
		if a != nil || b != nil || r.Remaining() != 0 {
			t.Fatalf("entity event %x", q.Data)
		}
		if id == u.client.EntityID && status == 9 {
			u.add("finish")
		}
	case server.LatestVersion().IDs.PlaySound:
		cue, a := r.VarInt()
		src, b := r.VarInt()
		x, c := r.Int()
		y, d := r.Int()
		z, e := r.Int()
		v, f := r.Float()
		pitch, g := r.Float()
		seed, h := r.Long()
		if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || h != nil || r.Remaining() != 0 || u.seeds[seed] || x != 68 || y != -480 || z != 4 {
			t.Fatalf("meal sound %x", q.Data)
		}
		u.seeds[seed] = true
		switch {
		case (cue == 699 || cue == 841) && src == 6 && v == 1 && pitch >= .6 && pitch <= 1.4:
			if cue == 841 {
				u.add("honey")
			} else {
				u.add("eat")
			}
		case cue == 1311 && src == 7 && v == .5 && pitch >= .9 && pitch <= 1:
			u.add("burp")
		default:
			t.Fatalf("food sound %d src %d volume %g pitch %g", cue, src, v, pitch)
		}
	}
}

func TestDrinkUseCooldownParity(t *testing.T) {
	runHandTrace(t, "DrinkTimer", func(u *handTrace) {
		t := u.t
		u.inspect = u.watchMeal
		notePowerCommand(t, u.ctx, u.client, "gamemode survival", "commands.gamemode.success.self", "survival", u.watch)
		for hand := range 2 {
			u.equip(1-hand, "stick", "01ce070000")
			slot := []int{36, 45}[hand]
			active := fmt.Sprintf("flags %d", 1+2*hand)
			idle := fmt.Sprintf("flags %d", 2*hand)
			// Ordinary food cannot start at full hunger. Keep the capture
			// open beyond the longest use and expiration in this fixture.
			u.equip(hand, "apple"+handTimer, "019907"+timerSuffix)
			start := u.use(hand)
			u.until("full food", func() bool { return u.frame >= start+58 })
			u.expect("full food", start, handPacket{0, "ack"})
			for _, tc := range []struct {
				item, wire, after string
				ticks             int32
			}{
				{"milk_bucket", "019608", "0190080000", 32},
				{"potion", "01fe08", "01fd080000", 32},
				{"honey_bottle", "03840b", "02840b" + timerSuffix, 40},
			} {
				item := tc.item + handTimer
				if tc.item == "honey_bottle" {
					item += " 3"
				}
				u.equip(hand, item, tc.wire+timerSuffix)
				start := u.use(hand)
				want := []handPacket{{0, active}, {0, "ack"}}
				if tc.item == "milk_bucket" {
					u.until("second use", func() bool { return u.frame >= start+4 })
					retry := u.use(hand) - start
					if retry < 4 || retry >= tc.ticks-1 {
						t.Fatalf("retry after %d", retry)
					}
					want = append(want, handPacket{retry, "ack"})
				}
				u.inventory[slot] = tc.after
				finish := tc.ticks - 1
				want = append(want, handPacket{finish, "finish"})
				if tc.item == "honey_bottle" {
					u.inventory[37] = fmt.Sprintf("%02xfd080000", hand+1)
					want = append(want, handPacket{finish, "honey"}, handPacket{finish, "burp"})
				}
				want = append(want, handPacket{finish, "probe:key 16"}, handPacket{tc.ticks, idle})
				for _, i := range []int{36, 37, 45} {
					if i == slot || i == 37 && tc.item == "honey_bottle" {
						want = append(want, handPacket{tc.ticks, fmt.Sprintf("slot %d", i)})
					}
				}
				want = append(want, handPacket{finish + 15, "probe:key 0"})
				u.until("drink expiration", func() bool { return u.frame >= start+finish+18 })
				u.expect(fmt.Sprintf("hand %d %s", hand, item), start, want...)
			}
		}
	})
}

// A release cancels either hand. A hotbar change cancels only the
// main hand. Creative drinks retain the original stack after completion.
func TestDrinkInterruptParity(t *testing.T) {
	runHandTrace(t, "DrinkHold", func(u *handTrace) {
		t := u.t
		u.inspect = u.watchMeal
		change := func(slot int16) {
			var b protocol.Buffer
			b.Short(slot)
			sendChatWirePacket(t, u.client, server.IDPlayHeldChangeSB, b.Bytes())
		}
		for hand := range 2 {
			u.equip(1-hand, "stick", "01ce070000")
			u.equip(hand, "milk_bucket"+handTimer, "019608"+timerSuffix)
			active := fmt.Sprintf("flags %d", 1+2*hand)
			idle := fmt.Sprintf("flags %d", 2*hand)
			for _, release := range []bool{true, false} {
				start := u.use(hand)
				u.until("started", func() bool { return u.frame >= start+5 })
				if release {
					var a protocol.Buffer
					a.VarInt(5)
					a.Position(0, 0, 0)
					a.Byte(0)
					a.VarInt(0)
					sendChatWirePacket(t, u.client, server.IDPlayPlayerActionSB, a.Bytes())
				} else {
					change(2)
				}
				u.until("drink control", func() bool { return u.frame >= start+50 })
				want := []handPacket{{0, active}, {0, "ack"}}
				if release || hand == 0 {
					if len(u.packets) != 3 || u.packets[2].at-start < 5 || u.packets[2].at-start >= 31 {
						t.Fatalf("interrupted hand %d start %d got %v", hand, start, u.packets)
					}
					want = append(want, handPacket{u.packets[2].at - start, idle})
				} else {
					want = append(want, handPacket{31, "finish"}, handPacket{31, "probe:key 16"}, handPacket{32, idle}, handPacket{46, "probe:key 0"})
				}
				u.expect(fmt.Sprintf("hand %d release %t", hand, release), start, want...)
				if !release {
					change(0)
					u.until("back in hotbar", func() bool { return u.frame >= start+54 })
				}
			}
		}
	})
}

func TestFoodUseCooldownParity(t *testing.T) {
	runHandTrace(t, "FoodTimer", func(u *handTrace) {
		t := u.t
		notePowerCommand(t, u.ctx, u.client, "gamemode survival", "commands.gamemode.success.self", "survival", u.watch)
		notePowerCommand(t, u.ctx, u.client, "effect give @s minecraft:hunger 3 199 true", "commands.effect.give.success.single", "deplete", u.watch)
		wait := u.frame + 68
		u.until("finite hunger", func() bool { return u.frame >= wait })
		pools := func(level int32, sat float32) {
			tag := u.query(u.client.EntityID, u.watch)
			if tag["foodLevel"] != level || tag["foodSaturationLevel"] != sat || tag["foodExhaustionLevel"] != float32(4) {
				t.Fatalf("food %#v/%#v/%#v want %d/%v/4", tag["foodLevel"], tag["foodSaturationLevel"], tag["foodExhaustionLevel"], level, sat)
			}
		}
		pools(11, 0)
		u.inspect = u.watchMeal
		for h, tc := range []struct {
			item, wire   string
			ticks, level int32
			saturation   float32
		}{
			{"dried_kelp", "01f008", 16, 12, .6},
			{"bread", "01d507", 32, 17, 6.6},
		} {
			u.equip(1-h, "stick", "01ce070000")
			u.equip(h, tc.item+handTimer, tc.wire+timerSuffix)
			slot := []int{36, 45}[h]
			start := u.use(h)
			u.inventory[slot] = "00"
			u.until("meal expiration", func() bool { return u.frame >= start+tc.ticks+16 })
			pools(tc.level, tc.saturation)
			finish := tc.ticks - 1
			u.expect(tc.item, start, handPacket{0, fmt.Sprintf("flags %d", 2*h+1)}, handPacket{0, "ack"},
				handPacket{finish, "finish"}, handPacket{finish, "eat"}, handPacket{finish, "burp"}, handPacket{finish, "probe:key 16"},
				handPacket{tc.ticks, fmt.Sprintf("flags %d", 2*h)}, handPacket{tc.ticks, fmt.Sprintf("slot %d", slot)}, handPacket{finish + 15, "probe:key 0"})
		}
	})
}
