//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func withBeaconRadiusBB(t *testing.T, run func(*combatClock)) {
	t.Helper()
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Beam")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Beam")}
			c.freezeAt(4, 8.5, -60, 3.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true, {-1, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.waitForEntityTicks([2]int32{0, 0})

			c.command("fill 7 -41 7 9 -41 9 iron_block", "commands.fill.success")
			c.command("fill 4 -63 4 13 -60 12 air", "commands.fill.success")
			c.command("scoreboard objectives add RadiusTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			if n := (80 - c.age%80) % 80; n > 0 {
				c.advance(n)
			}
			run(c)
		})
	}
}

func moveBeaconPlayerBB(c *combatClock, x, y, z float64, mode string) {
	t := c.t
	t.Helper()
	c.command("gamemode "+mode+" @s", "")
	c.command(fmt.Sprintf("tp @s %.10f %.10f %.10f 0 0", x, y, z), "commands.teleport.success.location.single")
	if err := c.peer.Move(x, y, z, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	c.waitPlayerFrames("RadiusTicks", 3)
	checkBeaconPositionBB(c, x, y, z)
}

func checkBeaconPositionBB(c *combatClock, x, y, z float64) {
	c.t.Helper()
	args := c.command("data get entity @s Pos", "commands.data.entity.query")
	if len(args) != 2 {
		c.t.Fatalf("position query %v", args)
	}
	r := snbtReader{s: mobKBComponentTextBB(args[1])}
	got := r.value()
	if r.truncated || !reflect.DeepEqual(got, []any{x, y, z}) {
		c.t.Fatalf("position %v want %g %g %g", got, x, y, z)
	}
}

func checkBeaconActiveBB(c *combatClock) {
	c.t.Helper()
	args := c.command("data get block 8 -40 8 Levels", "commands.data.block.query")
	if len(args) != 4 || mobKBComponentTextBB(args[3]) != "1" {
		c.t.Fatalf("beacon not active %v", args)
	}
}

func TestBeaconEffectRadiusParity(t *testing.T) {
	withBeaconRadiusBB(t, func(c *combatClock) {
		t := c.t
		c.command(`setblock 8 -40 8 beacon{primary_effect:"speed"}`, "commands.setblock.success")
		c.advance(80)
		c.extra = []int32{server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect}
		// At level one the power box is [-12,29] horizontally and
		// starts at Y -60. The standing player's size is stored as floats.
		for i, q := range []struct {
			x, y, z  float64
			mode     string
			receives bool
		}{
			{8.5, -60, 8.5, "creative", true},
			{29.30000005, -60, 8.5, "creative", false},
			{29.3, -60, 8.5, "creative", true},
			{-12.3, -60, 8.5, "creative", true},
			{-12.30000005, -60, 8.5, "creative", false},
			{29.25, -60, 29.25, "creative", true},
			{8.5, -61.8, 8.5, "creative", false},
			{8.5, -61.7999999, 8.5, "creative", true},
			{8.5, 180, 8.5, "creative", true},
			{8.5, -60, 8.5, "spectator", false},
			{8.5, -60, 8.5, "survival", true},
		} {
			if q.mode == "survival" {
				// Restore support after the lower edge cases. Remaining above
				// an excavated floor for a whole cycle triggers the flying kick.
				c.command("setblock 8 -61 8 stone", "commands.setblock.success")
			}
			t.Logf("probe %d %+v", i, q)
			c.command("effect clear @s speed", "")
			moveBeaconPlayerBB(c, q.x, q.y, q.z, q.mode)
			v := &beaconViewerBB{combatClock: c}
			c.observe = func(p conformance.Packet) {
				if p.ID == server.IDPlayUpdateMobEffect {
					v.record(p)
				}
				if p.ID == server.IDPlayRemoveMobEffect {
					t.Fatalf("unexpected removal %x", p.Data)
				}
			}
			c.advance(80)
			c.waitPlayerFrames("RadiusTicks", 2)
			checkBeaconPositionBB(c, q.x, q.y, q.z)
			checkBeaconActiveBB(c)
			var want []string
			if q.receives {
				want = []string{"speed/0/220/15"}
			}
			if !slices.Equal(v.events, want) {
				t.Fatalf("probe %d %+v effects %v want %v", i, q, v.events, want)
			}
			c.observe = nil
		}
	})
}

// The advancement box sits four blocks below the beacon. Its width
// and vertical extent differ from the area that receives powers.
func TestBeaconConstructRadiusParity(t *testing.T) {
	withBeaconRadiusBB(t, func(c *combatClock) {
		t := c.t
		c.command("setblock 8 -41 10 stone", "commands.setblock.success")
		c.extra = []int32{server.IDPlayUpdateAdvance, server.IDPlayUpdateMobEffect}
		const id = "minecraft:nether/create_beacon"
		scale := 1.0
		for i, q := range []struct {
			x, y, z       float64
			mode          string
			scale         float64
			grant, effect bool
		}{
			{9, -40, 10.5, "creative", 1, true, true},
			{18.3, -40, 8.5, "creative", 1, true, true},
			{18.30000005, -40, 8.5, "creative", 1, false, true},
			{-2.3, -40, 8.5, "creative", 1, true, true},
			{-2.30000005, -40, 8.5, "creative", 1, false, true},
			{8.5, -50.8, 8.5, "creative", 1, false, true},
			{8.5, -50.7999999, 8.5, "creative", 1, true, true},
			{8.5, -35, 8.5, "creative", 1, false, true},
			{8.5, -35.0000001, 8.5, "creative", 1, true, true},
			{8.5, -40, 10.5, "spectator", 1, false, false},
			{8.5, -40, 10.5, "survival", 1, true, true},
			{18.6, -40, 8.5, "creative", 2, true, true},
			{18.6000001, -40, 8.5, "creative", 2, false, true},
			{29.6, -40, 8.5, "creative", 2, false, true},
			{29.6000001, -40, 8.5, "creative", 2, false, false},
		} {
			t.Logf("activation %d %+v", i, q)
			c.command("setblock 8 -40 8 air", "")
			c.command("advancement revoke @s only "+id, "")
			c.command("effect clear @s speed", "")
			if scale != q.scale {
				scale = q.scale
				c.command(fmt.Sprintf("attribute @s minecraft:scale base set %g", scale), "commands.attribute.base_value.set.success")
			}
			moveBeaconPlayerBB(c, q.x, q.y, q.z, q.mode)
			f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}, soundIDs: map[int32]bool{}}
			v := &beaconViewerBB{combatClock: c}
			c.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayUpdateAdvance:
					decodeUpdateAdv(t, p.Data, f)
				case server.IDPlayUpdateMobEffect:
					v.record(p)
				}
			}
			c.command(`setblock 8 -40 8 beacon{primary_effect:"speed"}`, "commands.setblock.success")
			c.advance(80)
			c.waitPlayerFrames("RadiusTicks", 2)
			checkBeaconPositionBB(c, q.x, q.y, q.z)
			checkBeaconActiveBB(c)
			var want []string
			if q.effect {
				want = []string{"speed/0/220/15"}
			}
			if got := f.prog[id]["beacon"]; got != q.grant || !slices.Equal(v.events, want) {
				t.Fatalf("%+v grant=%v effects=%v want %v %v", q, got, v.events, q.grant, want)
			}
			c.observe = nil
		}
	})
}
