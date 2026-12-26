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
)

func TestGliderDurabilityParity(t *testing.T) {
	runMobAirProbe(t, "WingTrace", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		enableInventoryClock(p.entityReachProbe)
		p.command("fill 5 -61 -4 14 -61 4 stone")
		p.command("tp @s 8.5 -51 0.5 90 0")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		var score int32
		var frames []int32
		var events []string
		watch := func(q conformance.Packet) {
			if q.ID == server.IDPlayUpdateScore {
				r := protocol.NewPacketReader(q.Data)
				who, _ := r.String()
				obj, _ := r.String()
				n, _ := r.VarInt()
				if who == c.Username() && obj == "ShopClock" {
					score = n
				}
			}
			if q.ID == server.IDPlayContainerSlot || q.ID == server.IDPlaySetPlayerInventory || q.ID == server.IDPlayEntityEvent || q.ID == server.IDPlaySetEquipment {
				frames = append(frames, score)
				events = append(events, fmt.Sprintf("%02x/%x", q.ID, q.Data))
			}
		}
		clock := &combatClock{t: t, peer: c, age: p.start, observe: watch, extra: []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory}}

		mode := "survival"
		for i, tc := range []struct {
			slot, item, mode   string
			flying, start, end int8
			setup, delta       string
			damage             int32
		}{
			{"armor.head", `iron_sword[equippable={slot:"head"},glider={}]`, "survival", 0, 1, 1, "14/0002000501bf0702002004470000000101010000a40b22", "14/0003000501bf0703002004470000000101010000a40b220301", 1},
			{"armor.feet", `iron_sword[equippable={slot:"feet"},glider={}]`, "survival", 0, 1, 1, "14/0005000801bf0702002001470000000101010000a40b22", "14/0006000801bf0703002001470000000101010000a40b220301", 1},
			{"armor.legs", `iron_sword[equippable={slot:"legs"},glider={}]`, "survival", 0, 1, 1, "14/0008000701bf0702002002470000000101010000a40b22", "14/0009000701bf0703002002470000000101010000a40b220301", 1},
			{"armor.chest", `iron_sword[equippable={slot:"chest"},glider={}]`, "survival", 0, 1, 1, "14/000b000601bf0702002003470000000101010000a40b22", "14/000c000601bf0703002003470000000101010000a40b220301", 1},
			{"weapon.mainhand", `iron_sword[equippable={slot:"mainhand"},glider={}]`, "survival", 0, 1, 1, "14/000e002401bf0702002000470000000101010000a40b22", "14/000f002401bf0703002000470000000101010000a40b220301", 0},
			{"weapon.offhand", `iron_sword[equippable={slot:"offhand"},glider={}]`, "survival", 0, 1, 1, "14/0011002d01bf0702002005470000000101010000a40b22", "14/0012002d01bf0703002005470000000101010000a40b220301", 1},
			{"armor.body", `iron_sword[equippable={slot:"body"},glider={}]`, "survival", 0, 1, 1, "", "", 1},
			{"saddle", `iron_sword[equippable={slot:"saddle"},glider={}]`, "survival", 0, 1, 1, "", "", 1},
			{"armor.chest", `iron_chestplate[glider={}]`, "survival", 0, 1, 1, "14/0014000601e307010022", "14/0015000601e3070200220301", 1},
			{"armor.chest", `elytra[damage=430]`, "survival", 0, 1, 0, "14/0017000601fa06010003ae03", "14/0018000601fa06010003af03", 431},
			{"saddle", `iron_sword[equippable={slot:"saddle"},glider={},damage=248]`, "survival", 0, 1, 0, "", "", 249},
			{"armor.chest", `stone[equippable={slot:"chest"},glider={}]`, "survival", 0, 1, 1, "14/001a0006010102002003470000000101010000a40b22", "", 0},
			{"weapon.mainhand", `elytra[glider={},equippable={slot:"chest"}]`, "survival", 0, 0, 0, "14/001c002401fa0601002003470000000101010000a40b", "", 0},
			{"armor.chest", `elytra`, "creative", 0, 1, 1, "14/001e000601fa060000", "", 0},
			{"armor.chest", `elytra`, "creative", 1, 0, 0, "14/0020000601fa060000", "", 0},
			{"armor.chest", `elytra`, "spectator", 1, 0, 0, "14/0022000601fa060000", "", 0},
		} {
			if tc.mode != mode {
				movingBorderReply(t, p.command("gamemode "+tc.mode), "commands.gamemode.success.self")
				mode = tc.mode
			}
			clock.command("item replace entity @s "+tc.slot+" with "+tc.item, "commands.item.entity.set.success.single")
			if mode != "survival" {
				sendChatWirePacket(t, c, server.IDPlayPlayerAbilitiesSB, []byte{byte(tc.flying) << 1})
			}
			waitInventoryFrames(p.entityReachProbe, watch)
			initial := events
			events, frames = nil, nil
			first := p.requestQuery(c.EntityID)
			sendRidingJumpBB(p, -5, 6, 7)
			last := p.requestQuery(c.EntityID)
			before := p.queryReply(first, watch)
			frame := score
			start := p.queryReply(last, watch)
			at := score
			if frame <= 0 || at < frame || at-frame > 3 {
				t.Fatalf("case %d glide ingress %d..%d", i, frame, at)
			}
			for score-at < 23 {
				q, err := c.ReadPacket(p.ctx)
				if err != nil {
					t.Fatal(err)
				}
				watch(q)
			}
			end := p.query(c.EntityID, watch)
			elapsed := score - frame
			if elapsed < 23 || elapsed >= 39 {
				t.Fatalf("case %d crossed the measured wear interval: %d frames", i, elapsed)
			}
			// Bracket the command between two in-band queries. If a score
			// arrives in between, both adjacent frame numbers remain possible.
			if len(frames) > 0 && (len(frames) != 1 || frames[0] < frame+20 || frames[0] > at+20) {
				t.Fatalf("case %d wear at %v for ingress %d..%d, want +20", i, frames, frame, at)
			}
			if now := clock.now(); now != clock.age {
				t.Fatalf("world age %d want %d", now, clock.age)
			}
			abilities, _ := before["abilities"].(map[string]any)
			if before["OnGround"] != int8(0) || abilities["flying"] != tc.flying || before["FallFlying"] != int8(0) || start["FallFlying"] != tc.start || end["FallFlying"] != tc.end {
				t.Fatalf("case %d %s ground %v flight %v glide %v/%v/%v, want flight %d glide 0/%d/%d", i, tc.slot, before["OnGround"], abilities["flying"], before["FallFlying"], start["FallFlying"], end["FallFlying"], tc.flying, tc.start, tc.end)
			}
			if !slices.Equal(initial, strings.Fields(tc.setup)) || !slices.Equal(events, strings.Fields(tc.delta)) {
				t.Fatalf("case %d %s initial %v delta %v, want %s and %s", i, tc.slot, initial, events, tc.setup, tc.delta)
			}
			// The main hand is in Inventory. Body and saddle have no menu
			// cell and their wear is visible only in the equipment query.
			if tc.slot != "weapon.mainhand" {
				gear, _ := end["equipment"].(map[string]any)
				key := strings.TrimPrefix(strings.TrimPrefix(tc.slot, "armor."), "weapon.")
				item, _ := gear[key].(map[string]any)
				parts, _ := item["components"].(map[string]any)
				raw, present := parts["minecraft:damage"]
				id, _, _ := strings.Cut(tc.item, "[")
				if item["id"] != "minecraft:"+id || present != (tc.damage != 0) || present && raw != tc.damage {
					t.Fatalf("case %d %s gear %v, want %s damage %d", i, key, gear, id, tc.damage)
				}
			}
			p.command("item replace entity @s " + tc.slot + " with air")
			waitInventoryFrames(p.entityReachProbe, watch)
			events = nil
		}
	})
}
