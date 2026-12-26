//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestSaturationHealthWireParity observes a full player frame after each
// change. A health update includes saturation, even though moving between
// two positive saturation values alone does not trigger an update.
func TestSaturationHealthWireParity(t *testing.T) {
	const pilot = "FoodPilot"
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "3", "simulation-distance": "3",
	}, map[string]string{"ops.json": opsJSONFor(pilot)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()

			p := compactSaveOpen(t, ctx, host.addr, 776, pilot)
			d := &combatClock{t: t, peer: p}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			const score = "FoodTime"
			d.command("scoreboard objectives add "+score+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.command("scoreboard objectives setdisplay sidebar "+score, "commands.scoreboard.objectives.display.set")
			d.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			d.command("difficulty normal", "")
			var frame int32
			type status struct {
				hp   float32
				food int32
				sat  float32
			}
			var events []status
			d.observe = func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayUpdateScore:
					n, _ := r.String()
					k, _ := r.String()
					v, _ := r.VarInt()
					if n == pilot && k == score {
						frame = v
					}
				case server.IDPlaySetHealth:
					hp, a := r.Float()
					food, b := r.VarInt()
					sat, c := r.Float()
					if a != nil || b != nil || c != nil || r.Remaining() != 0 {
						t.Fatalf("health %x", q.Data)
					}
					events = append(events, status{hp, food, sat})
				}
			}
			d.extra = []int32{server.IDPlayUpdateScore, server.IDPlaySetHealth}
			for frame == 0 {
				pkt, err := p.ReadPacket(ctx)
				if err != nil {
					t.Fatal(err)
				}
				d.observe(pkt)
			}
			d.waitPlayerFrames(score, 3)
			var tx int32
			sample := func() map[string]any {
				tx++
				requestEntityDataBB(t, p, tx, p.EntityID)
				return readEntityDataBB(t, ctx, p, tx, d.observe)
			}
			for _, row := range []struct {
				command    string
				ticks      int64
				result     status
				exhaustion float32
				packets    []status
			}{
				{"effect give @s saturation 1 1 true", 3, status{20, 20, 9}, 0, nil},
				{"damage @s 2 minecraft:generic", 3, status{18, 20, 9}, 0, []status{{18, 20, 9}}},
				// Forty hunger ticks at 1.25 exhaustion spend twelve budgets.
				{"effect give @s hunger 2 249 true", 43, status{18, 17, 0}, 2, []status{{18, 20, 0}, {18, 19, 0}, {18, 18, 0}, {18, 17, 0}}},
				{"effect give @s saturation 1 0 true", 3, status{18, 18, 2}, 2, []status{{18, 18, 2}}},
				{"effect give @s saturation 1 2 true", 3, status{18, 20, 8}, 2, []status{{18, 20, 8}}},
				{"effect give @s saturation 1 1 true", 3, status{18, 20, 12}, 2, nil},
				{"effect give @s saturation 1 20 true", 3, status{18, 20, 20}, 2, nil},
				{"effect give @s saturation 1 1 true", 3, status{18, 20, 20}, 2, nil},
				{"damage @s 1 minecraft:generic", 3, status{17, 20, 20}, 2, []status{{17, 20, 20}}},
			} {
				sample()
				start := frame
				events = nil
				d.command(row.command, "")
				d.waitPlayerFrames(score, row.ticks)
				tag := sample()
				if tag["Health"] != row.result.hp || tag["foodLevel"] != row.result.food ||
					tag["foodSaturationLevel"] != row.result.sat || tag["foodExhaustionLevel"] != row.exhaustion ||
					!slices.Equal(events, row.packets) {
					t.Fatalf("%s at %d..%d got %v/%v/%v/%v and packets %v, want %v/%g and %v",
						row.command, start, frame, tag["Health"], tag["foodLevel"], tag["foodSaturationLevel"], tag["foodExhaustionLevel"],
						events, row.result, row.exhaustion, row.packets)
				}
			}
		})
	}
}
