//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// An empty map transforms the hand when it is the last copy. A larger
// Survival stack shrinks in place with the filled map in storage. In
// Creative only the storage slot changes. All three start a timer.
func TestEmptyMapUseCooldownParity(t *testing.T) {
	runHandTrace(t, "MapTimer", func(u *handTrace) {
		t := u.t
		u.inspect = func(q conformance.Packet, r *protocol.PacketReader) {
			if q.ID != server.LatestVersion().IDs.PlaySoundEntity {
				return
			}
			id, a := r.VarInt()
			category, b := r.VarInt()
			who, d := r.VarInt()
			if a != nil || b != nil || d != nil || id != 1672 || category != 7 || who != u.client.EntityID {
				t.Fatalf("map cue %x", q.Data)
			}
			u.soundTail(r, 1, false)
			u.add("map cue")
		}
		var next int
		free := 37
		for _, mode := range []string{"survival", "creative"} {
			notePowerCommand(t, u.ctx, u.client, "gamemode "+mode, "commands.gamemode.success.self", "mode-"+mode, u.watch)
			for h := range 2 {
				u.equip(1-h, "stick", "01ce070000")
				slot := []int{36, 45}[h]
				for _, count := range []int{1, 3} {
					label := fmt.Sprintf("%s hand %d count %d", mode, h, count)
					u.equip(h, fmt.Sprintf("map%s %d", handTimer, count), fmt.Sprintf("%02xed09%s", count, timerSuffix))
					filled := fmt.Sprintf("01ed0801002e%02x", next)
					next++
					expected := "inventory"
					if mode == "survival" && count == 1 {
						u.inventory[slot] = filled
					} else {
						if mode == "survival" {
							u.inventory[slot] = "02ed09" + timerSuffix
						} else {
							expected = fmt.Sprintf("slot %d", free)
						}
						u.inventory[free] = filled
						free++
					}
					start := u.use(h)
					u.until("map cooldown expired", func() bool { return u.frame >= start+17 })
					u.expect(label, start, handPacket{0, "map cue"}, handPacket{0, "probe:key 16"}, handPacket{0, expected}, handPacket{0, "ack"}, handPacket{15, "probe:key 0"})
				}
			}
		}
	})
}

// A frozen hook cannot land or age out. Verify the immediate retry
// is acknowledged without removing it, including in the offhand.
func TestFishingRodUseCooldownParity(t *testing.T) {
	runHandTrace(t, "RodTimer", func(u *handTrace) {
		t := u.t
		var hook int32
		ids := server.LatestVersion().IDs
		u.inspect = func(q conformance.Packet, r *protocol.PacketReader) {
			switch q.ID {
			case ids.PlaySound:
				id, a := r.VarInt()
				category, b := r.VarInt()
				x, d := r.Int()
				y, e := r.Int()
				z, f := r.Int()
				if a != nil || b != nil || d != nil || e != nil || f != nil || category != 6 || x != 68 || y != -480 || z != 4 {
					t.Fatalf("rod cue %x", q.Data)
				}
				switch id {
				case 642:
					u.soundTail(r, .5, true)
					u.add("cast")
				case 640:
					u.soundTail(r, 1, true)
					u.add("reel")
				default:
					t.Fatalf("unexpected sound %d", id)
				}
			case server.IDPlaySpawnEntity:
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok || sp.typ != mustEType(t, "fishing_bobber") || sp.data != u.client.EntityID || hook != 0 || sp.eid <= 0 {
					t.Fatalf("hook %x while tracking %d", q.Data, hook)
				}
				hook = sp.eid
				u.add("spawn")
			case server.IDPlayRemoveEntity:
				count, a := r.VarInt()
				id, b := r.VarInt()
				if a != nil || b != nil || count != 1 || r.Remaining() != 0 || hook == 0 || id != hook {
					t.Fatalf("unexpected removal %x hook %d", q.Data, hook)
				}
				hook = 0
				u.add("remove")
			}
		}
		for _, mode := range []string{"survival", "creative"} {
			notePowerCommand(t, u.ctx, u.client, "gamemode "+mode, "commands.gamemode.success.self", "mode-"+mode, u.watch)
			for h := range 2 {
				u.equip(1-h, "stick", "01ce070000")
				u.equip(h, "fishing_rod"+handTimer, "01ba08"+timerSuffix)
				start := u.use(h)
				retry := u.use(h) - start
				if retry >= 15 {
					t.Fatalf("missed retry window at %d", retry)
				}
				u.until("cast timer", func() bool { return u.frame >= start+17 })
				u.expect("cast", start, handPacket{0, "cast"}, handPacket{0, "spawn"}, handPacket{0, "probe:key 16"}, handPacket{0, "ack"}, handPacket{retry, "ack"}, handPacket{15, "probe:key 0"})
				start = u.use(h)
				u.until("reel timer", func() bool { return u.frame >= start+17 })
				u.expect("retrieve", start, handPacket{0, "remove"}, handPacket{0, "reel"}, handPacket{0, "probe:key 16"}, handPacket{0, "ack"}, handPacket{15, "probe:key 0"})
			}
		}
	})
}
