package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLivingEquipmentParity(t *testing.T) {
	const (
		sword  = `mainhand:{id:"minecraft:iron_sword",count:1,components:{"minecraft:damage":6}}`
		gold   = `offhand:{id:"minecraft:gold_ingot",count:4}`
		helmet = `head:{id:"minecraft:iron_helmet",count:1}`
		hands  = sword + "," + gold
		rest   = gold + `,feet:{id:"minecraft:diamond_boots",count:1},legs:{id:"minecraft:leather_leggings",count:1},chest:{id:"minecraft:chainmail_chestplate",count:1},` + helmet + `,body:{id:"minecraft:stone",count:2},saddle:{id:"minecraft:saddle",count:1}`
		all    = sword + "," + rest
		rich   = `offhand:{id:"minecraft:gold_ingot",count:3,components:{"minecraft:repair_cost":4,"minecraft:custom_name":"Old"}}`
		// Vanilla 776 set_equipment bodies after the runtime entity ID.
		fullBody  = "8001bf07010003068104a80700008201e90700008301d80700008401df0700008501e207000086020100000701e1060000"
		namedGold = "0103a8070200060800034f6c641304"
		held      = "8001bf07010003060104a8070000"
	)
	rows := []struct {
		kind, initial, edit, after string
		pairing, delta             string
	}{
		{"piglin", all, `remove %s equipment.mainhand`, rest, fullBody, "0000"},
		{"piglin_brute", rich, `remove %s equipment`, "", namedGold, "0100"},
		{"hoglin", hands, `merge %s {equipment:{offhand:{}}}`, hands, held, ""},
		{"pig", all, `remove %s equipment`, "", fullBody, "80008100820083008400850086000700"},
		{"zombie", hands, `modify %s equipment set value {}`, "", held, "80000100"},
		{"pillager", rich, `modify %s equipment set value 1b`, "", namedGold, "0100"},
		{"sheep", hands, `modify %s equipment.offhand set value {}`, sword, held, "0100"},
		{"cow", hands, `modify %s equipment.offhand set value {id:"minecraft:not_there"}`, sword, held, "0100"},
		{"villager", hands, `merge %s {equipment:{mainhand:{id:"minecraft:stone",count:13}}}`, `mainhand:{id:"minecraft:stone",count:13,components:{"minecraft:damage":6}},` + gold, held, "000d0101000306"},
		{"wolf", all, `modify %s equipment set value {` + helmet + `}`, helmet, fullBody, "8000810082008300840086000700"},
		{"armor_stand", all, `modify %s equipment set value {` + rich + `}`, rich, fullBody, "80008103a8070200060800034f6c641304820083008400850086000700"},
		{"skeleton", hands, `modify %s equipment set value {` + all + `}`, all, held, "8201e90700008301d80700008401df0700008501e207000086020100000701e1060000"},
		{"piglin", `mainhand:{id:"minecraft:stone",count:0},head:{id:"minecraft:gold_ingot",count:127}`, `modify %s equipment set value {mainhand:{id:"minecraft:stone",count:63}}`, `mainhand:{id:"minecraft:stone",count:63}`, "80010100000501a8070000", "803f0100000500"},
		{"piglin", `offhand:{id:"minecraft:stone",count:99}`, `modify %s equipment set value {offhand:{id:"minecraft:stone",count:100}}`, `offhand:{id:"minecraft:stone",count:1}`, "0163010000", "0101010000"},
		{"piglin", rich, `remove %s equipment.offhand`, "", namedGold, "0100"},
		{"piglin", hands, `modify %s equipment.offhand.count set value 0`, sword + `,offhand:{id:"minecraft:gold_ingot",count:1}`, held, "0101a8070000"},
	}
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Keeper")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Keeper")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{-1, 1}, [2]int32{0, 1})
			position := func(i int) (float64, float64) { return float64(-12+i%4*8) + .5, float64(6+i/4*7) + .5 }
			sel := func(i int) string { return fmt.Sprintf("@e[tag=gear%d,limit=1]", i) }
			ids := map[int32]int{}
			var packets []string
			c.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySpawnEntity:
					add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok {
						t.Fatal("bad spawn")
					}
					for i, r := range rows {
						x, z := position(i)
						if add.x == x && add.z == z && add.y == -50 {
							typ, known := server.EntityTypeID(r.kind)
							if !known || add.typ != typ {
								t.Fatalf("case %d expected %s, got type %d", i, r.kind, add.typ)
							}
							ids[add.eid] = i
						}
					}
				case server.IDPlaySetEquipment:
					r := protocol.NewPacketReader(p.Data)
					id, err := r.VarInt()
					i, ok := ids[id]
					if err != nil || !ok {
						t.Fatalf("unpaired equipment %x", p.Data)
					}
					packets = append(packets, fmt.Sprintf("%d %x", i, p.Data[len(p.Data)-r.Remaining():]))
				}
			}
			checkPackets := func(phase string) {
				t.Helper()
				var want []string
				for i, r := range rows {
					var payload string
					switch phase {
					case "pairing", "first step":
						payload = r.pairing
					case "second step":
						payload = r.delta
					}
					if payload != "" {
						want = append(want, fmt.Sprintf("%d %s", i, payload))
					}
				}
				if !slices.Equal(packets, want) {
					t.Fatalf("%s equipment got %v want %v", phase, packets, want)
				}
				packets = nil
			}
			checkState := func(edited bool) {
				t.Helper()
				for i, r := range rows {
					args := c.command("data get entity "+sel(i), "commands.data.entity.query")
					if len(args) != 2 {
						t.Fatalf("missing data for case %d", i)
					}
					reader := snbtReader{s: mobKBComponentTextBB(args[1])}
					m, _ := reader.value().(map[string]any)
					if reader.truncated || m == nil {
						t.Fatalf("bad data for case %d", i)
					}
					expected := r.initial
					if edited {
						expected = r.after
					} else if i == 12 {
						expected = `mainhand:{id:"minecraft:stone",count:1},head:{id:"minecraft:gold_ingot",count:1}`
					}
					var want any
					if expected != "" {
						r := snbtReader{s: "{" + expected + "}"}
						want = r.value()
					}
					if !reflect.DeepEqual(m["equipment"], want) {
						t.Fatalf("case %d %s after edit %v got %v want %v", i, r.kind, edited, m["equipment"], want)
					}
					var chances any
					if r.kind != "armor_stand" {
						chances = map[string]any{"offhand": float64(2)}
					}
					if !reflect.DeepEqual(m["drop_chances"], chances) {
						t.Fatalf("case %d %s drop chances %v, want %v", i, r.kind, m["drop_chances"], chances)
					}
				}
			}
			for i, r := range rows {
				x, z := position(i)
				c.command(fmt.Sprintf("summon %s %.1f -50 %.1f {Tags:[\"gear%d\"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,equipment:{%s},drop_chances:{offhand:2f}}", r.kind, x, z, i, r.initial), "commands.summon.success")
			}
			checkState(false)
			if len(ids) != len(rows) {
				t.Fatalf("paired %d of %d", len(ids), len(rows))
			}
			checkPackets("pairing")
			c.advance(1)
			checkPackets("first step")
			for i, r := range rows {
				c.command(fmt.Sprintf("data "+r.edit, "entity "+sel(i)), "")
			}
			checkState(true)
			checkPackets("edits while frozen")
			c.advance(1)
			checkState(true)
			checkPackets("second step")
			c.advance(1)
			checkPackets("third step")
		})
	}
}
