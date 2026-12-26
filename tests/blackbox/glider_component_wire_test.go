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

func TestGliderComponentParity(t *testing.T) {
	runMobAirProbe(t, "WingTrace", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		enableInventoryClock(p.entityReachProbe)
		p.command("fill 5 -61 -4 14 -61 4 stone")
		p.command("tp @s 8.5 -51 0.5 90 0")

		for i, tc := range []struct {
			slot, item, cell, failure string
			fly                       bool
		}{
			{"armor.chest", `elytra`, "000601fa060000", "", true},
			{"armor.chest", `elytra[!glider]`, "000601fa06000122", "", false},
			{"armor.chest", `elytra[!equippable]`, "", "commands.item.target.no_changed.known_item", false},
			{"armor.chest", `elytra[equippable={slot:"head"}]`, "", "commands.item.target.no_changed.known_item", false},
			{"armor.chest", `elytra[equippable={slot:"chest",allowed_entities:[]}]`, "000601fa060100200347000001010101010000a40b", "", true},
			{"armor.chest", `stone[glider={}]`, "", "commands.item.target.no_changed.known_item", false},
			{"armor.chest", `stone[glider={},equippable={slot:"chest"}]`, "000601010200222003470000000101010000a40b", "", true},
			{"weapon.mainhand", `stone[glider={}]`, "00240101010022", "", false},
			{"armor.chest", `elytra[damage=431]`, "000601fa06010003af03", "", false},
			{"armor.chest", `elytra[damage=430]`, "000601fa06010003ae03", "", true},
			{"armor.chest", `stone[equippable={slot:"chest"},glider={}]`, "0006010102002003470000000101010000a40b22", "", true},
			{"armor.head", `iron_sword[equippable={slot:"head"},glider={}]`, "000501bf0702002004470000000101010000a40b22", "", true},
			{"armor.feet", `iron_sword[equippable={slot:"feet"},glider={}]`, "000801bf0702002001470000000101010000a40b22", "", true},
			{"armor.legs", `iron_sword[equippable={slot:"legs"},glider={}]`, "000701bf0702002002470000000101010000a40b22", "", true},
			{"armor.chest", `iron_sword[equippable={slot:"chest"},glider={}]`, "000601bf0702002003470000000101010000a40b22", "", true},
			{"weapon.mainhand", `iron_sword[equippable={slot:"mainhand"},glider={}]`, "002401bf0702002000470000000101010000a40b22", "", true},
			{"weapon.offhand", `iron_sword[equippable={slot:"offhand"},glider={}]`, "002d01bf0702002005470000000101010000a40b22", "", true},
			{"armor.body", `iron_sword[equippable={slot:"body"},glider={}]`, "", "", true},
			{"saddle", `iron_sword[equippable={slot:"saddle"},glider={}]`, "", "", true},
			{"armor.chest", `iron_chestplate[glider={}]`, "000601e307010022", "", true},
			{"armor.chest", `iron_chestplate[glider={},damage=239]`, "000601e30702002203ef01", "", false},
			{"armor.chest", `elytra[glider={}]`, "000601fa060000", "", true},
			{"armor.chest", `elytra[glider={x:1}]`, "000601fa060000", "", true},
			{"armor.chest", `stone[glider=1]`, "", "arguments.item.component.malformed Not a map: 1", false},
			{"armor.chest", `stone[glider=true]`, "", "arguments.item.component.malformed Not a map: 1b", false},
			{"armor.chest", `stone[!glider]`, "", "commands.item.target.no_changed.known_item", false},
		} {
			var updates []string
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot:
					r := protocol.NewPacketReader(q.Data)
					menu, e := r.VarInt()
					state, f := r.VarInt()
					if e != nil || f != nil || menu != 0 || state < 0 || state > 32767 {
						t.Fatalf("case %d header %x", i, q.Data)
					}
					v, _ := r.Read(r.Remaining())
					updates = append(updates, fmt.Sprintf("%x", v))
				case server.IDPlaySetEquipment, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent:
					t.Fatalf("case %d unexpected packet %#x %x", i, q.ID, q.Data)
				}
			}
			packets := capturePlayCommand(t, c, "item replace entity @s "+tc.slot+" with "+tc.item, server.IDPlayContainerSlot, server.IDPlaySetEquipment, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent)
			for _, q := range packets {
				watch(q)
			}
			key, reason, _ := strings.Cut(tc.failure, " ")
			if key == "" {
				key = "commands.item.entity.set.success.single"
			}
			args := movingBorderReply(t, packets, key)
			if reason != "" && (len(args) == 0 || mobKBComponentTextBB(args[len(args)-1]) != reason) {
				t.Fatalf("case %d expected %s, got %v", i, reason, args)
			}
			waitInventoryFrames(p.entityReachProbe, watch)
			before := p.query(c.EntityID, watch)
			var want []string
			if tc.cell != "" {
				want = []string{tc.cell}
			}
			if !slices.Equal(updates, want) {
				t.Fatalf("case %d inventory %v, want %v", i, updates, want)
			}
			if tc.slot == "armor.body" || tc.slot == "saddle" {
				gear, _ := before["equipment"].(map[string]any)
				value, _ := gear[strings.TrimPrefix(tc.slot, "armor.")].(map[string]any)
				if value["id"] != "minecraft:iron_sword" {
					t.Fatalf("case %d hidden gear %v", i, gear)
				}
			}
			sendRidingJumpBB(p, -10, 6, 0)
			start := p.query(c.EntityID, watch)
			waitInventoryFrames(p.entityReachProbe, watch)
			middle := p.query(c.EntityID, watch)
			sendRidingJumpBB(p, -10, 6, 0)
			stop := p.query(c.EntityID, watch)
			flying := int8(0)
			if tc.fly {
				flying = 1
			}
			if before["OnGround"] != int8(0) || before["FallFlying"] != int8(0) || start["FallFlying"] != flying || middle["FallFlying"] != flying || stop["FallFlying"] != int8(0) {
				t.Fatalf("case %d %s %s ground %v glide %v/%v/%v/%v, expected middle %d", i, tc.slot, tc.item, before["OnGround"], before["FallFlying"], start["FallFlying"], middle["FallFlying"], stop["FallFlying"], flying)
			}
			p.command("item replace entity @s " + tc.slot + " with air")
			waitInventoryFrames(p.entityReachProbe, func(conformance.Packet) {})
		}
	})
}
