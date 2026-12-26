//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Summoned items can exceed their stack size. Compare the initial stack
// with every destination slot and the final saved inventory, including
// when a damaged tool arrives with a count greater than one.
func TestPickupStackLimitsParity(t *testing.T) {
	var replies []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.command("scoreboard objectives add pickTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("pickTime")
		d.command("tp RelGuest 9.5 -60 8.5", "commands.teleport.success.location.single")
		d.command("gamemode survival", "commands.gamemode.success.self")
		d.waitForEntityTicks([2]int32{0, 0})
		itemID, _ := server.EntityTypeID("item")
		d.extra = []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory}
		var current []any
		for i, tc := range []struct {
			seed, item         string
			count              int32
			patch, meta, slots string
		}{
			{``, "stick", 9, `max_stack_size:4`, "050801080709ce0701000104ff", "002404ce0701000104 002504ce0701000104 002601ce0701000104"},
			{`stick[max_stack_size=4] 3`, "stick", 4, `max_stack_size:4`, "050801080704ce0701000104ff", "002404ce0701000104 002503ce0701000104"},
			{`stick[max_stack_size=4] 2`, "stick", 3, `max_stack_size:5`, "050801080703ce0701000105ff", "002503ce0701000105"},
			{`stick[damage=0] 62`, "stick", 5, `damage:0`, "050801080705ce0701000300ff", "002440ce0701000300 002503ce0701000300"},
			{`stick 62`, "stick", 5, `damage:0`, "050801080705ce0701000300ff", "002505ce0701000300"},
			{`iron_sword[!max_damage,max_stack_size=4] 2`, "iron_sword", 5, `"!minecraft:max_damage":{},max_stack_size:4`, "050801080705bf070101010402ff", "002404bf070101010402 002503bf070101010402"},
			{`iron_sword[!max_damage,damage=3,max_stack_size=4] 2`, "iron_sword", 5, `"!minecraft:max_damage":{},max_stack_size:4,damage:3`, "050801080705bf0702010303010402ff", "002404bf0702010303010402 002503bf0702010303010402"},
			{`saddle[max_stack_size=4] 3`, "saddle", 8, `max_stack_size:4`, "050801080708e10601000104ff", "002404e10601000104 002504e10601000104 002603e10601000104"},
			{`stone[max_stack_size=99] 95`, "stone", 9, `max_stack_size:99`, "0508010807090101000163ff", "0024630101000163 0025050101000163"},
			{`snowball[max_stack_size=99] 98`, "snowball", 99, `max_stack_size:99`, "050801080763940801000163ff", "002463940801000163 002562940801000163"},
			{`snowball[max_stack_size=99] 98`, "snowball", 1, `max_stack_size:99`, "050801080701940801000163ff", "002463940801000163"},
			{`stick[!max_stack_size]`, "stick", 3, `"!minecraft:max_stack_size":{}`, "050801080703ce07000101ff", "002501ce07000101 002601ce07000101 002701ce07000101"},
			{``, "stick", 3, `max_stack_size:1,max_damage:10,damage:0`, "050801080703ce0703000300020a0101ff", "002401ce0703000300020a0101 002501ce0703000300020a0101 002601ce0703000300020a0101"},
			{``, "stick", 3, `max_stack_size:1,max_damage:10,damage:2`, "050801080703ce0703000302020a0101ff", "002403ce0703000302020a0101"},
			{``, "stick", 3, `max_stack_size:1,max_damage:10,damage:2,unbreakable:{}`, "050801080703ce0704000302020a010104ff", "002401ce0704000302020a010104 002501ce0704000302020a010104 002601ce0704000302020a010104"},
			{``, "stone", 65, ``, "050801080741010000ff", "002440010000 002501010000"},
			{``, "iron_sword", 3, `damage:1`, "050801080703bf0701000301ff", "002403bf0701000301"},
			{``, "iron_sword", 3, `damage:0`, "050801080703bf070000ff", "002401bf070000 002501bf070000 002601bf070000"},
		} {
			d.observe = nil
			_ = d.capture("clear @s")
			relData(t, d, "data get entity @s Inventory", "[]")
			if tc.seed != "" {
				d.command("item replace entity @s hotbar.0 with "+tc.seed, "commands.item.entity.set.success.single")
			}
			d.waitPlayerFrames("pickTime", 3)
			var events []string
			var source, revision int32
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					if s, ok := dfDecodeSpawn(p.Data); ok && s.typ == itemID {
						id, e := r.VarInt()
						if e != nil || id <= 0 || source != 0 {
							t.Fatalf("%d spawn %x", i, p.Data)
						}
						source = id
						events = append(events, "spawn")
					}
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err == nil && id == source && source != 0 {
						events = append(events, fmt.Sprintf("meta.%x", p.Data[len(p.Data)-r.Remaining():]))
					}
				case server.IDPlayTakeItem:
					id, a := r.VarInt()
					owner, b := r.VarInt()
					n, c := r.VarInt()
					if a != nil || b != nil || c != nil || r.Remaining() != 0 || source == 0 || id != source || owner != d.peer.EntityID || n != tc.count {
						t.Fatalf("%d take %x source %d owner %d", i, p.Data, source, d.peer.EntityID)
					}
					events = append(events, "take")
				case server.IDPlayContainerSlot:
					menu, a := r.VarInt()
					state, b := r.VarInt()
					if a != nil || b != nil || menu != 0 || state <= 0 || revision > 0 && state != revision+1 {
						t.Fatalf("%d slot %x after %d", i, p.Data, revision)
					}
					revision = state
					events = append(events, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
				case server.IDPlaySetPlayerInventory:
					t.Fatalf("%d extra slot %x", i, p.Data)
				case server.IDPlayRemoveEntity:
					n, e := r.VarInt()
					if e != nil || n < 0 {
						t.Fatalf("%d remove %x", i, p.Data)
					}
					for range n {
						id, e := r.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if source != 0 && id == source {
							events = append(events, "remove")
						}
					}
				}
			}
			d.command(fmt.Sprintf(`summon item 2.5 -59.9 8.5 {Tags:[pick],NoGravity:1b,Motion:[0d,0d,0d],Item:{id:"minecraft:%s",count:%d,components:{%s}}}`, tc.item, tc.count, tc.patch), "commands.summon.success")
			d.waitPlayerFrames("pickTime", 5)
			args := relReplies(t, d, "data get entity @s Inventory", "commands.data.entity.query")[0]
			relReplies(t, d, "execute if entity @e[tag=pick]", "commands.execute.conditional.fail")
			want := []string{"spawn", "meta." + tc.meta, "meta." + tc.meta, "take"}
			want = append(want, strings.Fields(tc.slots)...)
			want = append(want, "remove")
			if !slices.Equal(events, want) {
				t.Errorf("%d %s events %v want %v", i, tc.item, events, want)
			}
			if len(args) != 2 || mobKBComponentTextBB(args[1]) == "[]" {
				t.Fatalf("empty inventory %d %v", i, args)
			}
			if replies != nil && !reflect.DeepEqual(replies[i], args[1]) {
				t.Errorf("%d inventory %s want %s", i, mobKBComponentTextBB(args[1]), mobKBComponentTextBB(replies[i]))
			}
			current = append(current, args[1])
		}
		if replies == nil {
			replies = current
		}
	})
}
