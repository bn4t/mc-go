//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWaypointIconParity(t *testing.T) {
	const mate = "LocatorBase"
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(mate)}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
			d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
			d.command("scoreboard objectives add locTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.command("scoreboard objectives setdisplay sidebar locTime", "commands.scoreboard.objectives.display.set")
			d.command("scoreboard players set @s locTime 100", "commands.scoreboard.players.set.success.single")

			var tx int32
			p := compactSaveOpen(t, ctx, host.addr, 776, "WayBuddy")
			d.waitPlayerFrames("locTime", 6)
			var events [2][]string
			see := func(i int) func(conformance.Packet) {
				return func(f conformance.Packet) {
					if f.ID == 0x8a {
						events[i] = append(events[i], fmt.Sprintf("%x", f.Data))
					}
					if i == 0 && f.ID == server.IDPlaySystemChatCB {
						key := chatKey(f.Data)
						if key != "" && key != "commands.scoreboard.players.get.success" && key != "commands.time.query.gametime" {
							events[i] = append(events[i], key)
						}
					}
				}
			}
			flush := func() {
				tx++
				requestEntityDataBB(t, q, tx, q.EntityID)
				readEntityDataBB(t, ctx, q, tx, see(0))
				for _, packet := range capturePlayCommand(t, p, "help", 0x8a) {
					see(1)(packet)
				}
			}

			d.extra = []int32{0x8a}
			d.observe = see(0)
			flush()

			const standard = "minecraft:default"
			const uncolored = -1
			const rule = "commands.gamerule.set"
			// Both players stand at Y -60, Z 8. Removal always carries
			// the default icon and an empty position, even for custom markers.
			marker := func(source string, x int32, style string, rgb int) string {
				var b protocol.Buffer
				remove := x < 0
				if remove {
					b.VarInt(1)
				} else {
					b.VarInt(0)
				}
				b.Bool(true)
				b.UUID(server.OfflineUUID(source))
				b.String(style)
				b.Bool(rgb != uncolored)
				if rgb != uncolored {
					b.Byte(byte(rgb >> 16))
					b.Byte(byte(rgb >> 8))
					b.Byte(byte(rgb))
				}
				if remove {
					b.VarInt(0)
				} else {
					b.VarInt(1)
					b.VarInt(x)
					b.VarInt(-60)
					b.VarInt(8)
				}
				return fmt.Sprintf("%x", b.Bytes())
			}
			dropBuddy := marker("WayBuddy", -1, standard, uncolored)
			dropBase := marker(mate, -1, standard, uncolored)
			base := marker(mate, 2, standard, uncolored)
			for i, tc := range []struct {
				command       string
				viewer, buddy []string
			}{
				{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color hex 1a539b", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x1a539b), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy style set demo:crest", []string{dropBuddy, marker("WayBuddy", 8, "demo:crest", 0x1a539b), "commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy style set minecraft:default", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x1a539b), "commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 8, standard, uncolored), "commands.waypoint.modify.color.reset"}, nil},
				{"team add wave", []string{"commands.team.add.success"}, nil},
				{"team modify wave color black", []string{"commands.team.option.color.success"}, nil},
				{"team join wave WayBuddy", []string{marker("WayBuddy", 8, standard, 0x303030), "commands.team.join.success.single"}, nil},
				{"waypoint modify WayBuddy color blue", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x5555ff), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x303030), "commands.waypoint.modify.color.reset"}, nil},
				{"team leave WayBuddy", []string{marker("WayBuddy", 8, standard, uncolored), "commands.team.leave.success.single"}, nil},
				{"waypoint modify WayBuddy color black", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color hex 000000", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy style set compass", []string{dropBuddy, marker("WayBuddy", 8, "minecraft:compass", 0x000000), "commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy style reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy style reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
				{"gamerule minecraft:locator_bar false", []string{dropBuddy, rule}, []string{dropBase}},
				{"gamerule minecraft:locator_bar false", []string{rule}, nil},
				{"waypoint modify WayBuddy style set demo:star", []string{"commands.waypoint.modify.style"}, nil},
				{"waypoint modify WayBuddy color red", []string{"commands.waypoint.modify.color"}, nil},
				{"tp WayBuddy 10.5 -60 8.5", []string{"commands.teleport.success.location.single"}, nil},
				{"gamerule minecraft:locator_bar true", []string{marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{base}},
				{"gamerule minecraft:locator_bar true", []string{rule}, nil},
				{"wire false", []string{dropBuddy, rule}, []string{dropBase}},
				{"wire true", []string{marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{base}},
				{"wire both", []string{dropBuddy, rule, marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{dropBase, base}},
				{"waypoint modify WayBuddy color hex 123", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", 0x112233), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color hex FFAABB", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", 0xffaabb), "commands.waypoint.modify.color"}, nil},
				{"waypoint modify WayBuddy color hex 11223344", []string{"literal", "literal"}, nil},
				{"waypoint modify WayBuddy color hex gggggg", []string{"literal", "literal"}, nil},
				{"waypoint modify WayBuddy style set Bad:ID", []string{"literal", "literal"}, nil},
				{"waypoint modify WayBuddy color blue bad", []string{"literal", "literal"}, nil},
				{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", uncolored), "commands.waypoint.modify.color.reset"}, nil},
				{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", uncolored), "commands.waypoint.modify.color.reset"}, nil},
				{"waypoint modify WayBuddy style set :ridge", []string{dropBuddy, marker("WayBuddy", 10, "minecraft:ridge", uncolored), "commands.waypoint.modify.style"}, nil},
			} {
				cmd := tc.command
				events = [2][]string{}
				switch cmd {
				case "wire true":
					sendChatWirePacket(t, q, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "true"}))
				case "wire false":
					sendChatWirePacket(t, q, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "false"}))
				case "wire both":
					sendChatWirePacket(t, q, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "false"}, [2]string{"minecraft:locator_bar", "true"}))
				default:
					d.command(cmd, "")
				}
				d.waitPlayerFrames("locTime", 3)
				flush()
				if !slices.Equal(events[0], tc.viewer) || !slices.Equal(events[1], tc.buddy) {
					t.Fatalf("case %d %q viewer %v, buddy %v, want viewer %v, buddy %v", i, cmd, events[0], events[1], tc.viewer, tc.buddy)
				}
			}
		})
	}
}
