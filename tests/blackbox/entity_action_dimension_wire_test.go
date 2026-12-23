//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Reuse the same target IDs and exact coordinates across a dimension
// transfer. The second player keeps the original column and targets live.
func TestEntityActionDimensionWireParity(t *testing.T) {
	const actor, keeper = "RangeActor", "RangeKeeper"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor, keeper)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, actor)
			watcher := compactSaveOpen(t, ctx, host.addr, 776, keeper)
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			w := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: watcher}}
			movingBorderReply(t, m.command("fill 0 119 0 4 119 10 dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, 120, 0.5})
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{0.5, 120, 2.5})
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			stand, _ := m.targetAt("armor_stand", 2, 120)
			golem, _ := m.targetAt("iron_golem", 3, 120)
			movingBorderReply(t, m.command("item replace entity @s weapon.offhand with iron_helmet"), "commands.item.entity.set.success.single")
			transfer := func(dim string) {
				t.Helper()
				if err := c.Command("execute in minecraft:" + dim + " run tp @s 0.5 120 0.5 0 0"); err != nil {
					t.Fatal(err)
				}
				var respawn, position, column bool
				waitNoteUsePacket(t, ctx, c, dim, func(p conformance.Packet) bool {
					switch p.ID {
					case server.IDPlayRespawn:
						respawn = decodeRespawnBlackbox(t, dim, p.Data).dim == "minecraft:"+dim
					case server.IDPlaySyncPos:
						x, y, z, ok := parseSyncPos(p.Data)
						position = respawn && ok && x == 0.5 && y == 120 && z == 0.5
					case server.IDPlayChunkData:
						r := protocol.NewPacketReader(p.Data)
						x, a := r.Int()
						z, b := r.Int()
						if a != nil || b != nil {
							t.Fatal("malformed destination chunk")
						}
						column = column || (position && x == 0 && z == 0)
					case server.IDPlayChunkBatchDone:
						return column
					}
					return false
				})
				sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
				noteUseCondition(t, m.movingBorderDriver, "if dimension minecraft:"+dim+" if entity @s[x=0.5,y=120,z=0.5,distance=..0.001]")
				noteUseCondition(t, m.movingBorderDriver, "if items entity @s weapon.offhand iron_helmet")
			}
			check := func(label string, want bool) {
				t.Helper()
				gear, _ := w.query(stand, nil)["equipment"].(map[string]any)
				head, _ := gear["head"].(map[string]any)
				health, ok := w.query(golem, nil)["Health"].(float32)
				if !ok || health <= 0 || health > 100 || (health < 100) != want || (head["id"] == "minecraft:iron_helmet") != want {
					t.Errorf("%s helmet=%v health=%v want affected=%v", label, head, health, want)
				}
			}
			movingBorderReply(t, w.command("gamemode survival"), "commands.gamemode.success.self")
			noteUseCondition(t, w.movingBorderDriver, "if entity @s[gamemode=survival]")
			ticks := &miningProbe{movingBorderDriver: w.movingBorderDriver}
			ticks.initClock()
			ticks.frames(6)
			hitPlayer := func(stage string, want float32) {
				t.Helper()
				sendChatWirePacket(t, c, server.IDPlayAttackSB, protocol.AppendVarInt(nil, watcher.EntityID))
				m.query(c.EntityID, nil)
				health, ok := w.query(watcher.EntityID, nil)["Health"].(float32)
				t.Logf("%s health=%v", stage, health)
				if !ok || health != want {
					t.Errorf("%s health=%v want %v", stage, health, want)
				}
			}
			check("initial", false)
			for _, dim := range []string{"the_end", "overworld"} {
				transfer(dim)
				var use protocol.Buffer
				use.VarInt(stand)
				use.VarInt(1)
				use.Byte(0)
				use.Bool(false)
				sendChatWirePacket(t, c, server.IDPlayInteractSB, use.Bytes())
				sendChatWirePacket(t, c, server.IDPlayAttackSB, protocol.AppendVarInt(nil, golem))
				// Wait until both actions have been handled before querying from the keeper.
				m.query(c.EntityID, nil)
				check(dim, dim == "overworld")
				if dim == "the_end" {
					hitPlayer("remote player", 20)
				}
			}

			// At this separation the normal player is outside Creative
			// reach. Doubling scale brings the near face into range.
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{0.5, 120, 8.95})
			ticks.frames(6)
			hitPlayer("normal width", 20)
			movingBorderReply(t, w.command("attribute @s minecraft:scale base set 2"), "commands.attribute.base_value.set.success")
			ticks.frames(6)
			noteUseCondition(t, w.movingBorderDriver, "if entity @s[x=0.5,y=120,z=8.95,distance=..0.001]")
			hitPlayer("double width", 19)
		})
	}
}
