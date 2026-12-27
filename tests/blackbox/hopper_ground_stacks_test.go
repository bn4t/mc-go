//go:build blackbox

package blackbox

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestHopperGroundStacksParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "GroundStack", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		enableInventoryClock(m)
		type setup struct {
			name                 string
			first, other         int
			cover, items         string
			inside, locked, push bool
		}
		const rest = "8:sand 64:dirt 64:clay 64:glass"
		cases := []setup{
			{name: "whole", items: "7:stone"},
			{name: "fit", first: 57, items: "7:stone"},
			{name: "spill", first: 60, items: "7:stone"},
			{name: "gap", other: 60, items: "7:stone"},
			{name: "exact", first: 57, other: -1, items: "7:stone"},
			{name: "partial", first: 61, other: -1, items: "7:stone"},
			{name: "rejected", first: 64, other: -1, items: "7:stone"},
			{name: "early", first: 61, other: -1, inside: true, items: "7:stone"},
			{name: "two", items: "7:stone 14:dirt"},
			{name: "partialThen", first: 63, other: -1, items: "7:stone 1:sand"},
			{name: "failedThen", first: 63, other: -1, items: "3:dirt 1:stone"},
			{name: "double", items: "1:sand 3:clay", inside: true},
			{name: "stoneFirst", items: "7:stone 1:sand", inside: true},
			{name: "power", items: "7:stone", locked: true},
			{name: "disabled", items: "7:stone", locked: true, inside: true},
			{name: "fromChest", items: "7:stone", cover: "chest{Items:[{Slot:0b,id:'sand',count:3}]}", inside: true},
			{name: "push", first: 2, push: true, items: "7:stone"},
			{name: "pushEarly", first: 2, push: true, items: "7:stone", inside: true},
			{name: "full", first: 64, other: -2, items: "7:stone"},
			{name: "earlyFull", first: 64, other: -2, items: "7:stone", inside: true},
			{name: "lastSpace", first: 63, other: -2, items: "7:stone"},
			{name: "otherSlots", first: 63, other: -2, items: "7:stone 1:sand"},
			{name: "fullPush", first: 64, other: -2, push: true, items: "7:stone"},
			{name: "otherEgg", items: "8:egg 12:egg"},
			{name: "egg", items: "14:egg"},
			{name: "tag", first: 2, items: "7:stone,components:{'minecraft:custom_data':{receipt:5}}"},
		}
		pos := func(i int) [3]int32 { return [3]int32{int32(2 + (i%4)*3), int32(169 + (i/16)*5), int32(2 + (i/4%4)*3)} }
		loc := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=Pile%d]", i) }
		typ, _ := server.EntityTypeID("item")
		ids := make(map[int]int32)
		parse := func(entry string) (string, int) {
			count, name, ok := strings.Cut(entry, ":")
			n, err := strconv.Atoi(count)
			if !ok || err != nil {
				t.Fatal(entry)
			}
			return name, n
		}
		for i, tc := range cases {
			p := pos(i)
			var slots []string
			if tc.first > 0 {
				slots = append(slots, fmt.Sprintf("{Slot:0b,id:'stone',count:%d}", tc.first))
			}
			if tc.other > 0 {
				slots = append(slots, fmt.Sprintf("{Slot:1b,id:'stone',count:%d}", tc.other))
			}
			if tc.other < 0 {
				for slot, en := range strings.Fields(rest) {
					name, count := parse(en)
					if tc.other == -2 {
						count = 64
					}
					slots = append(slots, fmt.Sprintf("{Slot:%db,id:'%s',count:%d}", slot+1, name, count))
				}
			}
			if tc.locked {
				q := p
				q[0]--
				movingBorderReply(t, m.command("setblock "+loc(q)+"redstone_block"), "commands.setblock.success")
			}
			movingBorderReply(t, m.command("setblock "+loc(p)+"hopper[facing=east]{TransferCooldown:0,Items:["+strings.Join(slots, ",")+"]}"), "commands.setblock.success")
			if tc.cover != "" {
				q := p
				q[1]++
				movingBorderReply(t, m.command("setblock "+loc(q)+tc.cover), "commands.setblock.success")
			}
			if tc.push {
				q := p
				q[0]++
				movingBorderReply(t, m.command("setblock "+loc(q)+"barrel"), "commands.setblock.success")
			}
			if !m.witness(fmt.Sprintf("if block %shopper[facing=east,enabled=%t]", loc(p), !tc.locked)) {
				t.Fatalf("bad hopper %d", i)
			}
			for k, en := range strings.Fields(tc.items) {
				idx := i*3 + k
				name, count := parse(en)
				y := 1.3
				if tc.inside {
					y = .71
				}
				cmd := fmt.Sprintf("summon item %.6f %.6f %.6f {Tags:['Pile%d'],NoGravity:1b,PickupDelay:32767s,Motion:[0d,0d,0d],Item:{count:%d,id:'minecraft:%s'}}", float64(p[0])+.5, float64(p[1])+y, float64(p[2])+.5, idx, count, name)
				if item, comp, ok := strings.Cut(name, ","); ok {
					cmd = strings.Replace(cmd, name+"'", ""+item+"',"+comp, 1)
				}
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
		}
		frames, watch := hopperTransferWatch(m)
		for j, n := range []int64{0, 1, 1, 6, 1} {
			if n != 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, watch)
				waitInventoryFrames(m, watch)
			}
			for i, tc := range cases {
				h := editorBlockTag(m, pos(i), nil)
				var info []string
				for k := range strings.Fields(tc.items) {
					idx := i*3 + k
					item := "gone"
					if m.witness("if entity " + sel(idx)) {
						v := m.query(ids[idx], nil)
						item = fmt.Sprintf("%v %v %v %v", v["Item"], v["Age"], v["PickupDelay"], v["Pos"])
					}
					info = append(info, fmt.Sprintf("%s %v", item, frames[ids[idx]]))
				}
				if tc.push || tc.cover != "" {
					q := pos(i)
					if tc.push {
						q[0]++
					} else {
						q[1]++
					}
					info = append(info, fmt.Sprint(editorBlockTag(m, q, nil)["Items"]))
				}
				row := fmt.Sprintf("%s.%d %v %v | %v", tc.name, j, h["TransferCooldown"], h["Items"], info)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
			clear(frames)
		}
		checkHiveRows(t, "hopper ground transfers", rows, "335df3817958aabff3b78a763c507ea829d1812963b02ff54310a7541373eed3")
		reference = rows
	})
}
