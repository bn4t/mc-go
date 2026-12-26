//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type patchCaseBB struct{ item, wire, saved string }
type patchErrorBB struct {
	item, keys string
	args       []any
}

// The wire keeps patch insertion order. Serialized component data can
// order the same keys differently. Verify both and the typed item hover.
func checkItemPatchCases(t *testing.T, valid []patchCaseBB, invalid []patchErrorBB) {
	t.Helper()
	var replies []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "patchClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		const change = "item replace entity @s weapon.mainhand with "
		const success = "commands.item.entity.set.success.single"
		const query = "data get entity @s SelectedItem"
		var slots []string
		var last int32
		d.extra = []int32{server.IDPlayContainerSlot}
		d.observe = func(p conformance.Packet) {
			if p.ID != server.IDPlayContainerSlot {
				return
			}
			r := protocol.NewPacketReader(p.Data)
			menu, a := r.VarInt()
			state, b := r.VarInt()
			slot, c := r.Short()
			if a != nil || b != nil || c != nil || menu != 0 || state < 0 || state > 32767 || last != 0 && state != (last+1)&32767 || slot != 36 {
				t.Fatalf("unexpected slot %x after %d", p.Data, last)
			}
			last = state
			slots = append(slots, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
		}
		var current []any
		for _, tc := range valid {
			slots = nil
			args := relReplies(t, d, change+tc.item, success)[0]
			if len(args) != 2 {
				t.Fatalf("%s reply %v", tc.item, args)
			}
			current = append(current, args[1])
			d.waitPlayerFrames(clock, 2)
			relData(t, d, query, tc.saved)
			relReplies(t, d, change+"air", success)
			d.waitPlayerFrames(clock, 2)
			if !slices.Equal(slots, []string{tc.wire, "00"}) {
				t.Fatalf("%s slots %q want %s and clear", tc.item, slots, tc.wire)
			}
		}
		if replies == nil {
			replies = current
		} else {
			for i, v := range current {
				if !reflect.DeepEqual(v, replies[i]) {
					t.Errorf("item %d hover %v want %v", i, v, replies[i])
				}
			}
		}
		relReplies(t, d, change+"stone", success)
		d.waitPlayerFrames(clock, 2)
		slots = nil
		for _, tc := range invalid {
			if got := relReplies(t, d, change+tc.item, strings.Split(tc.keys, ",")...)[0]; !reflect.DeepEqual(got, tc.args) {
				t.Errorf("%s got %#v want %#v", tc.item, got, tc.args)
			}
			relData(t, d, query, `{count: 1, id: "minecraft:stone"}`)
		}
		d.waitPlayerFrames(clock, 3)
		if len(slots) != 0 {
			t.Fatalf("rejected commands changed inventory %v", slots)
		}
	})
}

func checkWeaponCosts(t *testing.T, cases []patchCaseBB) {
	t.Helper()
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		readyStandAttack(t, d)
		d.command("gamemode survival", "commands.gamemode.success.self")
		for _, objective := range []string{"sword minecraft.used:minecraft.iron_sword", "rod minecraft.used:minecraft.stick", "broken minecraft.broken:minecraft.iron_sword", "splinter minecraft.broken:minecraft.stick"} {
			d.command("scoreboard objectives add "+objective, "commands.scoreboard.objectives.add.success")
		}
		d.advance(12)
		var swords, sticks, broken, splinter int64
		for i, tc := range cases {
			quantity := 1
			if _, suffix, ok := strings.Cut(tc.item, "] "); ok {
				var err error
				quantity, err = strconv.Atoi(suffix)
				if err != nil {
					t.Fatal(err)
				}
			}
			var revision int32
			d.observe = func(p conformance.Packet) {
				if p.ID != server.IDPlayContainerSlot {
					return
				}
				r := protocol.NewPacketReader(p.Data)
				m, a := r.VarInt()
				v, b := r.VarInt()
				s, c := r.Short()
				count, h := r.VarInt()
				id, k := r.VarInt()
				item, _ := world.ItemName(id)
				if a != nil || b != nil || c != nil || h != nil || k != nil || m != 0 || s != 36 || revision != 0 || v <= 0 || int(count) != quantity || !(tc.item == item || strings.HasPrefix(tc.item, item+"[")) {
					t.Fatalf("%s bad install %x", tc.item, p.Data)
				}
				revision = v
			}
			d.command("item replace entity @s weapon.mainhand with "+tc.item, "commands.item.entity.set.success.single")
			d.waitPlayerFrames("hitClock", 12)
			if revision == 0 {
				t.Fatalf("%s missing install", tc.item)
			}
			a := spawnStandTarget(t, d, i, "")
			want := "wobble strong"
			if strings.HasPrefix(tc.item, "iron_sword") {
				want = "wobble sweep " + standStraightSweep
				if !strings.Contains(tc.item, "!weapon") {
					swords++
				}
			} else {
				sticks++
			}
			if tc.saved == "" {
				if strings.HasPrefix(tc.item, "iron_sword") {
					broken++
				} else {
					splinter++
				}
				want += fmt.Sprintf(" event%d.47", d.peer.EntityID)
			}
			if tc.wire != "" {
				want += fmt.Sprintf(" slot.00%02x0024%s", revision+1, tc.wire)
			}
			a.attack(d, want)
			d.observe = nil
			if tc.saved == "" {
				relReplies(t, d, "data get entity @s SelectedItem", "arguments.nbtpath.nothing_found")
			} else {
				relData(t, d, "data get entity @s SelectedItem", tc.saved)
			}
			for _, counter := range []struct {
				key   string
				value int64
			}{{"sword", swords}, {"rod", sticks}, {"broken", broken}, {"splinter", splinter}} {
				if counter.value == 0 {
					relReplies(t, d, "scoreboard players get @s "+counter.key, "commands.scoreboard.players.get.null")
				} else if got := d.playerScore(counter.key); got != counter.value {
					t.Fatalf("%s %s got %d want %d", tc.item, counter.key, got, counter.value)
				}
			}
			d.command("kill @e[tag=Target,limit=1]", "commands.kill.success.single")
		}
	})
}
