//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestHopperPowerCycleParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "GateKeeper", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		pos := [3]int32{7, 168, 8}
		out := [3]int32{8, 168, 8}
		set := func(p [3]int32, what string) {
			movingBorderReply(t, m.command(fmt.Sprintf("setblock %d %d %d %s", p[0], p[1], p[2], what)), "commands.setblock.success")
		}
		check := func(label string) {
			enabled := m.witness("if block 7 168 8 hopper[facing=east,enabled=true]")
			if !enabled && !m.witness("if block 7 168 8 hopper[facing=east,enabled=false]") {
				t.Fatalf("%s lost hopper", label)
			}
			h, b := editorBlockTag(m, pos, nil), editorBlockTag(m, out, nil)
			row := fmt.Sprintf("%s %t %v %v | %v", label, enabled, h["TransferCooldown"], h["Items"], b["Items"])
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		step := func(n int64) { stepColdAllayHeld(t, m.movingBorderDriver, n, func(conformance.Packet) {}) }
		set(out, "barrel")
		mk := func(enabled bool) string {
			return fmt.Sprintf("hopper[facing=east,enabled=%t]{TransferCooldown:2,Items:[{Slot:0b,id:'minecraft:sand',count:4}]}", enabled)
		}
		set(pos, mk(false))
		check("placed-off")
		set([3]int32{6, 168, 8}, "stone")
		check("stone")
		set([3]int32{6, 168, 8}, "air")
		for i, p := range [][3]int32{{6, 168, 8}, {7, 169, 8}, {7, 167, 8}, {7, 168, 9}, {7, 168, 7}, {7, 169, 9}} {
			set(p, "redstone_block")
			check(fmt.Sprintf("on%d", i))
			set(p, "air")
			check(fmt.Sprintf("off%d", i))
		}
		power := [3]int32{7, 168, 9}
		second := [3]int32{7, 169, 8}
		set(pos, "air")
		set(power, "redstone_block")
		set(pos, mk(true))
		check("placed-on")
		step(3)
		check("held")
		set(second, "redstone_block")
		set(power, "air")
		check("two")
		set(second, "air")
		check("free")
		step(1)
		check("sent")
		set(power, "redstone_block")
		step(8)
		check("paused")
		set(power, "air")
		step(1)
		check("resume")
		set(pos, "hopper[enabled=false,facing=east]")
		check("same")
		set(second, "stone")
		check("neighbor")
		set(second, "air")
		set(power, "redstone_block")
		set(pos, "hopper[enabled=true,facing=east]")
		check("override")
		set(second, "stone")
		check("updated")
		checkHiveRows(t, "hopper power", rows, "06464fa219918bb3c85f4713de4f6ba50002e19f77a3a341f44f105aa2766bbb")
		reference = rows
	})
}
