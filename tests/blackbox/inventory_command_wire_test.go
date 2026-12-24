//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare the entire inventory stream. Each 0x14 advances only its own
// window. The initial contents of each menu have revision one.
func TestInventoryCommandUpdatesParity(t *testing.T) {
	const (
		air    = 0
		wheat  = 980
		paper  = 1057
		helmet = 982
		boots  = 985
		planks = 63
		log    = 161
	)
	type change struct{ window, slot, item, count int32 }
	player := func(slot, item, count int32) change { return change{0, slot, item, count} }
	merchant := func(slot, item, count int32) change { return change{1, slot, item, count} }
	cursor := func(item, count int32) change { return change{-1, -1, item, count} }
	type step func(string, ...change)
	stack := func(b *protocol.Buffer, c change) {
		b.VarInt(c.count)
		if c.count > 0 {
			b.VarInt(c.item)
			b.VarInt(0)
			b.VarInt(0)
		}
	}
	trace := func(name string, steps func(step)) {
		t.Run(name, func(t *testing.T) {
			runMobAirProbe(t, name, func(p *mobAirProbe) {
				t := p.t
				p.command("gamemode survival")
				p.command("gamerule minecraft:spawn_mobs false")
				enableInventoryClock(p.entityReachProbe)
				state := [2]int32{1, 1}
				steps(func(cmd string, changes ...change) {
					t.Helper()
					var got, want []string
					watch := func(pkt conformance.Packet) {
						switch pkt.ID {
						case server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlayContainerClose:
							got = append(got, fmt.Sprintf("%02x.%x", pkt.ID, pkt.Data))
						}
					}
					switch cmd {
					case "open merchant":
						if err := p.client.Command(`summon villager 10.5 -60 0.5 {NoAI:1b,NoGravity:1b,Offers:{Recipes:[{buy:{id:"paper",count:2},sell:{id:"emerald",count:1}}]},VillagerData:{profession:"farmer",level:2},Xp:11}`); err != nil {
							t.Fatal(err)
						}
						id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
						interactEquine(t, p.client, id)
						var slots [39]change
						for _, c := range changes {
							slots[c.slot] = c
						}
						var content protocol.Buffer
						content.VarInt(1)
						content.VarInt(1)
						content.VarInt(39)
						for _, c := range slots {
							stack(&content, c)
						}
						content.VarInt(0)
						want = append(want, fmt.Sprintf("12.%x", content.Bytes()))
						changes = nil
					case "close":
						var close protocol.Buffer
						close.VarInt(1)
						sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, close.Bytes())
					default:
						if err := p.client.Command(cmd); err != nil {
							t.Fatal(err)
						}
					}
					waitInventoryFrames(p.entityReachProbe, watch)
					for _, c := range changes {
						var b protocol.Buffer
						if c.window < 0 {
							stack(&b, c)
							want = append(want, fmt.Sprintf("60.%x", b.Bytes()))
							continue
						}
						state[c.window]++
						b.VarInt(c.window)
						b.VarInt(state[c.window])
						b.Short(int16(c.slot))
						stack(&b, c)
						want = append(want, fmt.Sprintf("14.%x", b.Bytes()))
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("%s got %v, want %v", cmd, got, want)
					}
				})
			})
		})
	}
	trace("ClearOrder", func(run step) {
		run("clear @s", player(0, air, 0))
		run("clear @s", player(0, air, 0))
		run("item replace entity @s hotbar.1 with wheat 3", player(37, wheat, 3))
		run("item replace entity @s inventory.1 with wheat 8", player(10, wheat, 8))
		run("item replace entity @s inventory.0 with wheat 4", player(9, wheat, 4))
		run("item replace entity @s weapon.offhand with wheat 5", player(45, wheat, 5))
		run("clear @s emerald", player(0, air, 0))
		run("clear @s wheat 0", player(0, air, 0))
		run("clear @s wheat 5", player(9, wheat, 2), player(37, air, 0), player(0, air, 0))
		run("clear @s", player(9, air, 0), player(10, air, 0), player(45, air, 0), player(0, air, 0))
		run("clear @s", player(0, air, 0))
		run("item replace entity @s inventory.1 with paper 4", player(10, paper, 4))
		run("item replace entity @s weapon.offhand with paper 6", player(45, paper, 6))
		run("open merchant", merchant(4, paper, 4))
		run("clear @s emerald", player(0, air, 0))
		run("clear @s paper 0", player(0, air, 0))
		run("clear @s paper 2", merchant(4, paper, 2), player(0, air, 0))
		run("clear @s", merchant(4, air, 0), player(0, air, 0))
		run("close", player(45, air, 0))
		run("item replace entity @s hotbar.1 with paper", player(37, paper, 1))
		run("clear @s", player(37, air, 0), player(0, air, 0))
	})
	trace("ClearInputs", func(run step) {
		run("clear @s", player(0, air, 0))
		run("item replace entity @s armor.head with leather_helmet", player(5, helmet, 1))
		run("item replace entity @s armor.feet with leather_boots", player(8, boots, 1))
		run("item replace entity @s weapon.offhand with wheat 3", player(45, wheat, 3))
		run("item replace entity @s player.crafting.0 with wheat 5", player(0, air, 0), player(0, air, 0), player(1, wheat, 5))
		run("item replace entity @s player.crafting.3 with wheat 6", player(0, air, 0), player(0, air, 0), player(4, wheat, 6))
		run("item replace entity @s player.cursor with wheat 7", cursor(wheat, 7))
		run("clear @s wheat 0", player(0, air, 0))
		run("clear @s wheat 4", player(1, wheat, 4), player(45, air, 0), player(0, air, 0))
		run("clear @s wheat 11", player(0, air, 0), player(0, air, 0), player(1, air, 0), player(4, air, 0), cursor(wheat, 6), player(0, air, 0))
		run("clear @s", player(5, air, 0), player(8, air, 0), cursor(air, 0), player(0, air, 0))
		run("item replace entity @s player.crafting.0 with oak_log 2", player(0, planks, 4), player(0, planks, 4), player(1, log, 2))
		run("clear @s wheat", player(0, planks, 4))
		run("clear @s oak_log 1", player(1, log, 1), player(0, planks, 4))
		run("clear @s", player(0, air, 0), player(1, air, 0), player(0, air, 0))
		run("item replace entity @s inventory.1 with paper 5", player(10, paper, 5))
		run("open merchant", merchant(4, paper, 5))
		run("item replace entity @s player.cursor with paper 3", cursor(paper, 3))
		run("clear @s paper 0", player(0, air, 0))
		run("clear @s", merchant(4, air, 0), cursor(air, 0), player(0, air, 0))
		run("close")
		run("item replace entity @s hotbar.1 with paper", player(37, paper, 1))
		run("clear @s", player(37, air, 0), player(0, air, 0))
	})
	trace("ReplaceMenu", func(run step) {
		run("item replace entity @s hotbar.1 with paper 4", player(37, paper, 4))
		run("item replace entity @s hotbar.1 with paper 4")
		run("item replace entity @s inventory.3 with air")
		run("item replace entity @s weapon.offhand with wheat", player(45, wheat, 1))
		run("item replace entity @s enderchest.1 with paper 5")
		run("item replace entity @s armor.body with paper")
		run("item replace entity @s player.cursor with air")
		run("item replace entity @s hotbar.2 with paper 3", player(38, paper, 3))
		run("clear @s", player(37, air, 0), player(38, air, 0), player(45, air, 0), player(0, air, 0))
		run("item replace entity @s player.crafting.2 with oak_log 3", player(0, planks, 4), player(0, planks, 4), player(3, log, 3))
		run("item replace entity @s player.crafting.2 with oak_log 3", player(0, planks, 4), player(0, planks, 4))
		run("item replace entity @s player.crafting.1 with oak_log 1", player(0, air, 0), player(0, air, 0), player(2, log, 1))
		run("clear @s oak_log 1", player(0, planks, 4), player(2, air, 0), player(0, planks, 4))
		run("clear @s", player(0, air, 0), player(3, air, 0), player(0, air, 0))
		run("open merchant")
		run("item replace entity @s inventory.1 with wheat 2", merchant(4, wheat, 2))
		run("item replace entity @s inventory.1 with wheat 2")
		run("item replace entity @s inventory.1 with paper 3", merchant(4, paper, 3))
		run("item replace entity @s weapon.offhand with paper")
		run("item replace entity @s armor.head with leather_helmet")
		run("item replace entity @s player.cursor with wheat 4", cursor(wheat, 4))
		run("item replace entity @s player.cursor with wheat 4")
		run("clear @s wheat 2", cursor(wheat, 2), player(0, air, 0))
		run("item replace entity @s player.cursor with air", cursor(air, 0))
		run("close", player(5, helmet, 1), player(45, paper, 1))
		run("item replace entity @s hotbar.1 with paper", player(37, paper, 1))
		run("clear @s", player(5, air, 0), player(10, air, 0), player(37, air, 0), player(45, air, 0), player(0, air, 0))
	})
}

