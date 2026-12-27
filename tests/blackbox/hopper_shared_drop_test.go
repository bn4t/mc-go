//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestHopperSharedDropParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "SharedDrop", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		enableInventoryClock(m)

		type setup struct {
			name        string
			x           float64
			left, right int
			reverse     bool
			delay       int
		}
		cases := []setup{
			{"west", 1, 0, 0, false, 0}, {"east", 1, 0, 0, true, 0},
			{"left", .875, 0, 0, true, 0}, {"right", 1.125, 0, 0, false, 0},
			{"leftOverlap", .875001, 0, 0, true, 0}, {"rightOverlap", 1.124999, 0, 0, false, 0},
			{"westPartial", 1, 63, 0, false, 0}, {"eastPartial", 1, 0, 61, true, 0},
			{"bothPartial", 1, 63, 62, false, 0}, {"exact", 1, 61, 60, false, 0},
			{"bothFull", 1, 64, 64, true, 0}, {"oneFull", 1, 64, 0, false, 0},
			{"westDelay", 1, 0, 0, false, 2}, {"justReady", 1, 0, 0, false, 1},
		}
		pos := func(i int) [3]int32 { return [3]int32{int32(2 + (i%4)*4), 169, int32(2 + (i/4)*3)} }
		loc := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=Shared%d]", i) }
		typ, _ := server.EntityTypeID("item")
		ids := make(map[int]int32)
		for i, tc := range cases {
			p := pos(i)
			for _, k := range []int32{0, 1} {
				if tc.reverse {
					k = 1 - k
				}
				q := p
				q[0] += k
				count, cd := tc.left, tc.delay
				if k == 1 {
					count, cd = tc.right, 0
				}
				var slots []string
				if count > 0 {
					slots = append(slots, fmt.Sprintf("{Slot:0b,id:'stone',count:%d}", count))
					for j := 1; j < 5; j++ {
						slots = append(slots, fmt.Sprintf("{Slot:%db,id:'sand',count:64}", j))
					}
				}
				movingBorderReply(t, m.command(fmt.Sprintf("setblock %shopper[facing=down]{TransferCooldown:%d,Items:[%s]}", loc(q), cd, strings.Join(slots, ","))), "commands.setblock.success")
				if !m.witness("if block " + loc(q) + "hopper[facing=down,enabled=true]") {
					t.Fatalf("%s missing hopper %d", tc.name, k)
				}
			}
			cmd := fmt.Sprintf("summon item %.6f 170.3 %.1f {Tags:['Shared%d'],NoGravity:1b,PickupDelay:32767s,Motion:[0d,0d,0d],Item:{count:7,id:'stone'}}", float64(p[0])+tc.x, float64(p[2])+.5, i)
			idx := i
			if err := m.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			waitNoteUsePacket(t, m.ctx, m.client, "ground stack", func(packet conformance.Packet) bool {
				if packet.ID != server.IDPlaySpawnEntity {
					return false
				}
				a, ok := fwDecodeSpawn(fwPkt{id: packet.ID, data: packet.Data})
				if !ok || a.typ != typ {
					return false
				}
				ids[idx] = a.eid
				return true
			})
			if !m.witness("if entity " + sel(idx)) {
				t.Fatalf("lost %s on admission", tc.name)
			}
		}
		frames, watch := hopperTransferWatch(m)
		for j, n := range []int64{0, 1, 1, 6, 1} {
			if n != 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, watch)
				waitInventoryFrames(m, watch)
			}
			for i, tc := range cases {

				p := pos(i)
				q := p
				q[0]++
				a, b := editorBlockTag(m, p, nil), editorBlockTag(m, q, nil)
				item := "gone"
				if m.witness("if entity " + sel(i)) {
					v := m.query(ids[i], nil)
					item = fmt.Sprintf("%v %v", v["Item"], v["Age"])
				}
				row := fmt.Sprintf("%s.%d %v %v | %v %v | %s %v", tc.name, j, a["TransferCooldown"], a["Items"], b["TransferCooldown"], b["Items"], item, frames[ids[i]])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
			clear(frames)
		}
		checkHiveRows(t, "items shared between hoppers", rows, "6a4e07dc71e0758c061e9e079e7ae20a5da5fcd79d77a3f78828e7400cb0b2bd")
		reference = rows
	})
}
