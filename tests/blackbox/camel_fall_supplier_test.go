//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/internal/server"
)

// A fall from -47 to the flat surface at -60 costs three health with
// the camel supplier. The same fall with the generic defaults costs ten.
func TestCamelFallSupplierParity(t *testing.T) {
	const user = "CamelSafety"
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(user)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(user, 4)
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, user, 8.5)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			d.command("time set midnight")
			start := d.age()
			for i, name := range []string{"camel", "camel_husk", "camel", "camel_husk"} {
				tag := fmt.Sprintf("fall%d", i)
				sel := "@e[tag=" + tag + ",limit=1]"
				// Keep passive healing out of the post-impact health sample.
				summon := fmt.Sprintf("summon %s %d.5 -47 8.5 {Tags:[%q],PersistenceRequired:1b,Silent:1b,DeathTime:1s}", name, 2+i*3, tag)
				movingBorderReply(t, d.command(summon), "commands.summon.success")
				if i < 2 {
					for _, attr := range []struct {
						key  string
						want float64
					}{
						{"safe_fall_distance", 6}, {"fall_damage_multiplier", .5},
						{"follow_range", 16}, {"tempt_range", 10},
						{"movement_speed", float64(float32(.09))}, {"step_height", 1.5},
					} {
						args := movingBorderReply(t, d.command("attribute "+sel+" minecraft:"+attr.key+" base get"), "commands.attribute.base_value.get.success")
						if len(args) != 3 {
							t.Fatalf("%s %s arguments %v", name, attr.key, args)
						}
						value, _ := args[2].(map[string]any)
						if got, ok := hrNum(value[""]); !ok || got != attr.want {
							t.Errorf("%s %s base %v, want %g", name, attr.key, args[2], attr.want)
						}
					}
				} else {
					for _, change := range []string{"safe_fall_distance base set 3", "fall_damage_multiplier base set 1"} {
						movingBorderReply(t, d.command("attribute "+sel+" minecraft:"+change), "commands.attribute.base_value.set.success")
					}
				}
				if !d.witness("if data entity " + sel + " {Health:32.0f,OnGround:0b,DeathTime:1s}") {
					t.Fatalf("%s did not start airborne at full health", tag)
				}
			}
			d.expectAge(start)
			d.step(start, 34)
			for i, health := range []int{29, 29, 22, 22} {
				sel := fmt.Sprintf("@e[tag=fall%d,limit=1]", i)
				if !d.witness(fmt.Sprintf("if data entity %s {OnGround:1b,Health:%d.0f,DeathTime:1s}", sel, health)) {
					t.Errorf("fall%d did not land with %d health", i, health)
				}
			}
		})
	}
}
