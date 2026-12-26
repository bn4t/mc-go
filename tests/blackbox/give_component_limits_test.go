//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGiveComponentLimitsParity(t *testing.T) {
	const ok = "commands.give.success.single"
	const large = "commands.give.failed.toomanyitems"
	const incompatible = "arguments.item.malformed"
	countField := regexp.MustCompile(`count: ([0-9]+)`)
	type observation struct {
		args      []any
		slots     []string
		inventory any
	}
	var reference []observation
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.command("scoreboard objectives add grantTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("grantTime")
		d.extra = []int32{server.IDPlayContainerSlot}
		item, _ := server.EntityTypeID("item")
		var current []observation
		for i, tc := range []struct {
			seed, give, key string
			total           int32
			counts          string
		}{
			{``, `stick[max_stack_size=4] 9`, ok, 9, "4 4 1"},
			{``, `iron_sword[!max_damage,max_stack_size=7] 8`, ok, 8, "7 1"},
			{``, `iron_sword[!max_damage,max_stack_size=7,damage=3] 9`, ok, 9, "7 2"},
			{``, `stick[max_stack_size=1] 101`, large, 100, ""},
			{``, `stick[!max_stack_size] 101`, large, 100, ""},
			{``, `stick[!max_stack_size] 3`, ok, 3, "1 1 1"},
			{``, `stick[max_stack_size=99] 9901`, large, 9900, ""},
			{``, `stick[max_stack_size=99] 207`, ok, 207, "99 99 9"},
			{``, `stick[max_stack_size=3,damage=5] 7`, ok, 7, "3 3 1"},
			{``, `saddle[max_stack_size=5,unbreakable={}] 11`, ok, 11, "5 5 1"},
			{``, `stick[max_stack_size=2,max_damage=8] 5`, incompatible, 0, ""},
			{``, `stick[max_damage=9] 6410`, incompatible, 0, ""},
			{``, `snowball[max_stack_size=64] 34`, ok, 34, "34"},
			{``, `stone 6401`, large, 6400, ""},
			{``, `diamond_sword 101`, large, 100, ""},
			{``, `iron_sword[!max_damage,max_stack_size=4] 401`, large, 400, ""},
			{``, `stick[damage=0] 73`, ok, 73, "64 9"},
			{``, `stick[damage=3] 72`, ok, 72, "64 8"},
			{``, `stick[damage=3,max_stack_size=1,max_damage=10] 3`, ok, 3, "1 1 1"},
			{``, `stick[max_stack_size=2] 2`, ok, 2, "2"},
			{``, `stick[max_stack_size=2] 3`, ok, 3, "2 1"},
			{``, `air 99`, ok, 99, ""},
			{``, `air 1`, ok, 1, ""},
			{``, `air 3`, ok, 3, ""},
			{``, `air 100`, ok, 100, ""},
			{``, `air 101`, large, 100, ""},
			{``, `air[max_stack_size=20] 102`, large, 100, ""},
			{``, `air[max_stack_size=20] 2`, ok, 2, ""},
			{``, `air[damage=3] 2`, ok, 2, ""},
			{``, `iron_sword[!max_damage,damage=5,max_stack_size=3] 5`, ok, 5, "3 2"},
			{``, `stick[max_stack_size=1,custom_name="A"] 101`, large, 100, ""},
			{``, `stick[max_stack_size=1,custom_name="A"] 4`, ok, 4, "1 1 1 1"},
			{`stick[max_stack_size=4] 3`, `stick[max_stack_size=4] 6`, ok, 6, "4 4 1"},
			{`iron_sword[!max_damage,max_stack_size=4,damage=3] 2`, `iron_sword[!max_damage,max_stack_size=4,damage=3] 7`, ok, 7, "4 4 1"},
			{`stick[damage=0] 10`, `stick 1`, ok, 1, "10 1"},
			{`stick[damage=0] 10`, `stick[damage=0] 60`, ok, 60, "64 6"},
			{`stick[max_stack_size=4] 3`, `stick[max_stack_size=5] 9`, ok, 9, "3 5 4"},
			{`stick 63`, `stick[max_stack_size=64] 5`, ok, 5, "64 4"},
			{`stick[damage=1] 3`, `stick[damage=1] 6`, ok, 6, "9"},
			{`iron_sword[!max_damage,max_stack_size=4] 2`, `iron_sword[!max_damage,max_stack_size=4,damage=0] 2`, ok, 2, "4"},
			{`saddle[max_stack_size=4] 2`, `saddle[max_stack_size=4] 10`, ok, 10, "4 4 4"},
			{`stone[max_stack_size=99] 71`, `stone[max_stack_size=99] 191`, ok, 191, "99 99 64"},
			{`stick[max_stack_size=1,max_damage=10,damage=0]`, `stick[max_damage=10,max_stack_size=1,damage=0] 5`, ok, 5, "1 1 1 1 1 1"},
			{`iron_sword[!max_damage,max_stack_size=4] 3`, `iron_sword[!max_damage,max_stack_size=4,!damage] 5`, ok, 5, "3 4 1"},
			{`snowball[max_stack_size=99] 98`, `snowball[max_stack_size=99] 9`, ok, 9, "99 8"},
			{``, `stone 2147483647`, large, 6400, ""},
		} {
			d.observe = nil
			_ = d.capture("clear @s")
			relData(t, d, "data get entity @s Inventory", "[]")
			if tc.seed != "" {
				d.command("item replace entity @s hotbar.0 with "+tc.seed, "commands.item.entity.set.success.single")
			}
			d.waitPlayerFrames("grantTime", 2)
			var got observation
			var revision int32
			d.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySpawnEntity:
					if s, ok := dfDecodeSpawn(p.Data); ok && s.typ == item {
						got.slots = append(got.slots, "toss")
					}
				case 0x75:
					if k, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil && k == 912 {
						got.slots = append(got.slots, "sound")
					}
				case server.IDPlayContainerSlot:
					r := protocol.NewPacketReader(p.Data)
					menu, e := r.VarInt()
					state, f := r.VarInt()
					if e != nil || f != nil || menu != 0 || state < 0 || state > 32767 || revision != 0 && state != (revision+1)&32767 {
						t.Fatalf("%s slot %x after %d", tc.give, p.Data, revision)
					}
					revision = state
					got.slots = append(got.slots, fmt.Sprintf("%x", p.Data))
				}
			}
			got.args = relReplies(t, d, "give @s "+tc.give, tc.key)[0]
			if tc.key == incompatible {
				if !reflect.DeepEqual(got.args, []any{"Item cannot be both damageable and stackable"}) {
					t.Fatalf("%s error %v", tc.give, got.args)
				}
			} else if len(got.args) < 2 || !reflect.DeepEqual(got.args[0], map[string]any{"": tc.total}) {
				t.Fatalf("%s reply %v want %d", tc.give, got.args, tc.total)
			}
			d.waitPlayerFrames("grantTime", 3)
			args := relReplies(t, d, "data get entity @s Inventory", "commands.data.entity.query")[0]
			if len(args) != 2 {
				t.Fatal(args)
			}
			got.inventory = args[1]
			var counts []string
			for _, m := range countField.FindAllStringSubmatch(mobKBComponentTextBB(got.inventory), -1) {
				counts = append(counts, m[1])
			}
			if !slices.Equal(counts, strings.Fields(tc.counts)) {
				t.Fatalf("%s counts %q want %q", tc.give, counts, tc.counts)
			}
			if reference != nil {
				want := reference[i]
				if !reflect.DeepEqual(got.args, want.args) {
					t.Errorf("%s feedback %v want %v", tc.give, got.args, want.args)
				}
				if !slices.Equal(got.slots, want.slots) {
					t.Errorf("%s slots %v want %v", tc.give, got.slots, want.slots)
				}
				if !reflect.DeepEqual(got.inventory, want.inventory) {
					t.Errorf("%s inventory %s want %s", tc.give, mobKBComponentTextBB(got.inventory), mobKBComponentTextBB(want.inventory))
				}
			}
			current = append(current, got)
		}
		if reference == nil {
			reference = current
		}
	})
}