// Inventory updates can be published by the player tick after command
// completion. Bound the observation by two play-time ticks, including
// when world simulation is frozen.
func waitInventoryFrames(p *entityReachProbe, watch func(conformance.Packet)) {
	t := p.t
	t.Helper()
	p.query(p.client.EntityID, watch)
	frame := func() int32 {
		if err := p.client.Command("scoreboard players get @s ShopClock"); err != nil {
			t.Fatal(err)
		}
		p.serial++
		var score []conformance.Packet
		if err := compactSaveFence(p.ctx, p.client, fmt.Sprintf("shop-frame-%d", p.serial), func(pkt conformance.Packet) {
			watch(pkt)
			if pkt.ID == server.IDPlaySystemChatCB {
				score = append(score, pkt)
			}
		}); err != nil {
			t.Fatal(err)
		}
		args := movingBorderReply(t, score, "commands.scoreboard.players.get.success")
		if len(args) >= 2 {
			if v, ok := args[1].(map[string]any); ok {
				if n, ok := v[""].(int32); ok {
					return n
				}
			}
			if n, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32); err == nil {
				return int32(n)
			}
		}
		t.Fatalf("clock arguments %#v", args)
		return 0
	}
	start := frame()
	for frame() < start+2 {
	}
	p.query(p.client.EntityID, watch)
}

func enableInventoryClock(p *entityReachProbe) {
	t := p.t
	t.Helper()
	movingBorderReply(t, p.command("scoreboard objectives add ShopClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	for {
		for _, pkt := range p.command(`execute if score @s ShopClock matches 0.. run tellraw @s "shop-clock-ready"`) {
			if compactSaveLiteralToken(pkt, "shop-clock-ready") {
				return
			}
		}
	}
}
