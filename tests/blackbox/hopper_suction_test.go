//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHopperSuctionParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "GroundStack", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		enableInventoryClock(m)
		type setup struct {
			name    string
			x, y, z float64
			cover   string
			cool    int
		}
		cases := []setup{
			{"center", 0.5, 1.5, 0.5, "", 0},
			{"inside", 0.5, 0.7, 0.5, "", 0},
			{"lip", 0.5, 1, 0.5, "", 0},
			{"underLip", 0.5, 0.999999, 0.5, "", 0},
			{"top", 0.5, 2, 0.5, "", 0},
			{"underTop", 0.5, 1.999999, 0.5, "", 0},
			{"touch", 1.125, 1.1, 0.5, "", 0},
			{"clip", 1.124999, 1.1, 0.5, "", 0},
			{"off", 1.125001, 1.1, 0.5, "", 0},
			{"touchZ", 0.5, 1.5, -0.125, "", 0},
			{"clipZ", 0.5, 1.5, -0.124999, "", 0},
			{"corner", 1.1249, 1.5, 1.1249, "", 0},
			{"slab", 0.5, 1.6, 0.5, "stone_slab", 0},
			{"box", 0.5, 1.97, 0.5, "chest", 0},
			{"soil", 0.5, 1.97, 0.5, "farmland", 0},
			{"soul", 0.5, 1.95, 0.5, "soul_sand", 0},
			{"mud", 0.5, 1.95, 0.5, "mud", 0},
			{"water", 0.5, 1.4, 0.5, "water", 0},
			{"torch", 0.5, 1.4, 0.5, "torch", 0},
			{"snow", 0.5, 1.95, 0.5, "snow[layers=7]", 0},
			{"insideBox", 0.5, 0.71, 0.5, "chest", 0},
			{"insideStone", 0.5, 0.71, 0.5, "stone", 0},
			{"coolOne", 0.5, 0.71, 0.5, "", 1},
			{"coolTwo", 0.5, 1.2, 0.5, "", 2},
			{"coolFresh", 0.5, 0.71, 0.5, "", -1},
			{"edgeContact", -0.125, 1.125, 0.5, "", 0},
			{"aboveStone", 0.5, 0.7, 0.5, "stone", 1},
			{"aboveGlass", 0.5, 0.7, 0.5, "glass", 1},
			{"aboveChest", 0.5, 0.7, 0.5, "chest", 1},
			{"aboveHive", 0.5, 0.7, 0.5, "beehive", 1},
			{"aboveNest", 0.5, 0.7, 0.5, "bee_nest", 1},
			{"aboveDoubleSlab", 0.5, 0.7, 0.5, "oak_slab[type=double]", 1},
			{"aboveBarrel", 0.5, 0.7, 0.5, "barrel", 1},
			{"aboveSlab", 0.5, 0.7, 0.5, "oak_slab", 1},
		}
		pos := func(i int) [3]int32 { return [3]int32{int32(2 + (i%4)*3), int32(169 + (i/16)*5), int32(2 + (i/4%4)*3)} }
		loc := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=Pile%d]", i) }
		typ, _ := server.EntityTypeID("item")
		ids := make([]int32, len(cases))
		for i, tc := range cases {
			p := pos(i)
			movingBorderReply(t, m.command("setblock "+loc(p)+fmt.Sprintf("hopper[facing=east]{TransferCooldown:%d}", tc.cool)), "commands.setblock.success")
			if tc.cover != "" {
				q := p
				q[1]++
				movingBorderReply(t, m.command("setblock "+loc(q)+tc.cover), "commands.setblock.success")
			}
			if tc.cover != "" {
				q := p
				q[1]++
				if !m.witness("if block " + loc(q) + tc.cover) {
					t.Fatalf("%s missing cover", tc.name)
				}
			}
			if !m.witness("if block " + loc(p) + "hopper[facing=east,enabled=true]") {
				t.Fatalf("bad hopper %d", i)
			}
			cmd := fmt.Sprintf("summon item %.9f %.9f %.9f {Tags:['Pile%d'],NoGravity:1b,PickupDelay:32767s,Motion:[0d,0d,0d],Item:{id:'minecraft:stone',count:7}}", float64(p[0])+tc.x, float64(p[1])+tc.y, float64(p[2])+tc.z, i)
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
				ids[i] = a.eid
				return true
			})
			if !m.witness("if entity " + sel(i)) {
				t.Fatalf("lost %s on admission", tc.name)
			}
		}
		frames, watch := hopperTransferWatch(m)
		for j, n := range []int64{0, 1, 1} {
			if n != 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, watch)
				waitInventoryFrames(m, watch)
			}
			for i, tc := range cases {
				h := editorBlockTag(m, pos(i), nil)
				item := "gone"
				if m.witness("if entity " + sel(i)) {
					v := m.query(ids[i], nil)
					item = fmt.Sprintf("%v %v %v %v", v["Item"], v["Age"], v["PickupDelay"], v["Pos"])
				}
				row := fmt.Sprintf("%s.%d %v %v | %s %v", tc.name, j, h["TransferCooldown"], h["Items"], item, frames[ids[i]])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
			clear(frames)
		}
		checkHiveRows(t, "hopper loose stack geometry", rows, "ef0fadd123e171aa4ea7d136e424a494f44b21a0731199b7d41f320474a900f5")
		reference = rows
	})
}

func hopperTransferWatch(m *entityReachProbe) (map[int32][]string, func(conformance.Packet)) {
	t := m.t
	// Finish initial entity pairings before observing transfer metadata.
	waitInventoryFrames(m, func(conformance.Packet) {})
	frames := make(map[int32][]string)
	watch := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayRemoveEntity:
			for _, id := range menuRemovedIDs(t, usePkt{data: p.Data}) {
				frames[id] = append(frames[id], "removed")
			}
		case server.IDPlayEntityMetadata:
			r := protocol.NewPacketReader(p.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			frames[id] = append(frames[id], fmt.Sprintf("metadata-%x", p.Data[len(p.Data)-r.Remaining():]))
		}
	}
	return frames, watch
}
