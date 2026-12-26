//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/internal/protocol"
	"slices"
	"testing"

	"mc-go/internal/server"
)

func TestLivingWaypointParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const calf = "LocatorCalf"
		const target = "@e[type=cow,tag=wp,limit=1]"
		const tx = "attribute " + target + " minecraft:waypoint_transmit_range "
		const base = tx + "base set "
		const merge = "data merge entity " + target + " "
		const edit = "waypoint modify " + target + " "
		const tp = "tp " + target + " "
		uuid := giveUUIDArray(server.OfflineUUID(calf))
		const tail = `,Tags:["wp"],NoAI:1b,Silent:1b,PersistenceRequired:1b`
		const info = `,locator_bar_icon:{style:"test:cow",color:15877026}`
		const attr = `,attributes:[{id:"minecraft:waypoint_transmit_range",base:80d}]`
		summon := "summon minecraft:cow 6.5 -60 8.5 {UUID:" + uuid + tail + info
		observe := w.observe
		w.observe = nil
		w.waitForEntityTicks([2]int32{0, 0})
		w.observe = observe
		w.command("attribute @s minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		w.command("attribute WayBuddy minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		w.flush()

		// Keep each command and each world step in a separate window. This
		// distinguishes immediate movement from a deferred range replacement.
		const tick = "commands.tick.step.success"
		const change = "commands.attribute.base_value.set.success"
		const edited = "commands.data.entity.modified"
		const color = "commands.waypoint.modify.color"
		const style = "commands.waypoint.modify.style"
		const moved = "commands.teleport.success.location.single"
		const rule = "commands.gamerule.set"
		const summoned = "commands.summon.success"
		check := func(cmd string, issuer, guest []string) {
			t.Helper()
			w.events = [2][]string{}
			switch cmd {
			case "+":
				w.advance(1)
			case "death":
				w.advance(20)
			default:
				w.command(cmd, "")
			}
			w.waitPlayerFrames("locTime", 2)
			w.flush()
			for i, want := range [][]string{issuer, guest} {
				got := w.events[i]
				if len(issuer) == 3 && issuer[2] == rule && len(got) >= 2 {
					// Different senders can be enumerated in either order. Both
					// updates must precede the command receipt.
					slices.Sort(got[:2])
					slices.Sort(want[:2])
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%q viewer %d got %v, want %v", cmd, i, got, want)
				}
			}
		}
		action := func(cmd, key string, events ...string) {
			t.Helper()
			check(cmd, append(slices.Clone(events), key), events)
		}
		step := func(markers ...string) {
			t.Helper()
			check("+", append([]string{tick}, markers...), markers)
		}
		icon := func(style string, rgb int, x int32) string {
			var b protocol.Buffer
			b.VarInt(0)
			b.Bool(true)
			b.UUID(server.OfflineUUID(calf))
			b.String(style)
			b.Bool(rgb >= 0)
			if rgb >= 0 {
				b.Byte(byte(rgb >> 16))
				b.Byte(byte(rgb >> 8))
				b.Byte(byte(rgb))
			}
			b.VarInt(1)
			b.VarInt(x)
			b.VarInt(-60)
			b.VarInt(8)
			return fmt.Sprintf("%x", b.Bytes())
		}
		original := icon("test:cow", 15877026, 6)
		editedIcon := icon("test:edit", 37, 6)
		drop := rangeMarker(calf, 1, 0, -1)
		action(summon+attr+"}", summoned)
		step(original)
		step()
		step()
		action(base+"80", change)
		step()
		action(base+"81", change)
		step(original)
		action(base+"4", change)
		check("+", []string{tick, drop}, []string{original})
		action(base+"4.1", change)
		step(original)
		action(merge+`{locator_bar_icon:{style:"test:edit",color:37}}`, edited)
		step(editedIcon)
		action(merge+"{Silent:0b}", edited)
		step(editedIcon)
		for range 2 {
			action(edit+"color red", color, drop, icon("test:edit", 0xff5555, 6))
			step()
		}
		action(edit+"style reset", style, drop, rangeMarker(calf, 0, 6, 0xff5555))
		step()
		action(edit+"color reset", "commands.waypoint.modify.color.reset", drop, rangeMarker(calf, 0, 6, -1))
		step()
		check(tp+"7.5 -60 8.5", []string{drop, moved}, []string{rangeMarker(calf, 2, 7, -1)})
		step()
		check(tp+"8.5 -60 8.5", []string{moved}, []string{rangeMarker(calf, 2, 8, -1)})
		step()
		action(tp+"5.5 -60 8.5", moved, rangeMarker(calf, 0, 5, -1))
		step()
		action(tp+"5.7 -60 8.5", moved)
		step()
		action(base+"0", change)
		action(edit+"style set demo:stop", style, drop)
		step()
		stopped := icon("demo:stop", -1, 5)
		action(base+"5", change)
		step(stopped)
		action(tx+"modifier add boost 1 add_value", "commands.attribute.modifier.add.success")
		step(stopped)
		action(tx+"modifier remove boost", "commands.attribute.modifier.remove.success")
		step(stopped)
		check("gamerule minecraft:locator_bar false", []string{rangeMarker("WayBuddy", 1, 0, -1), drop, rule}, []string{rangeMarker(locatorBase, 1, 0, -1), drop})
		action(base+"50", change)
		step()
		check("gamerule minecraft:locator_bar true", []string{rangeMarker("WayBuddy", 0, 8, -1), stopped, rule}, []string{rangeMarker(locatorBase, 0, 2, -1), stopped})
		step()
		action("kill "+target, "commands.kill.success.single")
		step()
		check("death", []string{tick, drop}, []string{drop})
		step()
		// Reuse the UUID with no range. Nothing remains of the previous icon.
		action(summon+"}", summoned)
		step()
		step()
		action(base+"10", change)
		step(original)
		action(merge+"{Silent:0b}", edited)
		step(original)
	})
}
