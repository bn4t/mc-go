//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func gridBookDrops(m *entityReachProbe) string {
	var counts []string
	for _, selector := range []string{"@e[type=item]", "@e[type=item,nbt={Item:{id:'minecraft:oak_planks',count:4}}]", "@e[type=item,nbt={Item:{id:'minecraft:oak_planks',count:16}}]", "@e[type=item,nbt={Item:{id:'minecraft:oak_planks',count:3}}]"} {
		found := false
		for _, p := range m.command("execute if entity " + selector) {
			if p.ID != server.IDPlaySystemChatCB {
				continue
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				continue
			}
			if key == "commands.execute.conditional.fail" || key == "commands.execute.conditional.pass_count" {
				counts = append(counts, fmt.Sprintf("%s%v", key, args))
				found = true
			}
		}
		if !found {
			m.t.Fatalf("missing item entity receipt %s", selector)
		}
	}
	return fmt.Sprint(counts)
}

func TestPlayerBookReturnsParity(t *testing.T) {
	runGridRoom(t, "TrayRoom", false, "467b41d6e2721fc0ba8c6f60db14865847dd417efe0b675ded7f39ac35caf704")
}

func TestTableBookReturnsParity(t *testing.T) {
	runGridRoom(t, "DeskRoom", true, "f1fd0152fc7bfa668d395c94624943ef0d98496d82508159fd2e3f35c18871be")
}

// Grant exactly enough planks to fill four grid cells. Fill the space
// those planks vacated and vary how much room remains when switching
// recipes. Check the close as well as the recipe request.
func runGridRoom(t *testing.T, actor string, table bool, digest string) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		var rows []string
		prepareBookMenu(m)
		enableInventoryClock(m)
		makeTable := grantBookDisplay(m, "crafting_table")
		oak := grantBookDisplay(m, "oak_planks")
		if table {
			movingBorderReply(m.t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
		}
		for i, mode := range []string{"free", "blocked", "partial", "second", "third", "fourth", "offhand", "offpart", "creative", "switch"} {
			m.command("gamemode survival @s")
			m.command("kill @e[type=item]")
			m.command("clear @s")
			m.command("give @s cobblestone 2304")
			m.command("kill @e[type=item]")
			movingBorderReply(m.t, m.command("item replace entity @s hotbar.1 with oak_planks 16"), "commands.item.entity.set.success.single")
			if mode == "offhand" || mode == "offpart" {
				count := 1
				if mode == "offpart" {
					count = 63
				}
				m.command(fmt.Sprintf("item replace entity @s weapon.offhand with oak_planks %d", count))
			}
			c := &bookMenuCapture{m: m}
			if table {
				c = openBookMenu(m, 1600+int32(i))
			}
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			// Use spawn order in place of the server's transient entity IDs.
			capture := newMenuDropProbe()
			order := map[int32]int{}
			observe := func(p conformance.Packet) {
				c.observe(p)
				if p.ID != server.IDPlaySpawnEntity && p.ID != server.IDPlayEntityMetadata {
					return
				}
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					m.t.Fatal(err)
				}
				before := capture.stacks[id]
				capture.fold([]usePkt{{p.ID, p.Data}})
				if p.ID == server.IDPlaySpawnEntity && capture.spawned[id] {
					order[id] = len(order) + 1
					c.seen = append(c.seen, fmt.Sprintf("drop%d", order[id]))
				}
				if before != capture.stacks[id] {
					c.seen = append(c.seen, fmt.Sprintf("item%d=%s", order[id], capture.stacks[id]))
				}
			}
			place := func(display int32, all bool) {
				var q protocol.Buffer
				q.VarInt(c.window)
				q.VarInt(display)
				q.Bool(all)
				sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, q.Bytes())
				noteUseFence(m.t, m.ctx, m.client, "room", observe)
			}
			snapshot := func(label string) {
				waitInventoryFrames(m, observe)
				inv := m.query(m.client.EntityID, observe)["Inventory"]
				var stats []statEntry
				for _, stat := range giveAwardStats(m.t, m.client, label, observe) {
					drop, _ := server.CustomStatID("drop")
					if stat.cat == 1 || stat.cat == 5 || stat.cat == 8 && stat.id == drop {
						stats = append(stats, stat)
					}
				}
				drops := gridBookDrops(m)
				row := fmt.Sprintf("%s.%s %v drops=%s counts=%v | %v", mode, label, inv, drops, stats, c.seen)
				if reference != nil && reference[len(rows)] != row {
					m.t.Fatalf("%s %s\nvanilla %s\nmc-go %s", mode, label, reference[len(rows)], row)
				}
				rows = append(rows, row)
				c.seen = nil
			}
			place(makeTable, true)
			snapshot("place")
			if mode != "free" {
				item := "cobblestone 64"
				switch mode {
				case "partial", "switch":
					item = "oak_planks 63"
				case "second":
					item = "oak_planks 59"
				case "third":
					item = "oak_planks 55"
				case "fourth":
					item = "oak_planks 51"
				}
				movingBorderReply(m.t, m.command("item replace entity @s hotbar.1 with "+item), "commands.item.entity.set.success.single")
			}
			if mode == "creative" {
				m.command("gamemode creative @s")
			}
			if mode == "switch" {
				movingBorderReply(m.t, m.command("item replace entity @s hotbar.2 with oak_log 3"), "commands.item.entity.set.success.single")
			}
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			place(oak, false)
			if mode == "switch" {
				snapshot("change")
			} else {
				snapshot("miss")
			}
			var body protocol.Buffer
			body.VarInt(c.window)
			sendChatWirePacket(m.t, m.client, server.IDPlayCloseContainerSB, body.Bytes())
			snapshot("close")
		}
		checkHiveRows(m.t, actor, rows, digest)
		if reference == nil {
			reference = rows
		}
	})
}
