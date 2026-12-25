package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestSulfurCubeTimerParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 4; s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("tp @s 0.5 -58 0.5", "commands.teleport.success.location.single")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
			c.command("difficulty normal", "")

			type saved struct {
				pickup, fuse, bucket int
				body                 string
			}
			tests := []struct {
				tag         string
				first       saved
				ticksPickup bool
				metadata    string
			}{
				{`NoAI:1b`, saved{0, -1, 0, ""}, false, "0408010508010903408000000f0001ff"},
				{`NoAI:1b,from_bucket:1b,pickup_timer:7,fuse:4`, saved{7, 4, 1, ""}, false, "0408010508010903408000000f0001130104140801ff"},
				{`NoAI:0b,from_bucket:1b,pickup_timer:7,fuse:4`, saved{7, 4, 1, ""}, true, "040801050801090340800000130104140801ff"},
				{`NoAI:1b,FromBucket:1b,pickup_timer:-3,fuse:-3`, saved{-3, -3, 0, ""}, false, "0408010508010903408000000f00011301fdffffff0fff"},
				{`NoAI:1b,CanPickUpLoot:0b,pickup_timer:3,fuse:0`, saved{3, 0, 0, ""}, false, "0408010508010903408000000f0001130100ff"},
				{`NoAI:1b,from_bucket:1b,equipment:{body:{id:"minecraft:stone",count:1}}`, saved{0, -1, 1, "stone"}, false, "0408010508010903408000000f0001140801ff"},
				{`NoAI:1b,Age:-400,Size:2,pickup_timer:2,fuse:1`, saved{2, 1, 0, ""}, false, "0408010508010903414000000f0001100801120103130101ff"},
				{`NoAI:1b,from_bucket:1b,pickup_timer:20,fuse:120`, saved{20, 120, 1, ""}, false, "0408010508010903408000000f0001130178140801ff"},
				{`NoAI:0b,pickup_timer:3,fuse:5`, saved{3, 5, 0, ""}, true, "040801050801090340800000130105ff"},
				{`NoAI:1b,Size:2,equipment:{body:{id:"minecraft:tnt",count:1}}`, saved{0, -1, 0, "tnt"}, false, "0408010508010903414000000f0001120103ff"},
				{`NoAI:1b,fuse:5.5d,pickup_timer:2.1f,from_bucket:256`, saved{2, 5, 0, ""}, false, "0408010508010903408000000f0001130105ff"},
				{`NoAI:1b,fuse:-0.25f,pickup_timer:-3.25d,from_bucket:257`, saved{-4, -1, 1, ""}, false, "0408010508010903408000000f0001140801ff"},
				{`NoAI:1b,fuse:2147483648L,pickup_timer:4294967297L,from_bucket:-1`, saved{1, -2147483648, 1, ""}, false, "0408010508010903408000000f000113018080808008140801ff"},
				{`NoAI:1b,fuse:"5",pickup_timer:"42",from_bucket:"yes"`, saved{0, -1, 0, ""}, false, "0408010508010903408000000f0001ff"},
			}
			kinds := make([]string, len(tests))
			for i := range kinds {
				kinds[i] = "sulfur_cube"
			}
			want, syncFrames := cubeFramesBB(c, kinds)
			selector := func(i int) string { return fmt.Sprintf("@e[tag=sc%d,limit=1]", i) }
			check := func(i int, q saved) {
				t.Helper()
				args := c.command("data get entity "+selector(i), "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("cube %d invalid body arguments %v", i, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				raw, _ := r.value().(map[string]any)
				loot := float64(1)
				if q.body != "" {
					loot = 0
				}
				if r.truncated || raw["pickup_timer"] != float64(q.pickup) || raw["fuse"] != float64(q.fuse) || raw["from_bucket"] != float64(q.bucket) || raw["FromBucket"] != nil || raw["CanPickUpLoot"] != loot {
					t.Fatalf("cube %d at %d want %+v got %v", i, c.age, q, raw)
				}
				gear, _ := raw["equipment"].(map[string]any)
				body, _ := gear["body"].(map[string]any)
				if q.body == "" && body != nil || q.body != "" && (body["id"] != "minecraft:"+q.body || body["count"] != float64(1)) {
					t.Fatalf("cube %d body %v, want %q", i, body, q.body)
				}
			}
			for i, tc := range tests {
				c.command(fmt.Sprintf("summon sulfur_cube %d -50 %d {Tags:[\"sc%d\"],Silent:1b,NoGravity:1b,%s}", -16+i%5*8, 5+i/5*8, i, tc.tag), "commands.summon.success")
				want[i] = []string{tc.metadata, tc.metadata}
				check(i, tc.first)
			}
			syncFrames()
			// Fuse changes do not update MAX_FUSE. Even the zero crossing
			// should stay quiet when the cube has no explosive component.
			after := func(v, n int) int {
				if v > 0 {
					return max(0, v-n)
				}
				return v
			}
			elapsed := 0
			for _, n := range []int{1, 1, 2, 1, 3} {
				c.advance(int64(n))
				elapsed += n
				for i, tc := range tests {
					q := tc.first
					q.fuse = after(q.fuse, elapsed)
					if tc.ticksPickup {
						q.pickup = after(q.pickup, elapsed)
					}
					check(i, q)
				}
				syncFrames()
			}
			edits := []struct {
				tag    string
				state  saved
				packet string
			}{
				{"{from_bucket:1b,fuse:4,pickup_timer:3}", saved{3, 4, 1, ""}, "130104140801ff"},
				{"{from_bucket:0b,fuse:-1,pickup_timer:0}", saved{0, -1, 0, ""}, "1301ffffffff0f140800ff"},
				{"{fuse:12,pickup_timer:-3}", saved{-3, 12, 1, ""}, "13010cff"},
			}
			for i, edit := range edits {
				c.command("data merge entity "+selector(i)+" "+edit.tag, "commands.data.entity.modified")
				want[i] = append(want[i], edit.packet)
				check(i, edit.state)
			}
			syncFrames()
			c.advance(1)
			for i, edit := range edits {
				q := edit.state
				q.fuse = after(q.fuse, 1)
				check(i, q)
			}
			syncFrames()
		})
	}
}
